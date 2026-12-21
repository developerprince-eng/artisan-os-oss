// Package health runs the post-boot gates the OS agent reports to Hive.
// Hive uncordons a node only when every gate passes for the whole
// observation window, so a check that cannot run counts as failed.
package health

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootc"
	"artisan-os/internal/hostinfo"
)

// Config selects the gates. It is read from /etc/artisan/os-agent.json so
// each role can add its own units.
type Config struct {
	// SELinux requires SELinux to be enforcing.
	SELinux bool `json:"selinux"`
	// Units must be active, e.g. podraft-daemon.service.
	Units []string `json:"units,omitempty"`
	// Paths must exist, e.g. a Podman API socket or a WireGuard interface
	// under /sys/class/net.
	Paths []string `json:"paths,omitempty"`
}

// Require adds units that are not listed yet.
func (c *Config) Require(units ...string) {
	for _, u := range units {
		if !slices.Contains(c.Units, u) {
			c.Units = append(c.Units, u)
		}
	}
}

// Checker evaluates the configured gates.
type Checker struct {
	Config Config
	Info   hostinfo.Reader
	// Runner runs systemctl; defaults to the real one.
	Runner bootc.Runner
	// Stat checks paths; defaults to os.Stat.
	Stat func(string) (os.FileInfo, error)
}

// Run evaluates every gate.
func (c Checker) Run(ctx context.Context) []v1alpha1.HealthCheck {
	var out []v1alpha1.HealthCheck
	if c.Config.SELinux {
		hc := v1alpha1.HealthCheck{Name: "selinux-enforcing", Passed: c.Info.SELinuxEnforcing()}
		if !hc.Passed {
			hc.Message = "SELinux is not enforcing"
		}
		out = append(out, hc)
	}
	for _, unit := range c.Config.Units {
		out = append(out, c.unit(ctx, unit))
	}
	stat := c.Stat
	if stat == nil {
		stat = os.Stat
	}
	for _, p := range c.Config.Paths {
		hc := v1alpha1.HealthCheck{Name: "path:" + p, Passed: true}
		if _, err := stat(p); err != nil {
			hc.Passed, hc.Message = false, err.Error()
		}
		out = append(out, hc)
	}
	return out
}

func (c Checker) unit(ctx context.Context, unit string) v1alpha1.HealthCheck {
	hc := v1alpha1.HealthCheck{Name: "unit:" + unit}
	if strings.ContainsAny(unit, " /\x00") || strings.HasPrefix(unit, "-") {
		hc.Message = "invalid unit name"
		return hc
	}
	runner := c.Runner
	if runner == nil {
		runner = bootc.ExecRunner{}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// is-active exits non-zero for inactive units; the state is on stdout.
	out, _ := runner.Run(ctx, "/usr/bin/systemctl", "is-active", "--", unit)
	state := strings.TrimSpace(string(out))
	hc.Passed = state == "active"
	if !hc.Passed {
		hc.Message = fmt.Sprintf("unit is %q", state)
	}
	return hc
}
