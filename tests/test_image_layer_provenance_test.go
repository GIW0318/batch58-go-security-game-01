package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-vuln-10"
)

func newProvenance(maxLayers, maxEntries, maxPackages int) *impl.LayerProvenance {
	return impl.NewLayerProvenance(impl.ProvenanceConfig{
		MaxLayers:          maxLayers,
		MaxEntriesPerLayer: maxEntries,
		MaxTrackedPackages: maxPackages,
	})
}

func provenanceEntry(name, version, path, action string) impl.LayerEntry {
	return impl.LayerEntry{Name: name, Version: version, Path: path, Action: action}
}

func provenanceLayer(id, digest string, entries ...impl.LayerEntry) impl.LayerManifest {
	return impl.LayerManifest{LayerID: id, Digest: digest, Entries: entries}
}

func mustAddLayer(t *testing.T, p *impl.LayerProvenance, m impl.LayerManifest) impl.LayerReport {
	t.Helper()
	report, err := p.AddLayer(m)
	if err != nil {
		t.Fatalf("AddLayer(%q) failed: %v", m.LayerID, err)
	}
	return report
}

func TestAddLayerRejectsInvalidManifest(t *testing.T) {
	p := newProvenance(4, 8, 32)
	cases := []impl.LayerManifest{
		{LayerID: "", Digest: "d0"},
		{LayerID: "l1", Digest: " "},
		provenanceLayer("l2", "d2", provenanceEntry("", "1.0", "/usr/lib/a", impl.ActionAdd)),
		provenanceLayer("l3", "d3", provenanceEntry("zlib", "", "/usr/lib/a", impl.ActionAdd)),
		provenanceLayer("l4", "d4", provenanceEntry("zlib", "1.0", "/usr/lib/a", "upsert")),
	}
	for i, m := range cases {
		if _, err := p.AddLayer(m); !errors.Is(err, impl.ErrInvalidLayer) {
			t.Fatalf("case %d: AddLayer error = %v, want ErrInvalidLayer", i, err)
		}
	}
	if got := p.LayerCount(); got != 0 {
		t.Fatalf("layer count after invalid manifests = %d, want 0", got)
	}
}

func TestAddLayerRejectsDuplicateIdentity(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1", provenanceEntry("zlib", "1.2", "/usr/lib/libz.so", impl.ActionAdd)))
	if _, err := p.AddLayer(provenanceLayer("l1", "d2")); !errors.Is(err, impl.ErrLayerExists) {
		t.Fatalf("duplicate layer id error = %v, want ErrLayerExists", err)
	}
	if _, err := p.AddLayer(provenanceLayer("l2", "d1")); !errors.Is(err, impl.ErrDigestReuse) {
		t.Fatalf("duplicate digest error = %v, want ErrDigestReuse", err)
	}
	if got := p.LayerCount(); got != 1 {
		t.Fatalf("layer count = %d, want 1", got)
	}
}

func TestAddLayerAppliesAndAttributesEntries(t *testing.T) {
	p := newProvenance(4, 8, 32)
	report := mustAddLayer(t, p, provenanceLayer("base", "d-base",
		provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd),
		provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd),
	))
	if report.LayerID != "base" || report.Index != 0 || report.Visible != 2 || report.Hidden != 0 {
		t.Fatalf("layer report = %+v, want base index 0 visible 2 hidden 0", report)
	}
	zlib, ok := p.Resolve("zlib")
	if !ok {
		t.Fatal("Resolve(zlib) missing after add")
	}
	if zlib.Version != "1.2.13" || zlib.Path != "/usr/lib/libz.so" || zlib.LayerID != "base" || zlib.LayerIndex != 0 {
		t.Fatalf("resolved zlib = %+v, want version/path/base index", zlib)
	}
	if zlib.Status != impl.PackageVisible {
		t.Fatalf("resolved zlib status = %q, want visible", zlib.Status)
	}
	attr, ok := p.Attribute("zlib")
	if !ok || attr.LayerID != "base" || attr.Status != impl.PackageVisible {
		t.Fatalf("Attribute(zlib) = %+v, %v; want visible record from base", attr, ok)
	}
	if got := p.PackageCount(); got != 2 {
		t.Fatalf("package count = %d, want 2", got)
	}
}

func TestLaterLayerOverridesLowerVersion(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1", provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd)))
	mustAddLayer(t, p, provenanceLayer("l2", "d2", provenanceEntry("zlib", "1.3.1", "/usr/lib/libz.so", impl.ActionAdd)))
	pkg, ok := p.Resolve("zlib")
	if !ok || pkg.Version != "1.3.1" || pkg.LayerID != "l2" || pkg.LayerIndex != 1 {
		t.Fatalf("resolved zlib = %+v, %v; want 1.3.1 from l2 index 1", pkg, ok)
	}
	if got := p.PackageCount(); got != 1 {
		t.Fatalf("package count after override = %d, want 1", got)
	}
}

func TestRemoveEntryHidesPackage(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1",
		provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd),
		provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd),
	))
	mustAddLayer(t, p, provenanceLayer("l2", "d2", provenanceEntry("zlib", "", "", impl.ActionRemove)))
	if _, ok := p.Resolve("zlib"); ok {
		t.Fatal("Resolve(zlib) = found after removal, want hidden")
	}
	if _, ok := p.Resolve("openssl"); !ok {
		t.Fatal("Resolve(openssl) missing after unrelated removal")
	}
	tombstones := p.Tombstones()
	if len(tombstones) != 1 || tombstones[0] != "zlib" {
		t.Fatalf("tombstones = %v, want [zlib]", tombstones)
	}
	if _, found := p.Audit("zlib", []string{"1.2.13"}); found {
		t.Fatal("Audit(zlib) = found after removal, want hidden")
	}
	if got := p.PackageCount(); got != 1 {
		t.Fatalf("package count = %d, want 1", got)
	}
}

func TestOpaqueMarkerHidesLowerPrefixes(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1",
		provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd),
		provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd),
		provenanceEntry("tool", "0.9", "/usr/bin/tool", impl.ActionAdd),
	))
	report := mustAddLayer(t, p, provenanceLayer("l2", "d2",
		provenanceEntry("", "", "/usr/lib/", impl.ActionOpaque),
	))
	if report.Hidden != 2 || report.Visible != 1 {
		t.Fatalf("opaque report = %+v, want hidden 2 visible 1", report)
	}
	if _, ok := p.Resolve("zlib"); ok {
		t.Fatal("Resolve(zlib) = found under opaque marker, want hidden")
	}
	if _, ok := p.Resolve("openssl"); ok {
		t.Fatal("Resolve(openssl) = found under opaque marker, want hidden")
	}
	if _, ok := p.Resolve("tool"); !ok {
		t.Fatal("Resolve(tool) missing although outside opaque prefix")
	}
	tombstones := p.Tombstones()
	if len(tombstones) != 2 || tombstones[0] != "openssl" || tombstones[1] != "zlib" {
		t.Fatalf("tombstones = %v, want sorted [openssl zlib]", tombstones)
	}
}

func TestReadditionClearsTombstone(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1", provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd)))
	mustAddLayer(t, p, provenanceLayer("l2", "d2", provenanceEntry("zlib", "", "", impl.ActionRemove)))
	mustAddLayer(t, p, provenanceLayer("l3", "d3", provenanceEntry("zlib", "1.4.0", "/opt/lib/libz.so", impl.ActionAdd)))
	pkg, ok := p.Resolve("zlib")
	if !ok || pkg.Version != "1.4.0" || pkg.LayerID != "l3" || pkg.LayerIndex != 2 {
		t.Fatalf("resolved zlib = %+v, %v; want 1.4.0 from l3", pkg, ok)
	}
	if got := p.Tombstones(); len(got) != 0 {
		t.Fatalf("tombstones after readdition = %v, want empty", got)
	}
	if finding, found := p.Audit("zlib", []string{"1.2.13"}); !found || finding.BadVersion {
		t.Fatalf("audit after readdition = %+v, %v; want found with clean version", finding, found)
	}
	if finding, found := p.Audit("zlib", []string{"1.4.0"}); !found || !finding.BadVersion {
		t.Fatalf("audit of bad version = %+v, %v; want found with bad version", finding, found)
	}
}

func TestLayerBudgetRejectsExtraLayer(t *testing.T) {
	p := newProvenance(2, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1", provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd)))
	mustAddLayer(t, p, provenanceLayer("l2", "d2", provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd)))
	if _, err := p.AddLayer(provenanceLayer("l3", "d3")); !errors.Is(err, impl.ErrLayerBudget) {
		t.Fatalf("third layer error = %v, want ErrLayerBudget", err)
	}
	if got := p.LayerCount(); got != 2 {
		t.Fatalf("layer count at budget = %d, want 2", got)
	}
	if _, ok := p.Resolve("zlib"); !ok {
		t.Fatal("Resolve(zlib) missing after budget rejection")
	}
}

func TestEntryBudgetRejectsOversizedLayer(t *testing.T) {
	p := newProvenance(4, 2, 32)
	_, err := p.AddLayer(provenanceLayer("l1", "d1",
		provenanceEntry("a", "1", "/a", impl.ActionAdd),
		provenanceEntry("b", "1", "/b", impl.ActionAdd),
		provenanceEntry("c", "1", "/c", impl.ActionAdd),
	))
	if !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("oversized layer error = %v, want ErrEntryBudget", err)
	}
	if got := p.LayerCount(); got != 0 {
		t.Fatalf("layer count after budget rejection = %d, want 0", got)
	}
	if got := p.PackageCount(); got != 0 {
		t.Fatalf("package count after budget rejection = %d, want 0", got)
	}
}

func TestPackageBudgetRejectsNewNames(t *testing.T) {
	p := newProvenance(4, 8, 2)
	mustAddLayer(t, p, provenanceLayer("l1", "d1",
		provenanceEntry("a", "1", "/a", impl.ActionAdd),
		provenanceEntry("b", "1", "/b", impl.ActionAdd),
	))
	_, err := p.AddLayer(provenanceLayer("l2", "d2", provenanceEntry("c", "1", "/c", impl.ActionAdd)))
	if !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("package budget error = %v, want ErrEntryBudget", err)
	}
	if got := p.PackageCount(); got != 2 {
		t.Fatalf("package count at budget = %d, want 2", got)
	}
	report := mustAddLayer(t, p, provenanceLayer("l3", "d3", provenanceEntry("a", "2", "/a", impl.ActionAdd)))
	if report.Visible != 2 {
		t.Fatalf("override visible count = %d, want 2", report.Visible)
	}
	if pkg, ok := p.Resolve("a"); !ok || pkg.Version != "2" {
		t.Fatalf("resolved a = %+v, %v; want version 2", pkg, ok)
	}
}

func TestConcurrentSameLayerKeepsOne(t *testing.T) {
	p := newProvenance(4, 8, 32)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := p.AddLayer(provenanceLayer("l-race", layerDigest(n),
				provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd)))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrLayerExists):
		default:
			t.Fatalf("concurrent AddLayer error = %v, want nil or ErrLayerExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted layers = %d, want exactly 1", accepted)
	}
	if got := p.LayerCount(); got != 1 {
		t.Fatalf("layer count after race = %d, want 1", got)
	}
}

func layerDigest(n int) string {
	return "digest-" + string(rune('a'+n%26)) + "-" + string(rune('a'+n/26))
}

func TestVisiblePackagesSortedByName(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1",
		provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd),
		provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd),
		provenanceEntry("bzip2", "1.0.8", "/usr/lib/libbz2.so", impl.ActionAdd),
	))
	list := p.VisiblePackages()
	if len(list) != 3 {
		t.Fatalf("visible packages = %d, want 3", len(list))
	}
	want := []string{"bzip2", "openssl", "zlib"}
	for i, name := range want {
		if list[i].Name != name {
			t.Fatalf("visible[%d] = %q, want %q (full list %v)", i, list[i].Name, name, list)
		}
	}
	for _, pkg := range list {
		if pkg.LayerID != "l1" || pkg.LayerIndex != 0 || pkg.Status != impl.PackageVisible {
			t.Fatalf("visible package = %+v, want l1/index0/visible", pkg)
		}
	}
}

func TestAuditChecksVisibleBadVersions(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1", provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd)))
	finding, found := p.Audit("openssl", []string{"3.0.1", "3.0.2"})
	if !found || !finding.BadVersion || finding.Version != "3.0.1" || finding.LayerID != "l1" {
		t.Fatalf("audit bad version = %+v, %v; want bad 3.0.1 from l1", finding, found)
	}
	finding, found = p.Audit("openssl", []string{"3.0.9"})
	if !found || finding.BadVersion {
		t.Fatalf("audit clean version = %+v, %v; want found without bad version", finding, found)
	}
	if _, found := p.Audit("zlib", []string{"1.2.13"}); found {
		t.Fatal("audit of absent package = found, want hidden")
	}
}

func TestSnapshotRestorePreservesStack(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1",
		provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd),
		provenanceEntry("openssl", "3.0.1", "/usr/lib/libssl.so", impl.ActionAdd),
	))
	mustAddLayer(t, p, provenanceLayer("l2", "d2", provenanceEntry("zlib", "", "", impl.ActionRemove)))
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProvenance(4, 8, 32)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.LayerCount(); got != 2 {
		t.Fatalf("restored layer count = %d, want 2", got)
	}
	if _, ok := restored.Resolve("zlib"); ok {
		t.Fatal("restored Resolve(zlib) = found, want removed")
	}
	if pkg, ok := restored.Resolve("openssl"); !ok || pkg.Version != "3.0.1" || pkg.LayerIndex != 0 {
		t.Fatalf("restored openssl = %+v, %v; want 3.0.1 from layer 0", pkg, ok)
	}
	if got := restored.Tombstones(); len(got) != 1 || got[0] != "zlib" {
		t.Fatalf("restored tombstones = %v, want [zlib]", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newProvenance(4, 8, 32)
	mustAddLayer(t, p, provenanceLayer("l1", "d1", provenanceEntry("zlib", "1.2.13", "/usr/lib/libz.so", impl.ActionAdd)))
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := p.LayerCount(); got != 1 {
		t.Fatalf("layer count after bad restore = %d, want 1", got)
	}
	if pkg, ok := p.Resolve("zlib"); !ok || pkg.Version != "1.2.13" {
		t.Fatalf("resolve after bad restore = %+v, %v; want original zlib", pkg, ok)
	}
}
