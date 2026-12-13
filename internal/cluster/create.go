package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/pki"
)

// DefaultAdminToken is where the Hive daemon that starts a cluster writes the
// administrator token it generates.
const DefaultAdminToken = "/var/lib/podraft/bootstrap-admin.token"

// selfTokenTTL bounds the token the first node enrolls itself with.
const selfTokenTTL = 10 * time.Minute

// Systemd is what cluster creation asks of systemd.
type Systemd interface {
	// Active reports whether a unit is running or starting.
	Active(ctx context.Context, unit string) bool
	// Start starts units without enabling them.
	Start(ctx context.Context, units ...string) error
}

// Admin is the Hive API as an administrator sees it.
type Admin interface {
	Healthy(ctx context.Context) error
	EnrolledNode(ctx context.Context, node string) (*hiveclient.EnrolledNode, error)
	Decommission(ctx context.Context, node string) error
	CreateEnrollmentToken(ctx context.Context, node string, role v1alpha1.NodeRole, ttl time.Duration) (string, error)
}

// Connect returns the enrollment and the administrator's view of a Hive.
type Connect func(url, caFile, tokenFile string) (bootstrap.Enroller, Admin, error)

// Creator starts a new cluster on this node.
type Creator struct {
	Paths Paths
	// Name names the cluster. Node must repeat this host's node name, so the
	// same command copied to another machine fails there.
	Name, Node, Address string
	Role                v1alpha1.NodeRole
	// HostNode is this host's node name.
	HostNode string
	Systemd  Systemd
	// Bootstrap enrolls this node and starts its role's services. Create sets
	// its Hive address, trust and token.
	Bootstrap *bootstrap.Bootstrapper
	Connect   Connect
	// ShareWithEtcd lets the etcd user read a file or directory.
	ShareWithEtcd func(path string) error
	// OpenPorts admits TCP ports on the host's firewall.
	OpenPorts    func(ctx context.Context, address string, ports ...string) error
	LocalAddress func(address string) error
	// AdminToken is the file holding the administrator's token.
	AdminToken string
	// Timeout bounds the wait for Hive to come up; Poll is the retry interval.
	Timeout, Poll time.Duration
	Now           func() time.Time
	Logf          func(format string, args ...any)
}

func (c *Creator) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Creator) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

// Create starts the cluster, or continues an interrupted creation.
func (c *Creator) Create(ctx context.Context) (Record, error) {
	rec, err := c.admit(ctx)
	if err != nil {
		return Record{}, err
	}
	c.logf("creating cluster %s on %s (%s)", rec.Name, rec.Node, rec.Address)
	if err := c.prepare(rec); err != nil {
		return Record{}, err
	}

	c.logf("starting etcd and the Hive daemon")
	if err := c.Systemd.Start(ctx, "etcd.service"); err != nil {
		return Record{}, fmt.Errorf("start etcd (see journalctl -u etcd): %w", err)
	}
	if err := c.Systemd.Start(ctx, "podraft-daemon.service"); err != nil {
		return Record{}, fmt.Errorf("start the Hive daemon (see journalctl -u podraft-daemon): %w", err)
	}
	if err := c.enroll(ctx, rec); err != nil {
		return Record{}, err
	}
	if err := c.OpenPorts(ctx, rec.Address, hivePort, etcdClientPort); err != nil {
		return Record{}, fmt.Errorf("open the firewall: %w", err)
	}
	rec.Phase = PhaseCreated
	if err := fsutil.WriteJSONAtomic(c.Paths.recordFile(), rec, 0o600); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// admit decides whether this node may create the cluster, and records the
// intent before anything else changes.
func (c *Creator) admit(ctx context.Context) (Record, error) {
	switch {
	case !v1alpha1.ValidName(c.Name):
		return Record{}, fmt.Errorf("cluster name %q must be a DNS label", c.Name)
	case c.Role != v1alpha1.RoleControlPlane && c.Role != v1alpha1.RoleCombined:
		return Record{}, fmt.Errorf("the first node must be %s or %s, not %q", v1alpha1.RoleControlPlane, v1alpha1.RoleCombined, c.Role)
	case c.Node != c.HostNode:
		return Record{}, fmt.Errorf("this host is node %q, not %q: run the command on the node it names", c.HostNode, c.Node)
	}
	if err := validateNode(c.Node); err != nil {
		return Record{}, err
	}
	if err := c.LocalAddress(c.Address); err != nil {
		return Record{}, err
	}
	mid, err := c.Bootstrap.Info.MachineID()
	if err != nil {
		return Record{}, err
	}

	rec, err := LoadRecord(c.Paths)
	resuming := false
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Record{}, err
	case rec.Phase == PhaseCreated:
		return Record{}, fmt.Errorf("this node already created cluster %s on %s", rec.Name, rec.CreatedAt.Format(time.DateOnly))
	case rec.MachineID != mid:
		return Record{}, fmt.Errorf("the unfinished creation of cluster %s belongs to machine %s, this is %s (cloned disk?)", rec.Name, rec.MachineID, mid)
	case rec.Name != c.Name || rec.Node != c.Node || rec.Address != c.Address || rec.Role != c.Role:
		return Record{}, fmt.Errorf("an unfinished creation used --name %s --node %s --address %s --role %s; repeat it with those", rec.Name, rec.Node, rec.Address, rec.Role)
	default:
		resuming = true
	}

	found, err := c.conflicts(ctx, resuming)
	if err != nil {
		return Record{}, err
	}
	if len(found) > 0 {
		return Record{}, fmt.Errorf("refusing to create a cluster on this node:\n  - %s", strings.Join(found, "\n  - "))
	}
	if problems := c.Bootstrap.Preflight(); len(problems) > 0 {
		return Record{}, fmt.Errorf("preflight failed: %s", strings.Join(problems, "; "))
	}
	if resuming {
		c.logf("continuing the creation of cluster %s", rec.Name)
		return rec, nil
	}

	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return Record{}, err
	}
	rec = Record{
		APIVersion: v1alpha1.APIVersion, ID: c.Name + "-" + hex.EncodeToString(id), Name: c.Name, Node: c.Node,
		Address: c.Address, Role: c.Role, MachineID: mid, Phase: PhaseCreating, CreatedAt: c.now(),
	}
	if err := mkdir(c.Paths.clusterDir(), 0o700); err != nil {
		return Record{}, err
	}
	return rec, fsutil.WriteJSONAtomic(c.Paths.recordFile(), rec, 0o600)
}

// conflicts lists what shows that this node belongs, or is about to belong,
// to a cluster. When resuming, what creation itself makes is expected.
func (c *Creator) conflicts(ctx context.Context, resuming bool) ([]string, error) {
	p := c.Paths
	var found []string
	for _, f := range []struct {
		path, why string
		ours      bool // made by creation itself
	}{
		{filepath.Join(p.StateDir, "quarantine.json"), "the node is quarantined; resolve that first", false},
		{p.TokenFile, "the node is provisioned to join a cluster", false},
		{p.JoinFile(), "the node is provisioned to join a cluster", false},
		{filepath.Join(p.StateDir, "enrollment.json"), "the node is already enrolled", true},
		{p.etcdEnv(), "an etcd membership is configured", true},
		{p.secretsKey(), "holds the secrets key of another cluster", true},
		{p.clusterEnv(), "the node is configured for a cluster", true},
		{p.NodeEnv, "the node is configured for a cluster", true},
	} {
		if resuming && f.ours {
			continue
		}
		_, err := os.Lstat(f.path)
		if err == nil {
			found = append(found, f.path+": "+f.why)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if resuming {
		return found, nil
	}
	used, err := holdsData(p.EtcdData)
	if err != nil {
		return nil, err
	}
	if used {
		found = append(found, p.EtcdData+": holds etcd data")
	}
	for _, u := range []string{"etcd.service", "podraft-daemon.service"} {
		if c.Systemd.Active(ctx, u) {
			found = append(found, u+" is running")
		}
	}
	return found, nil
}

// prepare writes keys, certificates and settings. Whatever an interrupted run
// already made is kept.
func (c *Creator) prepare(rec Record) error {
	p := c.Paths
	for dir, perm := range map[string]os.FileMode{p.authorities(): 0o700, p.nodePKI(): 0o755, p.etcdPKI(): 0o750} {
		if err := mkdir(dir, perm); err != nil {
			return err
		}
	}
	clusterCA, err := ensurePair(p.authorities(), "cluster-ca", func() (pki.Pair, error) {
		return pki.NewCA("Artisan cluster "+rec.ID, c.now())
	})
	if err != nil {
		return err
	}
	peerCA, err := ensurePair(p.authorities(), "etcd-peer-ca", func() (pki.Pair, error) {
		return pki.NewCA("Artisan etcd peers "+rec.ID, c.now())
	})
	if err != nil {
		return err
	}
	node, err := ensurePair(p.nodePKI(), "node", func() (pki.Pair, error) {
		return pki.IssueNode(clusterCA, rec.Node, rec.Address, c.now())
	})
	if err != nil {
		return err
	}
	peer, err := ensurePair(p.etcdPKI(), "peer", func() (pki.Pair, error) {
		return pki.IssueNode(peerCA, rec.Node, rec.Address, c.now())
	})
	if err != nil {
		return err
	}

	key, err := os.ReadFile(p.secretsKey())
	if errors.Is(err, os.ErrNotExist) {
		key, err = newSecretsKey()
	}
	if err != nil {
		return err
	}
	if err := p.install(nodeMaterial{
		ca: clusterCA.Cert, secretsKey: key, node: node, address: rec.Address, etcdEndpoints: []string{clientURL(rec.Address)},
	}); err != nil {
		return err
	}

	if err := p.installEtcdPKI(etcdMaterial{node: node, clusterCA: clusterCA.Cert, peer: peer, peerCA: peerCA.Cert}, c.ShareWithEtcd); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(p.etcdEnv(), p.renderEtcdEnv(etcdMember{
		node: rec.Node, address: rec.Address, clusterID: rec.ID, initial: rec.Node + "=" + peerURL(rec.Address), state: "new",
	}), 0o644); err != nil {
		return err
	}
	return bootstrap.WriteNodeEnv(p.NodeEnv, rec.Node, rec.Role)
}

// ensurePair returns the pair dir/name.{crt,key}, making it when either half
// is missing.
func ensurePair(dir, name string, issue func() (pki.Pair, error)) (pki.Pair, error) {
	pair, err := readPair(dir, name)
	if !errors.Is(err, os.ErrNotExist) {
		return pair, err
	}
	if pair, err = issue(); err != nil {
		return pki.Pair{}, err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(dir, name+".key"), pair.Key, 0o600); err != nil {
		return pki.Pair{}, err
	}
	return pair, fsutil.WriteFileAtomic(filepath.Join(dir, name+".crt"), pair.Cert, 0o644)
}

func readPair(dir, name string) (pki.Pair, error) {
	cert, err := os.ReadFile(filepath.Join(dir, name+".crt"))
	if err != nil {
		return pki.Pair{}, err
	}
	key, err := os.ReadFile(filepath.Join(dir, name+".key"))
	return pki.Pair{Cert: cert, Key: key}, err
}

// enroll gives this node its identity through its own Hive, the way every
// other node gets one, and starts its role's services.
func (c *Creator) enroll(ctx context.Context, rec Record) error {
	b := c.Bootstrap
	b.Node, b.HiveURL, b.CAFile, b.AllowInsecure, b.Interactive = rec.Node, rec.HiveURL(), c.Paths.CAFile(), false, true
	if _, err := bootstrap.LoadEnrollment(b.StateDir); errors.Is(err, os.ErrNotExist) {
		pub, err := b.EnsureKey()
		if err != nil {
			return err
		}
		c.logf("waiting for Hive at %s", rec.HiveURL())
		if err := c.selfToken(ctx, rec, pub); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := b.Run(ctx); err != nil {
		return fmt.Errorf("enroll this node: %w", err)
	}
	return nil
}

// errFatal marks failures that waiting does not fix.
var errFatal = errors.New("cannot continue")

// selfToken waits for Hive and issues the token this node enrolls with.
func (c *Creator) selfToken(ctx context.Context, rec Record, publicKey string) error {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	for {
		err := c.trySelfToken(ctx, rec, publicKey)
		if err == nil || errors.Is(err, errFatal) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("hive did not come up within %s (see journalctl -u podraft-daemon): %w", c.Timeout, err)
		case <-time.After(c.Poll):
		}
	}
}

func (c *Creator) trySelfToken(ctx context.Context, rec Record, publicKey string) error {
	enroller, admin, err := c.Connect(rec.HiveURL(), c.Paths.CAFile(), c.AdminToken)
	if err != nil {
		return err // the daemon has not written the administrator token yet
	}
	if err := admin.Healthy(ctx); err != nil {
		return err
	}
	known, err := admin.EnrolledNode(ctx, rec.Node)
	if errors.Is(err, hiveclient.ErrUnauthorized) {
		return fmt.Errorf("%w: hive refused the administrator token in %s: %w", errFatal, c.AdminToken, err)
	}
	if err != nil {
		return err
	}
	if known != nil {
		// An interrupted run enrolled this node but never stored the reply.
		if known.MachineID != rec.MachineID || known.PublicKey != publicKey {
			return fmt.Errorf("%w: hive knows node %s as machine %s", errFatal, rec.Node, known.MachineID)
		}
		c.logf("replacing the identity an interrupted run left behind")
		if err := admin.Decommission(ctx, rec.Node); err != nil {
			return err
		}
	}
	token, err := admin.CreateEnrollmentToken(ctx, rec.Node, rec.Role, selfTokenTTL)
	if err != nil {
		return err
	}
	c.Bootstrap.Hive, c.Bootstrap.Token = enroller, token
	return nil
}
