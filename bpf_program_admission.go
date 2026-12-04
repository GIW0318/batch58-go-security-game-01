package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the program admission guard.
var (
	ErrInvalidMap         = errors.New("invalid map specification")
	ErrMapExists          = errors.New("map already registered")
	ErrInvalidProgram     = errors.New("invalid program request")
	ErrProgramExists      = errors.New("program already loaded")
	ErrUnknownProgramType = errors.New("unknown program type")
	ErrInstructionBudget  = errors.New("instruction budget exceeded")
	ErrHelperNotAllowed   = errors.New("helper not allowed for program type")
	ErrMissingMap         = errors.New("referenced map is not registered")
	ErrProgramLimit       = errors.New("loaded program limit reached")
	ErrInvalidAttach      = errors.New("invalid attach request")
	ErrProgramNotFound    = errors.New("program not loaded")
	ErrAlreadyAttached    = errors.New("program already attached")
	ErrHookLimit          = errors.New("hook attach limit reached")
	ErrNotAttached        = errors.New("program not attached")
	ErrHookEmpty          = errors.New("hook has no program to replace")
	ErrHookAmbiguous      = errors.New("hook has more than one program")
	ErrAttached           = errors.New("program is still attached")
	ErrBadSnapshot        = errors.New("malformed admission snapshot")
)

// BpfConfig carries type budgets, helper allow lists and attach limits.
type BpfConfig struct {
	TypeBudgets      map[string]int
	AllowedHelpers   map[string][]string
	MaxAttachPerHook int
	MaxPrograms      int
}

// MapSpec is one registered map description.
type MapSpec struct {
	Name      string
	MapType   string
	KeySize   int
	ValueSize int
}

// ProgramRequest is one program load request.
type ProgramRequest struct {
	Name         string
	Type         string
	Instructions int
	Helpers      []string
	Maps         []string
}

// ProgramInfo is the read view of one loaded program.
type ProgramInfo struct {
	Name         string
	Type         string
	Instructions int
	Helpers      []string
	Maps         []string
	AttachedHook string
	Attached     bool
	LoadOrder    int
}

// AttachResult reports one attach or replace action.
type AttachResult struct {
	Hook     string
	Program  string
	Replaced string
	Order    int
}

// AdmissionStats summarises the registered maps and loaded programs.
type AdmissionStats struct {
	Maps     int
	Loaded   int
	Attached int
	Hooks    int
}

// BpfProgramAdmission owns map registration, program loading and hook attach
// ordering.
type BpfProgramAdmission struct {
	cfg      BpfConfig
	mu       sync.Mutex
	maps     map[string]MapSpec
	programs map[string]*admittedProgram
	hooks    map[string]*hookState
	nextLoad int
}

type admittedProgram struct {
	info        ProgramInfo
	attachOrder int
}

type hookState struct {
	entries   []hookEntry
	nextOrder int
}

type hookEntry struct {
	name  string
	order int
}

// NewBpfProgramAdmission builds an empty admission guard.
func NewBpfProgramAdmission(cfg BpfConfig) *BpfProgramAdmission {
	return &BpfProgramAdmission{
		cfg:      cloneConfig(cfg),
		maps:     make(map[string]MapSpec),
		programs: make(map[string]*admittedProgram),
		hooks:    make(map[string]*hookState),
		nextLoad: 1,
	}
}

// Config returns the limits the guard was built with.
func (g *BpfProgramAdmission) Config() BpfConfig {
	return cloneConfig(g.cfg)
}

// RegisterMap registers one map description by name.
func (g *BpfProgramAdmission) RegisterMap(spec MapSpec) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !nonBlank(spec.Name) || !nonBlank(spec.MapType) || spec.KeySize <= 0 || spec.ValueSize <= 0 {
		return ErrInvalidMap
	}
	if _, exists := g.maps[spec.Name]; exists {
		return ErrMapExists
	}
	g.maps[spec.Name] = spec
	return nil
}

// Load admits one program after budget and reference checks.
func (g *BpfProgramAdmission) Load(req ProgramRequest) (ProgramInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !nonBlank(req.Name) || !nonBlank(req.Type) {
		return ProgramInfo{}, ErrInvalidProgram
	}
	if _, exists := g.programs[req.Name]; exists {
		return ProgramInfo{}, ErrProgramExists
	}

	budget, knownType := g.cfg.TypeBudgets[req.Type]
	if !knownType {
		return ProgramInfo{}, ErrUnknownProgramType
	}
	if req.Instructions <= 0 || req.Instructions > budget {
		return ProgramInfo{}, ErrInstructionBudget
	}
	if !helpersAllowed(g.cfg.AllowedHelpers[req.Type], req.Helpers) {
		return ProgramInfo{}, ErrHelperNotAllowed
	}
	for _, name := range req.Maps {
		if _, exists := g.maps[name]; !exists {
			return ProgramInfo{}, ErrMissingMap
		}
	}
	if len(g.programs) >= g.cfg.MaxPrograms {
		return ProgramInfo{}, ErrProgramLimit
	}

	info := ProgramInfo{
		Name:         req.Name,
		Type:         req.Type,
		Instructions: req.Instructions,
		Helpers:      uniqueSorted(req.Helpers),
		Maps:         uniqueSorted(req.Maps),
		LoadOrder:    g.nextLoad,
	}
	g.nextLoad++
	g.programs[info.Name] = &admittedProgram{info: info}
	return cloneProgramInfo(info), nil
}

// Attach attaches one loaded program to a hook.
func (g *BpfProgramAdmission) Attach(name, hook string) (AttachResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !nonBlank(name) || !nonBlank(hook) {
		return AttachResult{}, ErrInvalidAttach
	}
	program, exists := g.programs[name]
	if !exists {
		return AttachResult{}, ErrProgramNotFound
	}
	if program.info.Attached {
		if program.info.AttachedHook == hook {
			return AttachResult{Hook: hook, Program: name, Order: program.attachOrder}, nil
		}
		return AttachResult{}, ErrAlreadyAttached
	}

	state := g.hooks[hook]
	if len(stateEntries(state)) >= g.cfg.MaxAttachPerHook {
		return AttachResult{}, ErrHookLimit
	}
	if state == nil {
		state = &hookState{nextOrder: 1}
		g.hooks[hook] = state
	}
	order := state.nextOrder
	state.nextOrder++
	state.entries = append(state.entries, hookEntry{name: name, order: order})
	program.info.Attached = true
	program.info.AttachedHook = hook
	program.attachOrder = order
	return AttachResult{Hook: hook, Program: name, Order: order}, nil
}

// Detach removes one program from its hook without unloading it.
func (g *BpfProgramAdmission) Detach(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	program, exists := g.programs[name]
	if !exists {
		return ErrProgramNotFound
	}
	if !program.info.Attached {
		return ErrNotAttached
	}

	state := g.hooks[program.info.AttachedHook]
	if state == nil {
		return ErrNotAttached
	}
	for i, entry := range state.entries {
		if entry.name == name {
			state.entries = append(state.entries[:i], state.entries[i+1:]...)
			delete(g.hooks, program.info.AttachedHook)
			if len(state.entries) != 0 {
				g.hooks[program.info.AttachedHook] = state
			}
			program.info.Attached = false
			program.info.AttachedHook = ""
			program.attachOrder = 0
			return nil
		}
	}
	return ErrNotAttached
}

// Replace atomically swaps the single program of one hook.
func (g *BpfProgramAdmission) Replace(hook, name string) (AttachResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.hooks[hook]
	if state == nil || len(state.entries) == 0 {
		return AttachResult{}, ErrHookEmpty
	}
	if len(state.entries) > 1 {
		return AttachResult{}, ErrHookAmbiguous
	}
	replacement, exists := g.programs[name]
	if !exists {
		return AttachResult{}, ErrProgramNotFound
	}
	if replacement.info.Attached {
		return AttachResult{}, ErrAlreadyAttached
	}

	entry := state.entries[0]
	old := g.programs[entry.name]
	replacement.info.Attached = true
	replacement.info.AttachedHook = hook
	replacement.attachOrder = entry.order
	old.info.Attached = false
	old.info.AttachedHook = ""
	old.attachOrder = 0
	state.entries[0].name = name
	return AttachResult{Hook: hook, Program: name, Replaced: entry.name, Order: entry.order}, nil
}

// Unload removes one program that is not attached.
func (g *BpfProgramAdmission) Unload(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	program, exists := g.programs[name]
	if !exists {
		return ErrProgramNotFound
	}
	if program.info.Attached {
		return ErrAttached
	}
	delete(g.programs, name)
	return nil
}

// Program returns the read view of one loaded program.
func (g *BpfProgramAdmission) Program(name string) (ProgramInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	program, exists := g.programs[name]
	if !exists {
		return ProgramInfo{}, false
	}
	return cloneProgramInfo(program.info), true
}

// HookPrograms returns the program names of one hook in attach order.
func (g *BpfProgramAdmission) HookPrograms(hook string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.hooks[hook]
	if state == nil || len(state.entries) == 0 {
		return nil
	}
	names := make([]string, len(state.entries))
	for i, entry := range state.entries {
		names[i] = entry.name
	}
	return names
}

// Stats returns a summary of the admission state.
func (g *BpfProgramAdmission) Stats() AdmissionStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	attached := 0
	for _, state := range g.hooks {
		attached += len(state.entries)
	}
	return AdmissionStats{
		Maps:     len(g.maps),
		Loaded:   len(g.programs),
		Attached: attached,
		Hooks:    len(g.hooks),
	}
}

// Snapshot exports maps, programs and hook attach order.
func (g *BpfProgramAdmission) Snapshot() ([]byte, error) {
	snapshot := admissionSnapshot{Version: snapshotVersion}
	g.mu.Lock()
	snapshot.NextLoad = g.nextLoad

	names := make([]string, 0, len(g.maps))
	for name := range g.maps {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		spec := g.maps[name]
		snapshot.Maps = append(snapshot.Maps, snapshotMap{
			Name:      spec.Name,
			MapType:   spec.MapType,
			KeySize:   spec.KeySize,
			ValueSize: spec.ValueSize,
		})
	}

	loaded := make([]*admittedProgram, 0, len(g.programs))
	for _, program := range g.programs {
		loaded = append(loaded, program)
	}
	sort.Slice(loaded, func(i, j int) bool {
		if loaded[i].info.LoadOrder != loaded[j].info.LoadOrder {
			return loaded[i].info.LoadOrder < loaded[j].info.LoadOrder
		}
		return loaded[i].info.Name < loaded[j].info.Name
	})
	for _, program := range loaded {
		snapshot.Programs = append(snapshot.Programs, snapshotProgram{
			Name:         program.info.Name,
			Type:         program.info.Type,
			Instructions: program.info.Instructions,
			Helpers:      cloneStrings(program.info.Helpers),
			Maps:         cloneStrings(program.info.Maps),
			LoadOrder:    program.info.LoadOrder,
		})
	}

	hookNames := make([]string, 0, len(g.hooks))
	for hook := range g.hooks {
		hookNames = append(hookNames, hook)
	}
	sort.Strings(hookNames)
	for _, hook := range hookNames {
		state := g.hooks[hook]
		entryList := make([]snapshotHookEntry, len(state.entries))
		for i, entry := range state.entries {
			entryList[i] = snapshotHookEntry{Name: entry.name, Order: entry.order}
		}
		snapshot.Hooks = append(snapshot.Hooks, snapshotHook{
			Name:      hook,
			NextOrder: state.nextOrder,
			Programs:  entryList,
		})
	}
	g.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole admission state from a snapshot.
func (g *BpfProgramAdmission) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot admissionSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.NextLoad < 1 {
		return ErrBadSnapshot
	}

	maps := make(map[string]MapSpec, len(snapshot.Maps))
	for _, item := range snapshot.Maps {
		spec := MapSpec{Name: item.Name, MapType: item.MapType, KeySize: item.KeySize, ValueSize: item.ValueSize}
		if !validMapSpec(spec) {
			return ErrBadSnapshot
		}
		if _, exists := maps[spec.Name]; exists {
			return ErrBadSnapshot
		}
		maps[spec.Name] = spec
	}

	programs := make(map[string]*admittedProgram, len(snapshot.Programs))
	loadOrders := make(map[int]struct{}, len(snapshot.Programs))
	maxLoadOrder := 0
	for _, item := range snapshot.Programs {
		if !nonBlank(item.Name) || !nonBlank(item.Type) || item.Instructions <= 0 {
			return ErrBadSnapshot
		}
		budget, knownType := g.cfg.TypeBudgets[item.Type]
		if !knownType || item.Instructions > budget {
			return ErrBadSnapshot
		}
		if !helpersAllowed(g.cfg.AllowedHelpers[item.Type], item.Helpers) {
			return ErrBadSnapshot
		}
		for _, name := range item.Maps {
			if _, exists := maps[name]; !exists {
				return ErrBadSnapshot
			}
		}
		if item.LoadOrder < 1 {
			return ErrBadSnapshot
		}
		if _, exists := loadOrders[item.LoadOrder]; exists {
			return ErrBadSnapshot
		}
		if _, exists := programs[item.Name]; exists {
			return ErrBadSnapshot
		}
		loadOrders[item.LoadOrder] = struct{}{}
		if item.LoadOrder > maxLoadOrder {
			maxLoadOrder = item.LoadOrder
		}
		programs[item.Name] = &admittedProgram{info: ProgramInfo{
			Name:         item.Name,
			Type:         item.Type,
			Instructions: item.Instructions,
			Helpers:      uniqueSorted(item.Helpers),
			Maps:         uniqueSorted(item.Maps),
			LoadOrder:    item.LoadOrder,
		}}
	}
	if len(programs) > g.cfg.MaxPrograms || snapshot.NextLoad <= maxLoadOrder {
		return ErrBadSnapshot
	}

	hooks := make(map[string]*hookState, len(snapshot.Hooks))
	attachedNames := make(map[string]struct{}, len(programs))
	for _, item := range snapshot.Hooks {
		if !nonBlank(item.Name) || item.NextOrder < 1 || len(item.Programs) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := hooks[item.Name]; exists {
			return ErrBadSnapshot
		}
		if len(item.Programs) > g.cfg.MaxAttachPerHook {
			return ErrBadSnapshot
		}
		state := &hookState{nextOrder: item.NextOrder}
		usedOrders := make(map[int]struct{}, len(item.Programs))
		previousOrder := 0
		for _, entry := range item.Programs {
			program, exists := programs[entry.Name]
			if !exists || entry.Order < 1 {
				return ErrBadSnapshot
			}
			if _, exists := attachedNames[entry.Name]; exists {
				return ErrBadSnapshot
			}
			if _, exists := usedOrders[entry.Order]; exists || entry.Order <= previousOrder {
				return ErrBadSnapshot
			}
			if item.NextOrder <= entry.Order {
				return ErrBadSnapshot
			}
			usedOrders[entry.Order] = struct{}{}
			previousOrder = entry.Order
			program.info.Attached = true
			program.info.AttachedHook = item.Name
			program.attachOrder = entry.Order
			attachedNames[entry.Name] = struct{}{}
			state.entries = append(state.entries, hookEntry{name: entry.Name, order: entry.Order})
		}
		hooks[item.Name] = state
	}

	g.maps = maps
	g.programs = programs
	g.hooks = hooks
	g.nextLoad = snapshot.NextLoad
	return nil
}

const snapshotVersion = 1

type admissionSnapshot struct {
	Version  int               `json:"version"`
	NextLoad int               `json:"next_load"`
	Maps     []snapshotMap     `json:"maps"`
	Programs []snapshotProgram `json:"programs"`
	Hooks    []snapshotHook    `json:"hooks"`
}

type snapshotMap struct {
	Name      string `json:"name"`
	MapType   string `json:"map_type"`
	KeySize   int    `json:"key_size"`
	ValueSize int    `json:"value_size"`
}

type snapshotProgram struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Instructions int      `json:"instructions"`
	Helpers      []string `json:"helpers"`
	Maps         []string `json:"maps"`
	LoadOrder    int      `json:"load_order"`
}

type snapshotHook struct {
	Name      string              `json:"name"`
	NextOrder int                 `json:"next_order"`
	Programs  []snapshotHookEntry `json:"programs"`
}

type snapshotHookEntry struct {
	Name  string `json:"name"`
	Order int    `json:"order"`
}

func cloneConfig(cfg BpfConfig) BpfConfig {
	cloned := BpfConfig{MaxAttachPerHook: cfg.MaxAttachPerHook, MaxPrograms: cfg.MaxPrograms}
	if cfg.TypeBudgets != nil {
		cloned.TypeBudgets = make(map[string]int, len(cfg.TypeBudgets))
		for name, budget := range cfg.TypeBudgets {
			cloned.TypeBudgets[name] = budget
		}
	}
	if cfg.AllowedHelpers != nil {
		cloned.AllowedHelpers = make(map[string][]string, len(cfg.AllowedHelpers))
		for name, helpers := range cfg.AllowedHelpers {
			cloned.AllowedHelpers[name] = cloneStrings(helpers)
		}
	}
	return cloned
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneProgramInfo(info ProgramInfo) ProgramInfo {
	info.Helpers = cloneStrings(info.Helpers)
	info.Maps = cloneStrings(info.Maps)
	return info
}

func uniqueSorted(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	sorted := make([]string, 0, len(set))
	for value := range set {
		sorted = append(sorted, value)
	}
	sort.Strings(sorted)
	return sorted
}

func helpersAllowed(allowed []string, requested []string) bool {
	set := make(map[string]struct{}, len(allowed))
	for _, helper := range allowed {
		set[helper] = struct{}{}
	}
	for _, helper := range requested {
		if _, exists := set[helper]; !exists {
			return false
		}
	}
	return true
}

func validMapSpec(spec MapSpec) bool {
	return nonBlank(spec.Name) && nonBlank(spec.MapType) && spec.KeySize > 0 && spec.ValueSize > 0
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func stateEntries(state *hookState) []hookEntry {
	if state == nil {
		return nil
	}
	return state.entries
}
