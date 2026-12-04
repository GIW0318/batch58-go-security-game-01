package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-06"
)

func atlasConfig() impl.AtlasConfig {
	return impl.AtlasConfig{PageSize: 128, Padding: 4, MaxPages: 6}
}

func newPacker(t *testing.T, cfg impl.AtlasConfig) *impl.LightmapAtlasPacker {
	t.Helper()
	p, err := impl.NewLightmapAtlasPacker(cfg)
	if err != nil {
		t.Fatalf("NewLightmapAtlasPacker(%+v) failed: %v", cfg, err)
	}
	return p
}

func chart(id string, width, height, priority, revision int) impl.ChartRequest {
	return impl.ChartRequest{ID: id, Width: width, Height: height, Priority: priority, Revision: revision}
}

func mustPack(t *testing.T, p *impl.LightmapAtlasPacker, charts []impl.ChartRequest) []impl.Placement {
	t.Helper()
	placements, err := p.PackAll(charts)
	if err != nil {
		t.Fatalf("PackAll(%d charts) failed: %v", len(charts), err)
	}
	return placements
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.AtlasConfig{
		{PageSize: 0, Padding: 0, MaxPages: 2},
		{PageSize: 64, Padding: -1, MaxPages: 2},
		{PageSize: 64, Padding: 0, MaxPages: 0},
		{PageSize: 16, Padding: 8, MaxPages: 2},
	}
	for _, cfg := range cases {
		if _, err := impl.NewLightmapAtlasPacker(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewLightmapAtlasPacker(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestPackRejectsBlankIDAndDuplicates(t *testing.T) {
	p := newPacker(t, atlasConfig())
	if _, err := p.PackAll([]impl.ChartRequest{chart(" ", 10, 10, 0, 0)}); !errors.Is(err, impl.ErrInvalidChart) {
		t.Fatalf("blank id error = %v, want ErrInvalidChart", err)
	}
	dup := []impl.ChartRequest{chart("same", 10, 10, 0, 0), chart("same", 20, 20, 0, 0)}
	if _, err := p.PackAll(dup); !errors.Is(err, impl.ErrChartExists) {
		t.Fatalf("duplicate chart error = %v, want ErrChartExists", err)
	}
	if got := p.ChartCount(); got != 0 {
		t.Fatalf("chart count after rejected packs = %d, want 0", got)
	}
}

func TestPackRejectsNonPositiveDimensions(t *testing.T) {
	p := newPacker(t, atlasConfig())
	bad := []impl.ChartRequest{
		chart("zero-w", 0, 10, 0, 0),
		chart("zero-h", 10, 0, 0, 0),
		chart("negative", -5, 10, 0, 0),
		chart("negative-rev", 10, 10, 0, -1),
	}
	for _, c := range bad {
		if _, err := p.PackAll([]impl.ChartRequest{c}); !errors.Is(err, impl.ErrInvalidChart) {
			t.Fatalf("PackAll(%+v) error = %v, want ErrInvalidChart", c, err)
		}
	}
}

func TestPackRejectsChartLargerThanPage(t *testing.T) {
	p := newPacker(t, impl.AtlasConfig{PageSize: 64, Padding: 2, MaxPages: 2})
	if _, err := p.PackAll([]impl.ChartRequest{chart("wide", 61, 10, 0, 0)}); !errors.Is(err, impl.ErrChartTooLarge) {
		t.Fatalf("oversize width error = %v, want ErrChartTooLarge", err)
	}
	if _, err := p.PackAll([]impl.ChartRequest{chart("tall", 10, 61, 0, 0)}); !errors.Is(err, impl.ErrChartTooLarge) {
		t.Fatalf("oversize height error = %v, want ErrChartTooLarge", err)
	}
	if p.PageCount() != 0 {
		t.Fatalf("page count after oversize charts = %d, want 0", p.PageCount())
	}
}

func TestPackSingleChartUsesPadding(t *testing.T) {
	p := newPacker(t, atlasConfig())
	got := mustPack(t, p, []impl.ChartRequest{chart("solo", 20, 10, 0, 3)})
	if len(got) != 1 {
		t.Fatalf("placement count = %d, want 1", len(got))
	}
	placement := got[0]
	if placement.Page != 0 || placement.X != 4 || placement.Y != 4 || placement.Width != 20 || placement.Height != 10 {
		t.Fatalf("placement = %+v, want page 0 content at 4,4 sized 20x10", placement)
	}
	if placement.Revision != 3 {
		t.Fatalf("placement revision = %d, want 3", placement.Revision)
	}
	if p.PageCount() != 1 {
		t.Fatalf("page count = %d, want 1", p.PageCount())
	}
}

func TestPackOrdersByPriorityThenHeight(t *testing.T) {
	p := newPacker(t, atlasConfig())
	mustPack(t, p, []impl.ChartRequest{
		chart("low", 40, 40, 0, 1),
		chart("high-tall", 20, 50, 5, 2),
		chart("high-short", 20, 20, 5, 3),
	})
	highTall, ok := p.Placement("high-tall")
	if !ok || highTall.X != 4 || highTall.Y != 4 || highTall.Page != 0 {
		t.Fatalf("high-tall placement = %+v, %v; want page 0 content 4,4", highTall, ok)
	}
	highShort, ok := p.Placement("high-short")
	if !ok || highShort.X != 32 || highShort.Y != 4 {
		t.Fatalf("high-short placement = %+v, %v; want content 32,4", highShort, ok)
	}
	low, ok := p.Placement("low")
	if !ok || low.X != 60 || low.Y != 4 || low.Page != 0 {
		t.Fatalf("low placement = %+v, %v; want page 0 content 60,4", low, ok)
	}
}

func TestPackWrapsShelfAndPage(t *testing.T) {
	p := newPacker(t, impl.AtlasConfig{PageSize: 64, Padding: 2, MaxPages: 4})
	mustPack(t, p, []impl.ChartRequest{
		chart("big", 40, 40, 0, 1),
		chart("mid-a", 20, 20, 0, 2),
		chart("mid-b", 18, 18, 0, 3),
	})
	big, _ := p.Placement("big")
	if big.Page != 0 || big.X != 2 || big.Y != 2 {
		t.Fatalf("big placement = %+v, want page 0 content 2,2", big)
	}
	midA, _ := p.Placement("mid-a")
	if midA.Page != 1 || midA.X != 2 || midA.Y != 2 {
		t.Fatalf("mid-a placement = %+v, want page 1 content 2,2", midA)
	}
	midB, _ := p.Placement("mid-b")
	if midB.Page != 1 || midB.X != 26 || midB.Y != 2 {
		t.Fatalf("mid-b placement = %+v, want page 1 content 26,2", midB)
	}
	if p.PageCount() != 2 {
		t.Fatalf("page count = %d, want 2", p.PageCount())
	}
}

func TestPackRespectsPageBudgetAtomically(t *testing.T) {
	p := newPacker(t, impl.AtlasConfig{PageSize: 64, Padding: 2, MaxPages: 1})
	mustPack(t, p, []impl.ChartRequest{chart("old", 30, 30, 0, 1)})
	before, _ := p.Placement("old")
	_, err := p.PackAll([]impl.ChartRequest{chart("x", 40, 40, 0, 1), chart("y", 40, 40, 0, 2)})
	if !errors.Is(err, impl.ErrPageBudget) {
		t.Fatalf("page budget error = %v, want ErrPageBudget", err)
	}
	after, ok := p.Placement("old")
	if !ok || after != before || p.ChartCount() != 1 || p.PageCount() != 1 {
		t.Fatalf("state after rejected pack = %+v/%v count=%d pages=%d, want old state", after, ok, p.ChartCount(), p.PageCount())
	}
}

func TestPackEmptyClearsState(t *testing.T) {
	p := newPacker(t, atlasConfig())
	mustPack(t, p, []impl.ChartRequest{chart("gone", 20, 20, 0, 0)})
	got := mustPack(t, p, []impl.ChartRequest{})
	if len(got) != 0 {
		t.Fatalf("empty pack placements = %d, want 0", len(got))
	}
	if p.PageCount() != 0 || p.ChartCount() != 0 {
		t.Fatalf("after empty pack pages=%d charts=%d, want 0/0", p.PageCount(), p.ChartCount())
	}
	if _, ok := p.Placement("gone"); ok {
		t.Fatal("Placement(gone) survived empty pack")
	}
	if stats := p.Stats(); stats.Pages != 0 || stats.Charts != 0 {
		t.Fatalf("stats after empty pack = %+v, want zero", stats)
	}
}

func TestPlacementLookupAndChartCount(t *testing.T) {
	p := newPacker(t, atlasConfig())
	mustPack(t, p, []impl.ChartRequest{chart("one", 10, 10, 0, 0), chart("two", 20, 5, 0, 0)})
	one, ok := p.Placement("one")
	if !ok || one.ChartID != "one" {
		t.Fatalf("Placement(one) = %+v, %v", one, ok)
	}
	if _, ok := p.Placement("missing"); ok {
		t.Fatal("Placement(missing) = found, want missing")
	}
	if p.ChartCount() != 2 {
		t.Fatalf("chart count = %d, want 2", p.ChartCount())
	}
}

func TestPageUsageCountsCharts(t *testing.T) {
	p := newPacker(t, impl.AtlasConfig{PageSize: 64, Padding: 2, MaxPages: 4})
	mustPack(t, p, []impl.ChartRequest{
		chart("big", 40, 40, 0, 1),
		chart("mid-a", 20, 20, 0, 2),
		chart("mid-b", 18, 18, 0, 3),
	})
	usage0, err := p.PageUsage(0)
	if err != nil || usage0.Page != 0 || usage0.ChartCount != 1 {
		t.Fatalf("PageUsage(0) = %+v, %v; want one chart", usage0, err)
	}
	usage1, err := p.PageUsage(1)
	if err != nil || usage1.Page != 1 || usage1.ChartCount != 2 {
		t.Fatalf("PageUsage(1) = %+v, %v; want two charts", usage1, err)
	}
	if _, err := p.PageUsage(-1); !errors.Is(err, impl.ErrUnknownPage) {
		t.Fatalf("PageUsage(-1) error = %v, want ErrUnknownPage", err)
	}
	if _, err := p.PageUsage(9); !errors.Is(err, impl.ErrUnknownPage) {
		t.Fatalf("PageUsage(9) error = %v, want ErrUnknownPage", err)
	}
}

func TestVerifyAcceptsPackedAtlas(t *testing.T) {
	p := newPacker(t, atlasConfig())
	mustPack(t, p, []impl.ChartRequest{
		chart("a", 50, 50, 3, 1),
		chart("b", 30, 40, 2, 2),
		chart("c", 40, 20, 1, 3),
	})
	if err := p.Verify(); err != nil {
		t.Fatalf("Verify after pack failed: %v", err)
	}
	if p.PageCount() != 1 {
		t.Fatalf("page count = %d, want 1", p.PageCount())
	}
}

func TestSnapshotRestorePreservesPlacements(t *testing.T) {
	p := newPacker(t, atlasConfig())
	mustPack(t, p, []impl.ChartRequest{
		chart("keep-a", 40, 20, 4, 1),
		chart("keep-b", 20, 40, 3, 2),
		chart("keep-c", 20, 20, 1, 3),
	})
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPacker(t, impl.AtlasConfig{PageSize: 16, Padding: 0, MaxPages: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, id := range []string{"keep-a", "keep-b", "keep-c"} {
		want, _ := p.Placement(id)
		got, ok := restored.Placement(id)
		if !ok || got != want {
			t.Fatalf("restored Placement(%q) = %+v, %v; want %+v", id, got, ok, want)
		}
	}
	if restored.PageCount() != p.PageCount() || restored.ChartCount() != p.ChartCount() {
		t.Fatalf("restored counts pages=%d charts=%d, want %d/%d", restored.PageCount(), restored.ChartCount(), p.PageCount(), p.ChartCount())
	}
	if err := restored.Verify(); err != nil {
		t.Fatalf("restored Verify failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	p := newPacker(t, atlasConfig())
	mustPack(t, p, []impl.ChartRequest{chart("stable", 20, 20, 0, 1)})
	before, _ := p.Placement("stable")
	for _, bad := range [][]byte{nil, []byte("not-json"), []byte("{}")} {
		if err := p.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	after, ok := p.Placement("stable")
	if !ok || after != before || p.ChartCount() != 1 {
		t.Fatalf("state after bad restores = %+v/%v count=%d, want stable chart", after, ok, p.ChartCount())
	}
}

func TestConcurrentPackAllLeavesOneConsistentState(t *testing.T) {
	p := newPacker(t, impl.AtlasConfig{PageSize: 128, Padding: 2, MaxPages: 8})
	setA := []impl.ChartRequest{chart("a1", 20, 20, 2, 1), chart("a2", 30, 10, 1, 2)}
	setB := []impl.ChartRequest{chart("b1", 10, 10, 3, 1), chart("b2", 10, 30, 2, 2), chart("b3", 20, 20, 1, 3)}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			set := setA
			if i%2 == 1 {
				set = setB
			}
			_, err := p.PackAll(set)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent PackAll failed: %v", err)
		}
	}
	if err := p.Verify(); err != nil {
		t.Fatalf("Verify after concurrent packs failed: %v", err)
	}
	count := p.ChartCount()
	if count != len(setA) && count != len(setB) {
		t.Fatalf("chart count = %d, want %d or %d", count, len(setA), len(setB))
	}
	prefix := "a"
	if count == len(setB) {
		prefix = "b"
	}
	for _, id := range []string{"a1", "a2", "b1", "b2", "b3"} {
		_, ok := p.Placement(id)
		if ok && id[0:1] != prefix {
			t.Fatalf("mixed state: found %q while prefix is %q", id, prefix)
		}
	}
}
