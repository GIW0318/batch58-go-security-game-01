package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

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
	cfg      DumpConfig
	now      time.Time
	mu       sync.Mutex
	policies map[string]Policy
	quotas   map[string]int64
	grants   map[string]DumpRecord
	seq      int64
}

// snapshotState is the on-disk form covering policies, budgets, grants and
// the grant identifier sequence.
type snapshotState struct {
	Policies map[string]Policy     `json:"policies"`
	Quotas   map[string]int64      `json:"quotas"`
	Grants   map[string]DumpRecord `json:"grants"`
	Seq      int64                 `json:"seq"`
}

// NewCoreDumpGate builds an empty gate.
func NewCoreDumpGate(cfg DumpConfig) *CoreDumpGate {
	return &CoreDumpGate{
		cfg:      cfg,
		policies: make(map[string]Policy),
		quotas:   make(map[string]int64),
		grants:   make(map[string]DumpRecord),
	}
}

// Config returns the configuration the gate was built with.
func (g *CoreDumpGate) Config() DumpConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (g *CoreDumpGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// SetPolicy installs or replaces one workload policy as a whole.
func (g *CoreDumpGate) SetPolicy(p Policy) error {
	if p.Workload == "" || p.Version == "" || p.MaxBytes < 0 {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.policies[p.Workload] = p
	return nil
}

// SetTenantQuota sets the disk budget of one tenant. Lowering the budget only
// affects later applications; reserved and committed bytes are never clawed
// back.
func (g *CoreDumpGate) SetTenantQuota(tenant string, bytes int64) error {
	if tenant == "" || bytes < 0 {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.quotas[tenant] = bytes
	return nil
}

// tenantQuota returns the configured budget or the default for a tenant.
// Caller must hold g.mu.
func (g *CoreDumpGate) tenantQuota(tenant string) int64 {
	if quota, ok := g.quotas[tenant]; ok {
		return quota
	}
	return g.cfg.DefaultQuotaBytes
}

// tenantUsage returns the active reservations plus committed bytes of a
// tenant. Purged tombstones are excluded. Caller must hold g.mu.
func (g *CoreDumpGate) tenantUsage(tenant string) int64 {
	var used int64
	for _, rec := range g.grants {
		if rec.Tenant != tenant {
			continue
		}
		switch rec.Status {
		case DumpActive:
			used += rec.ReservedBytes
		case DumpCommitted:
			used += rec.CommittedBytes
		}
	}
	return used
}

// activeCount returns the number of active grants of a tenant. Caller must
// hold g.mu.
func (g *CoreDumpGate) activeCount(tenant string) int {
	count := 0
	for _, rec := range g.grants {
		if rec.Tenant == tenant && rec.Status == DumpActive {
			count++
		}
	}
	return count
}

// BeginDump validates a crash report and reserves budget. Region accounting,
// the size limit and the tenant budget check happen atomically under one
// lock so concurrent applications cannot oversubscribe the last byte.
func (g *CoreDumpGate) BeginDump(req DumpRequest) (DumpGrant, error) {
	if req.Workload == "" || req.Tenant == "" || len(req.Regions) == 0 {
		return DumpGrant{}, ErrInvalidRequest
	}
	for _, region := range req.Regions {
		if region.Name == "" || region.Size < 0 {
			return DumpGrant{}, ErrInvalidRequest
		}
	}

	var reserved, excluded int64
	for _, region := range req.Regions {
		switch region.Class {
		case "secret", "credential":
			excluded += region.Size
		default:
			reserved += region.Size
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	policy, ok := g.policies[req.Workload]
	if !ok {
		return DumpGrant{}, ErrPolicyNotFound
	}
	if !policy.Enabled {
		return DumpGrant{}, ErrPolicyDisabled
	}
	if policy.MaxBytes > 0 && reserved > policy.MaxBytes {
		return DumpGrant{}, ErrDumpTooLarge
	}
	if g.activeCount(req.Tenant) >= g.cfg.MaxActivePerTenant {
		return DumpGrant{}, ErrConcurrencyLimit
	}
	if g.tenantUsage(req.Tenant)+reserved > g.tenantQuota(req.Tenant) {
		return DumpGrant{}, ErrQuotaExceeded
	}

	beganAt := g.now
	g.seq++
	rec := DumpRecord{
		GrantID:       fmt.Sprintf("dump-%d", g.seq),
		Workload:      req.Workload,
		Tenant:        req.Tenant,
		ReservedBytes: reserved,
		ExcludedBytes: excluded,
		PolicyVersion: policy.Version,
		Status:        DumpActive,
		BeganAt:       beganAt,
		ExpiresAt:     beganAt.Add(g.cfg.GrantTTL),
	}
	g.grants[rec.GrantID] = rec

	return DumpGrant{
		GrantID:       rec.GrantID,
		Workload:      rec.Workload,
		Tenant:        rec.Tenant,
		ReservedBytes: rec.ReservedBytes,
		ExcludedBytes: rec.ExcludedBytes,
		PolicyVersion: rec.PolicyVersion,
		BeganAt:       rec.BeganAt,
		ExpiresAt:     rec.ExpiresAt,
	}, nil
}

// CommitDump records the written size and settles the reservation. The
// snapshot taken at BeginDump (policy version, reserved and excluded bytes)
// is authoritative; policies changed afterwards are never read here.
func (g *CoreDumpGate) CommitDump(grantID, checksum string, size int64) (DumpRecord, error) {
	if checksum == "" {
		return DumpRecord{}, ErrInvalidRequest
	}
	if size < 0 {
		return DumpRecord{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.grants[grantID]
	if !ok {
		return DumpRecord{}, ErrGrantNotFound
	}
	if rec.Status != DumpActive {
		return DumpRecord{}, ErrGrantClosed
	}
	if !g.now.Before(rec.ExpiresAt) {
		rec.Status = DumpExpired
		g.grants[grantID] = rec
		return DumpRecord{}, ErrGrantExpired
	}
	if size > rec.ReservedBytes {
		return DumpRecord{}, ErrDumpTooLarge
	}

	rec.Status = DumpCommitted
	rec.CommittedBytes = size
	rec.Checksum = checksum
	rec.CommittedAt = g.now
	g.grants[grantID] = rec
	return rec, nil
}

// AbortDump releases an active reservation. It only affects active grants and
// is idempotent for every other state.
func (g *CoreDumpGate) AbortDump(grantID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.grants[grantID]
	if !ok {
		return false, ErrGrantNotFound
	}
	if rec.Status != DumpActive {
		return false, nil
	}
	rec.Status = DumpAborted
	g.grants[grantID] = rec
	return true, nil
}

// PurgeDump frees the committed bytes of one dump record. A purged record is
// kept as a tombstone and is never counted against the tenant again.
func (g *CoreDumpGate) PurgeDump(grantID string) (int64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.grants[grantID]
	if !ok || rec.Status != DumpCommitted {
		return 0, false
	}
	freed := rec.CommittedBytes
	rec.Status = DumpPurged
	g.grants[grantID] = rec
	return freed, true
}

// SweepExpired expires stale active grants and releases their reservations.
// Only active grants are touched, so repeated sweeps return zero.
func (g *CoreDumpGate) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	expired := 0
	for id, rec := range g.grants {
		if rec.Status != DumpActive || g.now.Before(rec.ExpiresAt) {
			continue
		}
		rec.Status = DumpExpired
		g.grants[id] = rec
		expired++
	}
	return expired
}

// Lookup returns one dump record.
func (g *CoreDumpGate) Lookup(grantID string) (DumpRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec, ok := g.grants[grantID]
	return rec, ok
}

// QuotaUsed returns the reserved plus committed bytes of one tenant.
func (g *CoreDumpGate) QuotaUsed(tenant string) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tenantUsage(tenant)
}

// ActiveCount returns the active grants of one tenant.
func (g *CoreDumpGate) ActiveCount(tenant string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.activeCount(tenant)
}

// Snapshot exports policies, budgets, grants and the grant sequence.
func (g *CoreDumpGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := snapshotState{
		Policies: make(map[string]Policy, len(g.policies)),
		Quotas:   make(map[string]int64, len(g.quotas)),
		Grants:   make(map[string]DumpRecord, len(g.grants)),
		Seq:      g.seq,
	}
	for workload, policy := range g.policies {
		state.Policies[workload] = policy
	}
	for tenant, quota := range g.quotas {
		state.Quotas[tenant] = quota
	}
	for id, rec := range g.grants {
		state.Grants[id] = rec
	}

	data, err := json.Marshal(&state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole gate state from a snapshot. Empty or malformed
// payloads return ErrBadSnapshot and leave the existing state untouched.
func (g *CoreDumpGate) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Policies == nil {
		state.Policies = make(map[string]Policy)
	}
	if state.Quotas == nil {
		state.Quotas = make(map[string]int64)
	}
	if state.Grants == nil {
		state.Grants = make(map[string]DumpRecord)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.policies = state.Policies
	g.quotas = state.Quotas
	g.grants = state.Grants
	g.seq = state.Seq
	return nil
}
