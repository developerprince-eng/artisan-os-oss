package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
)

type fakeInfo struct {
	mid     string
	uuid    string
	selinux bool
	flags   map[string]bool
}

func (f *fakeInfo) MachineID() (string, error) {
	if f.mid == "" {
		return "", errors.New("no machine id")
	}
	return f.mid, nil
}
func (f *fakeInfo) SystemUUID() string        { return f.uuid }
func (f *fakeInfo) OSVersion() string         { return "0.1.0" }
func (f *fakeInfo) SELinuxEnforcing() bool    { return f.selinux }
func (f *fakeInfo) CPUFlags() map[string]bool { return f.flags }

type fakeHive struct {
	reqs []v1alpha1.EnrollmentRequest
	resp v1alpha1.EnrollmentResponse
	err  error
}

func (h *fakeHive) Enroll(_ context.Context, r v1alpha1.EnrollmentRequest) (v1alpha1.EnrollmentResponse, error) {
	h.reqs = append(h.reqs, r)
	return h.resp, h.err
}

type fakeSystemd struct{ units []string }

func (s *fakeSystemd) EnableNow(_ context.Context, u ...string) error {
	s.units = append(s.units, u...)
	return nil
}

func setup(t *testing.T) (*Bootstrapper, *fakeHive, *fakeSystemd, *fakeInfo) {
	t.Helper()
	dir := t.TempDir()
	tok := filepath.Join(dir, "enrollment.token")
	os.WriteFile(tok, []byte("one-time\n"), 0o600)
	info := &fakeInfo{mid: strings.Repeat("a", 32), selinux: true}
	hive := &fakeHive{resp: v1alpha1.EnrollmentResponse{Node: "node-1", Role: v1alpha1.RoleWorker, ServiceAccount: "artisan-node-node-1", Token: "psa.x.y", EnrolledAt: time.Now()}}
	sd := &fakeSystemd{}
	return &Bootstrapper{
		Node: "node-1", HiveURL: "https://hive:7480", StateDir: filepath.Join(dir, "state"), TokenFile: tok,
		NodeEnv: filepath.Join(dir, "node.env"), Hive: hive, Systemd: sd, Info: info, RequireSELinux: true,
	}, hive, sd, info
}

func TestEnrollThenVerify(t *testing.T) {
	b, hive, sd, _ := setup(t)
	e, err := b.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if e.Role != v1alpha1.RoleWorker || len(hive.reqs) != 1 || hive.reqs[0].Token != "one-time" || hive.reqs[0].PublicKey == "" {
		t.Fatalf("enrollment %+v reqs %+v", e, hive.reqs)
	}
	if _, err := os.Stat(b.TokenFile); !os.IsNotExist(err) {
		t.Fatal("one-time token must be removed")
	}
	env, _ := os.ReadFile(b.NodeEnv)
	if !strings.Contains(string(env), "PODRAFT_NODE_ID=node-1") {
		t.Fatalf("env = %s", env)
	}
	if strings.Join(sd.units, ",") != "artisan-os-agent.service,nginx.service,podraft-daemon.service" {
		t.Fatalf("units = %v", sd.units)
	}
	// Second boot: no new enrollment, same identity.
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(hive.reqs) != 1 {
		t.Fatal("re-enrolled on reboot")
	}
}

func TestTokenIsSharedBeforeServicesStart(t *testing.T) {
	b, _, sd, _ := setup(t)
	b.CAFile, b.AllowInsecure = "/etc/artisan/hive-ca.pem", true
	var shared string
	b.ShareToken = func(p string) error {
		if len(sd.units) != 0 {
			t.Error("services started before the token was shared")
		}
		shared = p
		return nil
	}
	e, err := b.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(shared); err != nil || len(sd.units) == 0 {
		t.Fatalf("shared %q: %v, units %v", shared, err, sd.units)
	}
	if e.CAFile != b.CAFile || !e.AllowInsecure {
		t.Fatalf("trust settings not recorded: %+v", e)
	}
	b.ShareToken = func(string) error { return errors.New("no such group") }
	if _, err := b.Run(context.Background()); err == nil {
		t.Fatal("want share error")
	}
}

// A restored backup keeps the disk's machine ID; only the machine differs.
func TestRestoredDiskIsQuarantined(t *testing.T) {
	const here, there = "4c4c4544-0042-3510-8053-b4c04f4a3132", "11111111-2222-3333-4444-555555555555"
	for name, uuid := range map[string]string{"another machine": there, "a machine without UUID": ""} {
		b, hive, sd, info := setup(t)
		info.uuid = here
		if e, err := b.Run(context.Background()); err != nil || e.SystemUUID != here || hive.reqs[0].SystemUUID != here {
			t.Fatal(e, err)
		}
		if _, err := b.Run(context.Background()); err != nil {
			t.Fatalf("the same machine: %v", err)
		}
		info.uuid, sd.units = uuid, nil
		if _, err := b.Run(context.Background()); !errors.Is(err, ErrQuarantined) || len(sd.units) != 0 {
			t.Errorf("%s: %v, started %v", name, err, sd.units)
		}
	}
	// A node enrolled before UUIDs were recorded goes on.
	b, _, _, info := setup(t)
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	info.uuid = there
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestClonedDiskIsQuarantined(t *testing.T) {
	b, _, _, info := setup(t)
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	info.mid = strings.Repeat("b", 32)
	if _, err := b.Run(context.Background()); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := b.Quarantined(); !ok {
		t.Fatal("marker missing")
	}
	// Quarantine sticks until removed.
	info.mid = strings.Repeat("a", 32)
	if _, err := b.Run(context.Background()); !errors.Is(err, ErrQuarantined) {
		t.Fatal("quarantine must persist")
	}
}

func TestRefusedEnrollmentQuarantinesButTransientRetries(t *testing.T) {
	b, hive, _, _ := setup(t)
	hive.err = errors.New("connection refused")
	if _, err := b.Run(context.Background()); err == nil || errors.Is(err, ErrQuarantined) {
		t.Fatalf("transient err = %v", err)
	}
	// The key from the interrupted attempt is reused.
	hive.err = nil
	if _, err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hive.reqs[0].PublicKey != hive.reqs[1].PublicKey {
		t.Fatal("identity key changed across retries")
	}

	b2, hive2, _, _ := setup(t)
	hive2.err = errors.Join(ErrUnauthorized, errors.New("token already used"))
	if _, err := b2.Run(context.Background()); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("err = %v", err)
	}
}

func TestBadResponseAndMissingToken(t *testing.T) {
	b, hive, _, _ := setup(t)
	hive.resp.Node = "other"
	if _, err := b.Run(context.Background()); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("err = %v", err)
	}
	b2, _, _, _ := setup(t)
	os.Remove(b2.TokenFile)
	if _, err := b2.Run(context.Background()); err == nil || errors.Is(err, ErrQuarantined) {
		t.Fatalf("err = %v", err)
	}
	for _, name := range []string{"", "localhost"} {
		b3, hive3, _, _ := setup(t)
		b3.Node = name
		if _, err := b3.Run(context.Background()); err == nil || errors.Is(err, ErrQuarantined) {
			t.Fatalf("node %q: err = %v, want a retryable error", name, err)
		}
		if len(hive3.reqs) != 0 {
			t.Fatalf("node %q was offered to Hive", name)
		}
	}
}

func TestPreflight(t *testing.T) {
	b, _, _, info := setup(t)
	info.selinux = false
	info.flags = map[string]bool{}
	b.CheckCPU = true
	b.NotBefore = time.Now().Add(time.Hour)
	b.MinFreeBytes = 100
	b.FreeBytes = func(string) (uint64, error) { return 10, nil }
	problems := b.Preflight()
	if len(problems) < 3 {
		t.Fatalf("problems = %v", problems)
	}
	b.FreeBytes = func(string) (uint64, error) { return 0, errors.New("statfs") }
	info.mid = ""
	if p := b.Preflight(); !strings.Contains(strings.Join(p, ";"), "statfs") {
		t.Fatalf("problems = %v", p)
	}
	if _, err := b.Run(context.Background()); !errors.Is(err, ErrQuarantined) {
		t.Fatal("failed preflight must quarantine")
	}
}

func TestGateUnits(t *testing.T) {
	for role, want := range map[v1alpha1.NodeRole]string{
		v1alpha1.RoleControlPlane: "etcd.service",
		v1alpha1.RoleWorker:       "nginx.service",
		v1alpha1.RoleCombined:     "etcd.service nginx.service",
		v1alpha1.RoleOperator:     "nginx.service",
		"unknown":                 "",
	} {
		if got := strings.Join(GateUnits(role), " "); got != want {
			t.Errorf("%s: %q, want %q", role, got, want)
		}
	}
}
