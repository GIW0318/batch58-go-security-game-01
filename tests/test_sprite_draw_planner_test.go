package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-game-render-10"
)

func newSpritePlanner(runs, perRun, perFrame, pages int) *impl.SpriteDrawPlanner {
	return impl.NewSpriteDrawPlanner(impl.RunConfig{
		MaxRunsPerFrame:    runs,
		MaxSpritesPerRun:   perRun,
		MaxSpritesPerFrame: perFrame,
		MaxResidentPages:   pages,
	})
}

func testSprite(id string, layer, depth int, page, blend string) impl.Sprite {
	return impl.Sprite{ID: id, Layer: layer, Depth: depth, Page: page, Blend: blend}
}

func mustAcquirePage(t *testing.T, p *impl.SpriteDrawPlanner, page string) {
	t.Helper()
	if err := p.AcquirePage(page); err != nil {
		t.Fatalf("AcquirePage(%q) failed: %v", page, err)
	}
}

func mustSubmitSprite(t *testing.T, p *impl.SpriteDrawPlanner, s impl.Sprite) {
	t.Helper()
	if err := p.Submit(s); err != nil {
		t.Fatalf("Submit(%q) failed: %v", s.ID, err)
	}
}

func TestAcquirePageValidatesAndIsIdempotent(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	if err := p.AcquirePage(" "); !errors.Is(err, impl.ErrInvalidSprite) {
		t.Fatalf("blank page error = %v, want ErrInvalidSprite", err)
	}
	mustAcquirePage(t, p, "atlas-a")
	mustAcquirePage(t, p, "atlas-a")
	pages := p.ResidentPages()
	if len(pages) != 1 || pages[0] != "atlas-a" {
		t.Fatalf("resident pages = %v, want [atlas-a]", pages)
	}
	if got := p.Stats().ResidentPages; got != 1 {
		t.Fatalf("stats resident pages = %d, want 1", got)
	}
}

func TestAcquirePageBudget(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 2)
	mustAcquirePage(t, p, "atlas-b")
	mustAcquirePage(t, p, "atlas-a")
	if err := p.AcquirePage("atlas-c"); !errors.Is(err, impl.ErrPageBudget) {
		t.Fatalf("page budget error = %v, want ErrPageBudget", err)
	}
	pages := p.ResidentPages()
	if len(pages) != 2 || pages[0] != "atlas-a" || pages[1] != "atlas-b" {
		t.Fatalf("resident pages at budget = %v, want sorted [atlas-a atlas-b]", pages)
	}
}

func TestSubmitRejectsUnknownPage(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	err := p.Submit(testSprite("s1", 0, 1, "atlas-missing", impl.BlendOpaque))
	if !errors.Is(err, impl.ErrPageMissing) {
		t.Fatalf("unknown page error = %v, want ErrPageMissing", err)
	}
	if got := p.Stats().Sprites; got != 0 {
		t.Fatalf("submitted sprites after rejection = %d, want 0", got)
	}
}

func TestSubmitRejectsInvalidSprite(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	cases := []impl.Sprite{
		testSprite("", 0, 1, "atlas-a", impl.BlendOpaque),
		testSprite("s1", 0, 1, " ", impl.BlendOpaque),
		testSprite("s2", 0, 1, "atlas-a", "additive"),
		testSprite("s3", -1, 1, "atlas-a", impl.BlendOpaque),
		testSprite("s4", 0, -1, "atlas-a", impl.BlendOpaque),
	}
	for i, s := range cases {
		if err := p.Submit(s); !errors.Is(err, impl.ErrInvalidSprite) {
			t.Fatalf("case %d: Submit error = %v, want ErrInvalidSprite", i, err)
		}
	}
	if got := p.Stats().Sprites; got != 0 {
		t.Fatalf("submitted sprites after invalid input = %d, want 0", got)
	}
}

func TestSubmitRejectsDuplicateID(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	mustSubmitSprite(t, p, testSprite("s1", 0, 1, "atlas-a", impl.BlendOpaque))
	if err := p.Submit(testSprite("s1", 0, 2, "atlas-a", impl.BlendOpaque)); !errors.Is(err, impl.ErrSpriteExists) {
		t.Fatalf("duplicate sprite error = %v, want ErrSpriteExists", err)
	}
	if got := p.Stats().Sprites; got != 1 {
		t.Fatalf("submitted sprites = %d, want 1", got)
	}
}

func TestSubmitFrameBudget(t *testing.T) {
	p := newSpritePlanner(8, 4, 3, 4)
	mustAcquirePage(t, p, "atlas-a")
	for i := 0; i < 3; i++ {
		mustSubmitSprite(t, p, testSprite(string(rune('a'+i)), 0, i+1, "atlas-a", impl.BlendOpaque))
	}
	if err := p.Submit(testSprite("overflow", 0, 9, "atlas-a", impl.BlendOpaque)); !errors.Is(err, impl.ErrSpriteBudget) {
		t.Fatalf("frame sprite budget error = %v, want ErrSpriteBudget", err)
	}
	if got := p.Stats().Sprites; got != 3 {
		t.Fatalf("submitted sprites at budget = %d, want 3", got)
	}
}

func TestPlanSortsByLayerThenDepth(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	for _, page := range []string{"pa", "pb", "pc", "pd"} {
		mustAcquirePage(t, p, page)
	}
	mustSubmitSprite(t, p, testSprite("a", 1, 10, "pa", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("b", 0, 5, "pb", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("c", 0, 2, "pc", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("d", 1, 3, "pd", impl.BlendOpaque))
	runs, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(runs) != 4 {
		t.Fatalf("runs = %d, want 4", len(runs))
	}
	want := []string{"c", "b", "d", "a"}
	for i, id := range want {
		if runs[i].Index != i {
			t.Fatalf("run[%d] index = %d, want %d", i, runs[i].Index, i)
		}
		if len(runs[i].Sprites) != 1 || runs[i].Sprites[0] != id {
			t.Fatalf("run[%d] sprites = %v, want [%s]", i, runs[i].Sprites, id)
		}
	}
}

func TestPlanMergesAdjacentSameState(t *testing.T) {
	p := newSpritePlanner(8, 8, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	for i, id := range []string{"s4", "s1", "s3", "s2"} {
		mustSubmitSprite(t, p, testSprite(id, 0, []int{4, 1, 3, 2}[i], "atlas-a", impl.BlendOpaque))
	}
	runs, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1 merged run", len(runs))
	}
	want := []string{"s1", "s2", "s3", "s4"}
	for i, id := range want {
		if runs[0].Sprites[i] != id {
			t.Fatalf("merged run[%d] = %q, want %q", i, runs[0].Sprites[i], id)
		}
	}
	if runs[0].Page != "atlas-a" || runs[0].Blend != impl.BlendOpaque {
		t.Fatalf("merged run state = %+v, want atlas-a/opaque", runs[0])
	}
}

func TestPlanSplitsOnPageChange(t *testing.T) {
	p := newSpritePlanner(8, 8, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	mustAcquirePage(t, p, "atlas-b")
	mustSubmitSprite(t, p, testSprite("a1", 0, 1, "atlas-a", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("a2", 0, 2, "atlas-a", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("b1", 0, 3, "atlas-b", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("a3", 0, 4, "atlas-a", impl.BlendOpaque))
	runs, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("runs = %d, want 3", len(runs))
	}
	if len(runs[0].Sprites) != 2 || runs[0].Page != "atlas-a" {
		t.Fatalf("run0 = %+v, want two sprites on atlas-a", runs[0])
	}
	if len(runs[1].Sprites) != 1 || runs[1].Page != "atlas-b" {
		t.Fatalf("run1 = %+v, want one sprite on atlas-b", runs[1])
	}
	if len(runs[2].Sprites) != 1 || runs[2].Page != "atlas-a" {
		t.Fatalf("run2 = %+v, want one sprite on atlas-a", runs[2])
	}
}

func TestPlanSplitsOnBlendChange(t *testing.T) {
	p := newSpritePlanner(8, 8, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	mustSubmitSprite(t, p, testSprite("o1", 0, 1, "atlas-a", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("o2", 0, 2, "atlas-a", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("a1", 0, 3, "atlas-a", impl.BlendAlpha))
	runs, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if runs[0].Blend != impl.BlendOpaque || len(runs[0].Sprites) != 2 {
		t.Fatalf("run0 = %+v, want two opaque sprites", runs[0])
	}
	if runs[1].Blend != impl.BlendAlpha || len(runs[1].Sprites) != 1 {
		t.Fatalf("run1 = %+v, want one alpha sprite", runs[1])
	}
}

func TestPlanRespectsSpritesPerRun(t *testing.T) {
	p := newSpritePlanner(8, 2, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	for i := 0; i < 5; i++ {
		mustSubmitSprite(t, p, testSprite(string(rune('a'+i)), 0, i+1, "atlas-a", impl.BlendOpaque))
	}
	runs, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("runs = %d, want 3", len(runs))
	}
	if len(runs[0].Sprites) != 2 || len(runs[1].Sprites) != 2 || len(runs[2].Sprites) != 1 {
		t.Fatalf("run sizes = %d/%d/%d, want 2/2/1", len(runs[0].Sprites), len(runs[1].Sprites), len(runs[2].Sprites))
	}
}

func TestPlanRunBudgetKeepsPreviousPlan(t *testing.T) {
	p := newSpritePlanner(3, 8, 16, 4)
	for _, page := range []string{"pa", "pb", "pc", "pd"} {
		mustAcquirePage(t, p, page)
	}
	mustSubmitSprite(t, p, testSprite("a", 0, 1, "pa", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("b", 0, 2, "pb", impl.BlendOpaque))
	first, err := p.Plan()
	if err != nil || len(first) != 2 {
		t.Fatalf("first Plan = %v, %v; want two runs", first, err)
	}
	mustSubmitSprite(t, p, testSprite("c", 0, 3, "pc", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("d", 0, 4, "pd", impl.BlendOpaque))
	if _, err := p.Plan(); !errors.Is(err, impl.ErrRunBudget) {
		t.Fatalf("run budget error = %v, want ErrRunBudget", err)
	}
	last, ok := p.Runs()
	if !ok || len(last) != 2 || last[0].Page != "pa" || last[1].Page != "pb" {
		t.Fatalf("Runs after failed plan = %+v, %v; want previous pa/pb plan", last, ok)
	}
	if stats := p.Stats(); stats.Runs != 2 || stats.Sprites != 4 {
		t.Fatalf("stats after failed plan = %+v, want 2 runs over 4 sprites", stats)
	}
}

func TestReleasePageRefusesInUse(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	mustAcquirePage(t, p, "atlas-b")
	mustSubmitSprite(t, p, testSprite("s1", 0, 1, "atlas-a", impl.BlendOpaque))
	if err := p.ReleasePage("atlas-a"); !errors.Is(err, impl.ErrPageInUse) {
		t.Fatalf("release in-use page error = %v, want ErrPageInUse", err)
	}
	if err := p.ReleasePage("atlas-b"); err != nil {
		t.Fatalf("release idle page failed: %v", err)
	}
	if err := p.ReleasePage("atlas-b"); !errors.Is(err, impl.ErrPageMissing) {
		t.Fatalf("release missing page error = %v, want ErrPageMissing", err)
	}
	pages := p.ResidentPages()
	if len(pages) != 1 || pages[0] != "atlas-a" {
		t.Fatalf("resident pages = %v, want [atlas-a]", pages)
	}
}

func TestResetFrameKeepsResidency(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	mustSubmitSprite(t, p, testSprite("s1", 0, 1, "atlas-a", impl.BlendOpaque))
	if _, err := p.Plan(); err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	p.ResetFrame()
	stats := p.Stats()
	if stats.Sprites != 0 || stats.Runs != 0 || stats.Planned || stats.ResidentPages != 1 {
		t.Fatalf("stats after reset = %+v, want empty frame with one resident page", stats)
	}
	if _, ok := p.Runs(); ok {
		t.Fatal("Runs() = planned after reset, want no plan")
	}
	if pages := p.ResidentPages(); len(pages) != 1 || pages[0] != "atlas-a" {
		t.Fatalf("resident pages after reset = %v, want [atlas-a]", pages)
	}
}

func TestSnapshotRestorePreservesFrame(t *testing.T) {
	p := newSpritePlanner(8, 4, 16, 4)
	mustAcquirePage(t, p, "atlas-a")
	mustAcquirePage(t, p, "atlas-b")
	mustSubmitSprite(t, p, testSprite("a1", 0, 2, "atlas-a", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("a2", 0, 1, "atlas-a", impl.BlendOpaque))
	mustSubmitSprite(t, p, testSprite("b1", 1, 1, "atlas-b", impl.BlendAlpha))
	if _, err := p.Plan(); err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSpritePlanner(8, 4, 16, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	runs, err := restored.Plan()
	if err != nil {
		t.Fatalf("Plan after restore failed: %v", err)
	}
	if len(runs) != 2 || runs[0].Page != "atlas-a" || runs[1].Page != "atlas-b" {
		t.Fatalf("restored runs = %+v, want atlas-a then atlas-b", runs)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := restored.Stats(); stats.Sprites != 3 {
		t.Fatalf("sprites after bad restore = %d, want 3", stats.Sprites)
	}
}
