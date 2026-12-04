package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

type trackState struct {
	id       string
	priority int
	video    bool
	pending  []queuedPacket
}

// queuedPacket is a buffered packet with its global arrival sequence number.
type queuedPacket struct {
	TrackID     string
	Timestamp   int64
	Keyframe    bool
	PayloadSize int
	Arrival     int64
}

type snapTrack struct {
	ID       string
	Priority int
	Video    bool
}

type muxerSnapshot struct {
	Version       int            `json:"version"`
	Tracks        []snapTrack    `json:"tracks"`
	Pending       []queuedPacket `json:"pending"`
	Released      []MuxedPacket  `json:"released"`
	Segments      []SegmentInfo  `json:"segments"`
	HighestSeen   int64          `json:"highest_seen"`
	Watermark     int64          `json:"watermark"`
	ArrivalSeq    int64          `json:"arrival_seq"`
	ReleasedCount int            `json:"released_count"`
	Finalized     bool           `json:"finalized"`
}

// TrackInterleaveMuxer owns the pending buffers, release watermark and segments.
type TrackInterleaveMuxer struct {
	cfg         MuxConfig
	mu          sync.Mutex
	tracks      map[string]*trackState
	trackOrder  []string
	released    []MuxedPacket
	segments    []SegmentInfo
	highestSeen int64
	watermark   int64
	arrivalSeq  int64
	finalized   bool
}

// NewTrackInterleaveMuxer builds an empty muxer with the given limits.
func NewTrackInterleaveMuxer(cfg MuxConfig) *TrackInterleaveMuxer {
	if cfg.MaxPendingPerTrack <= 0 {
		cfg.MaxPendingPerTrack = 1 << 20
	}
	return &TrackInterleaveMuxer{
		cfg:       cfg,
		tracks:    make(map[string]*trackState),
		watermark: -1,
	}
}

// Config returns the limits the muxer was built with.
func (m *TrackInterleaveMuxer) Config() MuxConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// RegisterTrack adds one track with its tie-break priority and video flag.
func (m *TrackInterleaveMuxer) RegisterTrack(trackID string, priority int, video bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.finalized {
		return ErrFinalized
	}
	if trackID == "" || priority < 0 {
		return ErrInvalidTrack
	}
	if _, ok := m.tracks[trackID]; ok {
		return ErrTrackExists
	}
	m.tracks[trackID] = &trackState{id: trackID, priority: priority, video: video}
	m.trackOrder = append(m.trackOrder, trackID)
	return nil
}

// Submit offers one packet and releases every packet below the watermark.
func (m *TrackInterleaveMuxer) Submit(p Packet) (SubmitResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.finalized {
		return SubmitResult{}, ErrFinalized
	}
	if p.Timestamp < 0 || p.PayloadSize < 0 {
		return SubmitResult{}, ErrInvalidPacket
	}
	track, ok := m.tracks[p.TrackID]
	if !ok {
		return SubmitResult{}, ErrUnknownTrack
	}
	bound := m.highestSeen - m.cfg.MaxLateness
	if p.Timestamp < bound || p.Timestamp <= m.watermark {
		return SubmitResult{}, ErrPacketTooLate
	}
	if len(track.pending) >= m.cfg.MaxPendingPerTrack {
		return SubmitResult{}, ErrTrackBufferFull
	}
	queued := queuedPacket{
		TrackID:     p.TrackID,
		Timestamp:   p.Timestamp,
		Keyframe:    p.Keyframe,
		PayloadSize: p.PayloadSize,
		Arrival:     m.arrivalSeq,
	}
	m.arrivalSeq++
	track.pending = append(track.pending, queued)
	if p.Timestamp > m.highestSeen {
		m.highestSeen = p.Timestamp
	}
	return SubmitResult{Accepted: true, Released: m.releaseLocked(false)}, nil
}

// Finalize flushes all pending packets and closes the last segment.
func (m *TrackInterleaveMuxer) Finalize() ([]MuxedPacket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.finalized {
		return []MuxedPacket{}, nil
	}
	m.finalized = true
	released := m.releaseLocked(true)
	if len(m.segments) > 0 {
		m.segments[len(m.segments)-1].Closed = true
	}
	return released, nil
}

// CurrentSegment returns the open segment, or index minus one when none exists.
func (m *TrackInterleaveMuxer) CurrentSegment() SegmentInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.segments) == 0 || m.segments[len(m.segments)-1].Closed {
		return SegmentInfo{Index: -1}
	}
	return m.segments[len(m.segments)-1]
}

// Segment returns one closed segment by index.
func (m *TrackInterleaveMuxer) Segment(index int) (SegmentInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if index < 0 || index >= len(m.segments) || !m.segments[index].Closed {
		return SegmentInfo{}, false
	}
	return m.segments[index], true
}

// PendingCount returns how many packets one track is still holding.
func (m *TrackInterleaveMuxer) PendingCount(trackID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	track, ok := m.tracks[trackID]
	if !ok {
		return 0
	}
	return len(track.pending)
}

// ReleasedCount returns how many packets have left the pending buffers.
func (m *TrackInterleaveMuxer) ReleasedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.released)
}

// Watermark returns the timestamp of the last released packet.
func (m *TrackInterleaveMuxer) Watermark() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.watermark
}

// Snapshot exports tracks, pending packets, released packets and segments.
func (m *TrackInterleaveMuxer) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := muxerSnapshot{
		Version:       1,
		Released:      append([]MuxedPacket(nil), m.released...),
		Segments:      append([]SegmentInfo(nil), m.segments...),
		HighestSeen:   m.highestSeen,
		Watermark:     m.watermark,
		ArrivalSeq:    m.arrivalSeq,
		ReleasedCount: len(m.released),
		Finalized:     m.finalized,
	}
	for _, id := range m.trackOrder {
		track := m.tracks[id]
		snap.Tracks = append(snap.Tracks, snapTrack{ID: track.id, Priority: track.priority, Video: track.video})
		snap.Pending = append(snap.Pending, append([]queuedPacket(nil), track.pending...)...)
	}
	return json.Marshal(snap)
}

// Restore replaces the whole muxer state from a snapshot.
func (m *TrackInterleaveMuxer) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var snap muxerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := snap.validate(); err != nil {
		return err
	}

	tracks := make(map[string]*trackState, len(snap.Tracks))
	order := make([]string, 0, len(snap.Tracks))
	for _, stored := range snap.Tracks {
		if _, dup := tracks[stored.ID]; dup {
			return ErrBadSnapshot
		}
		tracks[stored.ID] = &trackState{id: stored.ID, priority: stored.Priority, video: stored.Video}
		order = append(order, stored.ID)
	}
	for _, queued := range snap.Pending {
		track, ok := tracks[queued.TrackID]
		if !ok {
			return ErrBadSnapshot
		}
		track.pending = append(track.pending, queued)
	}
	for _, released := range snap.Released {
		if _, ok := tracks[released.TrackID]; !ok {
			return ErrBadSnapshot
		}
	}

	m.tracks = tracks
	m.trackOrder = order
	m.released = append([]MuxedPacket(nil), snap.Released...)
	m.segments = append([]SegmentInfo(nil), snap.Segments...)
	m.highestSeen = snap.HighestSeen
	m.watermark = snap.Watermark
	m.arrivalSeq = snap.ArrivalSeq
	m.finalized = snap.Finalized
	return nil
}

func (s muxerSnapshot) validate() error {
	if s.Version != 1 || s.Watermark < -1 || s.ArrivalSeq < 0 {
		return ErrBadSnapshot
	}
	if s.ReleasedCount != len(s.Released) {
		return ErrBadSnapshot
	}
	seenArrival := make(map[int64]struct{}, len(s.Pending)+len(s.Released))
	for _, queued := range s.Pending {
		if queued.Arrival < 0 || queued.Arrival >= s.ArrivalSeq {
			return ErrBadSnapshot
		}
		if _, dup := seenArrival[queued.Arrival]; dup {
			return ErrBadSnapshot
		}
		seenArrival[queued.Arrival] = struct{}{}
	}
	for _, released := range s.Released {
		if released.Arrival < 0 || released.Arrival >= s.ArrivalSeq {
			return ErrBadSnapshot
		}
		if _, dup := seenArrival[released.Arrival]; dup {
			return ErrBadSnapshot
		}
		seenArrival[released.Arrival] = struct{}{}
	}
	for index, segment := range s.Segments {
		if segment.Index != index || segment.PacketCount < 0 || segment.Bytes < 0 {
			return ErrBadSnapshot
		}
		if segment.StartTimestamp > segment.EndTimestamp {
			return ErrBadSnapshot
		}
		if !segment.Closed && index != len(s.Segments)-1 {
			return ErrBadSnapshot
		}
	}
	return nil
}

// releaseLocked drains the pending buffers. When flush is false only packets
// strictly below the lateness bound are released; when true every pending
// packet is released, using the exact same ordering rules.
func (m *TrackInterleaveMuxer) releaseLocked(flush bool) []MuxedPacket {
	ordered := m.orderedPendingLocked()
	if len(ordered) == 0 {
		return nil
	}
	bound := m.highestSeen - m.cfg.MaxLateness
	leaving := make(map[int64]struct{}, len(ordered))
	released := make([]MuxedPacket, 0, len(ordered))
	for _, queued := range ordered {
		if !flush && queued.Timestamp >= bound {
			break
		}
		leaving[queued.Arrival] = struct{}{}
		released = append(released, m.assignSegmentLocked(queued))
		m.watermark = queued.Timestamp
	}
	if len(leaving) == 0 {
		return nil
	}
	for _, track := range m.tracks {
		kept := track.pending[:0]
		for _, queued := range track.pending {
			if _, ok := leaving[queued.Arrival]; !ok {
				kept = append(kept, queued)
			}
		}
		track.pending = kept
	}
	m.released = append(m.released, released...)
	return released
}

func (m *TrackInterleaveMuxer) orderedPendingLocked() []queuedPacket {
	total := 0
	for _, track := range m.tracks {
		total += len(track.pending)
	}
	ordered := make([]queuedPacket, 0, total)
	for _, id := range m.trackOrder {
		ordered = append(ordered, m.tracks[id].pending...)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Timestamp != ordered[j].Timestamp {
			return ordered[i].Timestamp < ordered[j].Timestamp
		}
		left := m.tracks[ordered[i].TrackID].priority
		right := m.tracks[ordered[j].TrackID].priority
		if left != right {
			return left < right
		}
		return ordered[i].Arrival < ordered[j].Arrival
	})
	return ordered
}

func (m *TrackInterleaveMuxer) assignSegmentLocked(queued queuedPacket) MuxedPacket {
	if len(m.segments) == 0 {
		m.segments = append(m.segments, SegmentInfo{
			Index:          0,
			StartTimestamp: queued.Timestamp,
			EndTimestamp:   queued.Timestamp,
			PacketCount:    1,
			Bytes:          queued.PayloadSize,
		})
	} else {
		current := &m.segments[len(m.segments)-1]
		track := m.tracks[queued.TrackID]
		if track.video && queued.Keyframe && queued.Timestamp-current.StartTimestamp >= m.cfg.SegmentTicks {
			current.Closed = true
			m.segments = append(m.segments, SegmentInfo{
				Index:          current.Index + 1,
				StartTimestamp: queued.Timestamp,
				EndTimestamp:   queued.Timestamp,
				PacketCount:    1,
				Bytes:          queued.PayloadSize,
			})
		} else {
			current.PacketCount++
			current.Bytes += queued.PayloadSize
			current.EndTimestamp = queued.Timestamp
		}
	}
	segment := m.segments[len(m.segments)-1]
	return MuxedPacket{
		TrackID:     queued.TrackID,
		Timestamp:   queued.Timestamp,
		Keyframe:    queued.Keyframe,
		PayloadSize: queued.PayloadSize,
		Segment:     segment.Index,
		Arrival:     queued.Arrival,
	}
}
