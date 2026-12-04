package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-auth-11"
)

func newCounterWindow() *impl.AssertionCounterWindow {
	return impl.NewAssertionCounterWindow(impl.CounterPolicy{
		MaxCredentials:   8,
		AllowZeroCounter: false,
	})
}

func registerCredential(t *testing.T, w *impl.AssertionCounterWindow, id, user string) impl.CounterState {
	t.Helper()
	state, err := w.Register(impl.CredentialInit{CredentialID: id, UserID: user})
	if err != nil {
		t.Fatalf("Register(%s) failed: %v", id, err)
	}
	return state
}

func mustState(t *testing.T, w *impl.AssertionCounterWindow, id string) impl.CounterState {
	t.Helper()
	state, ok := w.Status(id)
	if !ok {
		t.Fatalf("Status(%s) not found", id)
	}
	return state
}

func TestRegisterValidationAndDuplicate(t *testing.T) {
	w := newCounterWindow()
	if _, err := w.Register(impl.CredentialInit{CredentialID: "", UserID: "user-1"}); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential id error = %v, want ErrInvalidCredential", err)
	}
	if _, err := w.Register(impl.CredentialInit{CredentialID: "cred-1", UserID: "  "}); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank user id error = %v, want ErrInvalidCredential", err)
	}
	state := registerCredential(t, w, "cred-1", "user-1")
	if state.CredentialID != "cred-1" || state.UserID != "user-1" || state.Counter != 0 || state.Status != impl.CredentialActive {
		t.Fatalf("registered state = %+v, want active cred-1/user-1 at counter 0", state)
	}
	if _, err := w.Register(impl.CredentialInit{CredentialID: "cred-1", UserID: "user-2"}); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate registration error = %v, want ErrCredentialExists", err)
	}
	if kept := mustState(t, w, "cred-1"); kept.UserID != "user-1" {
		t.Fatalf("binding after duplicate registration = %q, want user-1", kept.UserID)
	}
}

func TestRegisterBudget(t *testing.T) {
	w := impl.NewAssertionCounterWindow(impl.CounterPolicy{MaxCredentials: 2, AllowZeroCounter: false})
	registerCredential(t, w, "cred-1", "user-1")
	registerCredential(t, w, "cred-2", "user-2")
	if _, err := w.Register(impl.CredentialInit{CredentialID: "cred-3", UserID: "user-3"}); !errors.Is(err, impl.ErrCredentialBudget) {
		t.Fatalf("credential budget error = %v, want ErrCredentialBudget", err)
	}
	if got := w.CredentialCount(); got != 2 {
		t.Fatalf("credential count = %d, want 2", got)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 1}); err != nil {
		t.Fatalf("existing credential assert failed at budget: %v", err)
	}
}

func TestAssertUnknownAndBinding(t *testing.T) {
	w := newCounterWindow()
	if _, err := w.Assert(impl.Assertion{CredentialID: "missing", UserID: "user-1", Counter: 1}); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown credential error = %v, want ErrUnknownCredential", err)
	}
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-2", Counter: 1}); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("binding mismatch error = %v, want ErrBindingMismatch", err)
	}
	if state := mustState(t, w, "cred-1"); state.Counter != 0 || state.Status != impl.CredentialActive {
		t.Fatalf("state after binding mismatch = %+v, want active at counter 0", state)
	}
}

func TestIncreasingCountersAccepted(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	first, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 1})
	if err != nil {
		t.Fatalf("Assert(counter 1) failed: %v", err)
	}
	if first.Counter != 1 || first.Assertions != 1 || first.Status != impl.CredentialActive {
		t.Fatalf("state after first assertion = %+v, want counter 1 and one assertion", first)
	}
	second, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 3})
	if err != nil {
		t.Fatalf("Assert(counter 3) failed: %v", err)
	}
	if second.Counter != 3 || second.Assertions != 2 {
		t.Fatalf("state after second assertion = %+v, want counter 3 and two assertions", second)
	}
}

func TestEqualCounterIsReplay(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 2}); err != nil {
		t.Fatalf("Assert(counter 2) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 2}); !errors.Is(err, impl.ErrCounterReplay) {
		t.Fatalf("equal counter error = %v, want ErrCounterReplay", err)
	}
	state := mustState(t, w, "cred-1")
	if state.Status != impl.CredentialActive || state.Counter != 2 {
		t.Fatalf("state after replay = %+v, want active at counter 2", state)
	}
}

func TestCounterRegressionClonesAndFreezes(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 5}); err != nil {
		t.Fatalf("Assert(counter 5) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 3}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("regression error = %v, want ErrCounterRegression", err)
	}
	state := mustState(t, w, "cred-1")
	if state.Status != impl.CredentialCloned || state.Counter != 5 {
		t.Fatalf("state after regression = %+v, want cloned at counter 5", state)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 9}); !errors.Is(err, impl.ErrCredentialCloned) {
		t.Fatalf("assert on cloned credential error = %v, want ErrCredentialCloned", err)
	}
}

func TestZeroCounterRejectedWhenDisallowed(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 0}); !errors.Is(err, impl.ErrCounterUnsupported) {
		t.Fatalf("zero counter error = %v, want ErrCounterUnsupported", err)
	}
	state := mustState(t, w, "cred-1")
	if state.Status != impl.CredentialActive || state.Counter != 0 {
		t.Fatalf("state after unsupported zero = %+v, want active at counter 0", state)
	}
}

func TestZeroCounterAcceptedWhenAllowed(t *testing.T) {
	w := impl.NewAssertionCounterWindow(impl.CounterPolicy{MaxCredentials: 8, AllowZeroCounter: true})
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 0}); err != nil {
		t.Fatalf("first zero counter assertion failed: %v", err)
	}
	state, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 0})
	if err != nil {
		t.Fatalf("second zero counter assertion failed: %v", err)
	}
	if state.Counter != 0 || state.Assertions != 2 {
		t.Fatalf("state after two zero assertions = %+v, want counter 0 and two assertions", state)
	}
}

func TestZeroThenIncreasingCounter(t *testing.T) {
	w := impl.NewAssertionCounterWindow(impl.CounterPolicy{MaxCredentials: 8, AllowZeroCounter: true})
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 0}); err != nil {
		t.Fatalf("zero counter assertion failed: %v", err)
	}
	state, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 4})
	if err != nil {
		t.Fatalf("Assert(counter 4) failed: %v", err)
	}
	if state.Counter != 4 || state.Assertions != 2 {
		t.Fatalf("state after zero then four = %+v, want counter 4 and two assertions", state)
	}
}

func TestRevokeActiveCredential(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 1}); err != nil {
		t.Fatalf("Assert(counter 1) failed: %v", err)
	}
	if !w.Revoke("cred-1") {
		t.Fatal("Revoke(cred-1) = false, want true for an active credential")
	}
	state := mustState(t, w, "cred-1")
	if state.Status != impl.CredentialRevoked {
		t.Fatalf("state after revoke = %q, want revoked", state.Status)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 2}); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("assert after revoke error = %v, want ErrCredentialRevoked", err)
	}
	if w.Revoke("cred-1") {
		t.Fatal("second Revoke(cred-1) = true, want false")
	}
	if w.Revoke("missing") {
		t.Fatal("Revoke(missing) = true, want false")
	}
}

func TestStatusAndRevokeUnknown(t *testing.T) {
	w := newCounterWindow()
	if _, ok := w.Status("missing"); ok {
		t.Fatal("Status(missing) found, want missing")
	}
	if w.Revoke("missing") {
		t.Fatal("Revoke(missing) = true, want false")
	}
	registerCredential(t, w, "cred-1", "user-1")
	if state := mustState(t, w, "cred-1"); state.Status != impl.CredentialActive {
		t.Fatalf("fresh credential status = %q, want active", state.Status)
	}
}

func TestSnapshotRestorePreservesCounters(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 2}); err != nil {
		t.Fatalf("Assert(counter 2) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 5}); err != nil {
		t.Fatalf("Assert(counter 5) failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCounterWindow()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := mustState(t, restored, "cred-1")
	if state.Counter != 5 || state.Assertions != 2 || state.Status != impl.CredentialActive {
		t.Fatalf("restored state = %+v, want counter 5 with two assertions", state)
	}
	next, err := restored.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 6})
	if err != nil {
		t.Fatalf("assert after restore failed: %v", err)
	}
	if next.Counter != 6 || next.Assertions != 3 {
		t.Fatalf("state after restored assertion = %+v, want counter 6 and three assertions", next)
	}
	if err := restored.Restore([]byte("not-a-counter-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if kept := mustState(t, restored, "cred-1"); kept.Counter != 6 {
		t.Fatalf("counter after malformed restore = %d, want 6", kept.Counter)
	}
}

func TestSnapshotRestorePreservesCloneMark(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 5}); err != nil {
		t.Fatalf("Assert(counter 5) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 2}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("regression error = %v, want ErrCounterRegression", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCounterWindow()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CloneCount(); got != 1 {
		t.Fatalf("restored clone count = %d, want 1", got)
	}
	if state := mustState(t, restored, "cred-1"); state.Status != impl.CredentialCloned {
		t.Fatalf("restored status = %q, want cloned", state.Status)
	}
	if _, err := restored.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 9}); !errors.Is(err, impl.ErrCredentialCloned) {
		t.Fatalf("restored cloned assert error = %v, want ErrCredentialCloned", err)
	}
}

func TestSnapshotStatesAndStats(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "gamma", "user-g")
	registerCredential(t, w, "alpha", "user-a")
	registerCredential(t, w, "beta", "user-b")
	if _, err := w.Assert(impl.Assertion{CredentialID: "alpha", UserID: "user-a", Counter: 1}); err != nil {
		t.Fatalf("Assert(alpha) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "gamma", UserID: "user-g", Counter: 1}); err != nil {
		t.Fatalf("Assert(gamma) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "beta", UserID: "user-b", Counter: 2}); err != nil {
		t.Fatalf("Assert(beta counter 2) failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "beta", UserID: "user-b", Counter: 1}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("beta regression error = %v, want ErrCounterRegression", err)
	}
	states := w.SnapshotStates()
	if len(states) != 3 {
		t.Fatalf("snapshot states = %d, want 3", len(states))
	}
	ids := []string{states[0].CredentialID, states[1].CredentialID, states[2].CredentialID}
	if !reflect.DeepEqual(ids, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("snapshot state ids = %v, want ascending order", ids)
	}
	states[0].Status = "mutated"
	if again := w.SnapshotStates(); again[0].Status == "mutated" {
		t.Fatal("SnapshotStates returned the internal slice")
	}
	if got := w.CredentialCount(); got != 3 {
		t.Fatalf("CredentialCount() = %d, want 3", got)
	}
	if got := w.CloneCount(); got != 1 {
		t.Fatalf("CloneCount() = %d, want 1", got)
	}
	if !w.Revoke("gamma") {
		t.Fatal("Revoke(gamma) = false, want true")
	}
	stats := w.Stats()
	if stats.Credentials != 3 || stats.Cloned != 1 || stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want 3 credentials, 1 clone, 1 revoked", stats)
	}
}

func TestConcurrentSameCounterSingleWinner(t *testing.T) {
	w := newCounterWindow()
	registerCredential(t, w, "cred-1", "user-1")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "user-1", Counter: 1})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	replayed := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrCounterReplay):
			replayed++
		default:
			t.Fatalf("concurrent assert error = %v, want nil or ErrCounterReplay", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted assertions = %d, want exactly 1", accepted)
	}
	if replayed != workers-1 {
		t.Fatalf("replayed assertions = %d, want %d", replayed, workers-1)
	}
	state := mustState(t, w, "cred-1")
	if state.Status != impl.CredentialActive || state.Counter != 1 {
		t.Fatalf("state after race = %+v, want active at counter 1", state)
	}
	if state.Assertions != 1 {
		t.Fatalf("assertions after race = %d, want 1", state.Assertions)
	}
	if got := w.CloneCount(); got != 0 {
		t.Fatalf("clone count after replay race = %d, want 0", got)
	}
}
