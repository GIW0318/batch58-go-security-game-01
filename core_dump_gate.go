package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the crash dump gate.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrPolicyNotFound   = errors.New("dump policy not found")
	ErrPolicyDisabled   = errors.New("dump policy disabled")
	ErrQuotaExceeded    = errors.New("tenant dump quota exceeded")
	ErrConcurrencyLimit = errors.New("active dump limit reached")
	ErrDumpTooLarge     = errors.New("dump exceeds size limit")
	ErrGrantNotFound    = errors.New("dump grant not found")
	ErrGrantClosed      = errors.New("dump grant closed")
	ErrGrantExpired     = errors.New("dump grant expired")
	ErrBadSnapshot      = errors.New("malformed dump snapshot")
)

// Grant and record status values.
const (
	DumpActive    = "active"
	DumpCommitted = "committed"
	DumpAborted   = "aborted"
	DumpExpired   = "expired"
	DumpPurged    = "purged"
)

// DumpConfig carries the global dump limits and the default tenant budget.
type DumpConfig struct {
	MaxActivePerTenant int
	GrantTTL           time.Duration
	DefaultQuotaBytes  int64
}

// Policy is one workload dump policy.
type Policy struct {
	Workload string
	Enabled  bool
	Version  string
	MaxBytes int64
}

// Region is one memory region of the crashing process.
type Region struct {
	Name  string
	Class string
	Size  int64
}

// DumpRequest is one crash report asking for a dump grant.
type DumpRequest struct {
	Workload string
	Tenant   string
	PID      int
	Regions  []Region
}

// DumpGrant is the reservation returned before writing starts.
type DumpGrant struct {
	GrantID       string
	Workload      string
	Tenant        string
	ReservedBytes int64
	ExcludedBytes int64
	PolicyVersion string
	BeganAt       time.Time
	ExpiresAt     time.Time
}

// DumpRecord is the stored grant state.
type DumpRecord struct {
	GrantID        string
	Workload       string
	Tenant         string
	ReservedBytes  int64
	CommittedBytes int64
	ExcludedBytes  int64
	PolicyVersion  string
	Status         string
	Checksum       string
	BeganAt        time.Time
	ExpiresAt      time.Time
	CommittedAt    time.Time
}

// CoreDumpGate decides which crash reports may write a dump and accounts the
// disk budget per tenant.
type CoreDumpGate struct {
	cfg DumpConfig
	now time.Time
	mu  sync.Mutex
}

// NewCoreDumpGate builds an empty gate.
func NewCoreDumpGate(cfg DumpConfig) *CoreDumpGate {
	return &CoreDumpGate{cfg: cfg}
}

// Config returns the configuration the gate was built with.
func (g *CoreDumpGate) Config() DumpConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (g *CoreDumpGate) SetNow(now time.Time) {
	g.now = now
}

// SetPolicy installs or replaces one workload policy.
func (g *CoreDumpGate) SetPolicy(p Policy) error {
	return errNotImplemented
}

// SetTenantQuota sets the disk budget of one tenant.
func (g *CoreDumpGate) SetTenantQuota(tenant string, bytes int64) error {
	return errNotImplemented
}

// BeginDump validates a crash report and reserves budget.
func (g *CoreDumpGate) BeginDump(req DumpRequest) (DumpGrant, error) {
	return DumpGrant{}, errNotImplemented
}

// CommitDump records the written size and settles the reservation.
func (g *CoreDumpGate) CommitDump(grantID, checksum string, size int64) (DumpRecord, error) {
	return DumpRecord{}, errNotImplemented
}

// AbortDump releases an active reservation.
func (g *CoreDumpGate) AbortDump(grantID string) (bool, error) {
	return false, errNotImplemented
}

// PurgeDump frees the committed bytes of one dump record.
func (g *CoreDumpGate) PurgeDump(grantID string) (int64, bool) {
	return 0, false
}

// SweepExpired expires stale active grants and releases their reservations.
func (g *CoreDumpGate) SweepExpired() int {
	return 0
}

// Lookup returns one dump record.
func (g *CoreDumpGate) Lookup(grantID string) (DumpRecord, bool) {
	return DumpRecord{}, false
}

// QuotaUsed returns the reserved plus committed bytes of one tenant.
func (g *CoreDumpGate) QuotaUsed(tenant string) int64 {
	return 0
}

// ActiveCount returns the active grants of one tenant.
func (g *CoreDumpGate) ActiveCount(tenant string) int {
	return 0
}

// Snapshot exports policies, budgets, grants and the grant sequence.
func (g *CoreDumpGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *CoreDumpGate) Restore(data []byte) error {
	return errNotImplemented
}
