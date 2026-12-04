package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the module load guard.
var (
	ErrInvalidPolicy     = errors.New("invalid module policy")
	ErrInvalidKernel     = errors.New("invalid kernel release")
	ErrKernelBusy        = errors.New("cannot change kernel release with loaded modules")
	ErrInvalidModule     = errors.New("invalid module spec")
	ErrDuplicateModule   = errors.New("duplicate module in request")
	ErrModuleLimit       = errors.New("loaded module limit reached")
	ErrMissingDependency = errors.New("missing module dependency")
	ErrDependencyCycle   = errors.New("module dependency cycle")
	ErrUnsignedModule    = errors.New("module signature required")
	ErrSignerNotAllowed  = errors.New("module signer not allowed")
	ErrModuleDenied      = errors.New("module denied by policy")
	ErrVermagicMismatch  = errors.New("module vermagic mismatch")
	ErrModuleNotLoaded   = errors.New("module not loaded")
	ErrHasDependents     = errors.New("module has loaded dependents")
	ErrBuiltinModule     = errors.New("builtin module cannot be unloaded")
	ErrBadSnapshot       = errors.New("malformed module snapshot")
)

// Policy is the load policy applied to future requests.
type Policy struct {
	RequireSignature bool
	AllowedSigners   []string
	AllowedModules   []string
	DeniedModules    []string
	ModuleLimit      int
}

// ModuleSpec describes one module in a load request.
type ModuleSpec struct {
	Name         string
	Version      string
	Vermagic     string
	Signer       string
	Signed       bool
	Dependencies []string
	Builtin      bool
}

// ModuleView is the loaded state of one module.
type ModuleView struct {
	Name         string
	Version      string
	Signer       string
	Signed       bool
	Dependencies []string
	Builtin      bool
}

// LoadRequest is one atomic load operation.
type LoadRequest struct {
	Modules []ModuleSpec
}

// LoadResult reports which modules were loaded by one request.
type LoadResult struct {
	Loaded        []string
	AlreadyLoaded []string
	Tainted       bool
}

// GateStats summarizes the guard.
type GateStats struct {
	Loaded   int
	Limit    int
	Tainted  bool
	Requests int
	Denied   int
}

const (
	snapshotKind    = "gsb/batch58-go-safety-sys-10/module-load-guard"
	snapshotVersion = 1
)

// snapshotPayload is the whole-guard snapshot encoded as JSON.
type snapshotPayload struct {
	Kind          string       `json:"kind"`
	Version       int          `json:"version"`
	Policy        Policy       `json:"policy"`
	KernelRelease string       `json:"kernel_release"`
	Tainted       bool         `json:"tainted"`
	Requests      int          `json:"requests"`
	Denied        int          `json:"denied"`
	Modules       []ModuleView `json:"modules"`
}

// ModuleLoadGuard validates and atomically applies module loads.
type ModuleLoadGuard struct {
	mu       sync.Mutex
	cfg      Policy
	kernel   string
	modules  map[string]ModuleView
	tainted  bool
	requests int
	denied   int
}

// NewModuleLoadGuard creates an empty guard.
func NewModuleLoadGuard(policy Policy) *ModuleLoadGuard {
	return &ModuleLoadGuard{
		cfg:     clonePolicy(policy),
		modules: make(map[string]ModuleView),
	}
}

// Policy returns a defensive copy of the current load policy.
func (g *ModuleLoadGuard) Policy() Policy {
	g.mu.Lock()
	defer g.mu.Unlock()
	return clonePolicy(g.cfg)
}

// SetPolicy replaces the policy for future loads.
func (g *ModuleLoadGuard) SetPolicy(policy Policy) error {
	if err := validatePolicy(policy); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = clonePolicy(policy)
	return nil
}

// SetKernelRelease fixes the kernel release used for vermagic checks.
func (g *ModuleLoadGuard) SetKernelRelease(release string) error {
	if release == "" {
		return ErrInvalidKernel
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.modules) > 0 && release != g.kernel {
		return ErrKernelBusy
	}
	g.kernel = release
	return nil
}

// KernelRelease returns the configured kernel release.
func (g *ModuleLoadGuard) KernelRelease() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.kernel
}

// RequestLoad validates and applies one load request atomically.
func (g *ModuleLoadGuard) RequestLoad(req LoadRequest) (LoadResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.requests++
	result, err := g.loadLocked(req)
	if err != nil {
		g.denied++
		return LoadResult{}, err
	}
	return result, nil
}

// loadLocked resolves the dependency closure, validates the whole batch and
// only then mutates the loaded table. The caller holds g.mu.
func (g *ModuleLoadGuard) loadLocked(req LoadRequest) (LoadResult, error) {
	if len(req.Modules) == 0 {
		return LoadResult{}, ErrInvalidModule
	}
	if err := validateRequestShape(req.Modules); err != nil {
		return LoadResult{}, err
	}

	specByName := make(map[string]ModuleSpec, len(req.Modules))
	for _, spec := range req.Modules {
		specByName[spec.Name] = spec
	}

	alreadyLoaded := make([]string, 0)
	roots := make([]string, 0)
	for _, spec := range req.Modules {
		if _, ok := g.modules[spec.Name]; ok {
			alreadyLoaded = append(alreadyLoaded, spec.Name)
			continue
		}
		roots = append(roots, spec.Name)
	}

	order, nodes, err := g.planClosure(roots, specByName)
	if err != nil {
		return LoadResult{}, err
	}

	// Validate the entire closure in load order before touching the table,
	// so the first rejected module is the one that would load first.
	for _, name := range order {
		if err := g.validateSpec(nodes[name]); err != nil {
			return LoadResult{}, err
		}
	}

	// Budget is checked against the post-load table size before any mutation.
	if len(g.modules)+len(order) > g.cfg.ModuleLimit {
		return LoadResult{}, ErrModuleLimit
	}

	loaded := make([]string, 0, len(order))
	for _, name := range order {
		spec := nodes[name]
		g.modules[name] = ModuleView{
			Name:         spec.Name,
			Version:      spec.Version,
			Signer:       spec.Signer,
			Signed:       spec.Signed,
			Dependencies: cloneStrings(spec.Dependencies),
			Builtin:      spec.Builtin,
		}
		if !spec.Signed {
			g.tainted = true
		}
		loaded = append(loaded, name)
	}

	return LoadResult{
		Loaded:        loaded,
		AlreadyLoaded: alreadyLoaded,
		Tainted:       g.tainted,
	}, nil
}

// planClosure expands the transitive dependency closure of the new request
// modules and returns the topological load order: dependencies first, with
// every ready layer emitted in ascending module name order.
func (g *ModuleLoadGuard) planClosure(roots []string, specs map[string]ModuleSpec) ([]string, map[string]ModuleSpec, error) {
	nodes := make(map[string]ModuleSpec)
	state := make(map[string]uint8) // 0 unvisited, 1 on the DFS path, 2 done

	var visit func(string) error
	visit = func(name string) error {
		switch state[name] {
		case 2:
			return nil
		case 1:
			return ErrDependencyCycle
		}

		spec, ok := specs[name]
		if !ok {
			return ErrMissingDependency
		}
		state[name] = 1
		nodes[name] = spec

		for _, dependency := range spec.Dependencies {
			if _, loaded := g.modules[dependency]; loaded {
				continue
			}
			if _, inRequest := specs[dependency]; !inRequest {
				return ErrMissingDependency
			}
			if err := visit(dependency); err != nil {
				return err
			}
		}

		state[name] = 2
		return nil
	}

	for _, root := range roots {
		if err := visit(root); err != nil {
			return nil, nil, err
		}
	}

	indegree := make(map[string]int, len(nodes))
	dependents := make(map[string][]string)
	for name := range nodes {
		indegree[name] = 0
	}
	for name, spec := range nodes {
		for _, dependency := range spec.Dependencies {
			if _, inClosure := nodes[dependency]; inClosure {
				indegree[name]++
				dependents[dependency] = append(dependents[dependency], name)
			}
		}
	}

	order := make([]string, 0, len(nodes))
	currentLayer := make([]string, 0)
	for name, degree := range indegree {
		if degree == 0 {
			currentLayer = append(currentLayer, name)
		}
	}

	for len(currentLayer) > 0 {
		sort.Strings(currentLayer)
		order = append(order, currentLayer...)

		nextLayer := make(map[string]struct{})
		for _, name := range currentLayer {
			for _, dependent := range dependents[name] {
				indegree[dependent]--
				if indegree[dependent] == 0 {
					nextLayer[dependent] = struct{}{}
				}
			}
		}

		currentLayer = currentLayer[:0]
		for name := range nextLayer {
			currentLayer = append(currentLayer, name)
		}
	}

	if len(order) != len(nodes) {
		return nil, nil, ErrDependencyCycle
	}
	return order, nodes, nil
}

// validateSpec applies the policy, vermagic and signature checks to one module.
func (g *ModuleLoadGuard) validateSpec(spec ModuleSpec) error {
	if containsString(g.cfg.DeniedModules, spec.Name) {
		return ErrModuleDenied
	}
	if len(g.cfg.AllowedModules) > 0 && !containsString(g.cfg.AllowedModules, spec.Name) {
		return ErrModuleDenied
	}
	if spec.Vermagic != g.kernel {
		return ErrVermagicMismatch
	}
	if g.cfg.RequireSignature {
		if !spec.Signed || spec.Signer == "" {
			return ErrUnsignedModule
		}
		if len(g.cfg.AllowedSigners) > 0 && !containsString(g.cfg.AllowedSigners, spec.Signer) {
			return ErrSignerNotAllowed
		}
	}
	return nil
}

// Unload removes one module if nothing loaded depends on it.
func (g *ModuleLoadGuard) Unload(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	view, ok := g.modules[name]
	if !ok {
		return ErrModuleNotLoaded
	}
	if view.Builtin {
		return ErrBuiltinModule
	}
	for _, candidate := range g.modules {
		if containsString(candidate.Dependencies, name) {
			return ErrHasDependents
		}
	}

	delete(g.modules, name)
	return nil
}

// Loaded returns all loaded modules ordered by name.
func (g *ModuleLoadGuard) Loaded() []ModuleView {
	g.mu.Lock()
	defer g.mu.Unlock()

	views := make([]ModuleView, 0, len(g.modules))
	for _, view := range g.modules {
		views = append(views, cloneView(view))
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].Name < views[j].Name
	})
	return views
}

// Module returns one loaded module.
func (g *ModuleLoadGuard) Module(name string) (ModuleView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	view, ok := g.modules[name]
	if !ok {
		return ModuleView{}, false
	}
	return cloneView(view), true
}

// Taint reports the sticky kernel-taint state.
func (g *ModuleLoadGuard) Taint() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tainted
}

// Stats returns guard counters.
func (g *ModuleLoadGuard) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	return GateStats{
		Loaded:   len(g.modules),
		Limit:    g.cfg.ModuleLimit,
		Tainted:  g.tainted,
		Requests: g.requests,
		Denied:   g.denied,
	}
}

// Snapshot serializes the whole guard state.
func (g *ModuleLoadGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	modules := make([]ModuleView, 0, len(g.modules))
	for _, view := range g.modules {
		modules = append(modules, cloneView(view))
	}
	sort.Slice(modules, func(i, j int) bool {
		return modules[i].Name < modules[j].Name
	})

	payload := snapshotPayload{
		Kind:          snapshotKind,
		Version:       snapshotVersion,
		Policy:        clonePolicy(g.cfg),
		KernelRelease: g.kernel,
		Tainted:       g.tainted,
		Requests:      g.requests,
		Denied:        g.denied,
		Modules:       modules,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard from a snapshot. Every check runs on a
// decoded copy before the live state is swapped, so a corrupt payload leaves
// the current loaded table unchanged.
func (g *ModuleLoadGuard) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Requests < 0 || payload.Denied < 0 || payload.Denied > payload.Requests {
		return ErrBadSnapshot
	}

	restored := make(map[string]ModuleView, len(payload.Modules))
	for _, view := range payload.Modules {
		if view.Name == "" {
			return ErrBadSnapshot
		}
		if _, exists := restored[view.Name]; exists {
			return ErrBadSnapshot
		}
		restored[view.Name] = cloneView(view)
	}

	for _, view := range restored {
		for _, dependency := range view.Dependencies {
			if _, exists := restored[dependency]; !exists {
				return ErrBadSnapshot
			}
		}
	}
	if !snapshotGraphAcyclic(restored) {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = clonePolicy(payload.Policy)
	g.kernel = payload.KernelRelease
	g.tainted = payload.Tainted
	g.requests = payload.Requests
	g.denied = payload.Denied
	g.modules = restored
	return nil
}

func snapshotGraphAcyclic(modules map[string]ModuleView) bool {
	state := make(map[string]uint8, len(modules))
	var visit func(string) bool
	visit = func(name string) bool {
		switch state[name] {
		case 2:
			return true
		case 1:
			return false
		}
		view, ok := modules[name]
		if !ok {
			return false
		}
		state[name] = 1
		for _, dependency := range view.Dependencies {
			if _, exists := modules[dependency]; !exists || !visit(dependency) {
				return false
			}
		}
		state[name] = 2
		return true
	}
	for name := range modules {
		if !visit(name) {
			return false
		}
	}
	return true
}

func validatePolicy(policy Policy) error {
	if policy.ModuleLimit <= 0 {
		return ErrInvalidPolicy
	}
	if policy.RequireSignature && len(policy.AllowedSigners) == 0 {
		return ErrInvalidPolicy
	}
	if hasEmptyEntry(policy.AllowedSigners) ||
		hasEmptyEntry(policy.AllowedModules) ||
		hasEmptyEntry(policy.DeniedModules) {
		return ErrInvalidPolicy
	}
	return nil
}

func validateRequestShape(modules []ModuleSpec) error {
	seenNames := make(map[string]struct{}, len(modules))
	for _, spec := range modules {
		if spec.Name == "" {
			return ErrInvalidModule
		}
		if _, duplicated := seenNames[spec.Name]; duplicated {
			return ErrDuplicateModule
		}
		seenNames[spec.Name] = struct{}{}

		seenDependencies := make(map[string]struct{}, len(spec.Dependencies))
		for _, dependency := range spec.Dependencies {
			if _, duplicated := seenDependencies[dependency]; duplicated {
				return ErrInvalidModule
			}
			seenDependencies[dependency] = struct{}{}
		}
	}
	return nil
}

func hasEmptyEntry(values []string) bool {
	for _, value := range values {
		if value == "" {
			return true
		}
	}
	return false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func clonePolicy(policy Policy) Policy {
	return Policy{
		RequireSignature: policy.RequireSignature,
		AllowedSigners:   cloneStrings(policy.AllowedSigners),
		AllowedModules:   cloneStrings(policy.AllowedModules),
		DeniedModules:    cloneStrings(policy.DeniedModules),
		ModuleLimit:      policy.ModuleLimit,
	}
}

func cloneView(view ModuleView) ModuleView {
	view.Dependencies = cloneStrings(view.Dependencies)
	return view
}
