package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Member is one etcd member. A member that has not started yet has no name.
type Member struct {
	ID         uint64   `json:"ID"`
	Name       string   `json:"name"`
	PeerURLs   []string `json:"peerURLs"`
	ClientURLs []string `json:"clientURLs"`
	Learner    bool     `json:"isLearner"`
}

// voting reports whether m votes and has run.
func (m Member) voting() bool { return m.Name != "" && !m.Learner }

// Etcd changes the membership of the cluster's etcd. Endpoints must be those
// of voters: a learner refuses all three calls.
type Etcd interface {
	Members(ctx context.Context, endpoints []string) ([]Member, error)
	// AddLearner announces a new member that receives data but does not vote.
	AddLearner(ctx context.Context, endpoints []string, name, peerURL string) error
	// Promote makes a learner that has caught up a voter.
	Promote(ctx context.Context, endpoints []string, id uint64) error
}

// Etcdctl is Etcd through the image's etcdctl.
type Etcdctl struct {
	Paths Paths
	// Run runs etcdctl and returns its standard output.
	Run func(ctx context.Context, args ...string) ([]byte, error)
}

func (e Etcdctl) run(ctx context.Context, endpoints []string, args ...string) ([]byte, error) {
	return e.Run(ctx, append([]string{
		// Long limits: a voter short of CPU may still answer.
		"--dial-timeout=10s", "--command-timeout=30s", "--write-out=json",
		"--cacert=" + e.Paths.CAFile(), "--cert=" + e.Paths.nodeCertFile(), "--key=" + e.Paths.nodeKeyFile(),
		"--endpoints=" + strings.Join(endpoints, ","), "member",
	}, args...)...)
}

// Members lists the members a quorum agrees on.
func (e Etcdctl) Members(ctx context.Context, endpoints []string) ([]Member, error) {
	out, err := e.run(ctx, endpoints, "list")
	if err != nil {
		return nil, fmt.Errorf("list etcd members: %w", err)
	}
	var list struct {
		Members []Member `json:"members"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("decode etcd members: %w", err)
	}
	if len(list.Members) == 0 {
		return nil, errors.New("etcd returned no members")
	}
	return list.Members, nil
}

// AddLearner implements Etcd.
func (e Etcdctl) AddLearner(ctx context.Context, endpoints []string, name, peerURL string) error {
	_, err := e.run(ctx, endpoints, "add", name, "--learner", "--peer-urls="+peerURL)
	return err
}

// Promote implements Etcd.
func (e Etcdctl) Promote(ctx context.Context, endpoints []string, id uint64) error {
	_, err := e.run(ctx, endpoints, "promote", strconv.FormatUint(id, 16))
	return err
}

func hiveURL(address string) string   { return "https://" + net.JoinHostPort(address, hivePort) }
func clientURL(address string) string { return "https://" + net.JoinHostPort(address, etcdClientPort) }
func peerURL(address string) string   { return "https://" + net.JoinHostPort(address, etcdPeerPort) }

// voterEndpoints are the client addresses of all voters but except.
func voterEndpoints(members []Member, except string) []string {
	var urls []string
	for _, m := range members {
		if m.voting() && m.Name != except {
			urls = append(urls, m.ClientURLs...)
		}
	}
	slices.Sort(urls)
	return slices.Compact(urls)
}

// removal is the command that takes a member out of etcd.
func (p Paths) removal(m Member) string {
	return fmt.Sprintf("etcdctl --cacert=%s --cert=%s --key=%s --endpoints=https://127.0.0.1:%s member remove %x",
		p.CAFile(), p.nodeCertFile(), p.nodeKeyFile(), etcdClientPort, m.ID)
}

// findMember returns the member of a node that joins as node at address, or
// nil when etcd does not know it yet. Another node's member at that name or
// address, or one nobody could safely complete, is an error.
func (p Paths) findMember(members []Member, node, address string) (*Member, error) {
	var found *Member
	for i, m := range members {
		switch {
		case slices.Contains(m.PeerURLs, peerURL(address)):
			found = &members[i]
		case m.Name == node:
			return nil, fmt.Errorf("etcd already has a member named %s at %s; if that node is lost, first run on a running control-plane node: %s",
				node, strings.Join(m.PeerURLs, ","), p.removal(m))
		}
	}
	switch {
	case found == nil:
		return nil, nil
	case found.Name != "" && found.Name != node:
		return nil, fmt.Errorf("address %s belongs to etcd member %s; if that node is lost, first run on a running control-plane node: %s", address, found.Name, p.removal(*found))
	case found.Name == "" && !found.Learner:
		return nil, fmt.Errorf("etcd counts on a voter at %s that never started; first run on a running control-plane node: %s", address, p.removal(*found))
	}
	return found, nil
}

// etcdMember is what a control-plane node's own etcd is configured with.
type etcdMember struct {
	node, address, clusterID string
	// initial is the membership a member without data starts from; state is
	// "new" or "existing".
	initial, state string
}

// renderEtcdEnv configures this node's member. Clients need a certificate on
// loopback too: whoever can write to etcd controls the cluster.
func (p Paths) renderEtcdEnv(m etcdMember) []byte {
	client, peer := clientURL(m.address), peerURL(m.address)
	file := func(name string) string { return filepath.Join(p.etcdPKI(), name) }
	return fmt.Appendf(nil, `# Written by artisan-bootstrap; do not edit.
ETCD_LISTEN_CLIENT_URLS=%s,https://127.0.0.1:%s
ETCD_ADVERTISE_CLIENT_URLS=%s
ETCD_CERT_FILE=%s
ETCD_KEY_FILE=%s
ETCD_TRUSTED_CA_FILE=%s
ETCD_CLIENT_CERT_AUTH=true
ETCD_LISTEN_PEER_URLS=%s
ETCD_INITIAL_ADVERTISE_PEER_URLS=%s
ETCD_PEER_CERT_FILE=%s
ETCD_PEER_KEY_FILE=%s
ETCD_PEER_TRUSTED_CA_FILE=%s
ETCD_PEER_CLIENT_CERT_AUTH=true
# Only read by a member without data.
ETCD_INITIAL_CLUSTER=%s
ETCD_INITIAL_CLUSTER_STATE=%s
ETCD_INITIAL_CLUSTER_TOKEN=%s
`, client, etcdClientPort, client,
		file("server.crt"), file("server.key"), file("client-ca.crt"),
		peer, peer, file("peer.crt"), file("peer.key"), file("peer-ca.crt"),
		m.initial, m.state, m.clusterID)
}

// initialCluster lists members the way etcd wants them, with node as the name
// of the one at address. Names of the others only have to be different.
func initialCluster(members []Member, node, address string) string {
	var parts []string
	for _, m := range members {
		name := m.Name
		switch {
		case slices.Contains(m.PeerURLs, peerURL(address)):
			name = node
		case name == "":
			name = fmt.Sprintf("unstarted-%x", m.ID)
		}
		for _, u := range m.PeerURLs {
			parts = append(parts, name+"="+u)
		}
	}
	return strings.Join(parts, ",")
}

// installEtcdPKI gives etcd, which runs as its own user, copies of the
// certificates it can read.
func (p Paths) installEtcdPKI(m etcdMaterial, share func(path string) error) error {
	if err := mkdir(p.etcdPKI(), 0o750); err != nil {
		return err
	}
	if err := share(p.etcdPKI()); err != nil {
		return err
	}
	for name, data := range map[string][]byte{
		"server.crt": m.node.Cert, "server.key": m.node.Key, "client-ca.crt": m.clusterCA,
		"peer.crt": m.peer.Cert, "peer.key": m.peer.Key, "peer-ca.crt": m.peerCA,
	} {
		if err := writeShared(filepath.Join(p.etcdPKI(), name), data, share); err != nil {
			return err
		}
	}
	return nil
}

// holdsData reports whether dir has anything in it. An empty filesystem of its
// own has only lost+found.
func holdsData(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() != "lost+found" }), nil
}

// hasRun reports whether this node's etcd completed a start. A start refused
// for its membership leaves a database file, but no log.
func (p Paths) hasRun() (bool, error) {
	logs, err := filepath.Glob(filepath.Join(p.EtcdData, "member", "wal", "*.wal"))
	return len(logs) > 0, err
}
