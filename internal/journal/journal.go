// Package journal is the node's durable maintenance journal. The OS agent
// records every operation it accepts here, and records a pending reboot
// with the current boot ID before it asks for the reboot, so after a crash,
// a restart or a reboot it can tell exactly what already happened and never
// repeats a reboot for the same operation.
package journal

import (
	"errors"
	"fmt"
	"os"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/fsutil"
)

// DefaultPath is where the journal lives on a node; /var persists across
// bootc deployments and is not reverted by a rollback.
const DefaultPath = "/var/lib/artisan/maintenance/journal.json"

// historyLimit bounds how many finished operations are kept.
const historyLimit = 20

// Phase is where an accepted operation stands on the node.
type Phase string

// Phases. Succeeded and Failed are terminal.
const (
	PhaseAccepted     Phase = "Accepted"
	PhaseStaging      Phase = "Staging"
	PhaseRebootIssued Phase = "RebootIssued"
	PhaseSucceeded    Phase = "Succeeded"
	PhaseFailed       Phase = "Failed"
)

// Terminal reports whether the phase ends the operation.
func (p Phase) Terminal() bool { return p == PhaseSucceeded || p == PhaseFailed }

// Entry is one operation the agent accepted.
type Entry struct {
	OperationID    string          `json:"operation_id"`
	Rollout        string          `json:"rollout,omitempty"`
	Action         v1alpha1.Action `json:"action"`
	TargetImage    string          `json:"target_image,omitempty"`
	PreviousDigest string          `json:"previous_digest,omitempty"`
	FencingEpoch   int64           `json:"fencing_epoch"`
	Phase          Phase           `json:"phase"`
	// BootIDBefore is the boot ID recorded just before a reboot request.
	BootIDBefore string    `json:"boot_id_before,omitempty"`
	Message      string    `json:"message,omitempty"`
	AcceptedAt   time.Time `json:"accepted_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Report converts the entry into the wire report.
func (e Entry) Report() *v1alpha1.OperationReport {
	state := v1alpha1.OperationRunning
	switch e.Phase {
	case PhaseSucceeded:
		state = v1alpha1.OperationSucceeded
	case PhaseFailed:
		state = v1alpha1.OperationFailed
	}
	return &v1alpha1.OperationReport{
		OperationID: e.OperationID, Action: e.Action, State: state, Message: e.Message,
		BootIDBefore: e.BootIDBefore, UpdatedAt: e.UpdatedAt,
	}
}

// State is the whole journal.
type State struct {
	APIVersion string `json:"api_version"`
	// HighestEpoch is the newest Hive leadership epoch seen; requests from
	// older epochs come from a deposed leader and are refused.
	HighestEpoch int64   `json:"highest_epoch"`
	Current      *Entry  `json:"current,omitempty"`
	History      []Entry `json:"history,omitempty"`
}

// Seen reports whether the operation is current or already finished.
func (s State) Seen(operationID string) (Entry, bool) {
	if s.Current != nil && s.Current.OperationID == operationID {
		return *s.Current, true
	}
	for _, e := range s.History {
		if e.OperationID == operationID {
			return e, true
		}
	}
	return Entry{}, false
}

// Finish moves a terminal current entry into history.
func (s *State) Finish() {
	if s.Current == nil || !s.Current.Phase.Terminal() {
		return
	}
	s.History = append([]Entry{*s.Current}, s.History...)
	if len(s.History) > historyLimit {
		s.History = s.History[:historyLimit]
	}
	s.Current = nil
}

// Last returns the operation to report: the current one, or else the most
// recently finished.
func (s State) Last() *Entry {
	if s.Current != nil {
		return s.Current
	}
	if len(s.History) > 0 {
		return &s.History[0]
	}
	return nil
}

// Journal reads and writes the journal file.
type Journal struct {
	Path string
}

// Load reads the journal; a missing journal is an empty state.
func (j Journal) Load() (State, error) {
	var s State
	err := fsutil.ReadJSON(j.Path, &s)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return State{APIVersion: v1alpha1.APIVersion}, nil
	case err != nil:
		return State{}, fmt.Errorf("load maintenance journal: %w", err)
	}
	if s.APIVersion != v1alpha1.APIVersion {
		return State{}, fmt.Errorf("maintenance journal %s has api_version %q, want %q", j.Path, s.APIVersion, v1alpha1.APIVersion)
	}
	return s, nil
}

// Save writes the journal durably.
func (j Journal) Save(s State) error {
	s.APIVersion = v1alpha1.APIVersion
	if err := fsutil.WriteJSONAtomic(j.Path, s, 0o600); err != nil {
		return fmt.Errorf("save maintenance journal: %w", err)
	}
	return nil
}
