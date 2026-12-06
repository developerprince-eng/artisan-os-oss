package journal

import (
	"os"
	"path/filepath"
	"testing"

	"artisan-os/api/v1alpha1"
)

func TestLoadSaveAndHistory(t *testing.T) {
	j := Journal{Path: filepath.Join(t.TempDir(), "m", "journal.json")}
	s, err := j.Load()
	if err != nil || s.Current != nil || s.APIVersion != v1alpha1.APIVersion {
		t.Fatalf("empty load = %+v, %v", s, err)
	}
	if s.Last() != nil {
		t.Fatal("empty journal has no last op")
	}
	for i := 0; i < historyLimit+5; i++ {
		s.Current = &Entry{OperationID: string(rune('a'+i%26)) + "x", Phase: PhaseAccepted}
		s.Finish() // not terminal: stays current
		if s.Current == nil {
			t.Fatal("non-terminal entry finished")
		}
		s.Current.Phase = PhaseSucceeded
		s.Finish()
	}
	if len(s.History) != historyLimit {
		t.Fatalf("history = %d", len(s.History))
	}
	s.HighestEpoch = 7
	s.Current = &Entry{OperationID: "cur", Phase: PhaseRebootIssued, Action: v1alpha1.ActionActivate}
	if err := j.Save(s); err != nil {
		t.Fatal(err)
	}
	got, err := j.Load()
	if err != nil || got.HighestEpoch != 7 || got.Current.OperationID != "cur" {
		t.Fatalf("load = %+v, %v", got, err)
	}
	if e, ok := got.Seen("cur"); !ok || e.Phase != PhaseRebootIssued {
		t.Fatal("current not seen")
	}
	if _, ok := got.Seen(got.History[0].OperationID); !ok {
		t.Fatal("history not seen")
	}
	if _, ok := got.Seen("nope"); ok {
		t.Fatal("unknown op seen")
	}
	if r := got.Last().Report(); r.State != v1alpha1.OperationRunning {
		t.Fatalf("report = %+v", r)
	}
	if r := got.History[0].Report(); r.State != v1alpha1.OperationSucceeded {
		t.Fatalf("report = %+v", r)
	}
	if r := (Entry{Phase: PhaseFailed}).Report(); r.State != v1alpha1.OperationFailed {
		t.Fatal("failed report")
	}
}

func TestLoadRejectsCorruptOrForeign(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "j.json")
	os.WriteFile(p, []byte("{"), 0o600)
	if _, err := (Journal{Path: p}).Load(); err == nil {
		t.Fatal("corrupt journal must fail")
	}
	os.WriteFile(p, []byte(`{"api_version":"other/v9"}`), 0o600)
	if _, err := (Journal{Path: p}).Load(); err == nil {
		t.Fatal("foreign journal must fail")
	}
}
