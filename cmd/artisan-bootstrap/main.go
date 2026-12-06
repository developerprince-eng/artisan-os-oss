// Command artisan-bootstrap validates the host and enrolls it with Hive on
// first boot; on later boots it verifies the stored identity and starts the
// node's role services.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/config"
	"artisan-os/internal/diskfree"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/hostinfo"
)

var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatalf("artisan-bootstrap: %v", err)
	}
}

func run() error {
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	if cfg.HiveURL == "" {
		return errors.New("hive_url is not configured in /etc/artisan/bootstrap.json")
	}
	hive, err := hiveclient.New(hiveclient.Options{BaseURL: cfg.HiveURL, CAFile: cfg.CAFile, AllowInsecure: cfg.AllowInsecure})
	if err != nil {
		return err
	}
	node := cfg.Node
	if node == "" {
		h, err := os.Hostname()
		if err != nil {
			return err
		}
		node, _, _ = strings.Cut(strings.ToLower(h), ".")
	}
	b := &bootstrap.Bootstrapper{
		Node: node, HiveURL: cfg.HiveURL, StateDir: cfg.StateDir, TokenFile: cfg.TokenFile, NodeEnv: cfg.NodeEnv,
		Hive: enroller{hive}, Systemd: systemctl{}, Info: hostinfo.Reader{Root: "/"},
		MinFreeBytes: cfg.MinFreeBytes, FreeBytes: diskfree.Bytes,
		CheckCPU: cfg.CheckCPU, RequireSELinux: cfg.RequireSELinux,
	}
	if cfg.NotBefore != "" {
		if b.NotBefore, err = time.Parse(time.RFC3339, cfg.NotBefore); err != nil {
			return fmt.Errorf("not_before: %w", err)
		}
	}
	e, err := b.Run(context.Background())
	if err != nil {
		return err
	}
	if err := shareWithAgent(cfg.StateDir+"/credentials/hive.token", "artisan-os-agent"); err != nil {
		return err
	}
	log.Printf("artisan-bootstrap %s: node %s enrolled as %s", version, e.Node, e.Role)
	return nil
}

// enroller maps Hive's refusal onto bootstrap's quarantine signal.
type enroller struct{ c *hiveclient.Client }

func (e enroller) Enroll(ctx context.Context, req v1alpha1.EnrollmentRequest) (v1alpha1.EnrollmentResponse, error) {
	resp, err := e.c.Enroll(ctx, req)
	if errors.Is(err, hiveclient.ErrUnauthorized) {
		return resp, fmt.Errorf("%w: %w", bootstrap.ErrUnauthorized, err)
	}
	return resp, err
}

// shareWithAgent gives the agent's group read access to the node token.
func shareWithAgent(path, group string) error {
	g, err := user.LookupGroup(group)
	if err != nil {
		return fmt.Errorf("look up group %s: %w", group, err)
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return err
	}
	if err := os.Chown(path, 0, gid); err != nil {
		return fmt.Errorf("chown %s: %w", path, err)
	}
	return os.Chmod(path, 0o640)
}

type systemctl struct{}

func (systemctl) EnableNow(ctx context.Context, units ...string) error {
	args := append([]string{"enable", "--now", "--no-block", "--"}, units...)
	out, err := exec.CommandContext(ctx, "/usr/bin/systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl enable --now %s: %w: %s", strings.Join(units, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
