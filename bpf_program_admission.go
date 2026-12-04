package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg BpfConfig
	mu  sync.Mutex
}

// NewBpfProgramAdmission builds an empty admission guard.
func NewBpfProgramAdmission(cfg BpfConfig) *BpfProgramAdmission {
	return &BpfProgramAdmission{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *BpfProgramAdmission) Config() BpfConfig {
	return g.cfg
}

// RegisterMap registers one map description by name.
func (g *BpfProgramAdmission) RegisterMap(spec MapSpec) error {
	return errNotImplemented
}

// Load admits one program after budget and reference checks.
func (g *BpfProgramAdmission) Load(req ProgramRequest) (ProgramInfo, error) {
	return ProgramInfo{}, errNotImplemented
}

// Attach attaches one loaded program to a hook.
func (g *BpfProgramAdmission) Attach(name, hook string) (AttachResult, error) {
	return AttachResult{}, errNotImplemented
}

// Detach removes one program from its hook without unloading it.
func (g *BpfProgramAdmission) Detach(name string) error {
	return errNotImplemented
}

// Replace atomically swaps the single program of one hook.
func (g *BpfProgramAdmission) Replace(hook, name string) (AttachResult, error) {
	return AttachResult{}, errNotImplemented
}

// Unload removes one program that is not attached.
func (g *BpfProgramAdmission) Unload(name string) error {
	return errNotImplemented
}

// Program returns the read view of one loaded program.
func (g *BpfProgramAdmission) Program(name string) (ProgramInfo, bool) {
	return ProgramInfo{}, false
}

// HookPrograms returns the program names of one hook in attach order.
func (g *BpfProgramAdmission) HookPrograms(hook string) []string {
	return nil
}

// Stats returns a summary of the admission state.
func (g *BpfProgramAdmission) Stats() AdmissionStats {
	return AdmissionStats{}
}

// Snapshot exports maps, programs and hook attach order.
func (g *BpfProgramAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole admission state from a snapshot.
func (g *BpfProgramAdmission) Restore(data []byte) error {
	return errNotImplemented
}
