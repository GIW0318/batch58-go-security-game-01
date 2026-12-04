package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-04"
)

func newPalette() *impl.SkinPaletteAllocator {
	return impl.NewSkinPaletteAllocator(impl.PaletteConfig{
		SlotCount:         10,
		MaxWritesPerFrame: 10,
		MaxBonesPerDraw:   6,
	})
}

func mustBeginFrame(t *testing.T, a *impl.SkinPaletteAllocator, frame int) {
	t.Helper()
	if err := a.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustAllocate(t *testing.T, a *impl.SkinPaletteAllocator, drawID string, bones ...string) impl.PaletteAllocation {
	t.Helper()
	alloc, err := a.Allocate(impl.DrawRequest{DrawID: drawID, Bones: bones})
	if err != nil {
		t.Fatalf("Allocate(%q) failed: %v", drawID, err)
	}
	return alloc
}

func TestBeginFrameEnforcesStrictOrder(t *testing.T) {
	a := newPalette()
	if err := a.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame zero error = %v, want ErrFrameOrder", err)
	}
	mustBeginFrame(t, a, 1)
	if err := a.BeginFrame(2); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("second begin error = %v, want ErrFrameActive", err)
	}
	if _, err := a.EndFrame(); err != nil {
		t.Fatalf("EndFrame failed: %v", err)
	}
	if err := a.BeginFrame(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame gap error = %v, want ErrFrameOrder", err)
	}
	mustBeginFrame(t, a, 2)
	if got := a.FrameNumber(); got != 2 {
		t.Fatalf("frame number = %d, want 2", got)
	}
}

func TestAllocateRequiresActiveFrame(t *testing.T) {
	a := newPalette()
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-a", Bones: []string{"b1"}}); !errors.Is(err, impl.ErrFrameNotActive) {
		t.Fatalf("allocate before begin error = %v, want ErrFrameNotActive", err)
	}
	mustBeginFrame(t, a, 1)
	if _, err := a.EndFrame(); err != nil {
		t.Fatalf("EndFrame failed: %v", err)
	}
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-a", Bones: []string{"b1"}}); !errors.Is(err, impl.ErrFrameNotActive) {
		t.Fatalf("allocate after end error = %v, want ErrFrameNotActive", err)
	}
}

func TestAllocateAssignsContiguousBlock(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	alloc := mustAllocate(t, a, "draw-a", "b1", "b2", "b3")
	if alloc.Base != 0 || alloc.Count != 3 || alloc.Shared || alloc.Writes != 3 {
		t.Fatalf("allocation = %+v, want base 0 count 3 writes 3", alloc)
	}
	if got := a.UsedSlots(); got != 3 {
		t.Fatalf("used slots = %d, want 3", got)
	}
	if got := a.Writes(); got != 3 {
		t.Fatalf("writes = %d, want 3", got)
	}
}

func TestAllocateSharesIdenticalSequence(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	first := mustAllocate(t, a, "draw-a", "b1", "b2", "b3")
	second := mustAllocate(t, a, "draw-b", "b1", "b2", "b3")
	if !second.Shared || second.Base != first.Base || second.Count != 3 || second.Writes != 0 {
		t.Fatalf("shared allocation = %+v, want base %d count 3 no writes", second, first.Base)
	}
	if got := a.UsedSlots(); got != 3 {
		t.Fatalf("used slots = %d, want 3", got)
	}
	if got := a.Writes(); got != 3 {
		t.Fatalf("writes = %d, want 3", got)
	}
}

func TestAllocateDifferentOrderGetsNewBlock(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2", "b3")
	reordered := mustAllocate(t, a, "draw-b", "b3", "b2", "b1")
	if reordered.Shared || reordered.Base != 3 || reordered.Count != 3 || reordered.Writes != 3 {
		t.Fatalf("reordered allocation = %+v, want new block at 3 with 3 writes", reordered)
	}
	if got := a.UsedSlots(); got != 6 {
		t.Fatalf("used slots = %d, want 6", got)
	}
	if got := a.Writes(); got != 6 {
		t.Fatalf("writes = %d, want 6", got)
	}
}

func TestAllocateRejectsOverWriteBudget(t *testing.T) {
	a := impl.NewSkinPaletteAllocator(impl.PaletteConfig{SlotCount: 10, MaxWritesPerFrame: 4, MaxBonesPerDraw: 6})
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2", "b3")
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-b", Bones: []string{"b4", "b5"}}); !errors.Is(err, impl.ErrWriteBudget) {
		t.Fatalf("write budget error = %v, want ErrWriteBudget", err)
	}
	if got := a.UsedSlots(); got != 3 {
		t.Fatalf("used slots after rejected draw = %d, want 3", got)
	}
	if _, ok := a.Allocation("draw-b"); ok {
		t.Fatal("rejected draw received an allocation")
	}
}

func TestAllocateRejectsWhenPaletteFull(t *testing.T) {
	a := impl.NewSkinPaletteAllocator(impl.PaletteConfig{SlotCount: 4, MaxWritesPerFrame: 10, MaxBonesPerDraw: 6})
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2", "b3")
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-b", Bones: []string{"b4", "b5"}}); !errors.Is(err, impl.ErrPaletteFull) {
		t.Fatalf("palette full error = %v, want ErrPaletteFull", err)
	}
	if got := a.UsedSlots(); got != 3 {
		t.Fatalf("used slots = %d, want 3", got)
	}
}

func TestAllocateRejectsInvalidAndOversizedDraw(t *testing.T) {
	a := impl.NewSkinPaletteAllocator(impl.PaletteConfig{SlotCount: 10, MaxWritesPerFrame: 10, MaxBonesPerDraw: 2})
	mustBeginFrame(t, a, 1)
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "", Bones: []string{"b1"}}); !errors.Is(err, impl.ErrInvalidDraw) {
		t.Fatalf("blank draw id error = %v, want ErrInvalidDraw", err)
	}
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-a"}); !errors.Is(err, impl.ErrInvalidDraw) {
		t.Fatalf("empty bones error = %v, want ErrInvalidDraw", err)
	}
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-a", Bones: []string{"b1", "b2", "b3"}}); !errors.Is(err, impl.ErrDrawTooLarge) {
		t.Fatalf("oversized draw error = %v, want ErrDrawTooLarge", err)
	}
	if got := a.UsedSlots(); got != 0 {
		t.Fatalf("used slots = %d, want 0", got)
	}
}

func TestAllocateRejectsDuplicateDrawID(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2")
	if _, err := a.Allocate(impl.DrawRequest{DrawID: "draw-a", Bones: []string{"b2", "b1"}}); !errors.Is(err, impl.ErrDrawExists) {
		t.Fatalf("duplicate draw error = %v, want ErrDrawExists", err)
	}
	if got := a.UsedSlots(); got != 2 {
		t.Fatalf("used slots = %d, want 2", got)
	}
}

func TestEndFrameReturnsStatsAndResetsFrame(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2", "b3")
	mustAllocate(t, a, "draw-b", "b1", "b2", "b3")
	stats, err := a.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame failed: %v", err)
	}
	if stats.Frame != 1 || stats.UsedSlots != 3 || stats.Writes != 3 || stats.Allocations != 2 || stats.Shared != 1 {
		t.Fatalf("frame stats = %+v, want frame 1 slots 3 writes 3 allocations 2 shared 1", stats)
	}
	if got := a.FrameNumber(); got != 1 {
		t.Fatalf("frame number = %d, want 1", got)
	}
	if got := a.UsedSlots(); got != 0 {
		t.Fatalf("used slots after end = %d, want 0", got)
	}
	mustBeginFrame(t, a, 2)
	if got := a.UsedSlots(); got != 0 {
		t.Fatalf("used slots in new frame = %d, want 0", got)
	}
	if got := a.Writes(); got != 0 {
		t.Fatalf("writes in new frame = %d, want 0", got)
	}
}

func TestAllocationLookup(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	alloc := mustAllocate(t, a, "draw-a", "b1", "b2")
	found, ok := a.Allocation("draw-a")
	if !ok || found.Base != alloc.Base || found.Count != 2 {
		t.Fatalf("allocation lookup = %+v, %v; want base %d count 2", found, ok, alloc.Base)
	}
	if _, ok := a.Allocation("draw-missing"); ok {
		t.Fatal("lookup of missing draw returned an allocation")
	}
}

func TestConcurrentAllocateSharesSingleBlock(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.PaletteAllocation, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			alloc, err := a.Allocate(impl.DrawRequest{
				DrawID: fmt.Sprintf("draw-%d", index),
				Bones:  []string{"b1", "b2"},
			})
			results <- alloc
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent allocate failed: %v", err)
		}
	}
	base := -1
	for alloc := range results {
		if base == -1 {
			base = alloc.Base
			continue
		}
		if alloc.Base != base {
			t.Fatalf("concurrent allocations used different bases: %d and %d", base, alloc.Base)
		}
	}
	if got := a.UsedSlots(); got != 2 {
		t.Fatalf("used slots = %d, want 2", got)
	}
	if got := a.Writes(); got != 2 {
		t.Fatalf("writes = %d, want 2", got)
	}
}

func TestSnapshotRestoreMidFrame(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2")
	mustAllocate(t, a, "draw-b", "b3", "b4")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPalette()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.FrameNumber(); got != 1 {
		t.Fatalf("restored frame = %d, want 1", got)
	}
	if got := restored.UsedSlots(); got != 4 {
		t.Fatalf("restored used slots = %d, want 4", got)
	}
	if got := restored.Writes(); got != 4 {
		t.Fatalf("restored writes = %d, want 4", got)
	}
	stats, err := restored.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame after restore failed: %v", err)
	}
	if stats.Frame != 1 || stats.UsedSlots != 4 || stats.Writes != 4 || stats.Allocations != 2 {
		t.Fatalf("restored frame stats = %+v, want frame 1 slots 4 writes 4 allocations 2", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newPalette()
	mustBeginFrame(t, a, 1)
	mustAllocate(t, a, "draw-a", "b1", "b2")
	if err := a.Restore([]byte("not-a-palette")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := a.UsedSlots(); got != 2 {
		t.Fatalf("used slots after bad restore = %d, want 2", got)
	}
	if _, ok := a.Allocation("draw-a"); !ok {
		t.Fatal("allocation lost after bad restore")
	}
}

func TestEndFrameWithoutActiveFrame(t *testing.T) {
	a := newPalette()
	if _, err := a.EndFrame(); !errors.Is(err, impl.ErrFrameNotActive) {
		t.Fatalf("end without begin error = %v, want ErrFrameNotActive", err)
	}
}
