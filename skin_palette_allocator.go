package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the palette allocator.
var (
	ErrFrameOrder     = errors.New("frame number is not the next one")
	ErrFrameActive    = errors.New("frame already active")
	ErrFrameNotActive = errors.New("frame not active")
	ErrInvalidDraw    = errors.New("invalid draw request")
	ErrDrawExists     = errors.New("draw id already allocated")
	ErrDrawTooLarge   = errors.New("draw exceeds per-draw bone limit")
	ErrPaletteFull    = errors.New("palette slots exhausted")
	ErrWriteBudget    = errors.New("bone upload budget exhausted")
	ErrBadSnapshot    = errors.New("malformed palette snapshot")
)

// PaletteConfig carries the per-frame limits.
type PaletteConfig struct {
	SlotCount         int
	MaxWritesPerFrame int
	MaxBonesPerDraw   int
}

// DrawRequest asks for a contiguous bone block for one skinned draw.
type DrawRequest struct {
	DrawID string
	Bones  []string
}

// PaletteAllocation is the contiguous block granted to one draw.
type PaletteAllocation struct {
	DrawID string
	Base   int
	Count  int
	Shared bool
	Writes int
}

// FrameStats is the closed summary of one frame.
type FrameStats struct {
	Frame       int
	UsedSlots   int
	Writes      int
	Allocations int
	Shared      int
}

// SkinPaletteAllocator owns the per-frame bone slots and upload budget.
type SkinPaletteAllocator struct {
	cfg PaletteConfig
	mu  sync.Mutex
}

// NewSkinPaletteAllocator builds an allocator with the given limits.
func NewSkinPaletteAllocator(cfg PaletteConfig) *SkinPaletteAllocator {
	return &SkinPaletteAllocator{cfg: cfg}
}

// Config returns the limits the allocator was built with.
func (a *SkinPaletteAllocator) Config() PaletteConfig {
	return a.cfg
}

// BeginFrame opens one frame; frame numbers start at one and increase by one.
func (a *SkinPaletteAllocator) BeginFrame(frame int) error {
	return errNotImplemented
}

// Allocate grants a contiguous bone block or shares an identical one.
func (a *SkinPaletteAllocator) Allocate(req DrawRequest) (PaletteAllocation, error) {
	return PaletteAllocation{}, errNotImplemented
}

// EndFrame closes the active frame and returns its summary.
func (a *SkinPaletteAllocator) EndFrame() (FrameStats, error) {
	return FrameStats{}, errNotImplemented
}

// FrameNumber returns the active frame or the last closed frame.
func (a *SkinPaletteAllocator) FrameNumber() int {
	return 0
}

// UsedSlots returns how many palette slots the active frame has consumed.
func (a *SkinPaletteAllocator) UsedSlots() int {
	return 0
}

// Writes returns how many bone uploads the active frame has counted.
func (a *SkinPaletteAllocator) Writes() int {
	return 0
}

// Allocation returns the block granted to one draw in the active frame.
func (a *SkinPaletteAllocator) Allocation(drawID string) (PaletteAllocation, bool) {
	return PaletteAllocation{}, false
}

// Snapshot exports the active frame, allocations and upload counters.
func (a *SkinPaletteAllocator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the frame state from a snapshot.
func (a *SkinPaletteAllocator) Restore(data []byte) error {
	return errNotImplemented
}
