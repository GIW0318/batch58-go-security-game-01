package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Sentinel errors reported by the passphrase guard.
var (
	ErrInvalidPolicy     = errors.New("invalid passphrase policy")
	ErrInvalidRequest    = errors.New("invalid change request")
	ErrPolicyViolation   = errors.New("passphrase violates policy")
	ErrPassphraseReused  = errors.New("passphrase was used recently")
	ErrRequestConflict   = errors.New("request id reused with different payload")
	ErrUnknownSubject    = errors.New("unknown subject")
	ErrSubjectLocked     = errors.New("subject is locked")
	ErrPassphraseExpired = errors.New("passphrase has expired")
	ErrConcurrentChange  = errors.New("expected generation does not match")
	ErrBadSnapshot       = errors.New("malformed guard snapshot")
)

// GuardConfig carries the hard limits of the guard.
type GuardConfig struct {
	MaxHistoryDepth int
	MaxAttempts     int
}

// Policy is one passphrase policy layer.
type Policy struct {
	MinLength     int
	RequireDigit  bool
	RequireUpper  bool
	RequireLower  bool
	RequireSymbol bool
	HistoryDepth  int
	MaxAge        time.Duration
}

// ChangeRequest asks for one passphrase change.
type ChangeRequest struct {
	Tenant             string
	Subject            string
	RequestID          string
	NewPassphrase      string
	ExpectedGeneration int
}

// ChangeResult is the settled outcome of one accepted change.
type ChangeResult struct {
	Tenant              string
	Subject             string
	Generation          int
	ChangedAt           time.Time
	ExpiresAt           time.Time
	InvalidatedSessions int
}

// VerifyResult reports one passphrase verification.
type VerifyResult struct {
	OK                bool
	Generation        int
	RemainingAttempts int
	Locked            bool
	Expired           bool
}

type subjectKey struct {
	tenant  string
	subject string
}

type requestKey struct {
	tenant    string
	requestID string
}

type subjectState struct {
	passphraseDigest string
	history          []string
	generation       int
	expiresAt        time.Time
	failures         int
	locked           bool
	sessions         map[string]struct{}
}

type requestReceipt struct {
	subject    string
	passDigest string
	result     ChangeResult
}

// PassphraseHistoryGuard owns subjects, policy layers and request receipts.
type PassphraseHistoryGuard struct {
	cfg GuardConfig
	now time.Time
	mu  sync.Mutex

	global         Policy
	tenantPolicies map[string]Policy
	subjects       map[subjectKey]*subjectState
	receipts       map[requestKey]requestReceipt
}

// NewPassphraseHistoryGuard builds an empty guard with the given limits.
func NewPassphraseHistoryGuard(cfg GuardConfig) *PassphraseHistoryGuard {
	if cfg.MaxHistoryDepth <= 0 {
		cfg.MaxHistoryDepth = 12
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	return &PassphraseHistoryGuard{
		cfg:            cfg,
		now:            time.Now(),
		tenantPolicies: make(map[string]Policy),
		subjects:       make(map[subjectKey]*subjectState),
		receipts:       make(map[requestKey]requestReceipt),
	}
}

// Config returns the limits the guard was built with.
func (g *PassphraseHistoryGuard) Config() GuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry and history decisions.
func (g *PassphraseHistoryGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// SetGlobalPolicy replaces the global policy layer.
func (g *PassphraseHistoryGuard) SetGlobalPolicy(p Policy) error {
	if err := validatePolicy(p); err != nil {
		return err
	}
	g.mu.Lock()
	g.global = p
	g.mu.Unlock()
	return nil
}

// SetTenantPolicy replaces one tenant policy layer.
func (g *PassphraseHistoryGuard) SetTenantPolicy(tenant string, p Policy) error {
	if tenant == "" {
		return ErrInvalidPolicy
	}
	if err := validatePolicy(p); err != nil {
		return err
	}
	g.mu.Lock()
	g.tenantPolicies[tenant] = p
	g.mu.Unlock()
	return nil
}

// EffectivePolicy merges global and tenant layers, always taking the stricter value.
func (g *PassphraseHistoryGuard) EffectivePolicy(tenant string) (Policy, error) {
	if tenant == "" {
		return Policy{}, ErrInvalidPolicy
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.effectivePolicyLocked(tenant), nil
}

func (g *PassphraseHistoryGuard) effectivePolicyLocked(tenant string) Policy {
	global := g.global
	tenantPolicy, hasTenantPolicy := g.tenantPolicies[tenant]
	if !hasTenantPolicy {
		tenantPolicy = Policy{}
	}

	effective := Policy{
		MinLength:     maxInt(global.MinLength, tenantPolicy.MinLength),
		RequireDigit:  global.RequireDigit || tenantPolicy.RequireDigit,
		RequireUpper:  global.RequireUpper || tenantPolicy.RequireUpper,
		RequireLower:  global.RequireLower || tenantPolicy.RequireLower,
		RequireSymbol: global.RequireSymbol || tenantPolicy.RequireSymbol,
		HistoryDepth:  maxInt(global.HistoryDepth, tenantPolicy.HistoryDepth),
		MaxAge:        stricterMaxAge(global.MaxAge, tenantPolicy.MaxAge),
	}
	if effective.HistoryDepth > g.cfg.MaxHistoryDepth {
		effective.HistoryDepth = g.cfg.MaxHistoryDepth
	}
	return effective
}

// Change validates one passphrase change and commits it atomically.
func (g *PassphraseHistoryGuard) Change(req ChangeRequest) (ChangeResult, error) {
	if req.Tenant == "" || req.Subject == "" || req.RequestID == "" || req.NewPassphrase == "" {
		return ChangeResult{}, ErrInvalidRequest
	}

	newDigest := digestPassphrase(req.NewPassphrase)

	g.mu.Lock()
	defer g.mu.Unlock()

	receiptKey := requestKey{tenant: req.Tenant, requestID: req.RequestID}
	if prior, ok := g.receipts[receiptKey]; ok {
		if prior.subject != req.Subject || prior.passDigest != newDigest {
			return ChangeResult{}, ErrRequestConflict
		}
		return prior.result, nil
	}

	policy := g.effectivePolicyLocked(req.Tenant)
	if !passphraseSatisfies(req.NewPassphrase, policy) {
		return ChangeResult{}, ErrPolicyViolation
	}

	key := subjectKey{tenant: req.Tenant, subject: req.Subject}
	state, exists := g.subjects[key]
	expected := 0
	if exists {
		expected = state.generation
	}
	if req.ExpectedGeneration != expected {
		return ChangeResult{}, ErrConcurrentChange
	}

	if exists {
		if sameDigest(state.passphraseDigest, newDigest) {
			return ChangeResult{}, ErrPassphraseReused
		}
		for i := 0; i < policy.HistoryDepth && i < len(state.history); i++ {
			if sameDigest(state.history[i], newDigest) {
				return ChangeResult{}, ErrPassphraseReused
			}
		}
	}

	changedAt := g.now
	expiresAt := time.Time{}
	if policy.MaxAge > 0 {
		expiresAt = changedAt.Add(policy.MaxAge)
	}

	invalidated := 0
	if exists {
		invalidated = len(state.sessions)
		state.history = append([]string{state.passphraseDigest}, state.history...)
		if len(state.history) > policy.HistoryDepth {
			state.history = state.history[:policy.HistoryDepth]
		}
		state.passphraseDigest = newDigest
		state.generation++
		state.expiresAt = expiresAt
		state.failures = 0
		state.locked = false
		state.sessions = make(map[string]struct{})
	} else {
		state = &subjectState{
			passphraseDigest: newDigest,
			generation:       1,
			expiresAt:        expiresAt,
			sessions:         make(map[string]struct{}),
		}
		g.subjects[key] = state
	}

	result := ChangeResult{
		Tenant:              req.Tenant,
		Subject:             req.Subject,
		Generation:          state.generation,
		ChangedAt:           changedAt,
		ExpiresAt:           expiresAt,
		InvalidatedSessions: invalidated,
	}
	g.receipts[receiptKey] = requestReceipt{
		subject:    req.Subject,
		passDigest: newDigest,
		result:     result,
	}
	return result, nil
}

// Verify checks one passphrase and advances the attempt budget.
func (g *PassphraseHistoryGuard) Verify(tenant, subject, passphrase string) (VerifyResult, error) {
	if tenant == "" || subject == "" || passphrase == "" {
		return VerifyResult{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.subjects[subjectKey{tenant: tenant, subject: subject}]
	if !ok {
		return VerifyResult{}, ErrUnknownSubject
	}
	if state.locked {
		return VerifyResult{Generation: state.generation, RemainingAttempts: 0, Locked: true}, ErrSubjectLocked
	}
	if !state.expiresAt.IsZero() && !g.now.Before(state.expiresAt) {
		return VerifyResult{
			Generation:        state.generation,
			RemainingAttempts: maxInt(0, g.cfg.MaxAttempts-state.failures),
			Expired:           true,
		}, ErrPassphraseExpired
	}

	digest := digestPassphrase(passphrase)
	if sameDigest(state.passphraseDigest, digest) {
		state.failures = 0
		return VerifyResult{
			OK:                true,
			Generation:        state.generation,
			RemainingAttempts: g.cfg.MaxAttempts,
		}, nil
	}

	state.failures++
	if state.failures >= g.cfg.MaxAttempts {
		state.locked = true
		return VerifyResult{Generation: state.generation, RemainingAttempts: 0, Locked: true}, ErrSubjectLocked
	}
	return VerifyResult{
		Generation:        state.generation,
		RemainingAttempts: maxInt(0, g.cfg.MaxAttempts-state.failures),
	}, nil
}

// Generation returns the current credential generation of one subject.
func (g *PassphraseHistoryGuard) Generation(tenant, subject string) (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.subjects[subjectKey{tenant: tenant, subject: subject}]
	if !ok {
		return 0, false
	}
	return state.generation, true
}

// Locked reports whether one subject is locked by failed attempts.
func (g *PassphraseHistoryGuard) Locked(tenant, subject string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.subjects[subjectKey{tenant: tenant, subject: subject}]
	return ok && state.locked
}

// Unlock clears the lock and the attempt counter of one subject.
func (g *PassphraseHistoryGuard) Unlock(tenant, subject string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.subjects[subjectKey{tenant: tenant, subject: subject}]
	if !ok {
		return ErrUnknownSubject
	}
	state.failures = 0
	state.locked = false
	return nil
}

// BindSession records one session that a later change must invalidate.
func (g *PassphraseHistoryGuard) BindSession(tenant, subject, sessionID string) error {
	if tenant == "" || subject == "" || sessionID == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.subjects[subjectKey{tenant: tenant, subject: subject}]
	if !ok {
		return ErrUnknownSubject
	}
	if state.sessions == nil {
		state.sessions = make(map[string]struct{})
	}
	state.sessions[sessionID] = struct{}{}
	return nil
}

// SessionCount returns how many sessions are bound to one subject.
func (g *PassphraseHistoryGuard) SessionCount(tenant, subject string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.subjects[subjectKey{tenant: tenant, subject: subject}]
	if !ok {
		return 0
	}
	return len(state.sessions)
}

const snapshotVersion = 1

type guardSnapshot struct {
	Version        int                      `json:"version"`
	GlobalPolicy   Policy                   `json:"global_policy"`
	TenantPolicies map[string]Policy        `json:"tenant_policies"`
	Subjects       []subjectSnapshot        `json:"subjects"`
	Receipts       []requestReceiptSnapshot `json:"receipts"`
}

type subjectSnapshot struct {
	Tenant           string    `json:"tenant"`
	Subject          string    `json:"subject"`
	PassphraseDigest string    `json:"passphrase_digest"`
	History          []string  `json:"history"`
	Generation       int       `json:"generation"`
	ExpiresAt        time.Time `json:"expires_at"`
	Failures         int       `json:"failures"`
	Locked           bool      `json:"locked"`
	Sessions         []string  `json:"sessions"`
}

type requestReceiptSnapshot struct {
	Tenant     string       `json:"tenant"`
	RequestID  string       `json:"request_id"`
	Subject    string       `json:"subject"`
	PassDigest string       `json:"passphrase_digest"`
	Result     ChangeResult `json:"result"`
}

// Snapshot exports policies, subjects and request receipts.
func (g *PassphraseHistoryGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := guardSnapshot{
		Version:        snapshotVersion,
		GlobalPolicy:   g.global,
		TenantPolicies: make(map[string]Policy, len(g.tenantPolicies)),
		Subjects:       make([]subjectSnapshot, 0, len(g.subjects)),
		Receipts:       make([]requestReceiptSnapshot, 0, len(g.receipts)),
	}
	for tenant, policy := range g.tenantPolicies {
		snapshot.TenantPolicies[tenant] = policy
	}
	for key, state := range g.subjects {
		sessions := make([]string, 0, len(state.sessions))
		for sessionID := range state.sessions {
			sessions = append(sessions, sessionID)
		}
		snapshot.Subjects = append(snapshot.Subjects, subjectSnapshot{
			Tenant:           key.tenant,
			Subject:          key.subject,
			PassphraseDigest: state.passphraseDigest,
			History:          append([]string(nil), state.history...),
			Generation:       state.generation,
			ExpiresAt:        state.expiresAt,
			Failures:         state.failures,
			Locked:           state.locked,
			Sessions:         sessions,
		})
	}
	for key, receipt := range g.receipts {
		snapshot.Receipts = append(snapshot.Receipts, requestReceiptSnapshot{
			Tenant:     key.tenant,
			RequestID:  key.requestID,
			Subject:    receipt.subject,
			PassDigest: receipt.passDigest,
			Result:     receipt.result,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole guard state from a snapshot.
func (g *PassphraseHistoryGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validatePolicy(snapshot.GlobalPolicy); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.TenantPolicies == nil {
		return ErrBadSnapshot
	}
	for tenant, policy := range snapshot.TenantPolicies {
		if tenant == "" || validatePolicy(policy) != nil {
			return ErrBadSnapshot
		}
	}

	restoredSubjects := make(map[subjectKey]*subjectState, len(snapshot.Subjects))
	for _, saved := range snapshot.Subjects {
		if saved.Tenant == "" || saved.Subject == "" || !validDigest(saved.PassphraseDigest) {
			return ErrBadSnapshot
		}
		key := subjectKey{tenant: saved.Tenant, subject: saved.Subject}
		if _, duplicate := restoredSubjects[key]; duplicate {
			return ErrBadSnapshot
		}
		if saved.Generation < 1 || saved.Failures < 0 || saved.Failures > g.cfg.MaxAttempts {
			return ErrBadSnapshot
		}
		if len(saved.History) > g.cfg.MaxHistoryDepth {
			return ErrBadSnapshot
		}
		history := make([]string, 0, len(saved.History))
		for _, entry := range saved.History {
			if !validDigest(entry) || sameDigest(entry, saved.PassphraseDigest) {
				return ErrBadSnapshot
			}
			history = append(history, entry)
		}
		sessions := make(map[string]struct{}, len(saved.Sessions))
		for _, sessionID := range saved.Sessions {
			if sessionID == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := sessions[sessionID]; duplicate {
				return ErrBadSnapshot
			}
			sessions[sessionID] = struct{}{}
		}
		restoredSubjects[key] = &subjectState{
			passphraseDigest: saved.PassphraseDigest,
			history:          history,
			generation:       saved.Generation,
			expiresAt:        saved.ExpiresAt,
			failures:         saved.Failures,
			locked:           saved.Locked,
			sessions:         sessions,
		}
	}

	restoredReceipts := make(map[requestKey]requestReceipt, len(snapshot.Receipts))
	for _, saved := range snapshot.Receipts {
		if saved.Tenant == "" || saved.RequestID == "" || saved.Subject == "" || !validDigest(saved.PassDigest) {
			return ErrBadSnapshot
		}
		state, ok := restoredSubjects[subjectKey{tenant: saved.Tenant, subject: saved.Subject}]
		if !ok || saved.Result.Generation > state.generation || saved.Result.InvalidatedSessions < 0 {
			return ErrBadSnapshot
		}
		if saved.Result.Tenant != "" && saved.Result.Tenant != saved.Tenant {
			return ErrBadSnapshot
		}
		if saved.Result.Subject != "" && saved.Result.Subject != saved.Subject {
			return ErrBadSnapshot
		}
		key := requestKey{tenant: saved.Tenant, requestID: saved.RequestID}
		if _, duplicate := restoredReceipts[key]; duplicate {
			return ErrBadSnapshot
		}
		result := saved.Result
		result.Tenant = saved.Tenant
		result.Subject = saved.Subject
		restoredReceipts[key] = requestReceipt{
			subject:    saved.Subject,
			passDigest: saved.PassDigest,
			result:     result,
		}
	}

	restoredPolicies := make(map[string]Policy, len(snapshot.TenantPolicies))
	for tenant, policy := range snapshot.TenantPolicies {
		restoredPolicies[tenant] = policy
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.global = snapshot.GlobalPolicy
	g.tenantPolicies = restoredPolicies
	g.subjects = restoredSubjects
	g.receipts = restoredReceipts
	return nil
}

func validatePolicy(p Policy) error {
	if p.MinLength < 0 || p.HistoryDepth < 0 || p.MaxAge < 0 {
		return ErrInvalidPolicy
	}
	return nil
}

func passphraseSatisfies(passphrase string, policy Policy) bool {
	if utf8.RuneCountInString(passphrase) < policy.MinLength {
		return false
	}
	hasDigit, hasUpper, hasLower, hasSymbol := false, false, false, false
	for _, r := range passphrase {
		switch {
		case unicode.IsDigit(r):
			hasDigit = true
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			hasSymbol = true
		}
	}
	if policy.RequireDigit && !hasDigit {
		return false
	}
	if policy.RequireUpper && !hasUpper {
		return false
	}
	if policy.RequireLower && !hasLower {
		return false
	}
	if policy.RequireSymbol && !hasSymbol {
		return false
	}
	return true
}

func stricterMaxAge(a, b time.Duration) time.Duration {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func digestPassphrase(passphrase string) string {
	sum := sha256.Sum256([]byte(passphrase))
	return hex.EncodeToString(sum[:])
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func sameDigest(a, b string) bool {
	return bytes.Equal([]byte(a), []byte(b))
}
