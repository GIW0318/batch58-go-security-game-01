package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// AudioJitterBuffer reorders packets and conceals short gaps on playout.
type AudioJitterBuffer struct {
	cfg JitterConfig
	mu  sync.Mutex
}

// NewAudioJitterBuffer validates the configuration and builds an empty buffer.
func NewAudioJitterBuffer(cfg JitterConfig) (*AudioJitterBuffer, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the buffer was built with.
func (b *AudioJitterBuffer) Config() JitterConfig {
	return JitterConfig{}
}

// Push inserts one packet unless it is invalid, duplicated, late or over capacity.
func (b *AudioJitterBuffer) Push(packet AudioPacket) (PushResult, error) {
	return PushResult{}, errNotImplemented
}

// Pop returns the next chunk in sequence order, concealing a short gap if needed.
func (b *AudioJitterBuffer) Pop() (PlayoutChunk, bool) {
	return PlayoutChunk{}, false
}

// Pending returns the number of buffered packets.
func (b *AudioJitterBuffer) Pending() int {
	return 0
}

// Started reports whether playout has begun.
func (b *AudioJitterBuffer) Started() bool {
	return false
}

// NextSeq returns the next sequence number that will be played.
func (b *AudioJitterBuffer) NextSeq() (uint16, bool) {
	return 0, false
}

// SetTargetDepth changes the prebuffer depth before playout begins.
func (b *AudioJitterBuffer) SetTargetDepth(depth int) error {
	return errNotImplemented
}

// Reset clears packets, playhead and counters.
func (b *AudioJitterBuffer) Reset() {
}

// Stats returns the current counters.
func (b *AudioJitterBuffer) Stats() JitterStats {
	return JitterStats{}
}

// Snapshot exports the configuration, playhead, packets and counters.
func (b *AudioJitterBuffer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the buffer state from a snapshot.
func (b *AudioJitterBuffer) Restore(data []byte) error {
	return errNotImplemented
}
