package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the takeover watch.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrProviderExists = errors.New("provider already registered")
	ErrClaimShortened = errors.New("claim expiry cannot be shortened")
	ErrNotActionable  = errors.New("finding is not actionable")
	ErrBadSnapshot    = errors.New("malformed watch snapshot")
)

// Finding status values.
const (
	FindingSafe     = "safe"
	FindingUnknown  = "unknown"
	FindingDangling = "dangling"
	FindingTakeover = "takeover"
)

// Finding severity values.
const (
	SeverityNone   = "none"
	SeverityMedium = "medium"
	SeverityHigh   = "high"
)

// WatchConfig carries the upper bound for ownership claims.
type WatchConfig struct {
	MaxClaimWindow time.Duration
}

// ProviderProfile describes one third-party hosting provider.
type ProviderProfile struct {
	Suffix      string
	Claimable   bool
	Fingerprint string
	Active      bool
}

// DNSObservation is one resolved observation round for a hostname.
type DNSObservation struct {
	Name            string
	Round           uint64
	CNAME           string
	Address         string
	HTTPStatus      int
	BodyFingerprint string
}

// Finding is the stored conclusion for one hostname.
type Finding struct {
	Name           string
	Round          uint64
	Status         string
	Provider       string
	Target         string
	Address        string
	EvidenceDigest string
	ObservedAt     time.Time
	Severity       string
	Acknowledged   bool
	AckExpiresAt   time.Time
}

// SubdomainTakeoverWatch classifies hostnames that point at third-party
// endpoints and tracks ownership claims and acknowledgements.
type SubdomainTakeoverWatch struct {
	cfg WatchConfig
	now time.Time
	mu  sync.Mutex
}

// NewSubdomainTakeoverWatch builds an empty watch.
func NewSubdomainTakeoverWatch(cfg WatchConfig) *SubdomainTakeoverWatch {
	return &SubdomainTakeoverWatch{cfg: cfg}
}

// Config returns the configuration the watch was built with.
func (w *SubdomainTakeoverWatch) Config() WatchConfig {
	return w.cfg
}

// SetNow moves the module clock used for claims and acknowledgements.
func (w *SubdomainTakeoverWatch) SetNow(now time.Time) {
	w.now = now
}

// RegisterProvider installs one provider profile.
func (w *SubdomainTakeoverWatch) RegisterProvider(p ProviderProfile) error {
	return errNotImplemented
}

// ClaimTarget records that the organization still owns a target.
func (w *SubdomainTakeoverWatch) ClaimTarget(target string, until time.Time) error {
	return errNotImplemented
}

// Observe applies one DNS observation round and returns the conclusion.
func (w *SubdomainTakeoverWatch) Observe(obs DNSObservation) (Finding, error) {
	return Finding{}, errNotImplemented
}

// Inspect returns the stored finding for one hostname.
func (w *SubdomainTakeoverWatch) Inspect(name string) (Finding, bool) {
	return Finding{}, false
}

// Acknowledge suppresses alerting for one finding until an absolute time.
func (w *SubdomainTakeoverWatch) Acknowledge(name string, until time.Time) (bool, error) {
	return false, errNotImplemented
}

// ReleaseAck clears the acknowledgement of one finding.
func (w *SubdomainTakeoverWatch) ReleaseAck(name string) bool {
	return false
}

// SweepExpired removes expired claims and acknowledgements.
func (w *SubdomainTakeoverWatch) SweepExpired() int {
	return 0
}

// ListFindings returns every finding sorted by hostname.
func (w *SubdomainTakeoverWatch) ListFindings() []Finding {
	return nil
}

// FindingCount returns how many findings carry one status.
func (w *SubdomainTakeoverWatch) FindingCount(status string) int {
	return 0
}

// Snapshot exports providers, claims, findings and observation rounds.
func (w *SubdomainTakeoverWatch) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole watch state from a snapshot.
func (w *SubdomainTakeoverWatch) Restore(data []byte) error {
	return errNotImplemented
}
