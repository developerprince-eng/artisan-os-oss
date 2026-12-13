package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/pki"
)

// Join is the file add-node makes for one new node. Unlike an enrollment
// token it stays sensitive after use: it opens etcd and every Hive secret.
type Join struct {
	APIVersion    string            `json:"api_version"`
	ClusterID     string            `json:"cluster_id"`
	HiveURL       string            `json:"hive_url"`
	Node          string            `json:"node"`
	Role          v1alpha1.NodeRole `json:"role"`
	Address       string            `json:"address"`
	Token         string            `json:"token"`
	EtcdEndpoints []string          `json:"etcd_endpoints"`
	ClusterCA     string            `json:"cluster_ca"`
	NodeCert      string            `json:"node_cert"`
	NodeKey       string            `json:"node_key"`
	SecretsKey    string            `json:"secrets_key"`
	// Only for nodes that run etcd.
	PeerCA   string    `json:"etcd_peer_ca,omitempty"`
	PeerCert string    `json:"etcd_peer_cert,omitempty"`
	PeerKey  string    `json:"etcd_peer_key,omitempty"`
	IssuedAt time.Time `json:"issued_at"`
}

// RunsEtcd reports whether nodes of role are etcd members.
func RunsEtcd(role v1alpha1.NodeRole) bool {
	return role == v1alpha1.RoleControlPlane || role == v1alpha1.RoleCombined
}

func (j Join) validate(now time.Time) error {
	if j.APIVersion != v1alpha1.APIVersion {
		return fmt.Errorf("api_version %q, want %q", j.APIVersion, v1alpha1.APIVersion)
	}
	if err := validateNode(j.Node); err != nil {
		return err
	}
	if j.Token == "" || len(j.EtcdEndpoints) == 0 {
		return errors.New("token and etcd_endpoints are required")
	}
	for _, e := range append([]string{j.HiveURL}, j.EtcdEndpoints...) {
		if u, err := url.Parse(e); err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("%q is not an https URL", e)
		}
	}
	if err := checkSecretsKey([]byte(j.SecretsKey)); err != nil {
		return err
	}
	if err := pki.VerifyNode([]byte(j.ClusterCA), j.nodePair(), j.Node, j.Address, now); err != nil {
		return err
	}
	if !RunsEtcd(j.Role) {
		return nil
	}
	if j.ClusterID == "" {
		return errors.New("cluster_id is required")
	}
	if err := pki.VerifyNode([]byte(j.PeerCA), j.peerPair(), j.Node, j.Address, now); err != nil {
		return fmt.Errorf("etcd peer certificate: %w", err)
	}
	return nil
}

func (j Join) nodePair() pki.Pair { return pki.Pair{Cert: []byte(j.NodeCert), Key: []byte(j.NodeKey)} }
func (j Join) peerPair() pki.Pair { return pki.Pair{Cert: []byte(j.PeerCert), Key: []byte(j.PeerKey)} }

// NodeAdder prepares a new node on the node that created the cluster.
type NodeAdder struct {
	Paths         Paths
	Node, Address string
	Role          v1alpha1.NodeRole
	// TTL is how long the new node has to enroll.
	TTL time.Duration
	// Out is the join file to write; it must not exist.
	Out        string
	AdminToken string
	Connect    Connect
	Etcd       Etcd
	// OpenPorts admits TCP ports on the host's firewall.
	OpenPorts func(ctx context.Context, address string, ports ...string) error
	Now       func() time.Time
	Logf      func(format string, args ...any)
}

// Add issues the node's certificate and enrollment token and writes them,
// with the cluster's addresses and secrets key, to Out.
func (a *NodeAdder) Add(ctx context.Context) error {
	now := time.Now().UTC()
	if a.Now != nil {
		now = a.Now().UTC()
	}
	rec, err := LoadRecord(a.Paths)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("no cluster was created on this node; run add-node on the node that holds the cluster's certificate authority")
	}
	if err != nil {
		return err
	}
	if err := Interrupted(a.Paths); err != nil {
		return err
	}
	switch a.Role {
	case v1alpha1.RoleWorker, v1alpha1.RoleOperator, v1alpha1.RoleControlPlane, v1alpha1.RoleCombined:
	default:
		return fmt.Errorf("role %q must be %s, %s, %s or %s", a.Role, v1alpha1.RoleWorker, v1alpha1.RoleOperator, v1alpha1.RoleControlPlane, v1alpha1.RoleCombined)
	}
	if err := validateNode(a.Node); err != nil {
		return err
	}
	ip := net.ParseIP(a.Address)
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return fmt.Errorf("address %q must be the new node's IP address", a.Address)
	}
	address := ip.String()
	if a.Node == rec.Node || ip.Equal(net.ParseIP(rec.Address)) {
		return fmt.Errorf("%s (%s) is this node", rec.Node, rec.Address)
	}

	ca, err := readPair(a.Paths.authorities(), "cluster-ca")
	if err != nil {
		return err
	}
	key, err := os.ReadFile(a.Paths.secretsKey())
	if err != nil {
		return err
	}
	_, admin, err := a.Connect(rec.HiveURL(), a.Paths.CAFile(), a.AdminToken)
	if err != nil {
		return err
	}
	known, err := admin.EnrolledNode(ctx, a.Node)
	if err != nil {
		return err
	}
	if known != nil {
		return fmt.Errorf("node %s is already enrolled; decommission it first", a.Node)
	}
	members, err := a.Etcd.Members(ctx, []string{clientURL(rec.Address)})
	if err != nil {
		return err
	}
	cert, err := pki.IssueNode(ca, a.Node, address, now)
	if err != nil {
		return err
	}
	file := Join{
		APIVersion: v1alpha1.APIVersion, ClusterID: rec.ID, HiveURL: rec.HiveURL(), Node: a.Node, Role: a.Role, Address: address,
		EtcdEndpoints: voterEndpoints(members, ""), ClusterCA: string(ca.Cert),
		NodeCert: string(cert.Cert), NodeKey: string(cert.Key), SecretsKey: string(key), IssuedAt: now,
	}
	if RunsEtcd(a.Role) {
		if err := a.addPeer(ctx, rec, members, &file, now); err != nil {
			return err
		}
	}

	// Claim the file before issuing a token that would have nowhere to go.
	f, err := os.OpenFile(a.Out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	file.Token, err = admin.CreateEnrollmentToken(ctx, a.Node, a.Role, a.TTL)
	if err == nil {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		err = enc.Encode(file)
	}
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return errors.Join(err, os.Remove(a.Out))
	}
	return nil
}

// addPeer completes the join file of a node that will run etcd, and lets it
// reach this node's etcd.
func (a *NodeAdder) addPeer(ctx context.Context, rec Record, members []Member, file *Join, now time.Time) error {
	m, err := a.Paths.findMember(members, file.Node, file.Address)
	if err != nil {
		return err
	}
	if m != nil && m.Name != "" {
		return fmt.Errorf("node %s is already an etcd member; if it is lost, first run on a running control-plane node: %s", m.Name, a.Paths.removal(*m))
	}
	ca, err := readPair(a.Paths.authorities(), "etcd-peer-ca")
	if err != nil {
		return err
	}
	peer, err := pki.IssueNode(ca, file.Node, file.Address, now)
	if err != nil {
		return err
	}
	file.PeerCA, file.PeerCert, file.PeerKey = string(ca.Cert), string(peer.Cert), string(peer.Key)
	if err := a.OpenPorts(ctx, rec.Address, etcdPeerPort); err != nil {
		return fmt.Errorf("open the firewall: %w", err)
	}
	if total := len(members) + 1; m == nil && total%2 == 0 {
		a.Logf("etcd will have %d members and tolerate the loss of only %d, no more than with %d: add another control-plane node right after this one", total, total/2-1, total-1)
	}
	return nil
}

// Joiner installs this node's join file before it enrolls.
type Joiner struct {
	Paths Paths
	// HostNode is this host's node name.
	HostNode     string
	LocalAddress func(address string) error
	// OpenPorts admits TCP ports on the host's firewall.
	OpenPorts func(ctx context.Context, address string, ports ...string) error
	// ShareWithEtcd lets the etcd user read a file or directory.
	ShareWithEtcd func(path string) error
	Now           func() time.Time
}

// Install applies the join file and returns it, or returns nil when there is
// none. Errors are worth retrying: the node may still be waiting for its name
// or address, and the operator may replace the file.
func (j *Joiner) Install(ctx context.Context) (*Join, error) {
	var file Join
	err := fsutil.ReadJSON(j.Paths.JoinFile(), &file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}
	if err := file.validate(now); err != nil {
		return nil, fmt.Errorf("%s: %w", j.Paths.JoinFile(), err)
	}
	if file.Node != j.HostNode {
		return nil, fmt.Errorf("%s is for node %s, this host is %q", j.Paths.JoinFile(), file.Node, j.HostNode)
	}
	if err := j.LocalAddress(file.Address); err != nil {
		return nil, err
	}
	// The leader fetches container logs from each node's API.
	ports, endpoints := []string{hivePort}, file.EtcdEndpoints
	if RunsEtcd(file.Role) {
		// Hive uses the member on its own node, and starts once that votes.
		ports, endpoints = append(ports, etcdClientPort, etcdPeerPort), []string{clientURL(file.Address)}
		if err := j.Paths.admitMember(file); err != nil {
			return nil, err
		}
	}
	if err := j.Paths.install(nodeMaterial{
		ca: []byte(file.ClusterCA), secretsKey: []byte(file.SecretsKey), address: file.Address, node: file.nodePair(), etcdEndpoints: endpoints,
	}); err != nil {
		return nil, err
	}
	if RunsEtcd(file.Role) {
		if err := j.Paths.installEtcdPKI(etcdMaterial{
			node: file.nodePair(), clusterCA: []byte(file.ClusterCA), peer: file.peerPair(), peerCA: []byte(file.PeerCA),
		}, j.ShareWithEtcd); err != nil {
			return nil, err
		}
	}
	if err := j.OpenPorts(ctx, file.Address, ports...); err != nil {
		return nil, fmt.Errorf("open the firewall: %w", err)
	}
	return &file, nil
}

// Discard removes the join file once the node is enrolled as e. A file for
// another enrollment is left alone and reported.
func (j *Joiner) Discard(e bootstrap.Enrollment) error {
	var file Join
	err := fsutil.ReadJSON(j.Paths.JoinFile(), &file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if file.Node != e.Node || file.HiveURL != e.HiveURL {
		return fmt.Errorf("%s is for node %s of %s, but this node is already enrolled as %s with %s; delete the file",
			j.Paths.JoinFile(), file.Node, file.HiveURL, e.Node, e.HiveURL)
	}
	return os.Remove(j.Paths.JoinFile())
}
