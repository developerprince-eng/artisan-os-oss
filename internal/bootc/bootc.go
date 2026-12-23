// Package bootc is the update-provider adapter over the bootc CLI. It runs a
// fixed binary with arguments it builds itself (never a shell), and only the
// privileged host broker uses it.
//
// The exact CLI surface is pinned to the bootc version in the base image
// and must be revalidated whenever that version changes (blueprint G0).
package bootc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"artisan-os/api/v1alpha1"
)

// DefaultBinary is the bootc executable on an Artisan OS host.
const DefaultBinary = "/usr/bin/bootc"

// DefaultSkopeo reads an image's configuration without pulling it. bootc
// requires it for its own pulls, so it is always there.
const DefaultSkopeo = "/usr/bin/skopeo"

// VersionLabel holds the release version inside the image.
const VersionLabel = "org.opencontainers.image.version"

// authFiles are where bootc looks for registry credentials, in its order.
var authFiles = []string{"/run/ostree/auth.json", "/etc/ostree/auth.json", "/usr/lib/ostree/auth.json"}

// DefaultOSTree holds a deployment bootc has staged without a hold.
const DefaultOSTree = "/usr/bin/ostree"

// Runner executes a command and returns its standard output.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner runs real processes.
type ExecRunner struct{}

// Run implements Runner. Standard error is folded into the error.
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 512 {
			msg = msg[len(msg)-512:]
		}
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return out, nil
}

// Status is the host's deployment slots.
type Status struct {
	Booted   v1alpha1.Deployment  `json:"booted"`
	Staged   *v1alpha1.Deployment `json:"staged,omitempty"`
	Rollback *v1alpha1.Deployment `json:"rollback,omitempty"`
	// StagedHeld means a restart does not boot the staged deployment; it is
	// dropped instead, until Release.
	StagedHeld bool `json:"staged_held,omitempty"`
}

// Client drives bootc.
type Client struct {
	Runner Runner
	Binary string
	Skopeo string
	OSTree string
}

// New returns a client for the real bootc binary.
func New() *Client { return &Client{Runner: ExecRunner{}, Binary: DefaultBinary} }

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	bin := c.Binary
	if bin == "" {
		bin = DefaultBinary
	}
	return c.Runner.Run(ctx, bin, args...)
}

// host mirrors the parts of bootc's BootcHost JSON the agent needs.
type host struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Status     struct {
		Booted   *bootEntry `json:"booted"`
		Staged   *bootEntry `json:"staged"`
		Rollback *bootEntry `json:"rollback"`
	} `json:"status"`
}

type bootEntry struct {
	Image *struct {
		Image struct {
			Image     string `json:"image"`
			Transport string `json:"transport"`
		} `json:"image"`
		Version     string `json:"version"`
		ImageDigest string `json:"imageDigest"`
	} `json:"image"`
	DownloadOnly bool `json:"downloadOnly"`
}

func (b *bootEntry) deployment() *v1alpha1.Deployment {
	if b == nil || b.Image == nil {
		return nil
	}
	return &v1alpha1.Deployment{Image: b.Image.Image.Image, Digest: b.Image.ImageDigest, Version: b.Image.Version}
}

// ErrNotBootc means the host is not running a bootc deployment.
var ErrNotBootc = errors.New("host is not booted from a bootc image deployment")

// Inspect reads the deployment slots.
func (c *Client) Inspect(ctx context.Context) (Status, error) {
	out, err := c.run(ctx, "status", "--format=json")
	if err != nil {
		return Status{}, err
	}
	return ParseStatus(out)
}

// ParseStatus decodes `bootc status --format=json`.
func ParseStatus(data []byte) (Status, error) {
	var h host
	if err := json.Unmarshal(data, &h); err != nil {
		return Status{}, fmt.Errorf("decode bootc status: %w", err)
	}
	if h.Kind != "" && h.Kind != "BootcHost" {
		return Status{}, fmt.Errorf("decode bootc status: unexpected kind %q", h.Kind)
	}
	booted := h.Status.Booted.deployment()
	if booted == nil {
		return Status{}, ErrNotBootc
	}
	st := Status{Booted: *booted, Staged: h.Status.Staged.deployment(), Rollback: h.Status.Rollback.deployment()}
	st.StagedHeld = st.Staged != nil && h.Status.Staged.DownloadOnly
	return st, nil
}

// Stage pulls ref and stages it, held: no restart boots it before Release, so
// a release that is refused or abandoned after staging never runs. The
// container signature policy (/etc/containers/policy.json) is enforced, so
// an unsigned or untrusted image is rejected before it is staged.
func (c *Client) Stage(ctx context.Context, ref string) error {
	if !v1alpha1.ValidImageRef(ref) {
		return fmt.Errorf("refusing to stage %q: not a digest-pinned image reference", ref)
	}
	if _, err := c.run(ctx, "switch", "--download-only", "--transport", "registry", "--enforce-container-sigpolicy", "--retain", ref); err != nil {
		return err
	}
	// bootc 1.17 leaves an image that was already staged as it was, and
	// succeeds: without --download-only then, it is not held now.
	st, err := c.Inspect(ctx)
	if err != nil {
		return fmt.Errorf("check that the staged image is held: %w", err)
	}
	if st.Staged == nil || st.StagedHeld {
		return nil
	}
	return c.Hold(ctx)
}

// Hold keeps restarts from booting the staged deployment. bootc can only hold
// what it is about to stage.
func (c *Client) Hold(ctx context.Context) error {
	bin := c.OSTree
	if bin == "" {
		bin = DefaultOSTree
	}
	_, err := c.Runner.Run(ctx, bin, "admin", "lock-finalization")
	return err
}

// Release lets the next restart boot the staged deployment. It does not
// reboot, and does nothing when the deployment is not held.
func (c *Client) Release(ctx context.Context) error {
	_, err := c.run(ctx, "switch", "--from-downloaded")
	return err
}

// ImageVersion returns the version label of a digest-pinned image. The digest
// covers the manifest and through it the configuration, so the label is the
// one that was signed. The signature itself is checked by Stage.
func (c *Client) ImageVersion(ctx context.Context, ref string) (string, error) {
	if !v1alpha1.ValidImageRef(ref) {
		return "", fmt.Errorf("refusing to read %q: not a digest-pinned image reference", ref)
	}
	bin := c.Skopeo
	if bin == "" {
		bin = DefaultSkopeo
	}
	args := []string{"inspect", "--config"}
	for _, f := range authFiles {
		if _, err := os.Stat(f); err == nil {
			args = append(args, "--authfile", f)
			break
		}
	}
	out, err := c.Runner.Run(ctx, bin, append(args, "docker://"+ref)...)
	if err != nil {
		return "", err
	}
	var image struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := json.Unmarshal(out, &image); err != nil {
		return "", fmt.Errorf("decode image configuration: %w", err)
	}
	version := image.Config.Labels[VersionLabel]
	if version == "" {
		return "", fmt.Errorf("the image has no %s label", VersionLabel)
	}
	return version, nil
}

// Rollback queues the rollback deployment for the next boot. It does not
// reboot.
func (c *Client) Rollback(ctx context.Context) error {
	_, err := c.run(ctx, "rollback")
	return err
}

// Rebooter asks systemd for an orderly reboot.
type Rebooter struct {
	Runner Runner
	// Systemctl defaults to /usr/bin/systemctl.
	Systemctl string
}

// Reboot implements the reboot provider.
func (r Rebooter) Reboot(ctx context.Context) error {
	bin := r.Systemctl
	if bin == "" {
		bin = "/usr/bin/systemctl"
	}
	runner := r.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	_, err := runner.Run(ctx, bin, "reboot", "--message=artisan-os: maintenance reboot requested by Hive")
	return err
}
