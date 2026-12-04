package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// lfeChannel is the canonical low-frequency-effects (subwoofer) channel
// name used by the audio layout vocabulary of this module.
const lfeChannel = "LFE"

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

// targetScheduleEntry is one frame-indexed target bed assignment.
type targetScheduleEntry struct {
	Frame  uint64 `json:"frame"`
	Layout string `json:"layout"`
}

// sourceRecord keeps a source spec together with its optional retirement
// frame. A zero RemovedAt means the source has not been removed. Records
// are retained after removal so historical frames can be replayed.
type sourceRecord struct {
	Spec      SourceSpec `json:"spec"`
	RemovedAt uint64     `json:"removedAt"`
}

// snapshotLayout is the serializable form of one registered layout.
type snapshotLayout struct {
	Name     string   `json:"name"`
	Channels []string `json:"channels"`
}

// snapshotSourceEntry pairs a source spec with its removal frame.
type snapshotSourceEntry struct {
	Spec      SourceSpec `json:"spec"`
	RemovedAt uint64     `json:"removedAt"`
}

// snapshotData is the exported envelope of the whole registry.
type snapshotData struct {
	Version int                   `json:"version"`
	Config  RemapConfig           `json:"config"`
	Layouts []snapshotLayout      `json:"layouts"`
	Rules   []DownmixRule         `json:"rules"`
	Sources []snapshotSourceEntry `json:"sources"`
	Targets []targetScheduleEntry `json:"targets"`
	Plans   int                   `json:"plans"`
}

// ChannelBedRemapper owns layouts, downmix rules, sources and the
// frame-indexed target layout timeline.
type ChannelBedRemapper struct {
	cfg     RemapConfig
	mu      sync.Mutex
	layouts map[string][]string
	rules   map[string]DownmixRule
	sources map[string]*sourceRecord
	targets []targetScheduleEntry
	plans   int
}

// NewChannelBedRemapper builds an empty remapper with the given limits.
func NewChannelBedRemapper(cfg RemapConfig) *ChannelBedRemapper {
	return &ChannelBedRemapper{
		cfg:     cfg,
		layouts: make(map[string][]string),
		rules:   make(map[string]DownmixRule),
		sources: make(map[string]*sourceRecord),
	}
}

// Config returns the limits the remapper was built with.
func (r *ChannelBedRemapper) Config() RemapConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func isBlankName(value string) bool {
	return strings.TrimSpace(value) == ""
}

func channelExists(channels []string, wanted string) bool {
	for _, channel := range channels {
		if channel == wanted {
			return true
		}
	}
	return false
}

// RegisterLayout registers one named channel layout.
func (r *ChannelBedRemapper) RegisterLayout(name string, channels []string) error {
	if isBlankName(name) || len(channels) == 0 {
		return ErrInvalidLayout
	}
	seen := make(map[string]struct{}, len(channels))
	for _, channel := range channels {
		if isBlankName(channel) {
			return ErrInvalidLayout
		}
		if _, duplicated := seen[channel]; duplicated {
			return ErrInvalidLayout
		}
		seen[channel] = struct{}{}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.layouts[name]; exists {
		return ErrLayoutExists
	}
	r.layouts[name] = append([]string(nil), channels...)
	return nil
}

// Layout returns a copy of one registered layout.
func (r *ChannelBedRemapper) Layout(name string) ([]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	channels, ok := r.layouts[name]
	if !ok {
		return nil, false
	}
	return append([]string(nil), channels...), true
}

// RegisterDownmix registers one named downmix rule.
func (r *ChannelBedRemapper) RegisterDownmix(rule DownmixRule) error {
	if isBlankName(rule.ID) || len(rule.Cells) == 0 {
		return ErrInvalidRule
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	fromChannels, fromOK := r.layouts[rule.From]
	if !fromOK {
		return ErrUnknownLayout
	}
	toChannels, toOK := r.layouts[rule.To]
	if !toOK {
		return ErrUnknownLayout
	}
	if _, exists := r.rules[rule.ID]; exists {
		return ErrRuleExists
	}

	seenPairs := make(map[[2]string]struct{}, len(rule.Cells))
	weightByFrom := make(map[string]int64)
	for _, cell := range rule.Cells {
		if !channelExists(fromChannels, cell.From) || !channelExists(toChannels, cell.To) {
			return ErrInvalidRule
		}
		if cell.Weight < 0 || cell.Weight > 1000 {
			return ErrInvalidRule
		}
		pair := [2]string{cell.From, cell.To}
		if _, duplicated := seenPairs[pair]; duplicated {
			return ErrInvalidRule
		}
		seenPairs[pair] = struct{}{}

		// An LFE source channel may only terminate at the target bed's own
		// LFE channel. When the target has no LFE channel no such cell is
		// legal; the LFE path then has no cell and is dropped in plans.
		if cell.From == lfeChannel && cell.To != lfeChannel {
			return ErrInvalidRule
		}

		weightByFrom[cell.From] += cell.Weight
		if weightByFrom[cell.From] > 1000 {
			return ErrInvalidRule
		}
	}

	cells := append([]DownmixCell(nil), rule.Cells...)
	r.rules[rule.ID] = DownmixRule{
		ID:    rule.ID,
		From:  rule.From,
		To:    rule.To,
		Cells: cells,
	}
	return nil
}

// Downmix returns a copy of one registered downmix rule.
func (r *ChannelBedRemapper) Downmix(id string) (DownmixRule, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rule, ok := r.rules[id]
	if !ok {
		return DownmixRule{}, false
	}
	return DownmixRule{
		ID:    rule.ID,
		From:  rule.From,
		To:    rule.To,
		Cells: append([]DownmixCell(nil), rule.Cells...),
	}, true
}

// SetTargetLayout schedules the target layout starting at one frame.
func (r *ChannelBedRemapper) SetTargetLayout(name string, atFrame uint64) error {
	if atFrame == 0 {
		return ErrFrameOrder
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.layouts[name]; !ok {
		return ErrUnknownLayout
	}
	if len(r.targets) > 0 && atFrame <= r.targets[len(r.targets)-1].Frame {
		return ErrFrameOrder
	}
	r.targets = append(r.targets, targetScheduleEntry{Frame: atFrame, Layout: name})
	return nil
}

// targetAtLocked resolves the bed covering frame. The caller holds r.mu.
func (r *ChannelBedRemapper) targetAtLocked(frame uint64) (string, error) {
	if frame == 0 {
		return "", ErrFrameOrder
	}
	target := ""
	for _, entry := range r.targets {
		if entry.Frame > frame {
			break
		}
		target = entry.Layout
	}
	if target == "" {
		return "", ErrNoTarget
	}
	return target, nil
}

// TargetAt reports the target layout that covers one frame.
func (r *ChannelBedRemapper) TargetAt(frame uint64) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.targetAtLocked(frame)
}

// AddSource registers one source with its levels and activation frame.
func (r *ChannelBedRemapper) AddSource(spec SourceSpec) error {
	if isBlankName(spec.ID) || spec.ActiveFrom == 0 || spec.Levels == nil {
		return ErrInvalidSource
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	layoutChannels, layoutOK := r.layouts[spec.Layout]
	if !layoutOK {
		return ErrInvalidSource
	}
	rule, ruleOK := r.rules[spec.Rule]
	if !ruleOK || rule.From != spec.Layout {
		return ErrInvalidSource
	}
	for channel, level := range spec.Levels {
		if !channelExists(layoutChannels, channel) || level < 0 {
			return ErrInvalidSource
		}
	}
	if _, exists := r.sources[spec.ID]; exists {
		return ErrSourceExists
	}
	if r.cfg.MaxSources > 0 && len(r.sources) >= r.cfg.MaxSources {
		return ErrSourceLimit
	}

	levels := make(map[string]int64, len(spec.Levels))
	for channel, level := range spec.Levels {
		levels[channel] = level
	}
	r.sources[spec.ID] = &sourceRecord{
		Spec: SourceSpec{
			ID:         spec.ID,
			Layout:     spec.Layout,
			Rule:       spec.Rule,
			Levels:     levels,
			ActiveFrom: spec.ActiveFrom,
		},
	}
	return nil
}

// RemoveSource retires one source starting at one frame.
func (r *ChannelBedRemapper) RemoveSource(id string, atFrame uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.sources[id]
	if !ok || record.RemovedAt != 0 {
		return ErrUnknownSource
	}
	if atFrame <= record.Spec.ActiveFrom {
		return ErrFrameOrder
	}
	record.RemovedAt = atFrame
	return nil
}

// sortedSourceIDs returns all registered source IDs in ascending order.
// The caller holds r.mu.
func (r *ChannelBedRemapper) sortedSourceIDs() []string {
	ids := make([]string, 0, len(r.sources))
	for id := range r.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// sourceActiveAt reports whether a source feeds frame under its interval
// [ActiveFrom, RemovedAt).
func sourceActiveAt(record *sourceRecord, frame uint64) bool {
	if frame < record.Spec.ActiveFrom {
		return false
	}
	if record.RemovedAt != 0 && frame >= record.RemovedAt {
		return false
	}
	return true
}

// ActiveSources lists the time-active sources for one frame, ordered by ID.
// Target-layout and rule-endpoint matching is intentionally left to
// PlanFrame.
func (r *ChannelBedRemapper) ActiveSources(frame uint64) ([]string, error) {
	if frame == 0 {
		return nil, ErrFrameOrder
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	active := make([]string, 0)
	for _, id := range r.sortedSourceIDs() {
		if sourceActiveAt(r.sources[id], frame) {
			active = append(active, id)
		}
	}
	return active, nil
}

// buildPlanLocked computes the deterministic routing result for frame.
// The caller holds r.mu.
func (r *ChannelBedRemapper) buildPlanLocked(frame uint64) (FramePlan, error) {
	targetName, err := r.targetAtLocked(frame)
	if err != nil {
		return FramePlan{}, err
	}
	targetChannels := r.layouts[targetName]

	totals := make(map[string]int64, len(targetChannels))
	for _, channel := range targetChannels {
		totals[channel] = 0
	}

	included := make([]string, 0)
	for _, id := range r.sortedSourceIDs() {
		record := r.sources[id]
		if !sourceActiveAt(record, frame) {
			continue
		}
		rule := r.rules[record.Spec.Rule]
		if rule.To != targetName {
			continue
		}
		included = append(included, id)
		for _, cell := range rule.Cells {
			level := record.Spec.Levels[cell.From]
			contribution := level * cell.Weight / 1000
			totals[cell.To] += contribution
		}
	}

	if r.cfg.PeakLimit > 0 {
		for _, channel := range targetChannels {
			if totals[channel] > r.cfg.PeakLimit {
				return FramePlan{}, ErrPeakExceeded
			}
		}
	}

	return FramePlan{
		Frame:    frame,
		Target:   targetName,
		Channels: totals,
		Sources:  included,
	}, nil
}

// PlanFrame computes the routing result of one frame.
func (r *ChannelBedRemapper) PlanFrame(frame uint64) (FramePlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.buildPlanLocked(frame)
	if err != nil {
		return FramePlan{}, err
	}
	r.plans++
	return plan, nil
}

// PeakFor returns the summed level of one target channel in one frame.
// The frame is adjudicated against the peak budget as a whole, so an
// over-budget frame is rejected for every queried channel.
func (r *ChannelBedRemapper) PeakFor(frame uint64, channel string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	targetName, err := r.targetAtLocked(frame)
	if err != nil {
		return 0, err
	}
	if !channelExists(r.layouts[targetName], channel) {
		return 0, ErrUnknownChannel
	}
	plan, err := r.buildPlanLocked(frame)
	if err != nil {
		return 0, err
	}
	return plan.Channels[channel], nil
}

// Snapshot exports the whole registry and the target timeline.
func (r *ChannelBedRemapper) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snap := snapshotData{
		Version: 1,
		Config:  r.cfg,
		Layouts: make([]snapshotLayout, 0, len(r.layouts)),
		Rules:   make([]DownmixRule, 0, len(r.rules)),
		Sources: make([]snapshotSourceEntry, 0, len(r.sources)),
		Targets: append([]targetScheduleEntry(nil), r.targets...),
		Plans:   r.plans,
	}
	for name, channels := range r.layouts {
		snap.Layouts = append(snap.Layouts, snapshotLayout{
			Name:     name,
			Channels: append([]string(nil), channels...),
		})
	}
	sort.Slice(snap.Layouts, func(i, j int) bool {
		return snap.Layouts[i].Name < snap.Layouts[j].Name
	})
	for id, rule := range r.rules {
		snap.Rules = append(snap.Rules, DownmixRule{
			ID:    id,
			From:  rule.From,
			To:    rule.To,
			Cells: append([]DownmixCell(nil), rule.Cells...),
		})
	}
	sort.Slice(snap.Rules, func(i, j int) bool {
		return snap.Rules[i].ID < snap.Rules[j].ID
	})
	for id, record := range r.sources {
		levels := make(map[string]int64, len(record.Spec.Levels))
		for channel, level := range record.Spec.Levels {
			levels[channel] = level
		}
		snap.Sources = append(snap.Sources, snapshotSourceEntry{
			Spec: SourceSpec{
				ID:         id,
				Layout:     record.Spec.Layout,
				Rule:       record.Spec.Rule,
				Levels:     levels,
				ActiveFrom: record.Spec.ActiveFrom,
			},
			RemovedAt: record.RemovedAt,
		})
	}
	sort.Slice(snap.Sources, func(i, j int) bool {
		return snap.Sources[i].Spec.ID < snap.Sources[j].Spec.ID
	})

	return json.Marshal(snap)
}

// Restore replaces the whole registry from a snapshot. A malformed or
// semantically invalid payload leaves the current state untouched.
func (r *ChannelBedRemapper) Restore(data []byte) error {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil || probe == nil {
		return ErrBadSnapshot
	}
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	candidate := NewChannelBedRemapper(snap.Config)
	for _, layout := range snap.Layouts {
		if err := candidate.RegisterLayout(layout.Name, layout.Channels); err != nil {
			return ErrBadSnapshot
		}
	}
	for _, rule := range snap.Rules {
		if err := candidate.RegisterDownmix(rule); err != nil {
			return ErrBadSnapshot
		}
	}
	for _, target := range snap.Targets {
		if err := candidate.SetTargetLayout(target.Layout, target.Frame); err != nil {
			return ErrBadSnapshot
		}
	}
	for _, entry := range snap.Sources {
		if err := candidate.AddSource(entry.Spec); err != nil {
			return ErrBadSnapshot
		}
		if entry.RemovedAt != 0 {
			if entry.RemovedAt <= entry.Spec.ActiveFrom {
				return ErrBadSnapshot
			}
			candidate.sources[entry.Spec.ID].RemovedAt = entry.RemovedAt
		}
	}
	candidate.plans = snap.Plans

	r.mu.Lock()
	r.cfg = candidate.cfg
	r.layouts = candidate.layouts
	r.rules = candidate.rules
	r.sources = candidate.sources
	r.targets = candidate.targets
	r.plans = candidate.plans
	r.mu.Unlock()
	return nil
}

// Stats reports registry counters.
func (r *ChannelBedRemapper) Stats() RemapStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RemapStats{
		Layouts: len(r.layouts),
		Rules:   len(r.rules),
		Sources: len(r.sources),
		Plans:   r.plans,
	}
}
