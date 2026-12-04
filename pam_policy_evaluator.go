package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Sentinel errors reported by the stack evaluator.
var (
	ErrBadConfig       = errors.New("invalid evaluator config")
	ErrInvalidStack    = errors.New("invalid stack line")
	ErrServiceNotFound = errors.New("service stack not found")
	ErrStackNotFound   = errors.New("referenced substack not found")
	ErrIncludeCycle    = errors.New("include graph contains a cycle")
	ErrIncludeDepth    = errors.New("include depth budget exceeded")
	ErrStackTooLarge   = errors.New("stack line budget exceeded")
	ErrEmptyStack      = errors.New("no lines for the requested stack type")
	ErrBadResult       = errors.New("invalid module result")
	ErrBadSnapshot     = errors.New("malformed stack snapshot")
)

const snapshotVersion = 1

// PamConfig carries the include depth and stack length budgets.
type PamConfig struct {
	MaxIncludeDepth int
	MaxStackLines   int
}

// StackLine is one line of a service stack or substack.
type StackLine struct {
	Type    string
	Control string
	Module  string
}

// ModuleResult is the recorded outcome of one module.
type ModuleResult struct {
	Module  string
	Outcome string
}

// Step is one evaluated line in a deterministic trace.
type Step struct {
	Index   int
	Stack   string
	Depth   int
	Control string
	Module  string
	Outcome string
	Effect  string
}

// StackVerdict is the final decision of one stack evaluation.
type StackVerdict struct {
	Allowed   bool
	DecidedBy string
	Reason    string
	Steps     int
}

// PamStats reports cumulative counters.
type PamStats struct {
	StackLoads  int
	Evaluations int
	Allows      int
	Denials     int
}

// PamPolicyEvaluator owns service stacks and their referenced substacks.
type PamPolicyEvaluator struct {
	cfg PamConfig
	mu  sync.Mutex

	services  map[string][]StackLine
	substacks map[string][]StackLine
	stats     PamStats
}

// NewPamPolicyEvaluator builds an empty evaluator with the given limits.
func NewPamPolicyEvaluator(cfg PamConfig) *PamPolicyEvaluator {
	return &PamPolicyEvaluator{
		cfg:       cfg,
		services:  make(map[string][]StackLine),
		substacks: make(map[string][]StackLine),
	}
}

// Config returns the evaluator's current limits.
func (e *PamPolicyEvaluator) Config() PamConfig {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.cfg
}

// LoadService atomically replaces one service stack.
func (e *PamPolicyEvaluator) LoadService(service string, lines []StackLine) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return err
	}
	next, err := validateAndCopyLines(lines, e.cfg.MaxStackLines, ErrInvalidStack, ErrStackTooLarge)
	if err != nil {
		return err
	}
	if e.services == nil {
		e.services = make(map[string][]StackLine)
	}
	e.services[service] = next
	e.stats.StackLoads++
	return nil
}

// LoadSubstack atomically replaces one referenced substack.
func (e *PamPolicyEvaluator) LoadSubstack(name string, lines []StackLine) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return err
	}
	next, err := validateAndCopyLines(lines, e.cfg.MaxStackLines, ErrInvalidStack, ErrStackTooLarge)
	if err != nil {
		return err
	}
	if e.substacks == nil {
		e.substacks = make(map[string][]StackLine)
	}
	e.substacks[name] = next
	e.stats.StackLoads++
	return nil
}

// RemoveService removes one service stack.
func (e *PamPolicyEvaluator) RemoveService(service string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.services[service]; !ok {
		return ErrServiceNotFound
	}
	delete(e.services, service)
	return nil
}

// Evaluate runs one stack type of a service with the recorded module results.
func (e *PamPolicyEvaluator) Evaluate(service, stackType string, results []ModuleResult) (StackVerdict, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return StackVerdict{}, err
	}
	lines, ok := e.services[service]
	if !ok {
		return StackVerdict{}, ErrServiceNotFound
	}
	if !validType(stackType) {
		return StackVerdict{}, ErrInvalidStack
	}
	if !hasType(lines, stackType) {
		return StackVerdict{}, ErrEmptyStack
	}
	indexed, err := indexResults(results)
	if err != nil {
		return StackVerdict{}, err
	}

	steps, state, early, err := e.runStack(service, lines, stackType, 0, make(map[string]bool), &evalState{}, indexed)
	if err != nil {
		return StackVerdict{}, err
	}

	var verdict StackVerdict
	if early != nil {
		verdict = StackVerdict{Allowed: early.allowed, DecidedBy: early.decidedBy, Reason: early.reason}
	} else {
		verdict = state.verdict()
	}
	verdict.Steps = len(steps)

	e.stats.Evaluations++
	if verdict.Allowed {
		e.stats.Allows++
	} else {
		e.stats.Denials++
	}
	return verdict, nil
}

// Explain returns the deterministic evaluation trace of one stack type.
func (e *PamPolicyEvaluator) Explain(service, stackType string, results []ModuleResult) ([]Step, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return nil, err
	}
	lines, ok := e.services[service]
	if !ok {
		return nil, ErrServiceNotFound
	}
	if !validType(stackType) {
		return nil, ErrInvalidStack
	}
	if !hasType(lines, stackType) {
		return nil, ErrEmptyStack
	}
	indexed, err := indexResults(results)
	if err != nil {
		return nil, err
	}

	steps, _, _, err := e.runStack(service, lines, stackType, 0, make(map[string]bool), &evalState{}, indexed)
	if err != nil {
		return nil, err
	}
	return steps, nil
}

// Services returns the number of loaded service stacks.
func (e *PamPolicyEvaluator) Services() int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return len(e.services)
}

// Substacks returns the number of loaded referenced stacks.
func (e *PamPolicyEvaluator) Substacks() int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return len(e.substacks)
}

// Validate checks the include graph of one service for missing stacks, cycles and depth.
func (e *PamPolicyEvaluator) Validate(service string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return err
	}
	lines, ok := e.services[service]
	if !ok {
		return ErrServiceNotFound
	}
	path := make(map[string]bool)
	for _, line := range lines {
		if !isReference(line.Control) {
			continue
		}
		if err := e.validateReference(line.Module, 0, path); err != nil {
			return err
		}
	}
	return nil
}

// Stats returns cumulative counters.
func (e *PamPolicyEvaluator) Stats() PamStats {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.stats
}

type snapshotState struct {
	Version   int                    `json:"version"`
	Config    PamConfig              `json:"config"`
	Services  map[string][]StackLine `json:"services"`
	Substacks map[string][]StackLine `json:"substacks"`
	Stats     PamStats               `json:"stats"`
}

// Snapshot exports config, services, substacks and counters.
func (e *PamPolicyEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return nil, err
	}
	snapshot := snapshotState{
		Version:   snapshotVersion,
		Config:    e.cfg,
		Services:  copyStackMap(e.services),
		Substacks: copyStackMap(e.substacks),
		Stats:     e.stats,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *PamPolicyEvaluator) Restore(data []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := validateConfig(e.cfg); err != nil {
		return err
	}

	var snapshot snapshotState
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || validateConfig(snapshot.Config) != nil ||
		snapshot.Stats.StackLoads < 0 ||
		snapshot.Stats.Evaluations < 0 || snapshot.Stats.Allows < 0 || snapshot.Stats.Denials < 0 {
		return ErrBadSnapshot
	}

	nextConfig := e.cfg
	if nextConfig.MaxIncludeDepth == 0 {
		nextConfig.MaxIncludeDepth = snapshot.Config.MaxIncludeDepth
	}
	if nextConfig.MaxStackLines == 0 {
		nextConfig.MaxStackLines = snapshot.Config.MaxStackLines
	}

	services, err := restoreStackMap(snapshot.Services, nextConfig.MaxStackLines)
	if err != nil {
		return err
	}
	substacks, err := restoreStackMap(snapshot.Substacks, nextConfig.MaxStackLines)
	if err != nil {
		return err
	}

	e.cfg = nextConfig
	e.services = services
	e.substacks = substacks
	e.stats = snapshot.Stats
	return nil
}

type decision struct {
	allowed   bool
	decidedBy string
	reason    string
}

type evalState struct {
	requiredFailed   bool
	requiredFailedBy string
	requiredOK       bool
	requiredOKBy     string
	optionalOK       bool
	optionalOKBy     string
}

func (s *evalState) verdict() StackVerdict {
	if s.requiredFailed {
		return StackVerdict{Allowed: false, DecidedBy: s.requiredFailedBy, Reason: "required-failed"}
	}
	if s.requiredOK {
		return StackVerdict{Allowed: true, DecidedBy: s.requiredOKBy}
	}
	if s.optionalOK {
		return StackVerdict{Allowed: true, DecidedBy: s.optionalOKBy, Reason: "optional-success"}
	}
	return StackVerdict{Allowed: false, Reason: "default-deny"}
}

func (e *PamPolicyEvaluator) runStack(stackName string, lines []StackLine, stackType string, depth int, path map[string]bool, state *evalState, results map[string]string) ([]Step, *evalState, *decision, error) {
	steps := make([]Step, 0, len(lines))
	for index, line := range lines {
		if line.Type != stackType {
			continue
		}

		switch line.Control {
		case "include", "substack":
			target, ok := e.substacks[line.Module]
			if !ok {
				return nil, nil, nil, ErrStackNotFound
			}
			if path[line.Module] {
				return nil, nil, nil, ErrIncludeCycle
			}
			if e.cfg.MaxIncludeDepth > 0 && depth+1 > e.cfg.MaxIncludeDepth {
				return nil, nil, nil, ErrIncludeDepth
			}

			if line.Control == "include" {
				path[line.Module] = true
				childSteps, _, early, err := e.runStack(line.Module, target, stackType, depth+1, path, state, results)
				delete(path, line.Module)
				if err != nil {
					return nil, nil, nil, err
				}
				steps = append(steps, childSteps...)
				if early != nil {
					return steps, state, early, nil
				}
				continue
			}

			childState := &evalState{}
			path[line.Module] = true
			childSteps, _, early, err := e.runStack(line.Module, target, stackType, depth+1, path, childState, results)
			delete(path, line.Module)
			if err != nil {
				return nil, nil, nil, err
			}
			steps = append(steps, childSteps...)

			allowed := false
			if early != nil {
				allowed = early.allowed
			} else {
				allowed = childState.verdict().Allowed
			}
			if allowed {
				if !state.requiredOK {
					state.requiredOK = true
					state.requiredOKBy = line.Module
				}
			} else if !state.requiredFailed {
				state.requiredFailed = true
				state.requiredFailedBy = line.Module
			}
			continue
		}

		outcome, ok := results[line.Module]
		if !ok {
			outcome = "failure"
		}
		step := Step{
			Index:   index,
			Stack:   stackName,
			Depth:   depth,
			Control: line.Control,
			Module:  line.Module,
			Outcome: outcome,
		}

		if outcome == "ignore" {
			step.Effect = "ignored"
			steps = append(steps, step)
			continue
		}

		switch line.Control {
		case "required":
			if outcome == "failure" {
				step.Effect = "required-failed"
				if !state.requiredFailed {
					state.requiredFailed = true
					state.requiredFailedBy = line.Module
				}
			} else if !state.requiredOK {
				state.requiredOK = true
				state.requiredOKBy = line.Module
			}
			steps = append(steps, step)
		case "requisite":
			if outcome == "failure" {
				step.Effect = "requisite-failed"
				steps = append(steps, step)
				return steps, state, &decision{allowed: false, decidedBy: line.Module, reason: "requisite-failed"}, nil
			}
			if !state.requiredOK {
				state.requiredOK = true
				state.requiredOKBy = line.Module
			}
			steps = append(steps, step)
		case "sufficient":
			if outcome == "success" {
				if state.requiredFailed {
					step.Effect = "ignored"
					steps = append(steps, step)
					continue
				}
				step.Effect = "sufficient-success"
				steps = append(steps, step)
				return steps, state, &decision{allowed: true, decidedBy: line.Module, reason: "sufficient-success"}, nil
			}
			steps = append(steps, step)
		case "optional":
			if outcome == "success" {
				step.Effect = "optional-success"
				if !state.optionalOK {
					state.optionalOK = true
					state.optionalOKBy = line.Module
				}
			} else {
				step.Effect = "ignored"
			}
			steps = append(steps, step)
		}
	}
	return steps, state, nil, nil
}

func (e *PamPolicyEvaluator) validateReference(name string, depth int, path map[string]bool) error {
	lines, ok := e.substacks[name]
	if !ok {
		return ErrStackNotFound
	}
	if path[name] {
		return ErrIncludeCycle
	}
	if e.cfg.MaxIncludeDepth > 0 && depth+1 > e.cfg.MaxIncludeDepth {
		return ErrIncludeDepth
	}

	path[name] = true
	defer delete(path, name)
	for _, line := range lines {
		if !isReference(line.Control) {
			continue
		}
		if err := e.validateReference(line.Module, depth+1, path); err != nil {
			return err
		}
	}
	return nil
}

func validateConfig(cfg PamConfig) error {
	if cfg.MaxIncludeDepth < 0 || cfg.MaxStackLines < 0 {
		return ErrBadConfig
	}
	return nil
}

func validateAndCopyLines(lines []StackLine, maxLines int, invalidErr, tooLargeErr error) ([]StackLine, error) {
	if maxLines > 0 && len(lines) > maxLines {
		return nil, tooLargeErr
	}
	out := make([]StackLine, len(lines))
	for i, line := range lines {
		if !validType(line.Type) || !validControl(line.Control) {
			return nil, invalidErr
		}
		module := strings.TrimSpace(line.Module)
		if module == "" {
			return nil, invalidErr
		}
		out[i] = StackLine{Type: line.Type, Control: line.Control, Module: module}
	}
	return out, nil
}

func validType(value string) bool {
	switch value {
	case "auth", "account", "password", "session":
		return true
	default:
		return false
	}
}

func validControl(value string) bool {
	switch value {
	case "required", "requisite", "sufficient", "optional", "include", "substack":
		return true
	default:
		return false
	}
}

func isReference(control string) bool {
	return control == "include" || control == "substack"
}

func hasType(lines []StackLine, stackType string) bool {
	for _, line := range lines {
		if line.Type == stackType {
			return true
		}
	}
	return false
}

func indexResults(results []ModuleResult) (map[string]string, error) {
	indexed := make(map[string]string, len(results))
	for _, result := range results {
		module := strings.TrimSpace(result.Module)
		if module == "" {
			return nil, ErrBadResult
		}
		if result.Outcome != "success" && result.Outcome != "failure" && result.Outcome != "ignore" {
			return nil, ErrBadResult
		}
		if _, exists := indexed[module]; exists {
			return nil, ErrBadResult
		}
		indexed[module] = result.Outcome
	}
	return indexed, nil
}

func copyStackMap(source map[string][]StackLine) map[string][]StackLine {
	result := make(map[string][]StackLine, len(source))
	for name, lines := range source {
		result[name] = append([]StackLine(nil), lines...)
	}
	return result
}

func restoreStackMap(source map[string][]StackLine, maxLines int) (map[string][]StackLine, error) {
	result := make(map[string][]StackLine, len(source))
	for name, lines := range source {
		copied, err := validateAndCopyLines(lines, maxLines, ErrBadSnapshot, ErrBadSnapshot)
		if err != nil {
			return nil, err
		}
		result[name] = copied
	}
	return result, nil
}
