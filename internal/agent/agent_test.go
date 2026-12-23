package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootc"
	"artisan-os/internal/journal"
)

var (
	digA = "sha256:" + strings.Repeat("a", 64)
	digB = "sha256:" + strings.Repeat("b", 64)
	refB = "registry.example/artisan/os@" + digB
	t0   = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
)

type fakeHost struct {
	slots               bootc.Status
	stageErr, rebootErr error
	inspectErr          error
	staged, rollbacks   int
	reboots             int
	// stageTo is what Stage puts in the staged slot; unheld stages it so that
	// any restart boots it, as before Artisan OS held staged images.
	stageTo string
	unheld  bool
}

// restart is a restart nobody asked Hive for: it boots the staged image unless
// that is held, and the staged slot is empty afterwards (seen on bootc 1.17).
func (f *fixture) restart(boot string) {
	f.info.boot = boot
	if s := f.host.slots.Staged; s != nil && !f.host.slots.StagedHeld {
		old := f.host.slots.Booted
		f.host.slots.Booted, f.host.slots.Rollback = *s, &old
	}
	f.host.slots.Staged, f.host.slots.StagedHeld = nil, false
}

func (h *fakeHost) Inspect(context.Context) (bootc.Status, error) { return h.slots, h.inspectErr }
func (h *fakeHost) Stage(_ context.Context, _, ref string) error {
	h.staged++
	if h.stageErr != nil {
		return h.stageErr
	}
	d := h.stageTo
	if d == "" {
		d = v1alpha1.DigestOf(ref)
	}
	h.slots.Staged = &v1alpha1.Deployment{Image: ref, Digest: d}
	h.slots.StagedHeld = !h.unheld
	return nil
}
func (h *fakeHost) Activate(context.Context, string, string) error {
	h.reboots++
	if h.rebootErr == nil {
		h.slots.StagedHeld = false
	}
	return h.rebootErr
}
func (h *fakeHost) Rollback(context.Context, string) error { h.rollbacks++; return nil }
func (h *fakeHost) Reboot(context.Context, string) error   { h.reboots++; return h.rebootErr }

type fakeHive struct {
	req      *v1alpha1.MaintenanceRequest
	statuses []v1alpha1.NodeOSStatus
	getErr   error
}

func (h *fakeHive) GetMaintenance(context.Context, string) (*v1alpha1.MaintenanceRequest, error) {
	return h.req, h.getErr
}
func (h *fakeHive) PutStatus(_ context.Context, st v1alpha1.NodeOSStatus) error {
	h.statuses = append(h.statuses, st)
	return nil
}
func (h *fakeHive) last() v1alpha1.NodeOSStatus { return h.statuses[len(h.statuses)-1] }

type memJournal struct {
	state journal.State
	saves int
}

func (j *memJournal) Load() (journal.State, error) { return j.state, nil }
func (j *memJournal) Save(s journal.State) error {
	j.state = s
	j.saves++
	return nil
}

type fakeInfo struct{ boot string }

func (f *fakeInfo) BootID() (string, error)    { return f.boot, nil }
func (f *fakeInfo) MachineID() (string, error) { return strings.Repeat("1", 32), nil }
func (f *fakeInfo) KernelVersion() string      { return "6.12.0" }
func (f *fakeInfo) OSVersion() string          { return "10.1.0" }

type okHealth struct{}

func (okHealth) Run(context.Context) []v1alpha1.HealthCheck {
	return []v1alpha1.HealthCheck{{Name: "selinux-enforcing", Passed: true}}
}

type fixture struct {
	a    *Agent
	host *fakeHost
	hive *fakeHive
	j    *memJournal
	info *fakeInfo
	now  time.Time
}

func newFixture() *fixture {
	f := &fixture{
		host: &fakeHost{slots: bootc.Status{Booted: v1alpha1.Deployment{Digest: digA}}},
		hive: &fakeHive{},
		j:    &memJournal{state: journal.State{APIVersion: v1alpha1.APIVersion}},
		info: &fakeInfo{boot: "boot-1"},
		now:  t0,
	}
	f.a = &Agent{
		Node: "node-1", Version: "test", Host: f.host, Hive: f.hive, Journal: f.j, Info: f.info,
		Health: okHealth{}, FreeBytes: func() uint64 { return 42 }, Now: func() time.Time { return f.now },
		Logf: func(string, ...any) {},
	}
	return f
}

func request(op string, action v1alpha1.Action, epoch int64) *v1alpha1.MaintenanceRequest {
	return &v1alpha1.MaintenanceRequest{
		APIVersion: v1alpha1.APIVersion, OperationID: op, Rollout: "r1", Node: "node-1", Action: action,
		TargetImage: refB, PreviousDigest: digA, FencingEpoch: epoch, IssuedAt: t0, Expiry: t0.Add(time.Hour),
	}
}

func (f *fixture) reconcile(t *testing.T) {
	t.Helper()
	if err := f.a.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestReportsStatusWithoutRequest(t *testing.T) {
	f := newFixture()
	f.reconcile(t)
	st := f.hive.last()
	if st.Booted.Digest != digA || st.BootID != "boot-1" || !st.Healthy() || st.FreeDeploymentBytes != 42 || st.LastOperation != nil {
		t.Fatalf("status = %+v", st)
	}
}

func TestStageThenActivateThenRebootResolves(t *testing.T) {
	f := newFixture()
	f.hive.req = request("op-stage", v1alpha1.ActionStage, 5)
	f.reconcile(t)
	if f.host.staged != 1 || f.host.reboots != 0 {
		t.Fatalf("staged=%d reboots=%d", f.host.staged, f.host.reboots)
	}
	if lo := f.hive.last().LastOperation; lo == nil || lo.State != v1alpha1.OperationSucceeded {
		t.Fatalf("last op = %+v", lo)
	}
	// The same request again is a no-op.
	f.reconcile(t)
	if f.host.staged != 1 {
		t.Fatalf("stage repeated: %d", f.host.staged)
	}

	f.hive.req = request("op-activate", v1alpha1.ActionActivate, 5)
	f.reconcile(t)
	if f.host.reboots != 1 {
		t.Fatalf("reboots = %d", f.host.reboots)
	}
	if f.j.state.Current == nil || f.j.state.Current.Phase != journal.PhaseRebootIssued || f.j.state.Current.BootIDBefore != "boot-1" {
		t.Fatalf("journal = %+v", f.j.state.Current)
	}
	// Before the reboot lands, retries never reboot again.
	f.reconcile(t)
	if f.host.reboots != 1 {
		t.Fatalf("second reboot issued")
	}

	// The node comes back on the target.
	f.info.boot = "boot-2"
	f.host.slots = bootc.Status{Booted: v1alpha1.Deployment{Digest: digB}, Rollback: &v1alpha1.Deployment{Digest: digA}}
	f.reconcile(t)
	lo := f.hive.last().LastOperation
	if lo == nil || lo.OperationID != "op-activate" || lo.State != v1alpha1.OperationSucceeded {
		t.Fatalf("last op = %+v", lo)
	}
	if f.host.reboots != 1 {
		t.Fatalf("reboots = %d after resolution", f.host.reboots)
	}
}

func TestRebootIntoWrongDeploymentFails(t *testing.T) {
	f := newFixture()
	f.host.slots.Staged = &v1alpha1.Deployment{Digest: digB}
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	f.info.boot = "boot-2" // rebooted, but the bootloader fell back to A
	f.hive.req = nil
	f.reconcile(t)
	lo := f.hive.last().LastOperation
	if lo.State != v1alpha1.OperationFailed || !strings.Contains(lo.Message, "fallen back") {
		t.Fatalf("last op = %+v", lo)
	}
}

func TestRebootThatNeverHappensFailsAfterTimeout(t *testing.T) {
	f := newFixture()
	f.host.slots.Staged = &v1alpha1.Deployment{Digest: digB}
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	f.now = t0.Add(DefaultRebootTimeout + time.Minute)
	f.hive.req.Expiry = f.now.Add(time.Hour)
	f.reconcile(t)
	if f.host.reboots != 1 {
		t.Fatalf("reboots = %d", f.host.reboots)
	}
	lo := f.hive.last().LastOperation
	if lo.State != v1alpha1.OperationFailed || !strings.Contains(lo.Message, "not retrying") {
		t.Fatalf("last op = %+v", lo)
	}
}

func TestActivateRequiresStagedTarget(t *testing.T) {
	f := newFixture()
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	if f.host.reboots != 0 || f.hive.last().LastOperation.State != v1alpha1.OperationFailed {
		t.Fatalf("reboots=%d last=%+v", f.host.reboots, f.hive.last().LastOperation)
	}
}

func TestActivateWhenAlreadyBooted(t *testing.T) {
	f := newFixture()
	f.host.slots.Booted.Digest = digB
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	if f.host.reboots != 0 || f.hive.last().LastOperation.State != v1alpha1.OperationSucceeded {
		t.Fatal("expected success without reboot")
	}
}

func TestRollback(t *testing.T) {
	f := newFixture()
	f.host.slots = bootc.Status{Booted: v1alpha1.Deployment{Digest: digB}, Rollback: &v1alpha1.Deployment{Digest: digA}}
	f.hive.req = request("op-rb", v1alpha1.ActionRollback, 3)
	f.reconcile(t)
	if f.host.rollbacks != 1 || f.host.reboots != 1 {
		t.Fatalf("rollbacks=%d reboots=%d", f.host.rollbacks, f.host.reboots)
	}
	f.info.boot = "boot-2"
	f.host.slots = bootc.Status{Booted: v1alpha1.Deployment{Digest: digA}}
	f.reconcile(t)
	if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationSucceeded {
		t.Fatalf("last op = %+v", lo)
	}
}

func TestRollbackRefusedWhenSlotDiffers(t *testing.T) {
	f := newFixture()
	f.host.slots = bootc.Status{Booted: v1alpha1.Deployment{Digest: digB}}
	f.hive.req = request("op-rb", v1alpha1.ActionRollback, 3)
	f.reconcile(t)
	if f.host.reboots != 0 || f.hive.last().LastOperation.State != v1alpha1.OperationFailed {
		t.Fatal("rollback without the expected slot must fail without reboot")
	}
	// Already on the previous deployment: success without reboot.
	f2 := newFixture()
	f2.hive.req = request("op-rb", v1alpha1.ActionRollback, 3)
	f2.reconcile(t)
	if f2.host.reboots != 0 || f2.hive.last().LastOperation.State != v1alpha1.OperationSucceeded {
		t.Fatal("expected success when already on previous")
	}
}

func TestStaleEpochRejected(t *testing.T) {
	f := newFixture()
	f.hive.req = request("op-1", v1alpha1.ActionStage, 9)
	f.reconcile(t)
	f.hive.req = request("op-2", v1alpha1.ActionStage, 4)
	err := f.a.Reconcile(context.Background())
	if !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("err = %v", err)
	}
}

func TestInvalidAndExpiredRequestsRejected(t *testing.T) {
	f := newFixture()
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.hive.req.Node = "node-2"
	if err := f.a.Reconcile(context.Background()); !errors.Is(err, v1alpha1.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.now = t0.Add(2 * time.Hour)
	if err := f.a.Reconcile(context.Background()); !errors.Is(err, v1alpha1.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if f.host.staged != 0 {
		t.Fatal("invalid request executed")
	}
}

func TestStageFailures(t *testing.T) {
	f := newFixture()
	f.host.stageErr = errors.New("signature rejected")
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.reconcile(t)
	if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationFailed || !strings.Contains(lo.Message, "signature") {
		t.Fatalf("last = %+v", lo)
	}

	f = newFixture()
	f.host.stageTo = digA // staged something else
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.reconcile(t)
	if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationFailed {
		t.Fatalf("last = %+v", lo)
	}

	f = newFixture()
	f.host.slots.Booted.Digest = digB
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.reconcile(t)
	if f.host.staged != 0 || f.hive.last().LastOperation.State != v1alpha1.OperationSucceeded {
		t.Fatal("staging the booted image should succeed without work")
	}
}

func TestInterruptedStagingResumes(t *testing.T) {
	f := newFixture()
	f.j.state.Current = &journal.Entry{OperationID: "op-1", Action: v1alpha1.ActionStage, TargetImage: refB, Phase: journal.PhaseStaging, FencingEpoch: 1}
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.reconcile(t)
	if f.host.staged != 1 || f.hive.last().LastOperation.State != v1alpha1.OperationSucceeded {
		t.Fatalf("staged=%d last=%+v", f.host.staged, f.hive.last().LastOperation)
	}
}

func TestNewOperationRefusedWhileRebootPending(t *testing.T) {
	f := newFixture()
	f.host.slots.Staged = &v1alpha1.Deployment{Digest: digB}
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	f.hive.req = request("op-other", v1alpha1.ActionStage, 1)
	if err := f.a.Reconcile(context.Background()); err == nil || !strings.Contains(err.Error(), "still RebootIssued") {
		t.Fatalf("err = %v", err)
	}
}

func TestRebootErrorFailsOperation(t *testing.T) {
	f := newFixture()
	f.host.slots.Staged = &v1alpha1.Deployment{Digest: digB}
	f.host.rebootErr = errors.New("broker down")
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationFailed {
		t.Fatalf("last = %+v", lo)
	}
}

func TestErrorsPropagate(t *testing.T) {
	f := newFixture()
	f.host.inspectErr = errors.New("broker unreachable")
	if err := f.a.Reconcile(context.Background()); err == nil {
		t.Fatal("expected inspect error")
	}
	f = newFixture()
	f.hive.getErr = errors.New("hive down")
	if err := f.a.Reconcile(context.Background()); err == nil {
		t.Fatal("expected hive error")
	}
	if len(f.hive.statuses) != 1 {
		t.Fatal("status must be reported even when hive has no request")
	}
}

func TestReportOnlyNeverActsOrWrites(t *testing.T) {
	f := newFixture()
	f.j.state.Current = &journal.Entry{OperationID: "op-act", Action: v1alpha1.ActionActivate, TargetImage: refB, Phase: journal.PhaseRebootIssued, BootIDBefore: "boot-0"}
	f.host.slots.Booted.Digest = digB
	f.hive.req = request("op-next", v1alpha1.ActionStage, 1)
	if err := f.a.ReportOnly(context.Background()); err != nil {
		t.Fatal(err)
	}
	if lo := f.hive.last().LastOperation; lo == nil || lo.State != v1alpha1.OperationSucceeded {
		t.Fatalf("last op = %+v", lo)
	}
	if f.j.saves != 0 || f.host.staged != 0 || f.host.reboots != 0 {
		t.Fatalf("saves=%d staged=%d reboots=%d", f.j.saves, f.host.staged, f.host.reboots)
	}
	f.host.inspectErr = errors.New("broker down")
	if err := f.a.ReportOnly(context.Background()); err == nil {
		t.Fatal("want inspect error")
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	f := newFixture()
	ctx, cancel := context.WithCancel(context.Background())
	f.a.Hive = &cancelHive{fakeHive: f.hive, cancel: cancel}
	f.a.Run(ctx, time.Millisecond)
	if len(f.hive.statuses) == 0 {
		t.Fatal("Run never reconciled")
	}
}

type cancelHive struct {
	*fakeHive
	cancel func()
}

func (c *cancelHive) GetMaintenance(ctx context.Context, n string) (*v1alpha1.MaintenanceRequest, error) {
	c.cancel()
	return c.fakeHive.GetMaintenance(ctx, n)
}

func TestOnlyActivateBootsAStagedImage(t *testing.T) {
	previous := &v1alpha1.Deployment{Digest: "sha256:" + strings.Repeat("0", 64)}
	staged := func(t *testing.T) *fixture {
		f := newFixture()
		f.host.slots.Rollback = previous
		f.hive.req = request("op-stage", v1alpha1.ActionStage, 1)
		f.reconcile(t)
		if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationSucceeded || f.hive.last().Staged == nil {
			t.Fatalf("not staged: %+v", lo)
		}
		return f
	}

	// Hive refused the release or the rollout was aborted: the request is gone.
	f := staged(t)
	f.hive.req = nil
	f.restart("boot-2")
	f.reconcile(t)
	if st := f.hive.last(); st.Booted.Digest != digA || st.Staged != nil || st.Rollback != previous {
		t.Fatalf("after a restart: %+v", st)
	}

	// A later Activate does not pretend: the image is not there any more.
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationFailed || f.host.reboots != 0 {
		t.Fatalf("reboots=%d last=%+v", f.host.reboots, lo)
	}

	// The restart Hive asks for does boot it.
	f = staged(t)
	f.hive.req = request("op-act", v1alpha1.ActionActivate, 1)
	f.reconcile(t)
	f.restart("boot-2")
	f.reconcile(t)
	if st := f.hive.last(); st.Booted.Digest != digB || st.LastOperation.State != v1alpha1.OperationSucceeded {
		t.Fatalf("after Activate: %+v", st)
	}
}

func TestStagingWithoutAHoldFails(t *testing.T) {
	f := newFixture()
	f.host.unheld = true
	f.hive.req = request("op-1", v1alpha1.ActionStage, 1)
	f.reconcile(t)
	if lo := f.hive.last().LastOperation; lo.State != v1alpha1.OperationFailed || !strings.Contains(lo.Message, "not held") {
		t.Fatalf("last = %+v", lo)
	}
}
