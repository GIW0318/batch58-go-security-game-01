package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the translucent layer budget.
var (
	ErrBadConfig     = errors.New("invalid layer budget config")
	ErrFrameOpen     = errors.New("frame already open")
	ErrFrameOrder    = errors.New("frame id is not increasing")
	ErrNoOpenFrame   = errors.New("no open frame")
	ErrFrameMismatch = errors.New("fragment frame mismatch")
	ErrFrameAborted  = errors.New("frame is aborted")
	ErrFrameBudget   = errors.New("frame fragment budget exceeded")
	ErrOutOfBounds   = errors.New("fragment is out of bounds")
	ErrBadFragment   = errors.New("invalid fragment")
	ErrBadSnapshot   = errors.New("malformed layer budget snapshot")
)

// OitConfig carries the pixel grid and the two hard budgets.
type OitConfig struct {
	MaxLayersPerPixel    int
	MaxFragmentsPerFrame int
	Width                int
	Height               int
}

// Fragment is one translucent sample submitted for the open frame.
type Fragment struct {
	FrameID uint64
	Seq     uint64
	X       int
	Y       int
	Depth   float64
	Color   [4]float64
}

// PixelLayer is one retained translucent layer of a pixel.
type PixelLayer struct {
	Depth  float64
	Seq    uint64
	Color  [4]float64
	Merged bool
}

// PixelResult is the resolved layer stack of one pixel.
type PixelResult struct {
	X        int
	Y        int
	Layers   []PixelLayer
	Overflow int
}

// FrameStats reports the outcome of one sealed frame.
type FrameStats struct {
	FrameID        uint64
	Accepted       int
	Aborted        bool
	OverflowPixels int
}

// OitStats reports cumulative counters of the budget.
type OitStats struct {
	FramesSealed      int
	FramesAborted     int
	FragmentsAccepted int
	FragmentsMerged   int
}

// OitLayerBudget owns the per-pixel translucent layer stacks.
type OitLayerBudget struct {
	cfg OitConfig
	mu  sync.Mutex
}

// NewOitLayerBudget builds an empty budget with the given limits.
func NewOitLayerBudget(cfg OitConfig) *OitLayerBudget {
	return &OitLayerBudget{cfg: cfg}
}

// Config returns the limits the budget was built with.
func (b *OitLayerBudget) Config() OitConfig {
	return b.cfg
}

// BeginFrame opens a new staging frame.
func (b *OitLayerBudget) BeginFrame(frameID uint64) error {
	return errNotImplemented
}

// Submit stages one translucent fragment for the open frame.
func (b *OitLayerBudget) Submit(f Fragment) error {
	return errNotImplemented
}

// SealFrame commits the open frame and returns its statistics.
func (b *OitLayerBudget) SealFrame() (FrameStats, error) {
	return FrameStats{}, errNotImplemented
}

// AbortFrame drops the open frame and returns the number of staged fragments.
func (b *OitLayerBudget) AbortFrame() int {
	return 0
}

// Resolve returns the retained layer stack of one pixel.
func (b *OitLayerBudget) Resolve(x, y int) (PixelResult, bool) {
	return PixelResult{}, false
}

// PixelCount returns the number of pixels that hold at least one layer.
func (b *OitLayerBudget) PixelCount() int {
	return 0
}

// FrameOpen reports whether a frame is currently being staged.
func (b *OitLayerBudget) FrameOpen() bool {
	return false
}

// Stats returns cumulative counters.
func (b *OitLayerBudget) Stats() OitStats {
	return OitStats{}
}

// Snapshot exports the whole budget, including the open frame staging.
func (b *OitLayerBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole budget from a snapshot.
func (b *OitLayerBudget) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears every frame, pixel and counter while keeping the config.
func (b *OitLayerBudget) Reset() {
}
