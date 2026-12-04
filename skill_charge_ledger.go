package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the skill charge ledger.
var (
	ErrInvalidSkill    = errors.New("invalid skill spec")
	ErrInvalidAction   = errors.New("invalid action id")
	ErrInvalidConfig   = errors.New("invalid charge config")
	ErrSkillExists     = errors.New("skill already registered")
	ErrSkillNotFound   = errors.New("skill not found")
	ErrNoCharges       = errors.New("no skill charge available")
	ErrSkillLocked     = errors.New("skill locked")
	ErrGlobalCooldown  = errors.New("global cooldown active")
	ErrFrameRegression = errors.New("frame regression")
	ErrBadSnapshot     = errors.New("malformed skill charge snapshot")
)

// ChargeConfig carries the per-skill cap, recharge floor and global cooldown.
type ChargeConfig struct {
	MaxChargesPerSkill   int
	MinRechargeFrames    int64
	GlobalCooldownFrames int64
}

// SkillSpec is one registered skill definition.
type SkillSpec struct {
	SkillID        string
	MaxCharges     int
	RechargeFrames int64
}

// SkillState is the queryable charge state of one skill.
type SkillState struct {
	SkillID         string
	MaxCharges      int
	Charges         int
	RechargeFrames  int64
	NextChargeFrame int64
	LockedUntil     int64
}

// ConsumeResult is the receipt of one charge consumption.
type ConsumeResult struct {
	SkillID         string
	ActionID        string
	Frame           int64
	ChargesLeft     int
	NextChargeFrame int64
	Replay          bool
}

// ChargeGain reports charges restored for one skill by a frame advance.
type ChargeGain struct {
	SkillID string
	Gained  int
}

// AdvanceReport summarizes one frame advance.
type AdvanceReport struct {
	FromFrame int64
	ToFrame   int64
	Gains     []ChargeGain
}

// SkillChargeLedger owns charge states and the deterministic frame clock.
type SkillChargeLedger struct {
	cfg ChargeConfig
	mu  sync.Mutex
}

// NewSkillChargeLedger builds an empty ledger with the given limits.
func NewSkillChargeLedger(cfg ChargeConfig) *SkillChargeLedger {
	return &SkillChargeLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *SkillChargeLedger) Config() ChargeConfig {
	return l.cfg
}

// Frame returns the current frame.
func (l *SkillChargeLedger) Frame() int64 {
	return 0
}

// AdvanceTo moves the frame forward and restores due charges.
func (l *SkillChargeLedger) AdvanceTo(frame int64) (AdvanceReport, error) {
	return AdvanceReport{}, errNotImplemented
}

// RegisterSkill adds one skill at full charges.
func (l *SkillChargeLedger) RegisterSkill(spec SkillSpec) error {
	return errNotImplemented
}

// SkillCount returns the number of registered skills.
func (l *SkillChargeLedger) SkillCount() int {
	return 0
}

// Lookup returns the charge state of one skill.
func (l *SkillChargeLedger) Lookup(skillID string) (SkillState, bool) {
	return SkillState{}, false
}

// Charges returns the current charge count of one skill.
func (l *SkillChargeLedger) Charges(skillID string) (int, error) {
	return 0, errNotImplemented
}

// Ready reports whether one skill can be consumed now.
func (l *SkillChargeLedger) Ready(skillID string) (bool, error) {
	return false, errNotImplemented
}

// NextChargeFrame returns the next recharge frame, or zero when full.
func (l *SkillChargeLedger) NextChargeFrame(skillID string) (int64, error) {
	return 0, errNotImplemented
}

// Consume spends one charge and records an idempotent action receipt.
func (l *SkillChargeLedger) Consume(skillID, actionID string) (ConsumeResult, error) {
	return ConsumeResult{}, errNotImplemented
}

// LockUntil disables one skill until the given frame.
func (l *SkillChargeLedger) LockUntil(skillID string, frame int64) error {
	return errNotImplemented
}

// GlobalReady reports whether the global cooldown has ended.
func (l *SkillChargeLedger) GlobalReady() bool {
	return false
}

// Snapshot exports the frame, every skill state and the action receipts.
func (l *SkillChargeLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *SkillChargeLedger) Restore(data []byte) error {
	return errNotImplemented
}
