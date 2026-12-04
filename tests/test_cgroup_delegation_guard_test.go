package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-sys-11"
)

func newCgroupGuard() *impl.CgroupDelegationGuard {
	return impl.NewCgroupDelegationGuard(impl.GuardConfig{
		KnownControllers:    []string{"cpu", "memory", "io"},
		MaxChildrenPerGroup: 4,
		MaxDelegationDepth:  3,
	})
}

func mustCreateGroup(t *testing.T, g *impl.CgroupDelegationGuard, path, parent string) {
	t.Helper()
	if err := g.CreateGroup(path, parent); err != nil {
		t.Fatalf("CreateGroup(%q, %q) failed: %v", path, parent, err)
	}
}

func mustEnableControllers(t *testing.T, g *impl.CgroupDelegationGuard, path string, controllers ...string) {
	t.Helper()
	if err := g.EnableControllers(path, controllers); err != nil {
		t.Fatalf("EnableControllers(%q, %v) failed: %v", path, controllers, err)
	}
}

func mustMigrate(t *testing.T, g *impl.CgroupDelegationGuard, pid int, path string) {
	t.Helper()
	if err := g.MigrateProcess(pid, path); err != nil {
		t.Fatalf("MigrateProcess(%d, %q) failed: %v", pid, path, err)
	}
}

func TestCreateGroupRejectsBadPathsAndDuplicates(t *testing.T) {
	g := newCgroupGuard()
	if err := g.CreateGroup("work", "/"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("CreateGroup(work) error = %v, want ErrInvalidPath", err)
	}
	if err := g.CreateGroup("/missing/work", "/missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("CreateGroup under missing parent error = %v, want ErrGroupNotFound", err)
	}
	mustCreateGroup(t, g, "/work", "/")
	if err := g.CreateGroup("/work", "/"); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate CreateGroup error = %v, want ErrGroupExists", err)
	}
	info, ok := g.GroupInfo("/work")
	if !ok || info.Parent != "/" || len(info.Controllers) != 0 {
		t.Fatalf("GroupInfo(/work) = %+v, %v; want parent / and no controllers", info, ok)
	}
}

func TestCreateGroupEnforcesChildLimit(t *testing.T) {
	g := impl.NewCgroupDelegationGuard(impl.GuardConfig{
		KnownControllers:    []string{"cpu", "memory", "io"},
		MaxChildrenPerGroup: 2,
		MaxDelegationDepth:  3,
	})
	mustCreateGroup(t, g, "/a", "/")
	mustCreateGroup(t, g, "/b", "/")
	if err := g.CreateGroup("/c", "/"); !errors.Is(err, impl.ErrChildLimit) {
		t.Fatalf("third child error = %v, want ErrChildLimit", err)
	}
	if _, ok := g.GroupInfo("/c"); ok {
		t.Fatal("GroupInfo(/c) found, want absent after child limit")
	}
}

func TestEnableControllersValidatesNamesAndInheritance(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	if err := g.EnableControllers("/", []string{"sched"}); !errors.Is(err, impl.ErrUnknownController) {
		t.Fatalf("unknown controller error = %v, want ErrUnknownController", err)
	}
	if err := g.EnableControllers("/", nil); !errors.Is(err, impl.ErrNoControllers) {
		t.Fatalf("empty controller list error = %v, want ErrNoControllers", err)
	}
	if err := g.EnableControllers("/work", []string{"cpu"}); !errors.Is(err, impl.ErrControllerUnavailable) {
		t.Fatalf("unavailable controller error = %v, want ErrControllerUnavailable", err)
	}
	mustEnableControllers(t, g, "/", "cpu")
	mustEnableControllers(t, g, "/work", "cpu")
	set, err := g.ControllerSet("/work")
	if err != nil || len(set) != 1 || set[0] != "cpu" {
		t.Fatalf("ControllerSet(/work) = %v, %v; want [cpu]", set, err)
	}
}

func TestEnableControllersIsIdempotentAndSorted(t *testing.T) {
	g := newCgroupGuard()
	mustEnableControllers(t, g, "/", "memory", "cpu")
	set, err := g.ControllerSet("/")
	if err != nil || len(set) != 2 || set[0] != "cpu" || set[1] != "memory" {
		t.Fatalf("ControllerSet(/) = %v, %v; want [cpu memory]", set, err)
	}
	mustEnableControllers(t, g, "/", "cpu")
	set, err = g.ControllerSet("/")
	if err != nil || len(set) != 2 {
		t.Fatalf("ControllerSet(/) after repeat = %v, %v; want two entries", set, err)
	}
	mustCreateGroup(t, g, "/work", "/")
	mustEnableControllers(t, g, "/work", "memory", "cpu")
	mustEnableControllers(t, g, "/work", "cpu")
	set, err = g.ControllerSet("/work")
	if err != nil || len(set) != 2 || set[0] != "cpu" || set[1] != "memory" {
		t.Fatalf("ControllerSet(/work) = %v, %v; want [cpu memory]", set, err)
	}
}

func TestControllerSetAndProcessCountMissingGroup(t *testing.T) {
	g := newCgroupGuard()
	if _, err := g.ControllerSet("/nope"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("ControllerSet(/nope) error = %v, want ErrGroupNotFound", err)
	}
	if got := g.ProcessCount("/nope"); got != -1 {
		t.Fatalf("ProcessCount(/nope) = %d, want -1", got)
	}
	if _, ok := g.GroupInfo("/nope"); ok {
		t.Fatal("GroupInfo(/nope) found, want absent")
	}
}

func TestMigrateProcessMovesAndIsIdempotent(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	mustCreateGroup(t, g, "/work/b", "/work")
	mustMigrate(t, g, 101, "/work/a")
	if got := g.ProcessCount("/work/a"); got != 1 {
		t.Fatalf("ProcessCount(/work/a) = %d, want 1", got)
	}
	mustMigrate(t, g, 101, "/work/a")
	if got := g.ProcessCount("/work/a"); got != 1 {
		t.Fatalf("ProcessCount(/work/a) after repeat = %d, want 1", got)
	}
	mustMigrate(t, g, 101, "/work/b")
	if got := g.ProcessCount("/work/a"); got != 0 {
		t.Fatalf("ProcessCount(/work/a) after move = %d, want 0", got)
	}
	if got := g.ProcessCount("/work/b"); got != 1 {
		t.Fatalf("ProcessCount(/work/b) after move = %d, want 1", got)
	}
}

func TestMigrateProcessRejectsInvalidInput(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	if err := g.MigrateProcess(0, "/work"); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("MigrateProcess(0) error = %v, want ErrInvalidProcess", err)
	}
	if err := g.MigrateProcess(-4, "/work"); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("MigrateProcess(-4) error = %v, want ErrInvalidProcess", err)
	}
	if err := g.MigrateProcess(5, "/missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("MigrateProcess to missing group error = %v, want ErrGroupNotFound", err)
	}
}

func TestDelegateAssignsGenerationAndDepth(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	mustCreateGroup(t, g, "/work/b", "/work")
	lease, err := g.Delegate("/work", "ops")
	if err != nil {
		t.Fatalf("Delegate(/work) failed: %v", err)
	}
	if lease.LeaseID == "" || lease.Root != "/work" || lease.Holder != "ops" || lease.Depth != 1 || lease.Generation != 1 {
		t.Fatalf("lease = %+v, want root /work holder ops depth 1 generation 1", lease)
	}
	info, ok := g.GroupInfo("/work")
	if !ok || !info.Delegated || info.DelegationHolder != "ops" || info.DelegationDepth != 1 {
		t.Fatalf("GroupInfo(/work) = %+v, %v; want delegated to ops at depth 1", info, ok)
	}
	if _, err := g.Delegate("/work", "ops"); !errors.Is(err, impl.ErrAlreadyDelegated) {
		t.Fatalf("second Delegate(/work) error = %v, want ErrAlreadyDelegated", err)
	}
	nested, err := g.Delegate("/work/a", "sre")
	if err != nil {
		t.Fatalf("Delegate(/work/a) failed: %v", err)
	}
	if nested.Depth != 2 || nested.Generation != 1 {
		t.Fatalf("nested lease = %+v, want depth 2 generation 1", nested)
	}
	if _, err := g.Delegate("/work/b", " "); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("blank holder error = %v, want ErrInvalidHolder", err)
	}
}

func TestDelegateDepthLimit(t *testing.T) {
	g := impl.NewCgroupDelegationGuard(impl.GuardConfig{
		KnownControllers:    []string{"cpu", "memory", "io"},
		MaxChildrenPerGroup: 4,
		MaxDelegationDepth:  1,
	})
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	if _, err := g.Delegate("/work", "ops"); err != nil {
		t.Fatalf("Delegate(/work) failed: %v", err)
	}
	if _, err := g.Delegate("/work/a", "sre"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("nested Delegate error = %v, want ErrDepthLimit", err)
	}
	info, ok := g.GroupInfo("/work/a")
	if !ok || info.Delegated {
		t.Fatalf("GroupInfo(/work/a) = %+v, %v; want not delegated", info, ok)
	}
}

func TestRevokeDelegationCascadesAndIsIdempotent(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	mustCreateGroup(t, g, "/work/b", "/work")
	for _, path := range []string{"/work", "/work/a", "/work/b"} {
		if _, err := g.Delegate(path, "ops"); err != nil {
			t.Fatalf("Delegate(%q) failed: %v", path, err)
		}
	}
	if got := g.RevokeDelegation("/work"); got != 3 {
		t.Fatalf("RevokeDelegation(/work) = %d, want 3", got)
	}
	for _, path := range []string{"/work", "/work/a", "/work/b"} {
		info, ok := g.GroupInfo(path)
		if !ok || !info.Revoked {
			t.Fatalf("GroupInfo(%q) = %+v, %v; want revoked", path, info, ok)
		}
	}
	if got := g.RevokeDelegation("/work"); got != 0 {
		t.Fatalf("second RevokeDelegation(/work) = %d, want 0", got)
	}
}

func TestRevokedSubtreeRejectsChanges(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	mustEnableControllers(t, g, "/", "cpu")
	mustEnableControllers(t, g, "/work", "cpu")
	if _, err := g.Delegate("/work", "ops"); err != nil {
		t.Fatalf("Delegate(/work) failed: %v", err)
	}
	if got := g.RevokeDelegation("/work"); got != 1 {
		t.Fatalf("RevokeDelegation(/work) = %d, want 1", got)
	}
	if err := g.EnableControllers("/work/a", []string{"cpu"}); !errors.Is(err, impl.ErrDelegationRevoked) {
		t.Fatalf("controller enable under revoked subtree error = %v, want ErrDelegationRevoked", err)
	}
	if err := g.MigrateProcess(7, "/work/a"); !errors.Is(err, impl.ErrDelegationRevoked) {
		t.Fatalf("migration under revoked subtree error = %v, want ErrDelegationRevoked", err)
	}
	if err := g.CreateGroup("/work/c", "/work"); !errors.Is(err, impl.ErrDelegationRevoked) {
		t.Fatalf("create under revoked subtree error = %v, want ErrDelegationRevoked", err)
	}
}

func TestRemoveGroupGuards(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	if err := g.RemoveGroup("/"); !errors.Is(err, impl.ErrRootGroup) {
		t.Fatalf("RemoveGroup(/) error = %v, want ErrRootGroup", err)
	}
	if err := g.RemoveGroup("/work"); !errors.Is(err, impl.ErrGroupNotEmpty) {
		t.Fatalf("RemoveGroup(/work) error = %v, want ErrGroupNotEmpty", err)
	}
	mustMigrate(t, g, 9, "/work/a")
	if err := g.RemoveGroup("/work/a"); !errors.Is(err, impl.ErrGroupNotEmpty) {
		t.Fatalf("RemoveGroup(/work/a) error = %v, want ErrGroupNotEmpty", err)
	}
	mustMigrate(t, g, 9, "/")
	if err := g.RemoveGroup("/work/a"); err != nil {
		t.Fatalf("RemoveGroup(/work/a) failed: %v", err)
	}
	if _, ok := g.GroupInfo("/work/a"); ok {
		t.Fatal("GroupInfo(/work/a) found after removal")
	}
	if err := g.RemoveGroup("/work"); err != nil {
		t.Fatalf("RemoveGroup(/work) failed: %v", err)
	}
}

func TestSnapshotRestorePreservesTreeAndPlacement(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	mustCreateGroup(t, g, "/work/a", "/work")
	mustEnableControllers(t, g, "/", "cpu", "memory")
	mustEnableControllers(t, g, "/work", "cpu")
	mustEnableControllers(t, g, "/work/a", "cpu")
	mustMigrate(t, g, 11, "/work/a")
	if _, err := g.Delegate("/work", "ops"); err != nil {
		t.Fatalf("Delegate(/work) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCgroupGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.GroupInfo("/work/a")
	if !ok || info.Processes != 1 || len(info.Controllers) != 1 || info.Controllers[0] != "cpu" {
		t.Fatalf("restored /work/a = %+v, %v; want one process and cpu controller", info, ok)
	}
	parent, ok := restored.GroupInfo("/work")
	if !ok || !parent.Delegated || parent.DelegationHolder != "ops" || parent.Processes != 0 {
		t.Fatalf("restored /work = %+v, %v; want delegated to ops", parent, ok)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.GroupInfo("/work"); !ok {
		t.Fatal("GroupInfo(/work) missing after bad restore")
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentMigrationsAreAtomic(t *testing.T) {
	g := newCgroupGuard()
	mustCreateGroup(t, g, "/work", "/")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs <- g.MigrateProcess(2000+idx, "/work")
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent MigrateProcess error = %v", err)
		}
	}
	if got := g.ProcessCount("/work"); got != workers {
		t.Fatalf("ProcessCount(/work) = %d, want %d", got, workers)
	}
	if _, err := g.Snapshot(); err != nil {
		t.Fatalf("Snapshot after concurrent migration failed: %v", err)
	}
}
