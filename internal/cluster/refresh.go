package cluster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"artisan-os/internal/fsutil"
)

// ControlPlane is where this node finds the cluster. The OS agent reads it, so
// it holds no secret.
type ControlPlane struct {
	HiveURLs      []string `json:"hive_urls"`
	EtcdEndpoints []string `json:"etcd_endpoints"`
}

func controlPlaneFile(stateDir string) string { return filepath.Join(stateDir, "control-plane.json") }

// LoadControlPlane returns what the last refresh found; before the first one
// the error satisfies errors.Is(err, os.ErrNotExist).
func LoadControlPlane(stateDir string) (ControlPlane, error) {
	var c ControlPlane
	err := fsutil.ReadJSON(controlPlaneFile(stateDir), &c)
	return c, err
}

// HiveURLs are the cluster's Hives: those artisan-control-plane.timer found, or
// the one the node enrolled with until then.
func HiveURLs(stateDir, enrolled string) []string {
	if c, err := LoadControlPlane(stateDir); err == nil && len(c.HiveURLs) > 0 {
		return c.HiveURLs
	}
	return []string{enrolled}
}

// Refresher keeps an enrolled node's addresses of the control plane current
// while control-plane nodes come and go.
type Refresher struct {
	Paths Paths
	Etcd  Etcd
	// RunsEtcd is set on control-plane nodes: their Hive uses only the etcd
	// member beside it.
	RunsEtcd bool
	// RestartHive restarts the Hive daemon if it is running.
	RestartHive func(ctx context.Context) error
	Logf        func(format string, args ...any)
}

// Refresh asks etcd for its voters and applies them. Nothing changes when etcd
// does not answer.
func (r *Refresher) Refresh(ctx context.Context) error {
	if m, err := r.Paths.loadMembership(); err == nil && m.Phase != PhaseJoined {
		return nil // its etcd does not answer before it votes
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	env, err := os.ReadFile(r.Paths.clusterEnv())
	if err != nil {
		return err
	}
	using, err := etcdEndpoints(env)
	if err != nil {
		return fmt.Errorf("%s: %w", r.Paths.clusterEnv(), err)
	}
	members, err := r.Etcd.Members(ctx, using)
	if err != nil {
		return err
	}
	now, err := controlPlane(members)
	if err != nil {
		return err
	}
	old, err := LoadControlPlane(r.Paths.StateDir)
	known := err == nil // otherwise there is none yet, or it is damaged
	listed := known && slices.Equal(old.EtcdEndpoints, now.EtcdEndpoints) && slices.Equal(old.HiveURLs, now.HiveURLs)
	if !r.RunsEtcd {
		moved := !slices.Equal(using, now.EtcdEndpoints)
		if moved {
			if err := fsutil.WriteFileAtomic(r.Paths.clusterEnv(), withEtcdEndpoints(env, now.EtcdEndpoints), 0o644); err != nil {
				return err
			}
		}
		// The list is written last: if it is behind, an earlier run may not
		// have come to the restart.
		if moved || (known && !listed) {
			r.Logf("etcd is at %s now; restarting the Hive daemon", strings.Join(now.EtcdEndpoints, ", "))
			if err := r.RestartHive(ctx); err != nil {
				return err
			}
		}
	}
	if listed {
		return nil
	}
	r.Logf("control plane: %s", strings.Join(now.HiveURLs, ", "))
	return fsutil.WriteJSONAtomic(controlPlaneFile(r.Paths.StateDir), now, 0o644)
}

// controlPlane derives the addresses from etcd's voters: every one of them runs
// Hive too.
func controlPlane(members []Member) (ControlPlane, error) {
	c := ControlPlane{EtcdEndpoints: voterEndpoints(members, "")}
	for _, e := range c.EtcdEndpoints {
		u, err := url.Parse(e)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return ControlPlane{}, fmt.Errorf("etcd member address %q is not an https URL", e)
		}
		c.HiveURLs = append(c.HiveURLs, hiveURL(u.Hostname()))
	}
	if len(c.EtcdEndpoints) == 0 {
		return ControlPlane{}, errors.New("etcd lists no voter")
	}
	return c, nil
}

// etcdEndpoints reads the endpoints from a cluster.env.
func etcdEndpoints(env []byte) ([]string, error) {
	for line := range bytes.Lines(env) {
		if v, ok := bytes.CutPrefix(line, []byte(etcdEndpointsKey)); ok && len(bytes.TrimSpace(v)) > 0 {
			return strings.Split(string(bytes.TrimSpace(v)), ","), nil
		}
	}
	return nil, errors.New("names no etcd endpoints")
}

// withEtcdEndpoints replaces the endpoints in a cluster.env.
func withEtcdEndpoints(env []byte, endpoints []string) []byte {
	var out []byte
	for line := range bytes.Lines(env) {
		if bytes.HasPrefix(line, []byte(etcdEndpointsKey)) {
			line = []byte(etcdEndpointsKey + strings.Join(endpoints, ",") + "\n")
		}
		out = append(out, line...)
	}
	return out
}
