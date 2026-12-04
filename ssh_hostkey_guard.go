package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the host key guard.
var (
	ErrInvalidHostKey    = errors.New("invalid host key")
	ErrHostBudget        = errors.New("host budget exceeded")
	ErrKeyBudget         = errors.New("key budget exceeded")
	ErrHostNotFound      = errors.New("host not found")
	ErrKeyNotFound       = errors.New("host key not found")
	ErrNoPendingRotation = errors.New("no matching pending rotation")
	ErrRotationConflict  = errors.New("another rotation is already pending")
	ErrKeyRevoked        = errors.New("host key is revoked")
	ErrPinExists         = errors.New("host key is already pinned")
	ErrBadConfig         = errors.New("invalid host key config")
	ErrBadSnapshot       = errors.New("malformed host key snapshot")
)

// HostKeyConfig carries the accepted algorithms and the hard budgets.
type HostKeyConfig struct {
	AllowedAlgorithms []string
	MaxHosts          int
	MaxKeysPerHost    int
	PendingTTL        time.Duration
}

// HostVerdict is the outcome of observing one host key.
type HostVerdict string

// Verdict values reported by Observe.
const (
	VerdictFirstUse          HostVerdict = "first-use"
	VerdictPinned            HostVerdict = "pinned"
	VerdictRotationPending   HostVerdict = "rotation-pending"
	VerdictBlocked           HostVerdict = "blocked"
	VerdictRevoked           HostVerdict = "revoked"
	VerdictAlgorithmRejected HostVerdict = "algorithm-rejected"
)

// HostKey is one host key presented by a server.
type HostKey struct {
	Host        string
	Algorithm   string
	Fingerprint string
}

// PinRecord is one pinned host key of an algorithm.
type PinRecord struct {
	Host        string
	Algorithm   string
	Fingerprint string
	PinnedAt    time.Time
}

// PendingRotation is one unapproved key change of a host and algorithm.
type PendingRotation struct {
	Host        string
	Algorithm   string
	Fingerprint string
	SeenAt      time.Time
}

// HostState is the guard view of one host.
type HostState struct {
	Host    string
	Pins    []PinRecord
	Pending *PendingRotation
	Blocked []string
	Revoked []string
}

// HostKeyStats reports cumulative counters.
type HostKeyStats struct {
	Hosts   int
	Pins    int
	Pending int
	Revoked int
	Blocked int
}

// SSHHostKeyGuard owns host key pins, pending rotations and tombstones.
type SSHHostKeyGuard struct {
	cfg HostKeyConfig
	mu  sync.Mutex
}

// NewSSHHostKeyGuard builds an empty guard with the given limits.
func NewSSHHostKeyGuard(cfg HostKeyConfig) *SSHHostKeyGuard {
	return &SSHHostKeyGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *SSHHostKeyGuard) Config() HostKeyConfig {
	return g.cfg
}

// SetNow moves the module clock used for pending expiry.
func (g *SSHHostKeyGuard) SetNow(now time.Time) {
}

// Observe records one presented host key and returns the trust verdict.
func (g *SSHHostKeyGuard) Observe(key HostKey) (HostVerdict, error) {
	return "", errNotImplemented
}

// ApproveRotation promotes one pending key change into a pin.
func (g *SSHHostKeyGuard) ApproveRotation(host, algorithm, fingerprint string) (PinRecord, error) {
	return PinRecord{}, errNotImplemented
}

// RejectRotation blocks one pending key change for its host.
func (g *SSHHostKeyGuard) RejectRotation(host, algorithm, fingerprint string) error {
	return errNotImplemented
}

// Pin explicitly pins one host key outside the first-use path.
func (g *SSHHostKeyGuard) Pin(key HostKey) (PinRecord, error) {
	return PinRecord{}, errNotImplemented
}

// RevokeKey tombstones one host key fingerprint.
func (g *SSHHostKeyGuard) RevokeKey(host, fingerprint string) error {
	return errNotImplemented
}

// Lookup returns the pin of one host and algorithm.
func (g *SSHHostKeyGuard) Lookup(host, algorithm string) (PinRecord, bool) {
	return PinRecord{}, false
}

// HostState returns the full guard view of one host.
func (g *SSHHostKeyGuard) HostState(host string) (HostState, bool) {
	return HostState{}, false
}

// HostCount returns the number of tracked hosts.
func (g *SSHHostKeyGuard) HostCount() int {
	return 0
}

// SweepPending drops pending rotations older than the configured TTL.
func (g *SSHHostKeyGuard) SweepPending() int {
	return 0
}

// Stats returns cumulative counters.
func (g *SSHHostKeyGuard) Stats() HostKeyStats {
	return HostKeyStats{}
}

// Snapshot exports pins, pending rotations, tombstones and counters.
func (g *SSHHostKeyGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *SSHHostKeyGuard) Restore(data []byte) error {
	return errNotImplemented
}
