package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// KaraokeTimingBuilder owns cue plans and their revision sequence.
type KaraokeTimingBuilder struct {
	cfg KaraokeConfig
}

// NewKaraokeTimingBuilder builds an empty builder with the given limits.
func NewKaraokeTimingBuilder(cfg KaraokeConfig) *KaraokeTimingBuilder {
	return &KaraokeTimingBuilder{cfg: cfg}
}

// Config returns the limits the builder was built with.
func (b *KaraokeTimingBuilder) Config() KaraokeConfig {
	return b.cfg
}

// LoadCue validates one cue and atomically installs its timing plan.
func (b *KaraokeTimingBuilder) LoadCue(cue KaraokeCue) (CuePlan, error) {
	return CuePlan{}, errNotImplemented
}

// Plan returns the current plan of one cue.
func (b *KaraokeTimingBuilder) Plan(cueID string) (CuePlan, bool) {
	return CuePlan{}, false
}

// WordAt returns the word highlighted at one tick.
func (b *KaraokeTimingBuilder) WordAt(cueID string, tick int64) (WordTiming, bool) {
	return WordTiming{}, false
}

// HighlightIndex returns the index of the word highlighted at one tick.
func (b *KaraokeTimingBuilder) HighlightIndex(cueID string, tick int64) (int, bool) {
	return 0, false
}

// Revision returns the current plan revision of one cue.
func (b *KaraokeTimingBuilder) Revision(cueID string) (uint64, bool) {
	return 0, false
}

// DropCue removes one cue plan and reports whether it existed.
func (b *KaraokeTimingBuilder) DropCue(cueID string) bool {
	return false
}

// CueCount returns the number of cue plans.
func (b *KaraokeTimingBuilder) CueCount() int {
	return 0
}

// Stats returns the summary of the builder.
func (b *KaraokeTimingBuilder) Stats() KaraokeStats {
	return KaraokeStats{}
}

// Snapshot exports cue plans and counters.
func (b *KaraokeTimingBuilder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole builder state from a snapshot.
func (b *KaraokeTimingBuilder) Restore(data []byte) error {
	return errNotImplemented
}
