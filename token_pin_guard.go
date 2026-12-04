package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
)

// Sentinel errors reported by the token PIN guard.
var (
	ErrInvalidToken  = errors.New("invalid token request")
	ErrTokenExists   = errors.New("token already enrolled")
	ErrTokenNotFound = errors.New("token not found")
	ErrInvalidSecret = errors.New("invalid secret")
	ErrPINMismatch   = errors.New("pin mismatch")
	ErrPUKMismatch   = errors.New("puk mismatch")
	ErrPINLocked     = errors.New("pin locked")
	ErrPUKLocked     = errors.New("puk locked")
	ErrTokenRetired  = errors.New("token retired")
	ErrRequestExists = errors.New("request already applied")
	ErrBadSnapshot   = errors.New("malformed token snapshot")
)

// Token status values.
const (
	TokenActive    = "active"
	TokenPINLocked = "pin_locked"
	TokenPUKLocked = "puk_locked"
	TokenRetired   = "retired"
)

// snapshotVersion is the version of the serialised snapshot envelope.
const snapshotVersion = 1

// PinPolicy carries the length bounds and attempt budgets.
type PinPolicy struct {
	MinSecretLength int
	MaxSecretLength int
	MaxPINAttempts  int
	MaxPUKAttempts  int
}

// VerifyResult is the outcome of one PIN verification attempt.
type VerifyResult struct {
	TokenID              string
	Status               string
	RemainingPINAttempts int
	LastVerifiedAt       time.Time
}

// TokenRecord is the stored token state without plaintext secrets.
type TokenRecord struct {
	TokenID        string
	PINDigest      string
	PUKDigest      string
	Status         string
	PINFailures    int
	PUKFailures    int
	PINVersion     int
	EnrolledAt     time.Time
	LastVerifiedAt time.Time
	RetiredAt      time.Time
}

// GuardStats counts tokens by status.
type GuardStats struct {
	Active    int
	PINLocked int
	PUKLocked int
	Retired   int
}

// TokenPinGuard owns hardware token PIN and PUK state.
type TokenPinGuard struct {
	cfg      PinPolicy
	now      time.Time
	mu       sync.Mutex
	tokens   map[string]*TokenRecord
	requests map[string]struct{}
}

// NewTokenPinGuard builds an empty guard with the given policy.
func NewTokenPinGuard(cfg PinPolicy) *TokenPinGuard {
	return &TokenPinGuard{
		cfg:      cfg,
		tokens:   make(map[string]*TokenRecord),
		requests: make(map[string]struct{}),
	}
}

// Config returns the policy the guard was built with.
func (g *TokenPinGuard) Config() PinPolicy {
	return g.cfg
}

// SetNow moves the module clock used for record timestamps.
func (g *TokenPinGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// currentTimeLocked returns the injected clock, falling back to wall time.
// The caller must hold g.mu.
func (g *TokenPinGuard) currentTimeLocked() time.Time {
	if g.now.IsZero() {
		return time.Now().UTC()
	}
	return g.now
}

// secretDigest returns the one-way digest stored for a secret. Plaintext
// secrets are never kept in the record.
func secretDigest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// secretLengthAllowed reports whether a secret fits the configured bounds.
func (g *TokenPinGuard) secretLengthAllowed(secret string) bool {
	length := len(secret)
	return length >= g.cfg.MinSecretLength && length <= g.cfg.MaxSecretLength
}

// cloneRecord returns a value copy of the stored record.
func cloneRecord(token *TokenRecord) TokenRecord {
	return *token
}

// EnrollToken registers one token with its initial PIN and PUK.
func (g *TokenPinGuard) EnrollToken(tokenID, pin, puk string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if tokenID == "" {
		return ErrInvalidToken
	}
	if pin == "" || puk == "" || !g.secretLengthAllowed(pin) || !g.secretLengthAllowed(puk) {
		return ErrInvalidSecret
	}
	if _, exists := g.tokens[tokenID]; exists {
		return ErrTokenExists
	}

	g.tokens[tokenID] = &TokenRecord{
		TokenID:    tokenID,
		PINDigest:  secretDigest(pin),
		PUKDigest:  secretDigest(puk),
		Status:     TokenActive,
		PINVersion: 1,
		EnrolledAt: g.currentTimeLocked(),
	}
	return nil
}

// VerifyPIN checks one PIN attempt and updates the failure budget.
func (g *TokenPinGuard) VerifyPIN(tokenID, pin string) (VerifyResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	token, ok := g.tokens[tokenID]
	if !ok {
		return VerifyResult{TokenID: tokenID}, ErrTokenNotFound
	}

	// Fixed precedence: unknown token, retired, PUK lock, PIN lock, secret.
	switch token.Status {
	case TokenRetired:
		return VerifyResult{TokenID: tokenID, Status: token.Status}, ErrTokenRetired
	case TokenPUKLocked:
		return VerifyResult{TokenID: tokenID, Status: token.Status}, ErrPUKLocked
	case TokenPINLocked:
		return VerifyResult{TokenID: tokenID, Status: token.Status, RemainingPINAttempts: 0}, ErrPINLocked
	}

	if secretDigest(pin) != token.PINDigest {
		token.PINFailures++
		if token.PINFailures >= g.cfg.MaxPINAttempts {
			// Count update and lock transition happen in the same critical
			// section as the verdict, so no attempt can slip past the budget.
			token.Status = TokenPINLocked
			return VerifyResult{
				TokenID:              tokenID,
				Status:               TokenPINLocked,
				RemainingPINAttempts: 0,
			}, ErrPINLocked
		}
		remaining := g.cfg.MaxPINAttempts - token.PINFailures
		if remaining < 0 {
			remaining = 0
		}
		return VerifyResult{
			TokenID:              tokenID,
			Status:               TokenActive,
			RemainingPINAttempts: remaining,
		}, ErrPINMismatch
	}

	token.PINFailures = 0
	verifiedAt := g.currentTimeLocked()
	token.LastVerifiedAt = verifiedAt
	return VerifyResult{
		TokenID:              tokenID,
		Status:               TokenActive,
		RemainingPINAttempts: g.cfg.MaxPINAttempts,
		LastVerifiedAt:       verifiedAt,
	}, nil
}

// ChangePIN replaces the PIN after proving the old one.
func (g *TokenPinGuard) ChangePIN(tokenID, oldPIN, newPIN, requestID string) (TokenRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	token, ok := g.tokens[tokenID]
	if !ok {
		return TokenRecord{}, ErrTokenNotFound
	}
	// The request identifier is a one-shot idempotency key; a replay is
	// rejected before any state or credential check so it can never rewrite
	// the PIN a second time.
	if _, duplicate := g.requests[requestID]; duplicate {
		return cloneRecord(token), ErrRequestExists
	}
	if token.Status == TokenRetired {
		return cloneRecord(token), ErrTokenRetired
	}
	if token.Status == TokenPUKLocked {
		return cloneRecord(token), ErrPUKLocked
	}
	if token.Status == TokenPINLocked {
		return cloneRecord(token), ErrPINLocked
	}

	if secretDigest(oldPIN) != token.PINDigest {
		return cloneRecord(token), ErrPINMismatch
	}
	if newPIN == oldPIN || !g.secretLengthAllowed(newPIN) {
		return cloneRecord(token), ErrInvalidSecret
	}

	token.PINDigest = secretDigest(newPIN)
	token.PINVersion++
	token.PINFailures = 0
	g.requests[requestID] = struct{}{}
	return cloneRecord(token), nil
}

// UnblockWithPUK clears a PIN lock after proving the PUK and installs a new PIN.
func (g *TokenPinGuard) UnblockWithPUK(tokenID, puk, newPIN, requestID string) (TokenRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	token, ok := g.tokens[tokenID]
	if !ok {
		return TokenRecord{}, ErrTokenNotFound
	}
	if _, duplicate := g.requests[requestID]; duplicate {
		return cloneRecord(token), ErrRequestExists
	}
	if token.Status == TokenRetired {
		return cloneRecord(token), ErrTokenRetired
	}
	if token.Status == TokenPUKLocked {
		return cloneRecord(token), ErrPUKLocked
	}
	if token.Status != TokenPINLocked {
		// PUK unblock is only available while the PIN budget is exhausted.
		return cloneRecord(token), ErrPINLocked
	}

	if secretDigest(puk) != token.PUKDigest {
		token.PUKFailures++
		if token.PUKFailures >= g.cfg.MaxPUKAttempts {
			token.Status = TokenPUKLocked
			return cloneRecord(token), ErrPUKLocked
		}
		return cloneRecord(token), ErrPUKMismatch
	}
	if newPIN == "" || !g.secretLengthAllowed(newPIN) {
		return cloneRecord(token), ErrInvalidSecret
	}

	token.Status = TokenActive
	token.PINDigest = secretDigest(newPIN)
	token.PINFailures = 0
	token.PUKFailures = 0
	g.requests[requestID] = struct{}{}
	return cloneRecord(token), nil
}

// AdminReset clears every lock and installs a new PIN. It is available from
// the active, PIN-locked and PUK-locked states but never from retirement.
func (g *TokenPinGuard) AdminReset(tokenID, newPIN, requestID string) (TokenRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	token, ok := g.tokens[tokenID]
	if !ok {
		return TokenRecord{}, ErrTokenNotFound
	}
	if _, duplicate := g.requests[requestID]; duplicate {
		return cloneRecord(token), ErrRequestExists
	}
	if token.Status == TokenRetired {
		return cloneRecord(token), ErrTokenRetired
	}
	if newPIN == "" || !g.secretLengthAllowed(newPIN) {
		return cloneRecord(token), ErrInvalidSecret
	}

	token.Status = TokenActive
	token.PINDigest = secretDigest(newPIN)
	token.PINFailures = 0
	token.PUKFailures = 0
	g.requests[requestID] = struct{}{}
	return cloneRecord(token), nil
}

// RetireToken moves one token to its terminal retired state. Repeated
// retirement is a successful no-op.
func (g *TokenPinGuard) RetireToken(tokenID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	token, ok := g.tokens[tokenID]
	if !ok {
		return ErrTokenNotFound
	}
	if token.Status == TokenRetired {
		return nil
	}
	token.Status = TokenRetired
	token.RetiredAt = g.currentTimeLocked()
	return nil
}

// InspectToken returns the stored record for one token.
func (g *TokenPinGuard) InspectToken(tokenID string) (TokenRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	token, ok := g.tokens[tokenID]
	if !ok {
		return TokenRecord{}, ErrTokenNotFound
	}
	return cloneRecord(token), nil
}

// TokenCount returns the number of enrolled tokens, including retired ones.
func (g *TokenPinGuard) TokenCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.tokens)
}

// Stats counts tokens by status.
func (g *TokenPinGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	var stats GuardStats
	for _, token := range g.tokens {
		switch token.Status {
		case TokenActive:
			stats.Active++
		case TokenPINLocked:
			stats.PINLocked++
		case TokenPUKLocked:
			stats.PUKLocked++
		case TokenRetired:
			stats.Retired++
		}
	}
	return stats
}

// snapshotToken is the serialisable per-token state.
type snapshotToken struct {
	TokenID        string    `json:"token_id"`
	PINDigest      string    `json:"pin_digest"`
	PUKDigest      string    `json:"puk_digest"`
	Status         string    `json:"status"`
	PINFailures    int       `json:"pin_failures"`
	PUKFailures    int       `json:"puk_failures"`
	PINVersion     int       `json:"pin_version"`
	EnrolledAt     time.Time `json:"enrolled_at"`
	LastVerifiedAt time.Time `json:"last_verified_at"`
	RetiredAt      time.Time `json:"retired_at"`
}

// snapshotEnvelope is the versioned snapshot payload.
type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Tokens   []snapshotToken `json:"tokens"`
	Requests []string        `json:"requests"`
}

// Snapshot exports every token with digests, lock counters and consumed
// request identifiers.
func (g *TokenPinGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Tokens:   make([]snapshotToken, 0, len(g.tokens)),
		Requests: make([]string, 0, len(g.requests)),
	}
	for _, token := range g.tokens {
		envelope.Tokens = append(envelope.Tokens, snapshotToken{
			TokenID:        token.TokenID,
			PINDigest:      token.PINDigest,
			PUKDigest:      token.PUKDigest,
			Status:         token.Status,
			PINFailures:    token.PINFailures,
			PUKFailures:    token.PUKFailures,
			PINVersion:     token.PINVersion,
			EnrolledAt:     token.EnrolledAt,
			LastVerifiedAt: token.LastVerifiedAt,
			RetiredAt:      token.RetiredAt,
		})
	}
	for requestID := range g.requests {
		envelope.Requests = append(envelope.Requests, requestID)
	}

	sort.Slice(envelope.Tokens, func(i, j int) bool {
		return envelope.Tokens[i].TokenID < envelope.Tokens[j].TokenID
	})
	sort.Strings(envelope.Requests)

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode token snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. Decoding and
// validation complete before the live state is touched, so a corrupt payload
// leaves the current guard unchanged and reports ErrBadSnapshot.
func (g *TokenPinGuard) Restore(data []byte) error {
	envelope, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	tokens := make(map[string]*TokenRecord, len(envelope.Tokens))
	for _, item := range envelope.Tokens {
		record := TokenRecord{
			TokenID:        item.TokenID,
			PINDigest:      item.PINDigest,
			PUKDigest:      item.PUKDigest,
			Status:         item.Status,
			PINFailures:    item.PINFailures,
			PUKFailures:    item.PUKFailures,
			PINVersion:     item.PINVersion,
			EnrolledAt:     item.EnrolledAt,
			LastVerifiedAt: item.LastVerifiedAt,
			RetiredAt:      item.RetiredAt,
		}
		tokens[record.TokenID] = &record
	}
	requests := make(map[string]struct{}, len(envelope.Requests))
	for _, requestID := range envelope.Requests {
		requests[requestID] = struct{}{}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.tokens = tokens
	g.requests = requests
	return nil
}

// decodeSnapshot parses and validates a snapshot without touching live state.
func decodeSnapshot(data []byte) (snapshotEnvelope, error) {
	var envelope snapshotEnvelope
	if len(data) == 0 {
		return envelope, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&envelope); err != nil {
		return envelope, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return envelope, fmt.Errorf("%w: trailing payload", ErrBadSnapshot)
	}

	if envelope.Version != snapshotVersion {
		return envelope, fmt.Errorf("%w: unsupported version %d", ErrBadSnapshot, envelope.Version)
	}
	if envelope.Tokens == nil || envelope.Requests == nil {
		return envelope, fmt.Errorf("%w: missing collections", ErrBadSnapshot)
	}

	seenTokens := make(map[string]struct{}, len(envelope.Tokens))
	for index := range envelope.Tokens {
		item := &envelope.Tokens[index]
		if item.TokenID == "" || item.PINDigest == "" || item.PUKDigest == "" {
			return envelope, fmt.Errorf("%w: token missing identity or digest", ErrBadSnapshot)
		}
		switch item.Status {
		case TokenActive, TokenPINLocked, TokenPUKLocked, TokenRetired:
		default:
			return envelope, fmt.Errorf("%w: unknown status %q", ErrBadSnapshot, item.Status)
		}
		if item.PINFailures < 0 || item.PUKFailures < 0 || item.PINVersion < 1 {
			return envelope, fmt.Errorf("%w: invalid counters or version", ErrBadSnapshot)
		}
		if item.EnrolledAt.IsZero() {
			return envelope, fmt.Errorf("%w: missing enrollment time", ErrBadSnapshot)
		}
		if item.Status == TokenRetired && item.RetiredAt.IsZero() {
			return envelope, fmt.Errorf("%w: retired token missing retirement time", ErrBadSnapshot)
		}
		if _, duplicate := seenTokens[item.TokenID]; duplicate {
			return envelope, fmt.Errorf("%w: duplicate token %q", ErrBadSnapshot, item.TokenID)
		}
		seenTokens[item.TokenID] = struct{}{}
	}

	for _, requestID := range envelope.Requests {
		if requestID == "" {
			return envelope, fmt.Errorf("%w: empty request identifier", ErrBadSnapshot)
		}
	}

	return envelope, nil
}
