package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	policy CounterPolicy
	mu     sync.Mutex
}

// NewAssertionCounterWindow builds an empty window with the given policy.
func NewAssertionCounterWindow(policy CounterPolicy) *AssertionCounterWindow {
	return &AssertionCounterWindow{policy: policy}
}

// Policy returns the policy the window was built with.
func (w *AssertionCounterWindow) Policy() CounterPolicy {
	return w.policy
}

// Register adds one credential and returns its initial state.
func (w *AssertionCounterWindow) Register(init CredentialInit) (CounterState, error) {
	return CounterState{}, errNotImplemented
}

// Assert validates one counter proof and advances the stored counter.
func (w *AssertionCounterWindow) Assert(a Assertion) (CounterState, error) {
	return CounterState{}, errNotImplemented
}

// Status returns the state of one credential.
func (w *AssertionCounterWindow) Status(credentialID string) (CounterState, bool) {
	return CounterState{}, false
}

// Revoke permanently disables one credential.
func (w *AssertionCounterWindow) Revoke(credentialID string) bool {
	return false
}

// CredentialCount returns the number of registered credentials.
func (w *AssertionCounterWindow) CredentialCount() int {
	return 0
}

// CloneCount returns the number of credentials marked as cloned.
func (w *AssertionCounterWindow) CloneCount() int {
	return 0
}

// SnapshotStates returns every credential state ordered by credential id.
func (w *AssertionCounterWindow) SnapshotStates() []CounterState {
	return nil
}

// Snapshot exports every credential state.
func (w *AssertionCounterWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window state from a snapshot.
func (w *AssertionCounterWindow) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the aggregated credential counters.
func (w *AssertionCounterWindow) Stats() CounterStats {
	return CounterStats{}
}
