package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-game-render-03"
)

func newPool() *impl.QueryPoolReader {
	return impl.NewQueryPoolReader(impl.QueryPoolConfig{
		MaxSlots:          2,
		MaxFramesInFlight: 2,
		MaxReadPerFrame:   2,
	})
}

func mustBegin(t *testing.T, p *impl.QueryPoolReader, frame int64) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustSubmit(t *testing.T, p *impl.QueryPoolReader, frame int64, kind, label string, value uint64) impl.QueryHandle {
	t.Helper()
	handle, err := p.Submit(frame, kind, label, value)
	if err != nil {
		t.Fatalf("Submit(%d, %q) failed: %v", frame, label, err)
	}
	return handle
}

func mustComplete(t *testing.T, p *impl.QueryPoolReader, frame int64, want int) {
	t.Helper()
	got, err := p.CompleteFrame(frame)
	if err != nil {
		t.Fatalf("CompleteFrame(%d) failed: %v", frame, err)
	}
	if got != want {
		t.Fatalf("CompleteFrame(%d) = %d queries, want %d", frame, got, want)
	}
}

func TestBeginFrameRejectsNonMonotonic(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	if err := p.BeginFrame(9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("same frame error = %v, want ErrFrameOrder", err)
	}
	mustBegin(t, p, 11)
}

func TestBeginFrameRespectsFramesInFlight(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	mustBegin(t, p, 11)
	if err := p.BeginFrame(12); !errors.Is(err, impl.ErrFrameLimit) {
		t.Fatalf("frame limit error = %v, want ErrFrameLimit", err)
	}
	mustComplete(t, p, 10, 0)
	mustBegin(t, p, 12)
}

func TestSubmitRejectsUnknownAndCompletedFrame(t *testing.T) {
	p := newPool()
	if _, err := p.Submit(99, impl.QueryOcclusion, "late", 1); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("unknown frame error = %v, want ErrFrameNotFound", err)
	}
	mustBegin(t, p, 10)
	mustComplete(t, p, 10, 0)
	if _, err := p.Submit(10, impl.QueryOcclusion, "late", 1); !errors.Is(err, impl.ErrFrameCompleted) {
		t.Fatalf("completed frame error = %v, want ErrFrameCompleted", err)
	}
}

func TestSubmitRejectsInvalidKindAndLabel(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	if _, err := p.Submit(10, "", "occluder", 1); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank kind error = %v, want ErrInvalidQuery", err)
	}
	if _, err := p.Submit(10, "counter", "occluder", 1); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidQuery", err)
	}
	if _, err := p.Submit(10, impl.QueryTimestamp, "", 1); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank label error = %v, want ErrInvalidQuery", err)
	}
}

func TestSubmitRespectsPoolCapacity(t *testing.T) {
	p := impl.NewQueryPoolReader(impl.QueryPoolConfig{
		MaxSlots:          1,
		MaxFramesInFlight: 2,
		MaxReadPerFrame:   2,
	})
	mustBegin(t, p, 10)
	first := mustSubmit(t, p, 10, impl.QueryOcclusion, "occluder", 7)
	if _, err := p.Submit(10, impl.QueryTimestamp, "timer", 8); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("pool full error = %v, want ErrPoolFull", err)
	}
	mustComplete(t, p, 10, 1)
	results, err := p.Resolve(10)
	if err != nil || len(results) != 1 {
		t.Fatalf("Resolve = %v, %v; want one result", results, err)
	}
	if err := p.Release(first); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	mustBegin(t, p, 11)
	mustSubmit(t, p, 11, impl.QueryTimestamp, "timer", 9)
}

func TestResolveBeforeCompleteRejected(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "occluder", 1)
	if _, err := p.Resolve(10); !errors.Is(err, impl.ErrQueryInFlight) {
		t.Fatalf("resolve in-flight error = %v, want ErrQueryInFlight", err)
	}
}

func TestCompleteFrameRejectsUnknownAndDouble(t *testing.T) {
	p := newPool()
	if _, err := p.CompleteFrame(99); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("unknown complete error = %v, want ErrFrameNotFound", err)
	}
	mustBegin(t, p, 10)
	mustComplete(t, p, 10, 0)
	if _, err := p.CompleteFrame(10); !errors.Is(err, impl.ErrFrameCompleted) {
		t.Fatalf("double complete error = %v, want ErrFrameCompleted", err)
	}
}

func TestResolveReturnsResultsInSubmissionOrder(t *testing.T) {
	p := impl.NewQueryPoolReader(impl.QueryPoolConfig{
		MaxSlots:          4,
		MaxFramesInFlight: 2,
		MaxReadPerFrame:   3,
	})
	mustBegin(t, p, 10)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "first", 11)
	mustSubmit(t, p, 10, impl.QueryTimestamp, "second", 22)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "third", 33)
	mustComplete(t, p, 10, 3)
	results, err := p.Resolve(10)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("result count = %d, want 3", len(results))
	}
	if results[0].Label != "first" || results[1].Label != "second" || results[2].Label != "third" {
		t.Fatalf("result order = %q, %q, %q; want first, second, third", results[0].Label, results[1].Label, results[2].Label)
	}
	if results[0].Value != 11 || results[1].Value != 22 || results[2].Value != 33 {
		t.Fatalf("result values = %d, %d, %d; want 11, 22, 33", results[0].Value, results[1].Value, results[2].Value)
	}
	if !(results[0].Sequence < results[1].Sequence && results[1].Sequence < results[2].Sequence) {
		t.Fatalf("result sequences = %d, %d, %d; want ascending", results[0].Sequence, results[1].Sequence, results[2].Sequence)
	}
}

func TestResolveHonorsBudgetAcrossBatches(t *testing.T) {
	p := impl.NewQueryPoolReader(impl.QueryPoolConfig{
		MaxSlots:          4,
		MaxFramesInFlight: 2,
		MaxReadPerFrame:   2,
	})
	mustBegin(t, p, 10)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "a", 1)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "b", 2)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "c", 3)
	mustComplete(t, p, 10, 3)
	first, err := p.Resolve(10)
	if err != nil || len(first) != 2 {
		t.Fatalf("first Resolve = %v, %v; want two results", first, err)
	}
	second, err := p.Resolve(10)
	if err != nil || len(second) != 1 {
		t.Fatalf("second Resolve = %v, %v; want one result", second, err)
	}
	if _, err := p.Resolve(10); !errors.Is(err, impl.ErrFrameResolved) {
		t.Fatalf("third resolve error = %v, want ErrFrameResolved", err)
	}
}

func TestMarkDisjointInvalidatesFrame(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	handle := mustSubmit(t, p, 10, impl.QueryOcclusion, "occluder", 5)
	mustComplete(t, p, 10, 1)
	if err := p.MarkDisjoint(10); err != nil {
		t.Fatalf("MarkDisjoint failed: %v", err)
	}
	if _, err := p.Resolve(10); !errors.Is(err, impl.ErrDisjoint) {
		t.Fatalf("disjoint resolve error = %v, want ErrDisjoint", err)
	}
	if _, ok := p.Read(handle); ok {
		t.Fatal("Read on disjoint frame = true, want false")
	}
	if got := p.Stats().Disjoint; got != 1 {
		t.Fatalf("disjoint stat = %d, want 1", got)
	}
}

func TestReadOnlyAfterResolve(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	handle := mustSubmit(t, p, 10, impl.QueryOcclusion, "occluder", 42)
	mustComplete(t, p, 10, 1)
	if _, ok := p.Read(handle); ok {
		t.Fatal("Read before Resolve = true, want false")
	}
	if _, err := p.Resolve(10); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	result, ok := p.Read(handle)
	if !ok || result.Value != 42 || result.Label != "occluder" {
		t.Fatalf("Read = %+v, %v; want value 42 for occluder", result, ok)
	}
	if again, ok := p.Read(handle); !ok || again.Value != 42 {
		t.Fatalf("second Read = %+v, %v; want idempotent value 42", again, ok)
	}
}

func TestReleaseInFlightRejected(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	handle := mustSubmit(t, p, 10, impl.QueryOcclusion, "occluder", 1)
	if err := p.Release(handle); !errors.Is(err, impl.ErrQueryInFlight) {
		t.Fatalf("release in-flight error = %v, want ErrQueryInFlight", err)
	}
	if got := p.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestReleaseBeforeSurfaceRejected(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	handle := mustSubmit(t, p, 10, impl.QueryOcclusion, "occluder", 1)
	mustComplete(t, p, 10, 1)
	if err := p.Release(handle); !errors.Is(err, impl.ErrQueryNotSurfaced) {
		t.Fatalf("release before surface error = %v, want ErrQueryNotSurfaced", err)
	}
	if _, err := p.Resolve(10); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if err := p.Release(handle); err != nil {
		t.Fatalf("Release after surface failed: %v", err)
	}
	if got := p.PendingCount(); got != 0 {
		t.Fatalf("pending count = %d, want 0", got)
	}
}

func TestReusedSlotStaleHandle(t *testing.T) {
	p := impl.NewQueryPoolReader(impl.QueryPoolConfig{
		MaxSlots:          1,
		MaxFramesInFlight: 2,
		MaxReadPerFrame:   2,
	})
	mustBegin(t, p, 10)
	oldHandle := mustSubmit(t, p, 10, impl.QueryOcclusion, "old", 1)
	mustComplete(t, p, 10, 1)
	if _, err := p.Resolve(10); err != nil {
		t.Fatalf("Resolve old failed: %v", err)
	}
	if err := p.Release(oldHandle); err != nil {
		t.Fatalf("Release old failed: %v", err)
	}
	mustBegin(t, p, 11)
	newHandle := mustSubmit(t, p, 11, impl.QueryOcclusion, "new", 2)
	mustComplete(t, p, 11, 1)
	if _, err := p.Resolve(11); err != nil {
		t.Fatalf("Resolve new failed: %v", err)
	}
	if _, ok := p.Read(oldHandle); ok {
		t.Fatal("Read(oldHandle) = true, want false after slot reuse")
	}
	result, ok := p.Read(newHandle)
	if !ok || result.Value != 2 {
		t.Fatalf("Read(newHandle) = %+v, %v; want value 2", result, ok)
	}
	if err := p.Release(oldHandle); !errors.Is(err, impl.ErrQueryStale) {
		t.Fatalf("release old handle error = %v, want ErrQueryStale", err)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	p := newPool()
	mustBegin(t, p, 10)
	mustSubmit(t, p, 10, impl.QueryOcclusion, "first", 1)
	mustBegin(t, p, 11)
	mustSubmit(t, p, 11, impl.QueryTimestamp, "second", 2)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPool()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PendingCount(); got != 2 {
		t.Fatalf("restored pending count = %d, want 2", got)
	}
	if _, err := restored.Resolve(10); !errors.Is(err, impl.ErrQueryInFlight) {
		t.Fatalf("restored resolve in-flight error = %v, want ErrQueryInFlight", err)
	}
	mustComplete(t, restored, 10, 1)
	results, err := restored.Resolve(10)
	if err != nil || len(results) != 1 || results[0].Label != "first" {
		t.Fatalf("restored resolve = %v, %v; want first result", results, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.PendingCount(); got != 2 {
		t.Fatalf("pending count after bad restore = %d, want 2", got)
	}
}
