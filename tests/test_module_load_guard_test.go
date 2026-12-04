package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch58-go-safety-sys-10"
)

func newGate(t *testing.T) *impl.ModuleLoadGuard {
	t.Helper()
	g := impl.NewModuleLoadGuard(impl.Policy{
		RequireSignature: true,
		AllowedSigners:   []string{"vendor-a"},
		ModuleLimit:      5,
	})
	if err := g.SetKernelRelease("6.8.0-gsb"); err != nil {
		t.Fatalf("set kernel: %v", err)
	}
	return g
}

func mod(name string, deps ...string) impl.ModuleSpec {
	return impl.ModuleSpec{
		Name:         name,
		Version:      "1.0",
		Vermagic:     "6.8.0-gsb",
		Signer:       "vendor-a",
		Signed:       true,
		Dependencies: deps,
	}
}

func TestSetPolicyRejectsInvalidPolicy(t *testing.T) {
	g := impl.NewModuleLoadGuard(impl.Policy{ModuleLimit: 1})
	if err := g.SetPolicy(impl.Policy{ModuleLimit: 0}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("zero limit err = %v, want ErrInvalidPolicy", err)
	}
	if err := g.SetPolicy(impl.Policy{RequireSignature: true, ModuleLimit: 5}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("missing signers err = %v, want ErrInvalidPolicy", err)
	}
}

func TestSetKernelRelease(t *testing.T) {
	g := impl.NewModuleLoadGuard(impl.Policy{ModuleLimit: 2})
	if err := g.SetKernelRelease(""); !errors.Is(err, impl.ErrInvalidKernel) {
		t.Fatalf("empty kernel err = %v, want ErrInvalidKernel", err)
	}
	if err := g.SetKernelRelease("6.8.0-gsb"); err != nil {
		t.Fatalf("set kernel: %v", err)
	}
	if g.KernelRelease() != "6.8.0-gsb" {
		t.Fatalf("kernel = %q", g.KernelRelease())
	}
}

func TestRequestLoadSingleModule(t *testing.T) {
	g := newGate(t)
	result, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{mod("netdrv")}})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !reflect.DeepEqual(result.Loaded, []string{"netdrv"}) {
		t.Fatalf("loaded = %v, want [netdrv]", result.Loaded)
	}
	view, ok := g.Module("netdrv")
	if !ok || view.Version != "1.0" || !view.Signed {
		t.Fatalf("module view = %+v ok=%v", view, ok)
	}
	if got := len(g.Loaded()); got != 1 {
		t.Fatalf("loaded count = %d, want 1", got)
	}
}

func TestRequestLoadRejectsMissingDependency(t *testing.T) {
	g := newGate(t)
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{mod("top", "ghost")}}); !errors.Is(err, impl.ErrMissingDependency) {
		t.Fatalf("missing dep err = %v, want ErrMissingDependency", err)
	}
	if got := g.Stats().Loaded; got != 0 {
		t.Fatalf("loaded = %d, want 0", got)
	}
}

func TestRequestLoadRejectsDependencyCycle(t *testing.T) {
	g := newGate(t)
	req := impl.LoadRequest{Modules: []impl.ModuleSpec{mod("a", "b"), mod("b", "a")}}
	if _, err := g.RequestLoad(req); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("cycle err = %v, want ErrDependencyCycle", err)
	}
	if _, ok := g.Module("a"); ok {
		t.Fatal("cycle request partially loaded")
	}
}

func TestRequestLoadRejectsDuplicateModule(t *testing.T) {
	g := newGate(t)
	req := impl.LoadRequest{Modules: []impl.ModuleSpec{mod("dup"), mod("dup")}}
	if _, err := g.RequestLoad(req); !errors.Is(err, impl.ErrDuplicateModule) {
		t.Fatalf("duplicate err = %v, want ErrDuplicateModule", err)
	}
}

func TestRequestLoadRejectsUnsignedModule(t *testing.T) {
	g := newGate(t)
	spec := mod("unsigned")
	spec.Signed = false
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{spec}}); !errors.Is(err, impl.ErrUnsignedModule) {
		t.Fatalf("unsigned err = %v, want ErrUnsignedModule", err)
	}
}

func TestRequestLoadRejectsUnlistedSigner(t *testing.T) {
	g := newGate(t)
	spec := mod("foreign")
	spec.Signer = "vendor-b"
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{spec}}); !errors.Is(err, impl.ErrSignerNotAllowed) {
		t.Fatalf("signer err = %v, want ErrSignerNotAllowed", err)
	}
}

func TestRequestLoadRejectsVermagicMismatch(t *testing.T) {
	g := newGate(t)
	spec := mod("oldmod")
	spec.Vermagic = "5.15.0-other"
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{spec}}); !errors.Is(err, impl.ErrVermagicMismatch) {
		t.Fatalf("vermagic err = %v, want ErrVermagicMismatch", err)
	}
}

func TestRequestLoadEnforcesModuleLimit(t *testing.T) {
	g := impl.NewModuleLoadGuard(impl.Policy{RequireSignature: true, AllowedSigners: []string{"vendor-a"}, ModuleLimit: 2})
	if err := g.SetKernelRelease("6.8.0-gsb"); err != nil {
		t.Fatalf("kernel: %v", err)
	}
	req := impl.LoadRequest{Modules: []impl.ModuleSpec{mod("a"), mod("b"), mod("c")}}
	if _, err := g.RequestLoad(req); !errors.Is(err, impl.ErrModuleLimit) {
		t.Fatalf("limit err = %v, want ErrModuleLimit", err)
	}
	if got := len(g.Loaded()); got != 0 {
		t.Fatalf("partial load under limit error: %d", got)
	}
}

func TestRequestLoadIsAtomicAcrossClosure(t *testing.T) {
	g := newGate(t)
	bad := mod("top", "base")
	bad.Vermagic = "5.0"
	req := impl.LoadRequest{Modules: []impl.ModuleSpec{mod("base"), bad}}
	if _, err := g.RequestLoad(req); !errors.Is(err, impl.ErrVermagicMismatch) {
		t.Fatalf("atomic err = %v, want ErrVermagicMismatch", err)
	}
	if _, ok := g.Module("base"); ok {
		t.Fatal("dependency loaded despite failed closure")
	}
}

func TestRequestLoadUsesTopologicalOrder(t *testing.T) {
	g := newGate(t)
	req := impl.LoadRequest{Modules: []impl.ModuleSpec{
		mod("top", "mid"),
		mod("base"),
		mod("mid", "base"),
	}}
	result, err := g.RequestLoad(req)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !reflect.DeepEqual(result.Loaded, []string{"base", "mid", "top"}) {
		t.Fatalf("load order = %v, want [base mid top]", result.Loaded)
	}
}

func TestUnloadChecksDependentsAndKernelBusy(t *testing.T) {
	g := newGate(t)
	req := impl.LoadRequest{Modules: []impl.ModuleSpec{mod("base"), mod("top", "base")}}
	if _, err := g.RequestLoad(req); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := g.SetKernelRelease("6.8.1-gsb"); !errors.Is(err, impl.ErrKernelBusy) {
		t.Fatalf("kernel busy err = %v, want ErrKernelBusy", err)
	}
	if err := g.Unload("base"); !errors.Is(err, impl.ErrHasDependents) {
		t.Fatalf("unload base err = %v, want ErrHasDependents", err)
	}
	if err := g.Unload("top"); err != nil {
		t.Fatalf("unload top: %v", err)
	}
	if err := g.Unload("base"); err != nil {
		t.Fatalf("unload base: %v", err)
	}
	if err := g.Unload("top"); !errors.Is(err, impl.ErrModuleNotLoaded) {
		t.Fatalf("unload missing err = %v, want ErrModuleNotLoaded", err)
	}
}

func TestPolicyDeniesAndAllowlists(t *testing.T) {
	g := newGate(t)
	policy := g.Policy()
	policy.DeniedModules = []string{"badmod"}
	if err := g.SetPolicy(policy); err != nil {
		t.Fatalf("set deny policy: %v", err)
	}
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{mod("badmod")}}); !errors.Is(err, impl.ErrModuleDenied) {
		t.Fatalf("deny err = %v, want ErrModuleDenied", err)
	}
	policy = g.Policy()
	policy.DeniedModules = nil
	policy.AllowedModules = []string{"goodmod"}
	if err := g.SetPolicy(policy); err != nil {
		t.Fatalf("set allow policy: %v", err)
	}
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{mod("othermod")}}); !errors.Is(err, impl.ErrModuleDenied) {
		t.Fatalf("allowlist err = %v, want ErrModuleDenied", err)
	}
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{mod("goodmod")}}); err != nil {
		t.Fatalf("allowed module: %v", err)
	}
}

func TestSnapshotRestoreKeepsTaintAndModules(t *testing.T) {
	g := impl.NewModuleLoadGuard(impl.Policy{AllowedSigners: []string{"vendor-a"}, ModuleLimit: 4})
	if err := g.SetKernelRelease("6.8.0-gsb"); err != nil {
		t.Fatalf("kernel: %v", err)
	}
	spec := mod("unsigned")
	spec.Signed = false
	if _, err := g.RequestLoad(impl.LoadRequest{Modules: []impl.ModuleSpec{spec}}); err != nil {
		t.Fatalf("permissive load: %v", err)
	}
	if !g.Taint() {
		t.Fatal("unsigned load did not set taint")
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := impl.NewModuleLoadGuard(impl.Policy{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !restored.Taint() {
		t.Fatal("taint lost after restore")
	}
	if view, ok := restored.Module("unsigned"); !ok || view.Signed {
		t.Fatalf("restored module = %+v ok=%v", view, ok)
	}
	if err := restored.Restore([]byte("invalid")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Module("unsigned"); !ok {
		t.Fatal("module lost after bad restore")
	}
}
