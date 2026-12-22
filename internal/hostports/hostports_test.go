package hostports

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// host is a node whose nft keeps only what the last script says about peers.
type host struct {
	*Firewall
	kvs     map[string]string // the registry
	etcdErr error
	loaded  bool // whether the image's table exists
	nftErr  error
	peers   string
	logs    []string
}

func newHost(t *testing.T) *host {
	t.Helper()
	dir := t.TempDir()
	rules := filepath.Join(dir, "hostports.nft")
	if err := os.WriteFile(rules, []byte("RULES\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &host{kvs: map[string]string{}, loaded: true}
	h.Firewall = &Firewall{
		StateDir: dir, Rules: rules,
		Registry: func(context.Context) ([]byte, error) { return registry(h.kvs), h.etcdErr },
		Nft: func(_ context.Context, script string) error {
			body, withRules := strings.CutPrefix(script, "RULES\n\n")
			if h.nftErr != nil {
				return h.nftErr
			}
			if !h.loaded && !withRules {
				return errors.New("No such file or directory")
			}
			h.loaded, h.peers = true, body
			return nil
		},
		Logf: func(format string, args ...any) { h.logs = append(h.logs, format) },
	}
	return h
}

func registry(kvs map[string]string) []byte {
	type kv struct {
		Key   []byte `json:"key"`
		Value []byte `json:"value"`
	}
	var list []kv
	for k, v := range kvs {
		list = append(list, kv{[]byte(k), []byte(v)})
	}
	out, _ := json.Marshal(map[string]any{"header": map[string]any{"revision": 7}, "kvs": list})
	return out
}

func beat(ip string) string {
	return `{"node_id":"x","cpu_cores":4,"addresses":[{"type":"Hostname","address":"x"},{"type":"InternalIP","address":"` + ip + `"}]}`
}

func (h *host) node(name, ip string) {
	h.kvs[specs+name], h.kvs[heartbeats+name] = `{"created_at":"2026-12-22T00:00:00Z"}`, beat(ip)
}

const ours = "flush set inet artisan_hostports artisan_os\n"

const nobody = ours + "flush set inet artisan_hostports peers4\nflush set inet artisan_hostports peers6\n"

func v4(list string) string {
	return ours + "flush set inet artisan_hostports peers4\nadd element inet artisan_hostports peers4 { " + list + " }\nflush set inet artisan_hostports peers6\n"
}

func (h *host) want(t *testing.T, what, peers string) {
	t.Helper()
	if h.peers != peers {
		t.Errorf("%s: peers are\n%swant\n%s", what, h.peers, peers)
	}
}

func (h *host) refresh(t *testing.T) {
	t.Helper()
	if err := h.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPeersFollowHive(t *testing.T) {
	ctx := context.Background()
	h := newHost(t)
	if err := h.Remembered(ctx); err != nil {
		t.Fatal(err)
	}
	h.want(t, "a node that knows nobody", nobody)

	h.node("a", "198.19.7.11")
	h.node("b", "198.19.7.12")
	h.refresh(t)
	h.want(t, "two nodes", v4("198.19.7.11, 198.19.7.12"))
	h.node("c", "198.19.7.9")
	h.refresh(t)
	h.want(t, "a node joined", v4("198.19.7.9, 198.19.7.11, 198.19.7.12"))
	logs := len(h.logs)
	h.refresh(t)
	if len(h.logs) != logs {
		t.Errorf("logged without a change: %q", h.logs[logs:])
	}

	// b restarts: Hive still knows it, but not where it is.
	delete(h.kvs, heartbeats+"b")
	h.refresh(t)
	h.want(t, "a node without a heartbeat", v4("198.19.7.9, 198.19.7.11, 198.19.7.12"))
	h.peers = ""
	if err := h.Remembered(ctx); err != nil {
		t.Fatal(err)
	}
	h.want(t, "after a restart", v4("198.19.7.9, 198.19.7.11, 198.19.7.12"))

	delete(h.kvs, specs+"b")
	h.refresh(t)
	h.want(t, "a node was deleted", v4("198.19.7.9, 198.19.7.11"))
	h.node("a", "198.19.7.21")
	h.refresh(t)
	h.want(t, "a node moved", v4("198.19.7.9, 198.19.7.21"))
	h.node("a", "fd00::1")
	h.refresh(t)
	h.want(t, "IPv6", v4("198.19.7.9")+"add element inet artisan_hostports peers6 { fd00::1 }\n")
	h.kvs = map[string]string{}
	h.refresh(t)
	h.want(t, "Hive knows no node", nobody)
}

func TestFailuresLetNobodyElseIn(t *testing.T) {
	ctx := context.Background()
	h := newHost(t)
	h.node("a", "198.19.7.11")
	h.refresh(t)
	before := h.peers

	h.node("b", "198.19.7.12")
	h.etcdErr = errors.New("no quorum")
	if err := h.Refresh(ctx); err == nil {
		t.Error("etcd's failure was lost")
	}
	h.want(t, "etcd is away", before)
	h.etcdErr = nil

	good := h.Registry
	for _, answer := range []string{"", "{}", "null", "junk"} {
		h.Registry = func(context.Context) ([]byte, error) { return []byte(answer), nil }
		if err := h.Refresh(ctx); err == nil {
			t.Errorf("accepted %q for an answer", answer)
		}
	}
	h.want(t, "answers that are none", before)
	h.Registry = good

	// Not applied means not remembered, so the next run tries and says it again.
	h.nftErr = errors.New("nft is broken")
	if err := h.Refresh(ctx); err == nil {
		t.Error("nft's failure was lost")
	}
	h.nftErr = nil
	if n, _ := h.load(); len(n) != 1 {
		t.Errorf("remembered peers that were not applied: %v", n)
	}

	for _, bad := range []string{"", "0.0.0.0", "0.0.0.0/0", "127.0.0.1", "::1", "224.0.0.1", "255.255.255.255", "fe80::1%eth0", "198.19.7.12 }; flush ruleset", "node-b"} {
		h.node("b", bad)
		h.refresh(t)
		h.want(t, "a heartbeat from "+bad, before)
	}
	h.kvs[heartbeats+"b"] = "junk"
	h.refresh(t)
	h.want(t, "an unreadable heartbeat", before)

	for _, file := range []string{"junk", `{"a":["0.0.0.0"]}`, `{"a":["198.19.7.0/8"]}`} {
		h.peers = ""
		if err := os.WriteFile(h.file(), []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := h.Remembered(ctx); err == nil || h.peers != "" {
			t.Errorf("a damaged file %s: %v, peers %q", file, err, h.peers)
		}
		h.refresh(t)
		h.want(t, "refreshed after it", before)
	}
}

func TestMissingRulesAreLoadedAgain(t *testing.T) {
	h := newHost(t)
	h.node("a", "198.19.7.11")
	h.refresh(t)
	h.loaded, h.peers = false, ""
	h.refresh(t)
	if !h.loaded {
		t.Fatal("the table is still gone")
	}
	h.want(t, "with the rules", v4("198.19.7.11"))
}
