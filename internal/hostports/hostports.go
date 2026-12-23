// Package hostports keeps the peers of Hive's host-port firewall (Hive ADR
// 0022): the nodes whose gateways may reach the ports containers publish. The
// rules come from Hive and are part of the image, without peers; this package
// only fills in the two peer sets, from Hive's own list of nodes (ADR 0006).
// Whatever goes wrong lets nobody in who was not let in before.
package hostports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"artisan-os/internal/fsutil"
)

// RulesFile is Hive's ruleset without peers. rpm/artisan-hive.spec takes it
// from the installer of the pinned Hive commit.
const RulesFile = "/usr/lib/podraft/hostports.nft"

// Where Hive keeps its nodes in etcd (pkg/node/keys.go there; the RPM build
// checks that it still does). A spec stays until the node is deleted. The
// heartbeat holds the node's addresses and is gone seconds after the node is.
const (
	heartbeats = "/podraft/nodes/"
	specs      = "/podraft/nodespecs/"
)

// RegistryRange are the arguments of "etcdctl get" that read every spec and
// heartbeat at one revision.
var RegistryRange = []string{heartbeats, strings.TrimSuffix(specs, "/") + "0"}

// Nodes are the addresses of the cluster's nodes, by node name.
type Nodes map[string][]netip.Addr

// Firewall applies the peers of this node.
type Firewall struct {
	// StateDir remembers the peers, so that a restarted node serves the other
	// gateways before etcd answers, or without it.
	StateDir string
	// Rules is RulesFile.
	Rules string
	// Registry returns what etcdctl prints for RegistryRange, in JSON.
	Registry func(ctx context.Context) ([]byte, error)
	// Nft runs one nft script, which applies as a whole or not at all.
	Nft  func(ctx context.Context, script string) error
	Logf func(format string, args ...any)
}

func (f *Firewall) file() string { return filepath.Join(f.StateDir, "hostport-peers.json") }

func (f *Firewall) load() (Nodes, error) {
	var n Nodes
	err := fsutil.ReadJSON(f.file(), &n)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("remembered peers: %w", err)
	}
	return n, nil
}

// Remembered lets in the nodes of the last refresh. A node that has none yet
// lets nobody in.
func (f *Firewall) Remembered(ctx context.Context) error {
	n, err := f.load()
	if err != nil {
		return err
	}
	return f.apply(ctx, n)
}

// Refresh asks Hive's registry for the nodes and lets in exactly those. An
// etcd that does not answer changes nothing.
func (f *Firewall) Refresh(ctx context.Context) error {
	old, err := f.load()
	if err != nil {
		f.Logf("%v; starting over", err)
	}
	out, err := f.Registry(ctx)
	if err != nil {
		return fmt.Errorf("list Hive's nodes: %w", err)
	}
	now, err := f.parse(out, old)
	if err != nil {
		return err
	}
	// Every time, also without a change: something else may have removed them.
	if err := f.apply(ctx, now); err != nil {
		return err
	}
	if len(old) == len(now) && (len(now) == 0 || reflect.DeepEqual(old, now)) {
		return nil
	}
	f.Logf("published ports are open to the gateways of: %s", now)
	return fsutil.WriteJSONAtomic(f.file(), now, 0o644)
}

// parse reads the registry. A node without a heartbeat keeps the address it had:
// it is restarting, or off. One that was deleted from Hive is not in the result.
func (f *Firewall) parse(out []byte, old Nodes) (Nodes, error) {
	var resp struct {
		Header struct {
			Revision int64 `json:"revision"`
		} `json:"header"`
		Kvs []struct {
			Key   []byte `json:"key"`
			Value []byte `json:"value"`
		} `json:"kvs"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("decode Hive's nodes: %w", err)
	}
	if resp.Header.Revision == 0 {
		return nil, errors.New("decode Hive's nodes: not an answer of etcd")
	}
	now := Nodes{}
	keep := func(name string) {
		if _, ok := now[name]; !ok && len(old[name]) > 0 {
			now[name] = old[name]
		}
	}
	for _, kv := range resp.Kvs {
		if name, ok := strings.CutPrefix(string(kv.Key), specs); ok {
			keep(name)
			continue
		}
		name, ok := strings.CutPrefix(string(kv.Key), heartbeats)
		if !ok {
			continue
		}
		addrs, err := addresses(kv.Value)
		if err != nil {
			f.Logf("node %s: %v", name, err)
			keep(name)
			continue
		}
		now[name] = addrs
	}
	return now, nil
}

// addresses are the ones a node's gateway connects from, out of its heartbeat.
func addresses(heartbeat []byte) ([]netip.Addr, error) {
	var hb struct {
		Addresses []struct {
			Type    string `json:"type"`
			Address string `json:"address"`
		} `json:"addresses"`
	}
	if err := json.Unmarshal(heartbeat, &hb); err != nil {
		return nil, fmt.Errorf("unreadable heartbeat: %w", err)
	}
	var out []netip.Addr
	for _, a := range hb.Addresses {
		if a.Type != "InternalIP" {
			continue
		}
		ip, err := netip.ParseAddr(a.Address)
		if err != nil || !usable(ip) {
			return nil, fmt.Errorf("%q is not a node's address", a.Address)
		}
		out = append(out, ip.Unmap())
	}
	if len(out) == 0 {
		return nil, errors.New("its heartbeat has no address")
	}
	return out, nil
}

func usable(ip netip.Addr) bool {
	return ip.IsValid() && ip.Zone() == "" && ip.Unmap().IsGlobalUnicast()
}

// apply makes n the only peers.
func (f *Firewall) apply(ctx context.Context, n Nodes) error {
	script, err := n.script()
	if err != nil {
		return err
	}
	if f.Nft(ctx, script) == nil {
		return nil
	}
	// The table is gone, or it is not the image's. Rules and peers then load as one.
	rules, err := os.ReadFile(f.Rules)
	if err != nil {
		return err
	}
	if err := f.Nft(ctx, string(rules)+"\n"+script); err != nil {
		return fmt.Errorf("apply the host-port firewall: %w", err)
	}
	f.Logf("this image's host-port rules were not loaded; loaded them now")
	return nil
}

func (n Nodes) script() (string, error) {
	var v4, v6 []string
	for _, ip := range n.all() {
		switch {
		case !usable(ip): // from a file somebody changed
			return "", fmt.Errorf("%s is not a node's address", ip)
		case ip.Is4():
			v4 = append(v4, ip.String())
		default:
			v6 = append(v6, ip.String())
		}
	}
	var b strings.Builder
	// Fails, and so changes nothing, on a table that Hive's install.sh made here:
	// only the image's has this set (rpm/artisan-hive.spec).
	b.WriteString("flush set inet artisan_hostports artisan_os\n")
	for _, s := range []struct {
		name  string
		addrs []string
	}{{"peers4", v4}, {"peers6", v6}} {
		fmt.Fprintf(&b, "flush set inet artisan_hostports %s\n", s.name)
		if len(s.addrs) > 0 {
			fmt.Fprintf(&b, "add element inet artisan_hostports %s { %s }\n", s.name, strings.Join(s.addrs, ", "))
		}
	}
	return b.String(), nil
}

// all are the different addresses, in order.
func (n Nodes) all() []netip.Addr {
	var out []netip.Addr
	for _, addrs := range n {
		out = append(out, addrs...)
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}

func (n Nodes) String() string {
	if len(n) == 0 {
		return "no node"
	}
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(n)) {
		for _, ip := range n[name] {
			parts = append(parts, fmt.Sprintf("%s (%s)", name, ip))
		}
	}
	return strings.Join(parts, ", ")
}
