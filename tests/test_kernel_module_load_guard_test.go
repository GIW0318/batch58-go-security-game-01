package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-sys-07"
)

const testMagic = 0x4d4f44

func newModuleGuard() *impl.KernelModuleLoadGuard {
	return impl.NewKernelModuleLoadGuard(impl.ModuleGuardConfig{
		MaxModules:      8,
		MaxDependencies: 3,
		RequiredMagic:   testMagic,
		TrustedSigners:  []string{"vendor-a"},
	})
}

func moduleSpec(name string, deps ...string) impl.ModuleSpec {
	return impl.ModuleSpec{
		Name:         name,
		Version:      1,
		Magic:        testMagic,
		Signer:       "vendor-a",
		Signature:    "sig-" + name,
		Dependencies: deps,
	}
}

func mustLoad(t *testing.T, l *impl.KernelModuleLoadGuard, specs []impl.ModuleSpec) impl.LoadReport {
	t.Helper()
	report, err := l.LoadBatch(specs)
	if err != nil {
		t.Fatalf("LoadBatch failed: %v", err)
	}
	return report
}

func TestLoadSingleModule(t *testing.T) {
	l := newModuleGuard()
	report, err := l.LoadBatch([]impl.ModuleSpec{moduleSpec("core")})
	if err != nil {
		t.Fatalf("LoadBatch(core) failed: %v", err)
	}
	if !reflect.DeepEqual(report.Order, []string{"core"}) {
		t.Fatalf("load order = %v, want [core]", report.Order)
	}
	if report.Generation != 1 {
		t.Fatalf("report generation = %d, want 1", report.Generation)
	}
	state, ok := l.Status("core")
	if !ok {
		t.Fatal("Status(core) not found")
	}
	if state.State != impl.ModuleLoaded || state.RefCount != 0 || state.Tainted {
		t.Fatalf("state = %+v, want loaded, zero references, clean", state)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestInvalidSpecRejected(t *testing.T) {
	l := newModuleGuard()
	emptyName := moduleSpec("")
	if _, err := l.LoadBatch([]impl.ModuleSpec{emptyName}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("blank name error = %v, want ErrInvalidSpec", err)
	}
	zeroVersion := moduleSpec("bad-version")
	zeroVersion.Version = 0
	if _, err := l.LoadBatch([]impl.ModuleSpec{zeroVersion}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("zero version error = %v, want ErrInvalidSpec", err)
	}
	manyDeps := moduleSpec("bad-deps", "d1", "d2", "d3", "d4")
	if _, err := l.LoadBatch([]impl.ModuleSpec{manyDeps}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("too many dependencies error = %v, want ErrInvalidSpec", err)
	}
	if got := len(l.LoadedNames()); got != 0 {
		t.Fatalf("loaded modules after invalid specs = %d, want 0", got)
	}
}

func TestTrustedSignerEnforced(t *testing.T) {
	l := newModuleGuard()
	untrusted := moduleSpec("untrusted")
	untrusted.Signer = "vendor-b"
	if _, err := l.LoadBatch([]impl.ModuleSpec{untrusted}); !errors.Is(err, impl.ErrUntrustedSigner) {
		t.Fatalf("untrusted signer error = %v, want ErrUntrustedSigner", err)
	}
	if got := len(l.LoadedNames()); got != 0 {
		t.Fatalf("loaded modules after untrusted signer = %d, want 0", got)
	}
	mustLoad(t, l, []impl.ModuleSpec{moduleSpec("trusted")})
	if got := len(l.LoadedNames()); got != 1 {
		t.Fatalf("loaded modules after trusted signer = %d, want 1", got)
	}
}

func TestMagicMismatchRejected(t *testing.T) {
	l := newModuleGuard()
	wrongMagic := moduleSpec("wrong-magic")
	wrongMagic.Magic = 0x010203
	if _, err := l.LoadBatch([]impl.ModuleSpec{wrongMagic}); !errors.Is(err, impl.ErrMagicMismatch) {
		t.Fatalf("wrong magic error = %v, want ErrMagicMismatch", err)
	}
	if got := len(l.LoadedNames()); got != 0 {
		t.Fatalf("loaded modules after magic mismatch = %d, want 0", got)
	}
}

func TestBatchLoadsDependenciesFirst(t *testing.T) {
	l := newModuleGuard()
	report := mustLoad(t, l, []impl.ModuleSpec{
		moduleSpec("app", "lib"),
		moduleSpec("lib"),
	})
	if !reflect.DeepEqual(report.Order, []string{"lib", "app"}) {
		t.Fatalf("load order = %v, want [lib app]", report.Order)
	}
	state, ok := l.Status("app")
	if !ok {
		t.Fatal("Status(app) not found")
	}
	if !reflect.DeepEqual(state.Dependencies, []string{"lib"}) {
		t.Fatalf("app dependencies = %v, want [lib]", state.Dependencies)
	}
	if _, ok := l.Status("lib"); !ok {
		t.Fatal("Status(lib) not found after dependency-first load")
	}
}

func TestMissingDependencyRejectedAtomically(t *testing.T) {
	l := newModuleGuard()
	if _, err := l.LoadBatch([]impl.ModuleSpec{
		moduleSpec("app", "missing"),
		moduleSpec("lib"),
	}); !errors.Is(err, impl.ErrDependencyMissing) {
		t.Fatalf("missing dependency error = %v, want ErrDependencyMissing", err)
	}
	if got := len(l.LoadedNames()); got != 0 {
		t.Fatalf("loaded modules after missing dependency = %d, want 0", got)
	}
	if got := l.Generation(); got != 0 {
		t.Fatalf("generation after rejected load = %d, want 0", got)
	}
}

func TestDependencyCycleRejected(t *testing.T) {
	l := newModuleGuard()
	if _, err := l.LoadBatch([]impl.ModuleSpec{
		moduleSpec("alpha", "beta"),
		moduleSpec("beta", "alpha"),
	}); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("cycle error = %v, want ErrDependencyCycle", err)
	}
	if got := len(l.LoadedNames()); got != 0 {
		t.Fatalf("loaded modules after cycle = %d, want 0", got)
	}
}

func TestAlreadyLoadedRejectedAtomically(t *testing.T) {
	l := newModuleGuard()
	mustLoad(t, l, []impl.ModuleSpec{moduleSpec("lib")})
	if _, err := l.LoadBatch([]impl.ModuleSpec{
		moduleSpec("app", "lib"),
		moduleSpec("lib"),
	}); !errors.Is(err, impl.ErrAlreadyLoaded) {
		t.Fatalf("already loaded error = %v, want ErrAlreadyLoaded", err)
	}
	if _, ok := l.Status("app"); ok {
		t.Fatal("app was loaded although the call was rejected")
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("generation after rejected call = %d, want 1", got)
	}
}

func TestForcedLoadTaintsDependents(t *testing.T) {
	l := newModuleGuard()
	forced := moduleSpec("base")
	forced.Force = true
	forced.ForceReason = "unsigned vendor module"
	report := mustLoad(t, l, []impl.ModuleSpec{
		moduleSpec("app", "base"),
		forced,
	})
	if !reflect.DeepEqual(report.Order, []string{"base", "app"}) {
		t.Fatalf("load order = %v, want [base app]", report.Order)
	}
	base, ok := l.Status("base")
	if !ok || !base.Tainted || base.TaintReason == "" {
		t.Fatalf("base state = %+v (found=%v), want tainted with reason", base, ok)
	}
	app, ok := l.Status("app")
	if !ok || !app.Tainted {
		t.Fatalf("app state = %+v (found=%v), want tainted through dependency", app, ok)
	}
	if want := []string{"app", "base"}; !reflect.DeepEqual(l.TaintedNames(), want) {
		t.Fatalf("tainted names = %v, want %v", l.TaintedNames(), want)
	}
}

func TestUnloadInUseAndRefCount(t *testing.T) {
	l := newModuleGuard()
	mustLoad(t, l, []impl.ModuleSpec{moduleSpec("base")})
	mustLoad(t, l, []impl.ModuleSpec{moduleSpec("app", "base")})
	if err := l.Unload("base"); !errors.Is(err, impl.ErrInUse) {
		t.Fatalf("unload with dependent error = %v, want ErrInUse", err)
	}
	if err := l.Acquire("base"); err != nil {
		t.Fatalf("Acquire(base) failed: %v", err)
	}
	if err := l.Unload("app"); err != nil {
		t.Fatalf("Unload(app) failed: %v", err)
	}
	if err := l.Unload("base"); !errors.Is(err, impl.ErrInUse) {
		t.Fatalf("unload referenced module error = %v, want ErrInUse", err)
	}
	if err := l.Release("base"); err != nil {
		t.Fatalf("Release(base) failed: %v", err)
	}
	if err := l.Unload("base"); err != nil {
		t.Fatalf("Unload(base) after release failed: %v", err)
	}
	if _, ok := l.Status("base"); ok {
		t.Fatal("base still present after successful unload")
	}
}

func TestReleaseUnderflowAndUnknown(t *testing.T) {
	l := newModuleGuard()
	mustLoad(t, l, []impl.ModuleSpec{moduleSpec("core")})
	if err := l.Release("core"); !errors.Is(err, impl.ErrRefUnderflow) {
		t.Fatalf("release at zero error = %v, want ErrRefUnderflow", err)
	}
	if err := l.Acquire("missing"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("acquire unknown error = %v, want ErrNotLoaded", err)
	}
	if err := l.Release("missing"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("release unknown error = %v, want ErrNotLoaded", err)
	}
	if err := l.Unload("missing"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("unload unknown error = %v, want ErrNotLoaded", err)
	}
	state, ok := l.Status("core")
	if !ok || state.RefCount != 0 {
		t.Fatalf("core state after failed release = %+v (found=%v), want zero references", state, ok)
	}
}

func TestLoadedNamesDependentsSorted(t *testing.T) {
	l := newModuleGuard()
	mustLoad(t, l, []impl.ModuleSpec{
		moduleSpec("zeta"),
		moduleSpec("alpha"),
		moduleSpec("mid"),
		moduleSpec("app", "alpha"),
	})
	want := []string{"alpha", "app", "mid", "zeta"}
	if got := l.LoadedNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadedNames() = %v, want %v", got, want)
	}
	if got := l.Dependents("alpha"); !reflect.DeepEqual(got, []string{"app"}) {
		t.Fatalf("Dependents(alpha) = %v, want [app]", got)
	}
	if got := l.Dependents("zeta"); len(got) != 0 {
		t.Fatalf("Dependents(zeta) = %v, want empty", got)
	}
}

func TestModuleBudgetRejected(t *testing.T) {
	l := impl.NewKernelModuleLoadGuard(impl.ModuleGuardConfig{
		MaxModules:      2,
		MaxDependencies: 3,
		RequiredMagic:   testMagic,
		TrustedSigners:  []string{"vendor-a"},
	})
	if _, err := l.LoadBatch([]impl.ModuleSpec{
		moduleSpec("one"),
		moduleSpec("two"),
		moduleSpec("three"),
	}); !errors.Is(err, impl.ErrModuleBudget) {
		t.Fatalf("module budget error = %v, want ErrModuleBudget", err)
	}
	if got := len(l.LoadedNames()); got != 0 {
		t.Fatalf("loaded modules after budget rejection = %d, want 0", got)
	}
	mustLoad(t, l, []impl.ModuleSpec{moduleSpec("one"), moduleSpec("two")})
}

func TestSnapshotRestorePreservesGuard(t *testing.T) {
	l := newModuleGuard()
	forced := moduleSpec("base")
	forced.Force = true
	forced.ForceReason = "forced for hardware support"
	mustLoad(t, l, []impl.ModuleSpec{forced, moduleSpec("app", "base")})
	if err := l.Acquire("base"); err != nil {
		t.Fatalf("Acquire(base) failed: %v", err)
	}
	if err := l.Acquire("base"); err != nil {
		t.Fatalf("second Acquire(base) failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newModuleGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	base, ok := restored.Status("base")
	if !ok || base.RefCount != 2 || !base.Tainted || base.TaintReason == "" {
		t.Fatalf("restored base = %+v (found=%v), want two references and taint", base, ok)
	}
	app, ok := restored.Status("app")
	if !ok || !app.Tainted {
		t.Fatalf("restored app = %+v (found=%v), want tainted", app, ok)
	}
	if got := restored.Generation(); got != 1 {
		t.Fatalf("restored generation = %d, want 1", got)
	}
	if err := restored.Restore([]byte("not-a-ledger-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if after, ok := restored.Status("base"); !ok || after.RefCount != 2 {
		t.Fatalf("state after malformed restore = %+v (found=%v), want unchanged", after, ok)
	}
}

func TestConcurrentLoadExactlyOnce(t *testing.T) {
	l := newModuleGuard()
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.LoadBatch([]impl.ModuleSpec{moduleSpec("core")})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrAlreadyLoaded):
		default:
			t.Fatalf("concurrent load error = %v, want nil or ErrAlreadyLoaded", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted loads = %d, want exactly 1", accepted)
	}
	if got := len(l.LoadedNames()); got != 1 {
		t.Fatalf("loaded modules after race = %d, want 1", got)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("generation after race = %d, want 1", got)
	}
}
