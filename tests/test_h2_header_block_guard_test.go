package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-net-11"
)

func newHeaderGuard() *impl.H2HeaderBlockGuard {
	return impl.NewH2HeaderBlockGuard(impl.HeaderGuardConfig{
		MaxTableSize:        128,
		MaxHeaderListSize:   256,
		MaxFieldCount:       32,
		MaxConcurrentBlocks: 4,
		MaxIndexReuse:       8,
		StaticEntries:       []impl.HeaderEntry{{Name: ":method", Value: "GET"}},
	})
}

func headerField(name, value, mode string) impl.HeaderField {
	return impl.HeaderField{Name: name, Value: value, Mode: mode}
}

func tableSizeField(size int) impl.HeaderField {
	return impl.HeaderField{Mode: impl.ModeSizeUpdate, Size: size}
}

func mustBeginBlock(t *testing.T, g *impl.H2HeaderBlockGuard, streamID int) {
	t.Helper()
	if err := g.BeginBlock(streamID); err != nil {
		t.Fatalf("BeginBlock(%d) failed: %v", streamID, err)
	}
}

func mustAppendField(t *testing.T, g *impl.H2HeaderBlockGuard, streamID int, field impl.HeaderField) {
	t.Helper()
	if err := g.AppendField(streamID, field); err != nil {
		t.Fatalf("AppendField(%d, %s) failed: %v", streamID, field.Name, err)
	}
}

func mustEndBlock(t *testing.T, g *impl.H2HeaderBlockGuard, streamID int) impl.BlockResult {
	t.Helper()
	result, err := g.EndBlock(streamID)
	if err != nil {
		t.Fatalf("EndBlock(%d) failed: %v", streamID, err)
	}
	return result
}

func TestBeginBlockRejectsInvalidStream(t *testing.T) {
	g := newHeaderGuard()
	for _, streamID := range []int{0, -1, -100} {
		if err := g.BeginBlock(streamID); !errors.Is(err, impl.ErrInvalidStream) {
			t.Fatalf("BeginBlock(%d) error = %v, want ErrInvalidStream", streamID, err)
		}
	}
	if got := g.ActiveBlocks(); got != 0 {
		t.Fatalf("active blocks = %d, want 0", got)
	}
	if g.Failed() {
		t.Fatal("Failed() = true after invalid stream ids, want false")
	}
}

func TestBeginBlockRejectsDuplicate(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	if err := g.BeginBlock(1); !errors.Is(err, impl.ErrBlockOpen) {
		t.Fatalf("duplicate block error = %v, want ErrBlockOpen", err)
	}
	if got := g.ActiveBlocks(); got != 1 {
		t.Fatalf("active blocks = %d, want 1", got)
	}
	result := mustEndBlock(t, g, 1)
	if result.StreamID != 1 || result.Fields != 0 {
		t.Fatalf("empty block result = %+v, want stream 1 with zero fields", result)
	}
}

func TestConcurrentBeginSingleWinner(t *testing.T) {
	g := newHeaderGuard()
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.BeginBlock(7)
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrBlockOpen):
		default:
			t.Fatalf("concurrent BeginBlock error = %v, want nil or ErrBlockOpen", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted blocks = %d, want exactly 1", accepted)
	}
	if got := g.ActiveBlocks(); got != 1 {
		t.Fatalf("active blocks after race = %d, want 1", got)
	}
}

func TestBeginBlockBudget(t *testing.T) {
	g := impl.NewH2HeaderBlockGuard(impl.HeaderGuardConfig{
		MaxTableSize:        128,
		MaxHeaderListSize:   256,
		MaxFieldCount:       32,
		MaxConcurrentBlocks: 2,
		MaxIndexReuse:       8,
	})
	mustBeginBlock(t, g, 1)
	mustBeginBlock(t, g, 2)
	if err := g.BeginBlock(3); !errors.Is(err, impl.ErrBlockBudget) {
		t.Fatalf("block budget error = %v, want ErrBlockBudget", err)
	}
	if got := g.ActiveBlocks(); got != 2 {
		t.Fatalf("active blocks at budget = %d, want 2", got)
	}
}

func TestAppendRequiresOpenBlock(t *testing.T) {
	g := newHeaderGuard()
	err := g.AppendField(9, headerField("x-a", "1", impl.ModeIncremental))
	if !errors.Is(err, impl.ErrNoBlock) {
		t.Fatalf("append without block error = %v, want ErrNoBlock", err)
	}
	if g.Failed() {
		t.Fatal("Failed() = true after append without block, want false")
	}
}

func TestLiteralInsertKeepsNewestFirst(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("x-a", "1", impl.ModeIncremental))
	mustAppendField(t, g, 1, headerField("x-b", "2", impl.ModeIncremental))
	entries := g.TableEntries()
	if len(entries) != 2 || entries[0].Name != "x-b" || entries[1].Name != "x-a" {
		t.Fatalf("table entries = %+v, want newest x-b then x-a", entries)
	}
	if got := g.TableSize(); got != 72 {
		t.Fatalf("table size = %d, want 72", got)
	}
	result := mustEndBlock(t, g, 1)
	if result.Fields != 2 || result.DecodedBytes != 8 || result.WireBytes != 12 || result.TableSize != 72 {
		t.Fatalf("block result = %+v, want two fields with decoded 8 wire 12 table 72", result)
	}
}

func TestInsertEvictsOldestEntry(t *testing.T) {
	g := impl.NewH2HeaderBlockGuard(impl.HeaderGuardConfig{
		MaxTableSize:        80,
		MaxHeaderListSize:   256,
		MaxFieldCount:       32,
		MaxConcurrentBlocks: 4,
		MaxIndexReuse:       8,
	})
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("x-a", "1", impl.ModeIncremental))
	mustAppendField(t, g, 1, headerField("x-b", "2", impl.ModeIncremental))
	mustAppendField(t, g, 1, headerField("x-c", "3", impl.ModeIncremental))
	entries := g.TableEntries()
	if len(entries) != 2 || entries[0].Name != "x-c" || entries[1].Name != "x-b" {
		t.Fatalf("table entries = %+v, want x-c then x-b after eviction", entries)
	}
	result := mustEndBlock(t, g, 1)
	if result.Evictions != 1 {
		t.Fatalf("evictions = %d, want 1", result.Evictions)
	}
}

func TestIndexedFieldReportsSavings(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("cache-control", "max-age=60", impl.ModeIncremental))
	mustAppendField(t, g, 1, headerField(":method", "GET", impl.ModeIndexed))
	result := mustEndBlock(t, g, 1)
	if result.Fields != 2 || result.IndexedRefs != 1 {
		t.Fatalf("block result = %+v, want two fields with one indexed ref", result)
	}
	if result.DecodedBytes != 33 || result.WireBytes != 26 {
		t.Fatalf("bytes = decoded %d wire %d, want 33/26", result.DecodedBytes, result.WireBytes)
	}
	if got := g.TableSize(); got != 55 {
		t.Fatalf("table size = %d, want 55", got)
	}
}

func TestIndexMissingFailsConnection(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	err := g.AppendField(1, headerField("missing-name", "missing-value", impl.ModeIndexed))
	if !errors.Is(err, impl.ErrIndexMissing) {
		t.Fatalf("index miss error = %v, want ErrIndexMissing", err)
	}
	if !g.Failed() {
		t.Fatal("Failed() = false after index miss, want true")
	}
	if err := g.BeginBlock(2); !errors.Is(err, impl.ErrConnectionFailed) {
		t.Fatalf("begin after failure error = %v, want ErrConnectionFailed", err)
	}
}

func TestTableSizeUpdateMustBeFirst(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("x-a", "1", impl.ModeNever))
	err := g.AppendField(1, tableSizeField(64))
	if !errors.Is(err, impl.ErrTableUpdateOrder) {
		t.Fatalf("late size update error = %v, want ErrTableUpdateOrder", err)
	}
	if !g.Failed() {
		t.Fatal("Failed() = false after late size update, want true")
	}
}

func TestTableSizeUpdateOverMax(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	err := g.AppendField(1, tableSizeField(129))
	if !errors.Is(err, impl.ErrTableSize) {
		t.Fatalf("oversized table update error = %v, want ErrTableSize", err)
	}
	if !g.Failed() {
		t.Fatal("Failed() = false after oversized table update, want true")
	}
}

func TestTableSizeUpdateShrinksAndEvicts(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("x-a", "1", impl.ModeIncremental))
	mustAppendField(t, g, 1, headerField("x-b", "2", impl.ModeIncremental))
	mustEndBlock(t, g, 1)
	mustBeginBlock(t, g, 2)
	mustAppendField(t, g, 2, tableSizeField(36))
	entries := g.TableEntries()
	if len(entries) != 1 || entries[0].Name != "x-b" {
		t.Fatalf("entries after shrink = %+v, want only x-b", entries)
	}
	result := mustEndBlock(t, g, 2)
	if result.Evictions != 1 || result.TableSize != 36 {
		t.Fatalf("shrink result = %+v, want one eviction and table 36", result)
	}
}

func TestHeaderListBudget(t *testing.T) {
	g := impl.NewH2HeaderBlockGuard(impl.HeaderGuardConfig{
		MaxTableSize:        128,
		MaxHeaderListSize:   20,
		MaxFieldCount:       32,
		MaxConcurrentBlocks: 4,
		MaxIndexReuse:       8,
	})
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("long-name", "long-value", impl.ModeNever))
	err := g.AppendField(1, headerField("long-name", "long-value", impl.ModeNever))
	if !errors.Is(err, impl.ErrHeaderListBudget) {
		t.Fatalf("header list budget error = %v, want ErrHeaderListBudget", err)
	}
	if !g.Failed() {
		t.Fatal("Failed() = false after header list budget, want true")
	}
}

func TestCompressionBombReuseBudget(t *testing.T) {
	g := impl.NewH2HeaderBlockGuard(impl.HeaderGuardConfig{
		MaxTableSize:        128,
		MaxHeaderListSize:   256,
		MaxFieldCount:       32,
		MaxConcurrentBlocks: 4,
		MaxIndexReuse:       3,
	})
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("x-a", "1", impl.ModeIncremental))
	mustEndBlock(t, g, 1)
	mustBeginBlock(t, g, 2)
	for i := 0; i < 3; i++ {
		mustAppendField(t, g, 2, headerField("x-a", "1", impl.ModeIndexed))
	}
	err := g.AppendField(2, headerField("x-a", "1", impl.ModeIndexed))
	if !errors.Is(err, impl.ErrCompressionBomb) {
		t.Fatalf("index reuse error = %v, want ErrCompressionBomb", err)
	}
	if !g.Failed() {
		t.Fatal("Failed() = false after index reuse budget, want true")
	}
}

func TestSnapshotRestoreKeepsTableAndFailure(t *testing.T) {
	g := newHeaderGuard()
	mustBeginBlock(t, g, 1)
	mustAppendField(t, g, 1, headerField("x-a", "1", impl.ModeIncremental))
	mustAppendField(t, g, 1, headerField("x-b", "2", impl.ModeIncremental))
	mustEndBlock(t, g, 1)
	mustBeginBlock(t, g, 2)
	if err := g.AppendField(2, headerField("missing-name", "missing-value", impl.ModeIndexed)); !errors.Is(err, impl.ErrIndexMissing) {
		t.Fatalf("index miss error = %v, want ErrIndexMissing", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newHeaderGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Failed() {
		t.Fatal("restored Failed() = false, want true")
	}
	entries := restored.TableEntries()
	if len(entries) != 2 || entries[0].Name != "x-b" || entries[1].Name != "x-a" {
		t.Fatalf("restored entries = %+v, want x-b then x-a", entries)
	}
	if got := restored.TableSize(); got != 72 {
		t.Fatalf("restored table size = %d, want 72", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.TableEntries()); got != 2 {
		t.Fatalf("entries after bad restore = %d, want 2", got)
	}
}
