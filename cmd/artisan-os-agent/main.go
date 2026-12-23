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
	"artisan-os/internal/cluster"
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
	report := flag.Bool("report", false, "Report the node's status once, without executing anything, and exit")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	if err := run(*report); err != nil {
		log.Fatalf("artisan-os-agent: %v", err)
	}
}

func run(reportOnly bool) error {
	cfg := config.DefaultAgent()
	if _, err := config.Load("os-agent.json", &cfg); err != nil {
		return err
	}
	var enrolled bootstrap.Enrollment
	if err := fsutil.ReadJSON(bootstrap.DefaultStateDir+"/enrollment.json", &enrolled); err != nil {
		return fmt.Errorf("node is not enrolled (run artisan-bootstrap first): %w", err)
	}
	// Unless configured otherwise, use the cluster this node enrolled with,
	// under the same trust settings.
	urls := func() []string { return []string{cfg.HiveURL} }
	if cfg.HiveURL == "" {
		cfg.CAFile, cfg.AllowInsecure = enrolled.CAFile, enrolled.AllowInsecure
		urls = func() []string { return hiveURLs(bootstrap.DefaultStateDir, enrolled.HiveURL) }
	}
	// Fail at the start, not in every pass, when the settings cannot work.
	options := hiveclient.Options{TokenFile: cfg.TokenFile, CAFile: cfg.CAFile, AllowInsecure: cfg.AllowInsecure}
	for _, u := range urls() {
		o := options
		o.BaseURL = u
		if _, err := hiveclient.New(o); err != nil {
			return err
		}
	}
	info := hostinfo.Reader{Root: "/"}
	cfg.Health.Require(bootstrap.GateUnits(enrolled.Role)...)
	a := &agent.Agent{
		Node:          enrolled.Node,
		Version:       version,
		Host:          broker.Client{Socket: cfg.BrokerSocket},
		Hive:          &hiveclient.Failover{URLs: urls, Options: options},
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
	if reportOnly {
		return a.ReportOnly(ctx)
	}
	log.Printf("artisan-os-agent %s: reconciling node %s every %s", version, enrolled.Node, cfg.Interval.Duration)
	a.Run(ctx, cfg.Interval.Duration)
	return nil
}

// hiveURLs are the cluster's Hives: those artisan-control-plane.timer found, or
// the one the node enrolled with until then.
func hiveURLs(stateDir, enrolled string) []string {
	if c, err := cluster.LoadControlPlane(stateDir); err == nil && len(c.HiveURLs) > 0 {
		return c.HiveURLs
	}
	return []string{enrolled}
}
