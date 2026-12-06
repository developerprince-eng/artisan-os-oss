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
}

func (p *fakeProvider) Inspect(context.Context) (bootc.Status, error) {
	return bootc.Status{Booted: v1alpha1.Deployment{Digest: "sha256:aa"}}, p.err
}
func (p *fakeProvider) Stage(context.Context, string) error { p.staged++; return p.err }
func (p *fakeProvider) Rollback(context.Context) error      { p.rolled++; return p.err }

type fakeRebooter struct{ n int }

func (r *fakeRebooter) Reboot(context.Context) error { r.n++; return nil }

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
