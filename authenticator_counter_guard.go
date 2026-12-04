package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported by the authenticator counter guard.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrCredentialExists      = errors.New("credential already registered")
	ErrCredentialNotFound    = errors.New("credential not found")
	ErrCredentialRetired     = errors.New("credential retired")
	ErrCredentialQuarantined = errors.New("credential quarantined")
	ErrRPIDMismatch          = errors.New("relying party mismatch")
	ErrUserMismatch          = errors.New("user mismatch")
	ErrCounterRegression     = errors.New("signature counter regression")
	ErrCounterUnsupported    = errors.New("signature counter not supported")
	ErrUserCredentialLimit   = errors.New("user credential limit reached")
	ErrBadSnapshot           = errors.New("malformed guard snapshot")
)

// Credential status values.
const (
	CredentialActive      = "active"
	CredentialQuarantined = "quarantined"
	CredentialRetired     = "retired"
)

const (
	snapshotVersion  = 1
	regressionReason = "signature counter regression detected"
)

// GuardConfig carries the per-user registration limit.
type GuardConfig struct {
	MaxCredentialsPerUser int
}

// Registration is one authenticator enrollment.
type Registration struct {
	CredentialID   string
	UserID         string
	RPID           string
	Counter        uint32
	CounterCapable bool
}

// CredentialRecord is the stored credential state.
type CredentialRecord struct {
	CredentialID     string
	UserID           string
	RPID             string
	Counter          uint32
	CounterCapable   bool
	Status           string
	RegisteredAt     time.Time
	QuarantinedAt    time.Time
	RetiredAt        time.Time
	QuarantineReason string
}

// Assertion is one authentication attempt.
type Assertion struct {
	CredentialID string
	UserID       string
	RPID         string
	Counter      uint32
}

// AssertionVerdict is the outcome of one authentication attempt.
type AssertionVerdict struct {
	CredentialID string
	Accepted     bool
	Counter      uint32
	Status       string
}

// snapshotDocument is the serialized whole-guard state.
type snapshotDocument struct {
	Version     int                `json:"version"`
	Now         time.Time          `json:"now"`
	Credentials []CredentialRecord `json:"credentials"`
}

// AuthenticatorCounterGuard tracks enrolled authenticators and quarantines
// credentials whose signature counter moves backwards.
type AuthenticatorCounterGuard struct {
	cfg GuardConfig
	now time.Time

	mu    sync.Mutex
	creds map[string]*CredentialRecord
}

// NewAuthenticatorCounterGuard builds an empty guard with the given limits.
func NewAuthenticatorCounterGuard(cfg GuardConfig) *AuthenticatorCounterGuard {
	return &AuthenticatorCounterGuard{
		cfg:   cfg,
		now:   time.Now().UTC(),
		creds: make(map[string]*CredentialRecord),
	}
}

// Config returns the limits the guard was built with.
func (g *AuthenticatorCounterGuard) Config() GuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for recorded timestamps.
func (g *AuthenticatorCounterGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func verdictFor(rec *CredentialRecord, accepted bool, counter uint32) AssertionVerdict {
	return AssertionVerdict{
		CredentialID: rec.CredentialID,
		Accepted:     accepted,
		Counter:      counter,
		Status:       rec.Status,
	}
}

// quarantineLocked moves an active credential into quarantine. The caller
// must hold g.mu.
func (g *AuthenticatorCounterGuard) quarantineLocked(rec *CredentialRecord, reason string) {
	rec.Status = CredentialQuarantined
	rec.QuarantineReason = reason
	rec.QuarantinedAt = g.now
}

// Register enrolls one credential.
func (g *AuthenticatorCounterGuard) Register(reg Registration) (CredentialRecord, error) {
	if isBlank(reg.CredentialID) || isBlank(reg.UserID) || isBlank(reg.RPID) {
		return CredentialRecord{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// Identity is unique for the whole module, including quarantined and
	// retired credentials.
	if _, exists := g.creds[reg.CredentialID]; exists {
		return CredentialRecord{}, ErrCredentialExists
	}

	// An authenticator that declared no counter support must enroll at zero.
	if !reg.CounterCapable && reg.Counter != 0 {
		return CredentialRecord{}, ErrCounterUnsupported
	}

	// The budget counts every credential that is not retired, so quarantined
	// credentials still occupy a slot and no existing credential is evicted.
	if limit := g.cfg.MaxCredentialsPerUser; limit > 0 {
		activeOrQuarantined := 0
		for _, rec := range g.creds {
			if rec.UserID == reg.UserID && rec.Status != CredentialRetired {
				activeOrQuarantined++
			}
		}
		if activeOrQuarantined >= limit {
			return CredentialRecord{}, ErrUserCredentialLimit
		}
	}

	rec := &CredentialRecord{
		CredentialID:   reg.CredentialID,
		UserID:         reg.UserID,
		RPID:           reg.RPID,
		Counter:        reg.Counter,
		CounterCapable: reg.CounterCapable,
		Status:         CredentialActive,
		RegisteredAt:   g.now,
	}
	g.creds[rec.CredentialID] = rec
	return *rec, nil
}

// Authenticate checks one assertion against the stored counter. The counter
// comparison and the quarantine transition happen atomically under the
// guard lock, so concurrent equal-counter assertions cannot both win.
func (g *AuthenticatorCounterGuard) Authenticate(ev Assertion) (AssertionVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.creds[ev.CredentialID]
	if !ok {
		return AssertionVerdict{CredentialID: ev.CredentialID, Counter: ev.Counter}, ErrCredentialNotFound
	}

	// Fixed verdict order: lifecycle state first, then identity binding.
	switch rec.Status {
	case CredentialRetired:
		return verdictFor(rec, false, ev.Counter), ErrCredentialRetired
	case CredentialQuarantined:
		return verdictFor(rec, false, ev.Counter), ErrCredentialQuarantined
	}

	if rec.UserID != ev.UserID {
		return verdictFor(rec, false, ev.Counter), ErrUserMismatch
	}
	if rec.RPID != ev.RPID {
		return verdictFor(rec, false, ev.Counter), ErrRPIDMismatch
	}

	// Counter-less authenticators only ever report zero; a non-zero report
	// is rejected without touching the stored state.
	if !rec.CounterCapable {
		if ev.Counter != 0 {
			return verdictFor(rec, false, ev.Counter), ErrCounterUnsupported
		}
		return verdictFor(rec, true, rec.Counter), nil
	}

	// Counter-capable authenticators have an initial zero window: while no
	// non-zero counter has been stored yet, zero reports are treated as the
	// counter not yet being effective and pass with the counter kept at zero.
	if ev.Counter == 0 && rec.Counter == 0 {
		return verdictFor(rec, true, rec.Counter), nil
	}

	// Normal monotonic advance: the new counter must be strictly greater.
	if ev.Counter > rec.Counter {
		rec.Counter = ev.Counter
		return verdictFor(rec, true, rec.Counter), nil
	}

	// Equal or smaller counter is a replay/regression. Quarantine immediately
	// and atomically; the regressing value is never written.
	g.quarantineLocked(rec, regressionReason)
	return verdictFor(rec, false, ev.Counter), ErrCounterRegression
}

// Lookup returns a copy of one credential record.
func (g *AuthenticatorCounterGuard) Lookup(credentialID string) (CredentialRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.creds[credentialID]
	if !ok {
		return CredentialRecord{}, false
	}
	return *rec, true
}

// Quarantine moves an active credential into quarantine.
func (g *AuthenticatorCounterGuard) Quarantine(credentialID, reason string) (bool, error) {
	if isBlank(reason) {
		return false, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.creds[credentialID]
	if !ok {
		return false, ErrCredentialNotFound
	}
	if rec.Status != CredentialActive {
		// Already quarantined or retired: no transition.
		return false, nil
	}

	g.quarantineLocked(rec, reason)
	return true, nil
}

// Retire permanently retires one credential.
func (g *AuthenticatorCounterGuard) Retire(credentialID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.creds[credentialID]
	if !ok || rec.Status == CredentialRetired {
		return false
	}

	rec.Status = CredentialRetired
	rec.RetiredAt = g.now
	return true
}

// CredentialCount returns the total number of stored credentials.
func (g *AuthenticatorCounterGuard) CredentialCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.creds)
}

// ActiveCount returns the active credentials of one user.
func (g *AuthenticatorCounterGuard) ActiveCount(userID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	count := 0
	for _, rec := range g.creds {
		if rec.UserID == userID && rec.Status == CredentialActive {
			count++
		}
	}
	return count
}

// QuarantinedCount returns the number of quarantined credentials.
func (g *AuthenticatorCounterGuard) QuarantinedCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	count := 0
	for _, rec := range g.creds {
		if rec.Status == CredentialQuarantined {
			count++
		}
	}
	return count
}

// Snapshot exports every credential record together with the guard clock.
func (g *AuthenticatorCounterGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.creds))
	for id := range g.creds {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	doc := snapshotDocument{
		Version:     snapshotVersion,
		Now:         g.now,
		Credentials: make([]CredentialRecord, 0, len(ids)),
	}
	for _, id := range ids {
		doc.Credentials = append(doc.Credentials, *g.creds[id])
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. Any malformed or
// unsupported payload is rejected with ErrBadSnapshot and leaves the
// current state untouched.
func (g *AuthenticatorCounterGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	next := make(map[string]*CredentialRecord, len(doc.Credentials))
	for i := range doc.Credentials {
		rec := doc.Credentials[i]
		if isBlank(rec.CredentialID) || isBlank(rec.UserID) || isBlank(rec.RPID) {
			return ErrBadSnapshot
		}
		switch rec.Status {
		case CredentialActive, CredentialQuarantined, CredentialRetired:
		default:
			return ErrBadSnapshot
		}
		if _, duplicate := next[rec.CredentialID]; duplicate {
			return ErrBadSnapshot
		}
		record := rec
		next[rec.CredentialID] = &record
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.creds = next
	g.now = doc.Now
	return nil
}
