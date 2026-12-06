// Command artisan-os-agent is the unprivileged node-side OS reconciler. It
// reports the node's deployments and health to Hive and carries out the
// maintenance request Hive has for this node through the host broker.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"artisan-os/internal/agent"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/broker"
	"artisan-os/internal/config"
	"artisan-os/internal/diskfree"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/health"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/hostinfo"
	"artisan-os/internal/journal"
)

var version = "dev"

func main() {
	once := flag.Bool("once", false, "Run a single reconcile pass and exit")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	if err := run(*once); err != nil {
		log.Fatalf("artisan-os-agent: %v", err)
	}
}

func run(once bool) error {
	cfg := config.DefaultAgent()
	if _, err := config.Load("os-agent.json", &cfg); err != nil {
		return err
	}
	var enrolled bootstrap.Enrollment
	if err := fsutil.ReadJSON(bootstrap.DefaultStateDir+"/enrollment.json", &enrolled); err != nil {
		return fmt.Errorf("node is not enrolled (run artisan-bootstrap first): %w", err)
	}
	hiveURL := cfg.HiveURL
	if hiveURL == "" {
		hiveURL = enrolled.HiveURL
	}
	hive, err := hiveclient.New(hiveclient.Options{
		BaseURL: hiveURL, TokenFile: cfg.TokenFile, CAFile: cfg.CAFile, AllowInsecure: cfg.AllowInsecure,
	})
	if err != nil {
		return err
	}
	info := hostinfo.Reader{Root: "/"}
	a := &agent.Agent{
		Node:          enrolled.Node,
		Version:       version,
		Host:          broker.Client{Socket: cfg.BrokerSocket},
		Hive:          hive,
		Journal:       journal.Journal{Path: cfg.JournalPath},
		Info:          info,
		Health:        health.Checker{Config: cfg.Health, Info: info},
		RebootTimeout: cfg.RebootTimeout.Duration,
		FreeBytes: func() uint64 {
			n, _ := diskfree.Bytes("/sysroot")
			return n
		},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if once {
		return a.Reconcile(ctx)
	}
	log.Printf("artisan-os-agent %s: reconciling node %s every %s", version, enrolled.Node, cfg.Interval.Duration)
	a.Run(ctx, cfg.Interval.Duration)
	return nil
}
