package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const (
	CastAccepted       = "accepted"
	CastNoCharge       = "no_charge"
	CastUnknownAbility = "unknown_ability"
	snapshotVersion    = 1
)

type ArbiterConfig struct {
	MaxAbilities         int
	MaxChargesPerAbility int
	MaxRate              uint64
	EventLogLimit        int
}

type AbilityDef struct {
	PlayerID       string
	AbilityID      string
	MaxCharges     int
	RechargeTicks  uint64
	InitialCharges int
}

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

type CastIntent struct {
	Order     uint32
	PlayerID  string
	AbilityID string
}

type CastResult struct {
	Order        uint32
	PlayerID     string
	AbilityID    string
	Accepted     bool
	Outcome      string
	ChargesAfter int
}

type RechargeEvent struct {
	Tick         uint64
	PlayerID     string
	AbilityID    string
	ChargesAfter int
}

type abilityKey struct {
	PlayerID  string
	AbilityID string
}

type abilityState struct {
	def        AbilityDef
	charges    int
	remaining  uint64
	recharging bool
}

type snapshotPayload struct {
	Version       int               `json:"version"`
	Tick          uint64            `json:"tick"`
	LastCastFrame uint64            `json:"last_cast_frame"`
	Rates         map[string]uint64 `json:"rates"`
	Abilities     []snapshotAbility `json:"abilities"`
	Events        []RechargeEvent   `json:"events"`
}

type snapshotAbility struct {
	PlayerID          string `json:"player_id"`
	AbilityID         string `json:"ability_id"`
	MaxCharges        int    `json:"max_charges"`
	RechargeTicks     uint64 `json:"recharge_ticks"`
	InitialCharges    int    `json:"initial_charges"`
	Charges           int    `json:"charges"`
	RechargeRemaining uint64 `json:"recharge_remaining"`
	Recharging        bool   `json:"recharging"`
}

type AbilityChargeArbiter struct {
	cfg           ArbiterConfig
	mu            sync.Mutex
	abilities     map[abilityKey]*abilityState
	abilityOrder  []abilityKey
	rates         map[string]uint64
	tick          uint64
	lastCastFrame uint64
	events        []RechargeEvent
}

func NewAbilityChargeArbiter(cfg ArbiterConfig) *AbilityChargeArbiter {
	return &AbilityChargeArbiter{
		cfg:       cfg,
		abilities: make(map[abilityKey]*abilityState),
		rates:     make(map[string]uint64),
	}
}

func (a *AbilityChargeArbiter) Config() ArbiterConfig { return a.cfg }

func isBlankIdentifier(value string) bool { return strings.TrimSpace(value) == "" }

func (cfg ArbiterConfig) validDefinition(def AbilityDef) bool {
	return !isBlankIdentifier(def.PlayerID) &&
		!isBlankIdentifier(def.AbilityID) &&
		def.MaxCharges >= 1 &&
		def.MaxCharges <= cfg.MaxChargesPerAbility &&
		def.RechargeTicks > 0 &&
		def.InitialCharges >= 0 &&
		def.InitialCharges <= def.MaxCharges
}

func (a *AbilityChargeArbiter) rateFor(playerID string) uint64 {
	if rate, ok := a.rates[playerID]; ok {
		return rate
	}
	return 1
}

func (a *AbilityChargeArbiter) appendEventsLocked(events []RechargeEvent) {
	if len(events) == 0 {
		return
	}
	if a.cfg.EventLogLimit <= 0 {
		a.events = nil
		return
	}
	a.events = append(a.events, events...)
	if len(a.events) > a.cfg.EventLogLimit {
		kept := a.events[len(a.events)-a.cfg.EventLogLimit:]
		a.events = append([]RechargeEvent(nil), kept...)
	}
}

func (s *abilityState) settleFrame(frame uint64, rate uint64) []RechargeEvent {
	if !s.recharging || s.charges >= s.def.MaxCharges || rate == 0 {
		return nil
	}

	progress := rate
	events := make([]RechargeEvent, 0)
	for progress > 0 && s.recharging && s.charges < s.def.MaxCharges {
		if progress < s.remaining {
			s.remaining -= progress
			break
		}

		progress -= s.remaining
		s.remaining = 0
		s.charges++
		events = append(events, RechargeEvent{
			Tick:         frame,
			PlayerID:     s.def.PlayerID,
			AbilityID:    s.def.AbilityID,
			ChargesAfter: s.charges,
		})

		if s.charges >= s.def.MaxCharges {
			s.recharging = false
			s.remaining = 0
			break
		}
		s.remaining = s.def.RechargeTicks
	}
	return events
}

func (a *AbilityChargeArbiter) Register(def AbilityDef) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.cfg.validDefinition(def) {
		return ErrInvalidDefinition
	}
	key := abilityKey{PlayerID: def.PlayerID, AbilityID: def.AbilityID}
	if _, exists := a.abilities[key]; exists {
		return ErrAbilityExists
	}
	if len(a.abilityOrder) >= a.cfg.MaxAbilities {
		return ErrAbilityLimit
	}

	if _, exists := a.rates[def.PlayerID]; !exists {
		a.rates[def.PlayerID] = 1
	}
	a.abilities[key] = &abilityState{def: def, charges: def.InitialCharges}
	a.abilityOrder = append(a.abilityOrder, key)
	return nil
}

func (a *AbilityChargeArbiter) SetRate(playerID string, rate uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlankIdentifier(playerID) || rate == 0 || rate > a.cfg.MaxRate {
		return ErrBadRate
	}
	a.rates[playerID] = rate
	return nil
}

func (a *AbilityChargeArbiter) AdvanceTo(tick uint64) ([]RechargeEvent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.tick {
		return nil, ErrTickRegression
	}
	if tick == a.tick {
		return []RechargeEvent{}, nil
	}

	emitted := make([]RechargeEvent, 0)
	frame := a.tick
	for frame < tick {
		frame++
		frameEvents := make([]RechargeEvent, 0)
		for _, key := range a.abilityOrder {
			state := a.abilities[key]
			if state != nil {
				frameEvents = append(frameEvents, state.settleFrame(frame, a.rateFor(key.PlayerID))...)
			}
		}
		sort.SliceStable(frameEvents, func(i, j int) bool {
			if frameEvents[i].PlayerID != frameEvents[j].PlayerID {
				return frameEvents[i].PlayerID < frameEvents[j].PlayerID
			}
			return frameEvents[i].AbilityID < frameEvents[j].AbilityID
		})
		emitted = append(emitted, frameEvents...)
		a.appendEventsLocked(frameEvents)
	}
	a.tick = tick
	return emitted, nil
}

func (a *AbilityChargeArbiter) CastBatch(frame uint64, intents []CastIntent) ([]CastResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < a.lastCastFrame {
		return nil, ErrStaleFrame
	}

	ordered := append([]CastIntent(nil), intents...)
	seenOrders := make(map[uint32]struct{}, len(ordered))
	for _, intent := range ordered {
		if _, duplicate := seenOrders[intent.Order]; duplicate {
			return nil, ErrDuplicateOrder
		}
		seenOrders[intent.Order] = struct{}{}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Order < ordered[j].Order })

	a.lastCastFrame = frame
	results := make([]CastResult, 0, len(ordered))
	for _, intent := range ordered {
		key := abilityKey{PlayerID: intent.PlayerID, AbilityID: intent.AbilityID}
		state, exists := a.abilities[key]
		if !exists {
			results = append(results, CastResult{
				Order:     intent.Order,
				PlayerID:  intent.PlayerID,
				AbilityID: intent.AbilityID,
				Outcome:   CastUnknownAbility,
			})
			continue
		}

		if state.charges <= 0 {
			results = append(results, CastResult{
				Order:        intent.Order,
				PlayerID:     intent.PlayerID,
				AbilityID:    intent.AbilityID,
				Outcome:      CastNoCharge,
				ChargesAfter: state.charges,
			})
			continue
		}

		state.charges--
		if !state.recharging && state.charges < state.def.MaxCharges {
			state.recharging = true
			state.remaining = state.def.RechargeTicks
		}
		results = append(results, CastResult{
			Order:        intent.Order,
			PlayerID:     intent.PlayerID,
			AbilityID:    intent.AbilityID,
			Accepted:     true,
			Outcome:      CastAccepted,
			ChargesAfter: state.charges,
		})
	}
	return results, nil
}

func (a *AbilityChargeArbiter) Charges(playerID, abilityID string) (ChargeState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	key := abilityKey{PlayerID: playerID, AbilityID: abilityID}
	state, exists := a.abilities[key]
	if !exists {
		return ChargeState{}, false
	}
	return ChargeState{
		PlayerID:          state.def.PlayerID,
		AbilityID:         state.def.AbilityID,
		Charges:           state.charges,
		MaxCharges:        state.def.MaxCharges,
		RechargeTicks:     state.def.RechargeTicks,
		RechargeRemaining: state.remaining,
		Recharging:        state.recharging,
		Rate:              a.rateFor(playerID),
	}, true
}

func (a *AbilityChargeArbiter) Tick() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

func (a *AbilityChargeArbiter) AbilityCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.abilityOrder)
}

func (a *AbilityChargeArbiter) Events() []RechargeEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]RechargeEvent(nil), a.events...)
}

func (a *AbilityChargeArbiter) ClearEvents() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = nil
}

func validateSnapshotPayload(payload snapshotPayload, cfg ArbiterConfig) error {
	if payload.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if cfg.MaxAbilities > 0 && len(payload.Abilities) > cfg.MaxAbilities {
		return errors.New("ability count exceeds config limit")
	}
	if cfg.EventLogLimit > 0 && len(payload.Events) > cfg.EventLogLimit {
		return errors.New("event count exceeds config limit")
	}

	abilities := make(map[abilityKey]snapshotAbility, len(payload.Abilities))
	for _, ability := range payload.Abilities {
		key := abilityKey{PlayerID: ability.PlayerID, AbilityID: ability.AbilityID}
		if isBlankIdentifier(ability.PlayerID) || isBlankIdentifier(ability.AbilityID) {
			return errors.New("snapshot ability identity is empty")
		}
		if _, exists := abilities[key]; exists {
			return errors.New("duplicate ability in snapshot")
		}
		if ability.MaxCharges < 1 || ability.RechargeTicks == 0 {
			return errors.New("invalid ability profile in snapshot")
		}
		if cfg.MaxChargesPerAbility > 0 && ability.MaxCharges > cfg.MaxChargesPerAbility {
			return errors.New("max charges exceeds config limit")
		}
		if ability.InitialCharges < 0 || ability.InitialCharges > ability.MaxCharges {
			return errors.New("invalid initial charge in snapshot")
		}
		if ability.Charges < 0 || ability.Charges > ability.MaxCharges {
			return errors.New("invalid charge count in snapshot")
		}
		if ability.Recharging {
			if ability.Charges >= ability.MaxCharges || ability.RechargeRemaining == 0 || ability.RechargeRemaining > ability.RechargeTicks {
				return errors.New("invalid recharge progress in snapshot")
			}
		} else if ability.RechargeRemaining != 0 {
			return errors.New("idle ability has recharge progress in snapshot")
		}
		abilities[key] = ability
	}

	for playerID, rate := range payload.Rates {
		if isBlankIdentifier(playerID) || rate == 0 {
			return errors.New("invalid rate in snapshot")
		}
		if cfg.MaxRate > 0 && rate > cfg.MaxRate {
			return errors.New("rate exceeds config limit")
		}
	}

	for _, event := range payload.Events {
		key := abilityKey{PlayerID: event.PlayerID, AbilityID: event.AbilityID}
		ability, exists := abilities[key]
		if !exists {
			return errors.New("event references unknown ability")
		}
		if event.Tick > payload.Tick || event.ChargesAfter < 1 || event.ChargesAfter > ability.MaxCharges {
			return errors.New("invalid recharge event in snapshot")
		}
	}
	return nil
}

func (a *AbilityChargeArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Version:       snapshotVersion,
		Tick:          a.tick,
		LastCastFrame: a.lastCastFrame,
		Rates:         make(map[string]uint64, len(a.rates)),
		Abilities:     make([]snapshotAbility, 0, len(a.abilityOrder)),
		Events:        append([]RechargeEvent(nil), a.events...),
	}
	for playerID, rate := range a.rates {
		payload.Rates[playerID] = rate
	}
	for _, key := range a.abilityOrder {
		state := a.abilities[key]
		payload.Abilities = append(payload.Abilities, snapshotAbility{
			PlayerID:          state.def.PlayerID,
			AbilityID:         state.def.AbilityID,
			MaxCharges:        state.def.MaxCharges,
			RechargeTicks:     state.def.RechargeTicks,
			InitialCharges:    state.def.InitialCharges,
			Charges:           state.charges,
			RechargeRemaining: state.remaining,
			Recharging:        state.recharging,
		})
	}
	return json.Marshal(payload)
}

func (a *AbilityChargeArbiter) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshotPayload(payload, a.cfg); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	abilities := make(map[abilityKey]*abilityState, len(payload.Abilities))
	abilityOrder := make([]abilityKey, 0, len(payload.Abilities))
	for _, ability := range payload.Abilities {
		key := abilityKey{PlayerID: ability.PlayerID, AbilityID: ability.AbilityID}
		abilities[key] = &abilityState{
			def: AbilityDef{
				PlayerID:       ability.PlayerID,
				AbilityID:      ability.AbilityID,
				MaxCharges:     ability.MaxCharges,
				RechargeTicks:  ability.RechargeTicks,
				InitialCharges: ability.InitialCharges,
			},
			charges:    ability.Charges,
			remaining:  ability.RechargeRemaining,
			recharging: ability.Recharging,
		}
		abilityOrder = append(abilityOrder, key)
	}

	rates := make(map[string]uint64, len(payload.Rates))
	for playerID, rate := range payload.Rates {
		rates[playerID] = rate
	}
	for _, key := range abilityOrder {
		if _, exists := rates[key.PlayerID]; !exists {
			rates[key.PlayerID] = 1
		}
	}

	a.abilities = abilities
	a.abilityOrder = abilityOrder
	a.rates = rates
	a.events = append([]RechargeEvent(nil), payload.Events...)
	a.tick = payload.Tick
	a.lastCastFrame = payload.LastCastFrame
	return nil
}
