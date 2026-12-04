package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the muxer.
var (
	ErrInvalidTrack    = errors.New("invalid track")
	ErrTrackExists     = errors.New("track already registered")
	ErrUnknownTrack    = errors.New("unknown track")
	ErrInvalidPacket   = errors.New("invalid packet")
	ErrPacketTooLate   = errors.New("packet is behind the release window")
	ErrTrackBufferFull = errors.New("track pending buffer is full")
	ErrFinalized       = errors.New("muxer already finalized")
	ErrBadSnapshot     = errors.New("malformed muxer snapshot")
)

// MuxConfig carries the interleave and segment limits.
type MuxConfig struct {
	MaxPendingPerTrack int
	MaxLateness        int64
	SegmentTicks       int64
}

// Packet is one recording unit offered to the muxer.
type Packet struct {
	TrackID     string
	Timestamp   int64
	Keyframe    bool
	PayloadSize int
}

// MuxedPacket is one packet released in interleaved order.
type MuxedPacket struct {
	TrackID     string
	Timestamp   int64
	Keyframe    bool
	PayloadSize int
	Segment     int
	Arrival     int64
}

// SubmitResult reports the packets released by one submission.
type SubmitResult struct {
	Accepted bool
	Released []MuxedPacket
}

// SegmentInfo summarizes one recording segment.
type SegmentInfo struct {
	Index          int
	StartTimestamp int64
	EndTimestamp   int64
	PacketCount    int
	Bytes          int
	Closed         bool
}

// TrackInterleaveMuxer owns the pending buffers, release watermark and segments.
type TrackInterleaveMuxer struct {
	cfg MuxConfig
	mu  sync.Mutex
}

// NewTrackInterleaveMuxer builds an empty muxer with the given limits.
func NewTrackInterleaveMuxer(cfg MuxConfig) *TrackInterleaveMuxer {
	if cfg.MaxPendingPerTrack <= 0 {
		cfg.MaxPendingPerTrack = 1 << 20
	}
	return &TrackInterleaveMuxer{cfg: cfg}
}

// Config returns the limits the muxer was built with.
func (m *TrackInterleaveMuxer) Config() MuxConfig {
	return m.cfg
}

// RegisterTrack adds one track with its tie-break priority and video flag.
func (m *TrackInterleaveMuxer) RegisterTrack(trackID string, priority int, video bool) error {
	return errNotImplemented
}

// Submit offers one packet and releases every packet below the watermark.
func (m *TrackInterleaveMuxer) Submit(p Packet) (SubmitResult, error) {
	return SubmitResult{}, errNotImplemented
}

// Finalize flushes all pending packets and closes the last segment.
func (m *TrackInterleaveMuxer) Finalize() ([]MuxedPacket, error) {
	return nil, errNotImplemented
}

// CurrentSegment returns the open segment, or index minus one when none exists.
func (m *TrackInterleaveMuxer) CurrentSegment() SegmentInfo {
	return SegmentInfo{Index: -1}
}

// Segment returns one closed segment by index.
func (m *TrackInterleaveMuxer) Segment(index int) (SegmentInfo, bool) {
	return SegmentInfo{}, false
}

// PendingCount returns how many packets one track is still holding.
func (m *TrackInterleaveMuxer) PendingCount(trackID string) int {
	return 0
}

// ReleasedCount returns how many packets have left the pending buffers.
func (m *TrackInterleaveMuxer) ReleasedCount() int {
	return 0
}

// Watermark returns the timestamp of the last released packet.
func (m *TrackInterleaveMuxer) Watermark() int64 {
	return 0
}

// Snapshot exports tracks, pending packets, released packets and segments.
func (m *TrackInterleaveMuxer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole muxer state from a snapshot.
func (m *TrackInterleaveMuxer) Restore(data []byte) error {
	return errNotImplemented
}
