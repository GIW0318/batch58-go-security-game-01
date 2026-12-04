package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Sentinel errors reported by the scheduler.
var (
	ErrInvalidView   = errors.New("invalid view")
	ErrViewExists    = errors.New("view already registered")
	ErrViewNotFound  = errors.New("view not found")
	ErrViewLimit     = errors.New("view limit reached")
	ErrFrameOrder    = errors.New("frame already passed")
	ErrInvalidReason = errors.New("invalid reset reason")
	ErrBadSnapshot   = errors.New("malformed scheduler snapshot")
)

// Reset reasons accepted by Invalidate.
const (
	ResetCameraCut     = "camera_cut"
	ResetHistoryReason = "history_reset"
)

// JitterOffset is one sub-pixel sample offset in view space.
type JitterOffset struct {
	X float64
	Y float64
}

// SchedulerConfig carries the sample budget and the deterministic offset table.
type SchedulerConfig struct {
	MaxAccumulatedSamples int
	MaxViews              int
	Jitter                []JitterOffset
}

// ViewStats is a read-only summary of one view.
type ViewStats struct {
	FramesRequested uint64
	Resets          int
	LastFrame       uint64
	Accumulated     int
	Generation      uint64
}

// SampleResult is the sample assigned to one frame of one view.
type SampleResult struct {
	ViewID      string
	Frame       uint64
	SampleIndex int
	JitterX     float64
	JitterY     float64
	Accumulated int
	Generation  uint64
}

// viewState is the mutable per-view accumulation state.
type viewState struct {
	width           int
	height          int
	generation      uint64
	accumulated     int
	sampleIndex     int
	lastFrame       uint64
	hasSample       bool
	lastSample      SampleResult
	framesRequested uint64
	resets          int
}

// TaaSampleScheduler owns per-view temporal accumulation state.
type TaaSampleScheduler struct {
	mu    sync.Mutex
	cfg   SchedulerConfig
	views map[string]*viewState
}

// NewTaaSampleScheduler builds an empty scheduler with the given limits.
func NewTaaSampleScheduler(cfg SchedulerConfig) *TaaSampleScheduler {
	jitter := make([]JitterOffset, len(cfg.Jitter))
	copy(jitter, cfg.Jitter)
	cfg.Jitter = jitter
	return &TaaSampleScheduler{cfg: cfg, views: make(map[string]*viewState)}
}

// Config returns the limits the scheduler was built with.
func (s *TaaSampleScheduler) Config() SchedulerConfig {
	return s.cfg
}

func validView(viewID string, width, height int) bool {
	return viewID != "" && width > 0 && height > 0
}

// RegisterView registers one view with its render resolution.
func (s *TaaSampleScheduler) RegisterView(viewID string, width, height int) error {
	if !validView(viewID, width, height) {
		return ErrInvalidView
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.views[viewID]; ok {
		return ErrViewExists
	}
	if s.cfg.MaxViews > 0 && len(s.views) >= s.cfg.MaxViews {
		return ErrViewLimit
	}
	s.views[viewID] = &viewState{width: width, height: height, generation: 1}
	return nil
}

// UnregisterView removes one view and reports whether it existed.
func (s *TaaSampleScheduler) UnregisterView(viewID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.views[viewID]; !ok {
		return false
	}
	delete(s.views, viewID)
	return true
}

// resetLocked clears the accumulated history of one view and bumps its generation.
func (s *TaaSampleScheduler) resetLocked(v *viewState) {
	v.generation++
	v.accumulated = 0
	v.sampleIndex = 0
	v.hasSample = false
	v.lastSample = SampleResult{}
	v.resets++
}

// ResizeView changes the resolution of a view and resets history on change.
func (s *TaaSampleScheduler) ResizeView(viewID string, width, height int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[viewID]
	if !ok {
		return ErrViewNotFound
	}
	if width <= 0 || height <= 0 {
		return ErrInvalidView
	}
	if width == v.width && height == v.height {
		return nil
	}
	v.width = width
	v.height = height
	s.resetLocked(v)
	return nil
}

// jitterFor returns the deterministic offset for a sample index, holding the
// last table entry once the table is exhausted.
func (s *TaaSampleScheduler) jitterFor(index int) JitterOffset {
	n := len(s.cfg.Jitter)
	if n == 0 {
		return JitterOffset{}
	}
	if index >= n {
		index = n - 1
	}
	return s.cfg.Jitter[index]
}

// RequestSample returns the deterministic sample for one frame of one view.
func (s *TaaSampleScheduler) RequestSample(viewID string, frame uint64) (SampleResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[viewID]
	if !ok {
		return SampleResult{}, ErrViewNotFound
	}
	if v.hasSample {
		if frame < v.lastFrame {
			return SampleResult{}, ErrFrameOrder
		}
		if frame == v.lastFrame {
			return v.lastSample, nil
		}
	}
	offset := s.jitterFor(v.sampleIndex)
	accumulated := v.accumulated + 1
	if s.cfg.MaxAccumulatedSamples > 0 && accumulated > s.cfg.MaxAccumulatedSamples {
		accumulated = s.cfg.MaxAccumulatedSamples
	}
	sample := SampleResult{
		ViewID:      viewID,
		Frame:       frame,
		SampleIndex: v.sampleIndex,
		JitterX:     offset.X,
		JitterY:     offset.Y,
		Accumulated: accumulated,
		Generation:  v.generation,
	}
	v.accumulated = accumulated
	v.sampleIndex++
	v.lastFrame = frame
	v.hasSample = true
	v.lastSample = sample
	v.framesRequested++
	return sample, nil
}

// Invalidate drops the accumulated history of one view.
func (s *TaaSampleScheduler) Invalidate(viewID string, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[viewID]
	if !ok {
		return ErrViewNotFound
	}
	if reason != ResetCameraCut && reason != ResetHistoryReason {
		return ErrInvalidReason
	}
	s.resetLocked(v)
	return nil
}

// HistoryDepth returns the number of accumulated samples of one view.
func (s *TaaSampleScheduler) HistoryDepth(viewID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.views[viewID]; ok {
		return v.accumulated
	}
	return 0
}

// Generation returns the history generation of one view.
func (s *TaaSampleScheduler) Generation(viewID string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.views[viewID]; ok {
		return v.generation
	}
	return 0
}

// ViewCount returns the number of registered views.
func (s *TaaSampleScheduler) ViewCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.views)
}

// Stats returns the summary of one registered view.
func (s *TaaSampleScheduler) Stats(viewID string) (ViewStats, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[viewID]
	if !ok {
		return ViewStats{}, false
	}
	return ViewStats{
		FramesRequested: v.framesRequested,
		Resets:          v.resets,
		LastFrame:       v.lastFrame,
		Accumulated:     v.accumulated,
		Generation:      v.generation,
	}, true
}

type snapshotView struct {
	ViewID          string       `json:"view_id"`
	Width           int          `json:"width"`
	Height          int          `json:"height"`
	Generation      uint64       `json:"generation"`
	Accumulated     int          `json:"accumulated"`
	SampleIndex     int          `json:"sample_index"`
	LastFrame       uint64       `json:"last_frame"`
	HasSample       bool         `json:"has_sample"`
	LastSample      SampleResult `json:"last_sample"`
	FramesRequested uint64       `json:"frames_requested"`
	Resets          int          `json:"resets"`
}

type snapshot struct {
	Version int            `json:"version"`
	Views   []snapshotView `json:"views"`
}

const snapshotVersion = 1

// Snapshot exports all view state and the generation counters.
func (s *TaaSampleScheduler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := snapshot{Version: snapshotVersion, Views: make([]snapshotView, 0, len(s.views))}
	for id, v := range s.views {
		snap.Views = append(snap.Views, snapshotView{
			ViewID:          id,
			Width:           v.width,
			Height:          v.height,
			Generation:      v.generation,
			Accumulated:     v.accumulated,
			SampleIndex:     v.sampleIndex,
			LastFrame:       v.lastFrame,
			HasSample:       v.hasSample,
			LastSample:      v.lastSample,
			FramesRequested: v.framesRequested,
			Resets:          v.resets,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole scheduler state from a snapshot.
func (s *TaaSampleScheduler) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if s.cfg.MaxViews > 0 && len(snap.Views) > s.cfg.MaxViews {
		return ErrBadSnapshot
	}
	views := make(map[string]*viewState, len(snap.Views))
	for _, sv := range snap.Views {
		if !validView(sv.ViewID, sv.Width, sv.Height) || sv.Generation == 0 {
			return ErrBadSnapshot
		}
		if _, dup := views[sv.ViewID]; dup {
			return ErrBadSnapshot
		}
		if sv.Accumulated < 0 || sv.SampleIndex < 0 {
			return ErrBadSnapshot
		}
		views[sv.ViewID] = &viewState{
			width:           sv.Width,
			height:          sv.Height,
			generation:      sv.Generation,
			accumulated:     sv.Accumulated,
			sampleIndex:     sv.SampleIndex,
			lastFrame:       sv.LastFrame,
			hasSample:       sv.HasSample,
			lastSample:      sv.LastSample,
			framesRequested: sv.FramesRequested,
			resets:          sv.Resets,
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views = views
	return nil
}
