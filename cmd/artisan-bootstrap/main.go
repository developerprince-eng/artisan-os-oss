// Command artisan-bootstrap validates the host and enrolls it with Hive on
// first boot; on later boots it verifies the stored identity and starts the
// node's role services. Three commands are for operators only: create-cluster
// starts a new cluster, add-node prepares a node to join it, and enroll-again
// gives a running node a new identity. A timer runs
// refresh-control-plane to follow a growing control plane (ADR 0004).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/cluster"
	"artisan-os/internal/config"
	"artisan-os/internal/diskfree"
	"artisan-os/internal/filelock"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/hostinfo"
)

var version = "dev"

// exitQuarantined tells systemd not to retry (RestartPreventExitStatus= in
// artisan-bootstrap.service): only an operator can lift a quarantine.
const exitQuarantined = 77

func main() {
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Usage = usage
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	start := join
	if flag.NArg() > 0 {
		start = func() error { return operatorCommand(flag.Args()) }
	}
	if err := start(); err != nil {
		log.Printf("artisan-bootstrap: %v", err)
		if errors.Is(err, bootstrap.ErrQuarantined) {
			os.Exit(exitQuarantined)
		}
		os.Exit(1)
	}
}

// join is what artisan-bootstrap.service runs at every boot: enroll the node,
// or verify its enrollment. It never creates a cluster.
func join() error {
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	release, err := lock(0)
	if err != nil {
		return err
	}
	defer release()
	p := paths(cfg)
	if err := cluster.Interrupted(p); err != nil {
		return err
	}
	b, err := newBootstrapper(cfg)
	if err != nil {
		return err
	}
	ctx := context.Background()
	joiner := &cluster.Joiner{Paths: p, HostNode: b.Node, LocalAddress: cluster.LocalAddress, OpenPorts: openPorts, ShareWithEtcd: shareWithEtcd}
	etcd := &cluster.EtcdJoiner{Paths: p, Etcd: etcdctl(p), Systemd: systemctl{}, Timeout: 10 * time.Minute, Poll: 5 * time.Second, Logf: log.Printf}
	b.BeforeServices = func(ctx context.Context, e bootstrap.Enrollment) error {
		if err := joiner.Discard(e); err != nil {
			log.Printf("warning: %v", err)
		}
		if err := certificates(p).Collect(ctx, e); err != nil {
			return err
		}
		return etcd.Join(ctx)
	}

	_, err = bootstrap.LoadEnrollment(cfg.StateDir)
	known := err == nil
	_, quarantined := b.Quarantined()
	if errors.Is(err, os.ErrNotExist) && !quarantined {
		file, err := joiner.Install(ctx)
		if err != nil {
			return err
		}
		if file != nil {
			b.HiveURL, b.CAFile, b.AllowInsecure, b.Token = file.HiveURL, p.CAFile(), false, file.Token
		}
		if b.HiveURL == "" {
			return fmt.Errorf("hive_url is not configured in /etc/artisan/bootstrap.json and there is no %s; to start a new cluster instead, run artisan-bootstrap %s", p.JoinFile(), createCommand)
		}
		hive, err := hiveclient.New(hiveclient.Options{BaseURL: b.HiveURL, CAFile: b.CAFile, AllowInsecure: b.AllowInsecure})
		if err != nil {
			return err
		}
		b.Hive = enroller{hive}
	}
	e, err := b.Run(ctx)
	if err != nil {
		return err
	}
	if w := cluster.ExpiryWarning(p, time.Now()); w != "" {
		log.Printf("warning: %s", w)
	}
	if known {
		if _, err := os.Stat(cfg.TokenFile); err == nil {
			log.Print(unusedToken(cfg.TokenFile, e.Node))
		}
		log.Printf("artisan-bootstrap %s: node %s was already enrolled as %s", version, e.Node, e.Role)
		return nil
	}
	log.Printf("artisan-bootstrap %s: node %s enrolled as %s", version, e.Node, e.Role)
	return nil
}

// lock keeps the service and an operator's command from changing this node's
// identity at the same time.
func lock(wait time.Duration) (func(), error) {
	return filelock.Acquire("/run/artisan/bootstrap.lock", wait)
}

// newBootstrapper prepares enrollment for this host. Hive is set by the
// caller; verifying an existing enrollment does not need it.
func newBootstrapper(cfg config.Bootstrap) (*bootstrap.Bootstrapper, error) {
	node := cfg.Node
	if node == "" {
		h, err := os.Hostname()
		if err != nil {
			return nil, err
		}
		node, _, _ = strings.Cut(strings.ToLower(h), ".")
	}
	b := &bootstrap.Bootstrapper{
		Node: node, HiveURL: cfg.HiveURL, StateDir: cfg.StateDir, TokenFile: cfg.TokenFile, NodeEnv: cfg.NodeEnv,
		Systemd: systemctl{}, Info: hostinfo.Reader{Root: "/"},
		MinFreeBytes: cfg.MinFreeBytes, FreeBytes: diskfree.Bytes,
		CheckCPU: cfg.CheckCPU, RequireSELinux: cfg.RequireSELinux,
		CAFile: cfg.CAFile, AllowInsecure: cfg.AllowInsecure,
		ShareToken: func(p string) error { return shareWithAgent(p, "artisan-os-agent") },
	}
	if cfg.NotBefore != "" {
		var err error
		if b.NotBefore, err = time.Parse(time.RFC3339, cfg.NotBefore); err != nil {
			return nil, fmt.Errorf("not_before: %w", err)
		}
	}
	return b, nil
}

// enroller maps Hive's refusal onto bootstrap's quarantine signal.
type enroller struct{ c bootstrap.Enroller }

func (e enroller) Enroll(ctx context.Context, req v1alpha1.EnrollmentRequest) (v1alpha1.EnrollmentResponse, error) {
	resp, err := e.c.Enroll(ctx, req)
	if errors.Is(err, hiveclient.ErrUnauthorized) {
		return resp, fmt.Errorf("%w: %w", bootstrap.ErrUnauthorized, err)
	}
	return resp, err
}

// shareWithAgent gives the agent's group read access to the node token.
func shareWithAgent(path, group string) error {
	if err := giveToGroup(path, group); err != nil {
		return err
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
