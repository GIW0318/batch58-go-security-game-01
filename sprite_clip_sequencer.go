package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// SpriteClipSequencer owns clip definitions and per-entity playback cursors.
type SpriteClipSequencer struct {
	cfg SpriteConfig
	mu  sync.Mutex
}

// NewSpriteClipSequencer builds an empty sequencer with the given limits.
func NewSpriteClipSequencer(cfg SpriteConfig) *SpriteClipSequencer {
	return &SpriteClipSequencer{cfg: cfg}
}

// Config returns the limits the sequencer was built with.
func (s *SpriteClipSequencer) Config() SpriteConfig {
	return s.cfg
}

// RegisterClip adds one clip definition.
func (s *SpriteClipSequencer) RegisterClip(def SpriteClip) error {
	return errNotImplemented
}

// ClipCount returns the number of registered clips.
func (s *SpriteClipSequencer) ClipCount() int {
	return 0
}

// Play starts or restarts one entity on the given clip.
func (s *SpriteClipSequencer) Play(entityID string, clipName string) (PlaybackState, error) {
	return PlaybackState{}, errNotImplemented
}

// QueueClip asks for a clip switch at the next frame boundary.
func (s *SpriteClipSequencer) QueueClip(entityID string, clipName string) (PlaybackState, error) {
	return PlaybackState{}, errNotImplemented
}

// CancelQueuedClip removes any pending clip switch.
func (s *SpriteClipSequencer) CancelQueuedClip(entityID string) bool {
	return false
}

// Advance moves one entity by an explicit number of ticks.
func (s *SpriteClipSequencer) Advance(entityID string, ticks int) (AdvanceResult, error) {
	return AdvanceResult{}, errNotImplemented
}

// State returns a copy of one entity playback state.
func (s *SpriteClipSequencer) State(entityID string) (PlaybackState, bool) {
	return PlaybackState{}, false
}

// Stop removes one entity playback state.
func (s *SpriteClipSequencer) Stop(entityID string) error {
	return errNotImplemented
}

// ActiveCount returns the number of entities that are not finished.
func (s *SpriteClipSequencer) ActiveCount() int {
	return 0
}

// EntityCount returns the number of tracked entities, finished ones included.
func (s *SpriteClipSequencer) EntityCount() int {
	return 0
}

// Snapshot exports clips and playback cursors.
func (s *SpriteClipSequencer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *SpriteClipSequencer) Restore(data []byte) error {
	return errNotImplemented
}
