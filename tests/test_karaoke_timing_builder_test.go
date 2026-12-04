package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-av-02"
)

func newKaraokeBuilder() *impl.KaraokeTimingBuilder {
	return impl.NewKaraokeTimingBuilder(impl.KaraokeConfig{
		MinWordTicks:   10,
		MaxLeadInTicks: 50,
		MaxWords:       4,
		MaxCues:        3,
	})
}

func karaokeWord(text string, weight int) impl.KaraokeWord {
	return impl.KaraokeWord{Text: text, Weight: weight}
}

func karaokeCue(id string, start, end int64, words ...impl.KaraokeWord) impl.KaraokeCue {
	return impl.KaraokeCue{ID: id, StartTick: start, EndTick: end, LeadInTicks: 0, Words: words}
}

func loadCue(t *testing.T, b *impl.KaraokeTimingBuilder, cue impl.KaraokeCue) impl.CuePlan {
	t.Helper()
	plan, err := b.LoadCue(cue)
	if err != nil {
		t.Fatalf("LoadCue(%q) failed: %v", cue.ID, err)
	}
	return plan
}

func TestLoadCueValidatesFields(t *testing.T) {
	cases := []impl.KaraokeCue{
		karaokeCue("", 0, 100, karaokeWord("a", 1)),
		karaokeCue("negative-start", -1, 100, karaokeWord("a", 1)),
		karaokeCue("empty-range", 10, 10, karaokeWord("a", 1)),
		{ID: "negative-lead", StartTick: 0, EndTick: 100, LeadInTicks: -1, Words: []impl.KaraokeWord{karaokeWord("a", 1)}},
		{ID: "lead-limit", StartTick: 0, EndTick: 100, LeadInTicks: 51, Words: []impl.KaraokeWord{karaokeWord("a", 1)}},
		{ID: "lead-eats-cue", StartTick: 0, EndTick: 20, LeadInTicks: 20, Words: []impl.KaraokeWord{karaokeWord("a", 1)}},
		karaokeCue("no-words", 0, 100),
		karaokeCue("blank-word", 0, 100, karaokeWord(" ", 1)),
		karaokeCue("zero-weight", 0, 100, karaokeWord("a", 0)),
		karaokeCue("too-many", 0, 100, karaokeWord("a", 1), karaokeWord("b", 1), karaokeWord("c", 1), karaokeWord("d", 1), karaokeWord("e", 1)),
	}
	for _, cue := range cases {
		b := newKaraokeBuilder()
		if _, err := b.LoadCue(cue); !errors.Is(err, impl.ErrInvalidCue) {
			t.Fatalf("LoadCue(%q) error = %v, want ErrInvalidCue", cue.ID, err)
		}
		if got := b.CueCount(); got != 0 {
			t.Fatalf("cue count after rejected cue = %d, want 0", got)
		}
	}
}

func TestLoadCueRejectsShortDuration(t *testing.T) {
	b := newKaraokeBuilder()
	cue := karaokeCue("short", 0, 15, karaokeWord("a", 1), karaokeWord("b", 1))
	if _, err := b.LoadCue(cue); !errors.Is(err, impl.ErrDurationTooShort) {
		t.Fatalf("short cue error = %v, want ErrDurationTooShort", err)
	}
}

func TestLoadCueCreatesContiguousPlan(t *testing.T) {
	b := newKaraokeBuilder()
	plan := loadCue(t, b, karaokeCue("two", 100, 200, karaokeWord("one", 1), karaokeWord("two", 1)))
	if plan.CueID != "two" || plan.Revision != 1 || plan.HighlightStart != 100 || plan.HighlightEnd != 200 {
		t.Fatalf("plan = %+v, want cue two revision 1 over 100..200", plan)
	}
	if len(plan.Timings) != 2 {
		t.Fatalf("timings = %+v, want 2 words", plan.Timings)
	}
	if plan.Timings[0].StartTick != 100 || plan.Timings[0].EndTick != 150 {
		t.Fatalf("first timing = %+v, want 100..150", plan.Timings[0])
	}
	if plan.Timings[1].StartTick != 150 || plan.Timings[1].EndTick != 200 {
		t.Fatalf("second timing = %+v, want 150..200", plan.Timings[1])
	}
	if got := b.CueCount(); got != 1 {
		t.Fatalf("cue count = %d, want 1", got)
	}
}

func TestLoadCueDistributesByWeight(t *testing.T) {
	b := newKaraokeBuilder()
	plan := loadCue(t, b, karaokeCue("weighted", 0, 110, karaokeWord("a", 1), karaokeWord("b", 1), karaokeWord("c", 2)))
	want := []struct{ start, end int64 }{{0, 30}, {30, 60}, {60, 110}}
	for i, timing := range plan.Timings {
		if timing.StartTick != want[i].start || timing.EndTick != want[i].end {
			t.Fatalf("timing %d = %+v, want %+v", i, timing, want[i])
		}
	}
}

func TestLoadCueEnforcesMinWordTicks(t *testing.T) {
	b := newKaraokeBuilder()
	plan := loadCue(t, b, karaokeCue("minimum", 0, 100, karaokeWord("a", 1), karaokeWord("b", 9)))
	if got := plan.Timings[0].EndTick - plan.Timings[0].StartTick; got != 18 {
		t.Fatalf("first duration = %d, want 18", got)
	}
	if got := plan.Timings[1].EndTick - plan.Timings[1].StartTick; got != 82 {
		t.Fatalf("second duration = %d, want 82", got)
	}
}

func TestWordAtOutsideCueReturnsFalse(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("range", 100, 200, karaokeWord("a", 1), karaokeWord("b", 1)))
	if _, ok := b.WordAt("missing", 100); ok {
		t.Fatal("WordAt(missing) = true, want false")
	}
	if _, ok := b.WordAt("range", 99); ok {
		t.Fatal("WordAt before start = true, want false")
	}
	if _, ok := b.WordAt("range", 200); ok {
		t.Fatal("WordAt at end = true, want false")
	}
	if _, ok := b.WordAt("range", 50); ok {
		t.Fatal("WordAt before cue = true, want false")
	}
}

func TestWordAtHonorsHalfOpenBoundaries(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("boundary", 100, 200, karaokeWord("a", 1), karaokeWord("b", 1)))
	cases := []struct {
		tick  int64
		index int
	}{
		{100, 0},
		{149, 0},
		{150, 1},
		{199, 1},
	}
	for _, tc := range cases {
		word, ok := b.WordAt("boundary", tc.tick)
		if !ok || word.Index != tc.index {
			t.Fatalf("WordAt(%d) = %+v, %v; want index %d", tc.tick, word, ok, tc.index)
		}
	}
}

func TestPlanCopyAndDropCue(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("drop", 0, 100, karaokeWord("a", 1), karaokeWord("b", 1)))
	plan, ok := b.Plan("drop")
	if !ok {
		t.Fatal("Plan(drop) = false, want true")
	}
	plan.Timings[0].Text = "mutated"
	again, ok := b.Plan("drop")
	if !ok || again.Timings[0].Text != "a" {
		t.Fatalf("Plan after mutation = %+v, %v; want original text a", again, ok)
	}
	if !b.DropCue("drop") {
		t.Fatal("DropCue = false, want true")
	}
	if _, ok := b.Plan("drop"); ok {
		t.Fatal("Plan after drop = true, want false")
	}
	if b.DropCue("drop") {
		t.Fatal("second DropCue = true, want false")
	}
}

func TestCueLimitIsEnforced(t *testing.T) {
	b := impl.NewKaraokeTimingBuilder(impl.KaraokeConfig{MinWordTicks: 10, MaxLeadInTicks: 50, MaxWords: 2, MaxCues: 1})
	loadCue(t, b, karaokeCue("first", 0, 100, karaokeWord("a", 1)))
	if _, err := b.LoadCue(karaokeCue("second", 0, 100, karaokeWord("b", 1))); !errors.Is(err, impl.ErrCueLimit) {
		t.Fatalf("over cue limit error = %v, want ErrCueLimit", err)
	}
	if !b.DropCue("first") {
		t.Fatal("DropCue(first) = false, want true")
	}
	loadCue(t, b, karaokeCue("second", 0, 100, karaokeWord("b", 1)))
}

func TestRevisionStartsAtOne(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("rev", 0, 100, karaokeWord("a", 1)))
	revision, ok := b.Revision("rev")
	if !ok || revision != 1 {
		t.Fatalf("Revision(rev) = %d, %v; want 1, true", revision, ok)
	}
	if revision, ok := b.Revision("missing"); ok || revision != 0 {
		t.Fatalf("Revision(missing) = %d, %v; want 0, false", revision, ok)
	}
}

func TestHighlightIndexMatchesWordAt(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("index", 100, 200, karaokeWord("a", 1), karaokeWord("b", 1)))
	index, ok := b.HighlightIndex("index", 150)
	if !ok || index != 1 {
		t.Fatalf("HighlightIndex at 150 = %d, %v; want 1, true", index, ok)
	}
	if _, ok := b.HighlightIndex("index", 99); ok {
		t.Fatal("HighlightIndex before start = true, want false")
	}
}

func TestSnapshotRestorePreservesPlans(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("first", 0, 100, karaokeWord("a", 1), karaokeWord("b", 1)))
	loadCue(t, b, karaokeCue("second", 100, 220, karaokeWord("c", 1), karaokeWord("d", 3)))
	if _, ok := b.WordAt("second", 120); !ok {
		t.Fatal("WordAt(second, 120) = false, want true")
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newKaraokeBuilder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CueCount(); got != 2 {
		t.Fatalf("restored cue count = %d, want 2", got)
	}
	plan, ok := restored.Plan("second")
	if !ok || plan.Revision != 1 {
		t.Fatalf("restored plan = %+v, %v; want revision 1", plan, ok)
	}
	word, ok := restored.WordAt("second", 120)
	if !ok || word.Text != "c" {
		t.Fatalf("restored word at 120 = %+v, %v; want c", word, ok)
	}
	stats := restored.Stats()
	if stats.Cues != 2 || stats.Loads != 2 {
		t.Fatalf("restored stats = %+v, want 2 cues and 2 loads", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("keep", 0, 100, karaokeWord("a", 1)))
	if err := b.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := b.CueCount(); got != 1 {
		t.Fatalf("cue count after bad restore = %d, want 1", got)
	}
	if _, ok := b.Plan("keep"); !ok {
		t.Fatal("Plan(keep) after bad restore = false, want true")
	}
}

func TestStatsCountsLoadsAndQueries(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("stats", 0, 100, karaokeWord("a", 1), karaokeWord("b", 1)))
	b.WordAt("stats", 10)
	b.WordAt("stats", 60)
	b.WordAt("missing", 10)
	stats := b.Stats()
	if stats.Cues != 1 || stats.Loads != 1 || stats.Drops != 0 || stats.Queries != 2 {
		t.Fatalf("stats = %+v, want 1 cue, 1 load, 0 drops, 2 queries", stats)
	}
}

func TestConcurrentWordAtIsConsistent(t *testing.T) {
	b := newKaraokeBuilder()
	loadCue(t, b, karaokeCue("race", 100, 200, karaokeWord("a", 1), karaokeWord("b", 1)))
	const workers = 24
	indexes := make([]int, workers)
	oks := make([]bool, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			word, ok := b.WordAt("race", 150)
			indexes[idx] = word.Index
			oks[idx] = ok
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if !oks[i] || indexes[i] != 1 {
			t.Fatalf("worker %d = index %d ok %v, want index 1 true", i, indexes[i], oks[i])
		}
	}
	if got := b.CueCount(); got != 1 {
		t.Fatalf("cue count = %d, want 1", got)
	}
}
