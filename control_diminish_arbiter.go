package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the diminishing arbiter.
var (
	ErrInvalidApplication  = errors.New("invalid control application")
	ErrInvalidConfig       = errors.New("invalid diminishing configuration")
	ErrTickOrder           = errors.New("tick moved backwards")
	ErrApplicationConflict = errors.New("application id reused with different payload")
	ErrTargetCapacity      = errors.New("tracked target limit reached")
	ErrStateNotFound       = errors.New("control state not found")
	ErrBadSnapshot         = errors.New("malformed control snapshot")
)

// Control result status values.
const (
	ControlApplied  = "applied"
	ControlReduced  = "reduced"
	ControlImmune   = "immune"
	ControlReplayed = "replayed"
)

const diminishSnapshotVersion = 1

// DiminishConfig carries the window, immunity and scaling configuration.
type DiminishConfig struct {
	WindowTicks       int64
	ImmunityTicks     int64
	MaxSteps          int
	FactorNumerator   int64
	FactorDenominator int64
	IdleTicks         int64
	MaxTrackedTargets int
}

// ControlApplication is one control effect applied to a target.
type ControlApplication struct {
	ApplicationID string
	TargetID      string
	Category      string
	DurationTicks int64
}

// ControlResult is the outcome of one control application.
type ControlResult struct {
	ApplicationID  string
	TargetID       string
	Category       string
	Tick           int64
	Step           int
	EffectiveTicks int64
	Immune         bool
	Status         string
}

// DiminishState is the per-target, per-category diminishing state.
type DiminishState struct {
	TargetID    string
	Category    string
	Step        int
	LastTick    int64
	ImmuneUntil int64
}

// DiminishStats summarises the arbiter counters.
type DiminishStats struct {
	Tracked  int
	Applied  int
	Reduced  int
	Immune   int
	Replayed int
}

// stateKey identifies a single target/category diminishing chain.
type stateKey struct {
	target   string
	category string
}

// diminishState is the mutable chain state for one target and category.
type diminishState struct {
	targetID    string
	category    string
	step        int
	lastTick    int64
	immuneUntil int64
}

// applicationRecord stores the original settlement outcome and its payload.
type applicationRecord struct {
	payload ControlApplication
	result  ControlResult
}

type snapshotStateDTO struct {
	TargetID    string `json:"target_id"`
	Category    string `json:"category"`
	Step        int    `json:"step"`
	LastTick    int64  `json:"last_tick"`
	ImmuneUntil int64  `json:"immune_until"`
}

type snapshotApplicationDTO struct {
	ApplicationID string             `json:"application_id"`
	Payload       ControlApplication `json:"payload"`
	Result        ControlResult      `json:"result"`
}

type diminishSnapshot struct {
	Version      int                      `json:"version"`
	Tick         int64                    `json:"tick"`
	States       []snapshotStateDTO       `json:"states"`
	Applications []snapshotApplicationDTO `json:"applications"`
	Stats        DiminishStats            `json:"stats"`
}

// ControlDiminishArbiter owns deterministic control diminishing state.
type ControlDiminishArbiter struct {
	cfg DiminishConfig
	mu  sync.Mutex

	tick     int64
	states   map[stateKey]*diminishState
	apps     map[string]applicationRecord
	counters DiminishStats
}

// NewControlDiminishArbiter builds an arbiter with the given configuration.
func NewControlDiminishArbiter(cfg DiminishConfig) *ControlDiminishArbiter {
	return &ControlDiminishArbiter{
		cfg:    cfg,
		states: make(map[stateKey]*diminishState),
		apps:   make(map[string]applicationRecord),
	}
}

// Config returns the configuration the arbiter was built with.
func (a *ControlDiminishArbiter) Config() DiminishConfig {
	return a.cfg
}

// Tick returns the current logical tick.
func (a *ControlDiminishArbiter) Tick() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

// AdvanceTick moves the logical clock forward. Ticks must strictly increase.
func (a *ControlDiminishArbiter) AdvanceTick(tick int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if tick <= a.tick {
		return ErrTickOrder
	}
	a.tick = tick
	return nil
}

// Apply resolves one control application at the current logical tick. All
// validation, idempotency and chain progression happen under one lock so a
// settlement and its step advance are atomic.
func (a *ControlDiminishArbiter) Apply(app ControlApplication) (ControlResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if app.ApplicationID == "" || app.TargetID == "" || app.Category == "" || app.DurationTicks <= 0 {
		return ControlResult{}, ErrInvalidApplication
	}

	// Settlement ids are the idempotency key: an identical payload replays the
	// original outcome, while the same id with a different payload conflicts.
	if record, ok := a.apps[app.ApplicationID]; ok {
		if record.payload != app {
			return ControlResult{}, ErrApplicationConflict
		}
		a.counters.Replayed++
		replay := record.result
		replay.Status = ControlReplayed
		return replay, nil
	}

	tick := a.tick
	key := stateKey{target: app.TargetID, category: app.Category}
	state, exists := a.states[key]
	if !exists {
		if len(a.states) >= a.cfg.MaxTrackedTargets {
			return ControlResult{}, ErrTargetCapacity
		}
		state = &diminishState{targetID: app.TargetID, category: app.Category}
		a.states[key] = state
	}

	result := a.resolveLocked(app, state, tick, exists)
	a.apps[app.ApplicationID] = applicationRecord{payload: app, result: result}

	switch result.Status {
	case ControlApplied:
		a.counters.Applied++
	case ControlReduced:
		a.counters.Reduced++
	case ControlImmune:
		a.counters.Immune++
	}
	return result, nil
}

// resolveLocked advances the per target/category chain for one new application.
// existing reports whether the chain had a prior settlement before this call.
// The caller holds a.mu.
func (a *ControlDiminishArbiter) resolveLocked(app ControlApplication, state *diminishState, tick int64, existing bool) ControlResult {
	result := ControlResult{
		ApplicationID: app.ApplicationID,
		TargetID:      app.TargetID,
		Category:      app.Category,
		Tick:          tick,
	}

	if !existing {
		state.step = 0
		state.immuneUntil = 0
		state.lastTick = tick
		result.Step = 0
		result.EffectiveTicks = app.DurationTicks
		result.Immune = false
		result.Status = ControlApplied
		return result
	}

	// Inside the immunity window every repeat is immune: the deadline is not
	// extended and the step chain does not advance.
	if state.immuneUntil > 0 && tick < state.immuneUntil {
		state.lastTick = tick
		result.Step = state.step
		result.EffectiveTicks = 0
		result.Immune = true
		result.Status = ControlImmune
		return result
	}

	immunityFinished := state.immuneUntil > 0 && tick >= state.immuneUntil
	withinWindow := tick-state.lastTick <= a.cfg.WindowTicks

	// A new reset window or the first control after immunity elapsed starts a
	// fresh chain; the old step is never inherited.
	if immunityFinished || !withinWindow {
		state.step = 0
		state.immuneUntil = 0
		state.lastTick = tick
		result.Step = 0
		result.EffectiveTicks = app.DurationTicks
		result.Immune = false
		result.Status = ControlApplied
		return result
	}

	nextStep := state.step + 1
	if nextStep >= a.cfg.MaxSteps {
		state.step = nextStep
		state.immuneUntil = tick + a.cfg.ImmunityTicks
		state.lastTick = tick
		result.Step = nextStep
		result.EffectiveTicks = 0
		result.Immune = true
		result.Status = ControlImmune
		return result
	}

	effective := diminishDuration(app.DurationTicks, nextStep, a.cfg.FactorNumerator, a.cfg.FactorDenominator)
	if effective < 1 {
		effective = 1
	}
	state.step = nextStep
	state.lastTick = tick
	result.Step = nextStep
	result.EffectiveTicks = effective
	result.Immune = false
	result.Status = ControlReduced
	return result
}

// diminishDuration applies the configured rational factor once per step with
// integer flooring after each successive reduction.
func diminishDuration(duration int64, step int, numerator, denominator int64) int64 {
	if denominator <= 0 {
		denominator = 1
	}
	effective := duration
	for i := 0; i < step; i++ {
		effective = effective * numerator / denominator
	}
	return effective
}

// State returns a copy of the diminishing state of one target and category.
func (a *ControlDiminishArbiter) State(targetID, category string) (DiminishState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, ok := a.states[stateKey{target: targetID, category: category}]
	if !ok {
		return DiminishState{}, false
	}
	return DiminishState{
		TargetID:    state.targetID,
		Category:    state.category,
		Step:        state.step,
		LastTick:    state.lastTick,
		ImmuneUntil: state.immuneUntil,
	}, true
}

// LookupApplication returns a copy of the stored original outcome of an id.
func (a *ControlDiminishArbiter) LookupApplication(applicationID string) (ControlResult, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, ok := a.apps[applicationID]
	if !ok {
		return ControlResult{}, false
	}
	return record.result, true
}

// Reset clears one target and category diminishing state.
func (a *ControlDiminishArbiter) Reset(targetID, category string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := stateKey{target: targetID, category: category}
	if _, ok := a.states[key]; !ok {
		return ErrStateNotFound
	}
	delete(a.states, key)
	return nil
}

// ResetTarget clears every category of one target and returns the cleared count.
func (a *ControlDiminishArbiter) ResetTarget(targetID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	cleared := 0
	for key := range a.states {
		if key.target == targetID {
			delete(a.states, key)
			cleared++
		}
	}
	return cleared
}

// SweepIdle releases states idle longer than IdleTicks that are not immune.
func (a *ControlDiminishArbiter) SweepIdle() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := 0
	for key, state := range a.states {
		immune := state.immuneUntil > 0 && a.tick < state.immuneUntil
		idle := a.tick - state.lastTick
		if !immune && idle > a.cfg.IdleTicks {
			delete(a.states, key)
			removed++
		}
	}
	return removed
}

// ActiveCount returns the number of tracked target/category states.
func (a *ControlDiminishArbiter) ActiveCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.states)
}

// CategoryCount returns the number of tracked categories of one target.
func (a *ControlDiminishArbiter) CategoryCount(targetID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for key := range a.states {
		if key.target == targetID {
			count++
		}
	}
	return count
}

// Snapshot exports the clock, chains and settled application outcomes.
func (a *ControlDiminishArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := diminishSnapshot{
		Version:      diminishSnapshotVersion,
		Tick:         a.tick,
		Stats:        a.counters,
		States:       make([]snapshotStateDTO, 0, len(a.states)),
		Applications: make([]snapshotApplicationDTO, 0, len(a.apps)),
	}
	for _, state := range a.states {
		snapshot.States = append(snapshot.States, snapshotStateDTO{
			TargetID:    state.targetID,
			Category:    state.category,
			Step:        state.step,
			LastTick:    state.lastTick,
			ImmuneUntil: state.immuneUntil,
		})
	}
	for id, record := range a.apps {
		snapshot.Applications = append(snapshot.Applications, snapshotApplicationDTO{
			ApplicationID: id,
			Payload:       record.payload,
			Result:        record.result,
		})
	}
	sort.Slice(snapshot.States, func(i, j int) bool {
		if snapshot.States[i].TargetID != snapshot.States[j].TargetID {
			return snapshot.States[i].TargetID < snapshot.States[j].TargetID
		}
		return snapshot.States[i].Category < snapshot.States[j].Category
	})
	sort.Slice(snapshot.Applications, func(i, j int) bool {
		return snapshot.Applications[i].ApplicationID < snapshot.Applications[j].ApplicationID
	})
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot. Malformed data
// leaves the current state untouched.
func (a *ControlDiminishArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snapshot diminishSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != diminishSnapshotVersion {
		return ErrBadSnapshot
	}

	states := make(map[stateKey]*diminishState, len(snapshot.States))
	for _, dto := range snapshot.States {
		if dto.TargetID == "" || dto.Category == "" || dto.LastTick < 0 || dto.ImmuneUntil < 0 || dto.LastTick > snapshot.Tick {
			return ErrBadSnapshot
		}
		key := stateKey{target: dto.TargetID, category: dto.Category}
		if _, duplicate := states[key]; duplicate {
			return ErrBadSnapshot
		}
		states[key] = &diminishState{
			targetID:    dto.TargetID,
			category:    dto.Category,
			step:        dto.Step,
			lastTick:    dto.LastTick,
			immuneUntil: dto.ImmuneUntil,
		}
	}

	applications := make(map[string]applicationRecord, len(snapshot.Applications))
	for _, dto := range snapshot.Applications {
		if dto.ApplicationID == "" || dto.Result.ApplicationID != dto.ApplicationID {
			return ErrBadSnapshot
		}
		if _, duplicate := applications[dto.ApplicationID]; duplicate {
			return ErrBadSnapshot
		}
		applications[dto.ApplicationID] = applicationRecord{payload: dto.Payload, result: dto.Result}
	}

	// Whole-state replacement happens only after the payload is fully valid.
	a.tick = snapshot.Tick
	a.states = states
	a.apps = applications
	a.counters = snapshot.Stats
	return nil
}

// Stats returns the current arbiter counters.
func (a *ControlDiminishArbiter) Stats() DiminishStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return DiminishStats{
		Tracked:  len(a.states),
		Applied:  a.counters.Applied,
		Reduced:  a.counters.Reduced,
		Immune:   a.counters.Immune,
		Replayed: a.counters.Replayed,
	}
}
