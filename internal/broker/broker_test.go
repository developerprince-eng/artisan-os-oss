package broker

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootc"
)

var goodRef = "registry.example/artisan/os@sha256:" + strings.Repeat("d", 64)

type fakeProvider struct {
	staged, rolled int
	err            error
	booted, image  string // versions; empty means 0.1.0 and 0.2.0
	imageErr       error
	// slot is the staged deployment, held whether a restart skips it.
	slot                *v1alpha1.Deployment
	held                bool
	releaseErr, holdErr error
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (p *fakeProvider) Inspect(context.Context) (bootc.Status, error) {
	return bootc.Status{Booted: v1alpha1.Deployment{Digest: "sha256:aa", Version: or(p.booted, "0.1.0")}, Staged: p.slot, StagedHeld: p.held}, p.err
}
func (p *fakeProvider) Hold(context.Context) error {
	if p.holdErr == nil {
		p.held = true
	}
	return p.holdErr
}
func (p *fakeProvider) Release(context.Context) error {
	if p.releaseErr == nil {
		p.held = false
	}
	return p.releaseErr
}
func (p *fakeProvider) ImageVersion(context.Context, string) (string, error) {
	return or(p.image, "0.2.0"), p.imageErr
}
func (p *fakeProvider) Stage(context.Context, string) error { p.staged++; return p.err }
func (p *fakeProvider) Rollback(context.Context) error      { p.rolled++; return p.err }

type fakeRebooter struct {
	n   int
	err error
}

func (r *fakeRebooter) Reboot(context.Context) error { r.n++; return r.err }

func newServer() (*Server, *fakeProvider, *fakeRebooter) {
	p, r := &fakeProvider{}, &fakeRebooter{}
	return &Server{Provider: p, Rebooter: r, Policy: Policy{AllowedRepositories: []string{"registry.example/artisan/os/"}}, Logf: func(string, ...any) {}}, p, r
}

func pipeClient(t *testing.T, s *Server) Client {
	t.Helper()
	return Client{Dial: func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go s.ServeConn(ctx, b)
		return a, nil
	}}
}

func TestClientServerRoundTrip(t *testing.T) {
	s, p, r := newServer()
	c := pipeClient(t, s)
	ctx := context.Background()
	st, err := c.Inspect(ctx)
	if err != nil || st.Booted.Digest != "sha256:aa" {
		t.Fatalf("inspect %+v %v", st, err)
	}
	if err := c.Stage(ctx, "op", goodRef); err != nil {
		t.Fatal(err)
	}
	if err := c.Stage(ctx, "op", "evil.example/os@sha256:"+strings.Repeat("d", 64)); !strings.Contains(errString(err), "not allowlisted") {
		t.Fatalf("err = %v", err)
	}
	if err := c.Stage(ctx, "op", "registry.example/artisan/os:latest"); err == nil {
		t.Fatal("tag accepted")
	}
	if err := c.Rollback(ctx, "op"); err != nil {
		t.Fatal(err)
	}
	if err := c.Reboot(ctx, "op"); err != nil {
		t.Fatal(err)
	}
	if p.staged != 1 || p.rolled != 1 || r.n != 1 {
		t.Fatalf("staged=%d rolled=%d reboots=%d", p.staged, p.rolled, r.n)
	}
	if _, err := c.call(ctx, Request{Method: "Exec"}); err == nil {
		t.Fatal("unknown method accepted")
	}
	p.err = errors.New("bootc failed")
	if _, err := c.Inspect(ctx); err == nil {
		t.Fatal("want inspect error")
	}
	if err := c.Rollback(ctx, "op"); err == nil {
		t.Fatal("want rollback error")
	}
}

func TestStageRefusesOlderImages(t *testing.T) {
	for _, tc := range []struct {
		name, booted, image string
		imageErr            error
		refused             string
	}{
		{"newer", "0.2.0", "0.3.0", nil, ""},
		{"same version, another build", "0.2.0", "0.2.0", nil, ""},
		{"older", "0.2.0", "0.1.9", nil, "older than the booted 0.2.0"},
		{"pre-release of the booted version", "0.2.0", "0.2.0-rc.1", nil, "older"},
		{"two digits", "0.10.0", "0.9.0", nil, "older"},
		{"no usable version in the image", "0.2.0", "latest", nil, "cannot compare"},
		{"no usable version booted", "dev", "0.3.0", nil, "cannot compare"},
		{"version cannot be read", "0.2.0", "0.3.0", errors.New("no label"), "read the version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, _ := newServer()
			p.booted, p.image, p.imageErr = tc.booted, tc.image, tc.imageErr
			err := pipeClient(t, s).Stage(context.Background(), "op", goodRef)
			if tc.refused == "" {
				if err != nil || p.staged != 1 {
					t.Fatalf("staged %d: %v", p.staged, err)
				}
				return
			}
			if !strings.Contains(errString(err), tc.refused) || p.staged != 0 {
				t.Fatalf("staged %d: %v", p.staged, err)
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestPeerCheckAndMalformedInput(t *testing.T) {
	s, _, _ := newServer()
	s.PeerUID = func(net.Conn) (uint32, error) { return 1000, nil }
	c := pipeClient(t, s)
	if _, err := c.Inspect(context.Background()); err == nil || !strings.Contains(err.Error(), "peer not allowed") {
		t.Fatalf("err = %v", err)
	}
	s.Policy.AllowedUIDs = []uint32{1000}
	if _, err := c.Inspect(context.Background()); err != nil {
		t.Fatal(err)
	}

	for _, input := range []string{"not json\n", `{"method":"Inspect","extra":1}` + "\n", strings.Repeat("x", maxRequestBytes+10)} {
		a, b := net.Pipe()
		go s.ServeConn(context.Background(), b)
		go func() { _, _ = io.WriteString(a, input) }()
		buf := make([]byte, 512)
		n, _ := a.Read(buf)
		if !strings.Contains(string(buf[:n]), "error") {
			t.Errorf("input %.20q: reply %q", input, buf[:n])
		}
		a.Close()
	}
}

func TestPolicy(t *testing.T) {
	p := Policy{}
	if !p.AllowsUID(0) || p.AllowsUID(5) {
		t.Fatal("uid policy")
	}
	if err := p.CheckImage(goodRef); !errors.Is(err, ErrDenied) {
		t.Fatal("empty allowlist must deny")
	}
}

func TestServeAndDialErrors(t *testing.T) {
	s, _, _ := newServer()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- s.Serve(ctx, l) }()
	c := Client{Dial: func(ctx context.Context) (net.Conn, error) { return net.Dial("tcp", l.Addr().String()) }}
	if _, err := c.Inspect(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	bad := Client{Socket: t.TempDir() + "/missing.sock"}
	if _, err := bad.Inspect(context.Background()); err == nil {
		t.Fatal("dial missing socket")
	}
	if _, err := PeerUID(nil); err == nil {
		t.Fatal("PeerUID on a non-unix conn must fail")
	}
}

func TestActivateIsTheOnlyWayOutOfTheHold(t *testing.T) {
	ctx := context.Background()
	other := "registry.example/artisan/os@sha256:" + strings.Repeat("e", 64)
	staged := func() (*Server, *fakeProvider, *fakeRebooter) {
		s, p, r := newServer()
		p.slot, p.held = &v1alpha1.Deployment{Digest: v1alpha1.DigestOf(goodRef)}, true
		return s, p, r
	}

	s, p, r := staged()
	c := pipeClient(t, s)
	for _, ref := range []string{other, "", "registry.example/artisan/os:latest"} {
		if err := c.Activate(ctx, "op", ref); err == nil || !p.held || r.n != 0 {
			t.Fatalf("activate %q: %v, held %v, reboots %d", ref, err, p.held, r.n)
		}
	}
	if err := c.Activate(ctx, "op", goodRef); err != nil || p.held || r.n != 1 {
		t.Fatalf("activate: %v, held %v, reboots %d", err, p.held, r.n)
	}

	// Nothing staged.
	s, p, r = staged()
	p.slot = nil
	if err := pipeClient(t, s).Activate(ctx, "op", goodRef); err == nil || r.n != 0 {
		t.Fatalf("activate without a staged image: %v, reboots %d", err, r.n)
	}

	// An image that cannot be released is not worth a restart.
	s, p, r = staged()
	p.releaseErr = errors.New("bootc failed")
	if err := pipeClient(t, s).Activate(ctx, "op", goodRef); err == nil || r.n != 0 {
		t.Fatalf("release failed: %v, reboots %d", err, r.n)
	}

	// A restart that was refused leaves the image held again, or says it is not.
	s, p, r = staged()
	r.err = errors.New("systemd said no")
	if err := pipeClient(t, s).Activate(ctx, "op", goodRef); !strings.Contains(errString(err), "systemd said no") || !p.held {
		t.Fatalf("reboot failed: %v, held %v", err, p.held)
	}
	p.holdErr = errors.New("ostree failed")
	if err := pipeClient(t, s).Activate(ctx, "op", goodRef); !strings.Contains(errString(err), "boots at the next restart") {
		t.Fatalf("hold failed: %v", err)
	}
}
