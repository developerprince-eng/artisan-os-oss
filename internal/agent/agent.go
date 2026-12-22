// Package agent is the node-side OS reconciler (artisan-os-agent). Each
// Reconcile pass:
//
//  1. resolves any operation the journal says is in flight (did the
//     requested reboot happen, and did it boot what was expected?),
//  2. publishes the node's OS status to Hive,
//  3. reads the node's single pending maintenance request and, if it is
//     new, valid and from a current leader, executes it through the host
//     broker,
//  4. publishes the status again.
//
// The agent is unprivileged: every host mutation goes through the broker.
// It persists an operation before acting on it, and persists a reboot
// (with the current boot ID) before requesting it, so a retried request,
// an agent restart or a leader failover never reboots the node twice for
// the same operation.
package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootc"
	"artisan-os/internal/journal"
)

// Host performs privileged actions (the broker client).
type Host interface {
	Inspect(ctx context.Context) (bootc.Status, error)
	// Stage must leave ref held: only Activate may boot it.
	Stage(ctx context.Context, op, ref string) error
	Activate(ctx context.Context, op, ref string) error
	Rollback(ctx context.Context, op string) error
	Reboot(ctx context.Context, op string) error
}

// Hive is the control plane.
type Hive interface {
	GetMaintenance(ctx context.Context, node string) (*v1alpha1.MaintenanceRequest, error)
	PutStatus(ctx context.Context, st v1alpha1.NodeOSStatus) error
}

// Journal stores the maintenance journal.
type Journal interface {
	Load() (journal.State, error)
	Save(journal.State) error
}

// HostInfo reads host identity.
type HostInfo interface {
	BootID() (string, error)
	MachineID() (string, error)
	KernelVersion() string
	OSVersion() string
}

// Health runs the post-boot gates.
type Health interface {
	Run(ctx context.Context) []v1alpha1.HealthCheck
}

// DefaultRebootTimeout is how long a requested reboot may take to happen
// before the operation is failed (and never retried by the agent).
const DefaultRebootTimeout = 15 * time.Minute

// Agent reconciles one node.
type Agent struct {
	Node    string
	Version string
	Host    Host
	Hive    Hive
	Journal Journal
	Info    HostInfo
	Health  Health
	// FreeBytes reports free space where deployments are staged; optional.
	FreeBytes     func() uint64
	RebootTimeout time.Duration
	Now           func() time.Time
	Logf          func(format string, args ...any)
}

func (a *Agent) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a *Agent) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (a *Agent) rebootTimeout() time.Duration {
	if a.RebootTimeout > 0 {
		return a.RebootTimeout
	}
	return DefaultRebootTimeout
}

// observed is one look at the host.
type observed struct {
	bootID string
	slots  bootc.Status
}

func (a *Agent) observe(ctx context.Context) (observed, error) {
	bootID, err := a.Info.BootID()
	if err != nil {
		return observed{}, err
	}
	slots, err := a.Host.Inspect(ctx)
	if err != nil {
		return observed{}, fmt.Errorf("inspect deployments: %w", err)
	}
	return observed{bootID: bootID, slots: slots}, nil
}

// Reconcile runs one pass.
func (a *Agent) Reconcile(ctx context.Context) error {
	state, err := a.Journal.Load()
	if err != nil {
		return err
	}
	obs, err := a.observe(ctx)
	if err != nil {
		return err
	}
	if a.resolveInFlight(&state, obs) {
		if err := a.Journal.Save(state); err != nil {
			return err
		}
	}
	if err := a.report(ctx, state, obs); err != nil {
		return err
	}

	req, err := a.Hive.GetMaintenance(ctx, a.Node)
	if err != nil || req == nil {
		return err
	}
	acted, err := a.execute(ctx, &state, obs, *req)
	if err != nil || !acted {
		return err
	}
	obs, err = a.observe(ctx)
	if err != nil {
		return err
	}
	return a.report(ctx, state, obs)
}

// ReportOnly publishes the status once. It never executes a request and
// never writes the journal, so it can run beside the agent.
func (a *Agent) ReportOnly(ctx context.Context) error {
	state, err := a.Journal.Load()
	if err != nil {
		return err
	}
	obs, err := a.observe(ctx)
	if err != nil {
		return err
	}
	a.resolveInFlight(&state, obs)
	return a.report(ctx, state, obs)
}

// resolveInFlight settles a pending reboot from the evidence on the host.
// It reports whether the journal changed.
func (a *Agent) resolveInFlight(state *journal.State, obs observed) bool {
	cur := state.Current
	if cur == nil || cur.Phase != journal.PhaseRebootIssued {
		return false
	}
	if obs.bootID == cur.BootIDBefore {
		if a.now().Sub(cur.UpdatedAt) < a.rebootTimeout() {
			return false // the reboot is still on its way
		}
		a.finish(state, journal.PhaseFailed, fmt.Sprintf(
			"reboot requested at %s did not happen within %s; not retrying", cur.UpdatedAt.Format(time.RFC3339), a.rebootTimeout()))
		return true
	}
	want := cur.PreviousDigest
	if cur.Action == v1alpha1.ActionActivate {
		want = v1alpha1.DigestOf(cur.TargetImage)
	}
	if obs.slots.Booted.Digest == want {
		a.finish(state, journal.PhaseSucceeded, "booted "+want)
	} else {
		a.finish(state, journal.PhaseFailed, fmt.Sprintf(
			"rebooted into %s, expected %s (the bootloader may have fallen back)", obs.slots.Booted.Digest, want))
	}
	return true
}

func (a *Agent) finish(state *journal.State, phase journal.Phase, msg string) {
	state.Current.Phase = phase
	state.Current.Message = msg
	state.Current.UpdatedAt = a.now()
	a.logf("os-agent: operation %s (%s) %s: %s", state.Current.OperationID, state.Current.Action, phase, msg)
	state.Finish()
}

func (a *Agent) report(ctx context.Context, state journal.State, obs observed) error {
	st := v1alpha1.NodeOSStatus{
		APIVersion:      v1alpha1.APIVersion,
		Node:            a.Node,
		BootID:          obs.bootID,
		OSVersion:       a.Info.OSVersion(),
		KernelVersion:   a.Info.KernelVersion(),
		AgentVersion:    a.Version,
		ProtocolVersion: v1alpha1.ProtocolVersion,
		Booted:          obs.slots.Booted,
		Staged:          obs.slots.Staged,
		Rollback:        obs.slots.Rollback,
		ObservedAt:      a.now(),
	}
	st.MachineID, _ = a.Info.MachineID()
	if a.Health != nil {
		st.Health = a.Health.Run(ctx)
	}
	if a.FreeBytes != nil {
		st.FreeDeploymentBytes = a.FreeBytes()
	}
	if last := state.Last(); last != nil {
		st.LastOperation = last.Report()
	}
	if err := st.Validate(); err != nil {
		return err
	}
	if err := a.Hive.PutStatus(ctx, st); err != nil {
		return fmt.Errorf("report status: %w", err)
	}
	return nil
}

// ErrStaleEpoch means a request came from a leader older than one the
// agent has already obeyed.
var ErrStaleEpoch = errors.New("maintenance request from a stale leadership epoch")

// execute runs req if it is new. It reports whether the host may have
// changed (and so should be observed and reported again).
func (a *Agent) execute(ctx context.Context, state *journal.State, obs observed, req v1alpha1.MaintenanceRequest) (bool, error) {
	if seen, ok := state.Seen(req.OperationID); ok {
		// Already handled: a retry of a running stage resumes it (staging
		// is idempotent), anything else is left alone.
		if seen.Phase != journal.PhaseStaging {
			return false, nil
		}
	} else if state.Current != nil {
		return false, fmt.Errorf("operation %s is still %s; refusing %s", state.Current.OperationID, state.Current.Phase, req.OperationID)
	}
	if err := req.Validate(a.Node, a.now()); err != nil {
		return false, err
	}
	if req.FencingEpoch < state.HighestEpoch {
		return false, fmt.Errorf("%w: %d < %d (operation %s)", ErrStaleEpoch, req.FencingEpoch, state.HighestEpoch, req.OperationID)
	}
	state.HighestEpoch = req.FencingEpoch
	if state.Current == nil {
		now := a.now()
		state.Current = &journal.Entry{
			OperationID: req.OperationID, Rollout: req.Rollout, Action: req.Action, TargetImage: req.TargetImage,
			PreviousDigest: req.PreviousDigest, FencingEpoch: req.FencingEpoch, Phase: journal.PhaseAccepted,
			AcceptedAt: now, UpdatedAt: now,
		}
		a.logf("os-agent: accepted operation %s (%s) from rollout %s", req.OperationID, req.Action, req.Rollout)
	}

	switch req.Action {
	case v1alpha1.ActionStage:
		return true, a.stage(ctx, state, obs, req)
	case v1alpha1.ActionActivate:
		return true, a.activate(ctx, state, obs, req)
	default:
		return true, a.rollback(ctx, state, obs, req)
	}
}

func (a *Agent) stage(ctx context.Context, state *journal.State, obs observed, req v1alpha1.MaintenanceRequest) error {
	target := v1alpha1.DigestOf(req.TargetImage)
	if obs.slots.Booted.Digest == target {
		a.finish(state, journal.PhaseSucceeded, "target is already booted")
		return a.Journal.Save(*state)
	}
	state.Current.Phase = journal.PhaseStaging
	state.Current.UpdatedAt = a.now()
	if err := a.Journal.Save(*state); err != nil {
		return err
	}
	if err := a.Host.Stage(ctx, req.OperationID, req.TargetImage); err != nil {
		a.finish(state, journal.PhaseFailed, "staging failed: "+err.Error())
		return a.Journal.Save(*state)
	}
	slots, err := a.Host.Inspect(ctx)
	switch {
	case err != nil:
		a.finish(state, journal.PhaseFailed, "inspect after staging: "+err.Error())
	case slots.Staged == nil || slots.Staged.Digest != target:
		a.finish(state, journal.PhaseFailed, fmt.Sprintf("staged deployment is %v, expected %s", stagedDigest(slots), target))
	case !slots.StagedHeld:
		a.finish(state, journal.PhaseFailed, "staged "+target+" but it is not held: the next restart boots it")
	default:
		a.finish(state, journal.PhaseSucceeded, "staged "+target)
	}
	return a.Journal.Save(*state)
}

func stagedDigest(s bootc.Status) string {
	if s.Staged == nil {
		return "<none>"
	}
	return s.Staged.Digest
}

func (a *Agent) activate(ctx context.Context, state *journal.State, obs observed, req v1alpha1.MaintenanceRequest) error {
	target := v1alpha1.DigestOf(req.TargetImage)
	switch {
	case obs.slots.Booted.Digest == target:
		a.finish(state, journal.PhaseSucceeded, "target is already booted")
		return a.Journal.Save(*state)
	case obs.slots.Staged == nil || obs.slots.Staged.Digest != target:
		a.finish(state, journal.PhaseFailed, fmt.Sprintf("cannot activate: staged deployment is %s, expected %s", stagedDigest(obs.slots), target))
		return a.Journal.Save(*state)
	}
	return a.rebootNow(ctx, state, obs, func() error { return a.Host.Activate(ctx, req.OperationID, req.TargetImage) })
}

func (a *Agent) rollback(ctx context.Context, state *journal.State, obs observed, req v1alpha1.MaintenanceRequest) error {
	switch {
	case obs.slots.Booted.Digest == req.PreviousDigest:
		a.finish(state, journal.PhaseSucceeded, "previous deployment is already booted")
		return a.Journal.Save(*state)
	case obs.slots.Rollback == nil || obs.slots.Rollback.Digest != req.PreviousDigest:
		got := "<none>"
		if obs.slots.Rollback != nil {
			got = obs.slots.Rollback.Digest
		}
		a.finish(state, journal.PhaseFailed, fmt.Sprintf("cannot roll back: rollback slot holds %s, expected %s", got, req.PreviousDigest))
		return a.Journal.Save(*state)
	}
	if err := a.Host.Rollback(ctx, req.OperationID); err != nil {
		a.finish(state, journal.PhaseFailed, "selecting rollback deployment failed: "+err.Error())
		return a.Journal.Save(*state)
	}
	return a.rebootNow(ctx, state, obs, func() error { return a.Host.Reboot(ctx, req.OperationID) })
}

// rebootNow journals the reboot with the current boot ID, durably, and
// only then asks for it.
func (a *Agent) rebootNow(ctx context.Context, state *journal.State, obs observed, reboot func() error) error {
	state.Current.Phase = journal.PhaseRebootIssued
	state.Current.BootIDBefore = obs.bootID
	state.Current.Message = "reboot requested"
	state.Current.UpdatedAt = a.now()
	if err := a.Journal.Save(*state); err != nil {
		return err
	}
	// Report before the reboot so Hive sees the request was taken.
	_ = a.report(ctx, *state, obs)
	if err := reboot(); err != nil {
		a.finish(state, journal.PhaseFailed, "reboot request failed: "+err.Error())
		return a.Journal.Save(*state)
	}
	return nil
}

// Run reconciles every interval until ctx ends.
func (a *Agent) Run(ctx context.Context, interval time.Duration) {
	for {
		if err := a.Reconcile(ctx); err != nil && ctx.Err() == nil {
			a.logf("os-agent: %v", err)
		}
		t := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
