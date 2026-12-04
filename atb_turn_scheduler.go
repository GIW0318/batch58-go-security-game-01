package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the turn scheduler.
var (
	ErrInvalidConfig    = errors.New("invalid scheduler config")
	ErrInvalidCombatant = errors.New("invalid combatant")
	ErrDuplicateID      = errors.New("combatant already registered")
	ErrUnknownID        = errors.New("combatant not found")
	ErrNotReady         = errors.New("combatant not ready")
	ErrTicksBudget      = errors.New("tick budget exceeded")
	ErrBadSnapshot      = errors.New("malformed scheduler snapshot")
)

// Combatant status values.
const (
	CombatantWaiting = "waiting"
	CombatantReady   = "ready"
	CombatantDown    = "down"
)

// AtbConfig carries the action threshold, the gauge ceiling and the tick budget.
type AtbConfig struct {
	Threshold          int
	GaugeCap           int
	MaxTicksPerAdvance int
}

func (cfg AtbConfig) valid() bool {
	return cfg.Threshold > 0 &&
		cfg.GaugeCap >= cfg.Threshold &&
		cfg.MaxTicksPerAdvance > 0
}

// Combatant is one battle participant tracked by the scheduler.
type Combatant struct {
	ID    string
	Speed int
	Gauge int
	Alive bool
	Acts  int
}

// AtbStats is a read-only summary of the scheduler.
type AtbStats struct {
	Combatants int
	Alive      int
	Ready      int
	TotalActs  int
}

type atbUnit struct {
	id    string
	speed int
	gauge int
	alive bool
	acts  int
}

func (u *atbUnit) combatant() Combatant {
	return Combatant{
		ID:    u.id,
		Speed: u.speed,
		Gauge: u.gauge,
		Alive: u.alive,
		Acts:  u.acts,
	}
}

// AtbTurnScheduler owns the gauge accumulation and deterministic action order.
type AtbTurnScheduler struct {
	cfg       AtbConfig
	mu        sync.Mutex
	units     map[string]*atbUnit
	order     []string
	totalActs int
}

// NewAtbTurnScheduler validates the configuration and builds an empty scheduler.
func NewAtbTurnScheduler(cfg AtbConfig) (*AtbTurnScheduler, error) {
	if !cfg.valid() {
		return nil, ErrInvalidConfig
	}
	return &AtbTurnScheduler{
		cfg:   cfg,
		units: make(map[string]*atbUnit),
	}, nil
}

// Config returns the configuration the scheduler was built with.
func (s *AtbTurnScheduler) Config() AtbConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func validCombatantID(id string) bool {
	return id != "" && strings.TrimSpace(id) != ""
}

// Add registers one living combatant with a positive speed and a zero gauge.
func (s *AtbTurnScheduler) Add(id string, speed int) error {
	if !validCombatantID(id) || speed < 1 {
		return ErrInvalidCombatant
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.units[id]; exists {
		return ErrDuplicateID
	}
	s.units[id] = &atbUnit{id: id, speed: speed, gauge: 0, alive: true}
	s.order = append(s.order, id)
	return nil
}

// Advance moves the logical clock and accumulates every living gauge.
//
// The budget is checked against this call only; it never carries over between
// calls. The accumulated result is identical to applying one speed increment
// per frame to each living combatant in turn.
func (s *AtbTurnScheduler) Advance(ticks int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ticks < 0 || ticks > s.cfg.MaxTicksPerAdvance {
		return 0, ErrTicksBudget
	}
	for _, id := range s.order {
		unit := s.units[id]
		if !unit.alive {
			continue
		}
		unit.gauge = accumulateGauge(unit.gauge, unit.speed, ticks, s.cfg.GaugeCap)
	}
	return ticks, nil
}

// accumulateGauge adds ticks frames of speed growth to gauge and clamps the
// result to cap. The product is compared against the remaining headroom
// without evaluating an overflowing multiplication.
func accumulateGauge(gauge, speed, ticks, cap int) int {
	if gauge >= cap {
		return cap
	}
	room := cap - gauge
	if productReaches(ticks, speed, room) {
		return cap
	}
	return gauge + ticks*speed
}

// productReaches reports whether a*b >= limit for positive a, b and limit
// without risking integer overflow.
func productReaches(a, b, limit int) bool {
	if a >= limit || b >= limit {
		return true
	}
	return a > (limit-1)/b
}

// Ready returns the ready combatants ordered by descending gauge, then by ID.
func (s *AtbTurnScheduler) Ready() []Combatant {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readyLocked()
}

func (s *AtbTurnScheduler) readyLocked() []Combatant {
	ready := make([]Combatant, 0)
	for _, id := range s.order {
		unit := s.units[id]
		if unit.alive && unit.gauge >= s.cfg.Threshold {
			ready = append(ready, unit.combatant())
		}
	}
	sort.Slice(ready, func(i, j int) bool {
		if ready[i].Gauge != ready[j].Gauge {
			return ready[i].Gauge > ready[j].Gauge
		}
		return ready[i].ID < ready[j].ID
	})
	return ready
}

// Next returns the combatant that would act first.
func (s *AtbTurnScheduler) Next() (Combatant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ready := s.readyLocked()
	if len(ready) == 0 {
		return Combatant{}, false
	}
	return ready[0], true
}

// Act consumes exactly one threshold of gauge from a ready combatant and
// returns the remaining gauge. The readiness test and the deduction run under
// the same lock, so concurrent Act calls for one combatant have exactly one
// winner.
func (s *AtbTurnScheduler) Act(id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unit, ok := s.units[id]
	if !ok {
		return 0, ErrUnknownID
	}
	if !unit.alive || unit.gauge < s.cfg.Threshold {
		return 0, ErrNotReady
	}
	unit.gauge -= s.cfg.Threshold
	if unit.gauge > s.cfg.GaugeCap {
		unit.gauge = s.cfg.GaugeCap
	}
	unit.acts++
	s.totalActs++
	return unit.gauge, nil
}

// Delay lowers one combatant's gauge without going below zero.
func (s *AtbTurnScheduler) Delay(id string, amount int) error {
	if amount < 0 {
		return ErrInvalidCombatant
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	unit, ok := s.units[id]
	if !ok {
		return ErrUnknownID
	}
	if !unit.alive {
		return ErrNotReady
	}
	if amount >= unit.gauge {
		unit.gauge = 0
	} else {
		unit.gauge -= amount
	}
	return nil
}

// SetSpeed changes the speed applied by later advances; accumulated gauge is
// left untouched.
func (s *AtbTurnScheduler) SetSpeed(id string, speed int) error {
	if speed < 1 {
		return ErrInvalidCombatant
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	unit, ok := s.units[id]
	if !ok {
		return ErrUnknownID
	}
	unit.speed = speed
	return nil
}

// Down removes one combatant from the ready set and freezes its gauge;
// repeated calls are idempotent.
func (s *AtbTurnScheduler) Down(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	unit, ok := s.units[id]
	if !ok {
		return ErrUnknownID
	}
	unit.alive = false
	return nil
}

// Revive returns one combatant to the living set; its frozen gauge resumes
// accumulating on the next advance and it is immediately ready when the
// frozen value already reaches the threshold. Repeated calls are idempotent.
func (s *AtbTurnScheduler) Revive(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	unit, ok := s.units[id]
	if !ok {
		return ErrUnknownID
	}
	unit.alive = true
	return nil
}

// Gauge returns the current action gauge of one combatant.
func (s *AtbTurnScheduler) Gauge(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unit, ok := s.units[id]
	if !ok {
		return 0, false
	}
	return unit.gauge, true
}

// Stats returns the current counts of the scheduler.
func (s *AtbTurnScheduler) Stats() AtbStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := AtbStats{Combatants: len(s.order), TotalActs: s.totalActs}
	for _, id := range s.order {
		unit := s.units[id]
		if !unit.alive {
			continue
		}
		stats.Alive++
		if unit.gauge >= s.cfg.Threshold {
			stats.Ready++
		}
	}
	return stats
}

// atbSnapshot is the persisted state envelope. Absolute gauge values and the
// alive flags are stored verbatim so restore reproduces the same order.
type atbSnapshot struct {
	Config     AtbConfig   `json:"config"`
	Combatants []Combatant `json:"combatants"`
	TotalActs  int         `json:"total_acts"`
}

// Snapshot exports the configuration, every combatant and the action counts.
func (s *AtbTurnScheduler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	snap := atbSnapshot{
		Config:     s.cfg,
		TotalActs:  s.totalActs,
		Combatants: make([]Combatant, 0, len(s.order)),
	}
	for _, id := range s.order {
		snap.Combatants = append(snap.Combatants, s.units[id].combatant())
	}
	s.mu.Unlock()
	return json.Marshal(snap)
}

// Restore replaces the whole scheduler state from a snapshot. Any malformed or
// internally inconsistent payload yields ErrBadSnapshot; validation finishes
// before the state swap, so the existing scheduler stays unchanged.
func (s *AtbTurnScheduler) Restore(data []byte) error {
	var snap atbSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !snap.Config.valid() || snap.TotalActs < 0 {
		return ErrBadSnapshot
	}

	units := make(map[string]*atbUnit, len(snap.Combatants))
	order := make([]string, 0, len(snap.Combatants))
	actsTotal := 0
	for _, entry := range snap.Combatants {
		if !validCombatantID(entry.ID) ||
			entry.Speed < 1 ||
			entry.Gauge < 0 ||
			entry.Gauge > snap.Config.GaugeCap ||
			entry.Acts < 0 {
			return ErrBadSnapshot
		}
		if _, duplicated := units[entry.ID]; duplicated {
			return ErrBadSnapshot
		}
		units[entry.ID] = &atbUnit{
			id:    entry.ID,
			speed: entry.Speed,
			gauge: entry.Gauge,
			alive: entry.Alive,
			acts:  entry.Acts,
		}
		order = append(order, entry.ID)
		actsTotal += entry.Acts
	}
	if actsTotal != snap.TotalActs {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	s.cfg = snap.Config
	s.units = units
	s.order = order
	s.totalActs = snap.TotalActs
	s.mu.Unlock()
	return nil
}
