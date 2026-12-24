package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"time"

	"artisan-os/internal/bootstrap"
	"artisan-os/internal/cluster"
	"artisan-os/internal/config"
	"artisan-os/internal/hiveclient"
)

// enrollAgain gives this running node a new identity. Only the OS agent uses
// it, so only the agent restarts: etcd, Hive, the gateway and containers go on.
func enrollAgain(ctx context.Context, args []string) error {
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	fs := flag.NewFlagSet(againCommand, flag.ContinueOnError)
	token := fs.String("token-file", cfg.TokenFile, "File holding the new enrollment token; it is deleted once used")
	if err := parse(fs, args, "token-file"); err != nil {
		return err
	}
	release, err := lock(time.Minute)
	if err != nil {
		return err
	}
	defer release()
	if err := cluster.Interrupted(paths(cfg)); err != nil {
		return err
	}
	b, err := newBootstrapper(cfg)
	if err != nil {
		return err
	}
	b.TokenFile = *token
	return again(ctx, b, func(ctx context.Context) error {
		return command(ctx, "/usr/bin/systemctl", "restart", "--", "artisan-os-agent.service")
	})
}

func again(ctx context.Context, b *bootstrap.Bootstrapper, restartAgent func(context.Context) error) error {
	e, err := b.EnrollAgain(ctx, func(ctx context.Context, old bootstrap.Enrollment) error {
		urls := func() []string { return cluster.HiveURLs(b.StateDir, old.HiveURL) }
		o := hiveclient.Options{CAFile: old.CAFile, AllowInsecure: old.AllowInsecure}
		// Without the old identity: Hive refuses any request that carries it.
		b.Hive = enroller{&hiveclient.Failover{URLs: urls, Options: o}}
		o.TokenFile = bootstrap.NodeTokenFile(b.StateDir)
		_, err := (&hiveclient.Failover{URLs: urls, Options: o}).GetMaintenance(ctx, old.Node)
		return refused(old.Node, err)
	})
	if err != nil {
		return err
	}
	if err := restartAgent(ctx); err != nil {
		return fmt.Errorf("the node is enrolled, but its OS agent still uses the old identity: %w", err)
	}
	log.Printf("node %s enrolled again as %s; its OS status is back in Hive within a minute", e.Node, e.Role)
	return nil
}

// refused returns nil when err, the answer to a request with the node's present
// identity, says that Hive does not accept it.
func refused(node string, err error) error {
	switch {
	case err == nil:
		return fmt.Errorf("hive still accepts the identity of %s, so nothing was changed; to replace it anyway, decommission the node first", node)
	case errors.Is(err, hiveclient.ErrUnauthorized):
		return nil
	}
	return fmt.Errorf("cannot tell whether hive still accepts this node: %w", err)
}

// unusedToken is logged at every start while an enrolled node has a token file.
// systemd reads the prefix as the priority "error".
func unusedToken(file, node string) string {
	return fmt.Sprintf("<3>%s was NOT used: node %s is already enrolled. If Hive refuses this node, run \"artisan-bootstrap %s\"; otherwise delete the file", file, node, againCommand)
}
