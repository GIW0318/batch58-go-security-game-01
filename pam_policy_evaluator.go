package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
}

// NewPamPolicyEvaluator builds an empty evaluator with the given limits.
func NewPamPolicyEvaluator(cfg PamConfig) *PamPolicyEvaluator {
	return &PamPolicyEvaluator{cfg: cfg}
}

// Config returns the limits the evaluator was built with.
func (e *PamPolicyEvaluator) Config() PamConfig {
	return e.cfg
}

// LoadService atomically replaces one service stack.
func (e *PamPolicyEvaluator) LoadService(service string, lines []StackLine) error {
	return errNotImplemented
}

// LoadSubstack atomically replaces one referenced substack.
func (e *PamPolicyEvaluator) LoadSubstack(name string, lines []StackLine) error {
	return errNotImplemented
}

// RemoveService removes one service stack.
func (e *PamPolicyEvaluator) RemoveService(service string) error {
	return errNotImplemented
}

// Evaluate runs one stack type of a service with the recorded module results.
func (e *PamPolicyEvaluator) Evaluate(service, stackType string, results []ModuleResult) (StackVerdict, error) {
	return StackVerdict{}, errNotImplemented
}

// Explain returns the deterministic evaluation trace of one stack type.
func (e *PamPolicyEvaluator) Explain(service, stackType string, results []ModuleResult) ([]Step, error) {
	return nil, errNotImplemented
}

// Services returns the number of loaded service stacks.
func (e *PamPolicyEvaluator) Services() int {
	return 0
}

// Substacks returns the number of loaded referenced stacks.
func (e *PamPolicyEvaluator) Substacks() int {
	return 0
}

// Validate checks the include graph of one service for missing stacks, cycles and depth.
func (e *PamPolicyEvaluator) Validate(service string) error {
	return errNotImplemented
}

// Stats returns cumulative counters.
func (e *PamPolicyEvaluator) Stats() PamStats {
	return PamStats{}
}

// Snapshot exports services, substacks and counters.
func (e *PamPolicyEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *PamPolicyEvaluator) Restore(data []byte) error {
	return errNotImplemented
}
