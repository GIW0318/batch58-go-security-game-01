package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the password history guard.
var (
	ErrInvalidConfig = errors.New("invalid password history config")
	ErrInvalidUser   = errors.New("invalid user id")
	ErrInvalidDigest = errors.New("invalid password digest")
	ErrInvalidTick   = errors.New("invalid change tick")
	ErrUserExists    = errors.New("user already registered")
	ErrUserNotFound  = errors.New("user not found")
	ErrUserLimit     = errors.New("user limit reached")
	ErrTickOrder     = errors.New("change tick did not advance")
	ErrReuse         = errors.New("password digest was used recently")
	ErrTooSoon       = errors.New("minimum password age not reached")
	ErrBadSnapshot   = errors.New("malformed password snapshot")
)

// PasswordConfig carries the history depth, the minimum and maximum password
// age and the user limit.
type PasswordConfig struct {
	HistoryDepth int
	MinAgeTicks  int64
	MaxAgeTicks  int64
	MaxUsers     int
}

// PasswordRecord is the current password state of one user.
type PasswordRecord struct {
	UserID        string
	Generation    int
	CurrentDigest string
	History       []string
	ChangedTick   int64
	ForceResets   int
}

// PasswordHistoryGuard owns per-user password history and the minimum and
// maximum age rules.
type PasswordHistoryGuard struct {
	cfg PasswordConfig
}

// NewPasswordHistoryGuard builds an empty guard.
func NewPasswordHistoryGuard(cfg PasswordConfig) *PasswordHistoryGuard {
	return &PasswordHistoryGuard{cfg: cfg}
}

// Config returns the guard configuration.
func (g *PasswordHistoryGuard) Config() PasswordConfig {
	return PasswordConfig{}
}

// Register records the first password of one user.
func (g *PasswordHistoryGuard) Register(userID, digest string, tick int64) (PasswordRecord, error) {
	return PasswordRecord{}, errNotImplemented
}

// Change replaces the password after all age and reuse checks pass.
func (g *PasswordHistoryGuard) Change(userID, digest string, tick int64) (PasswordRecord, error) {
	return PasswordRecord{}, errNotImplemented
}

// ForceReset replaces the password without the minimum age check.
func (g *PasswordHistoryGuard) ForceReset(userID, digest string, tick int64) (PasswordRecord, error) {
	return PasswordRecord{}, errNotImplemented
}

// RecordOf returns a copy of the stored record.
func (g *PasswordHistoryGuard) RecordOf(userID string) (PasswordRecord, bool) {
	return PasswordRecord{}, false
}

// HistoryOf returns the retired digests from oldest to newest.
func (g *PasswordHistoryGuard) HistoryOf(userID string) ([]string, error) {
	return nil, errNotImplemented
}

// NeedsChange reports whether the maximum password age has been reached.
func (g *PasswordHistoryGuard) NeedsChange(userID string, tick int64) (bool, error) {
	return false, errNotImplemented
}

// ExpiredUsers lists the users needing a change at the given tick.
func (g *PasswordHistoryGuard) ExpiredUsers(tick int64) []string {
	return nil
}

// UserCount returns the number of registered users.
func (g *PasswordHistoryGuard) UserCount() int {
	return 0
}

// Snapshot exports every user record.
func (g *PasswordHistoryGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces every user record from a snapshot.
func (g *PasswordHistoryGuard) Restore(data []byte) error {
	return errNotImplemented
}
