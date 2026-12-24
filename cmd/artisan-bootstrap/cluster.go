package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/cluster"
	"artisan-os/internal/config"
	"artisan-os/internal/filelock"
	"artisan-os/internal/hiveclient"
)

const (
	createCommand = "create-cluster"
	addCommand    = "add-node"
	againCommand  = "enroll-again"
	// refreshCommand is run by artisan-control-plane.timer.
	refreshCommand = "refresh-control-plane"
	// trustCommand is run by artisan-image-trust.service.
	trustCommand = "image-trust"
	// peersCommand is run by artisan-hostports.service and artisan-hostport-peers.timer.
	peersCommand = "hostport-peers"
	// signCommand is run by artisan-cert-signer.service, which enableSigner starts.
	signCommand         = "sign-certificates"
	enableSignerCommand = "enable-signer"
)

func usage() {
	fmt.Fprintf(flag.CommandLine.Output(), `Usage:
  artisan-bootstrap                  join a cluster, or verify this node's identity (artisan-bootstrap.service)
  artisan-bootstrap %s   start a new cluster on this node
  artisan-bootstrap %s         prepare the file a new node joins this cluster with
  artisan-bootstrap %s     give this running node a new identity with a new enrollment token
  artisan-bootstrap %s    let nodes get their certificate by enrolling (starts artisan-cert-signer.service)
  artisan-bootstrap %s
                                     follow changes of the control plane (artisan-control-plane.timer)
  artisan-bootstrap %s      apply /etc/artisan/registries.json (artisan-image-trust.service)
  artisan-bootstrap %s   let the cluster's nodes reach published ports (artisan-hostport-peers.timer)
Add -h after a command for its options.
`, createCommand, addCommand, againCommand, enableSignerCommand, refreshCommand, trustCommand, peersCommand)
	flag.PrintDefaults()
}

// operatorCommand runs a command by name; joining has none.
func operatorCommand(args []string) error {
	run, ok := map[string]func(context.Context, []string) error{
		createCommand: createCluster, addCommand: addNode, refreshCommand: refresh, trustCommand: imageTrust, peersCommand: hostPortPeers,
		signCommand: signCertificates, enableSignerCommand: enableSigner, againCommand: enrollAgain,
	}[args[0]]
	if !ok {
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

// parse parses a command's options; every one named in required must be set.
func parse(fs *flag.FlagSet, args []string, required ...string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	for _, name := range required {
		if fs.Lookup(name).Value.String() == "" {
			return fmt.Errorf("--%s is required (see %s -h)", name, fs.Name())
		}
	}
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	return nil
}

func createCluster(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(createCommand, flag.ContinueOnError)
	name := fs.String("name", "", "Name of the new cluster")
	node := fs.String("node", "", "This host's node name; repeated here so the command fails on any other machine")
	address := fs.String("address", "", "IP address other nodes reach this node at")
	role := fs.String("role", string(v1alpha1.RoleControlPlane), "control-plane, or combined to also run workloads behind the gateway")
	adminToken := fs.String("admin-token-file", cluster.DefaultAdminToken, "File holding Hive's administrator token")
	timeout := fs.Duration("timeout", 15*time.Minute, "How long to wait for Hive to come up")
	if err := parse(fs, args, "name", "node", "address"); err != nil {
		return err
	}

	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	// artisan-bootstrap.service may be in the middle of one of its retries.
	release, err := lock(time.Minute)
	if err != nil {
		return err
	}
	defer release()
	b, err := newBootstrapper(cfg)
	if err != nil {
		return err
	}
	c := &cluster.Creator{
		Paths: paths(cfg), Name: *name, Node: *node, Address: *address, Role: v1alpha1.NodeRole(*role), HostNode: b.Node,
		Systemd: systemctl{}, Bootstrap: b, Connect: connect,
		ShareWithEtcd: shareWithEtcd,
		OpenPorts:     openPorts, LocalAddress: cluster.LocalAddress,
		AdminToken: *adminToken, Timeout: *timeout, Poll: 3 * time.Second, Logf: log.Printf,
	}
	rec, err := c.Create(ctx)
	if err != nil {
		return err
	}
	log.Printf(`
Cluster %s is running at %s.
  Administrator token:    %s
  Cluster CA certificate: %s
Back up /var/lib/artisan/cluster and /etc/podraft/secrets.key off this node now:
without them you cannot add nodes or read stored secrets.
Add a node with: artisan-bootstrap %s --node <name> --address <ip> --out <file>`,
		rec.Name, rec.HiveURL(), *adminToken, c.Paths.CAFile(), addCommand)
	return nil
}

func addNode(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(addCommand, flag.ContinueOnError)
	node := fs.String("node", "", "Name of the new node; it must be its host name")
	address := fs.String("address", "", "IP address of the new node")
	role := fs.String("role", string(v1alpha1.RoleWorker), "worker, operator, control-plane, or combined: control-plane that also runs workloads behind the gateway")
	out := fs.String("out", "", "File to write; it must not exist")
	ttl := fs.Duration("ttl", time.Hour, "How long the new node has to enroll")
	adminToken := fs.String("admin-token-file", cluster.DefaultAdminToken, "File holding Hive's administrator token")
	if err := parse(fs, args, "node", "address", "out"); err != nil {
		return err
	}
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	p := paths(cfg)
	a := &cluster.NodeAdder{
		Paths: p, Node: *node, Address: *address, Role: v1alpha1.NodeRole(*role), TTL: *ttl,
		Out: *out, AdminToken: *adminToken, Connect: connect,
		Etcd: etcdctl(p), OpenPorts: openPorts, Logf: log.Printf,
	}
	if err := a.Add(ctx); err != nil {
		return err
	}
	log.Printf(`Wrote %s for %s. Within %s, copy it over SSH to /etc/artisan/join.json on that
node (mode 0600), then delete this copy: it opens etcd and every Hive secret,
also after it was used.`, *out, *node, *ttl)
	return nil
}

// refresh follows changes of the control plane on an enrolled node.
func refresh(ctx context.Context, args []string) error {
	if err := parse(flag.NewFlagSet(refreshCommand, flag.ContinueOnError), args); err != nil {
		return err
	}
	cfg := config.DefaultBootstrap()
	if _, err := config.Load("bootstrap.json", &cfg); err != nil {
		return err
	}
	release, err := lock(0)
	if errors.Is(err, filelock.ErrLocked) {
		log.Printf("%v; leaving this to the next run", err)
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	e, err := bootstrap.LoadEnrollment(cfg.StateDir)
	if err != nil {
		return fmt.Errorf("node is not enrolled: %w", err)
	}
	p := paths(cfg)
	r := &cluster.Refresher{
		Paths: p, Etcd: etcdctl(p), RunsEtcd: cluster.RunsEtcd(e.Role), Logf: log.Printf,
		RestartHive: func(ctx context.Context) error {
			return command(ctx, "/usr/bin/systemctl", "try-restart", "--", "podraft-daemon.service")
		},
	}
	return r.Refresh(ctx)
}

// etcdctl reaches etcd with this node's certificate.
func etcdctl(p cluster.Paths) cluster.Etcdctl {
	return cluster.Etcdctl{Paths: p, Run: runEtcdctl}
}

// runEtcdctl returns what etcdctl prints. Its settings come from args alone, not
// from the caller's environment.
func runEtcdctl(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/etcdctl", args...)
	cmd.Env = []string{}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// The reason is the last line; gRPC's log comes before it.
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		return nil, fmt.Errorf("etcdctl: %w: %s", err, lines[len(lines)-1])
	}
	return out, nil
}

func shareWithEtcd(path string) error { return giveToGroup(path, "etcd") }

func paths(cfg config.Bootstrap) cluster.Paths {
	p := cluster.DefaultPaths()
	p.StateDir, p.TokenFile, p.NodeEnv = cfg.StateDir, cfg.TokenFile, cfg.NodeEnv
	return p
}

// connect opens Hive's API, for enrollment and as an administrator.
func connect(url, caFile, tokenFile string) (bootstrap.Enroller, cluster.Admin, error) {
	anonymous, err := hiveclient.New(hiveclient.Options{BaseURL: url, CAFile: caFile})
	if err != nil {
		return nil, nil, err
	}
	admin, err := hiveclient.New(hiveclient.Options{BaseURL: url, CAFile: caFile, TokenFile: tokenFile})
	if err != nil {
		return nil, nil, err
	}
	return enroller{anonymous}, admin, nil
}

// giveToGroup makes path belong to root and group; its mode says what the
// group may do.
func giveToGroup(path, group string) error {
	gid, err := groupID(group)
	if err != nil {
		return err
	}
	if err := os.Chown(path, 0, gid); err != nil {
		return fmt.Errorf("chown %s: %w", path, err)
	}
	return nil
}

// groupID asks the system's name service. An image-based host keeps some
// groups, etcd's among them, in /usr/lib/group, where os/user does not look.
func groupID(group string) (int, error) {
	out, err := exec.Command("/usr/bin/getent", "group", "--", group).Output()
	if err != nil {
		return 0, fmt.Errorf("look up group %s: %w", group, err)
	}
	return parseGroupID(string(out))
}

// parseGroupID reads the ID from a name:password:gid:members line.
func parseGroupID(entry string) (int, error) {
	fields := strings.Split(strings.TrimSpace(entry), ":")
	if len(fields) < 3 {
		return 0, fmt.Errorf("malformed group entry %q", entry)
	}
	return strconv.Atoi(fields[2])
}

func (systemctl) Active(ctx context.Context, unit string) bool {
	out, _ := exec.CommandContext(ctx, "/usr/bin/systemctl", "is-active", "--", unit).Output()
	switch strings.TrimSpace(string(out)) {
	case "active", "activating", "reloading":
		return true
	}
	return false
}

func (systemctl) Start(ctx context.Context, units ...string) error {
	return command(ctx, "/usr/bin/systemctl", append([]string{"start", "--"}, units...)...)
}

// openPorts admits TCP ports in the firewalld zone of the interface holding
// address, now and after a reboot.
func openPorts(ctx context.Context, address string, ports ...string) error {
	if !(systemctl{}).Active(ctx, "firewalld.service") {
		log.Printf("firewalld is not running; make sure other nodes can reach TCP ports %s here", strings.Join(ports, " and "))
		return nil
	}
	const firewallCmd = "/usr/bin/firewall-cmd"
	var args []string
	if iface := interfaceOf(address); iface != "" {
		// Without a zone of its own the interface is in the default zone.
		out, err := exec.CommandContext(ctx, firewallCmd, "--get-zone-of-interface="+iface).Output()
		if zone := strings.TrimSpace(string(out)); err == nil && zone != "" {
			args = append(args, "--zone="+zone)
		}
	}
	for _, p := range ports {
		args = append(args, "--add-port="+p+"/tcp")
	}
	if err := command(ctx, firewallCmd, append([]string{"--permanent"}, args...)...); err != nil {
		return err
	}
	return command(ctx, firewallCmd, args...)
}

func interfaceOf(address string) string {
	ip := net.ParseIP(address)
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, i := range ifaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return i.Name
			}
		}
	}
	return ""
}

func command(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
