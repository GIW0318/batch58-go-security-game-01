package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the rendition ladder arbiter.
var (
	ErrInvalidConfig  = errors.New("invalid rendition ladder config")
	ErrInvalidRequest = errors.New("invalid ladder request")
	ErrSegmentOrder   = errors.New("segment order violation")
	ErrPinRange       = errors.New("pin index out of range")
	ErrNotPinned      = errors.New("no pinned rendition")
	ErrBadSnapshot    = errors.New("malformed ladder snapshot")
)

// Switch reasons recorded for every decision.
const (
	ReasonSteady = "steady"
	ReasonUp     = "up"
	ReasonDown   = "down"
	ReasonPanic  = "panic"
	ReasonBudget = "budget"
)

// Rendition is one selectable quality level.
type Rendition struct {
	Name        string
	BitrateKbps int
}

// AbrConfig carries the ladder, the safety factor, the hysteresis margins and
// the switching budget.
type AbrConfig struct {
	Renditions           []Rendition
	SafetyPercent        int
	UpMarginKbps         int
	DownMarginKbps       int
	MinBufferSegments    int
	PanicBufferSegments  int
	MaxSwitchesPerWindow int
	WindowSegments       int64
	StartIndex           int
}

// AbrState is the observable state of the arbiter.
type AbrState struct {
	Segment        int64
	CurrentIndex   int
	CurrentName    string
	SwitchCount    int
	WindowSwitches int
	HasDecision    bool
}

// SwitchRecord is one accepted switch.
type SwitchRecord struct {
	Segment   int64
	FromIndex int
	ToIndex   int
	Reason    string
}

// SwitchDecision is the conclusion for one segment boundary.
type SwitchDecision struct {
	Segment        int64
	FromIndex      int
	ToIndex        int
	Changed        bool
	Reason         string
	EstimateKbps   int
	BufferSegments int
}

// RenditionLadderArbiter chooses one rendition per media segment.
type RenditionLadderArbiter struct {
	cfg AbrConfig
}

// NewRenditionLadderArbiter builds an arbiter positioned at the configured
// start rendition.
func NewRenditionLadderArbiter(cfg AbrConfig) *RenditionLadderArbiter {
	return &RenditionLadderArbiter{cfg: cfg}
}

// Config returns the ladder configuration.
func (a *RenditionLadderArbiter) Config() AbrConfig {
	return AbrConfig{}
}

// Decide chooses the rendition for one segment boundary.
func (a *RenditionLadderArbiter) Decide(segment int64, estimateKbps int, bufferSegments int) (SwitchDecision, error) {
	return SwitchDecision{}, errNotImplemented
}

// Current returns the present ladder state.
func (a *RenditionLadderArbiter) Current() AbrState {
	return AbrState{}
}

// Pin caps every later selection at the given rendition index.
func (a *RenditionLadderArbiter) Pin(index int) error {
	return errNotImplemented
}

// Unpin removes the rendition cap.
func (a *RenditionLadderArbiter) Unpin() error {
	return errNotImplemented
}

// PinnedIndex reports the active cap.
func (a *RenditionLadderArbiter) PinnedIndex() (int, bool) {
	return 0, false
}

// Reset returns the arbiter to a clean state at the given rendition.
func (a *RenditionLadderArbiter) Reset(startIndex int) error {
	return errNotImplemented
}

// SwitchHistory returns the accepted switches in order.
func (a *RenditionLadderArbiter) SwitchHistory() []SwitchRecord {
	return nil
}

// RenditionCount returns the number of rungs in the ladder.
func (a *RenditionLadderArbiter) RenditionCount() int {
	return 0
}

// Snapshot exports the runtime state of the arbiter.
func (a *RenditionLadderArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the runtime state from a snapshot.
func (a *RenditionLadderArbiter) Restore(data []byte) error {
	return errNotImplemented
}
