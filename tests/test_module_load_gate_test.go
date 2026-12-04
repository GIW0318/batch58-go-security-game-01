package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-sys-04"
)

func gateConfig() impl.GateConfig {
	return impl.GateConfig{MaxLoaded: 3, MaxAllowlist: 2}
}

func newGate(cfg impl.GateConfig) *impl.ModuleLoadGate {
	return impl.NewModuleLoadGate(cfg)
}

func moduleRequest(name, digest, signature string) impl.ModuleRequest {
	return impl.ModuleRequest{Name: name, Digest: digest, Signature: signature}
}

func mustLoad(t *testing.T, g *impl.ModuleLoadGate, name, digest, signature string) impl.LoadVerdict {
	t.Helper()
	verdict, err := g.Load(moduleRequest(name, digest, signature))
	if err != nil {
		t.Fatalf("Load(%q) failed: %v", name, err)
	}
	return verdict
}

func TestLoadValidModule(t *testing.T) {
	g := newGate(gateConfig())
	verdict := mustLoad(t, g, "m1", "d1", impl.SigValid)
	if verdict.Module.RefCount != 1 || verdict.Module.Digest != "d1" {
		t.Fatalf("verdict = %+v, want one reference to d1", verdict)
	}
	if verdict.Tainted || len(verdict.TaintFlags) != 0 {
		t.Fatalf("verdict = %+v, want untainted", verdict)
	}
	if count := g.ModuleCount(); count != 1 {
		t.Fatalf("module count = %d, want 1", count)
	}
	state, ok := g.Lookup("m1")
	if !ok || state.RefCount != 1 {
		t.Fatalf("lookup = %+v/%v, want one reference", state, ok)
	}
}

func TestLoadRejectsInvalidRequestsAndSignature(t *testing.T) {
	g := newGate(gateConfig())
	if _, err := g.Load(moduleRequest("", "d1", impl.SigValid)); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("blank name error = %v, want ErrInvalidModule", err)
	}
	if _, err := g.Load(moduleRequest("m1", " ", impl.SigValid)); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("blank digest error = %v, want ErrInvalidModule", err)
	}
	if _, err := g.Load(moduleRequest("m1", "d1", "bogus")); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("bogus signature state error = %v, want ErrInvalidModule", err)
	}
	if _, err := g.Load(moduleRequest("m1", "d1", impl.SigInvalid)); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("invalid signature error = %v, want ErrBadSignature", err)
	}
	if count := g.ModuleCount(); count != 0 {
		t.Fatalf("module count = %d, want 0", count)
	}
	if names := g.TaintFlags(); len(names) != 0 {
		t.Fatalf("taint flags = %v, want none", names)
	}
}

func TestUnsignedModuleTaintsUnderNone(t *testing.T) {
	g := newGate(gateConfig())
	verdict := mustLoad(t, g, "m2", "d2", impl.SigAbsent)
	if !verdict.Tainted || verdict.Module.RefCount != 1 {
		t.Fatalf("verdict = %+v, want tainted with one reference", verdict)
	}
	if !reflect.DeepEqual(g.TaintFlags(), []string{impl.TaintUnsigned}) {
		t.Fatalf("taint flags = %v, want [unsigned]", g.TaintFlags())
	}
}

func TestUnsignedRejectedUnderIntegrityUnlessAllowlisted(t *testing.T) {
	g := newGate(gateConfig())
	if err := g.SetLockdown(impl.ModeIntegrity); err != nil {
		t.Fatalf("SetLockdown failed: %v", err)
	}
	if _, err := g.Load(moduleRequest("m2", "d2", impl.SigAbsent)); !errors.Is(err, impl.ErrUnsignedRejected) {
		t.Fatalf("unsigned error = %v, want ErrUnsignedRejected", err)
	}
	if err := g.AllowDigest("d2"); err != nil {
		t.Fatalf("AllowDigest failed: %v", err)
	}
	verdict := mustLoad(t, g, "m2", "d2", impl.SigAbsent)
	if !verdict.Tainted {
		t.Fatalf("verdict = %+v, want tainted", verdict)
	}
	if !reflect.DeepEqual(g.TaintFlags(), []string{impl.TaintUnsigned}) {
		t.Fatalf("taint flags = %v, want [unsigned]", g.TaintFlags())
	}
}

func TestConfidentialityRejectsAllowlistedUnsigned(t *testing.T) {
	g := newGate(gateConfig())
	if err := g.SetLockdown(impl.ModeConfidentiality); err != nil {
		t.Fatalf("SetLockdown failed: %v", err)
	}
	if err := g.AllowDigest("d3"); err != nil {
		t.Fatalf("AllowDigest failed: %v", err)
	}
	if _, err := g.Load(moduleRequest("m3", "d3", impl.SigAbsent)); !errors.Is(err, impl.ErrUnsignedRejected) {
		t.Fatalf("allowlisted unsigned error = %v, want ErrUnsignedRejected", err)
	}
}

func TestUntrustedKeyPolicy(t *testing.T) {
	open := newGate(gateConfig())
	verdict := mustLoad(t, open, "m4", "d4", impl.SigUntrusted)
	if !verdict.Tainted {
		t.Fatalf("verdict = %+v, want tainted", verdict)
	}
	if !reflect.DeepEqual(open.TaintFlags(), []string{impl.TaintUntrustedKey}) {
		t.Fatalf("taint flags = %v, want [untrusted_key]", open.TaintFlags())
	}
	locked := newGate(gateConfig())
	if err := locked.SetLockdown(impl.ModeIntegrity); err != nil {
		t.Fatalf("SetLockdown failed: %v", err)
	}
	if _, err := locked.Load(moduleRequest("m4", "d4", impl.SigUntrusted)); !errors.Is(err, impl.ErrUntrustedRejected) {
		t.Fatalf("untrusted error = %v, want ErrUntrustedRejected", err)
	}
}

func TestLockdownOnlyTightens(t *testing.T) {
	g := newGate(gateConfig())
	if mode := g.Lockdown(); mode != impl.ModeNone {
		t.Fatalf("initial mode = %q, want none", mode)
	}
	if err := g.SetLockdown(impl.ModeIntegrity); err != nil {
		t.Fatalf("set integrity failed: %v", err)
	}
	if err := g.SetLockdown(impl.ModeNone); !errors.Is(err, impl.ErrLockdownRegress) {
		t.Fatalf("loosen error = %v, want ErrLockdownRegress", err)
	}
	if err := g.SetLockdown(impl.ModeConfidentiality); err != nil {
		t.Fatalf("set confidentiality failed: %v", err)
	}
	if err := g.SetLockdown(impl.ModeIntegrity); !errors.Is(err, impl.ErrLockdownRegress) {
		t.Fatalf("second loosen error = %v, want ErrLockdownRegress", err)
	}
	if err := g.SetLockdown("bogus"); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidMode", err)
	}
	if err := g.SetLockdown(impl.ModeConfidentiality); err != nil {
		t.Fatalf("same mode failed: %v", err)
	}
	if mode := g.Lockdown(); mode != impl.ModeConfidentiality {
		t.Fatalf("final mode = %q, want confidentiality", mode)
	}
}

func TestDuplicateLoadIncrementsRefCount(t *testing.T) {
	g := newGate(gateConfig())
	first := mustLoad(t, g, "m1", "d1", impl.SigValid)
	second := mustLoad(t, g, "m1", "d1", impl.SigValid)
	if first.Module.RefCount != 1 || second.Module.RefCount != 2 {
		t.Fatalf("refcounts = %d/%d, want 1/2", first.Module.RefCount, second.Module.RefCount)
	}
	if count := g.ModuleCount(); count != 1 {
		t.Fatalf("module count = %d, want 1", count)
	}
	if _, err := g.Load(moduleRequest("m1", "d9", impl.SigValid)); !errors.Is(err, impl.ErrModuleConflict) {
		t.Fatalf("digest conflict error = %v, want ErrModuleConflict", err)
	}
	after, err := g.Unload("m1")
	if err != nil {
		t.Fatalf("first Unload failed: %v", err)
	}
	if after.RefCount != 1 {
		t.Fatalf("refcount after unload = %d, want 1", after.RefCount)
	}
	if _, ok := g.Lookup("m1"); !ok {
		t.Fatal("module missing after first unload")
	}
	after, err = g.Unload("m1")
	if err != nil {
		t.Fatalf("second Unload failed: %v", err)
	}
	if after.RefCount != 0 {
		t.Fatalf("refcount after final unload = %d, want 0", after.RefCount)
	}
	if _, ok := g.Lookup("m1"); ok {
		t.Fatal("module still loaded after final unload")
	}
}

func TestModuleLimit(t *testing.T) {
	cfg := gateConfig()
	cfg.MaxLoaded = 2
	g := newGate(cfg)
	mustLoad(t, g, "m1", "d1", impl.SigValid)
	mustLoad(t, g, "m2", "d2", impl.SigValid)
	if _, err := g.Load(moduleRequest("m3", "d3", impl.SigValid)); !errors.Is(err, impl.ErrModuleLimit) {
		t.Fatalf("third module error = %v, want ErrModuleLimit", err)
	}
	verdict := mustLoad(t, g, "m1", "d1", impl.SigValid)
	if verdict.Module.RefCount != 2 {
		t.Fatalf("duplicate at limit refcount = %d, want 2", verdict.Module.RefCount)
	}
	if count := g.ModuleCount(); count != 2 {
		t.Fatalf("module count = %d, want 2", count)
	}
}

func TestUnloadValidation(t *testing.T) {
	g := newGate(gateConfig())
	if _, err := g.Unload(" "); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("blank unload error = %v, want ErrInvalidModule", err)
	}
	if _, err := g.Unload("missing"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("unknown unload error = %v, want ErrNotLoaded", err)
	}
	mustLoad(t, g, "m1", "d1", impl.SigValid)
	if _, err := g.Unload("m1"); err != nil {
		t.Fatalf("Unload failed: %v", err)
	}
	if _, err := g.Unload("m1"); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("second unload error = %v, want ErrNotLoaded", err)
	}
}

func TestLoadedNamesSorted(t *testing.T) {
	g := newGate(gateConfig())
	mustLoad(t, g, "m-c", "d3", impl.SigValid)
	mustLoad(t, g, "m-a", "d1", impl.SigValid)
	mustLoad(t, g, "m-b", "d2", impl.SigValid)
	if names := g.LoadedNames(); !reflect.DeepEqual(names, []string{"m-a", "m-b", "m-c"}) {
		t.Fatalf("names = %v, want [m-a m-b m-c]", names)
	}
}

func TestAllowlistValidationAndLimit(t *testing.T) {
	g := newGate(gateConfig())
	if err := g.AllowDigest(""); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if err := g.AllowDigest("d1"); err != nil {
		t.Fatalf("AllowDigest failed: %v", err)
	}
	if err := g.AllowDigest("d1"); !errors.Is(err, impl.ErrDigestExists) {
		t.Fatalf("duplicate digest error = %v, want ErrDigestExists", err)
	}
	if err := g.AllowDigest("d2"); err != nil {
		t.Fatalf("second AllowDigest failed: %v", err)
	}
	if err := g.AllowDigest("d3"); !errors.Is(err, impl.ErrAllowlistLimit) {
		t.Fatalf("third digest error = %v, want ErrAllowlistLimit", err)
	}
	if !g.IsAllowed("d1") || g.IsAllowed("d9") {
		t.Fatalf("allowlist lookup = %v/%v, want true/false", g.IsAllowed("d1"), g.IsAllowed("d9"))
	}
}

func TestConcurrentLoadKeepsSingleModule(t *testing.T) {
	g := newGate(gateConfig())
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Load(moduleRequest("m2", "d2", impl.SigAbsent))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent load error = %v", err)
		}
	}
	state, ok := g.Lookup("m2")
	if !ok || state.RefCount != workers {
		t.Fatalf("state = %+v/%v, want refcount %d", state, ok, workers)
	}
	if count := g.ModuleCount(); count != 1 {
		t.Fatalf("module count = %d, want 1", count)
	}
	if !reflect.DeepEqual(g.TaintFlags(), []string{impl.TaintUnsigned}) {
		t.Fatalf("taint flags = %v, want [unsigned]", g.TaintFlags())
	}
}

func TestSnapshotRestoreKeepsPolicyState(t *testing.T) {
	cfg := gateConfig()
	cfg.MaxLoaded = 4
	g := newGate(cfg)
	mustLoad(t, g, "m1", "d1", impl.SigValid)
	mustLoad(t, g, "m2", "d2", impl.SigAbsent)
	if err := g.SetLockdown(impl.ModeIntegrity); err != nil {
		t.Fatalf("SetLockdown failed: %v", err)
	}
	if err := g.AllowDigest("d9"); err != nil {
		t.Fatalf("AllowDigest failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if count := restored.ModuleCount(); count != 2 {
		t.Fatalf("module count = %d, want 2", count)
	}
	state, ok := restored.Lookup("m2")
	if !ok || state.RefCount != 1 || state.Signature != impl.SigAbsent {
		t.Fatalf("restored module = %+v/%v, want one unsigned reference", state, ok)
	}
	if !reflect.DeepEqual(restored.TaintFlags(), []string{impl.TaintUnsigned}) {
		t.Fatalf("taint flags = %v, want [unsigned]", restored.TaintFlags())
	}
	if mode := restored.Lockdown(); mode != impl.ModeIntegrity {
		t.Fatalf("lockdown = %q, want integrity", mode)
	}
	if !restored.IsAllowed("d9") {
		t.Fatal("allowlist lost after restore")
	}
	mustLoad(t, restored, "m3", "d9", impl.SigAbsent)
	if _, err := restored.Load(moduleRequest("m4", "d8", impl.SigAbsent)); !errors.Is(err, impl.ErrUnsignedRejected) {
		t.Fatalf("non-allowlisted unsigned error = %v, want ErrUnsignedRejected", err)
	}
	if !reflect.DeepEqual(restored.Config(), cfg) {
		t.Fatalf("config = %+v, want %+v", restored.Config(), cfg)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	g := newGate(gateConfig())
	mustLoad(t, g, "m1", "d1", impl.SigValid)
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if count := g.ModuleCount(); count != 1 {
		t.Fatalf("module count after bad restore = %d, want 1", count)
	}
	state, ok := g.Lookup("m1")
	if !ok || state.RefCount != 1 {
		t.Fatalf("module after bad restore = %+v/%v, want one reference", state, ok)
	}
	if flags := g.TaintFlags(); len(flags) != 0 {
		t.Fatalf("taint flags after bad restore = %v, want none", flags)
	}
	if names := g.LoadedNames(); !reflect.DeepEqual(names, []string{"m1"}) {
		t.Fatalf("names = %v, want [m1]", names)
	}
	if !reflect.DeepEqual(g.Config(), gateConfig()) {
		t.Fatalf("config = %+v, want %+v", g.Config(), gateConfig())
	}
}
