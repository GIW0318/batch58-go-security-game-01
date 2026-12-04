package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the assertion counter window.
var (
	ErrInvalidCredential  = errors.New("invalid credential")
	ErrCredentialExists   = errors.New("credential already registered")
	ErrCredentialBudget   = errors.New("credential budget exhausted")
	ErrUnknownCredential  = errors.New("credential not registered")
	ErrBindingMismatch    = errors.New("assertion binding mismatch")
	ErrCounterReplay      = errors.New("assertion counter replayed")
	ErrCounterRegression  = errors.New("assertion counter regressed")
	ErrCounterUnsupported = errors.New("zero counter not allowed")
	ErrCredentialCloned   = errors.New("credential marked cloned")
	ErrCredentialRevoked  = errors.New("credential revoked")
	ErrBadSnapshot        = errors.New("malformed counter snapshot")
)

// Credential status values kept by the window.
const (
	CredentialActive  = "active"
	CredentialCloned  = "cloned"
	CredentialRevoked = "revoked"
)

// CounterPolicy carries the credential budget and the zero-counter stance.
type CounterPolicy struct {
	MaxCredentials   int
	AllowZeroCounter bool
}

// CredentialInit is the registration payload of one authenticator credential.
type CredentialInit struct {
	CredentialID string
	UserID       string
}

// CounterState is the observable state of one credential.
type CounterState struct {
	CredentialID string
	UserID       string
	Counter      uint32
	Status       string
	Assertions   int
}

// Assertion is one proof presented for a credential.
type Assertion struct {
	CredentialID string
	UserID       string
	Counter      uint32
}

// CounterStats aggregates the credential states.
type CounterStats struct {
	Credentials int
	Active      int
	Cloned      int
	Revoked     int
	Assertions  int
}

// AssertionCounterWindow owns credential counters and the sticky clone marking.
type AssertionCounterWindow struct {
	policy      CounterPolicy
	mu          sync.Mutex
	credentials map[string]*credentialRecord
}

type credentialRecord struct {
	userID     string
	counter    uint32
	status     string
	assertions int
}

const counterSnapshotVersion = 1

type counterSnapshot struct {
	Version int            `json:"version"`
	States  []CounterState `json:"states"`
}

// NewAssertionCounterWindow builds an empty window with the given policy.
func NewAssertionCounterWindow(policy CounterPolicy) *AssertionCounterWindow {
	return &AssertionCounterWindow{
		policy:      policy,
		credentials: make(map[string]*credentialRecord),
	}
}

// Policy returns the policy the window was built with.
func (w *AssertionCounterWindow) Policy() CounterPolicy {
	return w.policy
}

// Register adds one credential and returns its initial state.
func (w *AssertionCounterWindow) Register(init CredentialInit) (CounterState, error) {
	if strings.TrimSpace(init.CredentialID) == "" || strings.TrimSpace(init.UserID) == "" {
		return CounterState{}, ErrInvalidCredential
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.credentials[init.CredentialID]; exists {
		return CounterState{}, ErrCredentialExists
	}
	if len(w.credentials) >= w.policy.MaxCredentials {
		return CounterState{}, ErrCredentialBudget
	}

	record := &credentialRecord{
		userID: init.UserID,
		status: CredentialActive,
	}
	w.credentials[init.CredentialID] = record
	return stateFor(init.CredentialID, record), nil
}

// Assert validates one counter proof and advances the stored counter.
func (w *AssertionCounterWindow) Assert(a Assertion) (CounterState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.credentials[a.CredentialID]
	if !ok {
		return CounterState{}, ErrUnknownCredential
	}
	if a.UserID != record.userID {
		return stateFor(a.CredentialID, record), ErrBindingMismatch
	}
	switch record.status {
	case CredentialCloned:
		return stateFor(a.CredentialID, record), ErrCredentialCloned
	case CredentialRevoked:
		return stateFor(a.CredentialID, record), ErrCredentialRevoked
	}

	if a.Counter == 0 && !w.policy.AllowZeroCounter {
		return stateFor(a.CredentialID, record), ErrCounterUnsupported
	}
	if a.Counter < record.counter {
		record.status = CredentialCloned
		return stateFor(a.CredentialID, record), ErrCounterRegression
	}
	if a.Counter == record.counter && a.Counter != 0 {
		return stateFor(a.CredentialID, record), ErrCounterReplay
	}

	record.counter = a.Counter
	record.assertions++
	return stateFor(a.CredentialID, record), nil
}

// Status returns the state of one credential.
func (w *AssertionCounterWindow) Status(credentialID string) (CounterState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.credentials[credentialID]
	if !ok {
		return CounterState{}, false
	}
	return stateFor(credentialID, record), true
}

// Revoke permanently disables one credential.
func (w *AssertionCounterWindow) Revoke(credentialID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, ok := w.credentials[credentialID]
	if !ok || record.status != CredentialActive {
		return false
	}
	record.status = CredentialRevoked
	return true
}

// CredentialCount returns the number of registered credentials.
func (w *AssertionCounterWindow) CredentialCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.credentials)
}

// CloneCount returns the number of credentials marked as cloned.
func (w *AssertionCounterWindow) CloneCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	count := 0
	for _, record := range w.credentials {
		if record.status == CredentialCloned {
			count++
		}
	}
	return count
}

// SnapshotStates returns every credential state ordered by credential id.
func (w *AssertionCounterWindow) SnapshotStates() []CounterState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snapshotStatesLocked()
}

// Snapshot exports every credential state.
func (w *AssertionCounterWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	states := w.snapshotStatesLocked()
	w.mu.Unlock()

	return json.Marshal(counterSnapshot{
		Version: counterSnapshotVersion,
		States:  states,
	})
}

// Restore replaces the whole window state from a snapshot.
func (w *AssertionCounterWindow) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot counterSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != counterSnapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*credentialRecord, len(snapshot.States))
	for _, state := range snapshot.States {
		if strings.TrimSpace(state.CredentialID) == "" || strings.TrimSpace(state.UserID) == "" {
			return ErrBadSnapshot
		}
		if state.Status != CredentialActive && state.Status != CredentialCloned && state.Status != CredentialRevoked {
			return ErrBadSnapshot
		}
		if state.Assertions < 0 {
			return ErrBadSnapshot
		}
		if _, exists := restored[state.CredentialID]; exists {
			return ErrBadSnapshot
		}
		restored[state.CredentialID] = &credentialRecord{
			userID:     state.UserID,
			counter:    state.Counter,
			status:     state.Status,
			assertions: state.Assertions,
		}
	}

	w.mu.Lock()
	w.credentials = restored
	w.mu.Unlock()
	return nil
}

// Stats returns the aggregated credential counters.
func (w *AssertionCounterWindow) Stats() CounterStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := CounterStats{Credentials: len(w.credentials)}
	for _, record := range w.credentials {
		switch record.status {
		case CredentialActive:
			stats.Active++
		case CredentialCloned:
			stats.Cloned++
		case CredentialRevoked:
			stats.Revoked++
		}
		stats.Assertions += record.assertions
	}
	return stats
}

func (w *AssertionCounterWindow) snapshotStatesLocked() []CounterState {
	states := make([]CounterState, 0, len(w.credentials))
	for id, record := range w.credentials {
		states = append(states, stateFor(id, record))
	}
	sort.Slice(states, func(i, j int) bool {
		return states[i].CredentialID < states[j].CredentialID
	})
	return states
}

func stateFor(credentialID string, record *credentialRecord) CounterState {
	return CounterState{
		CredentialID: credentialID,
		UserID:       record.userID,
		Counter:      record.counter,
		Status:       record.status,
		Assertions:   record.assertions,
	}
}
