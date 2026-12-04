package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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
	mu        sync.RWMutex
	cfg       GateConfig
	mode      string
	modules   map[string]ModuleState
	allowlist map[string]struct{}
	taints    map[string]struct{}
}

type snapshotEnvelope struct {
	Payload  []byte `json:"payload"`
	Checksum string `json:"checksum"`
}

type snapshotModule struct {
	Name      string `json:"name"`
	Digest    string `json:"digest"`
	Signature string `json:"signature"`
	RefCount  int    `json:"ref_count"`
}

type snapshotPayload struct {
	Version   int              `json:"version"`
	Mode      string           `json:"mode"`
	Modules   []snapshotModule `json:"modules"`
	Taints    []string         `json:"taints"`
	Allowlist []string         `json:"allowlist"`
}

// NewModuleLoadGate builds a gate in the least restrictive mode.
func NewModuleLoadGate(cfg GateConfig) *ModuleLoadGate {
	return &ModuleLoadGate{
		cfg:       cfg,
		mode:      ModeNone,
		modules:   make(map[string]ModuleState),
		allowlist: make(map[string]struct{}),
		taints:    make(map[string]struct{}),
	}
}

// Config returns the gate configuration.
func (g *ModuleLoadGate) Config() GateConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// SetLockdown tightens the lockdown mode. It never loosens it.
func (g *ModuleLoadGate) SetLockdown(mode string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}
	next, ok := lockdownRank(mode)
	if !ok {
		return ErrInvalidMode
	}
	cur, ok := lockdownRank(g.mode)
	if !ok {
		return ErrInvalidMode
	}
	if next < cur {
		return ErrLockdownRegress
	}
	if next > cur {
		g.mode = mode
	}
	return nil
}

// Lockdown returns the current lockdown mode.
func (g *ModuleLoadGate) Lockdown() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.mode
}

// AllowDigest adds one digest to the unsigned allowlist.
func (g *ModuleLoadGate) AllowDigest(digest string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if strings.TrimSpace(digest) == "" {
		return ErrInvalidDigest
	}
	if _, exists := g.allowlist[digest]; exists {
		return ErrDigestExists
	}
	if len(g.allowlist) >= g.cfg.MaxAllowlist {
		return ErrAllowlistLimit
	}
	g.allowlist[digest] = struct{}{}
	return nil
}

// IsAllowed reports whether a digest is allowlisted.
func (g *ModuleLoadGate) IsAllowed(digest string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if !validConfig(g.cfg) {
		return false
	}
	_, ok := g.allowlist[digest]
	return ok
}

// Load applies signature and lockdown policy to one module request.
func (g *ModuleLoadGate) Load(req ModuleRequest) (LoadVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return LoadVerdict{}, ErrInvalidConfig
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Digest) == "" {
		return LoadVerdict{}, ErrInvalidModule
	}

	if state, exists := g.modules[req.Name]; exists {
		if state.Digest != req.Digest {
			return LoadVerdict{}, ErrModuleConflict
		}
		state.RefCount++
		g.modules[req.Name] = state
		return LoadVerdict{
			Module:     state,
			TaintFlags: []string{},
		}, nil
	}

	if !validSignature(req.Signature) {
		return LoadVerdict{}, ErrInvalidModule
	}
	if req.Signature == SigInvalid {
		return LoadVerdict{}, ErrBadSignature
	}

	taint, err := g.admit(req)
	if err != nil {
		return LoadVerdict{}, err
	}
	if len(g.modules) >= g.cfg.MaxLoaded {
		return LoadVerdict{}, ErrModuleLimit
	}

	state := ModuleState{
		Name:      req.Name,
		Digest:    req.Digest,
		Signature: req.Signature,
		RefCount:  1,
	}
	g.modules[req.Name] = state

	flags := make([]string, 0, 1)
	if taint != "" {
		g.taints[taint] = struct{}{}
		flags = append(flags, taint)
	}
	return LoadVerdict{
		Module:     state,
		Tainted:    taint != "",
		TaintFlags: flags,
	}, nil
}

func (g *ModuleLoadGate) admit(req ModuleRequest) (string, error) {
	switch req.Signature {
	case SigValid:
		return "", nil
	case SigAbsent:
		switch g.mode {
		case ModeNone:
			return TaintUnsigned, nil
		case ModeIntegrity:
			if _, ok := g.allowlist[req.Digest]; ok {
				return TaintUnsigned, nil
			}
			return "", ErrUnsignedRejected
		default:
			return "", ErrUnsignedRejected
		}
	case SigUntrusted:
		if g.mode != ModeNone {
			return "", ErrUntrustedRejected
		}
		return TaintUntrustedKey, nil
	default:
		return "", ErrInvalidModule
	}
}

// Unload drops one reference to a loaded module.
func (g *ModuleLoadGate) Unload(name string) (ModuleState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return ModuleState{}, ErrInvalidConfig
	}
	if strings.TrimSpace(name) == "" {
		return ModuleState{}, ErrInvalidModule
	}
	state, ok := g.modules[name]
	if !ok {
		return ModuleState{}, ErrNotLoaded
	}
	if state.RefCount > 1 {
		state.RefCount--
		g.modules[name] = state
		return state, nil
	}
	delete(g.modules, name)
	state.RefCount = 0
	return state, nil
}

// Lookup returns one loaded module.
func (g *ModuleLoadGate) Lookup(name string) (ModuleState, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if !validConfig(g.cfg) {
		return ModuleState{}, false
	}
	state, ok := g.modules[name]
	return state, ok
}

// ModuleCount returns how many distinct modules are loaded.
func (g *ModuleLoadGate) ModuleCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if !validConfig(g.cfg) {
		return 0
	}
	return len(g.modules)
}

// LoadedNames returns the loaded module names in lexical order.
func (g *ModuleLoadGate) LoadedNames() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	names := make([]string, 0, len(g.modules))
	if !validConfig(g.cfg) {
		return names
	}
	for name := range g.modules {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// TaintFlags returns the accumulated taint flags in lexical order.
func (g *ModuleLoadGate) TaintFlags() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	flags := make([]string, 0, len(g.taints))
	if !validConfig(g.cfg) {
		return flags
	}
	for flag := range g.taints {
		flags = append(flags, flag)
	}
	sort.Strings(flags)
	return flags
}

// Snapshot exports the gate state.
func (g *ModuleLoadGate) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if !validConfig(g.cfg) {
		return nil, ErrInvalidConfig
	}

	modules := make([]snapshotModule, 0, len(g.modules))
	for _, state := range g.modules {
		modules = append(modules, snapshotModule{
			Name:      state.Name,
			Digest:    state.Digest,
			Signature: state.Signature,
			RefCount:  state.RefCount,
		})
	}
	sort.Slice(modules, func(i, j int) bool {
		return modules[i].Name < modules[j].Name
	})

	payload := snapshotPayload{
		Version:   snapshotVersion,
		Mode:      g.mode,
		Modules:   modules,
		Taints:    sortedSet(g.taints),
		Allowlist: sortedSet(g.allowlist),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	envelope := snapshotEnvelope{
		Payload:  encoded,
		Checksum: checksum(encoded),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the gate state from a snapshot.
func (g *ModuleLoadGate) Restore(data []byte) error {
	g.mu.RLock()
	cfg := g.cfg
	g.mu.RUnlock()
	if !validConfig(cfg) {
		return ErrInvalidConfig
	}

	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(payload, cfg) {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	nextMode, _ := lockdownRank(payload.Mode)
	curMode, _ := lockdownRank(g.mode)
	if nextMode < curMode {
		nextMode = curMode
	}

	nextModules := make(map[string]ModuleState, len(payload.Modules))
	for _, state := range payload.Modules {
		nextModules[state.Name] = ModuleState{
			Name:      state.Name,
			Digest:    state.Digest,
			Signature: state.Signature,
			RefCount:  state.RefCount,
		}
	}

	nextTaints := make(map[string]struct{}, len(payload.Taints))
	for _, flag := range payload.Taints {
		nextTaints[flag] = struct{}{}
	}

	nextAllowlist := make(map[string]struct{}, len(payload.Allowlist))
	for _, digest := range payload.Allowlist {
		nextAllowlist[digest] = struct{}{}
	}

	g.mode = []string{ModeNone, ModeIntegrity, ModeConfidentiality}[nextMode]
	g.modules = nextModules
	g.taints = nextTaints
	g.allowlist = nextAllowlist
	return nil
}

func validConfig(cfg GateConfig) bool {
	return cfg.MaxLoaded >= 1 && cfg.MaxAllowlist >= 0
}

func lockdownRank(mode string) (int, bool) {
	switch mode {
	case ModeNone:
		return 0, true
	case ModeIntegrity:
		return 1, true
	case ModeConfidentiality:
		return 2, true
	default:
		return 0, false
	}
}

func validSignature(signature string) bool {
	switch signature {
	case SigValid, SigInvalid, SigAbsent, SigUntrusted:
		return true
	default:
		return false
	}
}

func sortedSet(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func decodeSnapshot(data []byte) (snapshotPayload, error) {
	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return snapshotPayload{}, err
	}
	if len(envelope.Payload) == 0 || envelope.Checksum == "" {
		return snapshotPayload{}, ErrBadSnapshot
	}
	if checksum(envelope.Payload) != envelope.Checksum {
		return snapshotPayload{}, ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := decodeStrict(envelope.Payload, &payload); err != nil {
		return snapshotPayload{}, err
	}
	return payload, nil
}

func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return ErrBadSnapshot
		}
		return err
	}
	return nil
}

func validSnapshot(payload snapshotPayload, cfg GateConfig) bool {
	if payload.Version != snapshotVersion {
		return false
	}
	if _, ok := lockdownRank(payload.Mode); !ok {
		return false
	}
	if len(payload.Modules) > cfg.MaxLoaded || len(payload.Allowlist) > cfg.MaxAllowlist {
		return false
	}

	seenModules := make(map[string]struct{}, len(payload.Modules))
	for _, module := range payload.Modules {
		if strings.TrimSpace(module.Name) == "" || strings.TrimSpace(module.Digest) == "" {
			return false
		}
		switch module.Signature {
		case SigValid, SigAbsent, SigUntrusted:
		default:
			return false
		}
		if module.RefCount <= 0 {
			return false
		}
		if _, exists := seenModules[module.Name]; exists {
			return false
		}
		seenModules[module.Name] = struct{}{}
	}

	seenAllowlist := make(map[string]struct{}, len(payload.Allowlist))
	for _, digest := range payload.Allowlist {
		if strings.TrimSpace(digest) == "" {
			return false
		}
		if _, exists := seenAllowlist[digest]; exists {
			return false
		}
		seenAllowlist[digest] = struct{}{}
	}

	seenTaints := make(map[string]struct{}, len(payload.Taints))
	for _, flag := range payload.Taints {
		if flag != TaintUnsigned && flag != TaintUntrustedKey {
			return false
		}
		if _, exists := seenTaints[flag]; exists {
			return false
		}
		seenTaints[flag] = struct{}{}
	}
	return true
}
