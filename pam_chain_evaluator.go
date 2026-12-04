package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// snapshotVersion is the on-disk snapshot format version.
const snapshotVersion = 1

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

// snapshotFormat is the serialised evaluator state.
type snapshotFormat struct {
	Version     int                      `json:"version"`
	Generation  int                      `json:"generation"`
	Stacks      map[string][]ChainModule `json:"stacks"`
	LastSession []string                 `json:"last_session"`
	Stats       ChainStats               `json:"stats"`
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

// evalRun carries the mutable state of one in-progress evaluation. It only
// exists on the stack of a single Evaluate call, so a limit error can be
// returned without ever publishing partial results.
type evalRun struct {
	stacks   map[string][]ChainModule
	outcomes map[string]ChainOutcome
	env      map[string]string
	ran      []string
	failed   []string
	active   map[string]bool
	jumps    int
	maxDepth int
	maxCalls int
}

// NewPamChainEvaluator builds an empty evaluator with the given limits.
func NewPamChainEvaluator(cfg ChainConfig) *PamChainEvaluator {
	return &PamChainEvaluator{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (e *PamChainEvaluator) Config() ChainConfig {
	return e.cfg
}

// validControl reports whether control is one of the supported flags.
func validControl(control string) bool {
	switch control {
	case ControlRequired, ControlRequisite, ControlSufficient, ControlOptional:
		return true
	default:
		return false
	}
}

// validateStacks builds a deep-copied, fully validated replacement map. Jump
// targets must resolve inside the same replacement set so an install is
// either accepted wholesale or rejected without touching existing state.
func validateStacks(stacks map[string][]ChainModule, cfg ChainConfig) (map[string][]ChainModule, error) {
	next := make(map[string][]ChainModule, len(stacks))
	for phase, mods := range stacks {
		if len(mods) > cfg.MaxModulesPerPhase {
			return nil, ErrInvalidStack
		}
		copied := make([]ChainModule, len(mods))
		for i, mod := range mods {
			if strings.TrimSpace(mod.Name) == "" {
				return nil, ErrInvalidStack
			}
			if !validControl(mod.Control) {
				return nil, ErrInvalidStack
			}
			copied[i] = mod
		}
		next[phase] = copied
	}
	for _, mods := range next {
		for _, mod := range mods {
			if mod.Jump != "" {
				if _, ok := next[mod.Jump]; !ok {
					return nil, ErrInvalidStack
				}
			}
		}
	}
	return next, nil
}

// Install validates and atomically replaces every named chain.
func (e *PamChainEvaluator) Install(stacks map[string][]ChainModule) error {
	next, err := validateStacks(stacks, e.cfg)
	if err != nil {
		return err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.stacks = next
	e.generation++
	e.stats.Installs++
	e.stats.Generation = e.generation
	return nil
}

// walk evaluates one phase chain at the given nesting depth. It returns the
// chain-level outcome and the module that stopped it (empty when the chain
// ran to completion). All ran/failed modules, environment and jump
// bookkeeping accumulate on the shared evalRun.
func (r *evalRun) walk(phase string, mods []ChainModule, depth int) (string, string, error) {
	if r.active[phase] {
		return "", "", ErrSubstackLimit
	}
	r.active[phase] = true
	defer delete(r.active, phase)

	requiredFailed := false
	chainFailed := false
	stopped := false
	stoppedBy := ""

	for _, mod := range mods {
		if mod.Jump != "" {
			if r.jumps >= r.maxCalls {
				return "", "", ErrSubstackLimit
			}
			if depth+1 > r.maxDepth {
				return "", "", ErrSubstackLimit
			}
			sub, ok := r.stacks[mod.Jump]
			if !ok {
				return "", "", ErrSubstackLimit
			}
			r.jumps++
			subOutcome, _, err := r.walk(mod.Jump, sub, depth+1)
			if err != nil {
				return "", "", err
			}
			r.applyControl(mod, subOutcome == OutcomeSuccess, &requiredFailed, &chainFailed, &stopped, &stoppedBy)
			if stopped {
				break
			}
			continue
		}

		outcome, ok := r.outcomes[mod.Name]
		if !ok {
			return "", "", ErrMissingOutcome
		}
		r.ran = append(r.ran, mod.Name)
		if outcome.Success {
			for key, value := range outcome.Env {
				r.env[key] = value
			}
		} else {
			r.failed = append(r.failed, mod.Name)
		}
		r.applyControl(mod, outcome.Success, &requiredFailed, &chainFailed, &stopped, &stoppedBy)
		if stopped {
			break
		}
	}

	if chainFailed {
		return OutcomeFailure, stoppedBy, nil
	}
	return OutcomeSuccess, stoppedBy, nil
}

// applyControl advances the chain decision flags for one module whose
// success value is already known.
func (r *evalRun) applyControl(mod ChainModule, success bool, requiredFailed, chainFailed, stopped *bool, stoppedBy *string) {
	switch mod.Control {
	case ControlRequired:
		if !success {
			*requiredFailed = true
			*chainFailed = true
		}
	case ControlRequisite:
		if !success {
			*chainFailed = true
			*stopped = true
			*stoppedBy = mod.Name
		}
	case ControlSufficient:
		if success && !*requiredFailed {
			*stopped = true
			*stoppedBy = mod.Name
		}
	case ControlOptional:
		// Optional modules never decide the chain outcome.
	}
}

// Evaluate runs one phase chain against the supplied leaf outcomes.
func (e *PamChainEvaluator) Evaluate(phase string, outcomes map[string]ChainOutcome) (ChainResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	chain, ok := e.stacks[phase]
	if !ok {
		return ChainResult{}, ErrUnknownPhase
	}

	run := &evalRun{
		stacks:   e.stacks,
		outcomes: outcomes,
		env:      make(map[string]string),
		active:   make(map[string]bool),
		maxDepth: e.cfg.MaxSubstackDepth,
		maxCalls: e.cfg.MaxSubstackCalls,
	}
	outcome, stoppedBy, err := run.walk(phase, chain, 0)
	if err != nil {
		return ChainResult{}, err
	}

	generation := e.generation
	e.lastSession = append([]string(nil), run.ran...)
	e.stats.Evaluations++
	if outcome == OutcomeFailure {
		e.stats.Failures++
	}
	e.stats.ModulesRun += len(run.ran)

	return ChainResult{
		Outcome:       outcome,
		RanModules:    run.ran,
		FailedModules: run.failed,
		Env:           run.env,
		StoppedBy:     stoppedBy,
		Generation:    generation,
		Jumps:         run.jumps,
	}, nil
}

// CloseSession returns the last session modules in reverse execution order.
func (e *PamChainEvaluator) CloseSession() []string {
	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.lastSession) == 0 {
		return []string{}
	}
	reversed := make([]string, len(e.lastSession))
	for i, name := range e.lastSession {
		reversed[len(e.lastSession)-1-i] = name
	}
	e.lastSession = nil
	return reversed
}

// ModuleCount returns the number of modules in one installed phase.
func (e *PamChainEvaluator) ModuleCount(phase string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.stacks[phase])
}

// Generation returns the current install generation.
func (e *PamChainEvaluator) Generation() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.generation
}

// Stats returns evaluator counters.
func (e *PamChainEvaluator) Stats() ChainStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats
}

// Snapshot serialises the installed chains and the last session run.
func (e *PamChainEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	stacks, err := validateStacks(e.stacks, e.cfg)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	snap := snapshotFormat{
		Version:     snapshotVersion,
		Generation:  e.generation,
		Stacks:      stacks,
		LastSession: append([]string(nil), e.lastSession...),
		Stats:       e.stats,
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the evaluator state from a snapshot.
func (e *PamChainEvaluator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap snapshotFormat
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	next, err := validateStacks(snap.Stacks, e.cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.stacks = next
	e.generation = snap.Generation
	e.lastSession = append([]string(nil), snap.LastSession...)
	e.stats = snap.Stats
	e.stats.Generation = snap.Generation
	return nil
}
