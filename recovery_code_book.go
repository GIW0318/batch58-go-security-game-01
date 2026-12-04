package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the recovery code book.
var (
	ErrInvalidRequest    = errors.New("invalid recovery code request")
	ErrNoActiveBook      = errors.New("no active recovery code book")
	ErrBookRevoked       = errors.New("recovery code book revoked")
	ErrBookExpired       = errors.New("recovery code book expired")
	ErrCodeRejected      = errors.New("recovery code rejected")
	ErrCodeConsumed      = errors.New("recovery code already consumed")
	ErrAttemptsExhausted = errors.New("recovery code attempt budget exhausted")
	ErrBadSnapshot       = errors.New("malformed recovery code snapshot")
)

// Book status values.
const (
	BookActive     = "active"
	BookSuperseded = "superseded"
	BookRevoked    = "revoked"
	BookExpired    = "expired"
)

// CodebookConfig carries the per-book limits and lifetime.
type CodebookConfig struct {
	MaxCodesPerBook    int
	MaxAttemptsPerBook int
	BookTTL            time.Duration
}

// BookIssue is returned once when a new recovery code book is issued.
type BookIssue struct {
	AccountID  string
	Generation int
	Codes      []string
	IssuedAt   time.Time
	ExpiresAt  time.Time
}

// BookStatus is the queryable summary of one generation of a book.
type BookStatus struct {
	AccountID    string
	Generation   int
	Status       string
	TotalCodes   int
	Remaining    int
	AttemptsUsed int
	AttemptsLeft int
	IssuedAt     time.Time
	ExpiresAt    time.Time
	RevokedAt    time.Time
}

// RedeemResult describes one successful recovery code redemption.
type RedeemResult struct {
	AccountID  string
	Generation int
	CodeIndex  int
	Remaining  int
}

// RecoveryCodeBook owns the per-account recovery code generations.
type RecoveryCodeBook struct {
	cfg CodebookConfig
	now time.Time
	mu  sync.Mutex
}

// NewRecoveryCodeBook builds an empty code book with the given limits.
func NewRecoveryCodeBook(cfg CodebookConfig) *RecoveryCodeBook {
	return &RecoveryCodeBook{cfg: cfg}
}

// Config returns the limits the book was built with.
func (b *RecoveryCodeBook) Config() CodebookConfig {
	return b.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (b *RecoveryCodeBook) SetNow(now time.Time) {
	b.now = now
}

// IssueBook replaces the active book of one account with a new generation.
func (b *RecoveryCodeBook) IssueBook(accountID string, count int) (BookIssue, error) {
	return BookIssue{}, errNotImplemented
}

// Status returns the newest generation of one account.
func (b *RecoveryCodeBook) Status(accountID string) (BookStatus, bool) {
	return BookStatus{}, false
}

// LookupBook returns one exact generation of one account.
func (b *RecoveryCodeBook) LookupBook(accountID string, generation int) (BookStatus, bool) {
	return BookStatus{}, false
}

// Remaining returns the unused code count of the newest book.
func (b *RecoveryCodeBook) Remaining(accountID string) int {
	return 0
}

// Generation returns the newest generation number of one account.
func (b *RecoveryCodeBook) Generation(accountID string) int {
	return 0
}

// Redeem consumes one unused code of the newest book.
func (b *RecoveryCodeBook) Redeem(accountID, code string) (RedeemResult, error) {
	return RedeemResult{}, errNotImplemented
}

// AttemptsLeft returns the attempt budget left on the newest book.
func (b *RecoveryCodeBook) AttemptsLeft(accountID string) int {
	return 0
}

// RevokeBook revokes the newest active book and reports unused codes voided.
func (b *RecoveryCodeBook) RevokeBook(accountID string) int {
	return 0
}

// SweepExpired marks expired active books and reports how many were swept.
func (b *RecoveryCodeBook) SweepExpired() int {
	return 0
}

// AccountCount returns the number of accounts with at least one book.
func (b *RecoveryCodeBook) AccountCount() int {
	return 0
}

// Snapshot exports every generation with digests, state and absolute expiry.
func (b *RecoveryCodeBook) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole book state from a snapshot.
func (b *RecoveryCodeBook) Restore(data []byte) error {
	return errNotImplemented
}
