package cluster

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/fsutil"
)

// Phases of a control-plane node joining etcd.
const (
	PhaseJoining Phase = "joining"
	PhaseJoined  Phase = "joined"
)

// membership is what a later control-plane node remembers about joining etcd,
// so it can continue after the join file is gone.
type membership struct {
	APIVersion string `json:"api_version"`
	ClusterID  string `json:"cluster_id"`
	Node       string `json:"node"`
	Address    string `json:"address"`
	Phase      Phase  `json:"phase"`
	// Endpoints are other members to ask about the membership.
	Endpoints []string `json:"endpoints"`
}

func (p Paths) loadMembership() (membership, error) {
	var m membership
	err := fsutil.ReadJSON(p.memberFile(), &m)
	return m, err
}

func (p Paths) saveMembership(m membership) error {
	if err := mkdir(p.clusterDir(), 0o700); err != nil {
		return err
	}
	return fsutil.WriteJSONAtomic(p.memberFile(), m, 0o600)
}

// admitMember records that this node is joining etcd, or refuses when it holds
// etcd data from anything but this same membership.
func (p Paths) admitMember(file Join) error {
	want := membership{
		APIVersion: v1alpha1.APIVersion, ClusterID: file.ClusterID, Node: file.Node, Address: file.Address,
		Phase: PhaseJoining, Endpoints: file.EtcdEndpoints,
	}
	old, err := p.loadMembership()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if old.ClusterID == want.ClusterID && old.Node == want.Node && old.Address == want.Address {
		return p.saveMembership(want) // an earlier try
	}
	used, err := holdsData(p.EtcdData)
	if err != nil {
		return err
	}
	if used {
		return fmt.Errorf("%s holds etcd data that is not from this join; move its contents away if this node really leaves that etcd", p.EtcdData)
	}
	return p.saveMembership(want)
}

// EtcdJoiner makes this node's etcd a voting member of the cluster's.
type EtcdJoiner struct {
	Paths   Paths
	Etcd    Etcd
	Systemd bootstrap.Systemd
	// Timeout bounds one run; Poll is the retry interval.
	Timeout, Poll time.Duration
	Logf          func(format string, args ...any)
}

// Join takes an enrolled control-plane node into etcd. It returns nil once the
// node votes, and at once on nodes that do not join etcd. Every error is worth
// retrying: each run starts from what etcd and this node really hold.
func (j *EtcdJoiner) Join(ctx context.Context) error {
	rec, err := j.Paths.loadMembership()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	ran, err := j.Paths.hasRun()
	if err != nil {
		return err
	}
	if ran {
		if rec.Phase == PhaseJoined {
			return nil
		}
		// It may vote already. Then the others can need it for a quorum, and
		// without one they do not answer.
		if err := j.Systemd.EnableNow(ctx, "etcd.service"); err != nil {
			return err
		}
	}
	j.Logf("joining etcd as %s (%s)", rec.Node, rec.Address)
	ctx, cancel := context.WithTimeout(ctx, j.Timeout)
	defer cancel()
	said := ""
	for {
		done, err := j.step(ctx, &rec)
		var r refusal
		if done || errors.As(err, &r) {
			return err
		}
		if now := err.Error(); now != said {
			j.Logf("%s", now)
			said = now
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("not an etcd voter after %s (will retry; see journalctl -u etcd): %w", j.Timeout, err)
		case <-time.After(j.Poll):
		}
	}
}

// refusal is an error that only an operator can clear, so waiting is useless.
type refusal struct{ error }

func (r refusal) Unwrap() error { return r.error }

// step does what the current membership calls for next. Until the node votes it
// returns what it is waiting for.
func (j *EtcdJoiner) step(ctx context.Context, rec *membership) (bool, error) {
	members, err := j.Etcd.Members(ctx, rec.Endpoints)
	if err != nil {
		return false, err
	}
	if others := voterEndpoints(members, rec.Node); len(others) > 0 && !slices.Equal(others, rec.Endpoints) {
		rec.Endpoints = others
		if err := j.Paths.saveMembership(*rec); err != nil {
			return false, err
		}
	}
	me, err := j.Paths.findMember(members, rec.Node, rec.Address)
	if err != nil {
		return false, refusal{err}
	}
	ran, err := j.Paths.hasRun()
	if err != nil {
		return false, err
	}
	switch {
	case me == nil && ran:
		return false, refusal{fmt.Errorf("this node's member was removed from etcd; to join again, run systemctl stop etcd and move the contents of %s away", j.Paths.EtcdData)}
	case me == nil:
		// etcd takes one learner at a time, and none while a voter is down.
		if err := j.Etcd.AddLearner(ctx, rec.Endpoints, rec.Node, peerURL(rec.Address)); err != nil {
			return false, fmt.Errorf("add this node to etcd: %w", err)
		}
		return false, errors.New("added to etcd as a learner")
	case me.Name != "" && !ran:
		return false, refusal{fmt.Errorf("etcd member %s has run before, but its data is not in %s; first run on a running control-plane node: %s", me.Name, j.Paths.EtcdData, j.Paths.removal(*me))}
	case me.Name == "" && ran:
		return false, errors.New("waiting for this node's etcd to announce itself")
	case me.Name == "":
		if err := fsutil.WriteFileAtomic(j.Paths.etcdEnv(), j.Paths.renderEtcdEnv(etcdMember{
			node: rec.Node, address: rec.Address, clusterID: rec.ClusterID, initial: initialCluster(members, rec.Node, rec.Address), state: "existing",
		}), 0o644); err != nil {
			return false, err
		}
		// Enabled before it votes: a voter that stays off after a reboot could
		// cost the cluster its quorum.
		if err := j.Systemd.EnableNow(ctx, "etcd.service"); err != nil {
			return false, err
		}
		return false, errors.New("waiting for this node's etcd to start")
	case me.Learner:
		if err := j.Etcd.Promote(ctx, rec.Endpoints, me.ID); err != nil {
			return false, fmt.Errorf("make this node a voter: %w", err)
		}
		return false, errors.New("etcd accepted this node as a voter")
	}
	rec.Phase = PhaseJoined
	return true, j.Paths.saveMembership(*rec)
}
