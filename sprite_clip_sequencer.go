package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Sentinel errors reported by the sprite clip sequencer.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrClipNotFound   = errors.New("clip not found")
	ErrClipExists     = errors.New("clip already registered")
	ErrClipLimit      = errors.New("clip limit reached")
	ErrEntityNotFound = errors.New("entity not found")
	ErrEntityLimit    = errors.New("entity limit reached")
	ErrTickBudget     = errors.New("tick budget exceeded")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// Loop modes supported by one clip.
const (
	LoopOnce     = "once"
	LoopLoop     = "loop"
	LoopPingPong = "pingpong"
)

// Playback status values.
const (
	StatusPlaying  = "playing"
	StatusFinished = "finished"
)

const (
	snapshotMagic   = "gsb-batch58-go-game-render-01-sprite-sequencer"
	snapshotVersion = 1
)

// SpriteConfig carries the entity, clip and per-advance limits.
type SpriteConfig struct {
	MaxEntities        int
	MaxClips           int
	MaxTicksPerAdvance int
}

// SpriteClip defines one registered animation clip.
type SpriteClip struct {
	Name       string
	Frames     []int
	FrameTicks int
	LoopMode   string
	Events     map[int]string
}

// PlaybackState is the per-entity playback cursor.
type PlaybackState struct {
	EntityID     string
	ClipName     string
	Frame        int
	FrameIndex   int
	TicksInFrame int
	Direction    int
	LoopCount    int
	TotalTicks   int64
	Finished     bool
	PendingClip  string
	Status       string
}

// AdvanceResult is the outcome of one Advance call.
type AdvanceResult struct {
	State  PlaybackState
	Events []string
	Wraps  int
}

// snapshotEnvelope is the versioned JSON payload produced by Snapshot.
type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Config   SpriteConfig    `json:"config"`
	Clips    []SpriteClip    `json:"clips"`
	Entities []PlaybackState `json:"entities"`
}

// SpriteClipSequencer owns clip definitions and per-entity playback cursors.
// Every public operation is serialized by mu; all frame progression is driven
// by explicit tick counts and never by the system clock.
type SpriteClipSequencer struct {
	cfg      SpriteConfig
	mu       sync.Mutex
	clips    map[string]*SpriteClip
	entities map[string]*PlaybackState
}

// NewSpriteClipSequencer builds an empty sequencer with the given limits.
func NewSpriteClipSequencer(cfg SpriteConfig) *SpriteClipSequencer {
	return &SpriteClipSequencer{
		cfg:      cfg,
		clips:    make(map[string]*SpriteClip),
		entities: make(map[string]*PlaybackState),
	}
}

// Config returns the limits the sequencer was built with.
func (s *SpriteClipSequencer) Config() SpriteConfig {
	return s.cfg
}

// validateSpriteClip enforces the registration invariants of a clip.
func validateSpriteClip(def SpriteClip) error {
	if def.Name == "" {
		return fmt.Errorf("%w: clip name must not be empty", ErrInvalidRequest)
	}
	if len(def.Frames) == 0 {
		return fmt.Errorf("%w: clip %q must declare at least one frame", ErrInvalidRequest, def.Name)
	}
	if def.FrameTicks < 1 {
		return fmt.Errorf("%w: clip %q FrameTicks must be at least 1", ErrInvalidRequest, def.Name)
	}
	switch def.LoopMode {
	case LoopOnce, LoopLoop, LoopPingPong:
	default:
		return fmt.Errorf("%w: clip %q has unsupported loop mode %q", ErrInvalidRequest, def.Name, def.LoopMode)
	}
	return nil
}

// cloneSpriteClip returns an independent copy so later mutation of the caller's
// slices/maps cannot affect the registered definition.
func cloneSpriteClip(def SpriteClip) SpriteClip {
	clone := def
	clone.Frames = make([]int, len(def.Frames))
	copy(clone.Frames, def.Frames)
	if def.Events != nil {
		clone.Events = make(map[int]string, len(def.Events))
		for frameIndex, eventName := range def.Events {
			clone.Events[frameIndex] = eventName
		}
	}
	return clone
}

// RegisterClip adds one clip definition.
func (s *SpriteClipSequencer) RegisterClip(def SpriteClip) error {
	if err := validateSpriteClip(def); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.clips[def.Name]; exists {
		return fmt.Errorf("%w: %q", ErrClipExists, def.Name)
	}
	if len(s.clips) >= s.cfg.MaxClips {
		return fmt.Errorf("%w: configured maximum is %d", ErrClipLimit, s.cfg.MaxClips)
	}
	clip := cloneSpriteClip(def)
	s.clips[clip.Name] = &clip
	return nil
}

// ClipCount returns the number of registered clips.
func (s *SpriteClipSequencer) ClipCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clips)
}

// resetPlaybackCursor restarts an entity cursor on clip's first frame and
// clears every playback counter.
func resetPlaybackCursor(state *PlaybackState, clip *SpriteClip, entityID string) {
	state.EntityID = entityID
	state.ClipName = clip.Name
	state.FrameIndex = 0
	state.Frame = clip.Frames[0]
	state.TicksInFrame = 0
	state.Direction = 1
	state.LoopCount = 0
	state.TotalTicks = 0
	state.Finished = false
	state.PendingClip = ""
	state.Status = StatusPlaying
}

// switchPlaybackClip moves an existing entity onto a newly effective queued
// clip. Entity identity and accumulated TotalTicks are preserved.
func switchPlaybackClip(state *PlaybackState, clip *SpriteClip) {
	state.ClipName = clip.Name
	state.FrameIndex = 0
	state.Frame = clip.Frames[0]
	state.TicksInFrame = 0
	state.Direction = 1
	state.LoopCount = 0
	state.Finished = false
	state.PendingClip = ""
	state.Status = StatusPlaying
}

// Play starts or restarts one entity on the given clip. An existing entity is
// reset from frame 0 and any queued switch is discarded.
func (s *SpriteClipSequencer) Play(entityID string, clipName string) (PlaybackState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clip, ok := s.clips[clipName]
	if !ok {
		return PlaybackState{}, fmt.Errorf("%w: %q", ErrClipNotFound, clipName)
	}
	if state, exists := s.entities[entityID]; exists {
		resetPlaybackCursor(state, clip, entityID)
		return *state, nil
	}
	if len(s.entities) >= s.cfg.MaxEntities {
		return PlaybackState{}, fmt.Errorf("%w: configured maximum is %d", ErrEntityLimit, s.cfg.MaxEntities)
	}
	state := &PlaybackState{}
	resetPlaybackCursor(state, clip, entityID)
	s.entities[entityID] = state
	return *state, nil
}

// QueueClip records the single pending clip switch. A later request replaces
// the previous one; the current clip and frame position stay untouched until
// the next frame boundary during Advance.
func (s *SpriteClipSequencer) QueueClip(entityID string, clipName string) (PlaybackState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.entities[entityID]
	if !ok {
		return PlaybackState{}, fmt.Errorf("%w: %q", ErrEntityNotFound, entityID)
	}
	if _, ok := s.clips[clipName]; !ok {
		return PlaybackState{}, fmt.Errorf("%w: %q", ErrClipNotFound, clipName)
	}
	state.PendingClip = clipName
	return *state, nil
}

// CancelQueuedClip removes any pending clip switch and reports whether one
// existed.
func (s *SpriteClipSequencer) CancelQueuedClip(entityID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.entities[entityID]
	if !ok || state.PendingClip == "" {
		return false
	}
	state.PendingClip = ""
	return true
}

// frameEventName returns the event declared for frameIndex, or "".
func frameEventName(clip *SpriteClip, frameIndex int) string {
	if clip.Events == nil {
		return ""
	}
	return clip.Events[frameIndex]
}

// advanceFrameBoundary resolves one completed frame duration: it moves the
// cursor to the next frame according to the loop mode, records wrap/reversal
// counters and returns the event name of the frame the cursor lands on.
func advanceFrameBoundary(state *PlaybackState, clip *SpriteClip, wrapCount *int) string {
	frameCount := len(clip.Frames)
	switch clip.LoopMode {
	case LoopOnce:
		if state.FrameIndex >= frameCount-1 {
			// The last frame has spent its full duration: the clip ends and
			// the cursor remains on the last frame.
			state.Finished = true
			state.Status = StatusFinished
			return frameEventName(clip, state.FrameIndex)
		}
		state.FrameIndex++
		state.Frame = clip.Frames[state.FrameIndex]
		return frameEventName(clip, state.FrameIndex)

	case LoopLoop:
		state.FrameIndex++
		if state.FrameIndex >= frameCount {
			state.FrameIndex = 0
			state.LoopCount++
			*wrapCount++
		}
		state.Frame = clip.Frames[state.FrameIndex]
		return frameEventName(clip, state.FrameIndex)

	case LoopPingPong:
		next := state.FrameIndex + state.Direction
		if next < 0 || next >= frameCount {
			// The endpoint frame's own duration is complete: reverse and step
			// back in the same boundary so the endpoint is held for exactly
			// one frame duration instead of two.
			state.Direction = -state.Direction
			state.LoopCount++
			*wrapCount++
			if frameCount == 1 {
				next = 0
			} else {
				next = state.FrameIndex + state.Direction
			}
		}
		state.FrameIndex = next
		state.Frame = clip.Frames[next]
		return frameEventName(clip, next)

	default:
		// Registration rejects unknown loop modes, so this is unreachable.
		state.Finished = true
		state.Status = StatusFinished
		return ""
	}
}

// Advance moves one entity by an explicit number of ticks. Ticks are consumed
// one by one in deterministic frame order. Within one call only the event of
// the final frame the cursor stops on is retained; frames crossed in between
// never emit events. A queued switch is applied exactly at a frame boundary
// and does not itself trigger a frame event.
func (s *SpriteClipSequencer) Advance(entityID string, ticks int) (AdvanceResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, ok := s.entities[entityID]
	if !ok {
		return AdvanceResult{}, fmt.Errorf("%w: %q", ErrEntityNotFound, entityID)
	}
	if ticks <= 0 {
		return AdvanceResult{}, fmt.Errorf("%w: ticks must be in [1,%d], got %d", ErrInvalidRequest, s.cfg.MaxTicksPerAdvance, ticks)
	}
	if ticks > s.cfg.MaxTicksPerAdvance {
		return AdvanceResult{}, fmt.Errorf("%w: ticks %d exceed per-advance maximum %d", ErrTickBudget, ticks, s.cfg.MaxTicksPerAdvance)
	}

	result := AdvanceResult{Events: []string{}}
	if state.Finished {
		// A finished once clip is frozen: no frame change, no events and no
		// further total-tick accumulation.
		result.State = *state
		return result, nil
	}

	clip := s.clips[state.ClipName]
	finalEvent := ""
	wrapCount := 0

	for consumed := 0; consumed < ticks; consumed++ {
		if state.Finished {
			break
		}
		state.TotalTicks++
		state.TicksInFrame++
		if state.TicksInFrame < clip.FrameTicks {
			// The current frame is still within its declared duration.
			continue
		}
		state.TicksInFrame = 0

		if state.PendingClip != "" {
			pendingName := state.PendingClip
			nextClip := s.clips[pendingName]
			if nextClip == nil {
				// Defensive: pending names are always validated on Queue and
				// Restore, so a missing definition cannot occur in practice.
				state.PendingClip = ""
			} else {
				switchPlaybackClip(state, nextClip)
				clip = nextClip
				// The boundary carries the switch; it never emits the old
				// frame's landing event nor the new clip's frame-0 event.
				finalEvent = ""
				continue
			}
		}

		// Each boundary replaces the candidate event: after the loop the
		// candidate is exactly the event of the final stopped frame.
		finalEvent = advanceFrameBoundary(state, clip, &wrapCount)
	}

	if finalEvent != "" {
		result.Events = []string{finalEvent}
	}
	result.Wraps = wrapCount
	result.State = *state
	return result, nil
}

// State returns a copy of one entity playback state.
func (s *SpriteClipSequencer) State(entityID string) (PlaybackState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.entities[entityID]
	if !ok {
		return PlaybackState{}, false
	}
	return *state, true
}

// Stop removes one entity record together with any queued switch.
func (s *SpriteClipSequencer) Stop(entityID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entities[entityID]; !ok {
		return fmt.Errorf("%w: %q", ErrEntityNotFound, entityID)
	}
	delete(s.entities, entityID)
	return nil
}

// ActiveCount returns the number of entities that are not finished.
func (s *SpriteClipSequencer) ActiveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	active := 0
	for _, state := range s.entities {
		if !state.Finished {
			active++
		}
	}
	return active
}

// EntityCount returns the number of tracked entities, finished ones included.
func (s *SpriteClipSequencer) EntityCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entities)
}

// Snapshot exports clip definitions and every entity playback cursor, including
// in-frame count, direction, loop count, total ticks and pending switch.
func (s *SpriteClipSequencer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  s.cfg,
	}

	clipNames := make([]string, 0, len(s.clips))
	for name := range s.clips {
		clipNames = append(clipNames, name)
	}
	sort.Strings(clipNames)
	for _, name := range clipNames {
		snapshot.Clips = append(snapshot.Clips, *s.clips[name])
	}

	entityIDs := make([]string, 0, len(s.entities))
	for entityID := range s.entities {
		entityIDs = append(entityIDs, entityID)
	}
	sort.Strings(entityIDs)
	for _, entityID := range entityIDs {
		snapshot.Entities = append(snapshot.Entities, *s.entities[entityID])
	}

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode sprite snapshot: %w", err)
	}
	return payload, nil
}

// Restore replaces all clip definitions and entity cursors from a snapshot.
// Any malformed or inconsistent payload returns ErrBadSnapshot and leaves the
// current sequencer state untouched. The construction-time Config is kept.
func (s *SpriteClipSequencer) Restore(data []byte) error {
	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unrecognized snapshot header", ErrBadSnapshot)
	}

	clips := make(map[string]*SpriteClip, len(snapshot.Clips))
	for i := range snapshot.Clips {
		def := snapshot.Clips[i]
		if err := validateSpriteClip(def); err != nil {
			return fmt.Errorf("%w: invalid clip %q: %v", ErrBadSnapshot, def.Name, err)
		}
		if _, duplicate := clips[def.Name]; duplicate {
			return fmt.Errorf("%w: duplicate clip %q", ErrBadSnapshot, def.Name)
		}
		clip := cloneSpriteClip(def)
		clips[clip.Name] = &clip
	}

	entities := make(map[string]*PlaybackState, len(snapshot.Entities))
	for i := range snapshot.Entities {
		state := snapshot.Entities[i]
		if state.EntityID == "" {
			return fmt.Errorf("%w: entity with empty id", ErrBadSnapshot)
		}
		clip, ok := clips[state.ClipName]
		if !ok {
			return fmt.Errorf("%w: entity %q references missing clip %q", ErrBadSnapshot, state.EntityID, state.ClipName)
		}
		if state.FrameIndex < 0 || state.FrameIndex >= len(clip.Frames) {
			return fmt.Errorf("%w: entity %q frame index %d out of range", ErrBadSnapshot, state.EntityID, state.FrameIndex)
		}
		if state.TicksInFrame < 0 || state.TicksInFrame > clip.FrameTicks {
			return fmt.Errorf("%w: entity %q ticks-in-frame %d out of range", ErrBadSnapshot, state.EntityID, state.TicksInFrame)
		}
		if state.Direction != 1 && state.Direction != -1 {
			return fmt.Errorf("%w: entity %q has invalid direction %d", ErrBadSnapshot, state.EntityID, state.Direction)
		}
		if state.PendingClip != "" {
			if _, ok := clips[state.PendingClip]; !ok {
				return fmt.Errorf("%w: entity %q pending clip %q is missing", ErrBadSnapshot, state.EntityID, state.PendingClip)
			}
		}
		if _, duplicate := entities[state.EntityID]; duplicate {
			return fmt.Errorf("%w: duplicate entity %q", ErrBadSnapshot, state.EntityID)
		}

		// Re-derive the displayed frame value and status from the validated
		// cursor so a hand-edited payload cannot drift.
		state.Frame = clip.Frames[state.FrameIndex]
		if state.Finished {
			state.Status = StatusFinished
		} else {
			state.Status = StatusPlaying
		}
		restored := state
		entities[state.EntityID] = &restored
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.clips = clips
	s.entities = entities
	return nil
}
