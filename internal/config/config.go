// Package config loads the host components' JSON configuration. Vendor
// defaults ship in the image under /usr/lib/artisan; a node may override a
// file with the same name under /etc/artisan, which is node-owned state.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"artisan-os/internal/broker"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/health"
)

// Search directories, highest precedence first.
var (
	EtcDir    = "/etc/artisan"
	VendorDir = "/usr/lib/artisan"
)

// Load decodes the first of EtcDir/name and VendorDir/name that exists
// into v. Neither existing is not an error: v keeps its defaults.
func Load(name string, v any) (string, error) {
	for _, dir := range []string{EtcDir, VendorDir} {
		p := filepath.Join(dir, name)
		err := fsutil.ReadJSON(p, v)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return p, fmt.Errorf("load %s: %w", p, err)
		}
	}
	return "", nil
}

// Duration is a time.Duration written as "30s" in JSON.
type Duration struct{ time.Duration }

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	s := string(b)
	if len(s) < 2 || s[0] != '"' {
		return fmt.Errorf("duration %s must be a string like \"30s\"", s)
	}
	v, err := time.ParseDuration(s[1 : len(s)-1])
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) { return []byte(`"` + d.String() + `"`), nil }

// Agent configures artisan-os-agent (os-agent.json).
type Agent struct {
	HiveURL       string        `json:"hive_url"`
	CAFile        string        `json:"ca_file,omitempty"`
	AllowInsecure bool          `json:"allow_insecure,omitempty"`
	TokenFile     string        `json:"token_file"`
	BrokerSocket  string        `json:"broker_socket"`
	JournalPath   string        `json:"journal_path"`
	Interval      Duration      `json:"interval"`
	RebootTimeout Duration      `json:"reboot_timeout"`
	Health        health.Config `json:"health"`
}

// DefaultAgent returns the agent defaults.
func DefaultAgent() Agent {
	return Agent{
		TokenFile:     "/var/lib/artisan/credentials/hive.token",
		BrokerSocket:  broker.DefaultSocket,
		JournalPath:   "/var/lib/artisan/maintenance/journal.json",
		Interval:      Duration{15 * time.Second},
		RebootTimeout: Duration{15 * time.Minute},
		Health:        health.Config{SELinux: true, Units: []string{"podraft-daemon.service"}},
	}
}

// Broker configures artisan-host-broker (broker.json).
type Broker struct {
	Policy broker.Policy `json:"policy"`
	// AllowedUsers are resolved to UIDs at start (sysusers allocates the
	// agent's UID per installation) and added to Policy.AllowedUIDs.
	AllowedUsers []string `json:"allowed_users,omitempty"`
	Timeout      Duration `json:"timeout"`
}

// Bootstrap configures artisan-bootstrap (bootstrap.json).
type Bootstrap struct {
	HiveURL        string `json:"hive_url"`
	CAFile         string `json:"ca_file,omitempty"`
	AllowInsecure  bool   `json:"allow_insecure,omitempty"`
	Node           string `json:"node,omitempty"`
	TokenFile      string `json:"token_file"`
	StateDir       string `json:"state_dir"`
	NodeEnv        string `json:"node_env"`
	MinFreeBytes   uint64 `json:"min_free_bytes"`
	RequireSELinux bool   `json:"require_selinux"`
	CheckCPU       bool   `json:"check_cpu"`
	// NotBefore is the image build time (RFC 3339); the clock must not be
	// earlier.
	NotBefore string `json:"not_before,omitempty"`
}

// DefaultBootstrap returns the bootstrap defaults.
func DefaultBootstrap() Bootstrap {
	return Bootstrap{
		TokenFile: "/etc/artisan/enrollment.token", StateDir: "/var/lib/artisan", NodeEnv: "/etc/artisan/node.env",
		MinFreeBytes: 2 << 30, RequireSELinux: true, CheckCPU: true,
	}
}
