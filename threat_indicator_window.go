package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the indicator window.
var (
	ErrInvalidIndicator   = errors.New("invalid threat indicator")
	ErrInvalidObservation = errors.New("invalid observation")
	ErrRevisionStale      = errors.New("indicator revision is stale")
	ErrAlreadyWithdrawn   = errors.New("indicator revision already withdrawn")
	ErrIndicatorLimit     = errors.New("active indicator limit reached")
	ErrInvalidSuppression = errors.New("invalid suppression scope")
	ErrBadSnapshot        = errors.New("malformed indicator snapshot")
)

// Indicator status values.
const (
	IndicatorActive    = "active"
	IndicatorWithdrawn = "withdrawn"
	IndicatorExpired   = "expired"
)

// IndicatorConfig carries the matching budgets and the retention horizon.
type IndicatorConfig struct {
	MaxActive                int
	MaxMatchesPerObservation int
	MaxHitsPerIndicator      int
	Retention                time.Duration
}

// Indicator is one threat indicator revision submitted for registration.
type Indicator struct {
	ID         string
	Revision   int
	Kind       string
	Value      string
	Confidence int
	ValidFrom  time.Time
	ValidUntil time.Time
	Tenant     string
	Hosts      []string
}

// IndicatorRecord is the stored state of one indicator revision.
type IndicatorRecord struct {
	ID         string
	Revision   int
	Kind       string
	Value      string
	Confidence int
	ValidFrom  time.Time
	ValidUntil time.Time
	Tenant     string
	Hosts      []string
	Status     string
	Hits       int
}

// Observation is one telemetry event evaluated against active indicators.
type Observation struct {
	Host       string
	Tenant     string
	Kind       string
	Value      string
	ObservedAt time.Time
}

// IndicatorMatch is one accepted indicator hit for an observation.
type IndicatorMatch struct {
	IndicatorID string
	Revision    int
	Kind        string
	Value       string
	Confidence  int
	ObservedAt  time.Time
}

// Suppression is a host or tenant scoped allowlist entry.
type Suppression struct {
	Host      string
	Tenant    string
	Kind      string
	Reason    string
	ExpiresAt time.Time
}

// IndicatorStats summarises the window counters.
type IndicatorStats struct {
	Registered   int
	Active       int
	Matches      int
	Suppressions int
	Truncated    int
}

// ThreatIndicatorWindow owns indicator revisions and their matching budgets.
type ThreatIndicatorWindow struct {
	cfg IndicatorConfig
	now time.Time
	mu  sync.Mutex
}

// NewThreatIndicatorWindow builds an empty window with the given budgets.
func NewThreatIndicatorWindow(cfg IndicatorConfig) *ThreatIndicatorWindow {
	return &ThreatIndicatorWindow{cfg: cfg}
}

// Config returns the budgets the window was built with.
func (w *ThreatIndicatorWindow) Config() IndicatorConfig {
	return w.cfg
}

// SetNow moves the module clock used for window decisions.
func (w *ThreatIndicatorWindow) SetNow(now time.Time) {
	w.now = now
}

// Register stores one indicator revision, replacing a lower revision.
func (w *ThreatIndicatorWindow) Register(ind Indicator) (IndicatorRecord, error) {
	return IndicatorRecord{}, errNotImplemented
}

// Withdraw marks one current indicator revision as withdrawn.
func (w *ThreatIndicatorWindow) Withdraw(indicatorID string, revision int) error {
	return errNotImplemented
}

// Lookup returns one indicator record located by indicator ID.
func (w *ThreatIndicatorWindow) Lookup(indicatorID string) (IndicatorRecord, bool) {
	return IndicatorRecord{}, false
}

// Match evaluates one observation against active indicators and suppressions.
func (w *ThreatIndicatorWindow) Match(obs Observation) ([]IndicatorMatch, error) {
	return nil, errNotImplemented
}

// Suppress registers one host or tenant scoped allowlist entry.
func (w *ThreatIndicatorWindow) Suppress(scope Suppression) error {
	return errNotImplemented
}

// ActiveCount returns the number of indicators valid at the module clock.
func (w *ThreatIndicatorWindow) ActiveCount() int {
	return 0
}

// MatchCount returns the accepted hit count of one indicator revision.
func (w *ThreatIndicatorWindow) MatchCount(indicatorID string) int {
	return 0
}

// SweepExpired removes expired and withdrawn records past retention.
func (w *ThreatIndicatorWindow) SweepExpired() int {
	return 0
}

// SuppressionCount returns the number of stored suppression entries.
func (w *ThreatIndicatorWindow) SuppressionCount() int {
	return 0
}

// Snapshot exports indicators, suppressions and hit counters.
func (w *ThreatIndicatorWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window state from a snapshot.
func (w *ThreatIndicatorWindow) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current window counters.
func (w *ThreatIndicatorWindow) Stats() IndicatorStats {
	return IndicatorStats{}
}
