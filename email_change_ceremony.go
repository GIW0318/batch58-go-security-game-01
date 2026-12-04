package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the email change ceremony.
var (
	ErrInvalidRequest = errors.New("invalid change request")
	ErrPendingExists  = errors.New("account already has a pending change")
	ErrEmailInUse     = errors.New("email is already in use or reserved")
	ErrGrantNotFound  = errors.New("change grant not found")
	ErrGrantClosed    = errors.New("change grant already closed")
	ErrGrantExpired   = errors.New("change grant expired")
	ErrGrantLocked    = errors.New("change grant locked after too many bad proofs")
	ErrProofMismatch  = errors.New("proof does not match the expected side")
	ErrBadSnapshot    = errors.New("malformed change snapshot")
)

// Change grant status values.
const (
	ChangePending   = "pending"
	ChangeCommitted = "committed"
	ChangeExpired   = "expired"
	ChangeCancelled = "cancelled"
	ChangeLocked    = "locked"
)

// Confirmation sides.
const (
	SideOld = "old"
	SideNew = "new"
)

// ChangeConfig carries the confirmation window and alias cooldown limits.
type ChangeConfig struct {
	ConfirmWindow    time.Duration
	AliasCooldown    time.Duration
	MaxProofAttempts int
}

// ChangeRequestInput is one account asking to move to a new email address.
type ChangeRequestInput struct {
	AccountID string
	OldEmail  string
	NewEmail  string
}

// ChangeGrant is the stored state of one change request.
type ChangeGrant struct {
	ID           string
	AccountID    string
	OldEmail     string
	NewEmail     string
	Status       string
	OldConfirmed bool
	NewConfirmed bool
	Attempts     int
	IssuedAt     time.Time
	ExpiresAt    time.Time
	CommittedAt  time.Time
	AliasUntil   time.Time
}

// ChangeIssued is the acceptance result carrying both one-time proof codes.
type ChangeIssued struct {
	Grant   ChangeGrant
	OldCode string
	NewCode string
}

// ChangeProof is a confirmation presented for one side of a grant.
type ChangeProof struct {
	GrantID string
	Side    string
	Email   string
	Code    string
}

// AliasRecord marks an old email that is still in cooldown.
type AliasRecord struct {
	Email     string
	AccountID string
	Until     time.Time
}

// ChangeStats holds ceremony counters.
type ChangeStats struct {
	Requests  int
	Commits   int
	Expired   int
	Cancelled int
	Locked    int
	Pending   int
}

// EmailChangeCeremony owns pending email changes, account addresses and the
// cooldown aliases of retired addresses.
type EmailChangeCeremony struct {
	cfg     ChangeConfig
	now     time.Time
	mu      sync.Mutex
	seq     int
	current map[string]string
	grants  map[string]ChangeGrant
	codes   map[string][2]string
	aliases map[string]AliasRecord
	stats   ChangeStats
}

// NewEmailChangeCeremony builds an empty ceremony with the given limits.
func NewEmailChangeCeremony(cfg ChangeConfig) *EmailChangeCeremony {
	return &EmailChangeCeremony{cfg: cfg}
}

// Config returns the limits the ceremony was built with.
func (c *EmailChangeCeremony) Config() ChangeConfig {
	return c.cfg
}

// SetNow moves the module clock used for windows and cooldowns.
func (c *EmailChangeCeremony) SetNow(now time.Time) {
	c.now = now
}

// RegisterAccount records the current primary email of one account.
func (c *EmailChangeCeremony) RegisterAccount(accountID, email string) error {
	return errNotImplemented
}

// Request registers one pending email change and returns both proof codes.
func (c *EmailChangeCeremony) Request(input ChangeRequestInput) (ChangeIssued, error) {
	return ChangeIssued{}, errNotImplemented
}

// Confirm records one side proof and commits once both sides are confirmed.
func (c *EmailChangeCeremony) Confirm(proof ChangeProof) (ChangeGrant, error) {
	return ChangeGrant{}, errNotImplemented
}

// Lookup returns one grant by identifier.
func (c *EmailChangeCeremony) Lookup(grantID string) (ChangeGrant, bool) {
	return ChangeGrant{}, false
}

// Cancel closes a pending grant without changing the account address.
func (c *EmailChangeCeremony) Cancel(grantID string) error {
	return errNotImplemented
}

// CurrentEmail returns the current primary email of one account.
func (c *EmailChangeCeremony) CurrentEmail(accountID string) (string, bool) {
	return "", false
}

// AliasState reports a retired email that is still inside its cooldown.
func (c *EmailChangeCeremony) AliasState(email string) (AliasRecord, bool) {
	return AliasRecord{}, false
}

// PendingForAccount returns the number of pending grants of one account.
func (c *EmailChangeCeremony) PendingForAccount(accountID string) int {
	return 0
}

// SweepExpired marks pending grants past their confirmation window as expired.
func (c *EmailChangeCeremony) SweepExpired() int {
	return 0
}

// Stats returns ceremony counters.
func (c *EmailChangeCeremony) Stats() ChangeStats {
	return ChangeStats{}
}

// Snapshot serialises addresses, aliases and all grants.
func (c *EmailChangeCeremony) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ceremony state from a snapshot.
func (c *EmailChangeCeremony) Restore(data []byte) error {
	return errNotImplemented
}
