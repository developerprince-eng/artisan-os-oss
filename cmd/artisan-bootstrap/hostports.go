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

	"artisan-os/internal/config"
	"artisan-os/internal/hostports"
)

// hostPortPeers lets the cluster's nodes, and nobody else, reach published
// ports (ADR 0006).
func hostPortPeers(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(peersCommand, flag.ContinueOnError)
	remembered := fs.Bool("remembered", false, "Apply the nodes of the last run without asking Hive's etcd")
	if err := parse(fs, args); err != nil {
		return err
	}
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	f := &hostports.Firewall{
		StateDir: cfg.StateDir, Rules: hostports.RulesFile, Logf: log.Printf, Nft: nft,
		Registry: func(ctx context.Context) ([]byte, error) {
			args, err := hiveEtcdArgs(os.Getenv)
			if err != nil {
				return nil, err
			}
			return runEtcdctl(ctx, append(args, append([]string{"get"}, hostports.RegistryRange...)...)...)
		},
	}
	if *remembered {
		return f.Remembered(ctx)
	}
	return f.Refresh(ctx)
}

// hiveEtcdArgs reach etcd the way this node's Hive daemon does: the unit reads
// the daemon's own environment files. That covers nodes whose operator wrote
// them (docs/runbooks/enrollment.md) as well as those with a cluster.env.
func hiveEtcdArgs(env func(string) string) ([]string, error) {
	endpoints := env("PODRAFT_ETCD_ENDPOINTS")
	if endpoints == "" {
		return nil, errors.New("PODRAFT_ETCD_ENDPOINTS is not set; start artisan-hostport-peers.service instead")
	}
	args := []string{"--dial-timeout=10s", "--command-timeout=30s", "--write-out=json", "--endpoints=" + endpoints}
	for _, o := range []struct{ flag, name string }{
		{"--cacert=", "PODRAFT_ETCD_CACERT"}, {"--cert=", "PODRAFT_ETCD_CERT"}, {"--key=", "PODRAFT_ETCD_KEY"},
	} {
		if v := env(o.name); v != "" {
			args = append(args, o.flag+v)
		}
	}
	return args, nil
}

func nft(ctx context.Context, script string) error {
	cmd := exec.CommandContext(ctx, "/usr/sbin/nft", "-f", "-")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("nft: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
