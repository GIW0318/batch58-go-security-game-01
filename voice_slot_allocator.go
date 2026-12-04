package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported while allocating, releasing and promoting voices.
var (
	ErrInvalidConfig   = errors.New("invalid config")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrVoiceExists     = errors.New("voice already exists")
	ErrVoiceNotFound   = errors.New("voice not found")
	ErrVoiceNotPlaying = errors.New("voice is not playing")
	ErrVoiceQueueFull  = errors.New("virtual voice limit reached")
	ErrBadSnapshot     = errors.New("malformed mixer snapshot")
)

// VoiceConfig carries the slot, group, release and virtual queue limits.
type VoiceConfig struct {
	MaxVoices     int
	MaxPerGroup   int
	MaxVirtual    int
	ReleaseFrames int
}

// VoiceState is the lifecycle state of one mixer voice.
type VoiceState string

const (
	VoicePlaying   VoiceState = "playing"
	VoiceReleasing VoiceState = "releasing"
	VoiceVirtual   VoiceState = "virtual"
	VoiceStopped   VoiceState = "stopped"
)

// VoiceRequest asks for one voice to be started in a group.
type VoiceRequest struct {
	VoiceID  string
	Group    string
	Priority int
}

// Voice is one mixer voice and its slot assignment.
type Voice struct {
	VoiceID      string
	Group        string
	Priority     int
	State        VoiceState
	Slot         int
	StartFrame   int64
	PlayedFrames int64
	ReleaseLeft  int
	Sequence     int64
}

// AdvanceResult reports the voices freed and promoted by one frame advance.
type AdvanceResult struct {
	Frame    int64
	Freed    []string
	Promoted []Voice
}

// VoiceStats summarizes current voice occupancy and cumulative counters.
type VoiceStats struct {
	Playing       int
	Releasing     int
	Virtual       int
	OccupiedSlots int
	TotalStarted  int64
	TotalSteals   int64
	TotalPromoted int64
}

// VoiceSlotAllocator owns mixer slots and the virtual voice queue.
type VoiceSlotAllocator struct {
	cfg VoiceConfig
	mu  sync.Mutex
}

// NewVoiceSlotAllocator validates the config and builds an empty allocator.
func NewVoiceSlotAllocator(cfg VoiceConfig) (*VoiceSlotAllocator, error) {
	return nil, errNotImplemented
}

// Config returns the validated configuration.
func (a *VoiceSlotAllocator) Config() VoiceConfig {
	return a.cfg
}

// Frame returns the current logical frame.
func (a *VoiceSlotAllocator) Frame() int64 {
	return 0
}

// StartVoice admits one voice, stealing a lower-priority playing voice when
// allowed and queueing it as virtual when no slot can be taken.
func (a *VoiceSlotAllocator) StartVoice(req VoiceRequest) (Voice, error) {
	return Voice{}, errNotImplemented
}

// StopVoice moves a playing voice to its release tail, cancels a virtual
// voice, and rejects a voice that is already releasing.
func (a *VoiceSlotAllocator) StopVoice(voiceID string) (Voice, error) {
	return Voice{}, errNotImplemented
}

// ResumeVoice rolls a releasing voice back to playing before its tail ends.
func (a *VoiceSlotAllocator) ResumeVoice(voiceID string) (Voice, error) {
	return Voice{}, errNotImplemented
}

// Advance moves the logical frame and all voice progress, freeing slots and
// promoting virtual voices in deterministic order.
func (a *VoiceSlotAllocator) Advance(frames int) (AdvanceResult, error) {
	return AdvanceResult{}, errNotImplemented
}

// VoiceInfo returns one stored voice copy.
func (a *VoiceSlotAllocator) VoiceInfo(voiceID string) (Voice, bool) {
	return Voice{}, false
}

// Voices returns playing and releasing voices ordered by slot.
func (a *VoiceSlotAllocator) Voices() []Voice {
	return nil
}

// VirtualVoices returns queued voices in promotion order.
func (a *VoiceSlotAllocator) VirtualVoices() []Voice {
	return nil
}

// SlotCount returns the number of occupied slots.
func (a *VoiceSlotAllocator) SlotCount() int {
	return 0
}

// Stats reports voice occupancy and cumulative counters.
func (a *VoiceSlotAllocator) Stats() VoiceStats {
	return VoiceStats{}
}

// Snapshot exports slots, voices, release tails and the virtual queue.
func (a *VoiceSlotAllocator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole allocator state from a snapshot.
func (a *VoiceSlotAllocator) Restore(data []byte) error {
	return errNotImplemented
}
