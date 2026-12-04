package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-safety-net-10"
)

func testArbiter() *impl.StapleFreshnessArbiter {
	return impl.NewStapleFreshnessArbiter(impl.Config{
		MaxStaplesPerCert: 3,
		MaxChainLength:    3,
		ClockSkewTicks:    2,
	})
}

func goodStaple(cert, serial, responder string, this, next uint64) impl.Staple {
	return impl.Staple{
		CertFingerprint:     cert,
		Serial:              serial,
		Status:              impl.StapleGood,
		ThisUpdate:          this,
		NextUpdate:          next,
		ResponderID:         responder,
		ResponderAuthorized: true,
	}
}

func leafChain(mustStaple bool) impl.ChainRequest {
	return impl.ChainRequest{
		Leaf:                   impl.ChainCert{Fingerprint: "leaf", Serial: "s1", MustStaple: mustStaple},
		Intermediates:          []impl.ChainCert{{Fingerprint: "inter", Serial: "i1"}},
		TrustAnchorFingerprint: "anchor",
	}
}

func TestEvaluateRejectsInvalidConfig(t *testing.T) {
	a := impl.NewStapleFreshnessArbiter(impl.Config{})
	if _, err := a.EvaluateChain(leafChain(true)); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config err = %v, want ErrInvalidConfig", err)
	}
}

func TestSetTickMonotonic(t *testing.T) {
	a := testArbiter()
	if err := a.SetTick(5); err != nil {
		t.Fatalf("set tick: %v", err)
	}
	if err := a.SetTick(4); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("backwards tick err = %v, want ErrTickOrder", err)
	}
	if a.CurrentTick() != 5 {
		t.Fatalf("current tick = %d, want 5", a.CurrentTick())
	}
}

func TestSubmitStapleStoresView(t *testing.T) {
	a := testArbiter()
	view, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 1, 10))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if view.CertFingerprint != "leaf" || view.Status != impl.StapleGood || view.NextUpdate != 10 {
		t.Fatalf("unexpected view: %+v", view)
	}
	if got := a.Stats().Staples; got != 1 {
		t.Fatalf("staple count = %d, want 1", got)
	}
}

func TestSubmitStapleRejectsInvalidFields(t *testing.T) {
	a := testArbiter()
	cases := []impl.Staple{
		{CertFingerprint: "", Serial: "s1", Status: impl.StapleGood, ThisUpdate: 0, NextUpdate: 5, ResponderID: "r1", ResponderAuthorized: true},
		{CertFingerprint: "leaf", Serial: "s1", Status: "maybe", ThisUpdate: 0, NextUpdate: 5, ResponderID: "r1", ResponderAuthorized: true},
		{CertFingerprint: "leaf", Serial: "s1", Status: impl.StapleGood, ThisUpdate: 5, NextUpdate: 5, ResponderID: "r1", ResponderAuthorized: true},
		{CertFingerprint: "leaf", Serial: "s1", Status: impl.StapleGood, ThisUpdate: 0, NextUpdate: 5, ResponderID: "", ResponderAuthorized: true},
	}
	for i, st := range cases {
		if _, err := a.SubmitStaple(st); !errors.Is(err, impl.ErrInvalidStaple) {
			t.Fatalf("case %d err = %v, want ErrInvalidStaple", i, err)
		}
	}
}

func TestSubmitStapleEnforcesPerCertLimit(t *testing.T) {
	cfg := impl.Config{MaxStaplesPerCert: 2, MaxChainLength: 3, ClockSkewTicks: 1}
	a := impl.NewStapleFreshnessArbiter(cfg)
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 0, 10)); err != nil {
		t.Fatalf("r1: %v", err)
	}
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r2", 0, 10)); err != nil {
		t.Fatalf("r2: %v", err)
	}
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r3", 0, 10)); !errors.Is(err, impl.ErrStapleLimit) {
		t.Fatalf("limit err = %v, want ErrStapleLimit", err)
	}
}

func TestSubmitStapleReplacesSameResponder(t *testing.T) {
	a := testArbiter()
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 1, 10)); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 2, 20)); err != nil {
		t.Fatalf("replace: %v", err)
	}
	list, ok := a.Staples("leaf", "s1")
	if !ok || len(list) != 1 {
		t.Fatalf("staples = %v ok=%v, want one", list, ok)
	}
	if list[0].NextUpdate != 20 || list[0].ThisUpdate != 2 {
		t.Fatalf("staple not replaced: %+v", list[0])
	}
}

func TestEvaluateGoodStapleAllowsChain(t *testing.T) {
	a := testArbiter()
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 0, 10)); err != nil {
		t.Fatalf("submit: %v", err)
	}
	verdict, err := a.EvaluateChain(leafChain(true))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !verdict.Allowed || verdict.Reason != impl.ReasonOK {
		t.Fatalf("verdict = %+v, want allowed", verdict)
	}
	if len(verdict.Used) != 1 || verdict.Used[0].ResponderID != "r1" {
		t.Fatalf("used staples = %+v, want r1", verdict.Used)
	}
}

func TestEvaluateStaleStapleDeniesMustStaple(t *testing.T) {
	a := testArbiter()
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 0, 5)); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := a.SetTick(5); err != nil {
		t.Fatalf("tick: %v", err)
	}
	verdict, err := a.EvaluateChain(leafChain(true))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.ReasonStapleMissing {
		t.Fatalf("verdict = %+v, want staple-missing deny", verdict)
	}
}

func TestEvaluateRevokedStapleDeniesChain(t *testing.T) {
	a := testArbiter()
	st := goodStaple("leaf", "s1", "r1", 0, 10)
	st.Status = impl.StapleRevoked
	if _, err := a.SubmitStaple(st); err != nil {
		t.Fatalf("submit: %v", err)
	}
	verdict, err := a.EvaluateChain(leafChain(true))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.ReasonRevoked {
		t.Fatalf("verdict = %+v, want revoked deny", verdict)
	}
}

func TestEvaluateUnknownStapleDeniesChain(t *testing.T) {
	a := testArbiter()
	st := goodStaple("leaf", "s1", "r1", 0, 10)
	st.Status = impl.StapleUnknown
	if _, err := a.SubmitStaple(st); err != nil {
		t.Fatalf("submit: %v", err)
	}
	verdict, err := a.EvaluateChain(leafChain(true))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.ReasonUnknown {
		t.Fatalf("verdict = %+v, want unknown deny", verdict)
	}
}

func TestEvaluateMissingStapleFollowsMustStaple(t *testing.T) {
	a := testArbiter()
	optional, err := a.EvaluateChain(leafChain(false))
	if err != nil {
		t.Fatalf("optional evaluate: %v", err)
	}
	if !optional.Allowed || optional.Reason != impl.ReasonOK || len(optional.Used) != 0 {
		t.Fatalf("optional verdict = %+v, want allowed without staple", optional)
	}
	required, err := a.EvaluateChain(leafChain(true))
	if err != nil {
		t.Fatalf("required evaluate: %v", err)
	}
	if required.Allowed || required.Reason != impl.ReasonStapleMissing {
		t.Fatalf("required verdict = %+v, want staple-missing", required)
	}
}

func TestEvaluateChainLengthLimit(t *testing.T) {
	a := testArbiter()
	req := leafChain(true)
	req.Intermediates = []impl.ChainCert{
		{Fingerprint: "i1", Serial: "a"},
		{Fingerprint: "i2", Serial: "b"},
		{Fingerprint: "i3", Serial: "c"},
	}
	if _, err := a.EvaluateChain(req); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("chain length err = %v, want ErrChainTooLong", err)
	}
}

func TestEvaluatePicksFreshestStaple(t *testing.T) {
	a := testArbiter()
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "older", 1, 30)); err != nil {
		t.Fatalf("older: %v", err)
	}
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "newer", 4, 30)); err != nil {
		t.Fatalf("newer: %v", err)
	}
	if err := a.SetTick(10); err != nil {
		t.Fatalf("tick: %v", err)
	}
	verdict, err := a.EvaluateChain(leafChain(true))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !verdict.Allowed || len(verdict.Used) != 1 || verdict.Used[0].ResponderID != "newer" {
		t.Fatalf("verdict = %+v, want newer staple", verdict)
	}
}

func TestPurgeExpiredRemovesOnlyStale(t *testing.T) {
	a := testArbiter()
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 0, 5)); err != nil {
		t.Fatalf("r1: %v", err)
	}
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r2", 1, 20)); err != nil {
		t.Fatalf("r2: %v", err)
	}
	if err := a.SetTick(6); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if removed := a.PurgeExpired(); removed != 1 {
		t.Fatalf("purged = %d, want 1", removed)
	}
	list, ok := a.Staples("leaf", "s1")
	if !ok || len(list) != 1 || list[0].ResponderID != "r2" {
		t.Fatalf("remaining staples = %+v", list)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	a := testArbiter()
	if _, err := a.SubmitStaple(goodStaple("leaf", "s1", "r1", 1, 20)); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := a.SetTick(3); err != nil {
		t.Fatalf("tick: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := impl.NewStapleFreshnessArbiter(impl.Config{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.CurrentTick() != 3 || restored.Config().MaxChainLength != 3 {
		t.Fatalf("restored tick/config = %d/%+v", restored.CurrentTick(), restored.Config())
	}
	verdict, err := restored.EvaluateChain(leafChain(true))
	if err != nil || !verdict.Allowed {
		t.Fatalf("evaluate after restore = %+v, %v", verdict, err)
	}
	if err := restored.Restore([]byte("bad")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if list, ok := restored.Staples("leaf", "s1"); !ok || len(list) != 1 {
		t.Fatalf("staples lost after bad restore: %v", list)
	}
}
