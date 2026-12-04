package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the module load gate.
var (
	ErrInvalidConfig     = errors.New("invalid gate config")
	ErrInvalidModule     = errors.New("invalid module request")
	ErrBadSignature      = errors.New("invalid module signature")
	ErrUnsignedRejected  = errors.New("unsigned module rejected")
	ErrUntrustedRejected = errors.New("module signed by untrusted key rejected")
	ErrModuleLimit       = errors.New("loaded module limit reached")
	ErrModuleConflict    = errors.New("module name already loaded with another digest")
	ErrNotLoaded         = errors.New("module not loaded")
	ErrLockdownRegress   = errors.New("lockdown mode cannot be loosened")
	ErrInvalidMode       = errors.New("invalid lockdown mode")
	ErrInvalidDigest     = errors.New("invalid digest")
	ErrDigestExists      = errors.New("digest already allowlisted")
	ErrAllowlistLimit    = errors.New("allowlist limit reached")
	ErrBadSnapshot       = errors.New("malformed gate snapshot")
)

// Lockdown modes ordered from least to most restrictive.
const (
	ModeNone            = "none"
	ModeIntegrity       = "integrity"
	ModeConfidentiality = "confidentiality"
)

// Signature states carried by a module request.
const (
	SigValid     = "valid"
	SigInvalid   = "invalid"
	SigAbsent    = "absent"
	SigUntrusted = "untrusted"
)

// Taint flags accumulated by the gate.
const (
	TaintUnsigned     = "unsigned"
	TaintUntrustedKey = "untrusted_key"
)

// GateConfig carries the loaded module and allowlist limits.
type GateConfig struct {
	MaxLoaded    int
	MaxAllowlist int
}

// ModuleRequest is one module load request.
type ModuleRequest struct {
	Name      string
	Digest    string
	Signature string
}

// ModuleState is the stored state of one loaded module.
type ModuleState struct {
	Name      string
	Digest    string
	Signature string
	RefCount  int
}

// LoadVerdict is the result of one load request.
type LoadVerdict struct {
	Module     ModuleState
	Tainted    bool
	TaintFlags []string
}

// ModuleLoadGate enforces signature and lockdown policy for module loading.
type ModuleLoadGate struct {
	cfg GateConfig
}

// NewModuleLoadGate builds a gate in the least restrictive mode.
func NewModuleLoadGate(cfg GateConfig) *ModuleLoadGate {
	return &ModuleLoadGate{cfg: cfg}
}

// Config returns the gate configuration.
func (g *ModuleLoadGate) Config() GateConfig {
	return GateConfig{}
}

// SetLockdown tightens the lockdown mode. It never loosens it.
func (g *ModuleLoadGate) SetLockdown(mode string) error {
	return errNotImplemented
}

// Lockdown returns the current lockdown mode.
func (g *ModuleLoadGate) Lockdown() string {
	return ""
}

// AllowDigest adds one digest to the unsigned allowlist.
func (g *ModuleLoadGate) AllowDigest(digest string) error {
	return errNotImplemented
}

// IsAllowed reports whether a digest is allowlisted.
func (g *ModuleLoadGate) IsAllowed(digest string) bool {
	return false
}

// Load applies signature and lockdown policy to one module request.
func (g *ModuleLoadGate) Load(req ModuleRequest) (LoadVerdict, error) {
	return LoadVerdict{}, errNotImplemented
}

// Unload drops one reference to a loaded module.
func (g *ModuleLoadGate) Unload(name string) (ModuleState, error) {
	return ModuleState{}, errNotImplemented
}

// Lookup returns one loaded module.
func (g *ModuleLoadGate) Lookup(name string) (ModuleState, bool) {
	return ModuleState{}, false
}

// ModuleCount returns how many distinct modules are loaded.
func (g *ModuleLoadGate) ModuleCount() int {
	return 0
}

// LoadedNames returns the loaded module names in lexical order.
func (g *ModuleLoadGate) LoadedNames() []string {
	return nil
}

// TaintFlags returns the accumulated taint flags in lexical order.
func (g *ModuleLoadGate) TaintFlags() []string {
	return nil
}

// Snapshot exports the gate state.
func (g *ModuleLoadGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate state from a snapshot.
func (g *ModuleLoadGate) Restore(data []byte) error {
	return errNotImplemented
}
