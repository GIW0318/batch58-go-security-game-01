package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-auth-12"
)

func newOtpWarden(maxFailures int) *impl.OtpCounterWarden {
	return impl.NewOtpCounterWarden(impl.OtpConfig{
		DriftSteps:   2,
		ResyncAhead:  20,
		MaxFailures:  maxFailures,
		HistoryLimit: 3,
	}, func(credentialID string, step int, code string) bool {
		return code == fmt.Sprintf("code-%d", step)
	})
}

func mustEnroll(t *testing.T, w *impl.OtpCounterWarden, credentialID string, startStep int) {
	t.Helper()
	if err := w.Enroll(credentialID, startStep); err != nil {
		t.Fatalf("Enroll(%q, %d) failed: %v", credentialID, startStep, err)
	}
}

func proof(credentialID string, step int) impl.OtpProof {
	return impl.OtpProof{
		CredentialID: credentialID,
		Step:         step,
		Code:         fmt.Sprintf("code-%d", step),
	}
}

func mustVerify(t *testing.T, w *impl.OtpCounterWarden, p impl.OtpProof) impl.OtpResult {
	t.Helper()
	res, err := w.Verify(p)
	if err != nil {
		t.Fatalf("Verify(%+v) failed: %v", p, err)
	}
	return res
}

func TestEnrollValidatesAndInitialisesHighWater(t *testing.T) {
	w := newOtpWarden(4)
	if err := w.Enroll("", 100); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank Enroll error = %v, want ErrInvalidCredential", err)
	}
	if err := w.Enroll("alice", -1); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("negative start Enroll error = %v, want ErrInvalidCredential", err)
	}
	mustEnroll(t, w, "alice", 100)
	if err := w.Enroll("alice", 100); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate Enroll error = %v, want ErrCredentialExists", err)
	}
	state, ok := w.StepState("alice")
	if !ok || state.HighWater != 99 || state.Failures != 0 || state.Locked || state.Revoked {
		t.Fatalf("StepState(alice) = %+v, %v; want high water 99 and active", state, ok)
	}
}

func TestVerifyRejectsUnknownCredential(t *testing.T) {
	w := newOtpWarden(4)
	if _, err := w.Verify(proof("ghost", 100)); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown Verify error = %v, want ErrUnknownCredential", err)
	}
	if _, ok := w.StepState("ghost"); ok {
		t.Fatal("StepState(ghost) found, want absent")
	}
	if got := w.Revoke("ghost"); got != 0 {
		t.Fatalf("Revoke(ghost) = %d, want 0", got)
	}
}

func TestVerifyAcceptsStepInsideDriftWindow(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	res := mustVerify(t, w, proof("alice", 100))
	if res.CredentialID != "alice" || res.AcceptedStep != 100 || res.HighWater != 100 {
		t.Fatalf("Verify result = %+v, want accepted step 100 high water 100", res)
	}
	state, ok := w.StepState("alice")
	if !ok || state.HighWater != 100 || state.Failures != 0 || state.Locked {
		t.Fatalf("StepState(alice) = %+v, %v; want high water 100 and active", state, ok)
	}
	if got := w.UsedSteps("alice"); !reflect.DeepEqual(got, []int{100}) {
		t.Fatalf("UsedSteps(alice) = %v, want [100]", got)
	}
}

func TestVerifyRejectsReplayedStep(t *testing.T) {
	w := newOtpWarden(6)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	mustVerify(t, w, proof("alice", 100))
	if _, err := w.Verify(proof("alice", 100)); !errors.Is(err, impl.ErrStepReplayed) {
		t.Fatalf("replayed same step error = %v, want ErrStepReplayed", err)
	}
	if _, err := w.Verify(proof("alice", 99)); !errors.Is(err, impl.ErrStepReplayed) {
		t.Fatalf("lower step error = %v, want ErrStepReplayed", err)
	}
	state, _ := w.StepState("alice")
	if state.HighWater != 100 {
		t.Fatalf("high water after replay = %d, want 100", state.HighWater)
	}
}

func TestVerifyRejectsStepOutsideDriftWindow(t *testing.T) {
	w := newOtpWarden(6)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	if _, err := w.Verify(proof("alice", 97)); !errors.Is(err, impl.ErrStepOutOfWindow) {
		t.Fatalf("low step error = %v, want ErrStepOutOfWindow", err)
	}
	if _, err := w.Verify(proof("alice", 103)); !errors.Is(err, impl.ErrStepOutOfWindow) {
		t.Fatalf("high step error = %v, want ErrStepOutOfWindow", err)
	}
	state, _ := w.StepState("alice")
	if state.HighWater != 99 {
		t.Fatalf("high water after rejected window = %d, want 99", state.HighWater)
	}
}

func TestVerifyRejectsWrongCodeAndCountsFailure(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	bad := impl.OtpProof{CredentialID: "alice", Step: 100, Code: "wrong"}
	if _, err := w.Verify(bad); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("wrong code error = %v, want ErrCodeMismatch", err)
	}
	state, _ := w.StepState("alice")
	if state.Failures != 1 || state.HighWater != 99 || state.Locked {
		t.Fatalf("StepState(alice) = %+v; want one failure and unchanged high water", state)
	}
}

func TestVerifyLocksAfterFailureLimit(t *testing.T) {
	w := newOtpWarden(2)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	bad := impl.OtpProof{CredentialID: "alice", Step: 100, Code: "wrong"}
	if _, err := w.Verify(bad); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("first wrong code error = %v, want ErrCodeMismatch", err)
	}
	if _, err := w.Verify(bad); !errors.Is(err, impl.ErrCredentialLocked) {
		t.Fatalf("second wrong code error = %v, want ErrCredentialLocked", err)
	}
	state, _ := w.StepState("alice")
	if !state.Locked {
		t.Fatalf("StepState(alice) locked = false, want true")
	}
	if _, err := w.Verify(proof("alice", 100)); !errors.Is(err, impl.ErrCredentialLocked) {
		t.Fatalf("verify while locked error = %v, want ErrCredentialLocked", err)
	}
	if err := w.Unlock("alice"); err != nil {
		t.Fatalf("Unlock(alice) failed: %v", err)
	}
	res := mustVerify(t, w, proof("alice", 100))
	if res.HighWater != 100 {
		t.Fatalf("high water after unlock and verify = %d, want 100", res.HighWater)
	}
}

func TestRevokeIsTerminal(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	mustVerify(t, w, proof("alice", 100))
	if got := w.Revoke("alice"); got != 1 {
		t.Fatalf("Revoke(alice) = %d, want 1", got)
	}
	if _, err := w.Verify(proof("alice", 101)); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoked Verify error = %v, want ErrCredentialRevoked", err)
	}
	if got := w.Revoke("alice"); got != 0 {
		t.Fatalf("second Revoke(alice) = %d, want 0", got)
	}
	state, _ := w.StepState("alice")
	if !state.Revoked {
		t.Fatal("StepState(alice) revoked = false, want true")
	}
}

func TestResyncAcceptsTwoConsecutiveAheadSteps(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	res, err := w.Resync(proof("alice", 110), proof("alice", 111))
	if err != nil {
		t.Fatalf("Resync failed: %v", err)
	}
	if res.FirstStep != 110 || res.SecondStep != 111 || res.NewHighWater != 111 {
		t.Fatalf("Resync result = %+v, want steps 110/111 and high water 111", res)
	}
	state, _ := w.StepState("alice")
	if state.HighWater != 111 {
		t.Fatalf("high water after resync = %d, want 111", state.HighWater)
	}
	w.SetCurrentStep(111)
	mustVerify(t, w, proof("alice", 112))
}

func TestResyncRejectsNonConsecutiveSteps(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	if _, err := w.Resync(proof("alice", 110), proof("alice", 112)); !errors.Is(err, impl.ErrResyncMismatch) {
		t.Fatalf("non-consecutive Resync error = %v, want ErrResyncMismatch", err)
	}
	state, _ := w.StepState("alice")
	if state.HighWater != 99 {
		t.Fatalf("high water after failed resync = %d, want 99", state.HighWater)
	}
}

func TestResyncRejectsStepsBeyondAheadLimit(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	if _, err := w.Resync(proof("alice", 130), proof("alice", 131)); !errors.Is(err, impl.ErrResyncWindow) {
		t.Fatalf("far Resync error = %v, want ErrResyncWindow", err)
	}
	state, _ := w.StepState("alice")
	if state.HighWater != 99 {
		t.Fatalf("high water after out-of-range resync = %d, want 99", state.HighWater)
	}
}

func TestSuccessfulVerifyResetsFailures(t *testing.T) {
	w := newOtpWarden(3)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	bad := impl.OtpProof{CredentialID: "alice", Step: 100, Code: "wrong"}
	if _, err := w.Verify(bad); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("wrong code error = %v, want ErrCodeMismatch", err)
	}
	res := mustVerify(t, w, proof("alice", 100))
	if res.HighWater != 100 {
		t.Fatalf("high water after recovery = %d, want 100", res.HighWater)
	}
	state, _ := w.StepState("alice")
	if state.Failures != 0 {
		t.Fatalf("failures after recovery = %d, want 0", state.Failures)
	}
}

func TestConcurrentVerifyKeepsSingleWinner(t *testing.T) {
	w := newOtpWarden(1000)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Verify(proof("alice", 100))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	replayed := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrStepReplayed):
			replayed++
		default:
			t.Fatalf("concurrent Verify error = %v, want nil or ErrStepReplayed", err)
		}
	}
	if accepted != 1 || replayed != workers-1 {
		t.Fatalf("accepted = %d, replayed = %d; want 1 and %d", accepted, replayed, workers-1)
	}
	if got := w.UsedSteps("alice"); !reflect.DeepEqual(got, []int{100}) {
		t.Fatalf("UsedSteps(alice) = %v, want [100]", got)
	}
}

func TestSnapshotRestorePreservesCounterState(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	mustVerify(t, w, proof("alice", 100))
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOtpWarden(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.StepState("alice")
	if !ok || state.HighWater != 100 || state.Failures != 0 {
		t.Fatalf("restored StepState(alice) = %+v, %v; want high water 100 and no failures", state, ok)
	}
	if got := restored.UsedSteps("alice"); !reflect.DeepEqual(got, []int{100}) {
		t.Fatalf("restored UsedSteps(alice) = %v, want [100]", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newOtpWarden(4)
	w.SetCurrentStep(100)
	mustEnroll(t, w, "alice", 100)
	if err := w.Restore([]byte("not-a-counter")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := w.StepState("alice")
	if !ok || state.HighWater != 99 {
		t.Fatalf("StepState(alice) after bad restore = %+v, %v; want high water 99", state, ok)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
}
