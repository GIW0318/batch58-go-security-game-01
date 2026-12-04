package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the ceremony module.
var (
	ErrInvalidCeremony    = errors.New("invalid ceremony request")
	ErrCeremonyExists     = errors.New("ceremony already exists")
	ErrCeremonyNotFound   = errors.New("ceremony not found")
	ErrInvalidQuorum      = errors.New("invalid quorum")
	ErrCustodianLimit     = errors.New("custodian limit reached")
	ErrDuplicateCustodian = errors.New("duplicate custodian")
	ErrDuplicateShare     = errors.New("duplicate share")
	ErrInvalidShare       = errors.New("invalid share")
	ErrCustodianUnknown   = errors.New("unknown custodian")
	ErrShareMismatch      = errors.New("share mismatch")
	ErrCustodianLocked    = errors.New("custodian locked")
	ErrAlreadyAccepted    = errors.New("share already accepted")
	ErrQuorumReached      = errors.New("quorum already reached")
	ErrQuorumUnreachable  = errors.New("quorum unreachable")
	ErrNotQuorum          = errors.New("quorum not reached")
	ErrAlreadySealed      = errors.New("ceremony already sealed")
	ErrCeremonyAborted    = errors.New("ceremony aborted")
	ErrCeremonyExpired    = errors.New("ceremony expired")
	ErrCeremonyClosed     = errors.New("ceremony closed")
	ErrBadSnapshot        = errors.New("malformed ceremony snapshot")
)

// Ceremony status values.
const (
	CeremonyOpen        = "open"
	CeremonyQuorum      = "quorum"
	CeremonySealed      = "sealed"
	CeremonyAborted     = "aborted"
	CeremonyExpired     = "expired"
	CeremonyUnreachable = "unreachable"
)

// Transcript outcome values.
const (
	OutcomeAccepted    = "accepted"
	OutcomeRejected    = "rejected"
	OutcomeLocked      = "locked"
	OutcomeAborted     = "aborted"
	OutcomeExpired     = "expired"
	OutcomeUnreachable = "unreachable"
	OutcomeSealed      = "sealed"
)

// CeremonyConfig carries the custodian ceiling, window and attempt budget.
type CeremonyConfig struct {
	MaxCustodians int
	ShareTTL      time.Duration
	MaxAttempts   int
}

// CustodianShare is one custodian with the opaque share they hold.
type CustodianShare struct {
	CustodianID string
	Share       string
}

// CeremonyState is the observable state of one ceremony.
type CeremonyState struct {
	CeremonyID  string
	Status      string
	Quorum      int
	Accepted    int
	Rejected    int
	Locked      int
	OpenedAt    time.Time
	ExpiresAt   time.Time
	SealedAt    time.Time
	ReceiptID   string
	AbortReason string
}

// TranscriptEntry is one append-only, hash-chained ceremony event.
type TranscriptEntry struct {
	Seq         int
	CustodianID string
	Outcome     string
	ShareDigest string
	Detail      string
	ChainDigest string
	At          time.Time
}

// SealReceipt is issued exactly once when a quorum is sealed.
type SealReceipt struct {
	CeremonyID       string
	ReceiptID        string
	Witnesses        []string
	SealedAt         time.Time
	TranscriptDigest string
}

// KeyCeremonyQuorum owns the unseal ceremonies and their share ledgers.
type KeyCeremonyQuorum struct {
	cfg CeremonyConfig

	mu  sync.Mutex
	now time.Time
}

// NewKeyCeremonyQuorum builds an empty ceremony registry.
func NewKeyCeremonyQuorum(cfg CeremonyConfig) *KeyCeremonyQuorum {
	return &KeyCeremonyQuorum{cfg: cfg}
}

// Config returns the ceremony configuration.
func (k *KeyCeremonyQuorum) Config() CeremonyConfig {
	return k.cfg
}

// SetNow moves the module clock used for window decisions.
func (k *KeyCeremonyQuorum) SetNow(now time.Time) {
	k.now = now
}

// OpenCeremony registers custodians, their share digests and the quorum.
func (k *KeyCeremonyQuorum) OpenCeremony(ceremonyID string, shares []CustodianShare, quorum int) error {
	return errNotImplemented
}

// SubmitShare consumes one custodian share and appends a transcript entry.
func (k *KeyCeremonyQuorum) SubmitShare(ceremonyID, custodianID, share string) (CeremonyState, error) {
	return CeremonyState{}, errNotImplemented
}

// Seal commits the ceremony once and returns a stable receipt.
func (k *KeyCeremonyQuorum) Seal(ceremonyID string) (SealReceipt, error) {
	return SealReceipt{}, errNotImplemented
}

// Abort closes an open or quorum ceremony and blocks sealing.
func (k *KeyCeremonyQuorum) Abort(ceremonyID, reason string) error {
	return errNotImplemented
}

// State returns one ceremony state.
func (k *KeyCeremonyQuorum) State(ceremonyID string) (CeremonyState, bool) {
	return CeremonyState{}, false
}

// Transcript returns the append-only transcript of one ceremony.
func (k *KeyCeremonyQuorum) Transcript(ceremonyID string) ([]TranscriptEntry, bool) {
	return nil, false
}

// Receipt returns the seal receipt of one ceremony.
func (k *KeyCeremonyQuorum) Receipt(ceremonyID string) (SealReceipt, bool) {
	return SealReceipt{}, false
}

// CeremonyCount returns the number of ceremonies including terminal ones.
func (k *KeyCeremonyQuorum) CeremonyCount() int {
	return 0
}

// SweepExpired marks open and quorum ceremonies past their window.
func (k *KeyCeremonyQuorum) SweepExpired() int {
	return 0
}

// Snapshot exports ceremonies, transcripts, chain digests and receipts.
func (k *KeyCeremonyQuorum) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces all ceremonies from a snapshot after chain validation.
func (k *KeyCeremonyQuorum) Restore(data []byte) error {
	return errNotImplemented
}
