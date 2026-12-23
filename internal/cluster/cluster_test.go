package cluster

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/pki"
)

type fakeInfo struct{ mid string }

func (f *fakeInfo) MachineID() (string, error) {
	if f.mid == "" {
		return "", errors.New("no machine id")
	}
	return f.mid, nil
}
func (f *fakeInfo) SystemUUID() string        { return "" }
func (f *fakeInfo) OSVersion() string         { return "0.1.0" }
func (f *fakeInfo) SELinuxEnforcing() bool    { return true }
func (f *fakeInfo) CPUFlags() map[string]bool { return nil }

// fakeHive enrolls like Hive: one-time tokens, one enrollment per node.
type fakeHive struct {
	nodes     map[string]hiveclient.EnrolledNode
	tokens    map[string]string // token -> node/role
	issued    int
	down      int // calls to Healthy that still fail
	denyAdmin bool
	loseReply bool // the next enrollment succeeds but its answer is lost
}

func (h *fakeHive) Healthy(context.Context) error {
	if h.down > 0 {
		h.down--
		return errors.New("connection refused")
	}
	return nil
}

func (h *fakeHive) EnrolledNode(_ context.Context, node string) (*hiveclient.EnrolledNode, error) {
	if h.denyAdmin {
		return nil, hiveclient.ErrUnauthorized
	}
	if n, ok := h.nodes[node]; ok {
		return &n, nil
	}
	return nil, nil
}

func (h *fakeHive) Decommission(_ context.Context, node string) error {
	delete(h.nodes, node)
	return nil
}

func (h *fakeHive) CreateEnrollmentToken(_ context.Context, node string, role v1alpha1.NodeRole, ttl time.Duration) (string, error) {
	if ttl < time.Minute {
		return "", errors.New("ttl too short")
	}
	h.issued++
	token := "aet." + strings.Repeat("x", h.issued)
	h.tokens[token] = node + "/" + string(role)
	return token, nil
}

func (h *fakeHive) Enroll(_ context.Context, r v1alpha1.EnrollmentRequest) (v1alpha1.EnrollmentResponse, error) {
	node, role, _ := strings.Cut(h.tokens[r.Token], "/")
	if node != r.Node {
		return v1alpha1.EnrollmentResponse{}, bootstrap.ErrUnauthorized
	}
	if _, ok := h.nodes[node]; ok {
		return v1alpha1.EnrollmentResponse{}, errors.New("409 already enrolled")
	}
	delete(h.tokens, r.Token)
	h.nodes[node] = hiveclient.EnrolledNode{Node: node, MachineID: r.MachineID, PublicKey: r.PublicKey}
	if h.loseReply {
		h.loseReply = false
		return v1alpha1.EnrollmentResponse{}, errors.New("connection reset")
	}
	return v1alpha1.EnrollmentResponse{Node: node, Role: v1alpha1.NodeRole(role), ServiceAccount: "artisan-node-" + node, Token: "psa.x.y", EnrolledAt: time.Now()}, nil
}

type fakeSystemd struct {
	active           map[string]bool
	started, enabled []string
	failStart        string
}

func (s *fakeSystemd) Active(_ context.Context, u string) bool { return s.active[u] }
func (s *fakeSystemd) Start(_ context.Context, units ...string) error {
	if slices.Contains(units, s.failStart) {
		return errors.New("unit failed")
	}
	s.started = append(s.started, units...)
	return nil
}
func (s *fakeSystemd) EnableNow(_ context.Context, units ...string) error {
	s.enabled = append(s.enabled, units...)
	return nil
}

// host is one fake machine.
type host struct {
	c     *Creator
	hive  *fakeHive
	etcd  *fakeEtcd
	sd    *fakeSystemd
	info  *fakeInfo
	ports []string
	// shared are the files given to the etcd user.
	shared []string
}

func testPaths(dir string) Paths {
	etc := filepath.Join(dir, "etc")
	return Paths{
		StateDir: filepath.Join(dir, "var", "artisan"), ConfigDir: filepath.Join(etc, "artisan"),
		EtcdConfig: filepath.Join(etc, "etcd"), EtcdData: filepath.Join(dir, "var", "etcd"), HiveConfig: filepath.Join(etc, "podraft"),
		TokenFile: filepath.Join(etc, "artisan", "enrollment.token"), NodeEnv: filepath.Join(etc, "artisan", "node.env"),
	}
}

func newHive() *fakeHive {
	return &fakeHive{nodes: map[string]hiveclient.EnrolledNode{}, tokens: map[string]string{}}
}

func (h *fakeHive) connect(string, string, string) (bootstrap.Enroller, Admin, error) {
	return h, h, nil
}

func newHost(t *testing.T) *host {
	t.Helper()
	p := testPaths(t.TempDir())
	for _, d := range []string{p.StateDir, p.ConfigDir, p.EtcdConfig, p.EtcdData, p.HiveConfig} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h := &host{hive: newHive(), etcd: newEtcd(), sd: &fakeSystemd{active: map[string]bool{}}, info: &fakeInfo{mid: strings.Repeat("a", 32)}}
	h.c = &Creator{
		Paths: p, Name: "prod", Node: "cp-1", Address: "198.19.7.11", Role: v1alpha1.RoleControlPlane, HostNode: "cp-1",
		Systemd: h.sd, Connect: h.hive.connect,
		Bootstrap:     &bootstrap.Bootstrapper{Node: "cp-1", StateDir: p.StateDir, TokenFile: p.TokenFile, NodeEnv: p.NodeEnv, Systemd: h.sd, Info: h.info, RequireSELinux: true},
		ShareWithEtcd: func(path string) error { h.shared = append(h.shared, filepath.Base(path)); return nil },
		OpenPorts: func(_ context.Context, _ string, ports ...string) error {
			h.ports = append(h.ports, ports...)
			return nil
		},
		LocalAddress: func(string) error { return nil }, Timeout: 5 * time.Second, Poll: time.Millisecond,
	}
	return h
}

func (h *host) create(t *testing.T) Record {
	t.Helper()
	rec, err := h.c.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tree returns every file below dir with its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out[path] = read(t, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCreate(t *testing.T) {
	h := newHost(t)
	h.hive.down = 3 // Hive needs a moment to come up
	rec := h.create(t)
	p := h.c.Paths
	if rec.Phase != PhaseCreated || !strings.HasPrefix(rec.ID, "prod-") || rec.HiveURL() != "https://198.19.7.11:7480" {
		t.Fatalf("record = %+v", rec)
	}

	e, err := bootstrap.LoadEnrollment(p.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if e.Node != "cp-1" || e.Role != v1alpha1.RoleControlPlane || e.HiveURL != rec.HiveURL() || e.CAFile != p.CAFile() || e.AllowInsecure {
		t.Errorf("enrollment = %+v", e)
	}
	if len(h.hive.tokens) != 0 {
		t.Errorf("unused enrollment tokens: %v", h.hive.tokens)
	}
	if want := []string{"etcd.service", "podraft-daemon.service"}; !reflect.DeepEqual(h.sd.started, want) {
		t.Errorf("started %v", h.sd.started)
	}
	if want := []string{"artisan-os-agent.service", "etcd.service", "podraft-daemon.service"}; !reflect.DeepEqual(h.sd.enabled, want) {
		t.Errorf("enabled %v", h.sd.enabled)
	}
	if !reflect.DeepEqual(h.ports, []string{"7480", "2379"}) {
		t.Errorf("ports %v: the peer port stays closed until etcd grows", h.ports)
	}

	// Certificates: the node certificate chains to the cluster CA, the peer
	// certificate only to the peer CA.
	node, err := readPair(p.nodePKI(), "node")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := readPair(p.etcdPKI(), "peer")
	if err != nil {
		t.Fatal(err)
	}
	clusterCA, peerCA := []byte(read(t, p.CAFile())), []byte(read(t, filepath.Join(p.etcdPKI(), "peer-ca.crt")))
	now := time.Now()
	if err := pki.VerifyNode(clusterCA, node, "cp-1", "198.19.7.11", now); err != nil {
		t.Error(err)
	}
	if err := pki.VerifyNode(peerCA, peer, "cp-1", "198.19.7.11", now); err != nil {
		t.Error(err)
	}
	if pki.VerifyNode(peerCA, node, "cp-1", "198.19.7.11", now) == nil {
		t.Error("the peer CA accepts a node certificate")
	}
	for _, f := range []string{"server.key", "peer.key", "client-ca.crt", "peer-ca.crt"} {
		if !slices.Contains(h.shared, f) {
			t.Errorf("etcd cannot read %s", f)
		}
	}
	if err := checkSecretsKey([]byte(read(t, p.secretsKey()))); err != nil {
		t.Error(err)
	}

	etcd, hive := read(t, p.etcdEnv()), read(t, p.clusterEnv())
	for _, want := range []string{
		"ETCD_LISTEN_CLIENT_URLS=https://198.19.7.11:2379,https://127.0.0.1:2379\n", "ETCD_CLIENT_CERT_AUTH=true\n", "ETCD_PEER_CLIENT_CERT_AUTH=true\n",
		"ETCD_INITIAL_CLUSTER=cp-1=https://198.19.7.11:2380\n", "ETCD_INITIAL_CLUSTER_STATE=new\n", "ETCD_INITIAL_CLUSTER_TOKEN=" + rec.ID + "\n",
	} {
		if !strings.Contains(etcd, want) {
			t.Errorf("etcd.env lacks %q:\n%s", want, etcd)
		}
	}
	if strings.Contains(etcd+hive, "http://") {
		t.Error("plaintext endpoint configured")
	}
	if !strings.Contains(hive, "PODRAFT_ETCD_ENDPOINTS=https://198.19.7.11:2379\n") || !strings.Contains(hive, `ARTISAN_CLUSTER_ARGS="--node-ip=198.19.7.11 --api-tls-cert-file=`) {
		t.Errorf("cluster.env:\n%s", hive)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{
			p.authorities(): 0o700, filepath.Join(p.authorities(), "cluster-ca.key"): 0o600, p.secretsKey(): 0o600,
			filepath.Join(p.nodePKI(), "node.key"): 0o600, p.CAFile(): 0o644, p.nodePKI(): 0o755, filepath.Join(p.etcdPKI(), "server.key"): 0o640,
		} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %v", path, info.Mode().Perm(), err, want)
			}
		}
	}

	// A second cluster is refused and changes nothing.
	before := tree(t, filepath.Dir(p.ConfigDir))
	if _, err := h.c.Create(context.Background()); err == nil || !strings.Contains(err.Error(), "already created cluster prod") {
		t.Fatalf("second create: %v", err)
	}
	if !reflect.DeepEqual(before, tree(t, filepath.Dir(p.ConfigDir))) {
		t.Error("a refused create changed files")
	}
	if err := Interrupted(p); err != nil {
		t.Error(err)
	}
}

func TestCreateRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(t *testing.T, h *host)
		want  string
	}{
		"enrolled":        {func(t *testing.T, h *host) { write(t, filepath.Join(h.c.Paths.StateDir, "enrollment.json"), "{}") }, "already enrolled"},
		"quarantined":     {func(t *testing.T, h *host) { write(t, filepath.Join(h.c.Paths.StateDir, "quarantine.json"), "{}") }, "quarantined"},
		"enroll token":    {func(t *testing.T, h *host) { write(t, h.c.Paths.TokenFile, "aet.x") }, "provisioned to join"},
		"join file":       {func(t *testing.T, h *host) { write(t, h.c.Paths.JoinFile(), "{}") }, "provisioned to join"},
		"etcd data":       {func(t *testing.T, h *host) { write(t, filepath.Join(h.c.Paths.EtcdData, "member", "snap", "db"), "x") }, "holds etcd data"},
		"etcd configured": {func(t *testing.T, h *host) { write(t, h.c.Paths.etcdEnv(), "ETCD_NAME=x") }, "etcd membership"},
		"secrets key":     {func(t *testing.T, h *host) { write(t, h.c.Paths.secretsKey(), "x") }, "secrets key"},
		"node env":        {func(t *testing.T, h *host) { write(t, h.c.Paths.NodeEnv, "x") }, "configured for a cluster"},
		"cluster env":     {func(t *testing.T, h *host) { write(t, h.c.Paths.clusterEnv(), "x") }, "configured for a cluster"},
		"etcd running":    {func(_ *testing.T, h *host) { h.sd.active["etcd.service"] = true }, "etcd.service is running"},
		"hive running":    {func(_ *testing.T, h *host) { h.sd.active["podraft-daemon.service"] = true }, "podraft-daemon.service is running"},
		"other host":      {func(_ *testing.T, h *host) { h.c.HostNode = "cp-2" }, "run the command on the node it names"},
		"unnamed host":    {func(_ *testing.T, h *host) { h.c.Node, h.c.HostNode = "localhost", "localhost" }, "not localhost"},
		"worker role":     {func(_ *testing.T, h *host) { h.c.Role = v1alpha1.RoleWorker }, "first node must be"},
		"cluster name":    {func(_ *testing.T, h *host) { h.c.Name = "Not A Name" }, "DNS label"},
		"foreign address": {func(_ *testing.T, h *host) { h.c.LocalAddress = LocalAddress; h.c.Address = "203.0.113.7" }, "not configured on this host"},
		"preflight":       {func(_ *testing.T, h *host) { h.c.Bootstrap.NotBefore = time.Now().Add(time.Hour) }, "preflight failed"},
		"no machine id":   {func(_ *testing.T, h *host) { h.info.mid = "" }, "machine id"},
		"corrupt record":  {func(t *testing.T, h *host) { write(t, h.c.Paths.recordFile(), "{") }, "decode"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			tc.setup(t, h)
			root := filepath.Dir(filepath.Dir(h.c.Paths.ConfigDir))
			before := tree(t, root)
			_, err := h.c.Create(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if !reflect.DeepEqual(before, tree(t, root)) || len(h.sd.started)+len(h.sd.enabled)+len(h.ports)+h.hive.issued != 0 {
				t.Error("a refused create changed the node")
			}
		})
	}
}

// Every step may be the one that is interrupted; the next run must finish with
// the keys the first one made.
func TestCreateResumes(t *testing.T) {
	boom := errors.New("interrupted")
	for name, tc := range map[string]struct{ breakIt, repair func(h *host) }{
		"sharing with etcd": {
			func(h *host) { h.c.ShareWithEtcd = func(string) error { return boom } },
			func(h *host) { h.c.ShareWithEtcd = func(string) error { return nil } },
		},
		"starting etcd": {func(h *host) { h.sd.failStart = "etcd.service" }, func(h *host) { h.sd.failStart = "" }},
		"starting hive": {func(h *host) { h.sd.failStart = "podraft-daemon.service" }, func(h *host) { h.sd.failStart = "" }},
		"waiting for hive": {
			func(h *host) { h.hive.down, h.c.Timeout = 1<<30, 20*time.Millisecond },
			func(h *host) { h.hive.down, h.c.Timeout = 0, 5*time.Second },
		},
		"admin token refused": {func(h *host) { h.hive.denyAdmin = true }, func(h *host) { h.hive.denyAdmin = false }},
		"enrollment reply":    {func(h *host) { h.hive.loseReply = true }, func(*host) {}},
		"firewall": {
			func(h *host) {
				h.c.OpenPorts = func(context.Context, string, ...string) error { return boom }
			},
			func(h *host) { h.c.OpenPorts = func(context.Context, string, ...string) error { return nil } },
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			tc.breakIt(h)
			if _, err := h.c.Create(context.Background()); err == nil {
				t.Fatal("want an interrupted creation")
			}
			p := h.c.Paths
			if _, err := os.Stat(filepath.Join(p.StateDir, "quarantine.json")); err == nil {
				t.Fatal("a failed creation quarantined the node")
			}
			if err := Interrupted(p); err == nil {
				t.Fatal("the service would not know that creation is unfinished")
			}
			keys := tree(t, p.authorities())
			secret, _ := os.ReadFile(p.secretsKey())
			first, err := LoadRecord(p)
			if err != nil {
				t.Fatal(err)
			}

			// With other arguments, or on a cloned disk, it must not continue.
			h.c.Address = "198.19.7.99"
			if _, err := h.c.Create(context.Background()); err == nil || !strings.Contains(err.Error(), "--address 198.19.7.11") {
				t.Fatalf("other arguments: %v", err)
			}
			h.c.Address, h.info.mid = "198.19.7.11", strings.Repeat("b", 32)
			if _, err := h.c.Create(context.Background()); err == nil || !strings.Contains(err.Error(), "cloned disk") {
				t.Fatalf("cloned disk: %v", err)
			}
			h.info.mid = strings.Repeat("a", 32)

			tc.repair(h)
			write(t, filepath.Join(p.EtcdData, "member", "db"), "our own data")
			h.sd.active["etcd.service"] = true
			rec := h.create(t)
			if rec.ID != first.ID || !reflect.DeepEqual(keys, tree(t, p.authorities())) {
				t.Error("resuming replaced the cluster's identity")
			}
			if len(secret) > 0 && string(secret) != read(t, p.secretsKey()) {
				t.Error("resuming replaced the secrets key")
			}
		})
	}
}

func TestResumeStillRefusesJoinMaterial(t *testing.T) {
	h := newHost(t)
	h.sd.failStart = "etcd.service"
	if _, err := h.c.Create(context.Background()); err == nil {
		t.Fatal("want failure")
	}
	h.sd.failStart = ""
	write(t, h.c.Paths.TokenFile, "aet.x")
	if _, err := h.c.Create(context.Background()); err == nil || !strings.Contains(err.Error(), "provisioned to join") {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateDoesNotTakeOverAnotherMachine(t *testing.T) {
	h := newHost(t)
	h.hive.nodes["cp-1"] = hiveclient.EnrolledNode{Node: "cp-1", MachineID: strings.Repeat("c", 32), PublicKey: "k"}
	if _, err := h.c.Create(context.Background()); err == nil || !strings.Contains(err.Error(), "hive knows node cp-1") {
		t.Fatalf("err = %v", err)
	}
	if len(h.hive.nodes) != 1 {
		t.Fatal("decommissioned a node that is not this one")
	}
}

// addWorker creates a cluster, adds worker-1 and returns the first node and
// the join file's path.
func addWorker(t *testing.T) (*host, *NodeAdder) {
	t.Helper()
	h := newHost(t)
	h.create(t)
	return h, adder(t, h, "worker-1", "198.19.7.21", v1alpha1.RoleWorker)
}

func adder(t *testing.T, h *host, node, address string, role v1alpha1.NodeRole) *NodeAdder {
	return &NodeAdder{
		Paths: h.c.Paths, Node: node, Address: address, Role: role, TTL: time.Hour,
		Out: filepath.Join(t.TempDir(), node+".json"), Connect: h.hive.connect,
		Etcd: h.etcd, OpenPorts: h.c.OpenPorts, Logf: t.Logf,
	}
}

func TestAddNodeAndJoin(t *testing.T) {
	h, a := addWorker(t)
	if err := a.Add(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw := read(t, a.Out)
	for name, secret := range tree(t, h.c.Paths.authorities()) {
		if strings.HasSuffix(name, ".key") && strings.Contains(raw, strings.Split(secret, "\n")[1]) {
			t.Errorf("the join file carries %s", name)
		}
	}
	if strings.Contains(raw, "peer") {
		t.Error("a worker got etcd peer material")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(a.Out); info.Mode().Perm() != 0o600 {
			t.Errorf("join file mode %v", info.Mode())
		}
	}

	// The worker.
	p := testPaths(t.TempDir())
	write(t, p.JoinFile(), raw)
	var opened []string
	j := &Joiner{
		Paths: p, HostNode: "localhost", LocalAddress: func(string) error { return errors.New("no address yet") },
		OpenPorts: func(_ context.Context, _ string, ports ...string) error {
			opened = append(opened, ports...)
			return nil
		},
	}
	if _, err := j.Install(context.Background()); err == nil || !strings.Contains(err.Error(), "is for node worker-1") {
		t.Fatalf("unnamed host: %v", err)
	}
	j.HostNode = "worker-1"
	if _, err := j.Install(context.Background()); err == nil || !strings.Contains(err.Error(), "no address yet") {
		t.Fatalf("host without its address: %v", err)
	}
	if _, err := os.Stat(p.secretsKey()); err == nil {
		t.Fatal("a refused join file was installed")
	}
	j.LocalAddress = func(string) error { return nil }
	var file *Join
	for range 2 { // a retry installs the same again
		var err error
		if file, err = j.Install(context.Background()); err != nil || file == nil {
			t.Fatalf("install: %v %v", file, err)
		}
	}
	if read(t, p.secretsKey()) != read(t, h.c.Paths.secretsKey()) || read(t, p.CAFile()) != read(t, h.c.Paths.CAFile()) {
		t.Error("secrets key or CA differ between the nodes")
	}
	env := read(t, p.clusterEnv())
	if !strings.Contains(env, "PODRAFT_ETCD_ENDPOINTS=https://198.19.7.11:2379\n") || !strings.Contains(env, "--node-ip=198.19.7.21 ") {
		t.Errorf("cluster.env:\n%s", env)
	}
	if !reflect.DeepEqual(opened, []string{"7480", "7480"}) {
		t.Errorf("opened %v", opened)
	}

	b := &bootstrap.Bootstrapper{
		Node: "worker-1", HiveURL: file.HiveURL, CAFile: p.CAFile(), Token: file.Token, StateDir: p.StateDir, TokenFile: p.TokenFile,
		NodeEnv: p.NodeEnv, Hive: h.hive, Info: &fakeInfo{mid: strings.Repeat("d", 32)},
	}
	e, err := b.Run(context.Background())
	if err != nil || e.Role != v1alpha1.RoleWorker {
		t.Fatalf("enroll: %+v %v", e, err)
	}
	if err := j.Discard(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.JoinFile()); !errors.Is(err, os.ErrNotExist) {
		t.Error("the join file is still there")
	}
	if file, err := j.Install(context.Background()); file != nil || err != nil {
		t.Errorf("without a join file: %v %v", file, err)
	}
	if err := j.Discard(e); err != nil {
		t.Error(err)
	}
	// One for another cluster is kept and reported.
	write(t, p.JoinFile(), strings.Replace(raw, "https://198.19.7.11:7480", "https://198.19.15.9:7480", 1))
	if err := j.Discard(e); err == nil {
		t.Error("another cluster's join file was accepted")
	}

	// Already enrolled now.
	a.Out += ".2"
	if err := a.Add(context.Background()); err == nil || !strings.Contains(err.Error(), "already enrolled") {
		t.Errorf("second add: %v", err)
	}
}

func TestAddNodeRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(h *host, a *NodeAdder)
		want   string
	}{
		"bad role":  {func(_ *host, a *NodeAdder) { a.Role = "boss" }, "must be worker, operator, control-plane or combined"},
		"etcd down": {func(h *host, _ *NodeAdder) { h.etcd.running = nil }, "list etcd members"},
		"lost member": {func(h *host, a *NodeAdder) {
			a.Role = v1alpha1.RoleControlPlane
			h.etcd.join(a.Node, a.Address)
		}, "already an etcd member"},
		"member's name": {func(h *host, a *NodeAdder) {
			a.Role = v1alpha1.RoleCombined
			h.etcd.join(a.Node, "198.19.7.99")
		}, "already has a member named worker-1"},
		"member's address": {func(h *host, a *NodeAdder) {
			a.Role = v1alpha1.RoleControlPlane
			h.etcd.join("cp-9", a.Address)
		}, "belongs to etcd member cp-9"},
		"firewall": {func(_ *host, a *NodeAdder) {
			a.Role = v1alpha1.RoleControlPlane
			a.OpenPorts = func(context.Context, string, ...string) error { return errors.New("no firewalld") }
		}, "open the firewall"},
		"bad name":      {func(_ *host, a *NodeAdder) { a.Node = "Worker_1" }, "DNS label"},
		"long name":     {func(_ *host, a *NodeAdder) { a.Node = strings.Repeat("w", 51) }, "at most 50"},
		"bad address":   {func(_ *host, a *NodeAdder) { a.Address = "worker-1" }, "IP address"},
		"own name":      {func(_ *host, a *NodeAdder) { a.Node = "cp-1" }, "is this node"},
		"own address":   {func(_ *host, a *NodeAdder) { a.Address = "198.19.7.11" }, "is this node"},
		"hive refuses":  {func(h *host, _ *NodeAdder) { h.hive.denyAdmin = true }, "rejected"},
		"token refused": {func(_ *host, a *NodeAdder) { a.TTL = time.Second }, "ttl too short"},
		"no cluster":    {func(_ *host, a *NodeAdder) { a.Paths.StateDir = filepath.Join(a.Paths.StateDir, "x") }, "no cluster was created"},
		"unfinished": {func(h *host, a *NodeAdder) {
			rec, _ := LoadRecord(a.Paths)
			rec.Phase = PhaseCreating
			_ = fsutil.WriteJSONAtomic(h.c.Paths.recordFile(), rec, 0o600)
		}, "did not finish"},
	} {
		t.Run(name, func(t *testing.T) {
			h, a := addWorker(t)
			tc.change(h, a)
			if err := a.Add(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(a.Out); !errors.Is(err, os.ErrNotExist) {
				t.Error("left a join file behind")
			}
		})
	}
	_, a := addWorker(t)
	write(t, a.Out, "keep me")
	if err := a.Add(context.Background()); err == nil || read(t, a.Out) != "keep me" {
		t.Fatalf("an existing file was overwritten: %v", err)
	}
}

func TestJoinFileIsValidated(t *testing.T) {
	_, a := addWorker(t)
	if err := a.Add(context.Background()); err != nil {
		t.Fatal(err)
	}
	var good Join
	if err := fsutil.ReadJSON(a.Out, &good); err != nil {
		t.Fatal(err)
	}
	otherCA, err := pki.NewCA("other", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(j *Join){
		"version":         func(j *Join) { j.APIVersion = "v0" },
		"node":            func(j *Join) { j.Node = "" },
		"token":           func(j *Join) { j.Token = "" },
		"no etcd":         func(j *Join) { j.EtcdEndpoints = nil },
		"plaintext etcd":  func(j *Join) { j.EtcdEndpoints = []string{"http://198.19.7.11:2379"} },
		"plaintext hive":  func(j *Join) { j.HiveURL = "http://198.19.7.11:7480" },
		"secrets key":     func(j *Join) { j.SecretsKey = "c2hvcnQ=" },
		"other CA":        func(j *Join) { j.ClusterCA = string(otherCA.Cert) },
		"no CA":           func(j *Join) { j.ClusterCA = "" },
		"key mismatch":    func(j *Join) { j.NodeKey = string(otherCA.Key) },
		"other address":   func(j *Join) { j.Address = "198.19.7.22" },
		"renamed":         func(j *Join) { j.Node = "worker-2" },
		"not certificate": func(j *Join) { j.NodeCert = "x" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := good
			change(&bad)
			p := testPaths(t.TempDir())
			if err := fsutil.WriteJSONAtomic(p.JoinFile(), bad, 0o600); err != nil {
				t.Fatal(err)
			}
			j := &Joiner{Paths: p, HostNode: bad.Node, LocalAddress: func(string) error { return nil }}
			if _, err := j.Install(context.Background()); err == nil {
				t.Fatal("accepted")
			}
			if files := tree(t, filepath.Dir(p.ConfigDir)); len(files) != 1 {
				t.Errorf("installed from a bad join file: %d files", len(files))
			}
		})
	}

	// Control-plane nodes also need a peer certificate of their own.
	cp := addControlPlane(t, func() *host { h := newHost(t); h.create(t); return h }(), "cp-2", "198.19.7.12")
	var goodCP Join
	if err := fsutil.ReadJSON(cp.p.JoinFile(), &goodCP); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(j *Join){
		"no cluster ID":       func(j *Join) { j.ClusterID = "" },
		"no peer certificate": func(j *Join) { j.PeerCert, j.PeerKey = "", "" },
		"node cert as peer":   func(j *Join) { j.PeerCert, j.PeerKey = j.NodeCert, j.NodeKey },
		"other peer CA":       func(j *Join) { j.PeerCA = string(otherCA.Cert) },
	} {
		bad := goodCP
		change(&bad)
		if bad.validate(time.Now()) == nil {
			t.Errorf("control plane: accepted %s", name)
		}
	}
	if err := goodCP.validate(time.Now()); err != nil {
		t.Error(err)
	}

	// A node holding another cluster's secrets key keeps it.
	p := testPaths(t.TempDir())
	if err := fsutil.WriteJSONAtomic(p.JoinFile(), good, 0o600); err != nil {
		t.Fatal(err)
	}
	other, _ := newSecretsKey()
	write(t, p.secretsKey(), string(other))
	j := &Joiner{Paths: p, HostNode: good.Node, LocalAddress: func(string) error { return nil }}
	if _, err := j.Install(context.Background()); err == nil || read(t, p.secretsKey()) != string(other) {
		t.Fatalf("another cluster's secrets key: %v", err)
	}
	write(t, p.JoinFile(), "{")
	if _, err := j.Install(context.Background()); err == nil {
		t.Fatal("torn join file accepted")
	}
	if err := j.Discard(bootstrap.Enrollment{}); err == nil {
		t.Fatal("torn join file discarded")
	}
}

// What artisan-bootstrap.service does on a node nobody provisioned must leave
// it without any trace of a cluster.
func TestJoiningNeverCreatesACluster(t *testing.T) {
	h := newHost(t)
	p := h.c.Paths
	j := &Joiner{Paths: p, HostNode: "cp-1", LocalAddress: func(string) error { return nil }}
	if file, err := j.Install(context.Background()); file != nil || err != nil {
		t.Fatalf("install: %v %v", file, err)
	}
	h.c.Bootstrap.Hive = h.hive
	if _, err := h.c.Bootstrap.Run(context.Background()); err == nil {
		t.Fatal("enrolled without a token")
	}
	if files := tree(t, filepath.Dir(filepath.Dir(p.ConfigDir))); len(files) != 0 || len(h.sd.started)+len(h.sd.enabled) != 0 {
		t.Fatalf("files %v, started %v, enabled %v", files, h.sd.started, h.sd.enabled)
	}
}

func TestExpiryWarning(t *testing.T) {
	h := newHost(t)
	p := h.c.Paths
	if w := ExpiryWarning(p, time.Now()); w != "" {
		t.Errorf("node without certificate: %s", w)
	}
	h.create(t)
	if w := ExpiryWarning(p, time.Now()); w != "" {
		t.Errorf("fresh certificate: %s", w)
	}
	if w := ExpiryWarning(p, time.Now().Add(pki.NodeLifetime-89*24*time.Hour)); !strings.Contains(w, "expires on") {
		t.Errorf("warning = %q", w)
	}
	write(t, p.nodeCertFile(), "x")
	if w := ExpiryWarning(p, time.Now()); !strings.Contains(w, "cannot read") {
		t.Errorf("warning = %q", w)
	}
}

func TestLocalAddress(t *testing.T) {
	for _, bad := range []string{"", "cp-1", "127.0.0.1", "0.0.0.0", "::1", "fe80::1", "224.0.0.1", "203.0.113.7"} {
		if LocalAddress(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
