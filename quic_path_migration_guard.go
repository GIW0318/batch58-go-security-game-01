package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the path guard.
var (
	ErrInvalidPath         = errors.New("invalid path")
	ErrPathExists          = errors.New("path already registered")
	ErrPathLimit           = errors.New("open path limit reached")
	ErrPathNotFound        = errors.New("path not found")
	ErrPathState           = errors.New("path in wrong state")
	ErrInvalidProbe        = errors.New("invalid probe challenge")
	ErrProbePending        = errors.New("another probe is pending")
	ErrProbeMissing        = errors.New("no probe outstanding")
	ErrProbeExpired        = errors.New("probe expired")
	ErrChallengeMismatch   = errors.New("probe challenge mismatch")
	ErrNotValidated        = errors.New("path not validated")
	ErrAlreadyActive       = errors.New("path already active")
	ErrMigrationLimit      = errors.New("migration attempt limit reached")
	ErrAmplificationBudget = errors.New("amplification budget exceeded")
	ErrInvalidBytes        = errors.New("invalid byte count")
	ErrActivePath          = errors.New("cannot retire the active path")
	ErrBadSnapshot         = errors.New("malformed path snapshot")
)

// Path status values.
const (
	PathProbing   = "probing"
	PathValidated = "validated"
	PathActive    = "active"
)

// PathGuardConfig carries the hard limits of one connection.
type PathGuardConfig struct {
	MaxOpenPaths         int
	MaxMigrationAttempts int
	AmplificationFactor  int
	ProbeTTL             time.Duration
}

// PathState is the observable state of one candidate path.
type PathState struct {
	PathID         string
	Address        string
	Status         string
	ReceivedBytes  int64
	SentBytes      int64
	CIDSeq         uint64
	HasProbe       bool
	ProbeDigest    string
	ProbeExpiresAt time.Time
	ValidatedAt    time.Time
}

// PathProbe is the one-time challenge issued for a path.
type PathProbe struct {
	PathID          string
	ChallengeDigest string
	ExpiresAt       time.Time
}

// QuicPathMigrationGuard owns the candidate paths of a single connection.
type QuicPathMigrationGuard struct {
	cfg PathGuardConfig

	mu  sync.Mutex
	now time.Time
}

// NewQuicPathMigrationGuard builds an empty guard with the given limits.
func NewQuicPathMigrationGuard(cfg PathGuardConfig) *QuicPathMigrationGuard {
	return &QuicPathMigrationGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *QuicPathMigrationGuard) Config() PathGuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for probe expiry decisions.
func (g *QuicPathMigrationGuard) SetNow(now time.Time) {
	g.now = now
}

// OpenPath registers a candidate path in probing state.
func (g *QuicPathMigrationGuard) OpenPath(pathID, address string) (PathState, error) {
	return PathState{}, errNotImplemented
}

// ProbePath issues the single outstanding path validation challenge.
func (g *QuicPathMigrationGuard) ProbePath(pathID, challenge string) (PathProbe, error) {
	return PathProbe{}, errNotImplemented
}

// ValidatePath consumes the outstanding challenge exactly once.
func (g *QuicPathMigrationGuard) ValidatePath(pathID, challenge string) (PathState, error) {
	return PathState{}, errNotImplemented
}

// Migrate switches the active path to a validated candidate.
func (g *QuicPathMigrationGuard) Migrate(pathID string) (PathState, error) {
	return PathState{}, errNotImplemented
}

// RecordReceived accounts bytes received on a path.
func (g *QuicPathMigrationGuard) RecordReceived(pathID string, n int64) error {
	return errNotImplemented
}

// RecordSend accounts bytes sent on a path and enforces the anti-amplification budget.
func (g *QuicPathMigrationGuard) RecordSend(pathID string, n int64) error {
	return errNotImplemented
}

// SendBudget reports the remaining send allowance, or -1 for a validated path.
func (g *QuicPathMigrationGuard) SendBudget(pathID string) (int64, error) {
	return 0, errNotImplemented
}

// RetirePath removes a non-active path and releases any pending probe slot.
func (g *QuicPathMigrationGuard) RetirePath(pathID string) (bool, error) {
	return false, errNotImplemented
}

// Path returns one path state.
func (g *QuicPathMigrationGuard) Path(pathID string) (PathState, bool) {
	return PathState{}, false
}

// ActivePath returns the active path identifier or an empty string.
func (g *QuicPathMigrationGuard) ActivePath() string {
	return ""
}

// PathCount returns the number of registered paths.
func (g *QuicPathMigrationGuard) PathCount() int {
	return 0
}

// Snapshot exports every path with counters and absolute probe expiry.
func (g *QuicPathMigrationGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *QuicPathMigrationGuard) Restore(data []byte) error {
	return errNotImplemented
}
