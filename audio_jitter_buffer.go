package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the jitter buffer.
var (
	ErrInvalidConfig = errors.New("invalid jitter buffer config")
	ErrInvalidPacket = errors.New("invalid audio packet")
	ErrDuplicateSeq  = errors.New("duplicate audio sequence")
	ErrLatePacket    = errors.New("audio packet arrived too late")
	ErrBufferFull    = errors.New("jitter buffer is full")
	ErrTargetDepth   = errors.New("invalid target depth")
	ErrBadSnapshot   = errors.New("malformed jitter buffer snapshot")
)

var errNotImplemented = errors.New("not implemented")

const (
	// snapshotMagic tags the serialized state so empty or unrelated payloads
	// are rejected as corrupted snapshots.
	snapshotMagic   = "gsb/batch58-go-game-av-06/audio-jitter-buffer"
	snapshotVersion = 1

	// silenceFrames is the fixed frame count of a generated concealment chunk.
	silenceFrames = 1

	// seqCycle is the span of the 16-bit sequence number space.
	seqCycle int64 = 1 << 16
)

// JitterConfig carries the prebuffer depth, capacity and concealment limits.
type JitterConfig struct {
	TargetDepth        int
	MaxPending         int
	ConcealCap         int
	MaxFramesPerPacket int
}

// AudioPacket is one received audio packet identified by a sequence number.
type AudioPacket struct {
	Seq    uint16
	Frames int
}

// PushResult reports how a received packet changed the buffer.
type PushResult struct {
	Accepted    bool
	ExtendedSeq int64
	Pending     int
	Started     bool
}

// PlayoutChunk is one chunk returned to the audio device.
type PlayoutChunk struct {
	Seq       uint16
	Frames    int
	Concealed bool
}

// JitterStats is a read-only summary of the buffer.
type JitterStats struct {
	Received   int
	Played     int
	Concealed  int
	Duplicates int
	Late       int
	Skipped    int
	Pending    int
	Started    bool
	NextSeq    uint16
}

type storedPacket struct {
	Seq    uint16
	Frames int
}

type snapshotPacket struct {
	Ext    int64 `json:"ext"`
	Frames int   `json:"frames"`
}

type snapshotData struct {
	Magic         string           `json:"magic"`
	Version       int              `json:"version"`
	Config        JitterConfig     `json:"config"`
	HasHead       bool             `json:"has_head"`
	Head          int64            `json:"head"`
	Started       bool             `json:"started"`
	ConcealStreak int              `json:"conceal_streak"`
	Received      int              `json:"received"`
	Played        int              `json:"played"`
	Concealed     int              `json:"concealed"`
	Duplicates    int              `json:"duplicates"`
	Late          int              `json:"late"`
	Skipped       int              `json:"skipped"`
	Packets       []snapshotPacket `json:"packets"`
}

// AudioJitterBuffer reorders packets and conceals short gaps on playout.
//
// Wire sequence numbers are unwrapped onto a monotonic int64 extended space
// anchored at the current playhead, so crossing 65535 back to 0 continues
// forward instead of looking like a late packet. Every state transition runs
// under mu, which makes concurrent pushes of the same sequence resolve to
// exactly one winner.
type AudioJitterBuffer struct {
	cfg JitterConfig

	mu sync.Mutex

	// hasHead is false until the first valid packet establishes the playhead.
	hasHead bool
	// head is the extended sequence number of the next chunk to play.
	head int64

	// packets holds accepted, not-yet-played packets keyed by extended seq.
	packets map[int64]storedPacket

	started       bool
	concealStreak int

	received   int
	played     int
	concealed  int
	duplicates int
	late       int
	skipped    int
}

// NewAudioJitterBuffer validates the configuration and builds an empty buffer.
func NewAudioJitterBuffer(cfg JitterConfig) (*AudioJitterBuffer, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &AudioJitterBuffer{
		cfg:     cfg,
		packets: make(map[int64]storedPacket),
	}, nil
}

func validateConfig(cfg JitterConfig) error {
	if cfg.TargetDepth <= 0 ||
		cfg.MaxPending <= 0 ||
		cfg.TargetDepth > cfg.MaxPending ||
		cfg.ConcealCap <= 0 ||
		cfg.MaxFramesPerPacket <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

// extendSeq maps a 16-bit wire sequence onto the extended space anchored at
// ref (the extended next-sequence playhead). It selects the candidate inside
// the current 16-bit cycle closest to ref; the half-cycle tie rule is
// deterministic.
func extendSeq(ref int64, seq uint16) int64 {
	delta := int64(seq) - int64(uint16(ref))
	if delta > 32767 {
		delta -= seqCycle
	} else if delta < -32768 {
		delta += seqCycle
	}
	return ref + delta
}

// Config returns the configuration the buffer is running with.
func (b *AudioJitterBuffer) Config() JitterConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Push inserts one packet unless it is invalid, duplicated, late or over capacity.
func (b *AudioJitterBuffer) Push(packet AudioPacket) (PushResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if packet.Frames < 1 || packet.Frames > b.cfg.MaxFramesPerPacket {
		return PushResult{
			Accepted:    false,
			ExtendedSeq: b.peekExtLocked(packet.Seq),
			Pending:     len(b.packets),
			Started:     b.started,
		}, ErrInvalidPacket
	}

	ext := b.peekExtLocked(packet.Seq)

	if _, exists := b.packets[ext]; exists {
		b.duplicates++
		return b.pushResultLocked(false, ext), ErrDuplicateSeq
	}

	if b.started && ext < b.head {
		b.late++
		return b.pushResultLocked(false, ext), ErrLatePacket
	}

	if len(b.packets) >= b.cfg.MaxPending {
		return b.pushResultLocked(false, ext), ErrBufferFull
	}

	if !b.hasHead {
		b.hasHead = true
		b.head = ext
	} else if !b.started && ext < b.head {
		// Pre-buffer phase: an earlier arrival moves the playhead backward so
		// out-of-order packets are still accepted into the reorder window.
		b.head = ext
	}

	b.packets[ext] = storedPacket{Seq: packet.Seq, Frames: packet.Frames}
	b.received++

	b.evaluateStartLocked()

	return b.pushResultLocked(true, ext), nil
}

// peekExtLocked resolves a wire seq without mutating state.
func (b *AudioJitterBuffer) peekExtLocked(seq uint16) int64 {
	if !b.hasHead {
		return int64(seq)
	}
	return extendSeq(b.head, seq)
}

func (b *AudioJitterBuffer) pushResultLocked(accepted bool, ext int64) PushResult {
	return PushResult{
		Accepted:    accepted,
		ExtendedSeq: ext,
		Pending:     len(b.packets),
		Started:     b.started,
	}
}

// evaluateStartLocked flips the buffer into playout once the prebuffer depth
// is reached.
func (b *AudioJitterBuffer) evaluateStartLocked() {
	if !b.started && len(b.packets) >= b.cfg.TargetDepth {
		b.started = true
	}
}

// Pop returns the next chunk in extended sequence order. A missing head with a
// later buffered packet produces a concealment chunk while the conceal budget
// remains; once the budget is exhausted the head jumps to the earliest pending
// packet. When no later packet exists, Pop reports false without moving the
// head.
func (b *AudioJitterBuffer) Pop() (PlayoutChunk, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.started || !b.hasHead {
		return PlayoutChunk{}, false
	}

	if pkt, ok := b.packets[b.head]; ok {
		delete(b.packets, b.head)
		b.head++
		b.played++
		b.concealStreak = 0
		return PlayoutChunk{Seq: pkt.Seq, Frames: pkt.Frames, Concealed: false}, true
	}

	nextExt, ok := b.earliestAfterHeadLocked()
	if !ok {
		return PlayoutChunk{}, false
	}

	if b.concealStreak < b.cfg.ConcealCap {
		b.concealStreak++
		b.concealed++
		chunk := PlayoutChunk{
			Seq:       uint16(b.head),
			Frames:    silenceFrames,
			Concealed: true,
		}
		b.head++
		return chunk, true
	}

	// Conceal budget exhausted for this gap: skip the missing run and resume
	// directly at the earliest pending packet.
	b.skipped++
	b.head = nextExt
	b.concealStreak = 0

	pkt := b.packets[b.head]
	delete(b.packets, b.head)
	b.head++
	b.played++
	return PlayoutChunk{Seq: pkt.Seq, Frames: pkt.Frames, Concealed: false}, true
}

// earliestAfterHeadLocked returns the smallest buffered extended seq strictly
// greater than the current head.
func (b *AudioJitterBuffer) earliestAfterHeadLocked() (int64, bool) {
	var earliest int64
	found := false
	for ext := range b.packets {
		if ext <= b.head {
			continue
		}
		if !found || ext < earliest {
			earliest = ext
			found = true
		}
	}
	return earliest, found
}

// Pending returns the number of buffered real packets.
func (b *AudioJitterBuffer) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.packets)
}

// Started reports whether playout has begun.
func (b *AudioJitterBuffer) Started() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.started
}

// NextSeq returns the next sequence number that will be played.
func (b *AudioJitterBuffer) NextSeq() (uint16, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasHead {
		return 0, false
	}
	return uint16(b.head), true
}

// SetTargetDepth changes the prebuffer threshold stored in the configuration.
// It applies immediately while prebuffering; after playout has started it does
// not drop buffered packets, and the new depth governs the next prebuffer
// after Reset.
func (b *AudioJitterBuffer) SetTargetDepth(depth int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if depth < 1 || depth > b.cfg.MaxPending {
		return ErrTargetDepth
	}
	b.cfg.TargetDepth = depth
	b.evaluateStartLocked()
	return nil
}

// Reset clears packets, playhead, start state and all counters. The
// configuration (including a target depth changed through SetTargetDepth) is
// retained and governs the next prebuffer.
func (b *AudioJitterBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.packets = make(map[int64]storedPacket)
	b.hasHead = false
	b.head = 0
	b.started = false
	b.concealStreak = 0
	b.received = 0
	b.played = 0
	b.concealed = 0
	b.duplicates = 0
	b.late = 0
	b.skipped = 0
}

// Stats returns the current counters and playout position.
func (b *AudioJitterBuffer) Stats() JitterStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	nextSeq := uint16(0)
	if b.hasHead {
		nextSeq = uint16(b.head)
	}
	return JitterStats{
		Received:   b.received,
		Played:     b.played,
		Concealed:  b.concealed,
		Duplicates: b.duplicates,
		Late:       b.late,
		Skipped:    b.skipped,
		Pending:    len(b.packets),
		Started:    b.started,
		NextSeq:    nextSeq,
	}
}

// Snapshot exports the configuration, playhead, pending packets and counters
// as deterministic JSON.
func (b *AudioJitterBuffer) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	packets := make([]snapshotPacket, 0, len(b.packets))
	for ext, pkt := range b.packets {
		packets = append(packets, snapshotPacket{Ext: ext, Frames: pkt.Frames})
	}
	sort.Slice(packets, func(i, j int) bool {
		return packets[i].Ext < packets[j].Ext
	})

	snap := snapshotData{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		Config:        b.cfg,
		HasHead:       b.hasHead,
		Head:          b.head,
		Started:       b.started,
		ConcealStreak: b.concealStreak,
		Received:      b.received,
		Played:        b.played,
		Concealed:     b.concealed,
		Duplicates:    b.duplicates,
		Late:          b.late,
		Skipped:       b.skipped,
		Packets:       packets,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole buffer state from a snapshot. Any malformed or
// inconsistent payload yields ErrBadSnapshot and leaves the live state
// untouched.
func (b *AudioJitterBuffer) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateConfig(snap.Config); err != nil {
		return ErrBadSnapshot
	}
	if snap.ConcealStreak < 0 ||
		snap.Received < 0 || snap.Played < 0 || snap.Concealed < 0 ||
		snap.Duplicates < 0 || snap.Late < 0 || snap.Skipped < 0 {
		return ErrBadSnapshot
	}
	if len(snap.Packets) > snap.Config.MaxPending {
		return ErrBadSnapshot
	}

	packets := make(map[int64]storedPacket, len(snap.Packets))
	for _, pkt := range snap.Packets {
		if pkt.Frames < 1 || pkt.Frames > snap.Config.MaxFramesPerPacket {
			return ErrBadSnapshot
		}
		if _, exists := packets[pkt.Ext]; exists {
			return ErrBadSnapshot
		}
		packets[pkt.Ext] = storedPacket{Seq: uint16(pkt.Ext), Frames: pkt.Frames}
	}

	// All validation passed; commit the new state in one step so a rejected
	// snapshot never mutates the live buffer.
	b.cfg = snap.Config
	b.hasHead = snap.HasHead
	b.head = snap.Head
	b.started = snap.Started
	b.concealStreak = snap.ConcealStreak
	b.received = snap.Received
	b.played = snap.Played
	b.concealed = snap.Concealed
	b.duplicates = snap.Duplicates
	b.late = snap.Late
	b.skipped = snap.Skipped
	b.packets = packets

	return nil
}
