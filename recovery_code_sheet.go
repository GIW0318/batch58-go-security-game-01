package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the recovery code sheet.
var (
	ErrInvalidCount   = errors.New("invalid recovery code count")
	ErrInvalidUser    = errors.New("invalid recovery sheet user")
	ErrUserLimit      = errors.New("tracked user limit reached")
	ErrUserNotFound   = errors.New("recovery sheet user not found")
	ErrCodeInvalid    = errors.New("recovery code invalid")
	ErrCodeUsed       = errors.New("recovery code already used")
	ErrStaleCode      = errors.New("recovery code from an old generation")
	ErrSheetRevoked   = errors.New("recovery sheet revoked")
	ErrSheetExhausted = errors.New("recovery sheet exhausted")
	ErrBadSnapshot    = errors.New("malformed recovery sheet snapshot")
)

// Sheet status values.
const (
	SheetActive    = "active"
	SheetExhausted = "exhausted"
	SheetRevoked   = "revoked"
)

// SheetConfig carries the hard limits of the recovery code sheet.
type SheetConfig struct {
	MaxCodesPerSheet int
	MaxUsers         int
	WarnAt           int
}

// CodeSheet is the one-time plaintext result of an issue call.
type CodeSheet struct {
	UserID     string
	Generation uint64
	Codes      []string
	Total      int
	Remaining  int
}

// SheetView is the read-only state of one user's current sheet.
type SheetView struct {
	UserID     string
	Generation uint64
	Total      int
	Remaining  int
	Used       int
	Status     string
	Warning    bool
}

// ConsumeResult reports one successful code redemption.
type ConsumeResult struct {
	UserID     string
	Generation uint64
	Remaining  int
	Warning    bool
}

// SheetStats is a read-only summary of the sheet ledger.
type SheetStats struct {
	Users         int
	ActiveSheets  int
	RevokedSheets int
}

// RecoveryCodeSheet owns one active recovery code sheet per user.
type RecoveryCodeSheet struct {
	cfg SheetConfig
	mu  sync.Mutex
}

// NewRecoveryCodeSheet builds an empty sheet ledger with the given limits.
func NewRecoveryCodeSheet(cfg SheetConfig) *RecoveryCodeSheet {
	return &RecoveryCodeSheet{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (s *RecoveryCodeSheet) Config() SheetConfig {
	return s.cfg
}

// Issue creates a new generation and returns the only plaintext copy.
func (s *RecoveryCodeSheet) Issue(userID string, count int) (CodeSheet, error) {
	return CodeSheet{}, errNotImplemented
}

// Consume redeems one unused code of the current generation.
func (s *RecoveryCodeSheet) Consume(userID, code string) (ConsumeResult, error) {
	return ConsumeResult{}, errNotImplemented
}

// Remaining returns the unused code count of one user's current sheet.
func (s *RecoveryCodeSheet) Remaining(userID string) (int, error) {
	return 0, errNotImplemented
}

// Revoke invalidates the current sheet and returns the remaining count.
func (s *RecoveryCodeSheet) Revoke(userID string) (int, error) {
	return 0, errNotImplemented
}

// Lookup returns the view of one user's current sheet.
func (s *RecoveryCodeSheet) Lookup(userID string) (SheetView, bool) {
	return SheetView{}, false
}

// CodeCount returns the total code count of one user's current sheet.
func (s *RecoveryCodeSheet) CodeCount(userID string) int {
	return 0
}

// SheetCount returns the number of tracked users.
func (s *RecoveryCodeSheet) SheetCount() int {
	return 0
}

// Stats returns the current sheet counters.
func (s *RecoveryCodeSheet) Stats() SheetStats {
	return SheetStats{}
}

// Snapshot exports generations, digests and used marks without plaintext.
func (s *RecoveryCodeSheet) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (s *RecoveryCodeSheet) Restore(data []byte) error {
	return errNotImplemented
}
