package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg PinPolicy
	now time.Time
	mu  sync.Mutex
}

// NewTokenPinGuard builds an empty guard with the given policy.
func NewTokenPinGuard(cfg PinPolicy) *TokenPinGuard {
	return &TokenPinGuard{cfg: cfg}
}

// Config returns the policy the guard was built with.
func (g *TokenPinGuard) Config() PinPolicy {
	return g.cfg
}

// SetNow moves the module clock used for record timestamps.
func (g *TokenPinGuard) SetNow(now time.Time) {
	g.now = now
}

// EnrollToken registers one token with its initial PIN and PUK.
func (g *TokenPinGuard) EnrollToken(tokenID, pin, puk string) error {
	return errNotImplemented
}

// VerifyPIN checks one PIN attempt and updates the failure budget.
func (g *TokenPinGuard) VerifyPIN(tokenID, pin string) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// ChangePIN replaces the PIN after proving the old one.
func (g *TokenPinGuard) ChangePIN(tokenID, oldPIN, newPIN, requestID string) (TokenRecord, error) {
	return TokenRecord{}, errNotImplemented
}

// UnblockWithPUK clears a PIN lock with the PUK.
func (g *TokenPinGuard) UnblockWithPUK(tokenID, puk, newPIN, requestID string) (TokenRecord, error) {
	return TokenRecord{}, errNotImplemented
}

// AdminReset clears every lock and installs a new PIN.
func (g *TokenPinGuard) AdminReset(tokenID, newPIN, requestID string) (TokenRecord, error) {
	return TokenRecord{}, errNotImplemented
}

// RetireToken moves one token to its terminal retired state.
func (g *TokenPinGuard) RetireToken(tokenID string) error {
	return errNotImplemented
}

// InspectToken returns the stored record for one token.
func (g *TokenPinGuard) InspectToken(tokenID string) (TokenRecord, error) {
	return TokenRecord{}, errNotImplemented
}

// TokenCount returns the number of enrolled tokens.
func (g *TokenPinGuard) TokenCount() int {
	return 0
}

// Stats counts tokens by status.
func (g *TokenPinGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports every token with digests and lock counters.
func (g *TokenPinGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *TokenPinGuard) Restore(data []byte) error {
	return errNotImplemented
}
