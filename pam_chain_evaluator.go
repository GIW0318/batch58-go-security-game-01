package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the chain evaluator.
var (
	ErrInvalidStack   = errors.New("invalid module stack")
	ErrUnknownPhase   = errors.New("unknown phase")
	ErrMissingOutcome = errors.New("missing module outcome")
	ErrSubstackLimit  = errors.New("substack depth or call limit exceeded")
	ErrBadSnapshot    = errors.New("malformed stack snapshot")
)

// Module control flags.
const (
	ControlRequired   = "required"
	ControlRequisite  = "requisite"
	ControlSufficient = "sufficient"
	ControlOptional   = "optional"
)

// Evaluation outcomes.
const (
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
)

// ChainConfig carries the stack structure limits.
type ChainConfig struct {
	MaxModulesPerPhase int
	MaxSubstackDepth   int
	MaxSubstackCalls   int
}

// ChainModule is one module entry of a stack.
type ChainModule struct {
	Name    string
	Control string
	Jump    string
}

// ChainOutcome is the outcome reported by one leaf module.
type ChainOutcome struct {
	Success bool
	Env     map[string]string
}

// ChainResult is one stack evaluation.
type ChainResult struct {
	Outcome       string
	RanModules    []string
	FailedModules []string
	Env           map[string]string
	StoppedBy     string
	Generation    int
	Jumps         int
}

// ChainStats holds evaluator counters.
type ChainStats struct {
	Installs    int
	Evaluations int
	Failures    int
	ModulesRun  int
	Generation  int
}

// PamChainEvaluator owns the installed module chains and the last session run.
type PamChainEvaluator struct {
	cfg         ChainConfig
	mu          sync.Mutex
	stacks      map[string][]ChainModule
	generation  int
	lastSession []string
	stats       ChainStats
}

// NewPamChainEvaluator builds an empty evaluator with the given limits.
func NewPamChainEvaluator(cfg ChainConfig) *PamChainEvaluator {
	return &PamChainEvaluator{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (e *PamChainEvaluator) Config() ChainConfig {
	return e.cfg
}

// Install validates and atomically replaces every named chain.
func (e *PamChainEvaluator) Install(stacks map[string][]ChainModule) error {
	return errNotImplemented
}

// Evaluate runs one phase chain against the supplied leaf outcomes.
func (e *PamChainEvaluator) Evaluate(phase string, outcomes map[string]ChainOutcome) (ChainResult, error) {
	return ChainResult{}, errNotImplemented
}

// CloseSession returns the last session modules in reverse execution order.
func (e *PamChainEvaluator) CloseSession() []string {
	return nil
}

// ModuleCount returns the number of modules in one installed phase.
func (e *PamChainEvaluator) ModuleCount(phase string) int {
	return 0
}

// Generation returns the current install generation.
func (e *PamChainEvaluator) Generation() int {
	return 0
}

// Stats returns evaluator counters.
func (e *PamChainEvaluator) Stats() ChainStats {
	return ChainStats{}
}

// Snapshot serialises the installed chains and the last session run.
func (e *PamChainEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the evaluator state from a snapshot.
func (e *PamChainEvaluator) Restore(data []byte) error {
	return errNotImplemented
}
