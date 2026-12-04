package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-08"
)

func newLayerBudget() *impl.OitLayerBudget {
	return impl.NewOitLayerBudget(impl.OitConfig{
		MaxLayersPerPixel:    8,
		MaxFragmentsPerFrame: 64,
		Width:                8,
		Height:               8,
	})
}

func sampleFragment(frameID, seq uint64, x, y int, depth float64) impl.Fragment {
	return impl.Fragment{
		FrameID: frameID,
		Seq:     seq,
		X:       x,
		Y:       y,
		Depth:   depth,
		Color:   [4]float64{0.25, 0.5, 0.75, 1},
	}
}

func mustSeal(t *testing.T, b *impl.OitLayerBudget) impl.FrameStats {
	t.Helper()
	stats, err := b.SealFrame()
	if err != nil {
		t.Fatalf("SealFrame failed: %v", err)
	}
	return stats
}

func TestBeginFrameValidatesConfigAndOrder(t *testing.T) {
	bad := impl.NewOitLayerBudget(impl.OitConfig{Width: 0, Height: 8, MaxLayersPerPixel: 2, MaxFragmentsPerFrame: 8})
	if err := bad.BeginFrame(1); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero-width config error = %v, want ErrBadConfig", err)
	}
	b := newLayerBudget()
	if err := b.BeginFrame(10); err != nil {
		t.Fatalf("BeginFrame(10) failed: %v", err)
	}
	if err := b.BeginFrame(11); !errors.Is(err, impl.ErrFrameOpen) {
		t.Fatalf("second BeginFrame error = %v, want ErrFrameOpen", err)
	}
	if _, err := b.SealFrame(); err != nil {
		t.Fatalf("SealFrame failed: %v", err)
	}
	if err := b.BeginFrame(10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("reused frame id error = %v, want ErrFrameOrder", err)
	}
	if err := b.BeginFrame(11); err != nil {
		t.Fatalf("BeginFrame(11) after seal failed: %v", err)
	}
}

func TestSubmitRequiresOpenFrameAndMatchingID(t *testing.T) {
	b := newLayerBudget()
	if err := b.Submit(sampleFragment(1, 1, 0, 0, 1)); !errors.Is(err, impl.ErrNoOpenFrame) {
		t.Fatalf("submit without frame error = %v, want ErrNoOpenFrame", err)
	}
	if err := b.BeginFrame(5); err != nil {
		t.Fatalf("BeginFrame(5) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(4, 1, 0, 0, 1)); !errors.Is(err, impl.ErrFrameMismatch) {
		t.Fatalf("mismatched frame error = %v, want ErrFrameMismatch", err)
	}
	if err := b.Submit(sampleFragment(5, 1, 0, 0, 1)); err != nil {
		t.Fatalf("matching frame submit failed: %v", err)
	}
}

func TestSubmitRejectsInvalidFragment(t *testing.T) {
	b := newLayerBudget()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 1, -1, 0, 1)); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("negative x error = %v, want ErrOutOfBounds", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 8, 0, 1)); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("x at width error = %v, want ErrOutOfBounds", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 0, -1, 1)); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("negative y error = %v, want ErrOutOfBounds", err)
	}
	nanDepth := sampleFragment(1, 1, 0, 0, math.NaN())
	if err := b.Submit(nanDepth); !errors.Is(err, impl.ErrBadFragment) {
		t.Fatalf("NaN depth error = %v, want ErrBadFragment", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 0, 0, -0.5)); !errors.Is(err, impl.ErrBadFragment) {
		t.Fatalf("negative depth error = %v, want ErrBadFragment", err)
	}
	wideColor := sampleFragment(1, 1, 0, 0, 1)
	wideColor.Color[0] = 1.5
	if err := b.Submit(wideColor); !errors.Is(err, impl.ErrBadFragment) {
		t.Fatalf("color above one error = %v, want ErrBadFragment", err)
	}
	nanColor := sampleFragment(1, 1, 0, 0, 1)
	nanColor.Color[1] = math.NaN()
	if err := b.Submit(nanColor); !errors.Is(err, impl.ErrBadFragment) {
		t.Fatalf("NaN color error = %v, want ErrBadFragment", err)
	}
	if err := b.Submit(sampleFragment(1, 0, 0, 0, 1)); !errors.Is(err, impl.ErrBadFragment) {
		t.Fatalf("zero sequence error = %v, want ErrBadFragment", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 0, 0, 1)); err != nil {
		t.Fatalf("valid fragment after rejections failed: %v", err)
	}
}

func TestSealOrdersLayersByDepthThenSequence(t *testing.T) {
	b := newLayerBudget()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	mustSubmit := func(f impl.Fragment) {
		t.Helper()
		if err := b.Submit(f); err != nil {
			t.Fatalf("Submit(seq=%d) failed: %v", f.Seq, err)
		}
	}
	mustSubmit(sampleFragment(1, 1, 2, 2, 5))
	mustSubmit(sampleFragment(1, 2, 2, 2, 1))
	mustSubmit(sampleFragment(1, 3, 2, 2, 3))
	mustSubmit(sampleFragment(1, 9, 1, 1, 2))
	mustSubmit(sampleFragment(1, 4, 1, 1, 2))
	mustSeal(t, b)

	got, ok := b.Resolve(2, 2)
	if !ok {
		t.Fatal("Resolve(2,2) not found")
	}
	wantDepth := []float64{1, 3, 5}
	wantSeq := []uint64{2, 3, 1}
	if len(got.Layers) != 3 {
		t.Fatalf("layer count = %d, want 3", len(got.Layers))
	}
	for i := range wantDepth {
		if got.Layers[i].Depth != wantDepth[i] || got.Layers[i].Seq != wantSeq[i] {
			t.Fatalf("layer %d = depth %v seq %d, want depth %v seq %d", i, got.Layers[i].Depth, got.Layers[i].Seq, wantDepth[i], wantSeq[i])
		}
	}
	equalDepth, ok := b.Resolve(1, 1)
	if !ok || len(equalDepth.Layers) != 2 {
		t.Fatalf("Resolve(1,1) = %+v, %v; want two layers", equalDepth, ok)
	}
	if equalDepth.Layers[0].Seq != 4 || equalDepth.Layers[1].Seq != 9 {
		t.Fatalf("equal depth order = %d,%d; want 4,9", equalDepth.Layers[0].Seq, equalDepth.Layers[1].Seq)
	}
	if got := b.PixelCount(); got != 2 {
		t.Fatalf("pixel count = %d, want 2", got)
	}
}

func TestPerPixelCapMergesFarthestLayers(t *testing.T) {
	b := impl.NewOitLayerBudget(impl.OitConfig{
		MaxLayersPerPixel:    2,
		MaxFragmentsPerFrame: 32,
		Width:                4,
		Height:               4,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	for i := 1; i <= 4; i++ {
		if err := b.Submit(sampleFragment(1, uint64(i), 0, 0, float64(i))); err != nil {
			t.Fatalf("Submit(depth=%d) failed: %v", i, err)
		}
	}
	mustSeal(t, b)
	got, ok := b.Resolve(0, 0)
	if !ok {
		t.Fatal("Resolve(0,0) not found")
	}
	if len(got.Layers) != 3 {
		t.Fatalf("layer count = %d, want 3 (two exact plus one merged)", len(got.Layers))
	}
	if got.Layers[0].Depth != 1 || got.Layers[1].Depth != 2 {
		t.Fatalf("retained depths = %v,%v; want 1,2", got.Layers[0].Depth, got.Layers[1].Depth)
	}
	if !got.Layers[2].Merged {
		t.Fatalf("last layer = %+v, want merged", got.Layers[2])
	}
	if got.Overflow != 2 {
		t.Fatalf("overflow count = %d, want 2", got.Overflow)
	}
}

func TestFrameBudgetAbortsFrameAtomically(t *testing.T) {
	b := impl.NewOitLayerBudget(impl.OitConfig{
		MaxLayersPerPixel:    8,
		MaxFragmentsPerFrame: 2,
		Width:                4,
		Height:               4,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 0, 0, 1)); err != nil {
		t.Fatalf("Submit(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 2, 0, 0, 2)); err != nil {
		t.Fatalf("Submit(2) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 3, 0, 0, 3)); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("over budget error = %v, want ErrFrameBudget", err)
	}
	if err := b.Submit(sampleFragment(1, 4, 0, 0, 4)); !errors.Is(err, impl.ErrFrameAborted) {
		t.Fatalf("submit after abort error = %v, want ErrFrameAborted", err)
	}
	if _, err := b.SealFrame(); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("seal after abort error = %v, want ErrFrameBudget", err)
	}
	if _, ok := b.Resolve(0, 0); ok {
		t.Fatal("Resolve(0,0) found committed layers after aborted frame")
	}
	if got := b.PixelCount(); got != 0 {
		t.Fatalf("pixel count after aborted frame = %d, want 0", got)
	}
	if b.FrameOpen() {
		t.Fatal("frame still open after aborted seal")
	}
	if got := b.Stats().FramesAborted; got != 1 {
		t.Fatalf("aborted frames = %d, want 1", got)
	}
	if err := b.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) after abort failed: %v", err)
	}
}

func TestAbortFrameDiscardsStaging(t *testing.T) {
	b := newLayerBudget()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	for i := 1; i <= 3; i++ {
		if err := b.Submit(sampleFragment(1, uint64(i), i-1, 0, float64(i))); err != nil {
			t.Fatalf("Submit(%d) failed: %v", i, err)
		}
	}
	if got := b.AbortFrame(); got != 3 {
		t.Fatalf("AbortFrame = %d, want 3", got)
	}
	if b.FrameOpen() {
		t.Fatal("frame still open after AbortFrame")
	}
	if _, ok := b.Resolve(0, 0); ok {
		t.Fatal("Resolve(0,0) found staging after abort")
	}
	if got := b.Stats().FramesAborted; got != 1 {
		t.Fatalf("aborted frames = %d, want 1", got)
	}
	if _, err := b.SealFrame(); !errors.Is(err, impl.ErrNoOpenFrame) {
		t.Fatalf("seal after abort error = %v, want ErrNoOpenFrame", err)
	}
}

func TestStatsAccumulateAcrossFrames(t *testing.T) {
	b := newLayerBudget()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	for i := 1; i <= 3; i++ {
		if err := b.Submit(sampleFragment(1, uint64(i), i, 0, 1)); err != nil {
			t.Fatalf("frame 1 submit %d failed: %v", i, err)
		}
	}
	mustSeal(t, b)
	if err := b.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) failed: %v", err)
	}
	for i := 1; i <= 2; i++ {
		if err := b.Submit(sampleFragment(2, uint64(i), i, 1, 1)); err != nil {
			t.Fatalf("frame 2 submit %d failed: %v", i, err)
		}
	}
	mustSeal(t, b)
	stats := b.Stats()
	if stats.FramesSealed != 2 || stats.FragmentsAccepted != 5 || stats.FragmentsMerged != 0 {
		t.Fatalf("stats = %+v, want 2 sealed / 5 accepted / 0 merged", stats)
	}
}

func TestResolveReportsMissingPixels(t *testing.T) {
	b := newLayerBudget()
	if _, ok := b.Resolve(0, 0); ok {
		t.Fatal("Resolve(0,0) found layers before any frame")
	}
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 1, 1, 1)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	mustSeal(t, b)
	if _, ok := b.Resolve(1, 1); !ok {
		t.Fatal("Resolve(1,1) not found")
	}
	if _, ok := b.Resolve(0, 0); ok {
		t.Fatal("Resolve(0,0) found an untouched pixel")
	}
	if _, ok := b.Resolve(-1, 0); ok {
		t.Fatal("Resolve(-1,0) found an out-of-bounds pixel")
	}
	if _, ok := b.Resolve(8, 0); ok {
		t.Fatal("Resolve(8,0) found an out-of-bounds pixel")
	}
	if got := b.PixelCount(); got != 1 {
		t.Fatalf("pixel count = %d, want 1", got)
	}
}

func TestSnapshotRestoreSealedPixels(t *testing.T) {
	b := newLayerBudget()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 1, 1, 3)); err != nil {
		t.Fatalf("Submit(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 2, 1, 1, 1)); err != nil {
		t.Fatalf("Submit(2) failed: %v", err)
	}
	mustSeal(t, b)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOitLayerBudget(impl.OitConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, ok := restored.Resolve(1, 1)
	if !ok || len(got.Layers) != 2 {
		t.Fatalf("restored resolve = %+v, %v; want two layers", got, ok)
	}
	if got.Layers[0].Depth != 1 || got.Layers[1].Depth != 3 {
		t.Fatalf("restored depths = %v,%v; want 1,3", got.Layers[0].Depth, got.Layers[1].Depth)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Resolve(1, 1); !ok {
		t.Fatal("restore failure cleared the previous state")
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestResetClearsState(t *testing.T) {
	b := newLayerBudget()
	if err := b.BeginFrame(3); err != nil {
		t.Fatalf("BeginFrame(3) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(3, 1, 0, 0, 1)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	mustSeal(t, b)
	b.Reset()
	if got := b.PixelCount(); got != 0 {
		t.Fatalf("pixel count after reset = %d, want 0", got)
	}
	if b.FrameOpen() {
		t.Fatal("frame still open after reset")
	}
	if _, ok := b.Resolve(0, 0); ok {
		t.Fatal("Resolve(0,0) found layers after reset")
	}
	if stats := b.Stats(); stats != (impl.OitStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) after reset failed: %v", err)
	}
}

func TestConcurrentSubmitsAreAtomic(t *testing.T) {
	b := impl.NewOitLayerBudget(impl.OitConfig{
		MaxLayersPerPixel:    32,
		MaxFragmentsPerFrame: 64,
		Width:                4,
		Height:               4,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			errs <- b.Submit(sampleFragment(1, uint64(seq), 0, 0, float64(seq)))
		}(i + 1)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent submit failed: %v", err)
		}
	}
	stats := mustSeal(t, b)
	if stats.Accepted != workers {
		t.Fatalf("accepted fragments = %d, want %d", stats.Accepted, workers)
	}
	got, ok := b.Resolve(0, 0)
	if !ok || len(got.Layers) != workers {
		t.Fatalf("resolved layer count = %d, %v; want %d", len(got.Layers), ok, workers)
	}
}

func TestPerPixelCapAppliesAcrossFrames(t *testing.T) {
	b := impl.NewOitLayerBudget(impl.OitConfig{
		MaxLayersPerPixel:    1,
		MaxFragmentsPerFrame: 8,
		Width:                4,
		Height:               4,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(1, 1, 0, 0, 5)); err != nil {
		t.Fatalf("Submit(1) failed: %v", err)
	}
	mustSeal(t, b)
	if err := b.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) failed: %v", err)
	}
	if err := b.Submit(sampleFragment(2, 1, 0, 0, 1)); err != nil {
		t.Fatalf("Submit(2) failed: %v", err)
	}
	mustSeal(t, b)
	got, ok := b.Resolve(0, 0)
	if !ok || len(got.Layers) != 2 {
		t.Fatalf("Resolve(0,0) = %+v, %v; want exact layer plus merged", got, ok)
	}
	if got.Layers[0].Depth != 1 || got.Layers[0].Merged {
		t.Fatalf("nearest layer = %+v, want depth 1 exact", got.Layers[0])
	}
	if !got.Layers[1].Merged || got.Overflow != 1 {
		t.Fatalf("merged tail = %+v overflow=%d, want merged with overflow 1", got.Layers[1], got.Overflow)
	}
}

func TestSealWithoutOpenFrame(t *testing.T) {
	b := newLayerBudget()
	if _, err := b.SealFrame(); !errors.Is(err, impl.ErrNoOpenFrame) {
		t.Fatalf("seal without frame error = %v, want ErrNoOpenFrame", err)
	}
	if got := b.AbortFrame(); got != 0 {
		t.Fatalf("AbortFrame without frame = %d, want 0", got)
	}
	if err := b.BeginFrame(7); err != nil {
		t.Fatalf("BeginFrame(7) failed: %v", err)
	}
	if _, err := b.SealFrame(); err != nil {
		t.Fatalf("empty seal failed: %v", err)
	}
	if err := b.BeginFrame(8); err != nil {
		t.Fatalf("BeginFrame(8) failed: %v", err)
	}
}

func TestFrameStatsReportOverflowPixels(t *testing.T) {
	b := impl.NewOitLayerBudget(impl.OitConfig{
		MaxLayersPerPixel:    1,
		MaxFragmentsPerFrame: 16,
		Width:                4,
		Height:               4,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	for i := 1; i <= 3; i++ {
		if err := b.Submit(sampleFragment(1, uint64(i), 0, 0, float64(i))); err != nil {
			t.Fatalf("Submit(pixel 0,0 %d) failed: %v", i, err)
		}
	}
	if err := b.Submit(sampleFragment(1, 4, 1, 1, 1)); err != nil {
		t.Fatalf("Submit(pixel 1,1) failed: %v", err)
	}
	stats, err := b.SealFrame()
	if err != nil {
		t.Fatalf("SealFrame failed: %v", err)
	}
	if stats.Accepted != 4 || stats.OverflowPixels != 1 {
		t.Fatalf("frame stats = %+v, want accepted 4 overflow pixels 1", stats)
	}
	got, ok := b.Resolve(1, 1)
	if !ok || len(got.Layers) != 1 || got.Layers[0].Merged {
		t.Fatalf("single-layer pixel = %+v, %v; want one exact layer", got, ok)
	}
}
