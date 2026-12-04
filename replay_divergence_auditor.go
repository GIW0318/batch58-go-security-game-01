package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Sentinel errors reported by the replay verifier.
var (
	ErrInvalidConfig = errors.New("invalid replay config")
	ErrTickOrder     = errors.New("tick order violation")
	ErrInputOrder    = errors.New("input order violation")
	ErrInputBudget   = errors.New("tick input budget exhausted")
	ErrDigestBreak   = errors.New("state digest chain broken")
	ErrTickBudget    = errors.New("replay tick budget exhausted")
	ErrDiverged      = errors.New("replay already diverged")
	ErrBadSnapshot   = errors.New("malformed replay snapshot")
)

// Divergence kinds reported by the verifier.
const (
	DivergenceTickGap     = "tick_gap"
	DivergenceInputOrder  = "input_order"
	DivergenceInputBudget = "input_budget"
	DivergenceDigestBreak = "digest_break"
)

// ReplayConfig carries the replay limits and the genesis digest.
type ReplayConfig struct {
	MaxTicks         int
	MaxInputsPerTick int
	CheckpointEvery  int
	GenesisDigest    string
}

// PlayerInput is one player command recorded for a tick.
type PlayerInput struct {
	PlayerID string
	Sequence int
	Command  string
}

// ReplayFrame is one recorded tick with its input list and digest chain links.
type ReplayFrame struct {
	Tick        int
	PrevDigest  string
	StateDigest string
	Inputs      []PlayerInput
}

// Divergence locates the first inconsistent tick of a replay.
type Divergence struct {
	Tick   int
	Kind   string
	Detail string
}

// ReplayStats summarizes the accepted prefix of a replay.
type ReplayStats struct {
	Accepted    int
	Checkpoints int
	LastTick    int
	Diverged    bool
}

// replaySnapshot is the serialized form of a verifier state.
type replaySnapshot struct {
	Version     int           `json:"version"`
	Config      ReplayConfig  `json:"config"`
	Frames      []ReplayFrame `json:"frames"`
	Checkpoints []int         `json:"checkpoints"`
	Divergence  *Divergence   `json:"divergence,omitempty"`
}

const replaySnapshotVersion = 1

// ReplayDivergenceAuditor owns the accepted tick prefix and its checkpoints.
type ReplayDivergenceAuditor struct {
	cfg         ReplayConfig
	mu          sync.Mutex
	frames      []ReplayFrame
	checkpoints []int
	divergence  *Divergence
}

// NewReplayDivergenceAuditor builds an empty verifier with the given limits.
func NewReplayDivergenceAuditor(cfg ReplayConfig) *ReplayDivergenceAuditor {
	return &ReplayDivergenceAuditor{cfg: cfg}
}

// Config returns the limits the verifier was built with.
func (a *ReplayDivergenceAuditor) Config() ReplayConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Append validates one frame against the accepted prefix and appends it.
func (a *ReplayDivergenceAuditor) Append(frame ReplayFrame) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return ErrInvalidConfig
	}
	if a.divergence != nil {
		return ErrDiverged
	}
	if len(a.frames) >= a.cfg.MaxTicks {
		return ErrTickBudget
	}

	expected := len(a.frames) + 1
	if frame.Tick != expected {
		a.freeze(DivergenceTickGap, expected,
			fmt.Sprintf("expected tick %d, got %d", expected, frame.Tick))
		return ErrTickOrder
	}
	if len(frame.Inputs) > a.cfg.MaxInputsPerTick {
		a.freeze(DivergenceInputBudget, expected,
			fmt.Sprintf("tick %d carries %d inputs, budget is %d",
				expected, len(frame.Inputs), a.cfg.MaxInputsPerTick))
		return ErrInputBudget
	}
	if !inputsWellOrdered(frame.Inputs) {
		a.freeze(DivergenceInputOrder, expected,
			fmt.Sprintf("tick %d inputs must be strictly ascending by player id", expected))
		return ErrInputOrder
	}

	wantPrevDigest := a.cfg.GenesisDigest
	if len(a.frames) > 0 {
		wantPrevDigest = a.frames[len(a.frames)-1].StateDigest
	}
	if frame.PrevDigest != wantPrevDigest || frame.StateDigest == "" {
		a.freeze(DivergenceDigestBreak, expected,
			fmt.Sprintf("tick %d breaks the state digest chain", expected))
		return ErrDigestBreak
	}

	accepted := ReplayFrame{
		Tick:        frame.Tick,
		PrevDigest:  frame.PrevDigest,
		StateDigest: frame.StateDigest,
		Inputs:      append([]PlayerInput(nil), frame.Inputs...),
	}
	a.frames = append(a.frames, accepted)
	if len(a.frames)%a.cfg.CheckpointEvery == 0 {
		a.checkpoints = append(a.checkpoints, len(a.frames))
	}
	return nil
}

// Verify returns the first recorded divergence, if any.
func (a *ReplayDivergenceAuditor) Verify() (Divergence, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.divergence == nil {
		return Divergence{}, false
	}
	return *a.divergence, true
}

// Diverged reports whether a divergence is currently recorded.
func (a *ReplayDivergenceAuditor) Diverged() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.divergence != nil
}

// Rewind discards every frame after the given tick and clears the divergence.
func (a *ReplayDivergenceAuditor) Rewind(tick int) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < 0 {
		tick = 0
	}
	if tick > len(a.frames) {
		return 0
	}

	removed := len(a.frames) - tick
	a.frames = a.frames[:tick]

	cut := 0
	for cut < len(a.checkpoints) && a.checkpoints[cut] <= tick {
		cut++
	}
	a.checkpoints = a.checkpoints[:cut]

	a.divergence = nil
	return removed
}

// Frame returns the accepted frame of one tick.
func (a *ReplayDivergenceAuditor) Frame(tick int) (ReplayFrame, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if tick < 1 || tick > len(a.frames) {
		return ReplayFrame{}, false
	}
	frame := a.frames[tick-1]
	frame.Inputs = append([]PlayerInput(nil), frame.Inputs...)
	return frame, true
}

// LastTick returns the last accepted tick, zero when the prefix is empty.
func (a *ReplayDivergenceAuditor) LastTick() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.frames)
}

// AcceptedTicks returns the number of accepted frames.
func (a *ReplayDivergenceAuditor) AcceptedTicks() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.frames)
}

// CheckpointTicks returns the sorted checkpoint ticks of the accepted prefix.
func (a *ReplayDivergenceAuditor) CheckpointTicks() []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]int(nil), a.checkpoints...)
}

// Stats returns the counters of the accepted prefix.
func (a *ReplayDivergenceAuditor) Stats() ReplayStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ReplayStats{
		Accepted:    len(a.frames),
		Checkpoints: len(a.checkpoints),
		LastTick:    len(a.frames),
		Diverged:    a.divergence != nil,
	}
}

// Snapshot exports the accepted prefix, checkpoints and divergence.
func (a *ReplayDivergenceAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := replaySnapshot{
		Version:     replaySnapshotVersion,
		Config:      a.cfg,
		Frames:      make([]ReplayFrame, len(a.frames)),
		Checkpoints: append([]int(nil), a.checkpoints...),
	}
	for i, frame := range a.frames {
		frame.Inputs = append([]PlayerInput(nil), frame.Inputs...)
		snap.Frames[i] = frame
	}
	if a.divergence != nil {
		divergence := *a.divergence
		snap.Divergence = &divergence
	}
	return json.Marshal(snap)
}

// Restore replaces the whole verifier state from a snapshot.
func (a *ReplayDivergenceAuditor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap replaySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snap); err != nil {
		return ErrBadSnapshot
	}

	frames := make([]ReplayFrame, len(snap.Frames))
	for i, frame := range snap.Frames {
		frame.Inputs = append([]PlayerInput(nil), frame.Inputs...)
		frames[i] = frame
	}
	checkpoints := append([]int(nil), snap.Checkpoints...)
	var divergence *Divergence
	if snap.Divergence != nil {
		restored := *snap.Divergence
		divergence = &restored
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.frames = frames
	a.checkpoints = checkpoints
	a.divergence = divergence
	return nil
}

func (a *ReplayDivergenceAuditor) freeze(kind string, tick int, detail string) {
	a.divergence = &Divergence{Tick: tick, Kind: kind, Detail: detail}
}

func validConfig(cfg ReplayConfig) bool {
	return cfg.MaxTicks > 0 &&
		cfg.MaxInputsPerTick > 0 &&
		cfg.CheckpointEvery > 0 &&
		cfg.GenesisDigest != ""
}

func inputsWellOrdered(inputs []PlayerInput) bool {
	previousPlayer := ""
	for _, input := range inputs {
		if input.PlayerID == "" || input.Sequence < 0 || input.PlayerID <= previousPlayer {
			return false
		}
		previousPlayer = input.PlayerID
	}
	return true
}

func validateSnapshot(snap replaySnapshot) error {
	if snap.Version != replaySnapshotVersion || !validConfig(snap.Config) {
		return ErrBadSnapshot
	}
	if len(snap.Frames) > snap.Config.MaxTicks {
		return ErrBadSnapshot
	}

	wantPrevDigest := snap.Config.GenesisDigest
	for i, frame := range snap.Frames {
		if frame.Tick != i+1 ||
			frame.StateDigest == "" ||
			frame.PrevDigest != wantPrevDigest ||
			len(frame.Inputs) > snap.Config.MaxInputsPerTick ||
			!inputsWellOrdered(frame.Inputs) {
			return ErrBadSnapshot
		}
		wantPrevDigest = frame.StateDigest
	}

	previousCheckpoint := 0
	for _, tick := range snap.Checkpoints {
		if tick <= previousCheckpoint ||
			tick > len(snap.Frames) ||
			tick%snap.Config.CheckpointEvery != 0 {
			return ErrBadSnapshot
		}
		previousCheckpoint = tick
	}

	if snap.Divergence != nil {
		switch snap.Divergence.Kind {
		case DivergenceTickGap, DivergenceInputOrder, DivergenceInputBudget, DivergenceDigestBreak:
		default:
			return ErrBadSnapshot
		}
		if snap.Divergence.Tick != len(snap.Frames)+1 {
			return ErrBadSnapshot
		}
	}
	return nil
}
