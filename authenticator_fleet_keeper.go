package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported while enrolling authenticators, replacing one
// authenticator with another and removing credentials from an account.
var (
	ErrInvalidConfig          = errors.New("invalid config")
	ErrInvalidRequest         = errors.New("invalid request")
	ErrRequestConflict        = errors.New("request identifier reused with different arguments")
	ErrAuthenticatorExists    = errors.New("authenticator already enrolled")
	ErrAuthenticatorRetired   = errors.New("authenticator identifier retired")
	ErrAuthenticatorNotFound  = errors.New("authenticator not found")
	ErrAuthenticatorNotActive = errors.New("authenticator not active")
	ErrReplacementPending     = errors.New("account already has a pending replacement")
	ErrFleetLimit             = errors.New("active authenticator limit reached")
	ErrLastAuthenticator      = errors.New("last active authenticator cannot be removed")
	ErrPermitNotFound         = errors.New("replacement permit not found")
	ErrPermitClosed           = errors.New("replacement permit already closed")
	ErrPermitExpired          = errors.New("replacement permit expired")
	ErrPermitMismatch         = errors.New("permit does not match authenticator")
	ErrActivationRejected     = errors.New("activation code rejected")
	ErrBadSnapshot            = errors.New("malformed fleet snapshot")
)

// FleetConfig carries the per-account active credential cap and the lifetime
// of one replacement permit.
type FleetConfig struct {
	MaxActivePerAccount int
	PermitTTL           time.Duration
}

// AuthenticatorState is the lifecycle state of one enrolled credential.
type AuthenticatorState string

const (
	AuthenticatorActive   AuthenticatorState = "active"
	AuthenticatorRetiring AuthenticatorState = "retiring"
	AuthenticatorRetired  AuthenticatorState = "retired"
)

// PermitState is the lifecycle state of one replacement permit.
type PermitState string

const (
	PermitPending   PermitState = "pending"
	PermitConfirmed PermitState = "confirmed"
	PermitCanceled  PermitState = "canceled"
	PermitExpired   PermitState = "expired"
)

// AuthenticatorRecord is one credential enrolled for one account.
type AuthenticatorRecord struct {
	AccountID       string
	AuthenticatorID string
	Kind            string
	State           AuthenticatorState
	Generation      int
	EnrolledAt      time.Time
	RetiredAt       time.Time
}

// ReplacementPermit authorizes one old-to-new authenticator handover.
type ReplacementPermit struct {
	PermitID           string
	AccountID          string
	OldAuthenticatorID string
	NewAuthenticatorID string
	NewKind            string
	ActivationCode     string
	State              PermitState
	Generation         int
	IssuedAt           time.Time
	ExpiresAt          time.Time
	ClosedAt           time.Time
}

// FleetStats summarizes the current fleet and permit occupancy.
type FleetStats struct {
	Accounts       int
	Active         int
	Retiring       int
	Retired        int
	PendingPermits int
}

// AuthenticatorFleetKeeper owns enrolled credentials and replacement permits.
type AuthenticatorFleetKeeper struct {
	cfg FleetConfig
	now time.Time
	mu  sync.Mutex
}

// NewAuthenticatorFleetKeeper validates the config and builds an empty keeper.
func NewAuthenticatorFleetKeeper(cfg FleetConfig) (*AuthenticatorFleetKeeper, error) {
	return nil, errNotImplemented
}

// Config returns the validated configuration.
func (k *AuthenticatorFleetKeeper) Config() FleetConfig {
	return k.cfg
}

// SetNow moves the module clock used for permit expiry decisions.
func (k *AuthenticatorFleetKeeper) SetNow(now time.Time) {
	k.now = now
}

// EnrollAuthenticator adds one active credential to an account.
func (k *AuthenticatorFleetKeeper) EnrollAuthenticator(accountID, authenticatorID, kind, requestID string) (AuthenticatorRecord, error) {
	return AuthenticatorRecord{}, errNotImplemented
}

// BeginReplacement moves the old credential to retiring and issues a permit.
func (k *AuthenticatorFleetKeeper) BeginReplacement(accountID, oldAuthenticatorID, newAuthenticatorID, newKind, requestID string) (ReplacementPermit, error) {
	return ReplacementPermit{}, errNotImplemented
}

// ConfirmReplacement commits the new credential and retires the old one.
func (k *AuthenticatorFleetKeeper) ConfirmReplacement(permitID, authenticatorID, activationCode, requestID string) (AuthenticatorRecord, error) {
	return AuthenticatorRecord{}, errNotImplemented
}

// CancelReplacement rolls a pending permit back and restores the old credential.
func (k *AuthenticatorFleetKeeper) CancelReplacement(permitID, requestID string) (ReplacementPermit, error) {
	return ReplacementPermit{}, errNotImplemented
}

// RemoveAuthenticator retires one active credential when another stays active.
func (k *AuthenticatorFleetKeeper) RemoveAuthenticator(accountID, authenticatorID, requestID string) error {
	return errNotImplemented
}

// AuthenticatorInfo returns one credential copy.
func (k *AuthenticatorFleetKeeper) AuthenticatorInfo(accountID, authenticatorID string) (AuthenticatorRecord, bool) {
	return AuthenticatorRecord{}, false
}

// PermitInfo returns one replacement permit copy.
func (k *AuthenticatorFleetKeeper) PermitInfo(permitID string) (ReplacementPermit, bool) {
	return ReplacementPermit{}, false
}

// Fleet returns all credentials of one account ordered by identifier.
func (k *AuthenticatorFleetKeeper) Fleet(accountID string) []AuthenticatorRecord {
	return nil
}

// FleetStats reports account and credential counts.
func (k *AuthenticatorFleetKeeper) FleetStats() FleetStats {
	return FleetStats{}
}

// SweepExpiredPermits closes expired permits and restores their old credentials.
func (k *AuthenticatorFleetKeeper) SweepExpiredPermits() int {
	return 0
}

// Snapshot exports credentials, permits, generations and request outcomes.
func (k *AuthenticatorFleetKeeper) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole keeper state from a snapshot.
func (k *AuthenticatorFleetKeeper) Restore(data []byte) error {
	return errNotImplemented
}
