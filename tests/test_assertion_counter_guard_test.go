package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-auth-07"
)

func counterConfig() impl.CounterConfig {
	return impl.CounterConfig{AnomalyBudget: 3, MaxCounterJump: 1000}
}

func newGuard(t *testing.T, cfg impl.CounterConfig) *impl.AssertionCounterGuard {
	t.Helper()
	g, err := impl.NewAssertionCounterGuard(cfg)
	if err != nil {
		t.Fatalf("NewAssertionCounterGuard(%+v) failed: %v", cfg, err)
	}
	return g
}

func registerRequest(id string, baseline uint32) impl.RegisterRequest {
	return impl.RegisterRequest{
		CredentialID: id,
		UserID:       "user-" + id,
		TenantID:     "tenant-a",
		Counter:      baseline,
	}
}

func mustRegister(t *testing.T, g *impl.AssertionCounterGuard, id string, baseline uint32) impl.CredentialState {
	t.Helper()
	state, err := g.Register(registerRequest(id, baseline))
	if err != nil {
		t.Fatalf("Register(%q, %d) failed: %v", id, baseline, err)
	}
	return state
}

func assertion(id string, epoch uint64, counter uint32) impl.Assertion {
	return impl.Assertion{CredentialID: id, Epoch: epoch, Counter: counter}
}

func mustVerify(t *testing.T, g *impl.AssertionCounterGuard, id string, epoch uint64, counter uint32) impl.VerifyResult {
	t.Helper()
	result, err := g.Verify(assertion(id, epoch, counter))
	if err != nil {
		t.Fatalf("Verify(%q, epoch %d, counter %d) failed: %v", id, epoch, counter, err)
	}
	return result
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.CounterConfig{
		{AnomalyBudget: 0, MaxCounterJump: 100},
		{AnomalyBudget: 3, MaxCounterJump: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewAssertionCounterGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewAssertionCounterGuard(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestRegisterRejectsBlankAndDuplicate(t *testing.T) {
	g := newGuard(t, counterConfig())
	blankCred := registerRequest(" ", 1)
	if _, err := g.Register(blankCred); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	blankUser := registerRequest("cred-1", 1)
	blankUser.UserID = ""
	if _, err := g.Register(blankUser); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank user error = %v, want ErrInvalidCredential", err)
	}
	blankTenant := registerRequest("cred-1", 1)
	blankTenant.TenantID = " "
	if _, err := g.Register(blankTenant); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidCredential", err)
	}
	mustRegister(t, g, "cred-1", 1)
	if _, err := g.Register(registerRequest("cred-1", 2)); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if got := g.Stats().Credentials; got != 1 {
		t.Fatalf("credentials = %d, want 1", got)
	}
}

func TestRegisterStartsActiveAtBaseline(t *testing.T) {
	g := newGuard(t, counterConfig())
	state := mustRegister(t, g, "cred-a", 7)
	if state.Epoch != 1 || state.LastCounter != 7 || state.Status != impl.CredentialActive || state.Anomalies != 0 {
		t.Fatalf("registered state = %+v, want epoch 1 active counter 7", state)
	}
	if state.UserID != "user-cred-a" || state.TenantID != "tenant-a" {
		t.Fatalf("registered binding = %+v, want user-cred-a/tenant-a", state)
	}
	if got := g.Stats(); got.Active != 1 || got.Credentials != 1 {
		t.Fatalf("stats = %+v, want one active credential", got)
	}
}

func TestVerifyRejectsUnknownCredential(t *testing.T) {
	g := newGuard(t, counterConfig())
	if _, err := g.Verify(assertion("ghost", 1, 10)); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown credential error = %v, want ErrUnknownCredential", err)
	}
	if got := g.Stats().Assertions; got != 0 {
		t.Fatalf("assertions after unknown = %d, want 0", got)
	}
}

func TestVerifyAcceptsIncreasingCounter(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-b", 5)
	result := mustVerify(t, g, "cred-b", 1, 9)
	if result.PreviousCounter != 5 || result.Counter != 9 || result.Epoch != 1 {
		t.Fatalf("verify result = %+v, want previous 5 counter 9 epoch 1", result)
	}
	state, ok := g.State("cred-b")
	if !ok || state.LastCounter != 9 || state.Status != impl.CredentialActive {
		t.Fatalf("state after verify = %+v, %v; want active counter 9", state, ok)
	}
	if got := g.Stats().Assertions; got != 1 {
		t.Fatalf("assertions = %d, want 1", got)
	}
}

func TestVerifyRejectsEqualCounterAndCountsAnomaly(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-c", 5)
	if _, err := g.Verify(assertion("cred-c", 1, 5)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("equal counter error = %v, want ErrCounterRegression", err)
	}
	state, _ := g.State("cred-c")
	if state.Anomalies != 1 || state.LastCounter != 5 || state.Status != impl.CredentialActive {
		t.Fatalf("state after equal counter = %+v, want one anomaly and unchanged counter", state)
	}
}

func TestVerifyRejectsLowerCounter(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-d", 20)
	if _, err := g.Verify(assertion("cred-d", 1, 4)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("lower counter error = %v, want ErrCounterRegression", err)
	}
	state, _ := g.State("cred-d")
	if state.Anomalies != 1 || state.LastCounter != 20 {
		t.Fatalf("state after lower counter = %+v, want one anomaly and counter 20", state)
	}
	if got := g.AnomalyCount("cred-d"); got != 1 {
		t.Fatalf("anomaly count = %d, want 1", got)
	}
}

func TestVerifyQuarantinesAtAnomalyBudget(t *testing.T) {
	g := newGuard(t, impl.CounterConfig{AnomalyBudget: 2, MaxCounterJump: 100})
	mustRegister(t, g, "cred-e", 10)
	if _, err := g.Verify(assertion("cred-e", 1, 10)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("first regression error = %v", err)
	}
	if state, _ := g.State("cred-e"); state.Status != impl.CredentialActive || state.Anomalies != 1 {
		t.Fatalf("state after first regression = %+v, want active with one anomaly", state)
	}
	if _, err := g.Verify(assertion("cred-e", 1, 9)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("second regression error = %v", err)
	}
	state, _ := g.State("cred-e")
	if state.Status != impl.CredentialQuarantined || state.Anomalies != 2 {
		t.Fatalf("state at budget = %+v, want quarantined with two anomalies", state)
	}
	if _, err := g.Verify(assertion("cred-e", 1, 11)); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("quarantined verify error = %v, want ErrCredentialQuarantined", err)
	}
	if got := g.Stats().Quarantined; got != 1 {
		t.Fatalf("quarantined count = %d, want 1", got)
	}
}

func TestVerifyRejectsRevokedCredential(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-f", 3)
	if err := g.Revoke("cred-f"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := g.Verify(assertion("cred-f", 1, 4)); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoked verify error = %v, want ErrCredentialRevoked", err)
	}
	if state, _ := g.State("cred-f"); state.Status != impl.CredentialRevoked {
		t.Fatalf("state after revoke = %+v, want revoked", state)
	}
}

func TestRevokeIsIdempotentAndRejectsUnknown(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-g", 1)
	if err := g.Revoke("cred-g"); err != nil {
		t.Fatalf("first Revoke failed: %v", err)
	}
	if err := g.Revoke("cred-g"); err != nil {
		t.Fatalf("repeated Revoke failed: %v", err)
	}
	if err := g.Revoke("ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown Revoke error = %v, want ErrUnknownCredential", err)
	}
	if _, ok := g.State("ghost"); ok {
		t.Fatal("State(ghost) = found, want missing")
	}
	if got := g.AnomalyCount("ghost"); got != 0 {
		t.Fatalf("AnomalyCount(ghost) = %d, want 0", got)
	}
}

func TestReRegisterIncrementsEpochAndClearsQuarantine(t *testing.T) {
	g := newGuard(t, impl.CounterConfig{AnomalyBudget: 2, MaxCounterJump: 100})
	mustRegister(t, g, "cred-h", 5)
	_, _ = g.Verify(assertion("cred-h", 1, 5))
	_, _ = g.Verify(assertion("cred-h", 1, 5))
	state, err := g.ReRegister("cred-h", 40)
	if err != nil {
		t.Fatalf("ReRegister failed: %v", err)
	}
	if state.Epoch != 2 || state.Status != impl.CredentialActive || state.LastCounter != 40 || state.Anomalies != 0 {
		t.Fatalf("re-registered state = %+v, want epoch 2 active counter 40", state)
	}
	result := mustVerify(t, g, "cred-h", 2, 41)
	if result.PreviousCounter != 40 || result.Counter != 41 {
		t.Fatalf("verify after re-register = %+v, want previous 40 counter 41", result)
	}
	if _, err := g.ReRegister("ghost", 1); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown ReRegister error = %v, want ErrUnknownCredential", err)
	}
}

func TestVerifyRejectsEpochMismatch(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-i", 10)
	if _, err := g.Verify(assertion("cred-i", 2, 10)); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("epoch mismatch error = %v, want ErrEpochMismatch", err)
	}
	if got := g.Stats().Assertions; got != 0 {
		t.Fatalf("assertions after epoch mismatch = %d, want 0", got)
	}
}

func TestConcurrentVerifySingleWinner(t *testing.T) {
	g := newGuard(t, impl.CounterConfig{AnomalyBudget: 100, MaxCounterJump: 1000})
	mustRegister(t, g, "cred-race", 5)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Verify(assertion("cred-race", 1, 6))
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
		case errors.Is(err, impl.ErrCounterRegression):
		default:
			t.Fatalf("concurrent Verify error = %v, want nil or ErrCounterRegression", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted assertions = %d, want exactly 1", accepted)
	}
	state, _ := g.State("cred-race")
	if state.LastCounter != 6 || state.Anomalies != 31 {
		t.Fatalf("state after race = %+v, want counter 6 with 31 anomalies", state)
	}
	if got := g.Stats().Assertions; got != 1 {
		t.Fatalf("assertions after race = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesCounterAndQuarantine(t *testing.T) {
	g := newGuard(t, impl.CounterConfig{AnomalyBudget: 2, MaxCounterJump: 100})
	mustRegister(t, g, "cred-ok", 10)
	mustRegister(t, g, "cred-bad", 20)
	_, _ = g.Verify(assertion("cred-bad", 1, 20))
	_, _ = g.Verify(assertion("cred-bad", 1, 20))
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(t, impl.CounterConfig{AnomalyBudget: 9, MaxCounterJump: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	okState, ok := restored.State("cred-ok")
	if !ok || okState.LastCounter != 10 || okState.Status != impl.CredentialActive {
		t.Fatalf("restored active state = %+v, %v", okState, ok)
	}
	badState, ok := restored.State("cred-bad")
	if !ok || badState.Status != impl.CredentialQuarantined || badState.Anomalies != 2 {
		t.Fatalf("restored quarantined state = %+v, %v", badState, ok)
	}
	if _, err := restored.Verify(assertion("cred-bad", 1, 21)); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("restored quarantine verify error = %v, want ErrCredentialQuarantined", err)
	}
	mustVerify(t, restored, "cred-ok", 1, 11)
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newGuard(t, counterConfig())
	mustRegister(t, g, "cred-stable", 10)
	for _, bad := range [][]byte{nil, []byte("not-json"), []byte("{}")} {
		if err := g.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	state, ok := g.State("cred-stable")
	if !ok || state.LastCounter != 10 || state.Status != impl.CredentialActive {
		t.Fatalf("state after bad restores = %+v, %v", state, ok)
	}
	mustVerify(t, g, "cred-stable", 1, 11)
}
