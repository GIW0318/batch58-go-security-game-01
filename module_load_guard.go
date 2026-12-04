package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ModuleLoadGuard validates and atomically applies module loads.
type ModuleLoadGuard struct {
	mu  sync.Mutex
	cfg Policy
}

// NewModuleLoadGuard creates an empty guard.
func NewModuleLoadGuard(policy Policy) *ModuleLoadGuard {
	return &ModuleLoadGuard{cfg: policy}
}

// Policy returns the current load policy.
func (g *ModuleLoadGuard) Policy() Policy {
	return g.cfg
}

// SetPolicy replaces the policy for future loads.
func (g *ModuleLoadGuard) SetPolicy(policy Policy) error {
	return errNotImplemented
}

// SetKernelRelease fixes the kernel release used for vermagic checks.
func (g *ModuleLoadGuard) SetKernelRelease(release string) error {
	return errNotImplemented
}

// KernelRelease returns the configured kernel release.
func (g *ModuleLoadGuard) KernelRelease() string {
	return ""
}

// RequestLoad validates and applies one load request atomically.
func (g *ModuleLoadGuard) RequestLoad(req LoadRequest) (LoadResult, error) {
	return LoadResult{}, errNotImplemented
}

// Unload removes one module if nothing depends on it.
func (g *ModuleLoadGuard) Unload(name string) error {
	return errNotImplemented
}

// Loaded returns all loaded modules ordered by name.
func (g *ModuleLoadGuard) Loaded() []ModuleView {
	return nil
}

// Module returns one loaded module.
func (g *ModuleLoadGuard) Module(name string) (ModuleView, bool) {
	return ModuleView{}, false
}

// Taint reports whether an unsigned or unlisted module was loaded.
func (g *ModuleLoadGuard) Taint() bool {
	return false
}

// Stats returns guard counters.
func (g *ModuleLoadGuard) Stats() GateStats {
	return GateStats{}
}

// Snapshot serializes the whole guard.
func (g *ModuleLoadGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard from a snapshot.
func (g *ModuleLoadGuard) Restore(data []byte) error {
	return errNotImplemented
}
