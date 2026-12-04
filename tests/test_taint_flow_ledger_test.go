package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-other-03"
)

var flowNow = time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)

func newLedger() *impl.TaintFlowLedger {
	l := impl.NewTaintFlowLedger(impl.FlowConfig{
		MaxObjects:          6,
		MaxMarkersPerObject: 3,
		MaxGrants:           3,
		KnownMarkers:        []string{"alpha", "beta", "gamma", "delta"},
	})
	l.SetNow(flowNow)
	return l
}

func taintObject(id string, markers ...string) impl.ObjectInput {
	return impl.ObjectInput{ID: id, Markers: markers, Origin: "source-a"}
}

func mustRegister(t *testing.T, l *impl.TaintFlowLedger, obj impl.ObjectInput) impl.ObjectRecord {
	t.Helper()
	rec, err := l.Register(obj)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", obj.ID, err)
	}
	return rec
}

func mustGrant(t *testing.T, l *impl.TaintFlowLedger, grant impl.DeclassGrant) impl.GrantRecord {
	t.Helper()
	rec, err := l.Grant(grant)
	if err != nil {
		t.Fatalf("Grant(%q) failed: %v", grant.ID, err)
	}
	return rec
}

func declassGrant(id, objectID string, expires time.Time, markers ...string) impl.DeclassGrant {
	return impl.DeclassGrant{
		ID:        id,
		ObjectID:  objectID,
		Markers:   markers,
		Approver:  "approver-a",
		ExpiresAt: expires,
	}
}

func TestRegisterRejectsBlankAndUnknownMarker(t *testing.T) {
	l := newLedger()
	if _, err := l.Register(impl.ObjectInput{ID: "", Origin: "source-a"}); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("blank id error = %v, want ErrInvalidObject", err)
	}
	if _, err := l.Register(impl.ObjectInput{ID: "obj-1", Origin: ""}); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("blank origin error = %v, want ErrInvalidObject", err)
	}
	if _, err := l.Register(taintObject("obj-1", "omega")); !errors.Is(err, impl.ErrMarkerUnknown) {
		t.Fatalf("unknown marker error = %v, want ErrMarkerUnknown", err)
	}
}

func TestRegisterRejectsDuplicateAndMarkerLimit(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha"))
	if _, err := l.Register(taintObject("obj-1", "beta")); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate object error = %v, want ErrObjectExists", err)
	}
	if _, err := l.Register(taintObject("obj-2", "alpha", "beta", "gamma", "delta")); !errors.Is(err, impl.ErrMarkerLimit) {
		t.Fatalf("marker limit error = %v, want ErrMarkerLimit", err)
	}
}

func TestRegisterRejectsObjectLimit(t *testing.T) {
	l := impl.NewTaintFlowLedger(impl.FlowConfig{
		MaxObjects:          1,
		MaxMarkersPerObject: 3,
		MaxGrants:           3,
		KnownMarkers:        []string{"alpha", "beta"},
	})
	l.SetNow(flowNow)
	mustRegister(t, l, taintObject("obj-1", "alpha"))
	if _, err := l.Register(taintObject("obj-2", "beta")); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("object limit error = %v, want ErrObjectLimit", err)
	}
}

func TestDeriveUnionsParentAndExtra(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("parent", "gamma", "alpha"))
	child := taintObject("child")
	rec, err := l.Derive("parent", "child", nil)
	if err != nil {
		t.Fatalf("Derive failed: %v", err)
	}
	if rec.ID != child.ID {
		t.Fatalf("derived id = %q, want %q", rec.ID, child.ID)
	}
	if len(rec.Markers) != 2 || rec.Markers[0] != "alpha" || rec.Markers[1] != "gamma" {
		t.Fatalf("derived markers = %v, want [alpha gamma]", rec.Markers)
	}
	taint, ok := l.TaintOf("parent")
	if !ok || len(taint) != 2 {
		t.Fatalf("parent taint = %v, %v; want unchanged alpha/gamma", taint, ok)
	}
}

func TestDeriveRejectsMissingParentAndExistingChild(t *testing.T) {
	l := newLedger()
	if _, err := l.Derive("missing", "child", nil); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("missing parent error = %v, want ErrObjectNotFound", err)
	}
	mustRegister(t, l, taintObject("parent", "alpha"))
	mustRegister(t, l, taintObject("child", "beta"))
	if _, err := l.Derive("parent", "child", nil); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("existing child error = %v, want ErrObjectExists", err)
	}
}

func TestDeriveRespectsObjectLimit(t *testing.T) {
	l := impl.NewTaintFlowLedger(impl.FlowConfig{
		MaxObjects:          1,
		MaxMarkersPerObject: 3,
		MaxGrants:           3,
		KnownMarkers:        []string{"alpha", "beta"},
	})
	l.SetNow(flowNow)
	mustRegister(t, l, taintObject("parent", "alpha"))
	if _, err := l.Derive("parent", "child", []string{"beta"}); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("derive object limit error = %v, want ErrObjectLimit", err)
	}
}

func TestGrantRejectsInvalidScope(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha", "beta"))
	blankID := declassGrant("", "obj-1", flowNow.Add(time.Hour), "alpha")
	if _, err := l.Grant(blankID); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("blank grant id error = %v, want ErrInvalidGrant", err)
	}
	blankApprover := declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha")
	blankApprover.Approver = ""
	if _, err := l.Grant(blankApprover); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("blank approver error = %v, want ErrInvalidGrant", err)
	}
	expired := declassGrant("grant-1", "obj-1", flowNow, "alpha")
	if _, err := l.Grant(expired); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("expired grant error = %v, want ErrInvalidGrant", err)
	}
	notPresent := declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "gamma")
	if _, err := l.Grant(notPresent); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("absent marker error = %v, want ErrInvalidGrant", err)
	}
}

func TestGrantRespectsGrantLimit(t *testing.T) {
	l := impl.NewTaintFlowLedger(impl.FlowConfig{
		MaxObjects:          6,
		MaxMarkersPerObject: 3,
		MaxGrants:           1,
		KnownMarkers:        []string{"alpha", "beta"},
	})
	l.SetNow(flowNow)
	mustRegister(t, l, taintObject("obj-1", "alpha", "beta"))
	mustGrant(t, l, declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha"))
	if _, err := l.Grant(declassGrant("grant-2", "obj-1", flowNow.Add(time.Hour), "beta")); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("grant limit error = %v, want ErrGrantLimit", err)
	}
}

func TestDeclassifyRemovesGrantedMarkers(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha", "beta", "gamma"))
	mustGrant(t, l, declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha", "beta"))
	rec, err := l.Declassify("obj-1", "grant-1")
	if err != nil {
		t.Fatalf("Declassify failed: %v", err)
	}
	if len(rec.Markers) != 1 || rec.Markers[0] != "gamma" {
		t.Fatalf("markers after declassify = %v, want [gamma]", rec.Markers)
	}
	again, err := l.Declassify("obj-1", "grant-1")
	if err != nil {
		t.Fatalf("second Declassify failed: %v", err)
	}
	if len(again.Markers) != 1 || again.Markers[0] != "gamma" {
		t.Fatalf("markers after replay = %v, want [gamma]", again.Markers)
	}
}

func TestDeclassifyRejectsExpiredGrant(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha"))
	mustGrant(t, l, declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha"))
	l.SetNow(flowNow.Add(time.Hour))
	if _, err := l.Declassify("obj-1", "grant-1"); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired grant error = %v, want ErrGrantExpired", err)
	}
}

func TestDeclassifyRejectsRevokedGrant(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha"))
	mustGrant(t, l, declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha"))
	if err := l.RevokeGrant("grant-1"); err != nil {
		t.Fatalf("RevokeGrant failed: %v", err)
	}
	if _, err := l.Declassify("obj-1", "grant-1"); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("revoked grant error = %v, want ErrGrantRevoked", err)
	}
	if err := l.RevokeGrant("grant-1"); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("second revoke error = %v, want ErrGrantRevoked", err)
	}
}

func TestAdmitAllowsSubsetAndBlocksExtra(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-allow", "alpha"))
	mustRegister(t, l, taintObject("obj-block", "alpha", "gamma"))
	sink := impl.SinkSpec{Name: "report", Allowed: []string{"alpha", "beta"}}
	admission, err := l.Admit("obj-allow", sink)
	if err != nil {
		t.Fatalf("Admit allowed failed: %v", err)
	}
	if !admission.Allowed || len(admission.Blocked) != 0 {
		t.Fatalf("allowed admission = %+v, want allowed with no blocked markers", admission)
	}
	admission, err = l.Admit("obj-block", impl.SinkSpec{Name: "report", Allowed: []string{"alpha"}})
	if !errors.Is(err, impl.ErrTaintBlocked) {
		t.Fatalf("blocked admission error = %v, want ErrTaintBlocked", err)
	}
	if admission.Allowed || len(admission.Blocked) != 1 || admission.Blocked[0] != "gamma" {
		t.Fatalf("blocked admission = %+v, want gamma blocked", admission)
	}
}

func TestConcurrentDeriveSingleChild(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("parent", "alpha"))
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Derive("parent", "child-race", []string{"beta"})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrObjectExists):
		default:
			t.Fatalf("concurrent derive error = %v, want nil or ErrObjectExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted derivations = %d, want exactly 1", accepted)
	}
	if got := l.ObjectCount(); got != 2 {
		t.Fatalf("object count = %d, want 2", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha", "beta"))
	mustGrant(t, l, declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha"))
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	rec, err := restored.Declassify("obj-1", "grant-1")
	if err != nil {
		t.Fatalf("restored Declassify failed: %v", err)
	}
	if len(rec.Markers) != 1 || rec.Markers[0] != "beta" {
		t.Fatalf("restored markers = %v, want [beta]", rec.Markers)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	taint, ok := restored.TaintOf("obj-1")
	if !ok || len(taint) != 1 || taint[0] != "beta" {
		t.Fatalf("taint after bad restore = %v, %v; want [beta]", taint, ok)
	}
}

func TestSweepExpiredGrants(t *testing.T) {
	l := newLedger()
	mustRegister(t, l, taintObject("obj-1", "alpha"))
	mustGrant(t, l, declassGrant("grant-1", "obj-1", flowNow.Add(time.Hour), "alpha"))
	l.SetNow(flowNow.Add(2 * time.Hour))
	if got := l.SweepExpiredGrants(); got != 1 {
		t.Fatalf("SweepExpiredGrants = %d, want 1", got)
	}
	if got := l.SweepExpiredGrants(); got != 0 {
		t.Fatalf("second SweepExpiredGrants = %d, want 0", got)
	}
	if _, err := l.Declassify("obj-1", "grant-1"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("declassify after sweep error = %v, want ErrGrantNotFound", err)
	}
}
