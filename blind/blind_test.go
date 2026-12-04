package blind

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-safety-net-11"
)

func newBlindGuard(maxTable, maxFields int) *impl.H2HeaderBlockGuard {
	return impl.NewH2HeaderBlockGuard(impl.HeaderGuardConfig{
		MaxTableSize:        maxTable,
		MaxHeaderListSize:   256,
		MaxFieldCount:       maxFields,
		MaxConcurrentBlocks: 4,
		MaxIndexReuse:       8,
	})
}

func TestBlindOversizedEntryClearsTable(t *testing.T) {
	g := newBlindGuard(40, 32)
	if err := g.BeginBlock(1); err != nil {
		t.Fatalf("begin failed: %v", err)
	}
	if err := g.AppendField(1, impl.HeaderField{Name: "x-a", Value: "1", Mode: impl.ModeIncremental}); err != nil {
		t.Fatalf("small insert failed: %v", err)
	}
	if err := g.AppendField(1, impl.HeaderField{Name: "big-name", Value: "big-value", Mode: impl.ModeIncremental}); err != nil {
		t.Fatalf("oversized insert failed: %v", err)
	}
	if entries := g.TableEntries(); len(entries) != 0 {
		t.Fatalf("table entries = %+v, want cleared table", entries)
	}
	if got := g.TableSize(); got != 0 {
		t.Fatalf("table size = %d, want 0", got)
	}
}

func TestBlindFieldCountBudget(t *testing.T) {
	g := newBlindGuard(128, 2)
	if err := g.BeginBlock(1); err != nil {
		t.Fatalf("begin failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := g.AppendField(1, impl.HeaderField{Name: "x", Value: "1", Mode: impl.ModeNever}); err != nil {
			t.Fatalf("field %d failed: %v", i, err)
		}
	}
	err := g.AppendField(1, impl.HeaderField{Name: "x", Value: "1", Mode: impl.ModeNever})
	if !errors.Is(err, impl.ErrFieldBudget) {
		t.Fatalf("third field error = %v, want ErrFieldBudget", err)
	}
	if !g.Failed() {
		t.Fatal("Failed() = false after field budget, want true")
	}
}

func TestBlindTableSizeZeroEvictsAll(t *testing.T) {
	g := newBlindGuard(128, 32)
	if err := g.BeginBlock(1); err != nil {
		t.Fatalf("begin failed: %v", err)
	}
	for _, name := range []string{"x-a", "x-b"} {
		if err := g.AppendField(1, impl.HeaderField{Name: name, Value: "1", Mode: impl.ModeIncremental}); err != nil {
			t.Fatalf("insert %s failed: %v", name, err)
		}
	}
	if _, err := g.EndBlock(1); err != nil {
		t.Fatalf("end failed: %v", err)
	}
	if err := g.BeginBlock(2); err != nil {
		t.Fatalf("second begin failed: %v", err)
	}
	if err := g.AppendField(2, impl.HeaderField{Mode: impl.ModeSizeUpdate, Size: 0}); err != nil {
		t.Fatalf("zero size update failed: %v", err)
	}
	if entries := g.TableEntries(); len(entries) != 0 {
		t.Fatalf("table entries = %+v, want empty after zero update", entries)
	}
	if got := g.TableSize(); got != 0 {
		t.Fatalf("table size = %d, want 0", got)
	}
}
