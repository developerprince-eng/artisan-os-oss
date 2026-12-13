// Package cluster creates an Artisan Hive cluster on its first control-plane
// node and prepares further nodes to join it (ADR 0004). Creation only ever
// runs because an operator asked for it: nothing in the join path, which runs
// at every boot, starts it.
package cluster

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/pki"
)

// Ports of a control-plane node.
const (
	hivePort       = "7480"
	etcdClientPort = "2379"
	etcdPeerPort   = "2380"
)

// maxNodeName is Hive's limit: the node's service account adds a prefix.
const maxNodeName = 50

// etcdEndpointsKey starts the line of cluster.env that says where etcd is.
const etcdEndpointsKey = "PODRAFT_ETCD_ENDPOINTS="

// warnBefore is how long before expiry a node warns about its certificate.
const warnBefore = 90 * 24 * time.Hour

// Paths are the files cluster creation and joining use.
type Paths struct {
	StateDir   string // /var/lib/artisan
	ConfigDir  string // /etc/artisan
	EtcdConfig string // /etc/etcd
	EtcdData   string // /var/lib/etcd
	HiveConfig string // /etc/podraft
	TokenFile  string
	NodeEnv    string
}

// DefaultPaths are the locations on a node.
func DefaultPaths() Paths {
	return Paths{
		StateDir: "/var/lib/artisan", ConfigDir: "/etc/artisan", EtcdConfig: "/etc/etcd", EtcdData: "/var/lib/etcd",
		HiveConfig: "/etc/podraft", TokenFile: "/etc/artisan/enrollment.token", NodeEnv: "/etc/artisan/node.env",
	}
}

func (p Paths) clusterDir() string   { return filepath.Join(p.StateDir, "cluster") }
func (p Paths) recordFile() string   { return filepath.Join(p.clusterDir(), "cluster.json") }
func (p Paths) authorities() string  { return filepath.Join(p.clusterDir(), "pki") }
func (p Paths) nodePKI() string      { return filepath.Join(p.ConfigDir, "pki") }
func (p Paths) etcdPKI() string      { return filepath.Join(p.EtcdConfig, "pki") }
func (p Paths) etcdEnv() string      { return filepath.Join(p.EtcdConfig, "etcd.env") }
func (p Paths) secretsKey() string   { return filepath.Join(p.HiveConfig, "secrets.key") }
func (p Paths) clusterEnv() string   { return filepath.Join(p.ConfigDir, "cluster.env") }
func (p Paths) nodeCertFile() string { return filepath.Join(p.nodePKI(), "node.crt") }
func (p Paths) nodeKeyFile() string  { return filepath.Join(p.nodePKI(), "node.key") }
func (p Paths) memberFile() string   { return filepath.Join(p.clusterDir(), "member.json") }

// JoinFile is where an operator puts the file add-node made.
func (p Paths) JoinFile() string { return filepath.Join(p.ConfigDir, "join.json") }

// CAFile is the cluster authority's certificate, readable by the OS agent.
func (p Paths) CAFile() string { return filepath.Join(p.nodePKI(), "cluster-ca.crt") }

// Phase is how far creation got.
type Phase string

// Creation phases.
const (
	PhaseCreating Phase = "creating"
	PhaseCreated  Phase = "created"
)

// Record is what the first node remembers about the cluster it created.
type Record struct {
	APIVersion string            `json:"api_version"`
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Node       string            `json:"node"`
	Address    string            `json:"address"`
	Role       v1alpha1.NodeRole `json:"role"`
	MachineID  string            `json:"machine_id"`
	Phase      Phase             `json:"phase"`
	CreatedAt  time.Time         `json:"created_at"`
}

// HiveURL is the API of the cluster's first node.
func (r Record) HiveURL() string { return hiveURL(r.Address) }

// LoadRecord returns the record of the cluster created on this node; a node
// that created none returns an error satisfying errors.Is(err, os.ErrNotExist).
func LoadRecord(p Paths) (Record, error) {
	var r Record
	err := fsutil.ReadJSON(p.recordFile(), &r)
	return r, err
}

// Interrupted returns an error while a cluster creation is unfinished on this
// node: it must not enroll anywhere else then.
func Interrupted(p Paths) error {
	r, err := LoadRecord(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return err
	case r.Phase != PhaseCreated:
		return fmt.Errorf("creation of cluster %s did not finish; run the same create-cluster command again", r.Name)
	}
	return nil
}

// ExpiryWarning describes a node certificate that expires soon, or is empty.
func ExpiryWarning(p Paths, now time.Time) string {
	data, err := os.ReadFile(p.nodeCertFile())
	if err != nil {
		return "" // not a node of a cluster made by create-cluster
	}
	cert, err := pki.Parse(data)
	if err != nil {
		return fmt.Sprintf("cannot read node certificate %s: %v", p.nodeCertFile(), err)
	}
	if cert.NotAfter.Sub(now) < warnBefore {
		return fmt.Sprintf("node certificate %s expires on %s; Hive and etcd stop accepting this node then", p.nodeCertFile(), cert.NotAfter.Format(time.DateOnly))
	}
	return ""
}

// LocalAddress checks that address can be the one other nodes use for this
// host: an IP configured here that is not loopback.
func LocalAddress(address string) error {
	ip := net.ParseIP(address)
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return fmt.Errorf("address %q must be an IP address other nodes can reach", address)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return nil
		}
	}
	return fmt.Errorf("address %s is not configured on this host", address)
}

func validateNode(node string) error {
	if !v1alpha1.ValidName(node) || len(node) > maxNodeName || node == "localhost" {
		return fmt.Errorf("node name %q must be a DNS label of at most %d characters, and not localhost", node, maxNodeName)
	}
	return nil
}

// mkdir creates dir with exactly perm, whatever the umask is.
func mkdir(dir string, perm os.FileMode) error {
	if err := os.MkdirAll(dir, perm); err != nil {
		return err
	}
	return os.Chmod(dir, perm)
}

// nodeMaterial is what every node needs to reach Hive and etcd.
type nodeMaterial struct {
	ca, secretsKey []byte
	node           pki.Pair
	address        string
	etcdEndpoints  []string
}

// etcdMaterial is what an etcd member needs besides its membership.
type etcdMaterial struct {
	node, peer        pki.Pair
	clusterCA, peerCA []byte
}

// install writes the node's certificates, secrets key and Hive settings. It
// never replaces a different secrets key: stored secrets depend on it.
func (p Paths) install(m nodeMaterial) error {
	if err := p.installSecretsKey(m.secretsKey); err != nil {
		return err
	}
	if err := mkdir(p.nodePKI(), 0o755); err != nil {
		return err
	}
	for _, f := range []struct {
		path string
		data []byte
		perm os.FileMode
	}{
		{p.nodeKeyFile(), m.node.Key, 0o600},
		{p.nodeCertFile(), m.node.Cert, 0o644},
		{p.CAFile(), m.ca, 0o644},
		{p.clusterEnv(), p.renderClusterEnv(m), 0o644},
	} {
		if err := fsutil.WriteFileAtomic(f.path, f.data, f.perm); err != nil {
			return err
		}
	}
	return nil
}

// renderClusterEnv is read by podraft-daemon.service. The TLS flags have a
// variable of their own, so overriding PODRAFT_EXTRA_ARGS cannot drop them.
func (p Paths) renderClusterEnv(m nodeMaterial) []byte {
	crt, key := p.nodeCertFile(), p.nodeKeyFile()
	return fmt.Appendf(nil, `# Written by artisan-bootstrap; do not edit. Put this node's own settings in
# /etc/podraft/podraft-daemon.env.
%s%s
PODRAFT_ETCD_CACERT=%s
PODRAFT_ETCD_CERT=%s
PODRAFT_ETCD_KEY=%s
ARTISAN_CLUSTER_ARGS="--node-ip=%s --api-tls-cert-file=%s --api-tls-key-file=%s --api-tls-client-ca-file=%s"
`, etcdEndpointsKey, strings.Join(m.etcdEndpoints, ","), p.CAFile(), crt, key, m.address, crt, key, p.CAFile())
}

// writeShared writes a file etcd can read.
func writeShared(path string, data []byte, share func(path string) error) error {
	if err := fsutil.WriteFileAtomic(path, data, 0o640); err != nil {
		return err
	}
	return share(path)
}

func (p Paths) installSecretsKey(key []byte) error {
	if err := checkSecretsKey(key); err != nil {
		return err
	}
	old, err := os.ReadFile(p.secretsKey())
	switch {
	case err == nil && bytes.Equal(bytes.TrimSpace(old), bytes.TrimSpace(key)):
		return nil
	case err == nil:
		return fmt.Errorf("%s holds another cluster's key; move it away if this node really leaves that cluster", p.secretsKey())
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := mkdir(p.HiveConfig, 0o750); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p.secretsKey(), append(bytes.TrimSpace(key), '\n'), 0o600)
}

// newSecretsKey makes the AES-256 key, base64 encoded, that Hive encrypts
// stored secrets with.
func newSecretsKey() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return []byte(base64.StdEncoding.EncodeToString(key) + "\n"), nil
}

func checkSecretsKey(key []byte) error {
	raw, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(key)))
	if err != nil || len(raw) != 32 {
		return errors.New("the secrets key is not 32 bytes in base64")
	}
	return nil
}
