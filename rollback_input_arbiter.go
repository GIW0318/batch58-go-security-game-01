package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the rollback input arbiter.
var (
	ErrInvalidPlayer     = errors.New("invalid player")
	ErrPlayerExists      = errors.New("player already joined")
	ErrPlayerLimit       = errors.New("player limit reached")
	ErrJoinClosed        = errors.New("joining is closed")
	ErrUnknownPlayer     = errors.New("player not joined")
	ErrInvalidFrame      = errors.New("invalid frame input")
	ErrTickOutOfWindow   = errors.New("tick outside input window")
	ErrConfirmedConflict = errors.New("confirmed tick cannot be rewritten")
	ErrInputConflict     = errors.New("input already recorded for tick")
	ErrRollbackBudget    = errors.New("rollback budget exceeded")
	ErrAdvanceBudget     = errors.New("advance budget exceeded")
	ErrBackwardAdvance   = errors.New("advance target is behind simulated tick")
	ErrBadSnapshot       = errors.New("malformed input snapshot")
)

// RollbackConfig carries the player, window and resimulation limits.
type RollbackConfig struct {
	MaxPlayers        int
	InputWindow       int
	MaxRollbackFrames int
	MaxAdvanceFrames  int
}

// FrameInput is one player action submitted for one simulation tick.
type FrameInput struct {
	Player   string
	Tick     int
	Action   string
	Sequence int
}

// SubmitResult reports whether a submitted input forced a rollback.
type SubmitResult struct {
	Accepted     bool
	Rollback     bool
	RollbackFrom int
}

// AdvanceResult reports how far the simulation advanced and which ticks were
// simulated with predicted input.
type AdvanceResult struct {
	SimulatedTo    int
	PredictedTicks []int
}

// InputStatus is the effective input of one player at one tick.
type InputStatus struct {
	Input     FrameInput
	Predicted bool
	Present   bool
}

// ArbiterStats summarises the timeline state.
type ArbiterStats struct {
	Players   int
	Simulated int
	Confirmed int
	Rollbacks int
}

const idleAction = "idle"

// RollbackInputArbiter owns the deterministic input timeline and its simulated
// and confirmed watermarks.
type RollbackInputArbiter struct {
	cfg       RollbackConfig
	mu        sync.Mutex
	players   []string
	inputs    map[string]map[int]FrameInput
	simulated int
	rollbacks int
}

// NewRollbackInputArbiter builds an empty timeline.
func NewRollbackInputArbiter(cfg RollbackConfig) *RollbackInputArbiter {
	return &RollbackInputArbiter{
		cfg:     cfg,
		players: []string{},
		inputs:  map[string]map[int]FrameInput{},
	}
}

// Config returns the limits the arbiter was built with.
func (a *RollbackInputArbiter) Config() RollbackConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Join adds one player before the first simulated tick.
func (a *RollbackInputArbiter) Join(player string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(player) == "" {
		return ErrInvalidPlayer
	}
	if a.simulated != 0 {
		return ErrJoinClosed
	}
	if _, ok := a.inputs[player]; ok {
		return ErrPlayerExists
	}
	if a.cfg.MaxPlayers > 0 && len(a.players) >= a.cfg.MaxPlayers {
		return ErrPlayerLimit
	}
	a.players = append(a.players, player)
	sort.Strings(a.players)
	a.inputs[player] = map[int]FrameInput{}
	return nil
}

// Players returns the joined players in sorted order.
func (a *RollbackInputArbiter) Players() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, len(a.players))
	copy(out, a.players)
	return out
}

// Submit records one frame input and reports any forced rollback.
func (a *RollbackInputArbiter) Submit(in FrameInput) (SubmitResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(in.Player) == "" {
		return SubmitResult{}, ErrInvalidPlayer
	}
	perPlayer, ok := a.inputs[in.Player]
	if !ok {
		return SubmitResult{}, ErrUnknownPlayer
	}
	if in.Tick <= 0 || in.Sequence <= 0 {
		return SubmitResult{}, ErrInvalidFrame
	}
	if in.Tick > a.simulated+a.cfg.InputWindow {
		return SubmitResult{}, ErrTickOutOfWindow
	}

	if existing, has := perPlayer[in.Tick]; has {
		if existing == in {
			return SubmitResult{Accepted: true}, nil
		}
		if in.Tick <= a.confirmedLocked() {
			return SubmitResult{}, ErrConfirmedConflict
		}
		return SubmitResult{}, ErrInputConflict
	}

	if in.Tick <= a.confirmedLocked() {
		return SubmitResult{}, ErrConfirmedConflict
	}

	var predicted FrameInput
	hadPrediction := false
	if in.Tick <= a.simulated {
		predicted, hadPrediction = a.predictLocked(in.Player, in.Tick)
		if in.Action != predicted.Action {
			span := a.simulated - in.Tick + 1
			if a.cfg.MaxRollbackFrames > 0 && span > a.cfg.MaxRollbackFrames {
				return SubmitResult{}, ErrRollbackBudget
			}
		}
	}

	perPlayer[in.Tick] = in

	if hadPrediction && in.Action != predicted.Action {
		a.rollbacks++
		return SubmitResult{Accepted: true, Rollback: true, RollbackFrom: in.Tick}, nil
	}
	return SubmitResult{Accepted: true}, nil
}

// AdvanceTo simulates forward to the target tick using actual or predicted input.
func (a *RollbackInputArbiter) AdvanceTo(tick int) (AdvanceResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick <= a.simulated {
		return AdvanceResult{}, ErrBackwardAdvance
	}
	span := tick - a.simulated
	if a.cfg.MaxAdvanceFrames > 0 && span > a.cfg.MaxAdvanceFrames {
		return AdvanceResult{}, ErrAdvanceBudget
	}

	predictedSet := map[int]struct{}{}
	for t := a.simulated + 1; t <= tick; t++ {
		for _, player := range a.players {
			if _, has := a.inputs[player][t]; !has {
				predictedSet[t] = struct{}{}
				break
			}
		}
	}

	a.simulated = tick

	predictedTicks := make([]int, 0, len(predictedSet))
	for t := range predictedSet {
		predictedTicks = append(predictedTicks, t)
	}
	sort.Ints(predictedTicks)
	return AdvanceResult{SimulatedTo: tick, PredictedTicks: predictedTicks}, nil
}

// SimulatedTick returns the highest simulated tick.
func (a *RollbackInputArbiter) SimulatedTick() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.simulated
}

// ConfirmedTick returns the highest tick whose inputs are all actual.
func (a *RollbackInputArbiter) ConfirmedTick() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.confirmedLocked()
}

// PendingPlayers returns the joined players without actual input at one tick.
func (a *RollbackInputArbiter) PendingPlayers(tick int) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	pending := []string{}
	for _, player := range a.players {
		if _, has := a.inputs[player][tick]; !has {
			pending = append(pending, player)
		}
	}
	return pending
}

// EffectiveInput returns the actual or predicted input of one player at one tick.
func (a *RollbackInputArbiter) EffectiveInput(tick int, player string) (InputStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.effectiveLocked(tick, player)
}

// RollbackCount returns how many submissions forced a rollback.
func (a *RollbackInputArbiter) RollbackCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.rollbacks
}

// Stats returns a summary of the timeline state.
func (a *RollbackInputArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ArbiterStats{
		Players:   len(a.players),
		Simulated: a.simulated,
		Confirmed: a.confirmedLocked(),
		Rollbacks: a.rollbacks,
	}
}

// predictLocked derives the deterministic predicted input of one player at one
// tick: the most recent actual input repeated, or idle when there is none.
func (a *RollbackInputArbiter) predictLocked(player string, tick int) (FrameInput, bool) {
	perPlayer := a.inputs[player]
	var latest FrameInput
	found := false
	for t, in := range perPlayer {
		if t < tick && (!found || t > latest.Tick) {
			latest = in
			found = true
		}
	}
	if !found {
		return FrameInput{Player: player, Tick: tick, Action: idleAction}, false
	}
	predicted := latest
	predicted.Tick = tick
	return predicted, true
}

func (a *RollbackInputArbiter) effectiveLocked(tick int, player string) (InputStatus, bool) {
	if tick <= 0 {
		return InputStatus{}, false
	}
	perPlayer, ok := a.inputs[player]
	if !ok {
		return InputStatus{}, false
	}
	if in, has := perPlayer[tick]; has {
		return InputStatus{Input: in, Predicted: false, Present: true}, true
	}
	predicted, _ := a.predictLocked(player, tick)
	return InputStatus{Input: predicted, Predicted: true, Present: false}, true
}

// confirmedLocked returns the highest tick in the unbroken run from tick 1 for
// which every joined player has an actual input.
func (a *RollbackInputArbiter) confirmedLocked() int {
	if len(a.players) == 0 {
		return 0
	}
	confirmed := 0
	for tick := 1; ; tick++ {
		for _, player := range a.players {
			if _, has := a.inputs[player][tick]; !has {
				return confirmed
			}
		}
		confirmed = tick
	}
}

// snapshotPayload is the serialisable form of an arbiter timeline.
type snapshotPayload struct {
	Players   []string
	Inputs    map[string]map[int]FrameInput
	Simulated int
	Rollbacks int
}

// Snapshot exports players, inputs and both watermarks.
func (a *RollbackInputArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	players := make([]string, len(a.players))
	copy(players, a.players)
	inputs := make(map[string]map[int]FrameInput, len(a.inputs))
	for player, perPlayer := range a.inputs {
		copied := make(map[int]FrameInput, len(perPlayer))
		for tick, in := range perPlayer {
			copied[tick] = in
		}
		inputs[player] = copied
	}
	payload := snapshotPayload{
		Players:   players,
		Inputs:    inputs,
		Simulated: a.simulated,
		Rollbacks: a.rollbacks,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole timeline from a snapshot.
func (a *RollbackInputArbiter) Restore(data []byte) error {
	var payload snapshotPayload
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if payload.Simulated < 0 || payload.Rollbacks < 0 {
		return ErrBadSnapshot
	}
	seen := map[string]struct{}{}
	players := make([]string, 0, len(payload.Players))
	for _, player := range payload.Players {
		if strings.TrimSpace(player) == "" {
			return ErrBadSnapshot
		}
		if _, dup := seen[player]; dup {
			return ErrBadSnapshot
		}
		seen[player] = struct{}{}
		players = append(players, player)
	}
	if a.cfg.MaxPlayers > 0 && len(players) > a.cfg.MaxPlayers {
		return ErrBadSnapshot
	}
	inputs := map[string]map[int]FrameInput{}
	for _, player := range players {
		perPlayer, ok := payload.Inputs[player]
		if !ok {
			return ErrBadSnapshot
		}
		copied := make(map[int]FrameInput, len(perPlayer))
		for tick, in := range perPlayer {
			if tick <= 0 || in.Sequence <= 0 || strings.TrimSpace(in.Player) == "" || in.Player != player {
				return ErrBadSnapshot
			}
			copied[tick] = in
		}
		inputs[player] = copied
	}
	for player := range payload.Inputs {
		if _, known := seen[player]; !known {
			return ErrBadSnapshot
		}
	}

	sort.Strings(players)
	a.players = players
	a.inputs = inputs
	a.simulated = payload.Simulated
	if payload.Rollbacks > a.rollbacks {
		a.rollbacks = payload.Rollbacks
	}
	return nil
}
