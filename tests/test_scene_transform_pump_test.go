package task

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-07"
)

func newPump() *impl.SceneTransformPump {
	return impl.NewSceneTransformPump(impl.PumpConfig{
		NodeLimit:       8,
		RecomputeBudget: 4,
		MaxLocalScale:   8,
	})
}

func localTransform(x, y, scale float64, turns int) impl.LocalTransform {
	return impl.LocalTransform{X: x, Y: y, Scale: scale, QuarterTurns: turns}
}

func addNode(t *testing.T, p *impl.SceneTransformPump, id, parent string, local impl.LocalTransform) {
	t.Helper()
	if err := p.AddNode(id, parent, local); err != nil {
		t.Fatalf("AddNode(%s, %s) failed: %v", id, parent, err)
	}
}

func updatePump(t *testing.T, p *impl.SceneTransformPump) impl.UpdateReport {
	t.Helper()
	report, err := p.Update()
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	return report
}

func TestAddNodeValidation(t *testing.T) {
	p := newPump()
	if err := p.AddNode("", impl.RootID, localTransform(0, 0, 1, 0)); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("blank id error = %v, want ErrInvalidNode", err)
	}
	if err := p.AddNode(impl.RootID, impl.RootID, localTransform(0, 0, 1, 0)); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("root id error = %v, want ErrNodeExists", err)
	}
	if err := p.AddNode("a", "missing", localTransform(0, 0, 1, 0)); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNodeNotFound", err)
	}
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	if err := p.AddNode("a", impl.RootID, localTransform(2, 0, 1, 0)); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate id error = %v, want ErrNodeExists", err)
	}
	if got := p.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2 (root plus a)", got)
	}
	if got := p.ChildrenOf(impl.RootID); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("ChildrenOf(root) = %v, want [a]", got)
	}
}

func TestInvalidLocalTransform(t *testing.T) {
	p := newPump()
	cases := []impl.LocalTransform{
		localTransform(0, 0, 0, 0),
		localTransform(0, 0, 9, 0),
		localTransform(0, 0, 1, 4),
		localTransform(0, 0, 1, -1),
		localTransform(math.NaN(), 0, 1, 0),
		localTransform(0, math.Inf(1), 1, 0),
	}
	for _, local := range cases {
		if err := p.AddNode("bad", impl.RootID, local); !errors.Is(err, impl.ErrInvalidTransform) {
			t.Fatalf("AddNode(bad, %+v) error = %v, want ErrInvalidTransform", local, err)
		}
	}
	if got := p.NodeCount(); got != 1 {
		t.Fatalf("NodeCount() after rejected nodes = %d, want 1", got)
	}
}

func TestWorldTransformOfSingleNode(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(2, 3, 1, 0))
	updatePump(t, p)
	world, ok := p.WorldOf("a")
	if !ok {
		t.Fatal("WorldOf(a) not found")
	}
	want := impl.WorldTransform{X: 2, Y: 3, Scale: 1, QuarterTurns: 0}
	if world != want {
		t.Fatalf("WorldOf(a) = %+v, want %+v", world, want)
	}
	if p.Dirty("a") {
		t.Fatal("a is still dirty after Update")
	}
}

func TestWorldTransformComposition(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(2, 0, 2, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 0.5, 1))
	updatePump(t, p)
	world, ok := p.WorldOf("b")
	if !ok {
		t.Fatal("WorldOf(b) not found")
	}
	want := impl.WorldTransform{X: 4, Y: 0, Scale: 1, QuarterTurns: 1}
	if world != want {
		t.Fatalf("WorldOf(b) = %+v, want %+v", world, want)
	}
}

func TestSetLocalDirtiesSubtree(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(0, 0, 1, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 1, 0))
	updatePump(t, p)
	before, _ := p.WorldOf("b")
	if err := p.SetLocal("a", localTransform(5, 0, 1, 0)); err != nil {
		t.Fatalf("SetLocal(a) failed: %v", err)
	}
	if !p.Dirty("a") || !p.Dirty("b") {
		t.Fatal("SetLocal(a) did not dirty the whole subtree")
	}
	if p.Dirty(impl.RootID) {
		t.Fatal("SetLocal(a) dirtied the root")
	}
	if stale, _ := p.WorldOf("b"); stale != before {
		t.Fatalf("WorldOf(b) before recompute = %+v, want stale %+v", stale, before)
	}
	updatePump(t, p)
	world, _ := p.WorldOf("b")
	if world.X != 6 {
		t.Fatalf("WorldOf(b).X = %v, want 6", world.X)
	}
	if p.Dirty("a") || p.Dirty("b") {
		t.Fatal("subtree still dirty after Update")
	}
}

func TestUpdateRecomputesParentBeforeChild(t *testing.T) {
	p := impl.NewSceneTransformPump(impl.PumpConfig{NodeLimit: 8, RecomputeBudget: 1, MaxLocalScale: 8})
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 1, 0))
	addNode(t, p, "c", impl.RootID, localTransform(3, 0, 1, 0))
	if err := p.SetLocal("a", localTransform(2, 0, 1, 0)); err != nil {
		t.Fatalf("SetLocal(a) failed: %v", err)
	}
	if err := p.SetLocal("c", localTransform(4, 0, 1, 0)); err != nil {
		t.Fatalf("SetLocal(c) failed: %v", err)
	}
	report := updatePump(t, p)
	if report.Recomputed != 1 || report.Remaining != 2 {
		t.Fatalf("report = %+v, want one recomputed and two remaining", report)
	}
	if p.Dirty("a") {
		t.Fatal("parent a was not recomputed first")
	}
	if !p.Dirty("b") {
		t.Fatal("child b was recomputed before its dirty parent")
	}
	if !p.Dirty("c") {
		t.Fatal("second root child should still be deferred")
	}
}

func TestBudgetConvergesOverFrames(t *testing.T) {
	p := impl.NewSceneTransformPump(impl.PumpConfig{NodeLimit: 8, RecomputeBudget: 1, MaxLocalScale: 8})
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	addNode(t, p, "b", impl.RootID, localTransform(2, 0, 1, 0))
	addNode(t, p, "c", impl.RootID, localTransform(3, 0, 1, 0))
	wants := []int{2, 1, 0}
	for i, remaining := range wants {
		report := updatePump(t, p)
		if report.Remaining != remaining {
			t.Fatalf("update %d remaining = %d, want %d", i, report.Remaining, remaining)
		}
	}
	if got := p.Frame(); got != 3 {
		t.Fatalf("Frame() = %d, want 3", got)
	}
	stats := p.Stats()
	if stats.Recomputed != 3 || stats.Deferred != 2 {
		t.Fatalf("stats = %+v, want 3 recomputed and 2 deferred", stats)
	}
}

func TestReparentMovesSubtree(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 1, 0))
	addNode(t, p, "c", impl.RootID, localTransform(10, 0, 1, 0))
	updatePump(t, p)
	if got, _ := p.WorldOf("b"); got.X != 2 {
		t.Fatalf("initial WorldOf(b).X = %v, want 2", got.X)
	}
	if err := p.Reparent("b", "c"); err != nil {
		t.Fatalf("Reparent(b, c) failed: %v", err)
	}
	if !p.Dirty("b") {
		t.Fatal("reparented node is not dirty")
	}
	updatePump(t, p)
	world, _ := p.WorldOf("b")
	if world.X != 11 {
		t.Fatalf("WorldOf(b).X after reparent = %v, want 11", world.X)
	}
	if got := p.ChildrenOf("a"); len(got) != 0 {
		t.Fatalf("ChildrenOf(a) = %v, want empty", got)
	}
	if got := p.ChildrenOf("c"); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("ChildrenOf(c) = %v, want [b]", got)
	}
}

func TestReparentCycleRejected(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 1, 0))
	updatePump(t, p)
	if err := p.Reparent("a", "b"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle error = %v, want ErrCycle", err)
	}
	if got := p.ChildrenOf(impl.RootID); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("ChildrenOf(root) after rejected cycle = %v, want [a]", got)
	}
	if p.DirtyCount() != 0 {
		t.Fatalf("dirty count after rejected cycle = %d, want 0", p.DirtyCount())
	}
}

func TestReparentUnknownAndRootProtection(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	if err := p.Reparent("a", "missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNodeNotFound", err)
	}
	if err := p.Reparent("missing", impl.RootID); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node error = %v, want ErrNodeNotFound", err)
	}
	if removed, err := p.RemoveNode(impl.RootID); !errors.Is(err, impl.ErrRootProtected) || removed != 0 {
		t.Fatalf("RemoveNode(root) = %d, %v; want 0, ErrRootProtected", removed, err)
	}
	if err := p.SetLocal(impl.RootID, localTransform(0, 0, 1, 0)); !errors.Is(err, impl.ErrRootProtected) {
		t.Fatalf("SetLocal(root) error = %v, want ErrRootProtected", err)
	}
	if got := p.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
}

func TestRemoveNodeRemovesSubtree(t *testing.T) {
	p := newPump()
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 1, 0))
	addNode(t, p, "c", impl.RootID, localTransform(2, 0, 1, 0))
	updatePump(t, p)
	removed, err := p.RemoveNode("a")
	if err != nil {
		t.Fatalf("RemoveNode(a) failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed nodes = %d, want 2", removed)
	}
	if got := p.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2 (root plus c)", got)
	}
	if _, ok := p.WorldOf("b"); ok {
		t.Fatal("WorldOf(b) still resolves after subtree removal")
	}
	if p.Dirty("b") {
		t.Fatal("removed node still reported dirty")
	}
	if got := p.ChildrenOf(impl.RootID); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("ChildrenOf(root) = %v, want [c]", got)
	}
}

func TestChildrenOfReturnsSortedCopy(t *testing.T) {
	p := newPump()
	addNode(t, p, "z", impl.RootID, localTransform(0, 0, 1, 0))
	addNode(t, p, "m", impl.RootID, localTransform(0, 0, 1, 0))
	addNode(t, p, "a", impl.RootID, localTransform(0, 0, 1, 0))
	got := p.ChildrenOf(impl.RootID)
	if !reflect.DeepEqual(got, []string{"a", "m", "z"}) {
		t.Fatalf("ChildrenOf(root) = %v, want [a m z]", got)
	}
	got[0] = "mutated"
	if again := p.ChildrenOf(impl.RootID); !reflect.DeepEqual(again, []string{"a", "m", "z"}) {
		t.Fatalf("ChildrenOf(root) after caller mutation = %v, want the stored order", again)
	}
}

func TestNodeBudget(t *testing.T) {
	p := impl.NewSceneTransformPump(impl.PumpConfig{NodeLimit: 3, RecomputeBudget: 4, MaxLocalScale: 8})
	addNode(t, p, "a", impl.RootID, localTransform(0, 0, 1, 0))
	addNode(t, p, "b", impl.RootID, localTransform(0, 0, 1, 0))
	if err := p.AddNode("c", impl.RootID, localTransform(0, 0, 1, 0)); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("node budget error = %v, want ErrNodeBudget", err)
	}
	if got := p.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() = %d, want 3", got)
	}
}

func TestSnapshotRestorePreservesTree(t *testing.T) {
	p := impl.NewSceneTransformPump(impl.PumpConfig{NodeLimit: 8, RecomputeBudget: 1, MaxLocalScale: 8})
	addNode(t, p, "a", impl.RootID, localTransform(1, 0, 1, 0))
	addNode(t, p, "b", "a", localTransform(1, 0, 1, 0))
	addNode(t, p, "c", impl.RootID, localTransform(3, 0, 1, 0))
	if err := p.SetLocal("a", localTransform(2, 0, 1, 0)); err != nil {
		t.Fatalf("SetLocal(a) failed: %v", err)
	}
	updatePump(t, p)
	if !p.Dirty("b") {
		t.Fatal("b should still be dirty after a budgeted update")
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSceneTransformPump(impl.PumpConfig{NodeLimit: 8, RecomputeBudget: 4, MaxLocalScale: 8})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Dirty("b") || restored.Dirty("a") {
		t.Fatalf("restored dirty state = a:%v b:%v, want only b", restored.Dirty("a"), restored.Dirty("b"))
	}
	if world, ok := restored.WorldOf("a"); !ok || world.X != 2 {
		t.Fatalf("restored WorldOf(a) = %+v (found=%v), want X 2", world, ok)
	}
	updatePump(t, restored)
	if world, _ := restored.WorldOf("b"); world.X != 3 {
		t.Fatalf("restored WorldOf(b).X = %v, want 3", world.X)
	}
	before := restored.DirtyCount()
	if err := restored.Restore([]byte("not-a-transform-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if restored.DirtyCount() != before {
		t.Fatalf("dirty count after malformed restore = %d, want %d", restored.DirtyCount(), before)
	}
}

func TestConcurrentAddAndUpdate(t *testing.T) {
	p := impl.NewSceneTransformPump(impl.PumpConfig{NodeLimit: 64, RecomputeBudget: 64, MaxLocalScale: 8})
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			id := "n" + string(rune('a'+index))
			err := p.AddNode(id, impl.RootID, localTransform(float64(index), 0, 1, 0))
			if err == nil {
				err = p.SetLocal(id, localTransform(float64(index), 0, 1, 0))
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent add failed: %v", err)
		}
	}
	updatePump(t, p)
	if got := p.NodeCount(); got != workers+1 {
		t.Fatalf("NodeCount() = %d, want %d", got, workers+1)
	}
	if got := p.DirtyCount(); got != 0 {
		t.Fatalf("DirtyCount() = %d, want 0", got)
	}
	for i := 0; i < workers; i++ {
		id := "n" + string(rune('a'+i))
		world, ok := p.WorldOf(id)
		if !ok || world.X != float64(i) {
			t.Fatalf("WorldOf(%s) = %+v (found=%v), want X %d", id, world, ok, i)
		}
	}
}
