package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the module guard.
var (
	ErrInvalidSpec       = errors.New("invalid module spec")
	ErrDependencyMissing = errors.New("module dependency missing")
	ErrDependencyCycle   = errors.New("module dependency cycle")
	ErrUntrustedSigner   = errors.New("module signer not trusted")
	ErrMagicMismatch     = errors.New("module version magic mismatch")
	ErrAlreadyLoaded     = errors.New("module already loaded")
	ErrModuleBudget      = errors.New("module count budget exceeded")
	ErrNotLoaded         = errors.New("module not loaded")
	ErrInUse             = errors.New("module still in use")
	ErrRefUnderflow      = errors.New("module reference underflow")
	ErrBadSnapshot       = errors.New("malformed module guard snapshot")
)

// Module load state values.
const (
	ModuleLoaded = "loaded"

	snapshotFormat  = "gsb/batch58-go-safety-sys-07/kernel-module-load-guard"
	snapshotVersion = 1
)

// ModuleGuardConfig carries the hard limits and the trust policy.
type ModuleGuardConfig struct {
	MaxModules      int
	MaxDependencies int
	RequiredMagic   uint32
	TrustedSigners  []string
}

// ModuleSpec is one module presented for loading.
type ModuleSpec struct {
	Name         string
	Version      uint32
	Magic        uint32
	Signer       string
	Signature    string
	Dependencies []string
	Force        bool
	ForceReason  string
}

// ModuleState is the readable state of one loaded module.
type ModuleState struct {
	Name         string
	Version      uint32
	Signer       string
	State        string
	Tainted      bool
	TaintReason  string
	RefCount     int
	Dependencies []string
}

// LoadReport describes the order in which one load call was applied.
type LoadReport struct {
	Order      []string
	Generation int
}

// GuardStats is a point-in-time summary of the ledger.
type GuardStats struct {
	Loaded        int
	Tainted       int
	References    int
	Generation    int
	RejectedLoads int
}

type moduleEntry struct {
	Name         string
	Version      uint32
	Signer       string
	Signature    string
	Magic        uint32
	Tainted      bool
	TaintReason  string
	RefCount     int
	Dependencies []string
}

type taintRecord struct {
	Reason string `json:"reason"`
}

type snapshotModule struct {
	Name         string   `json:"name"`
	Version      uint32   `json:"version"`
	Signer       string   `json:"signer"`
	Signature    string   `json:"signature,omitempty"`
	Magic        uint32   `json:"magic,omitempty"`
	Tainted      bool     `json:"tainted"`
	TaintReason  string   `json:"taint_reason,omitempty"`
	RefCount     int      `json:"ref_count"`
	Dependencies []string `json:"dependencies"`
}

type snapshotTaintRecord struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type snapshotPayload struct {
	Format        string                `json:"format"`
	Version       int                   `json:"version"`
	Modules       []snapshotModule      `json:"modules"`
	TaintRecords  []snapshotTaintRecord `json:"taint_records"`
	Generation    int                   `json:"generation"`
	RejectedLoads int                   `json:"rejected_loads"`
}

// KernelModuleLoadGuard owns the loaded module set, its dependency graph,
// reference counts and the sticky taint ledger.
type KernelModuleLoadGuard struct {
	cfg          ModuleGuardConfig
	trusted      map[string]struct{}
	mu           sync.Mutex
	loaded       map[string]*moduleEntry
	taintRecords map[string]taintRecord
	generation   int
	rejected     int
}

// NewKernelModuleLoadGuard builds an empty ledger with the given policy.
func NewKernelModuleLoadGuard(cfg ModuleGuardConfig) *KernelModuleLoadGuard {
	cfg.TrustedSigners = cloneStrings(cfg.TrustedSigners)
	trusted := make(map[string]struct{}, len(cfg.TrustedSigners))
	for _, signer := range cfg.TrustedSigners {
		trusted[signer] = struct{}{}
	}

	return &KernelModuleLoadGuard{
		cfg:          cfg,
		trusted:      trusted,
		loaded:       make(map[string]*moduleEntry),
		taintRecords: make(map[string]taintRecord),
	}
}

// Config returns the policy the ledger was built with.
func (l *KernelModuleLoadGuard) Config() ModuleGuardConfig {
	l.mu.Lock()
	defer l.mu.Unlock()

	cfg := l.cfg
	cfg.TrustedSigners = cloneStrings(l.cfg.TrustedSigners)
	return cfg
}

// LoadBatch validates and loads one set of modules as a single step.
func (l *KernelModuleLoadGuard) LoadBatch(specs []ModuleSpec) (LoadReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	report, err := l.loadBatchLocked(specs)
	if err != nil {
		l.rejected++
		return LoadReport{}, err
	}
	return report, nil
}

func (l *KernelModuleLoadGuard) loadBatchLocked(specs []ModuleSpec) (LoadReport, error) {
	copiedSpecs := make([]ModuleSpec, len(specs))
	for i, spec := range specs {
		spec.Dependencies = cloneStrings(spec.Dependencies)
		copiedSpecs[i] = spec
	}
	specs = copiedSpecs

	if len(specs) == 0 {
		l.generation++
		return LoadReport{Order: []string{}, Generation: l.generation}, nil
	}

	batch := make(map[string]ModuleSpec, len(specs))
	for _, spec := range specs {
		if spec.Name == "" || spec.Version == 0 {
			return LoadReport{}, ErrInvalidSpec
		}
		if len(spec.Dependencies) > l.cfg.MaxDependencies {
			return LoadReport{}, ErrInvalidSpec
		}
		for _, dependency := range spec.Dependencies {
			if dependency == "" {
				return LoadReport{}, ErrInvalidSpec
			}
		}
		if _, exists := batch[spec.Name]; exists {
			return LoadReport{}, ErrInvalidSpec
		}
		batch[spec.Name] = spec
	}

	for name := range batch {
		if _, exists := l.loaded[name]; exists {
			return LoadReport{}, ErrAlreadyLoaded
		}
	}

	if l.cfg.MaxModules > 0 && len(l.loaded)+len(batch) > l.cfg.MaxModules {
		return LoadReport{}, ErrModuleBudget
	}

	for _, spec := range specs {
		if !spec.Force {
			if _, trusted := l.trusted[spec.Signer]; !trusted {
				return LoadReport{}, ErrUntrustedSigner
			}
		}
		if spec.Magic != l.cfg.RequiredMagic {
			return LoadReport{}, ErrMagicMismatch
		}
		for _, dependency := range spec.Dependencies {
			if _, inBatch := batch[dependency]; inBatch {
				continue
			}
			if _, loaded := l.loaded[dependency]; !loaded {
				return LoadReport{}, ErrDependencyMissing
			}
		}
	}

	order, err := batchLoadOrder(batch)
	if err != nil {
		return LoadReport{}, err
	}

	planned := make(map[string]*moduleEntry, len(batch))
	for _, name := range order {
		spec := batch[name]
		entry := &moduleEntry{
			Name:         spec.Name,
			Version:      spec.Version,
			Signer:       spec.Signer,
			Signature:    spec.Signature,
			Magic:        spec.Magic,
			Dependencies: cloneStrings(spec.Dependencies),
		}

		if spec.Force {
			entry.Tainted = true
			entry.TaintReason = strings.TrimSpace(spec.ForceReason)
			if entry.TaintReason == "" {
				entry.TaintReason = fmt.Sprintf(
					"forced load bypassed signature trust for signer %q",
					spec.Signer,
				)
			}
		}

		if record, exists := l.taintRecords[name]; exists && record.Reason != "" {
			entry.Tainted = true
			if entry.TaintReason == "" {
				entry.TaintReason = record.Reason
			} else if !strings.Contains(entry.TaintReason, record.Reason) {
				entry.TaintReason += "; sticky taint record: " + record.Reason
			}
		}

		for _, dependency := range uniqueStrings(spec.Dependencies) {
			dependencyEntry := planned[dependency]
			if dependencyEntry == nil {
				dependencyEntry = l.loaded[dependency]
			}
			if dependencyEntry == nil || !dependencyEntry.Tainted {
				continue
			}

			entry.Tainted = true
			propagationReason := fmt.Sprintf(
				"tainted by dependency %q: %s",
				dependency,
				dependencyEntry.TaintReason,
			)
			if entry.TaintReason == "" {
				entry.TaintReason = propagationReason
			} else if !strings.Contains(entry.TaintReason, dependency) {
				entry.TaintReason += "; " + propagationReason
			}
		}

		planned[name] = entry
	}

	for _, name := range order {
		entry := planned[name]
		l.loaded[name] = entry
		if entry.Tainted {
			l.taintRecords[name] = taintRecord{Reason: entry.TaintReason}
		}
	}

	l.generation++
	return LoadReport{
		Order:      append([]string(nil), order...),
		Generation: l.generation,
	}, nil
}

// Unload removes one loaded module when it is neither referenced nor needed.
func (l *KernelModuleLoadGuard) Unload(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, exists := l.loaded[name]
	if !exists {
		return ErrNotLoaded
	}
	if entry.RefCount != 0 {
		return ErrInUse
	}

	for candidateName, candidate := range l.loaded {
		if candidateName == name {
			continue
		}
		if containsString(candidate.Dependencies, name) {
			return ErrInUse
		}
	}

	delete(l.loaded, name)
	return nil
}

// Acquire adds one reference to a loaded module.
func (l *KernelModuleLoadGuard) Acquire(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, exists := l.loaded[name]
	if !exists {
		return ErrNotLoaded
	}
	entry.RefCount++
	return nil
}

// Release drops one reference from a loaded module.
func (l *KernelModuleLoadGuard) Release(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, exists := l.loaded[name]
	if !exists {
		return ErrNotLoaded
	}
	if entry.RefCount <= 0 {
		return ErrRefUnderflow
	}
	entry.RefCount--
	return nil
}

// Status returns the readable state of one module.
func (l *KernelModuleLoadGuard) Status(name string) (ModuleState, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, exists := l.loaded[name]
	if !exists {
		return ModuleState{}, false
	}
	return ModuleState{
		Name:         entry.Name,
		Version:      entry.Version,
		Signer:       entry.Signer,
		State:        ModuleLoaded,
		Tainted:      entry.Tainted,
		TaintReason:  entry.TaintReason,
		RefCount:     entry.RefCount,
		Dependencies: cloneStrings(entry.Dependencies),
	}, true
}

// LoadedNames returns the loaded module names in ascending order.
func (l *KernelModuleLoadGuard) LoadedNames() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return sortedMapNames(l.loaded)
}

// Dependents returns the loaded modules that directly depend on name.
func (l *KernelModuleLoadGuard) Dependents(name string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	dependents := make([]string, 0)
	for candidateName, entry := range l.loaded {
		if containsString(entry.Dependencies, name) {
			dependents = append(dependents, candidateName)
		}
	}
	sort.Strings(dependents)
	return dependents
}

// TaintedNames returns the loaded module names carrying a taint mark.
func (l *KernelModuleLoadGuard) TaintedNames() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	tainted := make([]string, 0)
	for name, entry := range l.loaded {
		if entry.Tainted {
			tainted = append(tainted, name)
		}
	}
	sort.Strings(tainted)
	return tainted
}

// Generation returns how many successful load calls the ledger applied.
func (l *KernelModuleLoadGuard) Generation() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// Stats summarises the ledger.
func (l *KernelModuleLoadGuard) Stats() GuardStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := GuardStats{
		Loaded:        len(l.loaded),
		Generation:    l.generation,
		RejectedLoads: l.rejected,
	}
	for _, entry := range l.loaded {
		stats.References += entry.RefCount
		if entry.Tainted {
			stats.Tainted++
		}
	}
	return stats
}

// Snapshot exports the loaded set, taint ledger and reference counts.
func (l *KernelModuleLoadGuard) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	payload := snapshotPayload{
		Format:        snapshotFormat,
		Version:       snapshotVersion,
		Modules:       make([]snapshotModule, 0, len(l.loaded)),
		TaintRecords:  make([]snapshotTaintRecord, 0, len(l.taintRecords)),
		Generation:    l.generation,
		RejectedLoads: l.rejected,
	}

	for _, name := range sortedMapNames(l.loaded) {
		entry := l.loaded[name]
		payload.Modules = append(payload.Modules, snapshotModule{
			Name:         entry.Name,
			Version:      entry.Version,
			Signer:       entry.Signer,
			Signature:    entry.Signature,
			Magic:        entry.Magic,
			Tainted:      entry.Tainted,
			TaintReason:  entry.TaintReason,
			RefCount:     entry.RefCount,
			Dependencies: cloneStrings(entry.Dependencies),
		})
	}

	for _, name := range sortedTaintRecordNames(l.taintRecords) {
		payload.TaintRecords = append(payload.TaintRecords, snapshotTaintRecord{
			Name:   name,
			Reason: l.taintRecords[name].Reason,
		})
	}

	return json.Marshal(payload)
}

// Restore replaces the whole ledger from a snapshot.
func (l *KernelModuleLoadGuard) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Generation < 0 || payload.RejectedLoads < 0 {
		return ErrBadSnapshot
	}

	loaded := make(map[string]*moduleEntry, len(payload.Modules))
	for _, record := range payload.Modules {
		if record.Name == "" || record.RefCount < 0 {
			return ErrBadSnapshot
		}
		if _, exists := loaded[record.Name]; exists {
			return ErrBadSnapshot
		}
		if record.Tainted && strings.TrimSpace(record.TaintReason) == "" {
			return ErrBadSnapshot
		}
		loaded[record.Name] = &moduleEntry{
			Name:         record.Name,
			Version:      record.Version,
			Signer:       record.Signer,
			Signature:    record.Signature,
			Magic:        record.Magic,
			Tainted:      record.Tainted,
			TaintReason:  record.TaintReason,
			RefCount:     record.RefCount,
			Dependencies: cloneStrings(record.Dependencies),
		}
	}

	for _, entry := range loaded {
		for _, dependency := range entry.Dependencies {
			if dependency == "" {
				return ErrBadSnapshot
			}
			if _, exists := loaded[dependency]; !exists {
				return ErrBadSnapshot
			}
		}
	}
	if !snapshotGraphIsAcyclic(loaded) {
		return ErrBadSnapshot
	}

	taintRecords := make(map[string]taintRecord, len(payload.TaintRecords))
	for _, record := range payload.TaintRecords {
		if record.Name == "" || strings.TrimSpace(record.Reason) == "" {
			return ErrBadSnapshot
		}
		if _, exists := taintRecords[record.Name]; exists {
			return ErrBadSnapshot
		}
		taintRecords[record.Name] = taintRecord{Reason: record.Reason}
	}
	for name, entry := range loaded {
		if !entry.Tainted {
			continue
		}
		if record, exists := taintRecords[name]; !exists || record.Reason == "" {
			taintRecords[name] = taintRecord{Reason: entry.TaintReason}
		}
	}

	l.loaded = loaded
	l.taintRecords = taintRecords
	l.generation = payload.Generation
	l.rejected = payload.RejectedLoads
	return nil
}

func batchLoadOrder(batch map[string]ModuleSpec) ([]string, error) {
	indegree := make(map[string]int, len(batch))
	children := make(map[string][]string)

	for name, spec := range batch {
		internalDependencies := 0
		for _, dependency := range uniqueStrings(spec.Dependencies) {
			if _, inBatch := batch[dependency]; !inBatch {
				continue
			}
			internalDependencies++
			children[dependency] = append(children[dependency], name)
		}
		indegree[name] = internalDependencies
	}

	currentLayer := make([]string, 0)
	for name, degree := range indegree {
		if degree == 0 {
			currentLayer = append(currentLayer, name)
		}
	}
	sort.Strings(currentLayer)

	order := make([]string, 0, len(batch))
	for len(currentLayer) > 0 {
		order = append(order, currentLayer...)
		nextLayerSet := make(map[string]struct{})

		for _, name := range currentLayer {
			for _, dependent := range children[name] {
				indegree[dependent]--
				if indegree[dependent] == 0 {
					nextLayerSet[dependent] = struct{}{}
				}
			}
		}
		currentLayer = sortedSetNames(nextLayerSet)
	}

	if len(order) != len(batch) {
		return nil, ErrDependencyCycle
	}
	return order, nil
}

func snapshotGraphIsAcyclic(modules map[string]*moduleEntry) bool {
	indegree := make(map[string]int, len(modules))
	children := make(map[string][]string)

	for name, entry := range modules {
		dependencies := uniqueStrings(entry.Dependencies)
		indegree[name] = len(dependencies)
		for _, dependency := range dependencies {
			children[dependency] = append(children[dependency], name)
		}
	}

	queue := make([]string, 0, len(modules))
	for name, degree := range indegree {
		if degree == 0 {
			queue = append(queue, name)
		}
	}
	sort.Strings(queue)

	visited := 0
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		visited++
		for _, dependent := range children[name] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				queue = append(queue, dependent)
			}
		}
	}
	return visited == len(modules)
}

func sortedMapNames[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedTaintRecordNames(records map[string]taintRecord) []string {
	return sortedMapNames(records)
}

func sortedSetNames(values map[string]struct{}) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	sort.Strings(unique)
	return unique
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}
