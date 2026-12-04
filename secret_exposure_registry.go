package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Exposure states.
const (
	ExposureOpen      = "open"
	ExposureVerified  = "verified"
	ExposureDismissed = "dismissed"
	ExposureRevoked   = "revoked"
)

// Sentinel errors reported by the secret exposure registry.
var (
	ErrInvalidFinding      = errors.New("invalid finding")
	ErrFingerprintConflict = errors.New("fingerprint reported with another rule")
	ErrExposureLimit       = errors.New("exposure budget reached")
	ErrLocationLimit       = errors.New("location budget reached")
	ErrUnknownFingerprint  = errors.New("fingerprint not registered")
	ErrInvalidEvidence     = errors.New("invalid verification evidence")
	ErrExposureRevoked     = errors.New("exposure already revoked")
	ErrExposureDismissed   = errors.New("exposure already dismissed")
	ErrNotVerified         = errors.New("exposure is not verified")
	ErrInvalidSuppression  = errors.New("invalid suppression")
	ErrSuppressionExists   = errors.New("suppression already registered")
	ErrUnknownSuppression  = errors.New("suppression not registered")
	ErrBadSnapshot         = errors.New("malformed exposure snapshot")
)

// ExposureConfig carries the hard limits of one registry.
type ExposureConfig struct {
	MaxExposures            int
	MaxLocationsPerExposure int
}

// Finding is one scanner hit.
type Finding struct {
	RuleID      string
	Fingerprint string
	Path        string
	Line        int
	Commit      string
}

// Location is one place a secret was observed.
type Location struct {
	Path   string
	Line   int
	Commit string
}

// Verification is one evidence-backed conclusion about an exposure.
type Verification struct {
	Evidence string
	Valid    bool
}

// Exposure is the merged record of one secret fingerprint.
type Exposure struct {
	Fingerprint string
	RuleID      string
	State       string
	Revision    int
	Locations   []Location
	Evidence    string
}

// Suppression hides findings under one path prefix until an absolute time.
type Suppression struct {
	ID         string
	RuleID     string
	PathPrefix string
	ExpiresAt  time.Time
}

// ExposureStats reports registry counters.
type ExposureStats struct {
	Exposures     int
	Locations     int
	Suppressions  int
	Reports       int
	Verifications int
}

// SecretExposureRegistry merges findings by fingerprint, tracks the
// verification state machine and evaluates path suppressions.
type SecretExposureRegistry struct {
	cfg ExposureConfig
	mu  sync.Mutex
	now time.Time
}

// NewSecretExposureRegistry builds an empty registry with the given limits.
func NewSecretExposureRegistry(cfg ExposureConfig) *SecretExposureRegistry {
	return &SecretExposureRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *SecretExposureRegistry) Config() ExposureConfig {
	return r.cfg
}

// SetNow moves the logical clock used for suppression expiry.
func (r *SecretExposureRegistry) SetNow(now time.Time) {
}

// Report records one scanner finding and merges it by fingerprint.
func (r *SecretExposureRegistry) Report(f Finding) (Exposure, error) {
	return Exposure{}, errNotImplemented
}

// Lookup returns one exposure by fingerprint.
func (r *SecretExposureRegistry) Lookup(fingerprint string) (Exposure, bool) {
	return Exposure{}, false
}

// Locations returns the recorded locations of one fingerprint.
func (r *SecretExposureRegistry) Locations(fingerprint string) []Location {
	return nil
}

// Verify applies one evidence-backed conclusion to an exposure.
func (r *SecretExposureRegistry) Verify(fingerprint string, v Verification) (Exposure, error) {
	return Exposure{}, errNotImplemented
}

// Revoke marks one verified exposure as revoked.
func (r *SecretExposureRegistry) Revoke(fingerprint string) (Exposure, error) {
	return Exposure{}, errNotImplemented
}

// Suppress registers one path-prefix suppression with an absolute expiry.
func (r *SecretExposureRegistry) Suppress(s Suppression) error {
	return errNotImplemented
}

// RemoveSuppression removes one suppression by identifier.
func (r *SecretExposureRegistry) RemoveSuppression(id string) error {
	return errNotImplemented
}

// ActiveFindings lists open or verified exposures with a visible location.
func (r *SecretExposureRegistry) ActiveFindings() []Exposure {
	return nil
}

// SweepExpired removes suppressions whose absolute expiry has passed.
func (r *SecretExposureRegistry) SweepExpired() int {
	return 0
}

// Snapshot exports exposures, suppressions and counters.
func (r *SecretExposureRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *SecretExposureRegistry) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports registry counters.
func (r *SecretExposureRegistry) Stats() ExposureStats {
	return ExposureStats{}
}
