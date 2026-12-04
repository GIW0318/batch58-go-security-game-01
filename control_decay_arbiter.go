package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the control diminishing arbiter.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrTargetExists    = errors.New("target already registered")
	ErrTargetNotFound  = errors.New("target not found")
	ErrTargetLimit     = errors.New("target limit reached")
	ErrUnknownCategory = errors.New("unknown control category")
	ErrTickRegression  = errors.New("tick moved backwards")
	ErrBadSnapshot     = errors.New("malformed control snapshot")
)

// Control category values.
const (
	ControlStun    = "stun"
	ControlRoot    = "root"
	ControlSilence = "silence"
)

// DiminishConfig carries the stage ladder and the reset window.
type DiminishConfig struct {
	MaxTargets       int
	StagePercents    []int64
	ResetWindowTicks uint64
}

// ControlResult reports one control application.
type ControlResult struct {
	TargetID       string
	Category       string
	Stage          int
	EffectiveTicks uint64
	Immune         bool
	AppliedTick    uint64
}

// ActiveControl is one control effect currently ticking on a target.
type ActiveControl struct {
	TargetID       string
	Category       string
	Stage          int
	StartTick      uint64
	EndTick        uint64
	EffectiveTicks uint64
}

// ControlDecayArbiter tracks per-target control stages and active effects.
type ControlDecayArbiter struct {
	cfg DiminishConfig
	mu  sync.Mutex
}

// NewControlDecayArbiter builds an empty arbiter.
func NewControlDecayArbiter(cfg DiminishConfig) *ControlDecayArbiter {
	return &ControlDecayArbiter{cfg: cfg}
}

// Config returns the configuration the arbiter was built with.
func (a *ControlDecayArbiter) Config() DiminishConfig {
	return a.cfg
}

// RegisterTarget registers one controllable target.
func (a *ControlDecayArbiter) RegisterTarget(targetID string) error {
	return errNotImplemented
}

// ApplyControl applies one control category to a target.
func (a *ControlDecayArbiter) ApplyControl(targetID, category string, baseTicks uint64) (ControlResult, error) {
	return ControlResult{}, errNotImplemented
}

// Advance moves the deterministic tick forward.
func (a *ControlDecayArbiter) Advance(tick uint64) error {
	return errNotImplemented
}

// ActiveEffect returns the active effect of one target and category.
func (a *ControlDecayArbiter) ActiveEffect(targetID, category string) (ActiveControl, bool) {
	return ActiveControl{}, false
}

// StageOf returns the current stage of one target and category.
func (a *ControlDecayArbiter) StageOf(targetID, category string) (int, bool) {
	return 0, false
}

// ExpireEffects removes effects whose end tick has been reached.
func (a *ControlDecayArbiter) ExpireEffects() int {
	return 0
}

// ResetTarget clears stages, effects and counters of one target.
func (a *ControlDecayArbiter) ResetTarget(targetID string) bool {
	return false
}

// TargetCount returns the number of registered targets.
func (a *ControlDecayArbiter) TargetCount() int {
	return 0
}

// ImmuneCount returns how many immune conclusions one target has received.
func (a *ControlDecayArbiter) ImmuneCount(targetID string) int {
	return 0
}

// Snapshot exports targets, stages, effects, counters and the tick watermark.
func (a *ControlDecayArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ControlDecayArbiter) Restore(data []byte) error {
	return errNotImplemented
}
