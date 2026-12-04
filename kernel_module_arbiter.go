package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Sentinel errors reported by the kernel module arbiter.
var (
	ErrInvalidRequest    = errors.New("invalid module request")
	ErrUntrustedSigner   = errors.New("untrusted module signer")
	ErrSignatureStale    = errors.New("module signature outside validity")
	ErrModuleLoaded      = errors.New("module already loaded")
	ErrModuleNotFound    = errors.New("module not loaded")
	ErrDependencyMissing = errors.New("module dependency not loaded")
	ErrDependencyCycle   = errors.New("module dependency cycle")
	ErrDependencyDepth   = errors.New("module dependency depth exceeded")
	ErrApprovalNotFound  = errors.New("module approval not found")
	ErrApprovalExpired   = errors.New("module approval expired")
	ErrModuleInUse       = errors.New("module still in use")
	ErrDependentLoaded   = errors.New("module has loaded dependents")
	ErrLeaseStale        = errors.New("module lease is stale")
	ErrCapacity          = errors.New("loaded module limit reached")
	ErrBadSnapshot       = errors.New("malformed module snapshot")
)

// Decision status values.
const (
	DecisionApproved  = "approved"
	DecisionDiscarded = "discarded"
)

// ModuleArbiterConfig carries the hard limits and the approval lifetime.
type ModuleArbiterConfig struct {
	MaxLoaded          int
	ApprovalTTL        time.Duration
	MaxDependencyDepth int
	TrustedSigners     []string
}

// ModuleRequest is one module load request awaiting validation.
type ModuleRequest struct {
	Name       string
	Version    string
	DependsOn  []string
	Parameters map[string]string
	Signature  string
	Signer     string
	SignedAt   time.Time
}

// ModuleDecision is the approval produced for a validated request.
type ModuleDecision struct {
	Name       string
	Status     string
	Requires   []string
	ApprovedAt time.Time
	ExpiresAt  time.Time
}

// ModuleRecord is one loaded module kept by the arbiter.
type ModuleRecord struct {
	Name       string
	Version    string
	DependsOn  []string
	Parameters map[string]string
	Signer     string
	Generation uint64
	LoadedAt   time.Time
	Uses       int
}

// ModuleLease is one outstanding use of a loaded module.
type ModuleLease struct {
	LeaseID    string
	Module     string
	Generation uint64
	AcquiredAt time.Time
}

// ModuleStats summarises the arbiter state.
type ModuleStats struct {
	Loaded    int
	Approvals int
	Leases    int
}

const (
	snapshotFormat  = "gsb/kernel-module-arbiter"
	snapshotVersion = 1
)

// approval is the single consumable approval slot of one module.
type approval struct {
	req        ModuleRequest
	approvedAt time.Time
	expiresAt  time.Time
}

// moduleEntry keeps the authoritative loaded record of one module.
type moduleEntry struct {
	record ModuleRecord
}

// leaseRecord is one outstanding use lease bound to a module generation.
type leaseRecord struct {
	id         string
	module     string
	generation uint64
	acquiredAt time.Time
}

// snapshotEnvelope is the versioned, checksummed on-disk representation.
type snapshotEnvelope struct {
	Format   string        `json:"format"`
	Version  int           `json:"version"`
	Checksum string        `json:"checksum"`
	State    snapshotState `json:"state"`
}

type snapshotState struct {
	GenSeq    map[string]uint64  `json:"gen_seq"`
	LeaseSeq  uint64             `json:"lease_seq"`
	Modules   []snapshotModule   `json:"modules"`
	Approvals []snapshotApproval `json:"approvals"`
	Leases    []snapshotLease    `json:"leases"`
}

type snapshotModule struct {
	Name       string            `json:"name"`
	Version    string            `json:"version"`
	DependsOn  []string          `json:"depends_on"`
	Parameters map[string]string `json:"parameters"`
	Signer     string            `json:"signer"`
	Generation uint64            `json:"generation"`
	LoadedAt   time.Time         `json:"loaded_at"`
	Uses       int               `json:"uses"`
}

type snapshotApproval struct {
	Name       string            `json:"name"`
	Version    string            `json:"version"`
	DependsOn  []string          `json:"depends_on"`
	Parameters map[string]string `json:"parameters"`
	Signature  string            `json:"signature"`
	Signer     string            `json:"signer"`
	SignedAt   time.Time         `json:"signed_at"`
	ApprovedAt time.Time         `json:"approved_at"`
	ExpiresAt  time.Time         `json:"expires_at"`
}

type snapshotLease struct {
	ID         string    `json:"id"`
	Module     string    `json:"module"`
	Generation uint64    `json:"generation"`
	AcquiredAt time.Time `json:"acquired_at"`
}

// KernelModuleArbiter owns module approvals, loaded generation records and
// use leases for one node. All state is guarded by mu; every public method
// takes the lock so approval consumption and module loading are atomic.
type KernelModuleArbiter struct {
	cfg       ModuleArbiterConfig
	now       time.Time
	mu        sync.Mutex
	approvals map[string]*approval
	modules   map[string]*moduleEntry
	leases    map[string]*leaseRecord
	genSeq    map[string]uint64
	leaseSeq  uint64
}

// NewKernelModuleArbiter builds an empty arbiter with the given limits.
func NewKernelModuleArbiter(cfg ModuleArbiterConfig) *KernelModuleArbiter {
	copied := cfg
	copied.TrustedSigners = cloneStrings(cfg.TrustedSigners)
	return &KernelModuleArbiter{
		cfg:       copied,
		approvals: make(map[string]*approval),
		modules:   make(map[string]*moduleEntry),
		leases:    make(map[string]*leaseRecord),
		genSeq:    make(map[string]uint64),
	}
}

// Config returns the limits the arbiter was built with.
func (a *KernelModuleArbiter) Config() ModuleArbiterConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.cfg
	out.TrustedSigners = cloneStrings(a.cfg.TrustedSigners)
	return out
}

// SetNow moves the module clock used for approval decisions. Time is never
// read from the system clock inside the arbiter.
func (a *KernelModuleArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// Request validates one module request and produces its single pending
// approval. A module has at most one pending approval; a new request for the
// same name replaces the previous one.
func (a *KernelModuleArbiter) Request(req ModuleRequest) (ModuleDecision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.Name == "" || req.Version == "" || req.Signature == "" || req.Signer == "" {
		return ModuleDecision{}, ErrInvalidRequest
	}
	if !a.trustedSignerLocked(req.Signer) {
		return ModuleDecision{}, ErrUntrustedSigner
	}
	now := a.now
	if req.SignedAt.After(now) || now.Sub(req.SignedAt) > a.cfg.ApprovalTTL {
		return ModuleDecision{}, ErrSignatureStale
	}
	if _, loaded := a.modules[req.Name]; loaded {
		return ModuleDecision{}, ErrModuleLoaded
	}
	if err := a.checkDependencyGraphLocked(req.Name, req.DependsOn); err != nil {
		return ModuleDecision{}, err
	}

	approvedAt := now
	expiresAt := now.Add(a.cfg.ApprovalTTL)
	a.approvals[req.Name] = &approval{
		req:        cloneRequest(req),
		approvedAt: approvedAt,
		expiresAt:  expiresAt,
	}
	return ModuleDecision{
		Name:       req.Name,
		Status:     DecisionApproved,
		Requires:   cloneStrings(req.DependsOn),
		ApprovedAt: approvedAt,
		ExpiresAt:  expiresAt,
	}, nil
}

// Commit consumes the current approval of name and atomically loads the
// module. The approval is only removed on success; rejected commits keep it.
func (a *KernelModuleArbiter) Commit(name string) (ModuleRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	// A concurrent winner (or a previous successful commit) already loaded
	// the module; every later commit loses the single-winner race.
	if _, loaded := a.modules[name]; loaded {
		return ModuleRecord{}, ErrModuleLoaded
	}
	ap, ok := a.approvals[name]
	if !ok {
		return ModuleRecord{}, ErrApprovalNotFound
	}
	if !a.now.Before(ap.expiresAt) {
		return ModuleRecord{}, ErrApprovalExpired
	}
	for _, dep := range ap.req.DependsOn {
		if _, ok := a.modules[dep]; !ok {
			return ModuleRecord{}, ErrDependencyMissing
		}
	}
	if len(a.modules) >= a.cfg.MaxLoaded {
		return ModuleRecord{}, ErrCapacity
	}

	generation := a.genSeq[name] + 1
	a.genSeq[name] = generation
	record := ModuleRecord{
		Name:       ap.req.Name,
		Version:    ap.req.Version,
		DependsOn:  cloneStrings(ap.req.DependsOn),
		Parameters: cloneStringMap(ap.req.Parameters),
		Signer:     ap.req.Signer,
		Generation: generation,
		LoadedAt:   a.now,
		Uses:       0,
	}
	a.modules[name] = &moduleEntry{record: record}
	delete(a.approvals, name)
	return cloneRecord(record), nil
}

// Discard removes the current pending approval of one module.
func (a *KernelModuleArbiter) Discard(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.approvals[name]; !ok {
		return ErrApprovalNotFound
	}
	delete(a.approvals, name)
	return nil
}

// Unload removes one loaded module when no lease or loaded dependent blocks it.
func (a *KernelModuleArbiter) Unload(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.modules[name]; !ok {
		return ErrModuleNotFound
	}
	for _, lease := range a.leases {
		if lease.module == name {
			return ErrModuleInUse
		}
	}
	for dependentName, entry := range a.modules {
		if dependentName == name {
			continue
		}
		for _, dep := range entry.record.DependsOn {
			if dep == name {
				return ErrDependentLoaded
			}
		}
	}
	delete(a.modules, name)
	for leaseID, lease := range a.leases {
		if lease.module == name {
			delete(a.leases, leaseID)
		}
	}
	return nil
}

// Lookup returns one loaded module record by name as an independent copy.
func (a *KernelModuleArbiter) Lookup(name string) (ModuleRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.modules[name]
	if !ok {
		return ModuleRecord{}, false
	}
	return cloneRecord(entry.record), true
}

// LoadedModules returns every loaded module ordered by name as copies.
func (a *KernelModuleArbiter) LoadedModules() []ModuleRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	names := make([]string, 0, len(a.modules))
	for name := range a.modules {
		names = append(names, name)
	}
	sort.Strings(names)
	records := make([]ModuleRecord, 0, len(names))
	for _, name := range names {
		records = append(records, cloneRecord(a.modules[name].record))
	}
	return records
}

// AcquireUse issues a lease bound to the current generation of a loaded
// module and increments its use count.
func (a *KernelModuleArbiter) AcquireUse(name string) (ModuleLease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.modules[name]
	if !ok {
		return ModuleLease{}, ErrModuleNotFound
	}
	a.leaseSeq++
	lease := &leaseRecord{
		id:         fmt.Sprintf("lease-%d", a.leaseSeq),
		module:     name,
		generation: entry.record.Generation,
		acquiredAt: a.now,
	}
	a.leases[lease.id] = lease
	entry.record.Uses++
	return ModuleLease{
		LeaseID:    lease.id,
		Module:     lease.module,
		Generation: lease.generation,
		AcquiredAt: lease.acquiredAt,
	}, nil
}

// ReleaseUse releases one outstanding lease. Unknown, repeated or
// generation-mismatched leases are rejected without touching counts.
func (a *KernelModuleArbiter) ReleaseUse(leaseID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	lease, ok := a.leases[leaseID]
	if !ok {
		return ErrLeaseStale
	}
	entry, ok := a.modules[lease.module]
	if !ok || entry.record.Generation != lease.generation {
		return ErrLeaseStale
	}
	delete(a.leases, leaseID)
	if entry.record.Uses > 0 {
		entry.record.Uses--
	}
	return nil
}

// InUseCount returns the number of outstanding leases of one module.
func (a *KernelModuleArbiter) InUseCount(name string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, lease := range a.leases {
		if lease.module == name {
			count++
		}
	}
	return count
}

// ApprovalCount returns the number of current pending approval slots.
func (a *KernelModuleArbiter) ApprovalCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.approvals)
}

// LoadedCount returns the number of loaded modules.
func (a *KernelModuleArbiter) LoadedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.modules)
}

// Snapshot exports loaded records, outstanding leases, pending approvals
// with absolute expiry times and the generation/lease sequences.
func (a *KernelModuleArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := snapshotState{
		GenSeq:   cloneUint64Map(a.genSeq),
		LeaseSeq: a.leaseSeq,
	}

	moduleNames := make([]string, 0, len(a.modules))
	for name := range a.modules {
		moduleNames = append(moduleNames, name)
	}
	sort.Strings(moduleNames)
	for _, name := range moduleNames {
		record := a.modules[name].record
		state.Modules = append(state.Modules, snapshotModule{
			Name:       record.Name,
			Version:    record.Version,
			DependsOn:  cloneStrings(record.DependsOn),
			Parameters: cloneStringMap(record.Parameters),
			Signer:     record.Signer,
			Generation: record.Generation,
			LoadedAt:   record.LoadedAt,
			Uses:       record.Uses,
		})
	}

	approvalNames := make([]string, 0, len(a.approvals))
	for name := range a.approvals {
		approvalNames = append(approvalNames, name)
	}
	sort.Strings(approvalNames)
	for _, name := range approvalNames {
		approval := a.approvals[name]
		req := approval.req
		state.Approvals = append(state.Approvals, snapshotApproval{
			Name:       req.Name,
			Version:    req.Version,
			DependsOn:  cloneStrings(req.DependsOn),
			Parameters: cloneStringMap(req.Parameters),
			Signature:  req.Signature,
			Signer:     req.Signer,
			SignedAt:   req.SignedAt,
			ApprovedAt: approval.approvedAt,
			ExpiresAt:  approval.expiresAt,
		})
	}

	leaseIDs := make([]string, 0, len(a.leases))
	for id := range a.leases {
		leaseIDs = append(leaseIDs, id)
	}
	sort.Strings(leaseIDs)
	for _, id := range leaseIDs {
		lease := a.leases[id]
		state.Leases = append(state.Leases, snapshotLease{
			ID:         lease.id,
			Module:     lease.module,
			Generation: lease.generation,
			AcquiredAt: lease.acquiredAt,
		})
	}

	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateBytes)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    state,
	}
	return json.Marshal(envelope)
}

// Restore validates the payload into fresh state and only then performs a
// whole-state replacement. Any malformed or inconsistent payload leaves the
// current arbiter state untouched and returns ErrBadSnapshot.
func (a *KernelModuleArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	stateBytes, err := json.Marshal(envelope.State)
	if err != nil {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(stateBytes)
	if hex.EncodeToString(sum[:]) != envelope.Checksum {
		return ErrBadSnapshot
	}

	modules := make(map[string]*moduleEntry, len(envelope.State.Modules))
	for _, item := range envelope.State.Modules {
		if item.Name == "" || item.Generation == 0 {
			return ErrBadSnapshot
		}
		if _, exists := modules[item.Name]; exists {
			return ErrBadSnapshot
		}
		modules[item.Name] = &moduleEntry{record: ModuleRecord{
			Name:       item.Name,
			Version:    item.Version,
			DependsOn:  cloneStrings(item.DependsOn),
			Parameters: cloneStringMap(item.Parameters),
			Signer:     item.Signer,
			Generation: item.Generation,
			LoadedAt:   item.LoadedAt,
		}}
	}
	for _, entry := range modules {
		for _, dep := range entry.record.DependsOn {
			if _, ok := modules[dep]; !ok {
				return ErrBadSnapshot
			}
		}
	}

	approvals := make(map[string]*approval, len(envelope.State.Approvals))
	for _, item := range envelope.State.Approvals {
		if item.Name == "" {
			return ErrBadSnapshot
		}
		if _, exists := approvals[item.Name]; exists {
			return ErrBadSnapshot
		}
		approvals[item.Name] = &approval{
			req: ModuleRequest{
				Name:       item.Name,
				Version:    item.Version,
				DependsOn:  cloneStrings(item.DependsOn),
				Parameters: cloneStringMap(item.Parameters),
				Signature:  item.Signature,
				Signer:     item.Signer,
				SignedAt:   item.SignedAt,
			},
			approvedAt: item.ApprovedAt,
			expiresAt:  item.ExpiresAt,
		}
	}

	leases := make(map[string]*leaseRecord, len(envelope.State.Leases))
	for _, item := range envelope.State.Leases {
		if item.ID == "" || item.Module == "" {
			return ErrBadSnapshot
		}
		if _, exists := leases[item.ID]; exists {
			return ErrBadSnapshot
		}
		entry, ok := modules[item.Module]
		if !ok || entry.record.Generation != item.Generation {
			return ErrBadSnapshot
		}
		leases[item.ID] = &leaseRecord{
			id:         item.ID,
			module:     item.Module,
			generation: item.Generation,
			acquiredAt: item.AcquiredAt,
		}
		entry.record.Uses++
	}

	genSeq := make(map[string]uint64, len(envelope.State.GenSeq))
	for name, generation := range envelope.State.GenSeq {
		if name == "" {
			return ErrBadSnapshot
		}
		genSeq[name] = generation
	}
	for name, entry := range modules {
		if entry.record.Generation > genSeq[name] {
			genSeq[name] = entry.record.Generation
		}
	}

	a.modules = modules
	a.approvals = approvals
	a.leases = leases
	a.genSeq = genSeq
	a.leaseSeq = envelope.State.LeaseSeq
	return nil
}

// Stats returns the current arbiter counters.
func (a *KernelModuleArbiter) Stats() ModuleStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ModuleStats{
		Loaded:    len(a.modules),
		Approvals: len(a.approvals),
		Leases:    len(a.leases),
	}
}

// trustedSignerLocked reports whether signer is on the configured allowlist.
// The caller must hold a.mu.
func (a *KernelModuleArbiter) trustedSignerLocked(signer string) bool {
	for _, trusted := range a.cfg.TrustedSigners {
		if trusted == signer {
			return true
		}
	}
	return false
}

// checkDependencyGraphLocked validates the dependency closure of the
// prospective root request against loaded records and pending approvals.
// It rejects cycles (including chains returning to the root) and chains
// whose longest edge path exceeds MaxDependencyDepth. Unknown dependency
// names are leaves because their declarations are not available yet; the
// commit-time recheck enforces that every direct dependency is loaded.
// The caller must hold a.mu.
func (a *KernelModuleArbiter) checkDependencyGraphLocked(root string, rootDeps []string) error {
	const (
		colorOnStack = 1
		colorDone    = 2
	)
	color := map[string]int{root: colorOnStack}
	memo := make(map[string]int)

	var dependenciesOf func(name string) []string
	dependenciesOf = func(name string) []string {
		if name == root {
			return rootDeps
		}
		if entry, ok := a.modules[name]; ok {
			return entry.record.DependsOn
		}
		if pending, ok := a.approvals[name]; ok {
			return pending.req.DependsOn
		}
		return nil
	}

	var longestPath func(name string) (int, error)
	longestPath = func(name string) (int, error) {
		if color[name] == colorDone {
			return memo[name], nil
		}
		color[name] = colorOnStack
		best := 0
		for _, dep := range dependenciesOf(name) {
			if dep == name || color[dep] == colorOnStack {
				return 0, ErrDependencyCycle
			}
			depth, err := longestPath(dep)
			if err != nil {
				return 0, err
			}
			if candidate := depth + 1; candidate > best {
				best = candidate
			}
		}
		color[name] = colorDone
		memo[name] = best
		return best, nil
	}

	maxDepth, err := longestPath(root)
	if err != nil {
		return err
	}
	if maxDepth > a.cfg.MaxDependencyDepth {
		return ErrDependencyDepth
	}
	return nil
}

func cloneStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneUint64Map(in map[string]uint64) map[string]uint64 {
	out := make(map[string]uint64, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneRequest(req ModuleRequest) ModuleRequest {
	req.DependsOn = cloneStrings(req.DependsOn)
	req.Parameters = cloneStringMap(req.Parameters)
	return req
}

func cloneRecord(record ModuleRecord) ModuleRecord {
	record.DependsOn = cloneStrings(record.DependsOn)
	record.Parameters = cloneStringMap(record.Parameters)
	return record
}
