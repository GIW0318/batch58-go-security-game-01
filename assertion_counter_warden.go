package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the assertion counter warden.
var (
	ErrInvalidCredential   = errors.New("invalid credential registration")
	ErrCredentialExists    = errors.New("credential already registered")
	ErrCredentialLimit     = errors.New("credential limit reached")
	ErrUnknownCredential   = errors.New("credential not found")
	ErrCredentialSuspended = errors.New("credential suspended")
	ErrCounterRegression   = errors.New("signature counter regression")
	ErrCounterFloor        = errors.New("counter floor below stored value")
	ErrNotSuspended        = errors.New("credential is not suspended")
	ErrBadSnapshot         = errors.New("malformed counter snapshot")
)

// Credential status values.
const (
	CredentialActive    = "active"
	CredentialSuspended = "suspended"

	counterRegressionReason = "counter_regression"
	wardenSnapshotVersion   = 1
)

// WardenConfig carries the hard limits of the warden.
type WardenConfig struct {
	MaxCredentialsPerUser int
	MaxEvidence           int
}

// CredentialRecord is the stored state of one authenticator credential.
type CredentialRecord struct {
	CredentialID     string
	UserID           string
	CounterSupported bool
	LastCounter      uint32
	Status           string
	RegisteredAt     time.Time
	LastUsedAt       time.Time
	SuspendedAt      time.Time
	SuspendReason    string
}

// Assertion is one authentication assertion presented to the warden.
type Assertion struct {
	CredentialID string
	UserID       string
	Counter      uint32
}

// AssertionGrant is the session established by an accepted assertion.
type AssertionGrant struct {
	SessionID    string
	UserID       string
	CredentialID string
	Counter      uint32
	AcceptedAt   time.Time
}

// Evidence records one detected counter regression.
type Evidence struct {
	CredentialID string
	UserID       string
	Observed     uint32
	Expected     uint32
	At           time.Time
	Reason       string
}

// WardenStats is a read-only summary of the warden state.
type WardenStats struct {
	Credentials int
	Suspended   int
	Sessions    int
	Evidence    int
}

// AssertionCounterWarden owns credential counters and clone isolation.
type AssertionCounterWarden struct {
	cfg WardenConfig
	now time.Time

	mu          sync.Mutex
	credentials map[string]*CredentialRecord
	evidence    []Evidence
	nextSession uint64
}

// NewAssertionCounterWarden builds an empty warden with the given limits.
func NewAssertionCounterWarden(cfg WardenConfig) *AssertionCounterWarden {
	return &AssertionCounterWarden{
		cfg:         cfg,
		credentials: make(map[string]*CredentialRecord),
	}
}

// Config returns the limits the warden was built with.
func (w *AssertionCounterWarden) Config() WardenConfig {
	return w.cfg
}

// SetNow moves the module clock used for record timestamps.
func (w *AssertionCounterWarden) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

// Register adds one credential for a user.
func (w *AssertionCounterWarden) Register(credentialID, userID string, counterSupported bool, initialCounter uint32) error {
	if strings.TrimSpace(credentialID) == "" || strings.TrimSpace(userID) == "" {
		return ErrInvalidCredential
	}
	if !counterSupported && initialCounter != 0 {
		return ErrInvalidCredential
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.credentials[credentialID]; ok {
		return ErrCredentialExists
	}
	if w.cfg.MaxCredentialsPerUser <= 0 || w.userCredentialCountLocked(userID) >= w.cfg.MaxCredentialsPerUser {
		return ErrCredentialLimit
	}

	w.credentials[credentialID] = &CredentialRecord{
		CredentialID:     credentialID,
		UserID:           userID,
		CounterSupported: counterSupported,
		LastCounter:      initialCounter,
		Status:           CredentialActive,
		RegisteredAt:     w.now,
	}
	return nil
}

// Assert evaluates one assertion and establishes at most one session.
func (w *AssertionCounterWarden) Assert(assertion Assertion) (AssertionGrant, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	rec, ok := w.credentials[assertion.CredentialID]
	if !ok || rec.UserID != assertion.UserID {
		return AssertionGrant{}, ErrUnknownCredential
	}
	if rec.Status == CredentialSuspended {
		return AssertionGrant{}, ErrCredentialSuspended
	}

	if !rec.CounterSupported {
		return w.grantLocked(rec, 0), nil
	}

	if assertion.Counter <= rec.LastCounter {
		expected := rec.LastCounter
		rec.Status = CredentialSuspended
		rec.SuspendedAt = w.now
		rec.SuspendReason = counterRegressionReason
		w.appendEvidenceLocked(Evidence{
			CredentialID: rec.CredentialID,
			UserID:       rec.UserID,
			Observed:     assertion.Counter,
			Expected:     expected,
			At:           w.now,
			Reason:       counterRegressionReason,
		})
		return AssertionGrant{}, ErrCounterRegression
	}

	rec.LastCounter = assertion.Counter
	return w.grantLocked(rec, assertion.Counter), nil
}

// Lookup returns one credential record by identifier.
func (w *AssertionCounterWarden) Lookup(credentialID string) (CredentialRecord, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	rec, ok := w.credentials[credentialID]
	if !ok {
		return CredentialRecord{}, false
	}
	return *rec, true
}

// ListForUser returns every credential of one user in stable order.
func (w *AssertionCounterWarden) ListForUser(userID string) []CredentialRecord {
	w.mu.Lock()
	defer w.mu.Unlock()

	records := make([]CredentialRecord, 0)
	for _, rec := range w.credentials {
		if rec.UserID == userID {
			records = append(records, *rec)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].CredentialID < records[j].CredentialID
	})
	return records
}

// Suspend moves one credential to the suspended state.
func (w *AssertionCounterWarden) Suspend(credentialID, reason string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	rec, ok := w.credentials[credentialID]
	if !ok {
		return ErrUnknownCredential
	}
	if rec.Status == CredentialSuspended {
		return nil
	}

	rec.Status = CredentialSuspended
	rec.SuspendedAt = w.now
	rec.SuspendReason = reason
	return nil
}

// Reinstate returns one suspended credential to active with a counter floor.
func (w *AssertionCounterWarden) Reinstate(credentialID string, floor uint32) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	rec, ok := w.credentials[credentialID]
	if !ok {
		return ErrUnknownCredential
	}
	if rec.Status != CredentialSuspended {
		return ErrNotSuspended
	}
	if floor < rec.LastCounter {
		return ErrCounterFloor
	}

	rec.LastCounter = floor
	rec.Status = CredentialActive
	rec.SuspendedAt = time.Time{}
	rec.SuspendReason = ""
	return nil
}

// Evidence returns a copy of the retained regression evidence.
func (w *AssertionCounterWarden) Evidence() []Evidence {
	w.mu.Lock()
	defer w.mu.Unlock()

	evidence := make([]Evidence, len(w.evidence))
	copy(evidence, w.evidence)
	return evidence
}

// Stats returns the current counters of the warden.
func (w *AssertionCounterWarden) Stats() WardenStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := WardenStats{
		Credentials: len(w.credentials),
		Sessions:    int(w.nextSession),
		Evidence:    len(w.evidence),
	}
	for _, rec := range w.credentials {
		if rec.Status == CredentialSuspended {
			stats.Suspended++
		}
	}
	return stats
}

// Snapshot exports every credential, evidence record and session sequence.
func (w *AssertionCounterWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	credentials := make([]CredentialRecord, 0, len(w.credentials))
	for _, rec := range w.credentials {
		credentials = append(credentials, *rec)
	}
	sort.Slice(credentials, func(i, j int) bool {
		return credentials[i].CredentialID < credentials[j].CredentialID
	})
	evidence := make([]Evidence, len(w.evidence))
	copy(evidence, w.evidence)

	data, err := json.Marshal(wardenSnapshot{
		Version:     wardenSnapshotVersion,
		Credentials: credentials,
		Evidence:    evidence,
		NextSession: w.nextSession,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole warden state from a snapshot.
func (w *AssertionCounterWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot wardenSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	credentials := make(map[string]*CredentialRecord, len(snapshot.Credentials))
	for _, rec := range snapshot.Credentials {
		copied := rec
		credentials[copied.CredentialID] = &copied
	}
	evidence := make([]Evidence, len(snapshot.Evidence))
	copy(evidence, snapshot.Evidence)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.credentials = credentials
	w.evidence = evidence
	w.nextSession = snapshot.NextSession
	return nil
}

type wardenSnapshot struct {
	Version     int                `json:"version"`
	Credentials []CredentialRecord `json:"credentials"`
	Evidence    []Evidence         `json:"evidence"`
	NextSession uint64             `json:"next_session"`
}

func (w *AssertionCounterWarden) userCredentialCountLocked(userID string) int {
	count := 0
	for _, rec := range w.credentials {
		if rec.UserID == userID {
			count++
		}
	}
	return count
}

func (w *AssertionCounterWarden) grantLocked(rec *CredentialRecord, counter uint32) AssertionGrant {
	w.nextSession++
	sessionID := fmt.Sprintf("session-%d", w.nextSession)
	rec.LastUsedAt = w.now
	return AssertionGrant{
		SessionID:    sessionID,
		UserID:       rec.UserID,
		CredentialID: rec.CredentialID,
		Counter:      counter,
		AcceptedAt:   w.now,
	}
}

func (w *AssertionCounterWarden) appendEvidenceLocked(evidence Evidence) {
	if w.cfg.MaxEvidence <= 0 {
		return
	}
	w.evidence = append(w.evidence, evidence)
	if len(w.evidence) <= w.cfg.MaxEvidence {
		return
	}
	copy(w.evidence, w.evidence[len(w.evidence)-w.cfg.MaxEvidence:])
	w.evidence = w.evidence[:w.cfg.MaxEvidence]
}

func validateSnapshot(snapshot wardenSnapshot) error {
	if snapshot.Version != wardenSnapshotVersion {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snapshot.Credentials))
	for _, rec := range snapshot.Credentials {
		if strings.TrimSpace(rec.CredentialID) == "" || strings.TrimSpace(rec.UserID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := seen[rec.CredentialID]; ok {
			return ErrBadSnapshot
		}
		seen[rec.CredentialID] = struct{}{}
		if rec.Status != CredentialActive && rec.Status != CredentialSuspended {
			return ErrBadSnapshot
		}
	}
	return nil
}
