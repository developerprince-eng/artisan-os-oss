package cluster

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRefresh(t *testing.T) {
	p := testPaths(t.TempDir())
	e := newEtcd()
	write(t, p.clusterEnv(), "# Written\nPODRAFT_ETCD_ENDPOINTS=https://198.19.7.11:2379\nARTISAN_CLUSTER_ARGS=\"--node-ip=198.19.7.21\"\n")
	restarts, fail := 0, error(nil)
	r := &Refresher{Paths: p, Etcd: e, Logf: t.Logf, RestartHive: func(context.Context) error {
		if fail != nil {
			return fail
		}
		restarts++
		return nil
	}}
	refresh := func(wantRestarts int, wantHives ...string) {
		t.Helper()
		restarts = 0
		if err := r.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		c, err := LoadControlPlane(p.StateDir)
		if err != nil || !reflect.DeepEqual(c.HiveURLs, wantHives) || restarts != wantRestarts {
			t.Fatalf("%+v %v, %d restarts; want %v and %d", c, err, restarts, wantHives, wantRestarts)
		}
	}
	const one, two, three = "https://198.19.7.11:7480", "https://198.19.7.12:7480", "https://198.19.7.13:7480"
	refresh(0, one) // the first run only writes the list
	refresh(0, one)

	// A learner does not count yet.
	e.members = append(e.members, Member{ID: 9, Name: "cp-2", PeerURLs: []string{peerURL("198.19.7.12")}, ClientURLs: []string{clientURL("198.19.7.12")}, Learner: true})
	refresh(0, one)
	e.members = e.members[:1]

	e.join("cp-2", "198.19.7.12")
	e.join("cp-3", "198.19.7.13")
	refresh(1, one, two, three)
	const all = "PODRAFT_ETCD_ENDPOINTS=https://198.19.7.11:2379,https://198.19.7.12:2379,https://198.19.7.13:2379\n"
	if env := read(t, p.clusterEnv()); env != "# Written\n"+all+"ARTISAN_CLUSTER_ARGS=\"--node-ip=198.19.7.21\"\n" {
		t.Errorf("cluster.env:\n%s", env)
	}
	refresh(0, one, two, three)

	// The first node is off: the others answer. Without a quorum nothing changes.
	e.running[peerURL("198.19.7.11")] = false
	refresh(0, one, two, three)
	e.running[peerURL("198.19.7.12")] = false
	before := tree(t, p.StateDir)
	if err := r.Refresh(context.Background()); err == nil {
		t.Error("want an error without etcd")
	}
	if !reflect.DeepEqual(before, tree(t, p.StateDir)) {
		t.Error("a failed refresh changed the list")
	}
	e.running[peerURL("198.19.7.12")] = true

	// The first node is removed, but the restart fails: the next run repeats it.
	e.members = e.members[1:]
	fail = errors.New("no systemd")
	if err := r.Refresh(context.Background()); err == nil {
		t.Fatal("lost a failed restart")
	}
	fail = nil
	refresh(1, two, three)
	refresh(0, two, three)
}

func TestRefreshOnControlPlaneNodes(t *testing.T) {
	p := testPaths(t.TempDir())
	e := newEtcd()
	e.join("cp-2", "198.19.7.12")
	const env = "PODRAFT_ETCD_ENDPOINTS=https://198.19.7.12:2379\n"
	write(t, p.clusterEnv(), env)
	r := &Refresher{Paths: p, Etcd: e, RunsEtcd: true, Logf: t.Logf, RestartHive: func(context.Context) error {
		t.Error("restarted Hive on a control-plane node")
		return nil
	}}
	if err := p.saveMembership(membership{Phase: PhaseJoining}); err != nil {
		t.Fatal(err)
	}
	if err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadControlPlane(p.StateDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("refreshed while joining: %v", err)
	}
	if err := p.saveMembership(membership{Phase: PhaseJoined}); err != nil {
		t.Fatal(err)
	}
	if err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c, err := LoadControlPlane(p.StateDir); err != nil || len(c.HiveURLs) != 2 || read(t, p.clusterEnv()) != env {
		t.Errorf("%+v %v\n%s", c, err, read(t, p.clusterEnv()))
	}
}

func TestRefreshRefusesBadInput(t *testing.T) {
	for name, tc := range map[string]struct {
		env    string
		member Member
		want   string
	}{
		"no cluster.env": {"", Member{}, "cluster.env"},
		"no endpoints":   {"PODRAFT_ETCD_ENDPOINTS=\n", Member{}, "names no etcd endpoints"},
		"plaintext etcd": {"PODRAFT_ETCD_ENDPOINTS=https://198.19.7.11:2379\n", Member{Name: "x", PeerURLs: []string{"http://x"}, ClientURLs: []string{"http://x:2379"}}, "not an https URL"},
	} {
		t.Run(name, func(t *testing.T) {
			p := testPaths(t.TempDir())
			e := newEtcd()
			if tc.member.Name != "" {
				e.members = append(e.members, tc.member)
				e.running["http://x"] = true
			}
			if tc.env != "" {
				write(t, p.clusterEnv(), tc.env)
			}
			r := &Refresher{Paths: p, Etcd: e, Logf: t.Logf}
			if err := r.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestHiveURLs(t *testing.T) {
	dir := t.TempDir()
	const enrolled = "https://198.19.7.11:7480"
	check := func(want ...string) {
		t.Helper()
		if got := HiveURLs(dir, enrolled); !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	list := func(data string) {
		if err := os.WriteFile(filepath.Join(dir, "control-plane.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check(enrolled)
	list("{")
	check(enrolled)
	list(`{"hive_urls": ["https://198.19.7.12:7480", "https://198.19.7.13:7480"]}`)
	check("https://198.19.7.12:7480", "https://198.19.7.13:7480")
}
