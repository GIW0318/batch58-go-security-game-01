package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the rollback replayer.
var (
	ErrInvalidInput     = errors.New("invalid frame input")
	ErrInvalidAdvance   = errors.New("invalid frame advance")
	ErrFutureFrame      = errors.New("input frame is ahead of the current frame")
	ErrFrameConfirmed   = errors.New("input frame already confirmed")
	ErrOutsideWindow    = errors.New("input frame outside the rollback window")
	ErrInputConflict    = errors.New("conflicting input for the same player and frame")
	ErrFrameFull        = errors.New("frame input budget exceeded")
	ErrPlayerBudget     = errors.New("player budget exceeded")
	ErrReplayBudget     = errors.New("replay budget exceeded")
	ErrConfirmBackwards = errors.New("confirmed frame may not move backwards")
	ErrBadSnapshot      = errors.New("malformed replayer snapshot")
)

// ReplayConfig carries the rollback and input limits.
type ReplayConfig struct {
	RollbackWindow    int
	HistoryLimit      int
	MaxPlayers        int
	MaxInputsPerFrame int
	Seed              uint64
}

// Input is one player command bound to a frame.
type Input struct {
	Frame  int
	Player string
	Action string
	Value  int
}

// RollbackResult reports what one accepted submission caused.
type RollbackResult struct {
	FromFrame int
	Replayed  int
	Digest    string
}

// ReplayStats summarises the replayer.
type ReplayStats struct {
	CurrentFrame   int
	ConfirmedFrame int
	BufferedInputs int
	Accepted       int
	Rollbacks      int
	ReplayedFrames int
	Rejected       int
}

// RollbackFrameReplayer owns the per-frame input table and the deterministic
// state digest used by rollback replay.
type RollbackFrameReplayer struct {
	cfg       ReplayConfig
	mu        sync.Mutex
	current   int
	confirmed int
	inputs    map[int]map[string]Input
	players   map[string]bool
	digest    string
	accepted  int
	rollbacks int
	replayed  int
	rejected  int
}

// NewRollbackFrameReplayer builds an empty replayer at frame zero.
func NewRollbackFrameReplayer(cfg ReplayConfig) *RollbackFrameReplayer {
	return &RollbackFrameReplayer{
		cfg:       cfg,
		confirmed: -1,
		inputs:    make(map[int]map[string]Input),
		players:   make(map[string]bool),
	}
}

// Config returns the limits the replayer was built with.
func (r *RollbackFrameReplayer) Config() ReplayConfig {
	return r.cfg
}

// SubmitInput records one input and replays when it arrives late.
func (r *RollbackFrameReplayer) SubmitInput(in Input) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// Advance moves the current frame forward.
func (r *RollbackFrameReplayer) Advance(frames int) error {
	return errNotImplemented
}

// Confirm closes every frame up to and including frame.
func (r *RollbackFrameReplayer) Confirm(frame int) error {
	return errNotImplemented
}

// CurrentFrame returns the frame that is currently open.
func (r *RollbackFrameReplayer) CurrentFrame() int {
	return 0
}

// ConfirmedFrame returns the highest closed frame.
func (r *RollbackFrameReplayer) ConfirmedFrame() int {
	return -1
}

// InputAt returns the inputs of one frame in canonical player order.
func (r *RollbackFrameReplayer) InputAt(frame int) ([]Input, error) {
	return nil, errNotImplemented
}

// Digest returns the deterministic state digest.
func (r *RollbackFrameReplayer) Digest() string {
	return ""
}

// BufferedInputs returns how many inputs are held.
func (r *RollbackFrameReplayer) BufferedInputs() int {
	return 0
}

// Stats summarises the replayer.
func (r *RollbackFrameReplayer) Stats() ReplayStats {
	return ReplayStats{}
}

// Snapshot exports the frame table, counters and digest inputs.
func (r *RollbackFrameReplayer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole replayer state from a snapshot.
func (r *RollbackFrameReplayer) Restore(data []byte) error {
	return errNotImplemented
}
