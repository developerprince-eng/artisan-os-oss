package main

import (
	"context"
	"flag"
	"log"
	"time"

	"artisan-os/internal/bootstrap"
	"artisan-os/internal/cluster"
	"artisan-os/internal/config"
	"artisan-os/internal/hiveclient"
)

const signerUnit = "artisan-cert-signer.service"

// certificates gets this node its certificate after it enrolled.
func certificates(p cluster.Paths) *cluster.CertificateCollector {
	return &cluster.CertificateCollector{
		Paths: p, LocalAddress: cluster.LocalAddress, OpenPorts: openPorts,
		Timeout: 5 * time.Minute, Poll: 3 * time.Second, Logf: log.Printf,
		Hive: func(e bootstrap.Enrollment) (cluster.CertificateSource, error) {
			return hiveclient.New(hiveclient.Options{
				BaseURL: e.HiveURL, CAFile: e.CAFile, AllowInsecure: e.AllowInsecure, TokenFile: bootstrap.NodeTokenFile(p.StateDir),
			})
		},
	}
}

func clusterHere() (cluster.Paths, cluster.Record, error) {
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return cluster.Paths{}, cluster.Record{}, err
	}
	p := paths(cfg)
	rec, err := cluster.LoadRecord(p)
	return p, rec, err
}

// enableSigner makes the signer's account and starts it.
func enableSigner(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(enableSignerCommand, flag.ContinueOnError)
	adminToken := fs.String("admin-token-file", cluster.DefaultAdminToken, "File holding Hive's administrator token")
	if err := parse(fs, args); err != nil {
		return err
	}
	p, rec, err := clusterHere()
	if err != nil {
		return err
	}
	admin, err := hiveclient.New(hiveclient.Options{BaseURL: rec.HiveURL(), CAFile: p.CAFile(), TokenFile: *adminToken})
	if err != nil {
		return err
	}
	if err := cluster.EnableSigner(ctx, p, admin); err != nil {
		return err
	}
	if err := (systemctl{}).EnableNow(ctx, signerUnit); err != nil {
		return err
	}
	log.Printf("%s answers enrolled nodes now. To stop it: systemctl disable --now %s", signerUnit, signerUnit)
	return nil
}

// signCertificates answers certificate requests until it is stopped.
func signCertificates(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(signCommand, flag.ContinueOnError)
	interval := fs.Duration("interval", 5*time.Second, "How often to look for requests")
	if err := parse(fs, args); err != nil {
		return err
	}
	p, rec, err := clusterHere()
	if err != nil {
		return err
	}
	hive, err := hiveclient.New(hiveclient.Options{BaseURL: rec.HiveURL(), CAFile: p.CAFile(), TokenFile: p.SignerToken()})
	if err != nil {
		return err
	}
	s := &cluster.Signer{Paths: p, Hive: hive, Etcd: etcdctl(p), Logf: log.Printf}
	said := ""
	for {
		now := ""
		if err := s.Once(ctx); err != nil && ctx.Err() == nil {
			now = err.Error()
			if now != said {
				log.Printf("cannot answer certificate requests (will retry): %v", err)
			}
		}
		said = now
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(*interval):
		}
	}
}
