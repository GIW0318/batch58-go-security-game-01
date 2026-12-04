package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the channel bed remapper.
var (
	ErrInvalidLayout  = errors.New("invalid channel layout")
	ErrLayoutExists   = errors.New("channel layout already registered")
	ErrUnknownLayout  = errors.New("channel layout not registered")
	ErrInvalidRule    = errors.New("invalid downmix rule")
	ErrRuleExists     = errors.New("downmix rule already registered")
	ErrUnknownRule    = errors.New("downmix rule not registered")
	ErrInvalidSource  = errors.New("invalid source spec")
	ErrSourceExists   = errors.New("source already registered")
	ErrUnknownSource  = errors.New("source not registered")
	ErrSourceLimit    = errors.New("source budget reached")
	ErrNoTarget       = errors.New("no target layout for frame")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrUnknownChannel = errors.New("channel not in target layout")
	ErrPeakExceeded   = errors.New("peak budget exceeded")
	ErrBadSnapshot    = errors.New("malformed channel bed snapshot")
)

// RemapConfig carries the hard limits of one remapper.
type RemapConfig struct {
	MaxSources int
	PeakLimit  int64
}

// DownmixCell maps one source channel into one target channel with a
// per-mille weight.
type DownmixCell struct {
	From   string
	To     string
	Weight int64
}

// DownmixRule is a named mapping between two channel layouts.
type DownmixRule struct {
	ID    string
	From  string
	To    string
	Cells []DownmixCell
}

// SourceSpec binds one audio source to a layout and a downmix rule.
type SourceSpec struct {
	ID         string
	Layout     string
	Rule       string
	Levels     map[string]int64
	ActiveFrom uint64
}

// FramePlan is the deterministic routing result of one logical frame.
type FramePlan struct {
	Frame    uint64
	Target   string
	Channels map[string]int64
	Sources  []string
}

// RemapStats reports registry counters.
type RemapStats struct {
	Layouts int
	Rules   int
	Sources int
	Plans   int
}

// ChannelBedRemapper owns layouts, downmix rules, sources and the
// frame-indexed target layout timeline.
type ChannelBedRemapper struct {
	cfg RemapConfig
	mu  sync.Mutex
}

// NewChannelBedRemapper builds an empty remapper with the given limits.
func NewChannelBedRemapper(cfg RemapConfig) *ChannelBedRemapper {
	return &ChannelBedRemapper{cfg: cfg}
}

// Config returns the limits the remapper was built with.
func (r *ChannelBedRemapper) Config() RemapConfig {
	return r.cfg
}

// RegisterLayout registers one named channel layout.
func (r *ChannelBedRemapper) RegisterLayout(name string, channels []string) error {
	return errNotImplemented
}

// Layout returns a copy of one registered layout.
func (r *ChannelBedRemapper) Layout(name string) ([]string, bool) {
	return nil, false
}

// RegisterDownmix registers one named downmix rule.
func (r *ChannelBedRemapper) RegisterDownmix(rule DownmixRule) error {
	return errNotImplemented
}

// Downmix returns a copy of one registered downmix rule.
func (r *ChannelBedRemapper) Downmix(id string) (DownmixRule, bool) {
	return DownmixRule{}, false
}

// SetTargetLayout schedules the target layout starting at one frame.
func (r *ChannelBedRemapper) SetTargetLayout(name string, atFrame uint64) error {
	return errNotImplemented
}

// TargetAt reports the target layout that covers one frame.
func (r *ChannelBedRemapper) TargetAt(frame uint64) (string, error) {
	return "", errNotImplemented
}

// AddSource registers one source with its levels and activation frame.
func (r *ChannelBedRemapper) AddSource(spec SourceSpec) error {
	return errNotImplemented
}

// RemoveSource retires one source starting at one frame.
func (r *ChannelBedRemapper) RemoveSource(id string, atFrame uint64) error {
	return errNotImplemented
}

// ActiveSources lists the sources that feed one frame, ordered by ID.
func (r *ChannelBedRemapper) ActiveSources(frame uint64) ([]string, error) {
	return nil, errNotImplemented
}

// PlanFrame computes the routing result of one frame.
func (r *ChannelBedRemapper) PlanFrame(frame uint64) (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// PeakFor returns the summed level of one target channel in one frame.
func (r *ChannelBedRemapper) PeakFor(frame uint64, channel string) (int64, error) {
	return 0, errNotImplemented
}

// Snapshot exports the whole registry and the target timeline.
func (r *ChannelBedRemapper) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *ChannelBedRemapper) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports registry counters.
func (r *ChannelBedRemapper) Stats() RemapStats {
	return RemapStats{}
}
