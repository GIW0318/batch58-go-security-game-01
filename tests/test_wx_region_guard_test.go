package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-safety-sys-06"
)

const testPage = int64(4096)

func newWxGuard(budget int64, maxRegions int) *impl.WxRegionGuard {
	if budget == 0 {
		budget = 64 * testPage
	}
	if maxRegions == 0 {
		maxRegions = 8
	}
	return impl.NewWxRegionGuard(impl.WxConfig{MaxRegions: maxRegions, MaxExecutableBytes: budget, PageSize: testPage})
}

func mustReserve(t *testing.T, g *impl.WxRegionGuard, id string, size int64) impl.RegionInfo {
	t.Helper()
	info, err := g.Reserve(id, size)
	if err != nil {
		t.Fatalf("Reserve(%q, %d) failed: %v", id, size, err)
	}
	return info
}

func mustSeal(t *testing.T, g *impl.WxRegionGuard, id string) impl.RegionInfo {
	t.Helper()
	info, err := g.Seal(id)
	if err != nil {
		t.Fatalf("Seal(%q) failed: %v", id, err)
	}
	return info
}

func mustAcquire(t *testing.T, g *impl.WxRegionGuard, id string) impl.ExecLease {
	t.Helper()
	lease, err := g.Acquire(id)
	if err != nil {
		t.Fatalf("Acquire(%q) failed: %v", id, err)
	}
	return lease
}

func TestReserveValidation(t *testing.T) {
	g := newWxGuard(0, 0)
	if _, err := g.Reserve("", testPage); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.Reserve("r1", 0); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("zero size error = %v, want ErrInvalidRegion", err)
	}
	if _, err := g.Reserve("r1", -testPage); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("negative size error = %v, want ErrInvalidRegion", err)
	}
	info := mustReserve(t, g, "r1", testPage)
	if info.ID != "r1" || info.Bytes != testPage || info.State != impl.RegionWritable || info.Generation != 0 {
		t.Fatalf("reserved info = %+v, want r1 writable gen0", info)
	}
	if _, err := g.Reserve("r1", testPage); !errors.Is(err, impl.ErrRegionExists) {
		t.Fatalf("duplicate reservation error = %v, want ErrRegionExists", err)
	}
}

func TestReserveRegionLimit(t *testing.T) {
	g := newWxGuard(0, 2)
	mustReserve(t, g, "r1", testPage)
	mustReserve(t, g, "r2", testPage)
	if _, err := g.Reserve("r3", testPage); !errors.Is(err, impl.ErrRegionLimit) {
		t.Fatalf("third reservation error = %v, want ErrRegionLimit", err)
	}
	if got := len(g.List()); got != 2 {
		t.Fatalf("region count = %d, want 2", got)
	}
}

func TestReserveBudgetWithSealedRegions(t *testing.T) {
	g := newWxGuard(3*testPage, 8)
	for i := 0; i < 3; i++ {
		id := []string{"r1", "r2", "r3"}[i]
		mustReserve(t, g, id, testPage)
		mustSeal(t, g, id)
	}
	if _, err := g.Reserve("r4", testPage); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("reservation over budget error = %v, want ErrBudgetExceeded", err)
	}
	if got := g.ExecutableBytes(); got != 3*testPage {
		t.Fatalf("executable bytes = %d, want %d", got, 3*testPage)
	}
}

func TestWriteRules(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	if err := g.Write("r1", 0, testPage); err != nil {
		t.Fatalf("full page write failed: %v", err)
	}
	if err := g.Write("r1", -1, 1); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("negative offset error = %v, want ErrOutOfBounds", err)
	}
	if err := g.Write("r1", 0, 0); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("zero length error = %v, want ErrOutOfBounds", err)
	}
	if err := g.Write("r1", testPage-1, 2); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("past end error = %v, want ErrOutOfBounds", err)
	}
	mustSeal(t, g, "r1")
	if err := g.Write("r1", 0, 1); !errors.Is(err, impl.ErrNotWritable) {
		t.Fatalf("write after seal error = %v, want ErrNotWritable", err)
	}
	if err := g.Write("missing", 0, 1); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("write to unknown region error = %v, want ErrUnknownRegion", err)
	}
}

func TestSealTransitions(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	sealed := mustSeal(t, g, "r1")
	if sealed.State != impl.RegionExecutable || sealed.Generation != 1 {
		t.Fatalf("sealed info = %+v, want executable gen1", sealed)
	}
	if _, err := g.Seal("r1"); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("second seal error = %v, want ErrAlreadySealed", err)
	}
	mustReserve(t, g, "r2", testPage)
	if err := g.Unseal("r2"); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("unseal writable region error = %v, want ErrNotSealed", err)
	}
	if stats := g.Stats(); stats.Seals != 1 {
		t.Fatalf("seals = %d, want 1", stats.Seals)
	}
}

func TestAcquireRequiresExecutable(t *testing.T) {
	g := newWxGuard(0, 0)
	if _, err := g.Acquire("missing"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("acquire unknown region error = %v, want ErrUnknownRegion", err)
	}
	mustReserve(t, g, "r1", testPage)
	if _, err := g.Acquire("r1"); !errors.Is(err, impl.ErrNotExecutable) {
		t.Fatalf("acquire writable region error = %v, want ErrNotExecutable", err)
	}
	mustSeal(t, g, "r1")
	lease := mustAcquire(t, g, "r1")
	if lease.RegionID != "r1" || lease.Token == 0 || lease.Generation != 1 {
		t.Fatalf("lease = %+v, want r1 token>0 gen1", lease)
	}
	if stats := g.Stats(); stats.ActiveLeases != 1 {
		t.Fatalf("active leases = %d, want 1", stats.ActiveLeases)
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	mustSeal(t, g, "r1")
	lease := mustAcquire(t, g, "r1")
	if err := g.Release(lease); err != nil {
		t.Fatalf("first release failed: %v", err)
	}
	if err := g.Release(lease); err != nil {
		t.Fatalf("second release failed: %v", err)
	}
	if stats := g.Stats(); stats.ActiveLeases != 0 {
		t.Fatalf("active leases = %d, want 0 after double release", stats.ActiveLeases)
	}
	bogus := impl.ExecLease{RegionID: "r1", Token: lease.Token + 999, Generation: lease.Generation}
	if err := g.Release(bogus); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("unknown lease error = %v, want ErrUnknownLease", err)
	}
}

func TestMultipleLeasesBlockUnseal(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	mustSeal(t, g, "r1")
	first := mustAcquire(t, g, "r1")
	second := mustAcquire(t, g, "r1")
	if first.Token == second.Token {
		t.Fatalf("lease tokens = %d, want distinct values", first.Token)
	}
	if err := g.Release(first); err != nil {
		t.Fatalf("release first lease failed: %v", err)
	}
	if err := g.Unseal("r1"); !errors.Is(err, impl.ErrRegionBusy) {
		t.Fatalf("unseal with one remaining lease error = %v, want ErrRegionBusy", err)
	}
	if stats := g.Stats(); stats.ActiveLeases != 1 {
		t.Fatalf("active leases = %d, want 1", stats.ActiveLeases)
	}
	if err := g.Release(second); err != nil {
		t.Fatalf("release second lease failed: %v", err)
	}
	if err := g.Unseal("r1"); err != nil {
		t.Fatalf("unseal after releasing every lease failed: %v", err)
	}
}

func TestUnsealBlockedByLease(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	mustSeal(t, g, "r1")
	lease := mustAcquire(t, g, "r1")
	if err := g.Unseal("r1"); !errors.Is(err, impl.ErrRegionBusy) {
		t.Fatalf("unseal while leased error = %v, want ErrRegionBusy", err)
	}
	if err := g.Release(lease); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	if err := g.Unseal("r1"); err != nil {
		t.Fatalf("unseal after release failed: %v", err)
	}
	info, ok := g.Info("r1")
	if !ok || info.State != impl.RegionWritable || info.Generation != 2 {
		t.Fatalf("info after unseal = %+v/%v, want writable gen2/true", info, ok)
	}
	if err := g.Write("r1", 0, 1); err != nil {
		t.Fatalf("write after unseal failed: %v", err)
	}
}

func TestFreeRules(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	mustSeal(t, g, "r1")
	lease := mustAcquire(t, g, "r1")
	if err := g.Free("r1"); !errors.Is(err, impl.ErrRegionBusy) {
		t.Fatalf("free while leased error = %v, want ErrRegionBusy", err)
	}
	if err := g.Release(lease); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	if err := g.Free("r1"); err != nil {
		t.Fatalf("free after release failed: %v", err)
	}
	if _, ok := g.Info("r1"); ok {
		t.Fatal("Info(r1) still present after free")
	}
	if got := g.ExecutableBytes(); got != 0 {
		t.Fatalf("executable bytes = %d, want 0", got)
	}
	mustReserve(t, g, "r2", testPage)
}

func TestListAndExecutableBytes(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "b", 2*testPage)
	mustSeal(t, g, "b")
	mustReserve(t, g, "a", testPage)
	mustSeal(t, g, "a")
	mustReserve(t, g, "c", testPage)
	list := g.List()
	if len(list) != 3 || list[0].ID != "a" || list[1].ID != "b" || list[2].ID != "c" {
		t.Fatalf("list = %+v, want sorted a,b,c", list)
	}
	if got := g.ExecutableBytes(); got != 3*testPage {
		t.Fatalf("executable bytes = %d, want %d", got, 3*testPage)
	}
	if list[2].State != impl.RegionWritable {
		t.Fatalf("c state = %q, want writable", list[2].State)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "a", testPage)
	if err := g.Write("a", 0, 16); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	mustReserve(t, g, "b", 2*testPage)
	mustSeal(t, g, "b")
	if err := g.Write("a", 16, 16); err != nil {
		t.Fatalf("write after snapshot preparation failed: %v", err)
	}
	snap, err := g.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	if err := g.Free("a"); err != nil {
		t.Fatalf("Free after snapshot failed: %v", err)
	}
	if err := g.Unseal("b"); err != nil {
		t.Fatalf("Unseal after snapshot failed: %v", err)
	}
	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := g.Info("a")
	if !ok || info.State != impl.RegionWritable {
		t.Fatalf("region a after restore = %+v/%v, want writable/true", info, ok)
	}
	binfo, ok := g.Info("b")
	if !ok || binfo.State != impl.RegionExecutable {
		t.Fatalf("region b after restore = %+v/%v, want executable/true", binfo, ok)
	}
	if got := g.ExecutableBytes(); got != 2*testPage {
		t.Fatalf("executable bytes after restore = %d, want %d", got, 2*testPage)
	}
	lease := mustAcquire(t, g, "b")
	if err := g.Release(lease); err != nil {
		t.Fatalf("release after restore failed: %v", err)
	}
}

func TestSnapshotRestoresBudget(t *testing.T) {
	g := newWxGuard(2*testPage, 8)
	mustReserve(t, g, "r1", testPage)
	mustSeal(t, g, "r1")
	mustReserve(t, g, "r2", testPage)
	mustSeal(t, g, "r2")
	snap, err := g.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	if err := g.Free("r1"); err != nil {
		t.Fatalf("Free(r1) failed: %v", err)
	}
	mustReserve(t, g, "r3", testPage)
	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := g.Reserve("r4", testPage); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("reservation after restore error = %v, want ErrBudgetExceeded", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newWxGuard(0, 0)
	mustReserve(t, g, "r1", testPage)
	mustSeal(t, g, "r1")
	if err := g.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	invalid := []byte(`{"regions":[{"id":"r9","bytes":4096,"state":"weird","generation":0}]}`)
	if err := g.Restore(invalid); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("invalid state restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := g.Info("r1")
	if !ok || info.State != impl.RegionExecutable {
		t.Fatalf("state changed after failed restore: %+v/%v", info, ok)
	}
}

func TestUnknownRegionErrorsAndStats(t *testing.T) {
	g := newWxGuard(0, 0)
	if _, ok := g.Info("missing"); ok {
		t.Fatal("Info(missing) reported true")
	}
	if _, err := g.Seal("missing"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("seal unknown region error = %v, want ErrUnknownRegion", err)
	}
	if err := g.Unseal("missing"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("unseal unknown region error = %v, want ErrUnknownRegion", err)
	}
	if err := g.Free("missing"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("free unknown region error = %v, want ErrUnknownRegion", err)
	}
	mustReserve(t, g, "r1", testPage)
	mustReserve(t, g, "r2", 2*testPage)
	mustSeal(t, g, "r1")
	lease := mustAcquire(t, g, "r1")
	if err := g.Release(lease); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	stats := g.Stats()
	if stats.Regions != 2 || stats.ExecutableBytes != testPage || stats.ActiveLeases != 0 || stats.Seals != 1 {
		t.Fatalf("stats = %+v, want regions 2 executable 1 aggregate lease 0 seals 1", stats)
	}
}
