package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-sys-02"
)

const all = impl.AccessAll

func newLandlockGuard() *impl.LandlockRulesetGuard {
	return impl.NewLandlockRulesetGuard(impl.LandlockConfig{
		ABI:       3,
		BaseMask:  all,
		MaxLayers: 4,
	})
}

func mustLayer(t *testing.T, g *impl.LandlockRulesetGuard, id string, handled impl.AccessMask) impl.RulesetLayer {
	t.Helper()
	layer, err := g.AddLayer(id, handled)
	if err != nil {
		t.Fatalf("AddLayer(%q) failed: %v", id, err)
	}
	return layer
}

func mustRule(t *testing.T, g *impl.LandlockRulesetGuard, id, path string, access impl.AccessMask) {
	t.Helper()
	if err := g.AddPathRule(id, path, access); err != nil {
		t.Fatalf("AddPathRule(%q, %q) failed: %v", id, path, err)
	}
}

func mustCommit(t *testing.T, g *impl.LandlockRulesetGuard, id string) impl.RulesetLayer {
	t.Helper()
	layer, err := g.CommitLayer(id)
	if err != nil {
		t.Fatalf("CommitLayer(%q) failed: %v", id, err)
	}
	return layer
}

func TestAddLayerCreatesDraft(t *testing.T) {
	g := newLandlockGuard()
	layer := mustLayer(t, g, "layer-a", impl.AccessReadFile|impl.AccessWriteFile)
	if layer.Status != impl.LayerDraft {
		t.Fatalf("status = %q, want draft", layer.Status)
	}
	if layer.LayerID != "layer-a" || layer.Handled != impl.AccessReadFile|impl.AccessWriteFile {
		t.Fatalf("layer = %+v, want layer-a with read|write", layer)
	}
	if got := g.LayerCount(); got != 0 {
		t.Fatalf("committed count = %d, want 0", got)
	}
	if got := g.DraftCount(); got != 1 {
		t.Fatalf("draft count = %d, want 1", got)
	}
	if _, ok := g.Layer("layer-a"); !ok {
		t.Fatal("Layer(layer-a) not found")
	}
	if _, err := g.AddLayer("layer-a", impl.AccessReadFile); !errors.Is(err, impl.ErrLayerExists) {
		t.Fatalf("duplicate layer error = %v, want ErrLayerExists", err)
	}
	if _, err := g.AddLayer(" ", impl.AccessReadFile); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("blank layer error = %v, want ErrInvalidLayer", err)
	}
}

func TestAddLayerRejectsInvalidMaskABIAndLimit(t *testing.T) {
	g := newLandlockGuard()
	if _, err := g.AddLayer("zero", 0); !errors.Is(err, impl.ErrInvalidAccess) {
		t.Fatalf("zero mask error = %v, want ErrInvalidAccess", err)
	}
	if _, err := g.AddLayer("unknown", impl.AccessMask(1<<20)); !errors.Is(err, impl.ErrInvalidAccess) {
		t.Fatalf("unknown bit error = %v, want ErrInvalidAccess", err)
	}
	old := impl.NewLandlockRulesetGuard(impl.LandlockConfig{ABI: 1, BaseMask: all, MaxLayers: 2})
	if _, err := old.AddLayer("modern", impl.AccessMakeDir); !errors.Is(err, impl.ErrUnsupportedABI) {
		t.Fatalf("ABI1 MakeDir error = %v, want ErrUnsupportedABI", err)
	}
	limited := impl.NewLandlockRulesetGuard(impl.LandlockConfig{ABI: 3, BaseMask: all, MaxLayers: 1})
	mustLayer(t, limited, "only", impl.AccessReadFile)
	mustRule(t, limited, "only", "/", impl.AccessReadFile)
	mustCommit(t, limited, "only")
	if _, err := limited.AddLayer("second", impl.AccessReadFile); !errors.Is(err, impl.ErrLayerLimit) {
		t.Fatalf("over layer limit error = %v, want ErrLayerLimit", err)
	}
}

func TestAddPathRuleValidatesPath(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "layer-p", all)
	if err := g.AddPathRule("layer-p", "relative", impl.AccessReadFile); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidPath", err)
	}
	if err := g.AddPathRule("layer-p", "/srv/../etc", impl.AccessReadFile); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("dotdot error = %v, want ErrInvalidPath", err)
	}
	if err := g.AddPathRule("layer-p", "/srv//data", impl.AccessReadFile); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("double slash error = %v, want ErrInvalidPath", err)
	}
	if err := g.AddPathRule("layer-p", "/", impl.AccessReadFile); err != nil {
		t.Fatalf("root rule failed: %v", err)
	}
	if err := g.AddPathRule("layer-p", "/", impl.AccessReadFile); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("duplicate rule error = %v, want ErrDuplicateRule", err)
	}
	layer, _ := g.Layer("layer-p")
	if len(layer.Rules) != 1 || layer.Rules[0].Path != "/" {
		t.Fatalf("rules = %+v, want one root rule", layer.Rules)
	}
}

func TestAddPathRuleRequiresHandledAndDraft(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "layer-h", impl.AccessReadFile)
	if err := g.AddPathRule("layer-h", "/srv", 0); !errors.Is(err, impl.ErrInvalidAccess) {
		t.Fatalf("zero rule access error = %v, want ErrInvalidAccess", err)
	}
	if err := g.AddPathRule("layer-h", "/srv", impl.AccessWriteFile); !errors.Is(err, impl.ErrInvalidAccess) {
		t.Fatalf("outside handled error = %v, want ErrInvalidAccess", err)
	}
	if err := g.AddPathRule("missing", "/srv", impl.AccessReadFile); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("missing layer error = %v, want ErrLayerNotFound", err)
	}
	mustRule(t, g, "layer-h", "/srv", impl.AccessReadFile)
	mustCommit(t, g, "layer-h")
	if err := g.AddPathRule("layer-h", "/srv", impl.AccessReadFile); !errors.Is(err, impl.ErrLayerNotDraft) {
		t.Fatalf("committed rule error = %v, want ErrLayerNotDraft", err)
	}
}

func TestCommitLayerNarrowsEffectiveMask(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "wide", all)
	mustRule(t, g, "wide", "/", all)
	wide := mustCommit(t, g, "wide")
	if wide.Status != impl.LayerCommitted || wide.CommittedSeq != 1 {
		t.Fatalf("committed layer = %+v, want committed seq 1", wide)
	}
	if got := g.EffectiveMask(); got != all {
		t.Fatalf("effective after wide = %b, want all", got)
	}
	narrow := impl.AccessReadFile | impl.AccessWriteFile
	mustLayer(t, g, "narrow", narrow)
	mustRule(t, g, "narrow", "/", narrow)
	mustCommit(t, g, "narrow")
	if got := g.EffectiveMask(); got != narrow {
		t.Fatalf("effective after narrow = %b, want %b", got, narrow)
	}
	if got := g.LayerCount(); got != 2 {
		t.Fatalf("layer count = %d, want 2", got)
	}
	if got := g.DraftCount(); got != 0 {
		t.Fatalf("draft count = %d, want 0", got)
	}
}

func TestCommitLayerRejectsWidening(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "base", impl.AccessReadFile)
	mustRule(t, g, "base", "/", impl.AccessReadFile)
	mustCommit(t, g, "base")
	mustLayer(t, g, "wider", impl.AccessReadFile|impl.AccessWriteFile)
	mustRule(t, g, "wider", "/", impl.AccessReadFile|impl.AccessWriteFile)
	if _, err := g.CommitLayer("wider"); !errors.Is(err, impl.ErrWidenForbidden) {
		t.Fatalf("widen commit error = %v, want ErrWidenForbidden", err)
	}
	if got := g.LayerCount(); got != 1 {
		t.Fatalf("layer count = %d, want 1", got)
	}
	if got := g.EffectiveMask(); got != impl.AccessReadFile {
		t.Fatalf("effective mask = %b, want read only", got)
	}
}

func TestAllowedUsesDeepestPathRule(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "paths", all)
	mustRule(t, g, "paths", "/", impl.AccessReadFile)
	mustRule(t, g, "paths", "/srv", impl.AccessReadFile|impl.AccessWriteFile)
	mustCommit(t, g, "paths")
	if got := g.Allowed("/srv/tenant/file.txt"); got != impl.AccessReadFile|impl.AccessWriteFile {
		t.Fatalf("allowed under /srv = %b, want read|write", got)
	}
	if got := g.Allowed("/"); got != impl.AccessReadFile {
		t.Fatalf("allowed root = %b, want read", got)
	}
	if got := g.Allowed("/other/file"); got != impl.AccessReadFile {
		t.Fatalf("allowed other = %b, want read", got)
	}
}

func TestAllowedDeniesWhenNoRuleMatches(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "one", all)
	mustRule(t, g, "one", "/srv/data", impl.AccessReadFile)
	mustCommit(t, g, "one")
	if got := g.Allowed("/srv/data/file"); got != impl.AccessReadFile {
		t.Fatalf("allowed data = %b, want read", got)
	}
	if got := g.Allowed("/srv/other"); got != 0 {
		t.Fatalf("allowed other = %b, want 0", got)
	}
	if got := g.Allowed("/srv/datax"); got != 0 {
		t.Fatalf("prefix sibling = %b, want 0", got)
	}
}

func TestCheckAccess(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "check", all)
	mustRule(t, g, "check", "/", impl.AccessReadFile|impl.AccessWriteFile)
	mustCommit(t, g, "check")
	if err := g.Check("/srv/file", impl.AccessReadFile); err != nil {
		t.Fatalf("allowed check failed: %v", err)
	}
	if err := g.Check("/srv/file", impl.AccessReadFile|impl.AccessWriteFile); err != nil {
		t.Fatalf("combined allowed check failed: %v", err)
	}
	if err := g.Check("/srv/file", impl.AccessExecute); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("denied check error = %v, want ErrAccessDenied", err)
	}
	if err := g.Check("/srv/file", 0); !errors.Is(err, impl.ErrInvalidAccess) {
		t.Fatalf("zero requested error = %v, want ErrInvalidAccess", err)
	}
	if err := g.Check("relative", impl.AccessReadFile); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("bad path error = %v, want ErrInvalidPath", err)
	}
}

func TestMultipleLayersIntersectPermissions(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "first", impl.AccessReadFile|impl.AccessWriteFile)
	mustRule(t, g, "first", "/srv", impl.AccessReadFile|impl.AccessWriteFile)
	mustCommit(t, g, "first")
	mustLayer(t, g, "second", impl.AccessReadFile)
	mustRule(t, g, "second", "/srv", impl.AccessReadFile)
	mustCommit(t, g, "second")
	if got := g.Allowed("/srv/file"); got != impl.AccessReadFile {
		t.Fatalf("intersected allowed = %b, want read", got)
	}
	if err := g.Check("/srv/file", impl.AccessWriteFile); !errors.Is(err, impl.ErrAccessDenied) {
		t.Fatalf("write after intersection error = %v, want ErrAccessDenied", err)
	}
}

func TestAbortLayerDiscardsDraft(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "draft", all)
	mustRule(t, g, "draft", "/srv", impl.AccessReadFile)
	if err := g.AbortLayer("draft"); err != nil {
		t.Fatalf("AbortLayer failed: %v", err)
	}
	if _, ok := g.Layer("draft"); ok {
		t.Fatal("aborted draft still visible")
	}
	if got := g.DraftCount(); got != 0 {
		t.Fatalf("draft count = %d, want 0", got)
	}
	if _, err := g.CommitLayer("draft"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("commit aborted error = %v, want ErrLayerNotFound", err)
	}
}

func TestRemoveLastLayerRestoresPreviousMask(t *testing.T) {
	g := newLandlockGuard()
	rw := impl.AccessReadFile | impl.AccessWriteFile
	mustLayer(t, g, "one", rw)
	mustRule(t, g, "one", "/", rw)
	mustCommit(t, g, "one")
	mustLayer(t, g, "two", impl.AccessReadFile)
	mustRule(t, g, "two", "/", impl.AccessReadFile)
	mustCommit(t, g, "two")
	if got := g.Allowed("/"); got != impl.AccessReadFile {
		t.Fatalf("allowed before pop = %b, want read", got)
	}
	removed, ok := g.RemoveLastLayer()
	if !ok || removed.LayerID != "two" {
		t.Fatalf("removed = %+v, %v; want two,true", removed, ok)
	}
	if got := g.Allowed("/"); got != rw {
		t.Fatalf("allowed after pop = %b, want read|write", got)
	}
	if _, ok := g.RemoveLastLayer(); !ok {
		t.Fatal("second pop failed")
	}
	if _, ok := g.RemoveLastLayer(); ok {
		t.Fatal("third pop succeeded, want false")
	}
	if got := g.EffectiveMask(); got != all {
		t.Fatalf("effective after empty = %b, want base", got)
	}
}

func TestSnapshotRestoreKeepsStackAndDraft(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "committed", impl.AccessReadFile|impl.AccessWriteFile)
	mustRule(t, g, "committed", "/srv", impl.AccessReadFile|impl.AccessWriteFile)
	mustCommit(t, g, "committed")
	mustLayer(t, g, "pending", impl.AccessReadFile)
	mustRule(t, g, "pending", "/srv", impl.AccessReadFile)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLandlockGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.LayerCount(); got != 1 {
		t.Fatalf("restored committed count = %d, want 1", got)
	}
	if got := restored.DraftCount(); got != 1 {
		t.Fatalf("restored draft count = %d, want 1", got)
	}
	if got := restored.Allowed("/srv/file"); got != impl.AccessReadFile|impl.AccessWriteFile {
		t.Fatalf("restored allowed = %b, want read|write", got)
	}
	draft, ok := restored.Layer("pending")
	if !ok || draft.Status != impl.LayerDraft {
		t.Fatalf("restored draft = %+v, %v; want draft", draft, ok)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newLandlockGuard()
	mustLayer(t, g, "keep", impl.AccessReadFile)
	mustRule(t, g, "keep", "/", impl.AccessReadFile)
	mustCommit(t, g, "keep")
	if err := g.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.LayerCount(); got != 1 {
		t.Fatalf("layer count after bad restore = %d, want 1", got)
	}
	if got := g.Allowed("/"); got != impl.AccessReadFile {
		t.Fatalf("allowed after bad restore = %b, want read", got)
	}
}

func TestConcurrentCommitHasSingleWinner(t *testing.T) {
	g := newLandlockGuard()
	rw := impl.AccessReadFile | impl.AccessWriteFile
	re := impl.AccessReadFile | impl.AccessExecute
	mustLayer(t, g, "left", rw)
	mustRule(t, g, "left", "/", rw)
	mustLayer(t, g, "right", re)
	mustRule(t, g, "right", "/", re)
	const workers = 2
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for _, id := range []string{"left", "right"} {
		wg.Add(1)
		go func(layerID string) {
			defer wg.Done()
			_, err := g.CommitLayer(layerID)
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrWidenForbidden):
		default:
			t.Fatalf("concurrent commit error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("commit winners = %d, want 1", wins)
	}
	if got := g.LayerCount(); got != 1 {
		t.Fatalf("committed layers = %d, want 1", got)
	}
}
