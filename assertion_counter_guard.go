package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the counter guard.
var (
	ErrInvalidConfig         = errors.New("invalid counter guard config")
	ErrInvalidCredential     = errors.New("invalid credential registration")
	ErrCredentialExists      = errors.New("credential already registered")
	ErrUnknownCredential     = errors.New("credential not found")
	ErrEpochMismatch         = errors.New("credential epoch mismatch")
	ErrCredentialRevoked     = errors.New("credential revoked")
	ErrCredentialQuarantined = errors.New("credential quarantined")
	ErrCounterRegression     = errors.New("signature counter did not increase")
	ErrCounterJump           = errors.New("signature counter jump too large")
	ErrBadSnapshot           = errors.New("malformed counter snapshot")
)

// Credential status values.
const (
	CredentialActive      = "active"
	CredentialQuarantined = "quarantined"
	CredentialRevoked     = "revoked"
)

// snapshotVersion is the snapshot schema understood by this build.
const snapshotVersion = 1

// CounterConfig carries the anomaly budget and the largest accepted jump.
type CounterConfig struct {
	AnomalyBudget  int
	MaxCounterJump uint32
}

// RegisterRequest registers one authenticator credential.
type RegisterRequest struct {
	CredentialID string
	UserID       string
	TenantID     string
	Counter      uint32
}

// CredentialState is the stored state of one credential.
type CredentialState struct {
	CredentialID string
	UserID       string
	TenantID     string
	Epoch        uint64
	LastCounter  uint32
	Status       string
	Anomalies    int
}

// Assertion is one signed assertion presented for verification.
type Assertion struct {
	CredentialID string
	Epoch        uint64
	Counter      uint32
}

// VerifyResult reports the accepted assertion.
type VerifyResult struct {
	CredentialID    string
	UserID          string
	TenantID        string
	Epoch           uint64
	PreviousCounter uint32
	Counter         uint32
}

// CounterStats is a read-only summary of the guard.
type CounterStats struct {
	Credentials int
	Active      int
	Quarantined int
	Revoked     int
	Assertions  int
}

// credentialRecord is the mutable per-credential state guarded by the mutex.
type credentialRecord struct {
	CredentialID string
	UserID       string
	TenantID     string
	Epoch        uint64
	LastCounter  uint32
	Status       string
	Anomalies    int
}

func (c *credentialRecord) state() CredentialState {
	return CredentialState{
		CredentialID: c.CredentialID,
		UserID:       c.UserID,
		TenantID:     c.TenantID,
		Epoch:        c.Epoch,
		LastCounter:  c.LastCounter,
		Status:       c.Status,
		Anomalies:    c.Anomalies,
	}
}

// recordAnomaly books one counter anomaly and isolates the credential once the
// anomaly budget is exhausted. The caller keeps returning the specific counter
// error (regression or jump) that triggered the anomaly.
func (c *credentialRecord) recordAnomaly(budget int) {
	c.Anomalies++
	if c.Anomalies >= budget {
		c.Status = CredentialQuarantined
	}
}

// AssertionCounterGuard checks signature counter monotonicity per credential.
type AssertionCounterGuard struct {
	cfg      CounterConfig
	mu       sync.Mutex
	creds    map[string]*credentialRecord
	accepted int
}

// NewAssertionCounterGuard validates the configuration and builds an empty guard.
func NewAssertionCounterGuard(cfg CounterConfig) (*AssertionCounterGuard, error) {
	if cfg.AnomalyBudget <= 0 || cfg.MaxCounterJump < 1 {
		return nil, ErrInvalidConfig
	}
	return &AssertionCounterGuard{
		cfg:   cfg,
		creds: make(map[string]*credentialRecord),
	}, nil
}

// Config returns the configuration the guard was built with.
func (g *AssertionCounterGuard) Config() CounterConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Register adds one credential at epoch one with the supplied counter baseline.
func (g *AssertionCounterGuard) Register(req RegisterRequest) (CredentialState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(req.CredentialID) || isBlank(req.UserID) || isBlank(req.TenantID) {
		return CredentialState{}, ErrInvalidCredential
	}
	if _, exists := g.creds[req.CredentialID]; exists {
		return CredentialState{}, ErrCredentialExists
	}

	record := &credentialRecord{
		CredentialID: req.CredentialID,
		UserID:       req.UserID,
		TenantID:     req.TenantID,
		Epoch:        1,
		LastCounter:  req.Counter,
		Status:       CredentialActive,
	}
	g.creds[req.CredentialID] = record
	return record.state(), nil
}

// Verify checks one assertion and advances the counter on success.
//
// The gate checks and the counter advance run inside a single mutex hold, so
// concurrent assertions for the same credential are serialized and the
// check-and-advance transition is atomic.
func (g *AssertionCounterGuard) Verify(assertion Assertion) (VerifyResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[assertion.CredentialID]
	if !ok {
		return VerifyResult{}, ErrUnknownCredential
	}
	if assertion.Epoch != record.Epoch {
		return VerifyResult{}, ErrEpochMismatch
	}
	if record.Status == CredentialRevoked {
		return VerifyResult{}, ErrCredentialRevoked
	}
	if record.Status == CredentialQuarantined {
		return VerifyResult{}, ErrCredentialQuarantined
	}

	// A stored counter of zero means the authenticator has no usable signature
	// counter: every assertion is accepted and no anomaly is accumulated.
	if record.LastCounter == 0 {
		g.accepted++
		return VerifyResult{
			CredentialID:    record.CredentialID,
			UserID:          record.UserID,
			TenantID:        record.TenantID,
			Epoch:           record.Epoch,
			PreviousCounter: record.LastCounter,
			Counter:         assertion.Counter,
		}, nil
	}

	if assertion.Counter <= record.LastCounter {
		record.recordAnomaly(g.cfg.AnomalyBudget)
		return VerifyResult{}, ErrCounterRegression
	}

	jump := assertion.Counter - record.LastCounter
	if jump > g.cfg.MaxCounterJump {
		record.recordAnomaly(g.cfg.AnomalyBudget)
		return VerifyResult{}, ErrCounterJump
	}

	previous := record.LastCounter
	record.LastCounter = assertion.Counter
	g.accepted++
	return VerifyResult{
		CredentialID:    record.CredentialID,
		UserID:          record.UserID,
		TenantID:        record.TenantID,
		Epoch:           record.Epoch,
		PreviousCounter: previous,
		Counter:         assertion.Counter,
	}, nil
}

// ReRegister advances the credential epoch and replaces its counter baseline,
// returning it to active with a cleared anomaly budget.
func (g *AssertionCounterGuard) ReRegister(credentialID string, counter uint32) (CredentialState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[credentialID]
	if !ok {
		return CredentialState{}, ErrUnknownCredential
	}
	if record.Status == CredentialRevoked {
		return CredentialState{}, ErrCredentialRevoked
	}

	record.Epoch++
	record.LastCounter = counter
	record.Status = CredentialActive
	record.Anomalies = 0
	return record.state(), nil
}

// Revoke permanently disables one credential; repeated calls are idempotent.
func (g *AssertionCounterGuard) Revoke(credentialID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[credentialID]
	if !ok {
		return ErrUnknownCredential
	}
	record.Status = CredentialRevoked
	return nil
}

// ClearQuarantine returns a non-revoked credential to active, replaces its
// counter baseline and clears its accumulated anomalies without changing epoch.
func (g *AssertionCounterGuard) ClearQuarantine(credentialID string, counter uint32) (CredentialState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[credentialID]
	if !ok {
		return CredentialState{}, ErrUnknownCredential
	}
	if record.Status == CredentialRevoked {
		return CredentialState{}, ErrCredentialRevoked
	}

	record.Status = CredentialActive
	record.LastCounter = counter
	record.Anomalies = 0
	return record.state(), nil
}

// State returns one credential state.
func (g *AssertionCounterGuard) State(credentialID string) (CredentialState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[credentialID]
	if !ok {
		return CredentialState{}, false
	}
	return record.state(), true
}

// Epoch returns the current registration epoch of one credential.
func (g *AssertionCounterGuard) Epoch(credentialID string) (uint64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[credentialID]
	if !ok {
		return 0, false
	}
	return record.Epoch, true
}

// AnomalyCount returns how many counter anomalies one credential accumulated.
func (g *AssertionCounterGuard) AnomalyCount(credentialID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.creds[credentialID]
	if !ok {
		return 0
	}
	return record.Anomalies
}

// Stats returns the current counts of the guard.
func (g *AssertionCounterGuard) Stats() CounterStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := CounterStats{
		Credentials: len(g.creds),
		Assertions:  g.accepted,
	}
	for _, record := range g.creds {
		switch record.Status {
		case CredentialActive:
			stats.Active++
		case CredentialQuarantined:
			stats.Quarantined++
		case CredentialRevoked:
			stats.Revoked++
		}
	}
	return stats
}

// snapshotCredential is the persisted representation of one credential.
type snapshotCredential struct {
	CredentialID string `json:"credential_id"`
	UserID       string `json:"user_id"`
	TenantID     string `json:"tenant_id"`
	Epoch        uint64 `json:"epoch"`
	LastCounter  uint32 `json:"last_counter"`
	Status       string `json:"status"`
	Anomalies    int    `json:"anomalies"`
}

// snapshotData is the auditable state document exported by Snapshot.
type snapshotData struct {
	Version            int                  `json:"version"`
	Config             CounterConfig        `json:"config"`
	AcceptedAssertions int                  `json:"accepted_assertions"`
	Credentials        []snapshotCredential `json:"credentials"`
}

// Snapshot exports the configuration, every credential state and the total
// number of accepted assertions as a single JSON document.
func (g *AssertionCounterGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	credentials := make([]snapshotCredential, 0, len(g.creds))
	for _, record := range g.creds {
		credentials = append(credentials, snapshotCredential{
			CredentialID: record.CredentialID,
			UserID:       record.UserID,
			TenantID:     record.TenantID,
			Epoch:        record.Epoch,
			LastCounter:  record.LastCounter,
			Status:       record.Status,
			Anomalies:    record.Anomalies,
		})
	}
	sort.Slice(credentials, func(i, j int) bool {
		return credentials[i].CredentialID < credentials[j].CredentialID
	})

	snapshot := snapshotData{
		Version:            snapshotVersion,
		Config:             g.cfg,
		AcceptedAssertions: g.accepted,
		Credentials:        credentials,
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the guard state from a validated snapshot.
//
// The payload is fully decoded and validated before any live state is touched,
// so a corrupt snapshot returns ErrBadSnapshot and leaves the current guard
// state unchanged. The snapshot configuration is restored together with the
// credentials so verification conclusions stay consistent with the snapshot.
func (g *AssertionCounterGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: decode payload: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	records := make(map[string]*credentialRecord, len(snapshot.Credentials))
	for index := range snapshot.Credentials {
		item := snapshot.Credentials[index]
		records[item.CredentialID] = &credentialRecord{
			CredentialID: item.CredentialID,
			UserID:       item.UserID,
			TenantID:     item.TenantID,
			Epoch:        item.Epoch,
			LastCounter:  item.LastCounter,
			Status:       item.Status,
			Anomalies:    item.Anomalies,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snapshot.Config
	g.creds = records
	g.accepted = snapshot.AcceptedAssertions
	return nil
}

// validateSnapshot enforces the snapshot schema and the state-machine invariants
// that every exported document must satisfy.
func validateSnapshot(snapshot *snapshotData) error {
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}
	if snapshot.Config.AnomalyBudget <= 0 || snapshot.Config.MaxCounterJump < 1 {
		return fmt.Errorf("%w: snapshot configuration is invalid", ErrBadSnapshot)
	}
	if snapshot.AcceptedAssertions < 0 {
		return fmt.Errorf("%w: negative accepted assertion count", ErrBadSnapshot)
	}

	seen := make(map[string]struct{}, len(snapshot.Credentials))
	for index := range snapshot.Credentials {
		item := &snapshot.Credentials[index]
		if isBlank(item.CredentialID) || isBlank(item.UserID) || isBlank(item.TenantID) {
			return fmt.Errorf("%w: credential at index %d has empty identity", ErrBadSnapshot, index)
		}
		if item.Epoch == 0 {
			return fmt.Errorf("%w: credential %q has epoch zero", ErrBadSnapshot, item.CredentialID)
		}
		if item.Anomalies < 0 {
			return fmt.Errorf("%w: credential %q has negative anomaly count", ErrBadSnapshot, item.CredentialID)
		}
		switch item.Status {
		case CredentialActive, CredentialQuarantined, CredentialRevoked:
		default:
			return fmt.Errorf("%w: credential %q has unknown status %q", ErrBadSnapshot, item.CredentialID, item.Status)
		}
		if item.Status == CredentialQuarantined && item.Anomalies < snapshot.Config.AnomalyBudget {
			return fmt.Errorf("%w: quarantined credential %q has anomalies below the budget", ErrBadSnapshot, item.CredentialID)
		}
		if _, duplicate := seen[item.CredentialID]; duplicate {
			return fmt.Errorf("%w: duplicate credential %q", ErrBadSnapshot, item.CredentialID)
		}
		seen[item.CredentialID] = struct{}{}
	}
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
