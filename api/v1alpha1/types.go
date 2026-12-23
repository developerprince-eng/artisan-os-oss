// Package v1alpha1 is the versioned wire contract between Artisan OS nodes
// and the Hive OS Lifecycle Manager (OSLM).
//
// The node OS agent pulls work: it reports what it observes with PUT
// /api/v1/os/nodes/{node}/status and reads its single pending maintenance
// request with GET /api/v1/os/nodes/{node}/maintenance. Hive never pushes
// commands into a node, so a node keeps running its workloads unchanged
// while Hive or Hub is unreachable.
//
// Hive mirrors these types in internal/oslm/domain; a change here is a
// protocol change and must bump ProtocolVersion and stay readable by every
// Hive release inside the supported compatibility window.
package v1alpha1

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// APIVersion names this contract.
const APIVersion = "os.artisan.io/v1alpha1"

// ProtocolVersion is the agent protocol this package speaks. Releases
// declare the range of protocol versions their agent supports, and the
// OSLM refuses to target a node whose agent is outside it.
const ProtocolVersion = 1

// ErrInvalid wraps every validation failure in this package.
var ErrInvalid = errors.New("invalid os request")

// Action is a typed, allowlisted maintenance action. There is deliberately
// no generic "exec": the agent rejects anything else.
type Action string

// Maintenance actions.
const (
	// ActionStage downloads and stages TargetImage as the next deployment
	// while workloads keep running. It never reboots, and no other restart
	// boots the image either: only Activate does.
	ActionStage Action = "Stage"
	// ActionActivate reboots into the staged deployment. Hive issues it
	// only after the node is cordoned and drained.
	ActionActivate Action = "Activate"
	// ActionRollback selects the previous deployment and reboots into it.
	ActionRollback Action = "Rollback"
)

// Valid reports whether a is an allowlisted action.
func (a Action) Valid() bool {
	switch a {
	case ActionStage, ActionActivate, ActionRollback:
		return true
	}
	return false
}

// Reboots reports whether the action ends in a reboot.
func (a Action) Reboots() bool { return a == ActionActivate || a == ActionRollback }

var (
	digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	// imagePattern is registry/repository@sha256:<hex>. Tags are rejected:
	// rollouts always pin the exact digest that was tested and signed.
	imagePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)+@sha256:[a-f0-9]{64}$`)
	namePattern  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// ValidDigest reports whether d is a sha256 content digest.
func ValidDigest(d string) bool { return digestPattern.MatchString(d) }

// ValidImageRef reports whether ref is a digest-pinned image reference.
func ValidImageRef(ref string) bool { return imagePattern.MatchString(ref) }

// ValidName reports whether s is a DNS-label style name.
func ValidName(s string) bool { return namePattern.MatchString(s) }

// DigestOf returns the digest of a digest-pinned image reference.
func DigestOf(ref string) string {
	if _, d, ok := strings.Cut(ref, "@"); ok {
		return d
	}
	return ""
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// MaintenanceRequest is the one action the OSLM wants a node to take next.
type MaintenanceRequest struct {
	APIVersion string `json:"api_version"`
	// OperationID identifies this action; the agent executes each
	// operation at most once, so retries never cause a second reboot.
	OperationID string `json:"operation_id"`
	Rollout     string `json:"rollout"`
	Node        string `json:"node"`
	Action      Action `json:"action"`
	// TargetImage is the digest-pinned image to stage (Stage) or the
	// deployment expected to boot (Activate).
	TargetImage string `json:"target_image,omitempty"`
	// PreviousDigest is the deployment booted before the rollout started;
	// Rollback must return to it.
	PreviousDigest string `json:"previous_digest,omitempty"`
	// FencingEpoch is the Hive leadership epoch that issued the request.
	// The agent refuses a request older than the highest epoch it has
	// seen, so a deposed leader cannot drive the node.
	FencingEpoch int64     `json:"fencing_epoch"`
	IssuedAt     time.Time `json:"issued_at"`
	// Expiry bounds how long the request may be acted on.
	Expiry time.Time `json:"expiry"`
}

// Validate checks the request's shape. It does not check trust: the broker
// enforces the registry allowlist and the image signature policy.
func (r MaintenanceRequest) Validate(node string, now time.Time) error {
	switch {
	case r.APIVersion != APIVersion:
		return invalid("api_version %q, want %q", r.APIVersion, APIVersion)
	case r.OperationID == "" || len(r.OperationID) > 128 || strings.ContainsAny(r.OperationID, "/ \x00"):
		return invalid("operation_id %q", r.OperationID)
	case r.Node != node:
		return invalid("request is for node %q, not %q", r.Node, node)
	case !r.Action.Valid():
		return invalid("action %q is not allowed", r.Action)
	case r.FencingEpoch <= 0:
		return invalid("fencing_epoch must be positive")
	case !r.Expiry.IsZero() && !now.Before(r.Expiry):
		return invalid("request %s expired at %s", r.OperationID, r.Expiry.Format(time.RFC3339))
	}
	if r.Action != ActionRollback && !ValidImageRef(r.TargetImage) {
		return invalid("target_image %q must be registry/repository@sha256:<digest>", r.TargetImage)
	}
	if r.Action == ActionRollback && !ValidDigest(r.PreviousDigest) {
		return invalid("rollback needs previous_digest")
	}
	return nil
}

// OperationState is how far the agent got with an operation.
type OperationState string

// Operation states.
const (
	OperationRunning   OperationState = "Running"
	OperationSucceeded OperationState = "Succeeded"
	OperationFailed    OperationState = "Failed"
)

// OperationReport is the agent's record of the last operation it accepted.
type OperationReport struct {
	OperationID string         `json:"operation_id"`
	Action      Action         `json:"action"`
	State       OperationState `json:"state"`
	Message     string         `json:"message,omitempty"`
	// BootIDBefore is the boot ID when a reboot was requested; a status
	// with a different BootID proves the reboot happened.
	BootIDBefore string    `json:"boot_id_before,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Deployment is one bootc deployment slot.
type Deployment struct {
	Image   string `json:"image,omitempty"`
	Digest  string `json:"digest,omitempty"`
	Version string `json:"version,omitempty"`
}

// HealthCheck is one post-boot gate.
type HealthCheck struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Message string `json:"message,omitempty"`
}

// NodeOSStatus is what the agent observes on its host.
type NodeOSStatus struct {
	APIVersion      string        `json:"api_version"`
	Node            string        `json:"node"`
	BootID          string        `json:"boot_id"`
	MachineID       string        `json:"machine_id,omitempty"`
	OSVersion       string        `json:"os_version,omitempty"`
	KernelVersion   string        `json:"kernel_version,omitempty"`
	AgentVersion    string        `json:"agent_version,omitempty"`
	ProtocolVersion int           `json:"protocol_version"`
	Booted          Deployment    `json:"booted"`
	Staged          *Deployment   `json:"staged,omitempty"`
	Rollback        *Deployment   `json:"rollback,omitempty"`
	Health          []HealthCheck `json:"health,omitempty"`
	// FreeDeploymentBytes is free space where deployments are staged.
	FreeDeploymentBytes uint64           `json:"free_deployment_bytes,omitempty"`
	LastOperation       *OperationReport `json:"last_operation,omitempty"`
	ObservedAt          time.Time        `json:"observed_at"`
}

// Healthy reports whether every health check passed. A status without
// checks is not healthy: validation needs evidence.
func (s NodeOSStatus) Healthy() bool {
	if len(s.Health) == 0 {
		return false
	}
	for _, h := range s.Health {
		if !h.Passed {
			return false
		}
	}
	return true
}

// Validate checks a status before it is published.
func (s NodeOSStatus) Validate() error {
	switch {
	case s.APIVersion != APIVersion:
		return invalid("api_version %q", s.APIVersion)
	case !ValidName(s.Node):
		return invalid("node %q", s.Node)
	case s.BootID == "":
		return invalid("boot_id is required")
	case s.Booted.Digest != "" && !ValidDigest(s.Booted.Digest):
		return invalid("booted digest %q", s.Booted.Digest)
	}
	return nil
}

// NodeRole is a signed, authorized role assigned at enrollment.
type NodeRole string

// Node roles (blueprint §2.1).
const (
	RoleControlPlane NodeRole = "control-plane"
	RoleWorker       NodeRole = "worker"
	RoleCombined     NodeRole = "combined"
	RoleOperator     NodeRole = "operator"
)

// Valid reports whether r is a known role.
func (r NodeRole) Valid() bool {
	switch r {
	case RoleControlPlane, RoleWorker, RoleCombined, RoleOperator:
		return true
	}
	return false
}

// EnrollmentRequest is sent once by artisan-bootstrap with a one-time token.
type EnrollmentRequest struct {
	APIVersion string `json:"api_version"`
	// Token is the one-time enrollment token; it is never stored in the
	// image and is consumed by the first successful enrollment.
	Token     string `json:"token"`
	Node      string `json:"node"`
	MachineID string `json:"machine_id"`
	// PublicKey is the node-generated ed25519 public key (base64); the
	// private key never leaves the node.
	PublicKey string `json:"public_key"`
	OSVersion string `json:"os_version,omitempty"`
	// BootedDigest lets Hive refuse an image it does not know.
	BootedDigest string `json:"booted_digest,omitempty"`
	// SystemUUID is the machine's DMI product UUID. A token made for one
	// machine is refused on any other.
	SystemUUID string `json:"system_uuid,omitempty"`
}

// Validate checks the request's shape.
func (r EnrollmentRequest) Validate() error {
	switch {
	case r.APIVersion != APIVersion:
		return invalid("api_version %q", r.APIVersion)
	case r.Token == "":
		return invalid("token is required")
	case !ValidName(r.Node):
		return invalid("node %q", r.Node)
	case len(r.MachineID) != 32:
		return invalid("machine_id must be 32 hex characters")
	case r.PublicKey == "":
		return invalid("public_key is required")
	}
	return nil
}

// EnrollmentResponse carries the node's credentials and authorized role.
type EnrollmentResponse struct {
	APIVersion string   `json:"api_version"`
	Node       string   `json:"node"`
	Role       NodeRole `json:"role"`
	// ServiceAccount is the node identity in Hive RBAC.
	ServiceAccount string `json:"service_account"`
	// Token authenticates the node's agents to Hive; shown only once.
	Token       string    `json:"token"`
	EnrolledAt  time.Time `json:"enrolled_at"`
	ClusterName string    `json:"cluster_name,omitempty"`
	// Address is set when the node gets its certificate from Hive, and is the
	// address that certificate is for.
	Address string `json:"address,omitempty"`
}

// NodeMaterial is what an enrolled node collects from Hive to run its daemon.
type NodeMaterial struct {
	SignedCertificate
	SecretsKey string `json:"secrets_key"`
}

// SignedCertificate is the signer's answer to a node's certificate request.
type SignedCertificate struct {
	Certificate   string   `json:"certificate"`
	ClusterCA     string   `json:"cluster_ca"`
	EtcdEndpoints []string `json:"etcd_endpoints"`
}

// CertificateRequest is a node's request as the signer sees it.
type CertificateRequest struct {
	Node    string `json:"node"`
	Address string `json:"address"`
	CSR     string `json:"csr"`
}

// ReleaseMetadata describes one built Artisan OS image (blueprint §4.3).
type ReleaseMetadata struct {
	APIVersion    string `json:"api_version"`
	OSVersion     string `json:"os_version"`
	RockyVersion  string `json:"rocky_version"`
	Architecture  string `json:"architecture"`
	Image         string `json:"image"`
	KernelVersion string `json:"kernel_version,omitempty"`
	PodmanVersion string `json:"podman_version,omitempty"`
	// MinProtocol and MaxProtocol bound the agent protocol of the image.
	MinProtocol int `json:"min_protocol"`
	MaxProtocol int `json:"max_protocol"`
	// UpgradeFrom lists the os_versions this release may be staged over.
	UpgradeFrom []string `json:"upgrade_from,omitempty"`
	// RollbackSafe is false when the release migrates persistent state
	// irreversibly; the OSLM then never rolls a node back automatically.
	RollbackSafe    bool   `json:"rollback_safe"`
	SigningIdentity string `json:"signing_identity,omitempty"`
	SBOMDigest      string `json:"sbom_digest,omitempty"`
	MinFirmware     string `json:"min_firmware,omitempty"`
	// Channel is a discovery pointer only; rollouts use the image digest.
	Channel   string    `json:"channel,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Validate checks release metadata before it is published.
func (m ReleaseMetadata) Validate() error {
	switch {
	case m.APIVersion != APIVersion:
		return invalid("api_version %q", m.APIVersion)
	case m.OSVersion == "":
		return invalid("os_version is required")
	case m.Architecture != "x86_64" && m.Architecture != "aarch64":
		return invalid("architecture %q", m.Architecture)
	case !ValidImageRef(m.Image):
		return invalid("image %q must be digest-pinned", m.Image)
	case m.MinProtocol <= 0 || m.MaxProtocol < m.MinProtocol:
		return invalid("protocol range %d-%d", m.MinProtocol, m.MaxProtocol)
	}
	switch m.Channel {
	case "", "dev", "candidate", "canary", "stable":
		return nil
	}
	return invalid("channel %q", m.Channel)
}
