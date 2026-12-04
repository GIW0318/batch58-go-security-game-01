package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// TaaSampleScheduler owns per-view temporal accumulation state.
type TaaSampleScheduler struct {
	cfg SchedulerConfig
}

// NewTaaSampleScheduler builds an empty scheduler with the given limits.
func NewTaaSampleScheduler(cfg SchedulerConfig) *TaaSampleScheduler {
	return &TaaSampleScheduler{cfg: cfg}
}

// Config returns the limits the scheduler was built with.
func (s *TaaSampleScheduler) Config() SchedulerConfig {
	return s.cfg
}

// RegisterView registers one view with its render resolution.
func (s *TaaSampleScheduler) RegisterView(viewID string, width, height int) error {
	return errNotImplemented
}

// UnregisterView removes one view and reports whether it existed.
func (s *TaaSampleScheduler) UnregisterView(viewID string) bool {
	return false
}

// ResizeView changes the resolution of a view and resets history on change.
func (s *TaaSampleScheduler) ResizeView(viewID string, width, height int) error {
	return errNotImplemented
}

// RequestSample returns the deterministic sample for one frame of one view.
func (s *TaaSampleScheduler) RequestSample(viewID string, frame uint64) (SampleResult, error) {
	return SampleResult{}, errNotImplemented
}

// Invalidate drops the accumulated history of one view.
func (s *TaaSampleScheduler) Invalidate(viewID string, reason string) error {
	return errNotImplemented
}

// HistoryDepth returns the number of accumulated samples of one view.
func (s *TaaSampleScheduler) HistoryDepth(viewID string) int {
	return 0
}

// Generation returns the history generation of one view.
func (s *TaaSampleScheduler) Generation(viewID string) uint64 {
	return 0
}

// ViewCount returns the number of registered views.
func (s *TaaSampleScheduler) ViewCount() int {
	return 0
}

// Stats returns the summary of one registered view.
func (s *TaaSampleScheduler) Stats(viewID string) (ViewStats, bool) {
	return ViewStats{}, false
}

// Snapshot exports all view state and the generation counters.
func (s *TaaSampleScheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scheduler state from a snapshot.
func (s *TaaSampleScheduler) Restore(data []byte) error {
	return errNotImplemented
}
