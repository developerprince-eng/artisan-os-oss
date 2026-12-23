// Package broker is the privileged host-action broker. It is the only Artisan
// component that runs as root after enrollment, and it exposes a tiny,
// typed RPC over a Unix socket: Inspect, Stage, Activate, Rollback and
// Reboot. There is no generic command, image references must be digest-pinned, come from
// an allowlisted repository and hold no older version than the booted one,
// and only the peer the policy names (the OS agent's UID) may connect.
package broker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootc"
)

// DefaultSocket is where systemd listens for the broker.
const DefaultSocket = "/run/artisan/host-broker.sock"

// Methods the broker serves.
const (
	MethodInspect  = "Inspect"
	MethodStage    = "Stage"
	MethodActivate = "Activate"
	MethodRollback = "Rollback"
	MethodReboot   = "Reboot"
)

// maxRequestBytes bounds one request line.
const maxRequestBytes = 8 << 10

// Request is one RPC.
type Request struct {
	Method      string `json:"method"`
	Image       string `json:"image,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
}

// Response answers one RPC.
type Response struct {
	OK     bool          `json:"ok"`
	Error  string        `json:"error,omitempty"`
	Status *bootc.Status `json:"status,omitempty"`
}

// Provider is the update provider (bootc).
type Provider interface {
	Inspect(ctx context.Context) (bootc.Status, error)
	// ImageVersion reads the version inside the digest-pinned image itself.
	ImageVersion(ctx context.Context, ref string) (string, error)
	// Stage leaves the image held: a restart does not boot it.
	Stage(ctx context.Context, ref string) error
	Hold(ctx context.Context) error
	Release(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// Rebooter reboots the host.
type Rebooter interface {
	Reboot(ctx context.Context) error
}

// Policy restricts what the broker accepts.
type Policy struct {
	// AllowedRepositories are image repositories (registry/path, no tag or
	// digest) the broker may stage. Empty refuses every Stage.
	AllowedRepositories []string `json:"allowed_repositories"`
	// AllowedUIDs may connect. Empty allows only root.
	AllowedUIDs []uint32 `json:"allowed_uids"`
}

// ErrDenied is returned for requests the policy refuses.
var ErrDenied = errors.New("denied by host broker policy")

// CheckImage enforces the repository allowlist on a digest-pinned ref.
func (p Policy) CheckImage(ref string) error {
	if !v1alpha1.ValidImageRef(ref) {
		return fmt.Errorf("%w: %q is not registry/repository@sha256:<digest>", ErrDenied, ref)
	}
	repo, _, _ := strings.Cut(ref, "@")
	for _, allowed := range p.AllowedRepositories {
		if repo == strings.TrimSuffix(allowed, "/") {
			return nil
		}
	}
	return fmt.Errorf("%w: repository %s is not allowlisted", ErrDenied, repo)
}

// AllowsUID reports whether a peer UID may use the broker.
func (p Policy) AllowsUID(uid uint32) bool {
	if uid == 0 {
		return true
	}
	for _, u := range p.AllowedUIDs {
		if u == uid {
			return true
		}
	}
	return false
}

// Server serves broker requests.
type Server struct {
	Provider Provider
	Rebooter Rebooter
	Policy   Policy
	// PeerUID identifies the connecting process; nil skips the check
	// (tests only). On Linux it is PeerUID from SO_PEERCRED.
	PeerUID func(net.Conn) (uint32, error)
	// Logf records every privileged action; defaults to log.Printf, which
	// systemd forwards to the journal.
	Logf func(format string, args ...any)
	// Timeout bounds one request; staging a large image can take a while.
	Timeout time.Duration

	// mu serializes host mutations: one stage, rollback or reboot at a time.
	mu sync.Mutex
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// Serve accepts connections until the listener closes or ctx ends.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = l.Close()
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.ServeConn(ctx, conn)
	}
}

// ServeConn answers requests on one connection, one JSON line each.
func (s *Server) ServeConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReaderSize(conn, maxRequestBytes)
	enc := json.NewEncoder(conn)
	if s.PeerUID != nil {
		uid, err := s.PeerUID(conn)
		if err != nil || !s.Policy.AllowsUID(uid) {
			s.logf("host-broker: refused peer uid=%d: %v", uid, err)
			// Consume the request so a synchronous peer can read the refusal.
			_, _ = readLine(reader)
			_ = enc.Encode(Response{Error: ErrDenied.Error() + ": peer not allowed"})
			return
		}
	}
	for {
		line, err := readLine(reader)
		if err != nil {
			if !errors.Is(err, errEOF) {
				_ = enc.Encode(Response{Error: err.Error()})
			}
			return
		}
		var req Request
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			_ = enc.Encode(Response{Error: "malformed request: " + err.Error()})
			return
		}
		if err := enc.Encode(s.Handle(ctx, req)); err != nil {
			return
		}
	}
}

var errEOF = errors.New("eof")

func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return "", fmt.Errorf("request exceeds %d bytes", maxRequestBytes)
	case err != nil && len(line) == 0:
		return "", errEOF
	}
	return strings.TrimSpace(string(line)), nil
}

// Handle executes one request.
func (s *Server) Handle(ctx context.Context, req Request) Response {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if req.Method == MethodInspect {
		st, err := s.Provider.Inspect(ctx)
		if err != nil {
			return Response{Error: err.Error()}
		}
		return Response{OK: true, Status: &st}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	switch req.Method {
	case MethodStage:
		if err = s.Policy.CheckImage(req.Image); err == nil {
			err = s.checkVersion(ctx, req.Image)
		}
		if err == nil {
			s.logf("host-broker: op=%s staging %s", req.OperationID, req.Image)
			err = s.Provider.Stage(ctx, req.Image)
		}
	case MethodActivate:
		s.logf("host-broker: op=%s activating %s", req.OperationID, req.Image)
		err = s.activate(ctx, req.Image)
	case MethodRollback:
		s.logf("host-broker: op=%s selecting rollback deployment", req.OperationID)
		err = s.Provider.Rollback(ctx)
	case MethodReboot:
		s.logf("host-broker: op=%s rebooting host", req.OperationID)
		err = s.Rebooter.Reboot(ctx)
	default:
		err = fmt.Errorf("%w: unknown method %q", ErrDenied, req.Method)
	}
	if err != nil {
		s.logf("host-broker: op=%s %s failed: %v", req.OperationID, req.Method, err)
		return Response{Error: err.Error()}
	}
	return Response{OK: true}
}

// activate reboots into ref, which must be the staged image. This is the only
// way out of the hold Stage puts on it.
func (s *Server) activate(ctx context.Context, ref string) error {
	st, err := s.Provider.Inspect(ctx)
	if err != nil {
		return fmt.Errorf("read the staged image: %w", err)
	}
	if want := v1alpha1.DigestOf(ref); want == "" || st.Staged == nil || st.Staged.Digest != want {
		return fmt.Errorf("%w: %q is not the staged image", ErrDenied, ref)
	}
	if err := s.Provider.Release(ctx); err != nil {
		return fmt.Errorf("release the staged image: %w", err)
	}
	err = s.Rebooter.Reboot(ctx)
	if err == nil {
		return nil
	}
	// The operation has failed, so a later restart must not finish it.
	if holdErr := s.Provider.Hold(context.WithoutCancel(ctx)); holdErr != nil {
		return fmt.Errorf("%w; the staged image boots at the next restart, holding it again failed: %v", err, holdErr)
	}
	return err
}

// checkVersion refuses an image older than the booted one. A signature never
// expires, so without this whoever controls the rollout could take a node back
// to a signed release with known holes. The version is the label inside the
// image, which its digest covers, never one the request states; an image that
// has none is refused. Returning to the deployment that ran before is Rollback.
func (s *Server) checkVersion(ctx context.Context, ref string) error {
	st, err := s.Provider.Inspect(ctx)
	if err != nil {
		return fmt.Errorf("read the booted version: %w", err)
	}
	if st.Booted.Digest == v1alpha1.DigestOf(ref) {
		return nil
	}
	version, err := s.Provider.ImageVersion(ctx, ref)
	if err != nil {
		return fmt.Errorf("read the version of %s: %w", ref, err)
	}
	order, err := v1alpha1.CompareVersions(version, st.Booted.Version)
	if err != nil {
		return fmt.Errorf("%w: cannot compare image version %q with the booted %q: %v", ErrDenied, version, st.Booted.Version, err)
	}
	if order < 0 {
		return fmt.Errorf("%w: image version %s is older than the booted %s", ErrDenied, version, st.Booted.Version)
	}
	return nil
}

// Client calls the broker from the OS agent.
type Client struct {
	// Dial opens a connection; defaults to the Unix socket at Socket.
	Dial   func(ctx context.Context) (net.Conn, error)
	Socket string
}

func (c Client) call(ctx context.Context, req Request) (Response, error) {
	dial := c.Dial
	if dial == nil {
		socket := c.Socket
		if socket == "" {
			socket = DefaultSocket
		}
		dial = func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}
	}
	conn, err := dial(ctx)
	if err != nil {
		return Response{}, fmt.Errorf("connect to host broker: %w", err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, fmt.Errorf("send %s to host broker: %w", req.Method, err)
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Response{}, fmt.Errorf("read host broker reply to %s: %w", req.Method, err)
	}
	if !resp.OK {
		return resp, fmt.Errorf("host broker %s: %s", req.Method, resp.Error)
	}
	return resp, nil
}

// Inspect returns the deployment slots.
func (c Client) Inspect(ctx context.Context) (bootc.Status, error) {
	resp, err := c.call(ctx, Request{Method: MethodInspect})
	if err != nil {
		return bootc.Status{}, err
	}
	if resp.Status == nil {
		return bootc.Status{}, errors.New("host broker returned no status")
	}
	return *resp.Status, nil
}

// Stage stages ref; only Activate boots it.
func (c Client) Stage(ctx context.Context, op, ref string) error {
	_, err := c.call(ctx, Request{Method: MethodStage, Image: ref, OperationID: op})
	return err
}

// Activate reboots the host into ref, which must be staged.
func (c Client) Activate(ctx context.Context, op, ref string) error {
	_, err := c.call(ctx, Request{Method: MethodActivate, Image: ref, OperationID: op})
	return err
}

// Rollback selects the rollback deployment.
func (c Client) Rollback(ctx context.Context, op string) error {
	_, err := c.call(ctx, Request{Method: MethodRollback, OperationID: op})
	return err
}

// Reboot reboots the host.
func (c Client) Reboot(ctx context.Context, op string) error {
	_, err := c.call(ctx, Request{Method: MethodReboot, OperationID: op})
	return err
}
