package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the karaoke timing builder.
var (
	ErrInvalidCue       = errors.New("invalid karaoke cue")
	ErrDurationTooShort = errors.New("highlight duration below word budget")
	ErrCueLimit         = errors.New("cue limit reached")
	ErrBadSnapshot      = errors.New("malformed karaoke snapshot")
)

// KaraokeConfig carries the timing budget and cue limits.
type KaraokeConfig struct {
	MinWordTicks   int64
	MaxLeadInTicks int64
	MaxWords       int
	MaxCues        int
}

// KaraokeWord is one highlighted unit inside a cue.
type KaraokeWord struct {
	Text   string
	Weight int
}

// KaraokeCue is one subtitle cue that needs per-word highlight timing.
type KaraokeCue struct {
	ID          string
	StartTick   int64
	EndTick     int64
	LeadInTicks int64
	Words       []KaraokeWord
}

// WordTiming is the half-open highlight interval of one word.
type WordTiming struct {
	Index     int
	Text      string
	StartTick int64
	EndTick   int64
}

// CuePlan is the immutable timing plan of one cue revision.
type CuePlan struct {
	CueID          string
	Revision       uint64
	HighlightStart int64
	HighlightEnd   int64
	Timings        []WordTiming
}

// KaraokeStats is a read-only summary of the builder.
type KaraokeStats struct {
	Cues    int
	Loads   int64
	Drops   int64
	Queries int64
}

const snapshotVersion = 1

type snapshotCounters struct {
	Loads   int64 `json:"loads"`
	Drops   int64 `json:"drops"`
	Queries int64 `json:"queries"`
}

type snapshotCue struct {
	CueID          string       `json:"cue_id"`
	Revision       uint64       `json:"revision"`
	HighlightStart int64        `json:"highlight_start"`
	HighlightEnd   int64        `json:"highlight_end"`
	Timings        []WordTiming `json:"timings"`
}

type snapshotEnvelope struct {
	Version  int              `json:"version"`
	Counters snapshotCounters `json:"counters"`
	Cues     []snapshotCue    `json:"cues"`
}

// KaraokeTimingBuilder owns cue plans and their revision sequence.
type KaraokeTimingBuilder struct {
	cfg KaraokeConfig

	mu      sync.Mutex
	cues    map[string]*CuePlan
	loads   int64
	drops   int64
	queries int64
}

// NewKaraokeTimingBuilder builds an empty builder with the given limits.
func NewKaraokeTimingBuilder(cfg KaraokeConfig) *KaraokeTimingBuilder {
	return &KaraokeTimingBuilder{
		cfg:  cfg,
		cues: make(map[string]*CuePlan),
	}
}

// Config returns the limits the builder was built with.
func (b *KaraokeTimingBuilder) Config() KaraokeConfig {
	return b.cfg
}

// LoadCue validates one cue and atomically installs its timing plan.
func (b *KaraokeTimingBuilder) LoadCue(cue KaraokeCue) (CuePlan, error) {
	plan, err := buildCuePlan(b.cfg, cue)
	if err != nil {
		return CuePlan{}, err
	}

	b.mu.Lock()
	existing, exists := b.cues[cue.ID]
	if !exists && len(b.cues) >= b.cfg.MaxCues {
		b.mu.Unlock()
		return CuePlan{}, ErrCueLimit
	}
	if exists {
		plan.Revision = existing.Revision + 1
	} else {
		plan.Revision = 1
	}
	// The fully built plan is swapped into the map as one unit; stored
	// plans are never mutated after insertion.
	b.cues[cue.ID] = plan
	b.loads++
	result := cloneCuePlan(plan)
	b.mu.Unlock()

	return result, nil
}

// Plan returns a defensive copy of the current plan of one cue.
func (b *KaraokeTimingBuilder) Plan(cueID string) (CuePlan, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	plan, ok := b.cues[cueID]
	if !ok {
		return CuePlan{}, false
	}
	return cloneCuePlan(plan), true
}

// WordAt returns the word highlighted at one tick using half-open intervals.
func (b *KaraokeTimingBuilder) WordAt(cueID string, tick int64) (WordTiming, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	plan, ok := b.cues[cueID]
	if !ok {
		return WordTiming{}, false
	}
	b.queries++
	if tick < plan.HighlightStart || tick >= plan.HighlightEnd {
		return WordTiming{}, false
	}
	for i := range plan.Timings {
		timing := plan.Timings[i]
		if tick >= timing.StartTick && tick < timing.EndTick {
			return timing, true
		}
	}
	return WordTiming{}, false
}

// HighlightIndex returns the index of the word highlighted at one tick.
func (b *KaraokeTimingBuilder) HighlightIndex(cueID string, tick int64) (int, bool) {
	word, ok := b.WordAt(cueID, tick)
	return word.Index, ok
}

// Revision returns the current plan revision of one cue.
func (b *KaraokeTimingBuilder) Revision(cueID string) (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	plan, ok := b.cues[cueID]
	if !ok {
		return 0, false
	}
	return plan.Revision, true
}

// DropCue removes one cue plan and reports whether it existed.
func (b *KaraokeTimingBuilder) DropCue(cueID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.cues[cueID]; !ok {
		return false
	}
	delete(b.cues, cueID)
	b.drops++
	return true
}

// CueCount returns the number of cue plans.
func (b *KaraokeTimingBuilder) CueCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.cues)
}

// Stats returns a summary of the builder.
func (b *KaraokeTimingBuilder) Stats() KaraokeStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return KaraokeStats{
		Cues:    len(b.cues),
		Loads:   b.loads,
		Drops:   b.drops,
		Queries: b.queries,
	}
}

// Snapshot exports all cue plans, revisions and counters.
func (b *KaraokeTimingBuilder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	env := snapshotEnvelope{
		Version: snapshotVersion,
		Counters: snapshotCounters{
			Loads:   b.loads,
			Drops:   b.drops,
			Queries: b.queries,
		},
		Cues: make([]snapshotCue, 0, len(b.cues)),
	}
	for _, plan := range b.cues {
		env.Cues = append(env.Cues, snapshotCue{
			CueID:          plan.CueID,
			Revision:       plan.Revision,
			HighlightStart: plan.HighlightStart,
			HighlightEnd:   plan.HighlightEnd,
			Timings:        append([]WordTiming(nil), plan.Timings...),
		})
	}
	b.mu.Unlock()

	sort.Slice(env.Cues, func(i, j int) bool {
		return env.Cues[i].CueID < env.Cues[j].CueID
	})
	return json.Marshal(env)
}

// Restore replaces the whole builder state from a snapshot.
func (b *KaraokeTimingBuilder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return ErrBadSnapshot
	}
	if env.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if env.Counters.Loads < 0 || env.Counters.Drops < 0 || env.Counters.Queries < 0 {
		return ErrBadSnapshot
	}

	restored := make(map[string]*CuePlan, len(env.Cues))
	for _, raw := range env.Cues {
		plan, err := decodeSnapshotCue(raw)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[plan.CueID]; duplicate {
			return ErrBadSnapshot
		}
		restored[plan.CueID] = plan
	}

	b.mu.Lock()
	b.cues = restored
	b.loads = env.Counters.Loads
	b.drops = env.Counters.Drops
	b.queries = env.Counters.Queries
	b.mu.Unlock()
	return nil
}

// buildCuePlan validates a cue and cuts its words into contiguous half-open
// intervals on the integer tick timeline.
func buildCuePlan(cfg KaraokeConfig, cue KaraokeCue) (*CuePlan, error) {
	if cue.ID == "" {
		return nil, ErrInvalidCue
	}
	if cue.StartTick < 0 || cue.EndTick <= cue.StartTick {
		return nil, ErrInvalidCue
	}
	if cue.LeadInTicks < 0 || cue.LeadInTicks > cfg.MaxLeadInTicks {
		return nil, ErrInvalidCue
	}
	span := cue.EndTick - cue.StartTick
	if cue.LeadInTicks >= span {
		return nil, ErrInvalidCue
	}

	wordCount := len(cue.Words)
	if wordCount < 1 || wordCount > cfg.MaxWords {
		return nil, ErrInvalidCue
	}

	totalWeight := int64(0)
	for i := range cue.Words {
		word := cue.Words[i]
		if strings.TrimSpace(word.Text) == "" || word.Weight < 1 {
			return nil, ErrInvalidCue
		}
		totalWeight += int64(word.Weight)
	}

	highlightStart := cue.StartTick + cue.LeadInTicks
	highlightEnd := cue.EndTick
	highlightDuration := highlightEnd - highlightStart

	minimumBudget := int64(wordCount) * cfg.MinWordTicks
	if highlightDuration < minimumBudget {
		return nil, ErrDurationTooShort
	}

	// Every word keeps its minimum baseline; the leftover ticks are split by
	// weight with floor division. The undistributed remainder is handed one
	// tick at a time to the lowest-index words until it is exhausted.
	remaining := highlightDuration - minimumBudget
	durations := make([]int64, wordCount)
	allocated := int64(0)
	for i, word := range cue.Words {
		extra := remaining * int64(word.Weight) / totalWeight
		durations[i] = cfg.MinWordTicks + extra
		allocated += extra
	}
	leftover := remaining - allocated
	for i := 0; i < wordCount && leftover > 0; i++ {
		durations[i]++
		leftover--
	}

	timings := make([]WordTiming, wordCount)
	cursor := highlightStart
	for i, word := range cue.Words {
		endTick := cursor + durations[i]
		timings[i] = WordTiming{
			Index:     i,
			Text:      word.Text,
			StartTick: cursor,
			EndTick:   endTick,
		}
		cursor = endTick
	}

	return &CuePlan{
		CueID:          cue.ID,
		HighlightStart: highlightStart,
		HighlightEnd:   highlightEnd,
		Timings:        timings,
	}, nil
}

func cloneCuePlan(plan *CuePlan) CuePlan {
	if plan == nil {
		return CuePlan{}
	}
	clone := *plan
	if plan.Timings != nil {
		clone.Timings = make([]WordTiming, len(plan.Timings))
		copy(clone.Timings, plan.Timings)
	}
	return clone
}

func decodeSnapshotCue(raw snapshotCue) (*CuePlan, error) {
	if raw.CueID == "" || raw.Revision == 0 || len(raw.Timings) == 0 {
		return nil, ErrBadSnapshot
	}
	if raw.HighlightEnd <= raw.HighlightStart {
		return nil, ErrBadSnapshot
	}

	timings := make([]WordTiming, len(raw.Timings))
	for i, timing := range raw.Timings {
		if timing.Index != i {
			return nil, ErrBadSnapshot
		}
		if strings.TrimSpace(timing.Text) == "" {
			return nil, ErrBadSnapshot
		}
		if timing.EndTick <= timing.StartTick {
			return nil, ErrBadSnapshot
		}
		if timing.StartTick < raw.HighlightStart || timing.EndTick > raw.HighlightEnd {
			return nil, ErrBadSnapshot
		}
		timings[i] = timing
	}
	if timings[0].StartTick != raw.HighlightStart {
		return nil, ErrBadSnapshot
	}
	last := len(timings) - 1
	if timings[last].EndTick != raw.HighlightEnd {
		return nil, ErrBadSnapshot
	}
	for i := 1; i <= last; i++ {
		if timings[i].StartTick != timings[i-1].EndTick {
			return nil, ErrBadSnapshot
		}
	}

	return &CuePlan{
		CueID:          raw.CueID,
		Revision:       raw.Revision,
		HighlightStart: raw.HighlightStart,
		HighlightEnd:   raw.HighlightEnd,
		Timings:        timings,
	}, nil
}
