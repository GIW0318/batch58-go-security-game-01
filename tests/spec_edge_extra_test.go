package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-08"
)

var edgeNow = time.Date(2026, 6, 2, 9, 30, 0, 0, time.UTC)

func edgeNewGuard(t *testing.T, max int) *impl.AuthenticatorCounterGuard {
	t.Helper()
	g := impl.NewAuthenticatorCounterGuard(impl.GuardConfig{MaxCredentialsPerUser: max})
	g.SetNow(edgeNow)
	return g
}

func edgeReg(id, user string) impl.Registration {
	return impl.Registration{
		CredentialID:   id,
		UserID:         user,
		RPID:           "login.example",
		Counter:        0,
		CounterCapable: true,
	}
}

func edgeAssert(id, user string, counter uint32) impl.Assertion {
	return impl.Assertion{CredentialID: id, UserID: user, RPID: "login.example", Counter: counter}
}

func edgeMustRegister(t *testing.T, g *impl.AuthenticatorCounterGuard, reg impl.Registration) impl.CredentialRecord {
	t.Helper()
	rec, err := g.Register(reg)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", reg.CredentialID, err)
	}
	return rec
}

func TestEdgeZeroWindowSequence(t *testing.T) {
	g := edgeNewGuard(t, 4)
	edgeMustRegister(t, g, edgeReg("edge-zero", "u"))

	for i := 0; i < 2; i++ {
		v, err := g.Authenticate(edgeAssert("edge-zero", "u", 0))
		if err != nil || !v.Accepted || v.Counter != 0 {
			t.Fatalf("zero assertion #%d: verdict=%+v err=%v", i+1, v, err)
		}
	}
	rec, _ := g.Lookup("edge-zero")
	if rec.Counter != 0 || rec.Status != impl.CredentialActive {
		t.Fatalf("after two zeros: %+v", rec)
	}

	if _, err := g.Authenticate(edgeAssert("edge-zero", "u", 1)); err != nil {
		t.Fatalf("first nonzero advance failed: %v", err)
	}

	v, err := g.Authenticate(edgeAssert("edge-zero", "u", 0))
	if !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("zero after nonzero error = %v, want ErrCounterRegression", err)
	}
	if v.Accepted || v.Status != impl.CredentialQuarantined {
		t.Fatalf("zero-after-nonzero verdict = %+v, want rejected quarantined", v)
	}
	rec, _ = g.Lookup("edge-zero")
	if rec.Counter != 1 {
		t.Fatalf("stored counter = %d, want 1 (regressing zero not written)", rec.Counter)
	}
}

func TestEdgeCounterlessRejectLeavesState(t *testing.T) {
	g := edgeNewGuard(t, 4)
	reg := edgeReg("edge-soft", "u")
	reg.CounterCapable = false
	reg.Counter = 9
	if _, err := g.Register(reg); !errors.Is(err, impl.ErrCounterUnsupported) {
		t.Fatalf("counterless nonzero registration error = %v, want ErrCounterUnsupported", err)
	}
	if g.CredentialCount() != 0 {
		t.Fatal("rejected registration must not be stored")
	}

	reg.Counter = 0
	edgeMustRegister(t, g, reg)
	if v, err := g.Authenticate(edgeAssert("edge-soft", "u", 0)); err != nil || !v.Accepted {
		t.Fatalf("zero assertion on counterless = %+v %v, want accepted", v, err)
	}
	for _, bad := range []uint32{1, 2, 100} {
		v, err := g.Authenticate(edgeAssert("edge-soft", "u", bad))
		if !errors.Is(err, impl.ErrCounterUnsupported) {
			t.Fatalf("nonzero %d error = %v, want ErrCounterUnsupported", bad, err)
		}
		if v.Accepted || v.Status != impl.CredentialActive {
			t.Fatalf("nonzero %d verdict = %+v, want rejected active", bad, v)
		}
	}
	rec, _ := g.Lookup("edge-soft")
	if rec.Status != impl.CredentialActive || rec.Counter != 0 {
		t.Fatalf("state changed after unsupported reports: %+v", rec)
	}
	if _, err := g.Authenticate(edgeAssert("edge-soft", "u", 0)); err != nil {
		t.Fatalf("zero assertion after rejections failed: %v", err)
	}
}

func TestEdgeQuotaIncludesQuarantinedAndNeverEvicts(t *testing.T) {
	g := edgeNewGuard(t, 1)
	edgeMustRegister(t, g, edgeReg("q-a", "u"))
	if changed, err := g.Quarantine("q-a", "stolen"); err != nil || !changed {
		t.Fatalf("Quarantine(q-a) = %v, %v; want true nil", changed, err)
	}

	if _, err := g.Register(edgeReg("q-b", "u")); !errors.Is(err, impl.ErrUserCredentialLimit) {
		t.Fatalf("register while quarantine occupies slot error = %v, want ErrUserCredentialLimit", err)
	}
	if got := g.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount = %d, want 1 (no eviction)", got)
	}
	if rec, ok := g.Lookup("q-a"); !ok || rec.Status != impl.CredentialQuarantined || rec.QuarantineReason != "stolen" {
		t.Fatalf("quarantined record disturbed: %+v ok=%v", rec, ok)
	}

	if !g.Retire("q-a") {
		t.Fatal("Retire quarantined credential should succeed")
	}
	if _, err := g.Register(edgeReg("q-b", "u")); err != nil {
		t.Fatalf("register after retire failed: %v", err)
	}
	edgeMustRegister(t, g, edgeReg("q-c", "other-user"))
}

func TestEdgeRestoreReplacementAndAtomicFailure(t *testing.T) {
	clock := edgeNow
	g := edgeNewGuard(t, 2)
	edgeMustRegister(t, g, edgeReg("keep-a", "u1"))
	edgeMustRegister(t, g, edgeReg("keep-b", "u1"))
	if _, err := g.Authenticate(edgeAssert("keep-a", "u1", 7)); err != nil {
		t.Fatalf("advance keep-a: %v", err)
	}
	if _, err := g.Quarantine("keep-b", "cloned-device"); err != nil {
		t.Fatalf("quarantine keep-b: %v", err)
	}
	edgeMustRegister(t, g, edgeReg("keep-c", "u2"))
	if !g.Retire("keep-c") {
		t.Fatal("Retire(keep-c) = false, want true")
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	dst := edgeNewGuard(t, 2)
	edgeMustRegister(t, dst, edgeReg("old-x", "u9"))
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := dst.CredentialCount(); got != 3 {
		t.Fatalf("after replacement CredentialCount = %d, want 3", got)
	}
	if _, ok := dst.Lookup("old-x"); ok {
		t.Fatal("Restore must replace state wholesale; old-x should be absent")
	}
	a, ok := dst.Lookup("keep-a")
	if !ok || a.Status != impl.CredentialActive || a.Counter != 7 || !a.RegisteredAt.Equal(clock) {
		t.Fatalf("restored keep-a = %+v ok=%v", a, ok)
	}
	b, ok := dst.Lookup("keep-b")
	if !ok || b.Status != impl.CredentialQuarantined || b.QuarantineReason != "cloned-device" || !b.QuarantinedAt.Equal(clock) {
		t.Fatalf("restored keep-b = %+v ok=%v", b, ok)
	}
	c, ok := dst.Lookup("keep-c")
	if !ok || c.Status != impl.CredentialRetired || !c.RetiredAt.Equal(clock) {
		t.Fatalf("restored keep-c = %+v ok=%v", c, ok)
	}
	if got := dst.ActiveCount("u1"); got != 1 {
		t.Fatalf("ActiveCount(u1) = %d, want 1", got)
	}
	if got := dst.QuarantinedCount(); got != 1 {
		t.Fatalf("QuarantinedCount = %d, want 1", got)
	}
	if _, err := dst.Authenticate(edgeAssert("keep-b", "u1", 99)); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("restored quarantine not enforced: %v", err)
	}

	before := dst.CredentialCount()
	badPayloads := [][]byte{
		nil,
		{},
		[]byte("garbage"),
		[]byte("{}"),
		[]byte(`{"version":99}`),
		[]byte(`{"version":1,"credentials":[{"CredentialID":"x"}]}`),
		[]byte(`{"version":1,"credentials":[{"CredentialID":"a","UserID":"u","RPID":"r","Status":"bogus"}]}`),
	}
	for _, bad := range badPayloads {
		if err := dst.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	if got := dst.CredentialCount(); got != before {
		t.Fatalf("CredentialCount after failed restores = %d, want %d", got, before)
	}
	if _, ok := dst.Lookup("keep-b"); !ok {
		t.Fatal("keep-b lost after failed restores")
	}
	// Budget judgment must be unchanged: u1 already has one active plus one
	// quarantined credential against MaxCredentialsPerUser=2.
	if _, err := dst.Register(edgeReg("keep-d", "u1")); !errors.Is(err, impl.ErrUserCredentialLimit) {
		t.Fatalf("limit after failed restores error = %v, want ErrUserCredentialLimit", err)
	}
}

func TestEdgeClockDrivesTimestamps(t *testing.T) {
	g := impl.NewAuthenticatorCounterGuard(impl.GuardConfig{MaxCredentialsPerUser: 3})
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)

	g.SetNow(t1)
	rec, err := g.Register(edgeReg("clk", "u"))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !rec.RegisteredAt.Equal(t1) {
		t.Fatalf("RegisteredAt = %v, want %v", rec.RegisteredAt, t1)
	}

	g.SetNow(t2)
	if changed, err := g.Quarantine("clk", "why"); err != nil || !changed {
		t.Fatalf("Quarantine = %v, %v; want true nil", changed, err)
	}
	got, _ := g.Lookup("clk")
	if !got.QuarantinedAt.Equal(t2) {
		t.Fatalf("QuarantinedAt = %v, want %v", got.QuarantinedAt, t2)
	}

	g.SetNow(t3)
	if !g.Retire("clk") {
		t.Fatal("Retire = false, want true")
	}
	got, _ = g.Lookup("clk")
	if !got.RetiredAt.Equal(t3) {
		t.Fatalf("RetiredAt = %v, want %v", got.RetiredAt, t3)
	}
}

func TestEdgeConcurrentSameCounterAtomicAcrossCreds(t *testing.T) {
	g := edgeNewGuard(t, 100)
	const creds = 32
	for i := 0; i < creds; i++ {
		edgeMustRegister(t, g, edgeReg(fmt.Sprintf("race-%02d", i), "u"))
	}

	var wg sync.WaitGroup
	for i := 0; i < creds; i++ {
		id := fmt.Sprintf("race-%02d", i)
		const workers = 2
		var start sync.WaitGroup
		start.Add(1)
		errs := make(chan error, workers)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				start.Wait()
				_, err := g.Authenticate(edgeAssert(id, "u", 2))
				errs <- err
			}()
		}
		start.Done()
		wg.Wait()
		close(errs)

		accepted, regressed := 0, 0
		for err := range errs {
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrCounterRegression):
				regressed++
			default:
				t.Fatalf("%s unexpected error: %v", id, err)
			}
		}
		if accepted != 1 || regressed != 1 {
			t.Fatalf("%s accepted/regressed = %d/%d, want 1/1", id, accepted, regressed)
		}
		rec, _ := g.Lookup(id)
		if rec.Status != impl.CredentialQuarantined || rec.Counter != 2 {
			t.Fatalf("%s final record = %+v, want quarantined counter 2", id, rec)
		}
	}
	if got := g.QuarantinedCount(); got != creds {
		t.Fatalf("QuarantinedCount = %d, want %d", got, creds)
	}
	if got := g.ActiveCount("u"); got != 0 {
		t.Fatalf("ActiveCount(u) = %d, want 0", got)
	}
}

func TestEdgeConcurrentSingleCredentialManyWriters(t *testing.T) {
	g := edgeNewGuard(t, 2)
	edgeMustRegister(t, g, edgeReg("storm", "u"))

	const workers = 32
	var start sync.WaitGroup
	start.Add(1)
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start.Wait()
			_, err := g.Authenticate(edgeAssert("storm", "u", 7))
			errs <- err
		}()
	}
	start.Done()
	wg.Wait()
	close(errs)

	accepted, regression, quarantined := 0, 0, 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrCounterRegression):
			regression++
		case errors.Is(err, impl.ErrCredentialQuarantined):
			quarantined++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if accepted != 1 || regression != 1 || quarantined != workers-2 {
		t.Fatalf("accepted=%d regression=%d quarantined=%d, want 1/1/%d",
			accepted, regression, quarantined, workers-2)
	}
	rec, _ := g.Lookup("storm")
	if rec.Status != impl.CredentialQuarantined || rec.Counter != 7 {
		t.Fatalf("final record = %+v, want quarantined counter 7", rec)
	}
}
