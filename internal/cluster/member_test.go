package cluster

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/pki"
)

// fakeEtcd follows etcd 3.5: one learner at a time, a learner answers no
// membership call, and without a quorum of voters nothing is answered.
type fakeEtcd struct {
	members []Member
	running map[string]bool // by peer URL
	nextID  uint64
	behind  int // promotions refused because the learner has not caught up
	// lose is a change whose reply gets lost; cut is one after which the
	// joining node loses power. Both happen once.
	lose, cut string
	events    []string
}

func newEtcd() *fakeEtcd {
	e := &fakeEtcd{running: map[string]bool{}, nextID: 0xa0}
	e.join("cp-1", "198.19.7.11")
	return e
}

// join adds a started voter.
func (e *fakeEtcd) join(name, address string) {
	e.nextID++
	e.members = append(e.members, Member{ID: e.nextID, Name: name, PeerURLs: []string{peerURL(address)}, ClientURLs: []string{clientURL(address)}})
	e.running[peerURL(address)] = true
}

func (e *fakeEtcd) ask(endpoints []string) error {
	voters, up, answers := 0, 0, false
	for _, m := range e.members {
		if m.Learner {
			continue
		}
		voters++
		if e.running[m.PeerURLs[0]] {
			up++
			answers = answers || slices.Contains(endpoints, m.ClientURLs[0])
		}
	}
	if up <= voters/2 {
		return errors.New("etcdserver: request timed out")
	}
	if !answers {
		return fmt.Errorf("no voter at %v", endpoints)
	}
	return nil
}

// made records a change and returns what the joining node sees of it.
func (e *fakeEtcd) made(change string) error {
	e.events = append(e.events, change)
	switch change {
	case e.lose:
		e.lose = ""
		return errors.New("connection reset")
	case e.cut:
		e.cut = ""
		return refusal{errors.New("power cut")} // ends the run on the spot
	}
	return nil
}

func (e *fakeEtcd) Members(_ context.Context, endpoints []string) ([]Member, error) {
	if err := e.ask(endpoints); err != nil {
		return nil, fmt.Errorf("list etcd members: %w", err)
	}
	return slices.Clone(e.members), nil
}

func (e *fakeEtcd) AddLearner(_ context.Context, endpoints []string, _, peer string) error {
	if err := e.ask(endpoints); err != nil {
		return err
	}
	if slices.ContainsFunc(e.members, func(m Member) bool { return m.Learner }) {
		return errors.New("etcdserver: too many learner members in cluster")
	}
	e.nextID++
	e.members = append(e.members, Member{ID: e.nextID, PeerURLs: []string{peer}, Learner: true})
	return e.made("add")
}

func (e *fakeEtcd) Promote(_ context.Context, endpoints []string, id uint64) error {
	if err := e.ask(endpoints); err != nil {
		return err
	}
	for i, m := range e.members {
		if m.ID != id || !m.Learner {
			continue
		}
		if e.behind > 0 {
			e.behind--
			return errors.New("etcdserver: can only promote a learner member which is in sync with leader")
		}
		e.members[i].Learner = false
		return e.made("promote")
	}
	return errors.New("etcdserver: can only promote a learner member")
}

// machine is a node that joins from a join file.
type machine struct {
	t       *testing.T
	p       Paths
	node    string
	address string
	hive    *fakeHive
	etcd    *fakeEtcd
	info    *fakeInfo
	enabled map[string]bool
	ports   []string
	// failEnable fails that many attempts to enable etcd.
	failEnable int
	timeout    time.Duration
}

// EnableNow is the machine's systemd. Starting etcd without data only works
// with a configuration naming exactly the current members.
func (m *machine) EnableNow(_ context.Context, units ...string) error {
	for _, u := range units {
		if u == "etcd.service" {
			if m.failEnable > 0 {
				m.failEnable--
				return errors.New("unit failed")
			}
			m.enabled[u] = true
			m.startEtcd()
			if err := m.etcd.made("enable etcd"); err != nil {
				return err
			}
			continue
		}
		m.etcd.events = append(m.etcd.events, "start "+u)
		m.enabled[u] = true
	}
	return nil
}

func (m *machine) startEtcd() {
	me := slices.IndexFunc(m.etcd.members, func(x Member) bool { return x.PeerURLs[0] == peerURL(m.address) })
	if me < 0 {
		return
	}
	if ran, _ := m.p.hasRun(); !ran {
		want := []string{m.node + "=" + peerURL(m.address)}
		for i, x := range m.etcd.members {
			if i != me {
				want = append(want, x.Name+"="+x.PeerURLs[0])
			}
		}
		env := read(m.t, m.p.etcdEnv())
		_, rest, _ := strings.Cut(env, "\nETCD_INITIAL_CLUSTER=")
		line, _, _ := strings.Cut(rest, "\n")
		got := strings.Split(line, ",")
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || !strings.Contains(env, "\nETCD_INITIAL_CLUSTER_STATE=existing\n") {
			m.t.Errorf("etcd would refuse to start: %v, want %v", got, want)
			return
		}
		write(m.t, filepath.Join(m.p.EtcdData, "member", "wal", "0.wal"), "data")
	}
	m.etcd.members[me].Name, m.etcd.members[me].ClientURLs = m.node, []string{clientURL(m.address)}
	m.etcd.running[peerURL(m.address)] = true
}

// reboot starts only what is enabled.
func (m *machine) reboot() {
	m.etcd.running[peerURL(m.address)] = false
	if m.enabled["etcd.service"] {
		m.startEtcd()
	}
}

// boot is what artisan-bootstrap.service does.
func (m *machine) boot() error {
	j := &Joiner{
		Paths: m.p, HostNode: m.node, LocalAddress: func(string) error { return nil }, ShareWithEtcd: func(string) error { return nil },
		OpenPorts: func(_ context.Context, _ string, ports ...string) error { m.ports = ports; return nil },
	}
	etcd := &EtcdJoiner{Paths: m.p, Etcd: m.etcd, Systemd: m, Timeout: m.timeout, Poll: time.Millisecond, Logf: m.t.Logf}
	b := &bootstrap.Bootstrapper{
		Node: m.node, CAFile: m.p.CAFile(), StateDir: m.p.StateDir, TokenFile: m.p.TokenFile, NodeEnv: m.p.NodeEnv,
		Hive: m.hive, Info: m.info, Systemd: m,
		BeforeServices: func(ctx context.Context, e bootstrap.Enrollment) error {
			return errors.Join(j.Discard(e), etcd.Join(ctx))
		},
	}
	if _, err := bootstrap.LoadEnrollment(m.p.StateDir); errors.Is(err, os.ErrNotExist) {
		file, err := j.Install(context.Background())
		if err != nil || file == nil {
			return errors.Join(errors.New("nothing installed"), err)
		}
		b.HiveURL, b.Token = file.HiveURL, file.Token
	}
	_, err := b.Run(context.Background())
	return err
}

func (m *machine) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// addControlPlane prepares another control-plane node on h and returns the new
// machine with its join file in place.
func addControlPlane(t *testing.T, h *host, node, address string) *machine {
	t.Helper()
	a := adder(t, h, node, address, v1alpha1.RoleControlPlane)
	if err := a.Add(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := &machine{
		t: t, p: testPaths(t.TempDir()), node: node, address: address, hive: h.hive, etcd: h.etcd,
		info: &fakeInfo{mid: strings.Repeat(address[len(address)-1:], 32)}, enabled: map[string]bool{}, timeout: 5 * time.Second,
	}
	write(t, m.p.JoinFile(), read(t, a.Out))
	return m
}

func TestGrowToThreeControlPlaneNodes(t *testing.T) {
	h := newHost(t)
	h.create(t)
	h.etcd.behind = 3
	h.ports = nil

	a := adder(t, h, "cp-2", "198.19.7.12", v1alpha1.RoleControlPlane)
	var said string
	a.Logf = func(format string, args ...any) { said = fmt.Sprintf(format, args...) }
	if err := a.Add(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.ports, []string{"2380"}) {
		t.Errorf("opened %v on the first node", h.ports)
	}
	if !strings.Contains(said, "2 members and tolerate the loss of only 0") {
		t.Errorf("no warning about two members: %q", said)
	}
	raw := read(t, a.Out)
	for name, secret := range tree(t, h.c.Paths.authorities()) {
		if strings.HasSuffix(name, ".key") && strings.Contains(raw, strings.Split(secret, "\n")[1]) {
			t.Errorf("the join file carries %s", name)
		}
	}
	var file Join
	if err := fsutil.ReadJSON(a.Out, &file); err != nil {
		t.Fatal(err)
	}
	if err := pki.VerifyNode([]byte(file.ClusterCA), file.peerPair(), "cp-2", "198.19.7.12", time.Now()); err == nil {
		t.Error("the cluster CA accepts a peer certificate")
	}

	m := addControlPlane(t, h, "cp-2", "198.19.7.12")
	h.etcd.events = nil
	if err := m.boot(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"add", "enable etcd", "promote", "start artisan-os-agent.service", "enable etcd", "start podraft-daemon.service"}; !reflect.DeepEqual(h.etcd.events, want) {
		t.Errorf("order %v, want %v", h.etcd.events, want)
	}
	if !reflect.DeepEqual(m.ports, []string{"7480", "2379", "2380"}) {
		t.Errorf("opened %v", m.ports)
	}
	if m.exists(m.p.JoinFile()) {
		t.Error("the join file is still there")
	}
	if rec, err := m.p.loadMembership(); err != nil || rec.Phase != PhaseJoined || !reflect.DeepEqual(rec.Endpoints, []string{"https://198.19.7.11:2379"}) {
		t.Errorf("record %+v %v", rec, err)
	}
	if env := read(t, m.p.clusterEnv()); !strings.Contains(env, "PODRAFT_ETCD_ENDPOINTS=https://198.19.7.12:2379\n") {
		t.Errorf("Hive does not use its own etcd member:\n%s", env)
	}
	if read(t, m.p.NodeEnv) != "PODRAFT_NODE_ID=cp-2\nARTISAN_NODE_ROLE=control-plane\n" {
		t.Error("node.env does not name the member")
	}
	peer, err := readPair(m.p.etcdPKI(), "peer")
	if err != nil {
		t.Fatal(err)
	}
	if err := pki.VerifyNode([]byte(read(t, filepath.Join(h.c.Paths.etcdPKI(), "peer-ca.crt"))), peer, "cp-2", "198.19.7.12", time.Now()); err != nil {
		t.Error(err)
	}

	// Later boots leave etcd alone, even when it does not answer.
	h.etcd.events = nil
	h.etcd.running = map[string]bool{}
	if err := m.boot(); err != nil || slices.Contains(h.etcd.events, "add") {
		t.Errorf("second boot: %v %v", err, h.etcd.events)
	}
	h.etcd.running[peerURL("198.19.7.11")] = true
	m.reboot()

	m3 := addControlPlane(t, h, "cp-3", "198.19.7.13")
	if err := m3.boot(); err != nil {
		t.Fatal(err)
	}
	if len(h.etcd.members) != 3 || slices.ContainsFunc(h.etcd.members, func(m Member) bool { return !m.voting() }) {
		t.Errorf("members %+v", h.etcd.members)
	}

	// A worker added now knows all three, and gets no peer certificate.
	w := adder(t, h, "worker-1", "198.19.7.21", v1alpha1.RoleWorker)
	if err := w.Add(context.Background()); err != nil {
		t.Fatal(err)
	}
	if raw := read(t, w.Out); strings.Contains(raw, "peer") || strings.Count(raw, ":2379") != 3 {
		t.Errorf("worker's join file:\n%s", raw)
	}
}

// Wherever the join stops, the node is not quarantined, Hive stays off, and the
// next boot finishes without a second member.
func TestJoiningEtcdResumes(t *testing.T) {
	type change func(h *host, m *machine)
	cutAfter := func(step string) change { return func(h *host, _ *machine) { h.etcd.cut = step } }
	for name, tc := range map[string]struct{ breakIt, repair change }{
		"power cut after member add": {breakIt: cutAfter("add")},
		"power cut after etcd start": {breakIt: cutAfter("enable etcd")},
		"power cut after promotion":  {breakIt: cutAfter("promote")},
		"etcd unreachable": {
			func(h *host, _ *machine) { h.etcd.running = map[string]bool{} },
			func(h *host, _ *machine) { h.etcd.running[peerURL("198.19.7.11")] = true },
		},
		"another node is joining": {
			func(h *host, _ *machine) {
				h.etcd.members = append(h.etcd.members, Member{ID: 1, PeerURLs: []string{peerURL("198.19.7.13")}, Learner: true})
			},
			func(h *host, _ *machine) { h.etcd.members = h.etcd.members[:1] },
		},
		"etcd does not start": {
			func(_ *host, m *machine) { m.failEnable = 1 << 30 },
			func(_ *host, m *machine) { m.failEnable = 0 },
		},
		"learner is behind": {
			func(h *host, _ *machine) { h.etcd.behind = 1 << 30 },
			func(h *host, _ *machine) { h.etcd.behind = 0 },
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.create(t)
			m := addControlPlane(t, h, "cp-2", "198.19.7.12")
			tc.breakIt(h, m)
			h.etcd.events = nil
			if tc.repair != nil {
				m.timeout = 30 * time.Millisecond // nothing but a repair helps
			}
			if err := m.boot(); err == nil {
				t.Fatal("want an interrupted join")
			}
			if m.exists(filepath.Join(m.p.StateDir, "quarantine.json")) {
				t.Error("an unfinished join quarantined the node")
			}
			if m.exists(m.p.JoinFile()) {
				t.Error("the join file outlived enrollment")
			}
			if m.enabled["podraft-daemon.service"] {
				t.Error("Hive started before its etcd member votes")
			}
			if tc.repair != nil {
				tc.repair(h, m)
			}
			m.reboot()
			m.timeout = 5 * time.Second
			if err := m.boot(); err != nil {
				t.Fatal(err)
			}
			if len(h.etcd.members) != 2 || !h.etcd.members[1].voting() || !m.enabled["podraft-daemon.service"] {
				t.Errorf("members %+v, enabled %v", h.etcd.members, m.enabled)
			}
			if adds := strings.Count(strings.Join(h.etcd.events, ","), "add"); adds != 1 {
				t.Errorf("%d member adds", adds)
			}
		})
	}
}

// A lost reply does not mean that nothing happened.
func TestJoiningEtcdSurvivesLostReplies(t *testing.T) {
	for _, change := range []string{"add", "enable etcd", "promote"} {
		h := newHost(t)
		h.create(t)
		m := addControlPlane(t, h, "cp-2", "198.19.7.12")
		h.etcd.events, h.etcd.lose = nil, change
		if err := m.boot(); err != nil {
			t.Fatalf("%s: %v", change, err)
		}
		if h.etcd.lose != "" || len(h.etcd.members) != 2 || !h.etcd.members[1].voting() {
			t.Errorf("%s: members %+v", change, h.etcd.members)
		}
	}
}

// enrollOnly boots until the node is enrolled.
func (m *machine) enrollOnly() error {
	running := m.etcd.running
	m.etcd.running = map[string]bool{}
	timeout := m.timeout
	m.timeout = time.Millisecond
	err := m.boot()
	m.etcd.running, m.timeout = running, timeout
	if _, e := bootstrap.LoadEnrollment(m.p.StateDir); e != nil {
		return errors.Join(err, e)
	}
	return nil
}

func TestJoiningEtcdRefuses(t *testing.T) {
	lost := Member{ID: 0xbad, Name: "cp-2", PeerURLs: []string{peerURL("198.19.7.12")}, ClientURLs: []string{clientURL("198.19.7.12")}}
	for name, tc := range map[string]struct {
		change func(h *host, m *machine)
		want   string
	}{
		"lost node":      {func(h *host, _ *machine) { h.etcd.members = append(h.etcd.members, lost) }, "has run before"},
		"lost learner":   {func(h *host, _ *machine) { l := lost; l.Learner = true; h.etcd.members = append(h.etcd.members, l) }, "has run before"},
		"name elsewhere": {func(h *host, _ *machine) { h.etcd.join("cp-2", "198.19.7.99") }, "already has a member named cp-2"},
		"address taken":  {func(h *host, _ *machine) { h.etcd.join("cp-9", "198.19.7.12") }, "belongs to etcd member cp-9"},
		"unstarted voter": {func(h *host, _ *machine) {
			h.etcd.join("cp-3", "198.19.7.13")
			h.etcd.members = append(h.etcd.members, Member{ID: 0xbad, PeerURLs: []string{peerURL("198.19.7.12")}})
		}, "never started"},
		"removed meanwhile": {func(_ *host, m *machine) {
			write(m.t, filepath.Join(m.p.EtcdData, "member", "wal", "0.wal"), "data")
		}, "was removed from etcd"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.create(t)
			m := addControlPlane(t, h, "cp-2", "198.19.7.12")
			if err := m.enrollOnly(); err != nil {
				t.Fatal(err)
			}
			tc.change(h, m)
			h.etcd.running[peerURL("198.19.7.12")] = true // quorum is not the point here
			before := slices.Clone(h.etcd.members)
			start := time.Now()
			err := m.boot()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if name != "removed meanwhile" && !strings.Contains(err.Error(), "member remove ") {
				t.Errorf("does not say what to do: %v", err)
			}
			if time.Since(start) > m.timeout/2 {
				t.Error("waited although only an operator can help")
			}
			if !reflect.DeepEqual(before, h.etcd.members) || m.enabled["podraft-daemon.service"] || m.exists(filepath.Join(m.p.StateDir, "quarantine.json")) {
				t.Error("a refusal changed etcd or the node")
			}
		})
	}

	// Once the operator removed the lost member, the same node joins.
	h := newHost(t)
	h.create(t)
	m := addControlPlane(t, h, "cp-2", "198.19.7.12")
	if err := m.enrollOnly(); err != nil {
		t.Fatal(err)
	}
	h.etcd.members = append(h.etcd.members, lost)
	h.etcd.running[peerURL("198.19.7.12")] = true
	if err := m.boot(); err == nil {
		t.Fatal("joined in place of a lost member")
	}
	h.etcd.members = h.etcd.members[:1]
	if err := m.boot(); err != nil {
		t.Fatal(err)
	}
}

// A token Hive refuses quarantines the node. It must not be in etcd by then.
func TestRefusedTokenNeverTouchesEtcd(t *testing.T) {
	h := newHost(t)
	h.create(t)
	m := addControlPlane(t, h, "cp-2", "198.19.7.12")
	h.hive.tokens = map[string]string{}
	h.etcd.events = nil
	if err := m.boot(); !errors.Is(err, bootstrap.ErrQuarantined) {
		t.Fatalf("err = %v", err)
	}
	if len(h.etcd.events) != 0 || len(h.etcd.members) != 1 || len(m.enabled) != 0 {
		t.Errorf("events %v, members %v, enabled %v", h.etcd.events, h.etcd.members, m.enabled)
	}
}

func TestJoinRefusesForeignEtcdData(t *testing.T) {
	h := newHost(t)
	h.create(t)
	m := addControlPlane(t, h, "cp-2", "198.19.7.12")
	write(t, filepath.Join(m.p.EtcdData, "member", "snap", "db"), "another cluster")
	if err := m.boot(); err == nil || !strings.Contains(err.Error(), "not from this join") {
		t.Fatalf("err = %v", err)
	}
	if m.exists(m.p.secretsKey()) || m.exists(m.p.memberFile()) || !m.exists(m.p.JoinFile()) {
		t.Error("a refused join changed the node")
	}
	// The record of an earlier try excuses it, but not another node's.
	rec := membership{ClusterID: "prod-other", Node: "cp-2", Address: "198.19.7.12"}
	if err := m.p.saveMembership(rec); err != nil {
		t.Fatal(err)
	}
	if err := m.boot(); err == nil || !strings.Contains(err.Error(), "not from this join") {
		t.Fatalf("err = %v", err)
	}
	var file Join
	if err := fsutil.ReadJSON(m.p.JoinFile(), &file); err != nil {
		t.Fatal(err)
	}
	rec.ClusterID = file.ClusterID
	if err := m.p.saveMembership(rec); err != nil {
		t.Fatal(err)
	}
	if err := m.boot(); err != nil {
		t.Fatal(err)
	}
}

func TestEtcdctl(t *testing.T) {
	var got []string
	out, fail := `{"header":{"cluster_id":1},"members":[{"ID":10501334649042878790,"name":"cp-1","peerURLs":["https://198.19.7.11:2380"],"clientURLs":["https://198.19.7.11:2379"]},{"ID":2,"peerURLs":["https://198.19.7.12:2380"],"isLearner":true}]}`, error(nil)
	e := Etcdctl{Paths: DefaultPaths(), Run: func(_ context.Context, args ...string) ([]byte, error) {
		got = args
		return []byte(out), fail
	}}
	ctx, endpoints := context.Background(), []string{"https://a:2379", "https://b:2379"}
	members, err := e.Members(ctx, endpoints)
	want := []Member{
		{ID: 10501334649042878790, Name: "cp-1", PeerURLs: []string{"https://198.19.7.11:2380"}, ClientURLs: []string{"https://198.19.7.11:2379"}},
		{ID: 2, PeerURLs: []string{"https://198.19.7.12:2380"}, Learner: true},
	}
	if err != nil || !reflect.DeepEqual(members, want) {
		t.Errorf("members %+v %v", members, err)
	}
	for _, arg := range []string{"--endpoints=https://a:2379,https://b:2379", "--cert=" + DefaultPaths().nodeCertFile(), "--write-out=json"} {
		if !slices.Contains(got, arg) {
			t.Errorf("no %s in %v", arg, got)
		}
	}
	if err := e.AddLearner(ctx, endpoints, "cp-2", "https://198.19.7.12:2380"); err != nil || !reflect.DeepEqual(got[len(got)-5:], []string{"member", "add", "cp-2", "--learner", "--peer-urls=https://198.19.7.12:2380"}) {
		t.Errorf("add: %v %v", got, err)
	}
	if err := e.Promote(ctx, endpoints, 10501334649042878790); err != nil || !reflect.DeepEqual(got[len(got)-3:], []string{"member", "promote", "91bc3c398fb3c146"}) {
		t.Errorf("promote: %v %v", got, err)
	}
	for _, bad := range []string{"", "{}", "x"} {
		out = bad
		if _, err := e.Members(ctx, endpoints); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	fail = errors.New("timed out")
	if _, err := e.Members(ctx, endpoints); err == nil {
		t.Error("lost an etcdctl failure")
	}
}

func TestInitialCluster(t *testing.T) {
	members := []Member{
		{ID: 1, Name: "cp-1", PeerURLs: []string{"https://198.19.7.11:2380", "https://198.19.11.11:2380"}},
		{ID: 0x2f, PeerURLs: []string{"https://198.19.7.13:2380"}},
		{ID: 3, PeerURLs: []string{"https://198.19.7.12:2380"}, Learner: true},
	}
	want := "cp-1=https://198.19.7.11:2380,cp-1=https://198.19.11.11:2380,unstarted-2f=https://198.19.7.13:2380,cp-2=https://198.19.7.12:2380"
	if got := initialCluster(members, "cp-2", "198.19.7.12"); got != want {
		t.Errorf("got %s", got)
	}
}
