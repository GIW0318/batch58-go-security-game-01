package task

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/fnv"
	"sort"
	"sync"
)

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

// snapshotMagic tags the on-disk snapshot so unrelated data is rejected.
const snapshotMagic = "rollback-frame-replayer-v1"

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
	// inputs maps frame -> player -> Input, keeping at most one command per
	// player for a given frame.
	inputs map[int]map[string]Input
	// players records every player that has ever submitted an input.
	players   map[string]bool
	digest    string
	accepted  int
	rollbacks int
	replayed  int
	rejected  int
}

// NewRollbackFrameReplayer builds an empty replayer at frame zero.
func NewRollbackFrameReplayer(cfg ReplayConfig) *RollbackFrameReplayer {
	r := &RollbackFrameReplayer{
		cfg:       cfg,
		current:   0,
		confirmed: -1,
		inputs:    make(map[int]map[string]Input),
		players:   make(map[string]bool),
	}
	r.digest = r.computeDigest()
	return r
}

// Config returns the limits the replayer was built with.
func (r *RollbackFrameReplayer) Config() ReplayConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SubmitInput records one input and replays when it arrives late.
func (r *RollbackFrameReplayer) SubmitInput(in Input) (RollbackResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// 1. Field and frame validation.
	if in.Player == "" || in.Action == "" || in.Frame < 0 {
		r.rejected++
		return RollbackResult{}, ErrInvalidInput
	}
	if in.Frame > r.current {
		r.rejected++
		return RollbackResult{}, ErrFutureFrame
	}
	if in.Frame <= r.confirmed {
		r.rejected++
		return RollbackResult{}, ErrFrameConfirmed
	}
	if in.Frame < r.current-r.cfg.RollbackWindow {
		r.rejected++
		return RollbackResult{}, ErrOutsideWindow
	}

	frameInputs := r.inputs[in.Frame]

	// 3. Idempotent duplicate or conflicting content for the same player/frame.
	if existing, ok := frameInputs[in.Player]; ok {
		if existing == in {
			return RollbackResult{FromFrame: -1, Replayed: 0, Digest: r.digest}, nil
		}
		r.rejected++
		return RollbackResult{}, ErrInputConflict
	}

	// 4. Budget checks apply only to genuinely new players / new frame slots.
	if !r.players[in.Player] {
		if r.cfg.MaxPlayers > 0 && len(r.players) >= r.cfg.MaxPlayers {
			r.rejected++
			return RollbackResult{}, ErrPlayerBudget
		}
	}
	if r.cfg.MaxInputsPerFrame > 0 && len(frameInputs) >= r.cfg.MaxInputsPerFrame {
		r.rejected++
		return RollbackResult{}, ErrFrameFull
	}

	// 5. A late input (frame < current) triggers a rollback replay covering
	// the inclusive range [frame, current]. The replay length must stay within
	// the history budget before any state changes.
	isLate := in.Frame < r.current
	replayFrames := 0
	if isLate {
		replayFrames = r.current - in.Frame + 1
		if replayFrames > r.cfg.HistoryLimit {
			r.rejected++
			return RollbackResult{}, ErrReplayBudget
		}
	}

	if frameInputs == nil {
		frameInputs = make(map[string]Input)
		r.inputs[in.Frame] = frameInputs
	}
	frameInputs[in.Player] = in
	r.players[in.Player] = true
	r.accepted++

	result := RollbackResult{FromFrame: -1, Replayed: 0, Digest: ""}
	if isLate {
		r.rollbacks++
		r.replayed += replayFrames
		result.FromFrame = in.Frame
		result.Replayed = replayFrames
	}

	// 6/7. The digest is always derived from the canonical frame/player order,
	// so submission order and replay count cannot affect it.
	r.digest = r.computeDigest()
	result.Digest = r.digest
	return result, nil
}

// Advance moves the current frame forward.
func (r *RollbackFrameReplayer) Advance(frames int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if frames < 0 {
		return ErrInvalidAdvance
	}
	if frames == 0 {
		return nil
	}
	r.current += frames
	r.digest = r.computeDigest()
	return nil
}

// Confirm closes every frame up to and including frame.
func (r *RollbackFrameReplayer) Confirm(frame int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if frame <= r.confirmed {
		return ErrConfirmBackwards
	}
	if frame > r.current {
		return ErrFutureFrame
	}
	r.confirmed = frame
	return nil
}

// CurrentFrame returns the frame that is currently open.
func (r *RollbackFrameReplayer) CurrentFrame() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

// ConfirmedFrame returns the highest closed frame.
func (r *RollbackFrameReplayer) ConfirmedFrame() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.confirmed
}

// InputAt returns the inputs of one frame in canonical player order.
func (r *RollbackFrameReplayer) InputAt(frame int) ([]Input, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// sortedInputsAt always allocates a fresh slice, so callers cannot mutate
	// the internal input table; empty frames still yield a non-nil list.
	return r.sortedInputsAt(frame), nil
}

// Digest returns the deterministic state digest.
func (r *RollbackFrameReplayer) Digest() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.digest
}

// BufferedInputs returns how many inputs are held.
func (r *RollbackFrameReplayer) BufferedInputs() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := 0
	for _, frameInputs := range r.inputs {
		total += len(frameInputs)
	}
	return total
}

// Stats summarises the replayer.
func (r *RollbackFrameReplayer) Stats() ReplayStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := 0
	for _, frameInputs := range r.inputs {
		total += len(frameInputs)
	}
	return ReplayStats{
		CurrentFrame:   r.current,
		ConfirmedFrame: r.confirmed,
		BufferedInputs: total,
		Accepted:       r.accepted,
		Rollbacks:      r.rollbacks,
		ReplayedFrames: r.replayed,
		Rejected:       r.rejected,
	}
}

// snapshotFrame is one frame's inputs as a JSON-friendly ordered list.
type snapshotFrame struct {
	Frame  int     `json:"frame"`
	Inputs []Input `json:"inputs"`
}

type snapshotData struct {
	Magic     string          `json:"magic"`
	Current   int             `json:"current"`
	Confirmed int             `json:"confirmed"`
	Seed      uint64          `json:"seed"`
	Frames    []snapshotFrame `json:"frames"`
	Accepted  int             `json:"accepted"`
	Rollbacks int             `json:"rollbacks"`
	Replayed  int             `json:"replayed"`
	Rejected  int             `json:"rejected"`
}

// Snapshot exports the frame table, counters and digest inputs.
func (r *RollbackFrameReplayer) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	frames := make([]snapshotFrame, 0, len(r.inputs))
	for frame := range r.inputs {
		frames = append(frames, snapshotFrame{
			Frame:  frame,
			Inputs: append([]Input(nil), r.sortedInputsAt(frame)...),
		})
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i].Frame < frames[j].Frame })

	data := snapshotData{
		Magic:     snapshotMagic,
		Current:   r.current,
		Confirmed: r.confirmed,
		Seed:      r.cfg.Seed,
		Frames:    frames,
		Accepted:  r.accepted,
		Rollbacks: r.rollbacks,
		Replayed:  r.replayed,
		Rejected:  r.rejected,
	}
	return json.Marshal(data)
}

// Restore replaces the whole replayer state from a snapshot.
func (r *RollbackFrameReplayer) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	if snap.Current < 0 || snap.Confirmed < -1 || snap.Confirmed > snap.Current {
		return ErrBadSnapshot
	}
	if snap.Accepted < 0 || snap.Rollbacks < 0 || snap.Replayed < 0 || snap.Rejected < 0 {
		return ErrBadSnapshot
	}

	inputs := make(map[int]map[string]Input, len(snap.Frames))
	players := make(map[string]bool)
	for _, frame := range snap.Frames {
		if frame.Frame < 0 || frame.Frame > snap.Current {
			return ErrBadSnapshot
		}
		frameInputs, ok := inputs[frame.Frame]
		if !ok {
			frameInputs = make(map[string]Input)
			inputs[frame.Frame] = frameInputs
		}
		for _, in := range frame.Inputs {
			if in.Player == "" || in.Action == "" || in.Frame != frame.Frame {
				return ErrBadSnapshot
			}
			if _, dup := frameInputs[in.Player]; dup {
				return ErrBadSnapshot
			}
			frameInputs[in.Player] = in
			players[in.Player] = true
		}
	}

	// Only swap the state once every validation has passed so a malformed
	// snapshot leaves the existing replayer untouched.
	r.cfg.Seed = snap.Seed
	r.current = snap.Current
	r.confirmed = snap.Confirmed
	r.inputs = inputs
	r.players = players
	r.accepted = snap.Accepted
	r.rollbacks = snap.Rollbacks
	r.replayed = snap.Replayed
	r.rejected = snap.Rejected
	r.digest = r.computeDigest()
	return nil
}

// sortedInputsAt returns a frame's inputs ordered by player id. The caller
// must hold r.mu.
func (r *RollbackFrameReplayer) sortedInputsAt(frame int) []Input {
	frameInputs := r.inputs[frame]
	ordered := make([]Input, 0, len(frameInputs))
	for _, in := range frameInputs {
		ordered = append(ordered, in)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Player < ordered[j].Player })
	return ordered
}

// computeDigest folds the seed, current frame and every frame's canonically
// ordered inputs (including empty frames up to the current frame) into one
// stable hash. The caller must hold r.mu.
func (r *RollbackFrameReplayer) computeDigest() string {
	hasher := fnv.New64a()
	var buf [8]byte

	binary.LittleEndian.PutUint64(buf[:], r.cfg.Seed)
	hasher.Write(buf[:])
	binary.LittleEndian.PutUint64(buf[:], uint64(r.current))
	hasher.Write(buf[:])

	for frame := 0; frame <= r.current; frame++ {
		binary.LittleEndian.PutUint64(buf[:], uint64(frame))
		hasher.Write(buf[:])
		for _, in := range r.sortedInputsAt(frame) {
			writeHashString(hasher, in.Player)
			writeHashString(hasher, in.Action)
			binary.LittleEndian.PutUint64(buf[:], uint64(in.Value))
			hasher.Write(buf[:])
		}
		// Frame terminator makes empty frames and boundary positions explicit.
		hasher.Write([]byte{0})
	}
	return formatHash(hasher.Sum64())
}

func writeHashString(hasher interface {
	Write([]byte) (int, error)
}, value string) {
	var length [8]byte
	binary.LittleEndian.PutUint64(length[:], uint64(len(value)))
	hasher.Write(length[:])
	hasher.Write([]byte(value))
}

func formatHash(value uint64) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 16)
	for i := 15; i >= 0; i-- {
		out[i] = hexDigits[value&0xf]
		value >>= 4
	}
	return string(out)
}
