package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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
	mu           sync.Mutex
	cfg          AbrConfig
	cfgErr       error
	current      int
	lastSegment  int64
	lastDecision SwitchDecision
	hasDecision  bool
	history      []SwitchRecord
	pinned       int
	hasPin       bool
}

// NewRenditionLadderArbiter builds an arbiter positioned at the configured
// start rendition.
func NewRenditionLadderArbiter(cfg AbrConfig) *RenditionLadderArbiter {
	cloned := cloneConfig(cfg)
	return &RenditionLadderArbiter{
		cfg:         cloned,
		cfgErr:      validateConfig(cloned),
		current:     cloned.StartIndex,
		pinned:      -1,
		lastSegment: -1,
	}
}

// Config returns the ladder configuration.
func (a *RenditionLadderArbiter) Config() AbrConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneConfig(a.cfg)
}

// Decide chooses the rendition for one segment boundary.
func (a *RenditionLadderArbiter) Decide(segment int64, estimateKbps int, bufferSegments int) (SwitchDecision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cfgErr != nil {
		return SwitchDecision{}, a.cfgErr
	}
	if segment < 0 || estimateKbps <= 0 || bufferSegments < 0 {
		return SwitchDecision{}, ErrInvalidRequest
	}
	if a.hasDecision && segment <= a.lastSegment {
		if segment == a.lastSegment {
			return a.lastDecision, nil
		}
		return SwitchDecision{}, ErrSegmentOrder
	}

	from := a.current
	available := estimateKbps * a.cfg.SafetyPercent / 100

	// Target: highest rung whose bitrate fits the available bandwidth,
	// falling back to the lowest rung when none fits.
	target := 0
	for i, r := range a.cfg.Renditions {
		if r.BitrateKbps <= available {
			target = i
		} else {
			break
		}
	}

	desired := from
	reason := ReasonSteady

	switch {
	// Emergency buffer overrides every other consideration, including a pin.
	case bufferSegments <= a.cfg.PanicBufferSegments:
		desired = 0
		if from != 0 {
			reason = ReasonPanic
		}

	// A pin below the current rung forces a direct step down to the cap.
	case a.hasPin && a.pinned < from:
		desired, reason = a.pinned, ReasonDown

	case target > from:
		// Climb at most one rung per segment, behind the buffer floor and
		// the upward safety margin.
		candidate := from + 1
		if a.hasPin && candidate > a.pinned {
			candidate = a.pinned
		}
		if candidate > from &&
			bufferSegments >= a.cfg.MinBufferSegments &&
			a.cfg.Renditions[candidate].BitrateKbps+a.cfg.UpMarginKbps <= available {
			desired, reason = candidate, ReasonUp
		}

	case target < from:
		// Drop straight to the target, unless the shortfall stays within the
		// downward hysteresis margin.
		if a.cfg.Renditions[from].BitrateKbps-available > a.cfg.DownMarginKbps {
			desired, reason = target, ReasonDown
		}
	}

	// The sliding window caps how many switches may be accepted.
	if desired != from && a.cfg.MaxSwitchesPerWindow > 0 &&
		a.windowSwitchesLocked(segment) >= a.cfg.MaxSwitchesPerWindow {
		desired, reason = from, ReasonBudget
	}

	decision := SwitchDecision{
		Segment:        segment,
		FromIndex:      from,
		ToIndex:        desired,
		Changed:        desired != from,
		Reason:         reason,
		EstimateKbps:   estimateKbps,
		BufferSegments: bufferSegments,
	}

	if desired != from {
		a.history = append(a.history, SwitchRecord{
			Segment:   segment,
			FromIndex: from,
			ToIndex:   desired,
			Reason:    reason,
		})
		a.current = desired
	}

	a.lastSegment = segment
	a.lastDecision = decision
	a.hasDecision = true
	return decision, nil
}

// Current returns the present ladder state.
func (a *RenditionLadderArbiter) Current() AbrState {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := AbrState{
		Segment:        a.lastSegment,
		CurrentIndex:   a.current,
		SwitchCount:    len(a.history),
		WindowSwitches: a.windowSwitchesLocked(a.lastSegment),
		HasDecision:    a.hasDecision,
	}
	if a.cfgErr == nil && a.current >= 0 && a.current < len(a.cfg.Renditions) {
		state.CurrentName = a.cfg.Renditions[a.current].Name
	}
	return state
}

// Pin caps every later selection at the given rendition index.
func (a *RenditionLadderArbiter) Pin(index int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if index < 0 || index >= len(a.cfg.Renditions) {
		return ErrPinRange
	}
	a.pinned = index
	a.hasPin = true
	return nil
}

// Unpin removes the rendition cap.
func (a *RenditionLadderArbiter) Unpin() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasPin {
		return ErrNotPinned
	}
	a.hasPin = false
	a.pinned = -1
	return nil
}

// PinnedIndex reports the active cap.
func (a *RenditionLadderArbiter) PinnedIndex() (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasPin {
		return 0, false
	}
	return a.pinned, true
}

// Reset returns the arbiter to a clean state at the given rendition.
func (a *RenditionLadderArbiter) Reset(startIndex int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if startIndex < 0 || startIndex >= len(a.cfg.Renditions) {
		return ErrPinRange
	}
	a.current = startIndex
	a.lastSegment = -1
	a.lastDecision = SwitchDecision{}
	a.hasDecision = false
	a.history = nil
	a.hasPin = false
	a.pinned = -1
	return nil
}

// SwitchHistory returns the accepted switches in order.
func (a *RenditionLadderArbiter) SwitchHistory() []SwitchRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.history) == 0 {
		return nil
	}
	out := make([]SwitchRecord, len(a.history))
	copy(out, a.history)
	return out
}

// RenditionCount returns the number of rungs in the ladder.
func (a *RenditionLadderArbiter) RenditionCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.cfg.Renditions)
}

// arbiterSnapshot is the serialized runtime state of the arbiter.
type arbiterSnapshot struct {
	Current      int            `json:"current"`
	LastSegment  int64          `json:"last_segment"`
	LastDecision SwitchDecision `json:"last_decision"`
	HasDecision  bool           `json:"has_decision"`
	History      []SwitchRecord `json:"history"`
	Pinned       int            `json:"pinned"`
	HasPin       bool           `json:"has_pin"`
}

// Snapshot exports the runtime state of the arbiter.
func (a *RenditionLadderArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := arbiterSnapshot{
		Current:      a.current,
		LastSegment:  a.lastSegment,
		LastDecision: a.lastDecision,
		HasDecision:  a.hasDecision,
		History:      a.history,
		Pinned:       a.pinned,
		HasPin:       a.hasPin,
	}
	return json.Marshal(snap)
}

// Restore replaces the runtime state from a snapshot.
func (a *RenditionLadderArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snap arbiterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	count := len(a.cfg.Renditions)
	if snap.Current < 0 || snap.Current >= count ||
		(snap.HasPin && (snap.Pinned < 0 || snap.Pinned >= count)) ||
		(snap.HasDecision && (snap.LastSegment < 0 ||
			snap.LastDecision.Segment != snap.LastSegment ||
			snap.LastDecision.FromIndex < 0 || snap.LastDecision.FromIndex >= count ||
			snap.LastDecision.ToIndex < 0 || snap.LastDecision.ToIndex >= count)) {
		return ErrBadSnapshot
	}

	a.current = snap.Current
	a.lastSegment = snap.LastSegment
	a.lastDecision = snap.LastDecision
	a.hasDecision = snap.HasDecision
	if len(snap.History) > 0 {
		a.history = make([]SwitchRecord, len(snap.History))
		copy(a.history, snap.History)
	} else {
		a.history = nil
	}
	a.pinned = snap.Pinned
	a.hasPin = snap.HasPin
	return nil
}

// windowSwitchesLocked counts accepted switches in the window that contains
// the given segment. The caller must hold a.mu.
func (a *RenditionLadderArbiter) windowSwitchesLocked(segment int64) int {
	if a.cfg.WindowSegments <= 0 || len(a.history) == 0 {
		return 0
	}
	low := segment - a.cfg.WindowSegments + 1
	count := 0
	for _, rec := range a.history {
		if rec.Segment >= low && rec.Segment <= segment {
			count++
		}
	}
	return count
}

func cloneConfig(cfg AbrConfig) AbrConfig {
	cloned := cfg
	if cfg.Renditions != nil {
		cloned.Renditions = append([]Rendition(nil), cfg.Renditions...)
	}
	return cloned
}

func validateConfig(cfg AbrConfig) error {
	if len(cfg.Renditions) < 2 {
		return ErrInvalidConfig
	}
	names := make(map[string]struct{}, len(cfg.Renditions))
	prev := -1
	for _, r := range cfg.Renditions {
		if r.Name == "" {
			return ErrInvalidConfig
		}
		if _, ok := names[r.Name]; ok {
			return ErrInvalidConfig
		}
		names[r.Name] = struct{}{}
		if r.BitrateKbps <= prev {
			return ErrInvalidConfig
		}
		prev = r.BitrateKbps
	}
	if cfg.SafetyPercent < 1 || cfg.SafetyPercent > 100 {
		return ErrInvalidConfig
	}
	if cfg.UpMarginKbps < 0 || cfg.DownMarginKbps < 0 || cfg.MinBufferSegments < 0 {
		return ErrInvalidConfig
	}
	if cfg.PanicBufferSegments < 0 ||
		cfg.PanicBufferSegments > cfg.MinBufferSegments {
		return ErrInvalidConfig
	}
	if cfg.WindowSegments < 1 {
		return ErrInvalidConfig
	}
	if cfg.StartIndex < 0 || cfg.StartIndex >= len(cfg.Renditions) {
		return ErrInvalidConfig
	}
	return nil
}
