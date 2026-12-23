// Command artisan-host-broker serves the narrow privileged RPCs (inspect,
// stage, activate, rollback, reboot) on a systemd-activated Unix socket.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"artisan-os/internal/bootc"
	"artisan-os/internal/broker"
	"artisan-os/internal/config"
)

var version = "dev"

func main() {
	socket := flag.String("socket", broker.DefaultSocket, "Socket to listen on when not socket-activated")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	if err := run(*socket); err != nil {
		log.Fatalf("artisan-host-broker: %v", err)
	}
}

func run(socket string) error {
	cfg := config.Broker{Timeout: config.Duration{Duration: 30 * time.Minute}}
	if _, err := config.Load("broker.json", &cfg); err != nil {
		return err
	}
	for _, name := range cfg.AllowedUsers {
		u, err := user.Lookup(name)
		if err != nil {
			return fmt.Errorf("allowed user %s: %w", name, err)
		}
		uid, err := strconv.ParseUint(u.Uid, 10, 32)
		if err != nil {
			return err
		}
		cfg.Policy.AllowedUIDs = append(cfg.Policy.AllowedUIDs, uint32(uid))
	}
	if len(cfg.Policy.AllowedRepositories) == 0 {
		log.Printf("artisan-host-broker: no allowed_repositories configured; every Stage will be refused")
	}
	l, err := listener(socket)
	if err != nil {
		return err
	}
	srv := &broker.Server{
		Provider: bootc.New(),
		Rebooter: bootc.Rebooter{},
		Policy:   cfg.Policy,
		PeerUID:  broker.PeerUID,
		Timeout:  cfg.Timeout.Duration,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("artisan-host-broker %s: serving on %s", version, l.Addr())
	return srv.Serve(ctx, l)
}

// listener uses the socket systemd passed (LISTEN_FDS) or creates one.
func listener(socket string) (net.Listener, error) {
	if os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) {
		if n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS")); n >= 1 {
			// SD_LISTEN_FDS_START is fd 3.
			f := os.NewFile(3, "artisan-host-broker.socket")
			l, err := net.FileListener(f)
			if err != nil {
				return nil, fmt.Errorf("use socket-activated listener: %w", err)
			}
			return l, nil
		}
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}
