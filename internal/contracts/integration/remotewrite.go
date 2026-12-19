package integration

import (
	"errors"
	"sync"
)

var (
	ErrUnresolved       = errors.New("remote_write_unresolved")
	ErrStale            = errors.New("stale_attempt")
	ErrTerminalRequired = errors.New("terminal_proof_required")
	ErrInvalid          = errors.New("invalid_attempt")
)

type Desired struct {
	Active     bool
	Cap        int
	LimitBytes int64
}
type Attempt struct {
	Identity, ID      string
	Epoch, Generation int64
	Desired           Desired
}
type Completion struct {
	Attempt          Attempt
	Kind, Reference  string
	Observed         Desired
	ServerBoundKnown bool
}
type WriteRecord struct {
	Attempt Attempt
	Phase   string
}

func ValidAttempt(a Attempt) bool {
	return a.Identity != "" && a.ID != "" && a.Epoch > 0 && a.Generation > 0 && a.Desired.Cap >= 0 && a.Desired.LimitBytes >= 0
}
func ValidateCompletion(c Completion) error {
	if !ValidAttempt(c.Attempt) || c.Reference == "" || c.Observed != c.Attempt.Desired {
		return ErrTerminalRequired
	}
	if c.Kind == "fixture_server_terminal" {
		return nil
	}
	if c.Kind == "fixture_server_quiescent" && c.ServerBoundKnown {
		return nil
	}
	return ErrTerminalRequired
}

// MemoryJournal is a reference model; sharing it across coordinators simulates
// restarts, not disk durability. Separate real-PG tests exercise a scratch store.
type MemoryJournal struct {
	mu      sync.Mutex
	records map[string]WriteRecord
	seen    map[string]map[string]bool
}

func NewMemoryJournal() *MemoryJournal {
	return &MemoryJournal{records: map[string]WriteRecord{}, seen: map[string]map[string]bool{}}
}
func (j *MemoryJournal) Begin(a Attempt) error {
	if !ValidAttempt(a) {
		return ErrInvalid
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	old, ok := j.records[a.Identity]
	if ok {
		if old.Phase != "terminal" {
			return ErrUnresolved
		}
		if a.Epoch < old.Attempt.Epoch || (a.Epoch == old.Attempt.Epoch && a.Generation <= old.Attempt.Generation) {
			return ErrStale
		}
	}
	if j.seen[a.Identity][a.ID] {
		return ErrStale
	}
	if j.seen[a.Identity] == nil {
		j.seen[a.Identity] = map[string]bool{}
	}
	j.seen[a.Identity][a.ID] = true
	j.records[a.Identity] = WriteRecord{Attempt: a, Phase: "inflight"}
	return nil
}
func (j *MemoryJournal) Unknown(a Attempt) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	old, ok := j.records[a.Identity]
	if !ok || old.Attempt != a {
		return ErrStale
	}
	if old.Phase == "terminal" {
		return nil
	}
	old.Phase = "unknown"
	j.records[a.Identity] = old
	return nil
}
func (j *MemoryJournal) Complete(c Completion) error {
	if err := ValidateCompletion(c); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	old, ok := j.records[c.Attempt.Identity]
	if !ok || old.Attempt != c.Attempt {
		return ErrStale
	}
	old.Phase = "terminal"
	j.records[c.Attempt.Identity] = old
	return nil
}
func (j *MemoryJournal) Snapshot(id string) (WriteRecord, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.records[id]
	return r, ok
}

// Neither fixture terminal events nor client deadlines authorize live writes.
func ExternalWriteGate() string { return "remote_terminal_capability_unverified" }

// FixtureRevokeComplete requires every expected old/new identity to be terminal
// and disabled. It is not physical connection revocation proof.
func FixtureRevokeComplete(j *MemoryJournal, identities []string) bool {
	if len(identities) == 0 {
		return false
	}
	for _, id := range identities {
		r, ok := j.Snapshot(id)
		if !ok || r.Phase != "terminal" || r.Attempt.Desired.Active {
			return false
		}
	}
	return true
}
