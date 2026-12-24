// Package bootstrap is first-boot enrollment (artisan-bootstrap). It
// validates the host, generates the node's own identity key, exchanges a
// one-time enrollment token for node credentials and an authorized role,
// and enables the services of that role. It is idempotent: on later boots
// it only verifies the stored identity and never reinitializes anything.
package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/fsutil"
)

// Default locations on a node.
const (
	DefaultStateDir  = "/var/lib/artisan"
	DefaultTokenFile = "/etc/artisan/enrollment.token"
	DefaultNodeEnv   = "/etc/artisan/node.env"
)

// File names below the state directory.
const (
	enrollmentFile = "enrollment.json"
	quarantineFile = "quarantine.json"
	keyFile        = "identity/node.key"
	pubFile        = "identity/node.pub"
	tokenFile      = "credentials/hive.token"
)

// ErrQuarantined means enrollment or validation failed; the node accepts
// no workloads until an operator fixes the cause and removes the marker.
var ErrQuarantined = errors.New("node is quarantined")

// Enroller reaches Hive's enrollment endpoint.
type Enroller interface {
	Enroll(ctx context.Context, req v1alpha1.EnrollmentRequest) (v1alpha1.EnrollmentResponse, error)
}

// Systemd enables and starts units.
type Systemd interface {
	EnableNow(ctx context.Context, units ...string) error
}

// HostInfo is what bootstrap reads about the host.
type HostInfo interface {
	MachineID() (string, error)
	// SystemUUID is empty on machines that have none of their own.
	SystemUUID() string
	OSVersion() string
	SELinuxEnforcing() bool
	CPUFlags() map[string]bool
}

// Enrollment is the persisted result of a successful enrollment.
type Enrollment struct {
	APIVersion     string            `json:"api_version"`
	Node           string            `json:"node"`
	Role           v1alpha1.NodeRole `json:"role"`
	ServiceAccount string            `json:"service_account"`
	MachineID      string            `json:"machine_id"`
	PublicKey      string            `json:"public_key"`
	HiveURL        string            `json:"hive_url"`
	// CAFile and AllowInsecure are the trust settings enrollment used; the
	// OS agent reaches the same Hive with the same settings.
	CAFile        string    `json:"ca_file,omitempty"`
	AllowInsecure bool      `json:"allow_insecure,omitempty"`
	EnrolledAt    time.Time `json:"enrolled_at"`
	// SystemUUID is the machine the node enrolled on. Enrollments from before
	// it existed have none, and are compared by machine ID only.
	SystemUUID string `json:"system_uuid,omitempty"`
	// CertificateAddress is set when the node collects its certificate from
	// Hive (ADR 0007), and is the address it is for.
	CertificateAddress string `json:"certificate_address,omitempty"`
}

// Quarantine records why the node was quarantined.
type Quarantine struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Bootstrapper runs enrollment.
type Bootstrapper struct {
	Node      string
	HiveURL   string
	StateDir  string
	TokenFile string
	NodeEnv   string
	Hive      Enroller
	Systemd   Systemd
	Info      HostInfo
	// CAFile and AllowInsecure are recorded in the enrollment for the agent.
	CAFile        string
	AllowInsecure bool
	// Token is the enrollment token when it did not come in TokenFile.
	Token string
	// Interactive means an operator is watching (create-cluster): failures are
	// returned instead of quarantining the node.
	Interactive bool
	// ShareToken gives the unprivileged OS agent read access to the node
	// token. It runs before any service starts; nil skips it.
	ShareToken func(path string) error
	// BeforeServices runs on an enrolled node before its services start. Its
	// errors are retried on the next start; nil skips it.
	BeforeServices func(ctx context.Context, e Enrollment) error
	// RoleUnits maps each role to the units it enables; they ship disabled
	// in the image.
	RoleUnits map[v1alpha1.NodeRole][]string
	// NotBefore rejects a clock set before this time (image build time).
	NotBefore time.Time
	// MinFreeBytes is the free space StateDir needs; FreeBytes measures it.
	MinFreeBytes uint64
	FreeBytes    func(path string) (uint64, error)
	// CheckCPU enforces x86-64-v3 on amd64.
	CheckCPU bool
	// RequireSELinux enforces SELinux enforcing mode.
	RequireSELinux bool
	Now            func() time.Time
}

// DefaultRoleUnits are the role services of the stock image. NGINX is the
// gateway podraft-daemon configures on nodes that run workloads.
var DefaultRoleUnits = map[v1alpha1.NodeRole][]string{
	v1alpha1.RoleControlPlane: {"etcd.service", "podraft-daemon.service", "artisan-os-agent.service"},
	v1alpha1.RoleWorker:       {"nginx.service", "podraft-daemon.service", "artisan-os-agent.service"},
	v1alpha1.RoleCombined:     {"etcd.service", "nginx.service", "podraft-daemon.service", "artisan-os-agent.service"},
	v1alpha1.RoleOperator:     {"nginx.service", "podraft-daemon.service", "artisan-os-agent.service", "artisan-operator-supervisor.service"},
}

// GateUnits are the role's services a node needs to serve its cluster, so its
// health depends on them: the gateway that brings customers' requests to their
// apps, and etcd. The Hive daemon is a gate on every node (os-agent.json).
func GateUnits(role v1alpha1.NodeRole) []string {
	var out []string
	for _, u := range DefaultRoleUnits[role] {
		if u == "nginx.service" || u == "etcd.service" {
			out = append(out, u)
		}
	}
	return out
}

func (b *Bootstrapper) now() time.Time {
	if b.Now != nil {
		return b.Now().UTC()
	}
	return time.Now().UTC()
}

func (b *Bootstrapper) path(name string) string {
	return filepath.Join(b.StateDir, filepath.FromSlash(name))
}

// Preflight validates the host before enrollment and on every boot.
func (b *Bootstrapper) Preflight() []string {
	var problems []string
	if !b.NotBefore.IsZero() && b.now().Before(b.NotBefore) {
		problems = append(problems, fmt.Sprintf("system clock %s is before the image build time %s", b.now().Format(time.RFC3339), b.NotBefore.Format(time.RFC3339)))
	}
	if b.RequireSELinux && !b.Info.SELinuxEnforcing() {
		problems = append(problems, "SELinux is not enforcing")
	}
	if b.CheckCPU && runtime.GOARCH == "amd64" {
		if missing := missingFlags(b.Info.CPUFlags()); len(missing) > 0 {
			problems = append(problems, "CPU is not x86-64-v3 compatible; missing "+strings.Join(missing, ","))
		}
	}
	if b.MinFreeBytes > 0 && b.FreeBytes != nil {
		free, err := b.FreeBytes(b.StateDir)
		switch {
		case err != nil:
			problems = append(problems, "cannot measure free space: "+err.Error())
		case free < b.MinFreeBytes:
			problems = append(problems, fmt.Sprintf("%s has %d bytes free, need %d", b.StateDir, free, b.MinFreeBytes))
		}
	}
	if _, err := b.Info.MachineID(); err != nil {
		problems = append(problems, err.Error())
	}
	return problems
}

var v3Flags = []string{"avx", "avx2", "bmi1", "bmi2", "f16c", "fma", "abm", "movbe", "xsave"}

func missingFlags(flags map[string]bool) []string {
	var missing []string
	for _, f := range v3Flags {
		if !flags[f] {
			missing = append(missing, f)
		}
	}
	return missing
}

// Quarantined returns the quarantine marker, if any.
func (b *Bootstrapper) Quarantined() (Quarantine, bool) {
	var q Quarantine
	if err := fsutil.ReadJSON(b.path(quarantineFile), &q); err != nil {
		return Quarantine{}, false
	}
	return q, true
}

func (b *Bootstrapper) quarantine(reason string) error {
	if b.Interactive {
		return errors.New(reason)
	}
	_ = fsutil.WriteJSONAtomic(b.path(quarantineFile), Quarantine{Reason: reason, At: b.now()}, 0o600)
	return fmt.Errorf("%w: %s", ErrQuarantined, reason)
}

// Run enrolls the node, or verifies an existing enrollment, then enables
// the role's services.
func (b *Bootstrapper) Run(ctx context.Context) (Enrollment, error) {
	if q, ok := b.Quarantined(); ok {
		return Enrollment{}, fmt.Errorf("%w since %s: %s (fix the cause, then remove %s)", ErrQuarantined, q.At.Format(time.RFC3339), q.Reason, b.path(quarantineFile))
	}
	if problems := b.Preflight(); len(problems) > 0 {
		return Enrollment{}, b.quarantine("preflight failed: " + strings.Join(problems, "; "))
	}

	var e Enrollment
	err := fsutil.ReadJSON(b.path(enrollmentFile), &e)
	switch {
	case err == nil:
		if err := b.verify(e); err != nil {
			return Enrollment{}, b.quarantine(err.Error())
		}
	case errors.Is(err, os.ErrNotExist):
		if e, err = b.enroll(ctx, nil); err != nil {
			return Enrollment{}, err
		}
	default:
		return Enrollment{}, err
	}

	if b.ShareToken != nil {
		if err := b.ShareToken(b.path(tokenFile)); err != nil {
			return e, fmt.Errorf("share node token with the OS agent: %w", err)
		}
	}
	if b.BeforeServices != nil {
		if err := b.BeforeServices(ctx, e); err != nil {
			return e, err
		}
	}
	units := append([]string(nil), b.roleUnits(e.Role)...)
	sort.Strings(units)
	if len(units) > 0 && b.Systemd != nil {
		if err := b.Systemd.EnableNow(ctx, units...); err != nil {
			return e, fmt.Errorf("start %s services: %w", e.Role, err)
		}
	}
	return e, nil
}

func (b *Bootstrapper) roleUnits(role v1alpha1.NodeRole) []string {
	if b.RoleUnits != nil {
		return b.RoleUnits[role]
	}
	return DefaultRoleUnits[role]
}

// verify checks that a stored enrollment still matches this host. A
// different machine ID means the disk was cloned onto another machine.
func (b *Bootstrapper) verify(e Enrollment) error {
	mid, err := b.Info.MachineID()
	if err != nil {
		return err
	}
	if e.MachineID != mid {
		return fmt.Errorf("enrollment belongs to machine %s, this is %s (cloned disk?)", e.MachineID, mid)
	}
	// The machine ID is on the disk and is copied with it, by a restored backup
	// for example. The UUID belongs to the machine.
	if id := b.Info.SystemUUID(); e.SystemUUID != "" && id != e.SystemUUID {
		return fmt.Errorf("this node enrolled on the machine with UUID %s, this one has %q (copied or restored disk?)", e.SystemUUID, id)
	}
	if _, err := os.Stat(b.path(tokenFile)); err != nil {
		return fmt.Errorf("node credentials missing: %w", err)
	}
	pub, err := loadPublicKey(b.path(pubFile))
	if err != nil {
		return err
	}
	if pub != e.PublicKey {
		return errors.New("node identity key does not match the enrolled key")
	}
	return nil
}

// EnrollAgain trades a new token for a new identity on a node that is enrolled
// and running, when Hive no longer accepts the one it has: after a restore of
// etcd, or after it was decommissioned. The node keeps its name, role, key and
// everything that runs. refused returns nil when Hive refuses the present
// identity. Nothing on the node changes unless Hive accepts the token.
func (b *Bootstrapper) EnrollAgain(ctx context.Context, refused func(ctx context.Context, e Enrollment) error) (Enrollment, error) {
	if q, ok := b.Quarantined(); ok {
		return Enrollment{}, fmt.Errorf("%w since %s: %s", ErrQuarantined, q.At.Format(time.RFC3339), q.Reason)
	}
	old, err := LoadEnrollment(b.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		return Enrollment{}, errors.New("this node was never enrolled; artisan-bootstrap.service does that")
	}
	if err != nil {
		return Enrollment{}, err
	}
	if problems := b.Preflight(); len(problems) > 0 {
		return Enrollment{}, fmt.Errorf("preflight failed: %s", strings.Join(problems, "; "))
	}
	if err := b.verify(old); err != nil {
		return Enrollment{}, err
	}
	if _, err := os.Stat(b.TokenFile); err != nil {
		return Enrollment{}, fmt.Errorf("a new enrollment token is needed: %w", err)
	}
	if err := refused(ctx, old); err != nil {
		return Enrollment{}, err
	}
	b.Node, b.HiveURL, b.CAFile, b.AllowInsecure = old.Node, old.HiveURL, old.CAFile, old.AllowInsecure
	b.Token, b.Interactive = "", true
	e, err := b.enroll(ctx, &old)
	if err != nil {
		return Enrollment{}, fmt.Errorf("%w\nbefore the next attempt, decommission %s in Hive and issue a new token for it as %s", err, old.Node, old.Role)
	}
	if b.ShareToken != nil {
		if err := b.ShareToken(b.path(tokenFile)); err != nil {
			return e, fmt.Errorf("share node token with the OS agent: %w", err)
		}
	}
	return e, nil
}

// enroll trades the token for an identity. old is the enrollment it replaces,
// or nil on a new node.
func (b *Bootstrapper) enroll(ctx context.Context, old *Enrollment) (Enrollment, error) {
	token := b.Token
	if token == "" {
		raw, err := os.ReadFile(b.TokenFile)
		if err != nil {
			return Enrollment{}, fmt.Errorf("node is not enrolled and has no enrollment token at %s: %w", b.TokenFile, err)
		}
		token = strings.TrimSpace(string(raw))
	}
	mid, err := b.Info.MachineID()
	if err != nil {
		return Enrollment{}, err
	}
	pub, err := b.EnsureKey()
	if err != nil {
		return Enrollment{}, err
	}
	// "localhost" is the hostname of a machine nobody has named yet. Offering
	// it to Hive would get the node refused and quarantined, so wait for a name.
	node := b.Node
	if node == "" || node == "localhost" {
		return Enrollment{}, errors.New("node has no name yet (will retry): set the hostname, or \"node\" in bootstrap.json")
	}
	req := v1alpha1.EnrollmentRequest{
		APIVersion: v1alpha1.APIVersion, Token: token, Node: node, MachineID: mid,
		PublicKey: pub, OSVersion: b.Info.OSVersion(), SystemUUID: b.Info.SystemUUID(),
	}
	if err := req.Validate(); err != nil {
		return Enrollment{}, b.quarantine(err.Error())
	}
	resp, err := b.Hive.Enroll(ctx, req)
	if err != nil {
		if isAuthError(err) {
			return Enrollment{}, b.quarantine("enrollment refused: " + err.Error())
		}
		if old != nil {
			return Enrollment{}, fmt.Errorf("enroll with hive: %w", err)
		}
		return Enrollment{}, fmt.Errorf("enroll with hive (will retry): %w", err)
	}
	if resp.Node != node || !resp.Role.Valid() || resp.Token == "" {
		return Enrollment{}, b.quarantine(fmt.Sprintf("hive returned an unusable enrollment (node %q, role %q)", resp.Node, resp.Role))
	}
	if old != nil && resp.Role != old.Role {
		return Enrollment{}, fmt.Errorf("the token was for a %s, but this node is a %s", resp.Role, old.Role)
	}

	// Credentials first, the enrollment record last: a crash in between
	// leaves the node unenrolled rather than enrolled without credentials.
	// 0640: the command hands the group to the unprivileged OS agent.
	if err := fsutil.WriteFileAtomic(b.path(tokenFile), []byte(resp.Token+"\n"), 0o640); err != nil {
		return Enrollment{}, err
	}
	if b.NodeEnv != "" {
		if err := WriteNodeEnv(b.NodeEnv, node, resp.Role); err != nil {
			return Enrollment{}, err
		}
	}
	e := Enrollment{
		APIVersion: v1alpha1.APIVersion, Node: node, Role: resp.Role, ServiceAccount: resp.ServiceAccount,
		MachineID: mid, PublicKey: pub, HiveURL: b.HiveURL, CAFile: b.CAFile, AllowInsecure: b.AllowInsecure, EnrolledAt: resp.EnrolledAt,
		SystemUUID: req.SystemUUID, CertificateAddress: resp.Address,
	}
	if old != nil {
		e.CertificateAddress = old.CertificateAddress // it keeps its certificate
	}
	// Readable by the unprivileged agent: it holds no secret.
	if err := fsutil.WriteJSONAtomic(b.path(enrollmentFile), e, 0o644); err != nil {
		return Enrollment{}, err
	}
	// The token is single use; remove it so it cannot leak later.
	_ = os.Remove(b.TokenFile)
	return e, nil
}

// WriteNodeEnv writes the node ID and role that etcd and the Hive daemon read.
func WriteNodeEnv(path, node string, role v1alpha1.NodeRole) error {
	return fsutil.WriteFileAtomic(path, fmt.Appendf(nil, "PODRAFT_NODE_ID=%s\nARTISAN_NODE_ROLE=%s\n", node, role), 0o644)
}

// LoadEnrollment returns the stored enrollment; a node without one returns an
// error that satisfies errors.Is(err, os.ErrNotExist).
func LoadEnrollment(stateDir string) (Enrollment, error) {
	var e Enrollment
	err := fsutil.ReadJSON(filepath.Join(stateDir, enrollmentFile), &e)
	return e, err
}

func isAuthError(err error) bool { return errors.Is(err, ErrUnauthorized) }

// ErrUnauthorized is what an Enroller wraps when Hive refuses the token
// (unknown, expired, already used or for another node). A refusal
// quarantines the node; any other error is retried on the next start.
var ErrUnauthorized = errors.New("enrollment unauthorized")

// EnsureKey loads or creates the node's ed25519 key and returns the public
// half. Reusing a key left by
// an interrupted enrollment keeps the identity stable.
func (b *Bootstrapper) EnsureKey() (string, error) {
	if pub, err := loadPublicKey(b.path(pubFile)); err == nil {
		if _, err := os.Stat(b.path(keyFile)); err == nil {
			return pub, nil
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate node key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", err
	}
	if err := fsutil.WriteFileAtomic(b.path(keyFile), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return "", err
	}
	enc := base64.StdEncoding.EncodeToString(pub)
	if err := fsutil.WriteFileAtomic(b.path(pubFile), []byte(enc+"\n"), 0o644); err != nil {
		return "", err
	}
	return enc, nil
}

func loadPublicKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read node public key: %w", err)
	}
	enc := strings.TrimSpace(string(data))
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return "", fmt.Errorf("node public key %s is malformed", path)
	}
	return enc, nil
}

// NodeTokenFile is where an enrolled node keeps its credential for Hive.
func NodeTokenFile(stateDir string) string {
	return filepath.Join(stateDir, filepath.FromSlash(tokenFile))
}
