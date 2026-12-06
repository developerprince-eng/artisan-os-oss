package v1alpha1

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	dig = "sha256:" + strings.Repeat("a", 64)
	ref = "registry.example:5000/artisan/os@" + dig
	now = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
)

func TestRefsAndActions(t *testing.T) {
	if !ValidImageRef(ref) || ValidImageRef("registry.example/os:latest") || ValidImageRef("os@"+dig) {
		t.Fatal("image ref validation")
	}
	if DigestOf(ref) != dig || DigestOf("x") != "" || !ValidDigest(dig) {
		t.Fatal("digest")
	}
	if !ActionActivate.Reboots() || ActionStage.Reboots() || Action("Exec").Valid() {
		t.Fatal("actions")
	}
}

func TestMaintenanceValidate(t *testing.T) {
	ok := MaintenanceRequest{APIVersion: APIVersion, OperationID: "op-1", Node: "n1", Action: ActionStage, TargetImage: ref, FencingEpoch: 1, Expiry: now.Add(time.Hour)}
	if err := ok.Validate("n1", now); err != nil {
		t.Fatal(err)
	}
	mutations := []func(*MaintenanceRequest){
		func(r *MaintenanceRequest) { r.APIVersion = "v0" },
		func(r *MaintenanceRequest) { r.OperationID = "a/b" },
		func(r *MaintenanceRequest) { r.Node = "n2" },
		func(r *MaintenanceRequest) { r.Action = "Exec" },
		func(r *MaintenanceRequest) { r.FencingEpoch = 0 },
		func(r *MaintenanceRequest) { r.Expiry = now },
		func(r *MaintenanceRequest) { r.TargetImage = "os:latest" },
		func(r *MaintenanceRequest) { r.Action = ActionRollback },
	}
	for i, m := range mutations {
		r := ok
		m(&r)
		if err := r.Validate("n1", now); !errors.Is(err, ErrInvalid) {
			t.Errorf("mutation %d: err = %v", i, err)
		}
	}
	rb := ok
	rb.Action, rb.TargetImage, rb.PreviousDigest = ActionRollback, "", dig
	if err := rb.Validate("n1", now); err != nil {
		t.Fatal(err)
	}
}

func TestStatusEnrollmentRelease(t *testing.T) {
	st := NodeOSStatus{APIVersion: APIVersion, Node: "n1", BootID: "b", Booted: Deployment{Digest: dig}}
	if err := st.Validate(); err != nil || st.Healthy() {
		t.Fatal("status without checks is valid but not healthy")
	}
	st.Health = []HealthCheck{{Name: "x", Passed: true}}
	if !st.Healthy() {
		t.Fatal("healthy")
	}
	st.Health = append(st.Health, HealthCheck{Name: "y"})
	if st.Healthy() {
		t.Fatal("unhealthy")
	}
	for _, bad := range []NodeOSStatus{{}, {APIVersion: APIVersion, Node: "N!"}, {APIVersion: APIVersion, Node: "n"}, {APIVersion: APIVersion, Node: "n", BootID: "b", Booted: Deployment{Digest: "x"}}} {
		if bad.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	er := EnrollmentRequest{APIVersion: APIVersion, Token: "t", Node: "n1", MachineID: strings.Repeat("1", 32), PublicKey: "k"}
	if err := er.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, m := range []func(*EnrollmentRequest){
		func(r *EnrollmentRequest) { r.APIVersion = "" }, func(r *EnrollmentRequest) { r.Token = "" },
		func(r *EnrollmentRequest) { r.Node = "" }, func(r *EnrollmentRequest) { r.MachineID = "1" },
		func(r *EnrollmentRequest) { r.PublicKey = "" },
	} {
		r := er
		m(&r)
		if r.Validate() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	for _, r := range []NodeRole{RoleControlPlane, RoleWorker, RoleCombined, RoleOperator} {
		if !r.Valid() {
			t.Error(r)
		}
	}
	if NodeRole("x").Valid() {
		t.Fatal("unknown role")
	}

	rel := ReleaseMetadata{APIVersion: APIVersion, OSVersion: "0.1.0", Architecture: "x86_64", Image: ref, MinProtocol: 1, MaxProtocol: 1, Channel: "stable"}
	if err := rel.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, m := range []func(*ReleaseMetadata){
		func(r *ReleaseMetadata) { r.APIVersion = "" }, func(r *ReleaseMetadata) { r.OSVersion = "" },
		func(r *ReleaseMetadata) { r.Architecture = "ppc" }, func(r *ReleaseMetadata) { r.Image = "x:y" },
		func(r *ReleaseMetadata) { r.MaxProtocol = 0 }, func(r *ReleaseMetadata) { r.Channel = "beta" },
	} {
		r := rel
		m(&r)
		if r.Validate() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}
