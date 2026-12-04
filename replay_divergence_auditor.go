package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ReplayDivergenceAuditor owns the accepted tick prefix and its checkpoints.
type ReplayDivergenceAuditor struct {
	cfg ReplayConfig
	mu  sync.Mutex
}

// NewReplayDivergenceAuditor builds an empty verifier with the given limits.
func NewReplayDivergenceAuditor(cfg ReplayConfig) *ReplayDivergenceAuditor {
	return &ReplayDivergenceAuditor{cfg: cfg}
}

// Config returns the limits the verifier was built with.
func (a *ReplayDivergenceAuditor) Config() ReplayConfig {
	return a.cfg
}

// Append validates one frame against the accepted prefix and appends it.
func (a *ReplayDivergenceAuditor) Append(frame ReplayFrame) error {
	return errNotImplemented
}

// Verify returns the first recorded divergence, if any.
func (a *ReplayDivergenceAuditor) Verify() (Divergence, bool) {
	return Divergence{}, false
}

// Diverged reports whether a divergence is currently recorded.
func (a *ReplayDivergenceAuditor) Diverged() bool {
	return false
}

// Rewind discards every frame after the given tick and clears the divergence.
func (a *ReplayDivergenceAuditor) Rewind(tick int) int {
	return 0
}

// Frame returns the accepted frame of one tick.
func (a *ReplayDivergenceAuditor) Frame(tick int) (ReplayFrame, bool) {
	return ReplayFrame{}, false
}

// LastTick returns the last accepted tick, zero when the prefix is empty.
func (a *ReplayDivergenceAuditor) LastTick() int {
	return 0
}

// AcceptedTicks returns the number of accepted frames.
func (a *ReplayDivergenceAuditor) AcceptedTicks() int {
	return 0
}

// CheckpointTicks returns the sorted checkpoint ticks of the accepted prefix.
func (a *ReplayDivergenceAuditor) CheckpointTicks() []int {
	return nil
}

// Stats returns the counters of the accepted prefix.
func (a *ReplayDivergenceAuditor) Stats() ReplayStats {
	return ReplayStats{}
}

// Snapshot exports the accepted prefix, checkpoints and divergence.
func (a *ReplayDivergenceAuditor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole verifier state from a snapshot.
func (a *ReplayDivergenceAuditor) Restore(data []byte) error {
	return errNotImplemented
}
