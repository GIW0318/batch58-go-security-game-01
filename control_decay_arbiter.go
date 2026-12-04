package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

var controlCategories = []string{ControlStun, ControlRoot, ControlSilence}

const snapshotVersion = 1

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

type categoryState struct {
	Stage             int
	LastEffectiveTick uint64
	HasLastEffective  bool
	ImmuneCount       int
	Effect            *ActiveControl
}

type targetState struct {
	ID         string
	Categories map[string]*categoryState
}

type snapshotFile struct {
	Version     int              `json:"version"`
	CurrentTick uint64           `json:"current_tick"`
	Targets     []targetSnapshot `json:"targets"`
}

type targetSnapshot struct {
	ID         string             `json:"id"`
	Categories []categorySnapshot `json:"categories"`
}

type categorySnapshot struct {
	Category          string         `json:"category"`
	Stage             int            `json:"stage"`
	LastEffectiveTick uint64         `json:"last_effective_tick"`
	HasLastEffective  bool           `json:"has_last_effective"`
	ImmuneCount       int            `json:"immune_count"`
	Effect            *ActiveControl `json:"effect,omitempty"`
}

// ControlDecayArbiter tracks per-target control stages and active effects.
type ControlDecayArbiter struct {
	cfg         DiminishConfig
	mu          sync.Mutex
	currentTick uint64
	targets     map[string]*targetState
}

// NewControlDecayArbiter builds an empty arbiter.
func NewControlDecayArbiter(cfg DiminishConfig) *ControlDecayArbiter {
	return &ControlDecayArbiter{
		cfg:     cloneConfig(cfg),
		targets: make(map[string]*targetState),
	}
}

// Config returns the configuration the arbiter was built with.
func (a *ControlDecayArbiter) Config() DiminishConfig {
	return cloneConfig(a.cfg)
}

// RegisterTarget registers one controllable target.
func (a *ControlDecayArbiter) RegisterTarget(targetID string) error {
	id := strings.TrimSpace(targetID)
	if id == "" {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.targets[id]; exists {
		return ErrTargetExists
	}
	if a.cfg.MaxTargets > 0 && len(a.targets) >= a.cfg.MaxTargets {
		return ErrTargetLimit
	}

	a.targets[id] = newTargetState(id)
	return nil
}

// ApplyControl applies one control category to a target.
func (a *ControlDecayArbiter) ApplyControl(targetID, category string, baseTicks uint64) (ControlResult, error) {
	normalizedCategory, err := normalizeCategory(category)
	if err != nil {
		return ControlResult{}, err
	}
	if baseTicks == 0 {
		return ControlResult{}, ErrInvalidRequest
	}
	if err := validateStagePercents(a.cfg.StagePercents); err != nil {
		return ControlResult{}, err
	}

	id := strings.TrimSpace(targetID)

	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return ControlResult{}, ErrTargetNotFound
	}
	categoryState := target.Categories[normalizedCategory]

	stage := categoryState.Stage
	if categoryState.HasLastEffective && a.currentTick >= categoryState.LastEffectiveTick &&
		a.currentTick-categoryState.LastEffectiveTick >= a.cfg.ResetWindowTicks {
		stage = 0
		categoryState.Stage = 0
	}
	if stage < 0 || stage >= len(a.cfg.StagePercents) {
		return ControlResult{}, ErrInvalidRequest
	}

	effectiveTicks := scaleDuration(baseTicks, a.cfg.StagePercents[stage])
	immune := effectiveTicks == 0
	result := ControlResult{
		TargetID:       target.ID,
		Category:       normalizedCategory,
		Stage:          stage,
		EffectiveTicks: effectiveTicks,
		Immune:         immune,
		AppliedTick:    a.currentTick,
	}

	if immune {
		categoryState.ImmuneCount++
	} else {
		effect := ActiveControl{
			TargetID:       target.ID,
			Category:       normalizedCategory,
			Stage:          stage,
			StartTick:      a.currentTick,
			EndTick:        a.currentTick + effectiveTicks,
			EffectiveTicks: effectiveTicks,
		}
		categoryState.Effect = &effect
		categoryState.LastEffectiveTick = a.currentTick
		categoryState.HasLastEffective = true
	}

	if stage < len(a.cfg.StagePercents)-1 {
		categoryState.Stage = stage + 1
	} else {
		categoryState.Stage = len(a.cfg.StagePercents) - 1
	}

	return result, nil
}

// Advance moves the deterministic tick forward.
func (a *ControlDecayArbiter) Advance(tick uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick <= a.currentTick {
		return ErrTickRegression
	}
	a.currentTick = tick
	return nil
}

// ActiveEffect returns the active effect of one target and category.
func (a *ControlDecayArbiter) ActiveEffect(targetID, category string) (ActiveControl, bool) {
	id := strings.TrimSpace(targetID)

	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return ActiveControl{}, false
	}
	categoryState := target.Categories[category]
	if categoryState == nil || categoryState.Effect == nil {
		return ActiveControl{}, false
	}
	if a.currentTick >= categoryState.Effect.EndTick {
		return ActiveControl{}, false
	}
	return *categoryState.Effect, true
}

// StageOf returns the current stage of one target and category.
func (a *ControlDecayArbiter) StageOf(targetID, category string) (int, bool) {
	id := strings.TrimSpace(targetID)

	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return 0, false
	}
	categoryState := target.Categories[category]
	if categoryState == nil {
		return 0, false
	}
	return categoryState.Stage, true
}

// ExpireEffects removes effects whose end tick has been reached.
func (a *ControlDecayArbiter) ExpireEffects() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	removed := 0
	for _, target := range a.targets {
		for _, categoryState := range target.Categories {
			if categoryState.Effect != nil && a.currentTick >= categoryState.Effect.EndTick {
				categoryState.Effect = nil
				removed++
			}
		}
	}
	return removed
}

// ResetTarget clears stages, effects and counters of one target.
func (a *ControlDecayArbiter) ResetTarget(targetID string) bool {
	id := strings.TrimSpace(targetID)

	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return false
	}
	if !target.hasClearableState() {
		return false
	}
	target.Categories = newCategoryStates()
	return true
}

// TargetCount returns the number of registered targets.
func (a *ControlDecayArbiter) TargetCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.targets)
}

// ImmuneCount returns how many immune conclusions one target has received.
func (a *ControlDecayArbiter) ImmuneCount(targetID string) int {
	id := strings.TrimSpace(targetID)

	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return 0
	}
	total := 0
	for _, categoryState := range target.Categories {
		total += categoryState.ImmuneCount
	}
	return total
}

// Snapshot exports targets, stages, effects, counters and the tick watermark.
func (a *ControlDecayArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	snapshot := a.buildSnapshotLocked()
	a.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ControlDecayArbiter) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	restoredTargets, err := decodeSnapshot(&snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	for _, target := range restoredTargets {
		for _, state := range target.Categories {
			if state.Stage < 0 || state.Stage >= len(a.cfg.StagePercents) {
				return ErrBadSnapshot
			}
		}
	}

	a.currentTick = snapshot.CurrentTick
	a.targets = restoredTargets
	return nil
}

func newTargetState(id string) *targetState {
	return &targetState{
		ID:         id,
		Categories: newCategoryStates(),
	}
}

func newCategoryStates() map[string]*categoryState {
	states := make(map[string]*categoryState, len(controlCategories))
	for _, category := range controlCategories {
		states[category] = &categoryState{}
	}
	return states
}

func normalizeCategory(category string) (string, error) {
	if category == "" {
		return "", ErrInvalidRequest
	}
	for _, allowed := range controlCategories {
		if category == allowed {
			return category, nil
		}
	}
	return "", ErrUnknownCategory
}

func validateStagePercents(percents []int64) error {
	if len(percents) == 0 {
		return ErrInvalidRequest
	}
	for _, percent := range percents {
		if percent < 0 {
			return ErrInvalidRequest
		}
	}
	return nil
}

func scaleDuration(baseTicks uint64, percent int64) uint64 {
	return baseTicks * uint64(percent) / 100
}

func cloneConfig(cfg DiminishConfig) DiminishConfig {
	if cfg.StagePercents != nil {
		cfg.StagePercents = append(make([]int64, 0, len(cfg.StagePercents)), cfg.StagePercents...)
	}
	return cfg
}

func (t *targetState) hasClearableState() bool {
	for _, state := range t.Categories {
		if state.Stage != 0 || state.HasLastEffective || state.ImmuneCount != 0 || state.Effect != nil {
			return true
		}
	}
	return false
}

func (a *ControlDecayArbiter) buildSnapshotLocked() snapshotFile {
	ids := make([]string, 0, len(a.targets))
	for id := range a.targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snapshot := snapshotFile{
		Version:     snapshotVersion,
		CurrentTick: a.currentTick,
		Targets:     make([]targetSnapshot, 0, len(ids)),
	}
	for _, id := range ids {
		target := a.targets[id]
		targetSnapshot := targetSnapshot{
			ID:         target.ID,
			Categories: make([]categorySnapshot, 0, len(controlCategories)),
		}
		for _, category := range controlCategories {
			state := target.Categories[category]
			categorySnapshot := categorySnapshot{
				Category:          category,
				Stage:             state.Stage,
				LastEffectiveTick: state.LastEffectiveTick,
				HasLastEffective:  state.HasLastEffective,
				ImmuneCount:       state.ImmuneCount,
			}
			if state.Effect != nil {
				effect := *state.Effect
				categorySnapshot.Effect = &effect
			}
			targetSnapshot.Categories = append(targetSnapshot.Categories, categorySnapshot)
		}
		snapshot.Targets = append(snapshot.Targets, targetSnapshot)
	}
	return snapshot
}

func validateSnapshot(snapshot *snapshotFile) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	seenTargets := make(map[string]struct{}, len(snapshot.Targets))
	for _, target := range snapshot.Targets {
		trimmedID := strings.TrimSpace(target.ID)
		if trimmedID == "" || target.ID != trimmedID {
			return ErrBadSnapshot
		}
		if _, exists := seenTargets[target.ID]; exists {
			return ErrBadSnapshot
		}
		seenTargets[target.ID] = struct{}{}

		seenCategories := make(map[string]struct{}, len(target.Categories))
		for _, category := range target.Categories {
			if !isAllowedCategory(category.Category) {
				return ErrBadSnapshot
			}
			if _, exists := seenCategories[category.Category]; exists {
				return ErrBadSnapshot
			}
			seenCategories[category.Category] = struct{}{}
			if category.Stage < 0 || category.ImmuneCount < 0 {
				return ErrBadSnapshot
			}
			if category.HasLastEffective && category.LastEffectiveTick > snapshot.CurrentTick {
				return ErrBadSnapshot
			}
			if category.Effect != nil {
				effect := category.Effect
				if effect.TargetID != target.ID || effect.Category != category.Category {
					return ErrBadSnapshot
				}
				if effect.StartTick > snapshot.CurrentTick {
					return ErrBadSnapshot
				}
				if effect.EndTick < effect.StartTick {
					return ErrBadSnapshot
				}
				if effect.EffectiveTicks == 0 || effect.EndTick != effect.StartTick+effect.EffectiveTicks {
					return ErrBadSnapshot
				}
			}
		}
	}
	return nil
}

func isAllowedCategory(category string) bool {
	for _, allowed := range controlCategories {
		if category == allowed {
			return true
		}
	}
	return false
}

func decodeSnapshot(snapshot *snapshotFile) (map[string]*targetState, error) {
	targets := make(map[string]*targetState, len(snapshot.Targets))
	for _, targetSnapshot := range snapshot.Targets {
		target := newTargetState(targetSnapshot.ID)
		for _, categorySnapshot := range targetSnapshot.Categories {
			state := target.Categories[categorySnapshot.Category]
			state.Stage = categorySnapshot.Stage
			state.LastEffectiveTick = categorySnapshot.LastEffectiveTick
			state.HasLastEffective = categorySnapshot.HasLastEffective
			state.ImmuneCount = categorySnapshot.ImmuneCount
			if categorySnapshot.Effect != nil {
				effect := *categorySnapshot.Effect
				state.Effect = &effect
			}
		}
		targets[target.ID] = target
	}
	return targets, nil
}
