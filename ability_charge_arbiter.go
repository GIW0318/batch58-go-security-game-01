package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the charge arbiter.
var (
	ErrInvalidDefinition = errors.New("invalid ability definition")
	ErrAbilityExists     = errors.New("ability already registered")
	ErrAbilityNotFound   = errors.New("ability not registered")
	ErrAbilityLimit      = errors.New("ability registration limit reached")
	ErrTickRegression    = errors.New("tick regression")
	ErrStaleFrame        = errors.New("stale cast frame")
	ErrDuplicateOrder    = errors.New("duplicate cast order")
	ErrBadRate           = errors.New("recharge rate out of range")
	ErrBadSnapshot       = errors.New("malformed charge snapshot")
)

// Cast outcomes returned for one intent.
const (
	CastAccepted       = "accepted"
	CastNoCharge       = "no_charge"
	CastUnknownAbility = "unknown_ability"
)

// ArbiterConfig carries the hard limits of the arbitration ledger.
type ArbiterConfig struct {
	MaxAbilities         int
	MaxChargesPerAbility int
	MaxRate              uint64
	EventLogLimit        int
}

// AbilityDef describes one player ability and its charge profile.
type AbilityDef struct {
	PlayerID       string
	AbilityID      string
	MaxCharges     int
	RechargeTicks  uint64
	InitialCharges int
}

// ChargeState is the read-only charge view of one ability.
type ChargeState struct {
	PlayerID          string
	AbilityID         string
	Charges           int
	MaxCharges        int
	RechargeTicks     uint64
	RechargeRemaining uint64
	Recharging        bool
	Rate              uint64
}

// CastIntent is one cast request inside a logical frame.
type CastIntent struct {
	Order     uint32
	PlayerID  string
	AbilityID string
}

// CastResult is the verdict of one cast intent.
type CastResult struct {
	Order        uint32
	PlayerID     string
	AbilityID    string
	Accepted     bool
	Outcome      string
	ChargesAfter int
}

// RechargeEvent is emitted when a tick restores at least one charge.
type RechargeEvent struct {
	Tick         uint64
	PlayerID     string
	AbilityID    string
	ChargesAfter int
}

// AbilityChargeArbiter owns per-player ability charges and the single
// recharge timer that refills them one charge at a time.
type AbilityChargeArbiter struct {
	cfg ArbiterConfig
	mu  sync.Mutex
}

// NewAbilityChargeArbiter builds an empty ledger with the given limits.
func NewAbilityChargeArbiter(cfg ArbiterConfig) *AbilityChargeArbiter {
	return &AbilityChargeArbiter{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (a *AbilityChargeArbiter) Config() ArbiterConfig {
	return a.cfg
}

// Register adds one ability definition for a player.
func (a *AbilityChargeArbiter) Register(def AbilityDef) error {
	return errNotImplemented
}

// SetRate changes the recharge rate applied to one player's abilities.
func (a *AbilityChargeArbiter) SetRate(playerID string, rate uint64) error {
	return errNotImplemented
}

// AdvanceTo moves the logical clock forward and settles recharges.
func (a *AbilityChargeArbiter) AdvanceTo(tick uint64) ([]RechargeEvent, error) {
	return nil, errNotImplemented
}

// CastBatch resolves one frame of cast intents in order.
func (a *AbilityChargeArbiter) CastBatch(frame uint64, intents []CastIntent) ([]CastResult, error) {
	return nil, errNotImplemented
}

// Charges returns the charge view of one ability.
func (a *AbilityChargeArbiter) Charges(playerID, abilityID string) (ChargeState, bool) {
	return ChargeState{}, false
}

// Tick returns the current logical tick.
func (a *AbilityChargeArbiter) Tick() uint64 {
	return 0
}

// AbilityCount returns the number of registered abilities.
func (a *AbilityChargeArbiter) AbilityCount() int {
	return 0
}

// Events returns a copy of the retained recharge events.
func (a *AbilityChargeArbiter) Events() []RechargeEvent {
	return nil
}

// ClearEvents drops every retained recharge event.
func (a *AbilityChargeArbiter) ClearEvents() {
}

// Snapshot exports the whole ledger with absolute tick and progress.
func (a *AbilityChargeArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (a *AbilityChargeArbiter) Restore(data []byte) error {
	return errNotImplemented
}
