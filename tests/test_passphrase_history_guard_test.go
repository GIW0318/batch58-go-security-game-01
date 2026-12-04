package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-05"
)

var guardNow = time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)

const (
	testTenant  = "tenant-a"
	testSubject = "user-1"
)

func newGuard(t *testing.T) *impl.PassphraseHistoryGuard {
	t.Helper()
	g := impl.NewPassphraseHistoryGuard(impl.GuardConfig{MaxHistoryDepth: 4, MaxAttempts: 3})
	g.SetNow(guardNow)
	if err := g.SetGlobalPolicy(impl.Policy{
		MinLength:    10,
		RequireDigit: true,
		RequireUpper: true,
		RequireLower: true,
		HistoryDepth: 2,
		MaxAge:       24 * time.Hour,
	}); err != nil {
		t.Fatalf("SetGlobalPolicy failed: %v", err)
	}
	return g
}

func changeReq(requestID, passphrase string, expectedGeneration int) impl.ChangeRequest {
	return impl.ChangeRequest{
		Tenant:             testTenant,
		Subject:            testSubject,
		RequestID:          requestID,
		NewPassphrase:      passphrase,
		ExpectedGeneration: expectedGeneration,
	}
}

func mustChange(t *testing.T, g *impl.PassphraseHistoryGuard, requestID, passphrase string, expectedGeneration int) impl.ChangeResult {
	t.Helper()
	result, err := g.Change(changeReq(requestID, passphrase, expectedGeneration))
	if err != nil {
		t.Fatalf("Change(%q) failed: %v", requestID, err)
	}
	return result
}

func TestPolicyMergeTakesStricterValues(t *testing.T) {
	g := newGuard(t)
	if err := g.SetTenantPolicy(testTenant, impl.Policy{
		MinLength:     8,
		RequireDigit:  false,
		RequireSymbol: true,
		HistoryDepth:  3,
		MaxAge:        12 * time.Hour,
	}); err != nil {
		t.Fatalf("SetTenantPolicy failed: %v", err)
	}
	effective, err := g.EffectivePolicy(testTenant)
	if err != nil {
		t.Fatalf("EffectivePolicy failed: %v", err)
	}
	if effective.MinLength != 10 || effective.HistoryDepth != 3 {
		t.Fatalf("effective policy = %+v, want min length 10 and history depth 3", effective)
	}
	if !effective.RequireDigit || !effective.RequireUpper || !effective.RequireLower || !effective.RequireSymbol {
		t.Fatalf("effective classes = %+v, want all classes required", effective)
	}
	if effective.MaxAge != 12*time.Hour {
		t.Fatalf("effective max age = %v, want 12h", effective.MaxAge)
	}
	if err := g.SetTenantPolicy(testTenant, impl.Policy{MinLength: -1}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("negative min length error = %v, want ErrInvalidPolicy", err)
	}
	if err := g.SetTenantPolicy("", impl.Policy{MinLength: 1}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidPolicy", err)
	}
}

func TestChangeRejectsBlankFields(t *testing.T) {
	g := newGuard(t)
	if _, err := g.Change(impl.ChangeRequest{Subject: testSubject, RequestID: "r1", NewPassphrase: "Abcdefgh1!"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Change(impl.ChangeRequest{Tenant: testTenant, RequestID: "r1", NewPassphrase: "Abcdefgh1!"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Change(impl.ChangeRequest{Tenant: testTenant, Subject: testSubject, NewPassphrase: "Abcdefgh1!"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Change(impl.ChangeRequest{Tenant: testTenant, Subject: testSubject, RequestID: "r1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank passphrase error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Verify("", testSubject, "Abcdefgh1!"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank verify tenant error = %v, want ErrInvalidRequest", err)
	}
}

func TestFirstChangeEnrollsSubject(t *testing.T) {
	g := newGuard(t)
	result := mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	if result.Generation != 1 || result.InvalidatedSessions != 0 {
		t.Fatalf("enroll result = %+v, want generation 1 and no sessions", result)
	}
	if !result.ChangedAt.Equal(guardNow) {
		t.Fatalf("changed at = %v, want %v", result.ChangedAt, guardNow)
	}
	if want := guardNow.Add(24 * time.Hour); !result.ExpiresAt.Equal(want) {
		t.Fatalf("expires at = %v, want %v", result.ExpiresAt, want)
	}
	generation, ok := g.Generation(testTenant, testSubject)
	if !ok || generation != 1 {
		t.Fatalf("generation = %d, %v; want 1, true", generation, ok)
	}
}

func TestChangeEnforcesPolicyClasses(t *testing.T) {
	g := newGuard(t)
	if _, err := g.Change(changeReq("req-short", "Abcdefg1!", 0)); !errors.Is(err, impl.ErrPolicyViolation) {
		t.Fatalf("short passphrase error = %v, want ErrPolicyViolation", err)
	}
	if _, err := g.Change(changeReq("req-nodigit", "Abcdefghij", 0)); !errors.Is(err, impl.ErrPolicyViolation) {
		t.Fatalf("missing digit error = %v, want ErrPolicyViolation", err)
	}
	if _, err := g.Change(changeReq("req-noupper", "abcdefgh1!", 0)); !errors.Is(err, impl.ErrPolicyViolation) {
		t.Fatalf("missing upper error = %v, want ErrPolicyViolation", err)
	}
	if _, ok := g.Generation(testTenant, testSubject); ok {
		t.Fatal("subject enrolled after rejected changes")
	}
}

func TestHistoryDepthBlocksRecentPassphrases(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	mustChange(t, g, "req-2", "Abcdefgh2!", 1)
	mustChange(t, g, "req-3", "Abcdefgh3!", 2)
	if _, err := g.Change(changeReq("req-4", "Abcdefgh1!", 3)); !errors.Is(err, impl.ErrPassphraseReused) {
		t.Fatalf("history reuse error = %v, want ErrPassphraseReused", err)
	}
	mustChange(t, g, "req-5", "Abcdefgh4!", 3)
	result := mustChange(t, g, "req-6", "Abcdefgh1!", 4)
	if result.Generation != 5 {
		t.Fatalf("generation after evicted reuse = %d, want 5", result.Generation)
	}
}

func TestCurrentPassphraseCannotBeReused(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	if _, err := g.Change(changeReq("req-2", "Abcdefgh1!", 1)); !errors.Is(err, impl.ErrPassphraseReused) {
		t.Fatalf("current reuse error = %v, want ErrPassphraseReused", err)
	}
	if generation, _ := g.Generation(testTenant, testSubject); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
}

func TestChangeReplayReturnsOriginalResult(t *testing.T) {
	g := newGuard(t)
	first := mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	replay := mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	if replay.Generation != first.Generation || !replay.ChangedAt.Equal(first.ChangedAt) {
		t.Fatalf("replay result = %+v, want original %+v", replay, first)
	}
	if generation, _ := g.Generation(testTenant, testSubject); generation != 1 {
		t.Fatalf("generation after replay = %d, want 1", generation)
	}
	result, err := g.Verify(testTenant, testSubject, "Abcdefgh1!")
	if err != nil || !result.OK || result.Generation != 1 {
		t.Fatalf("verify after replay = %+v, %v; want OK at generation 1", result, err)
	}
}

func TestChangeRejectsRequestIDReuseWithDifferentPayload(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	if _, err := g.Change(changeReq("req-1", "Abcdefgh2!", 1)); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting replay error = %v, want ErrRequestConflict", err)
	}
	if generation, _ := g.Generation(testTenant, testSubject); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	result, err := g.Verify(testTenant, testSubject, "Abcdefgh2!")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if result.OK {
		t.Fatal("conflicting replay changed the passphrase")
	}
}

func TestConcurrentChangeKeepsSingleWinner(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-base", "Abcdefgh1!", 0)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := g.Change(changeReq(
				fmt.Sprintf("req-%02d", index),
				fmt.Sprintf("Abcdefgh%02d!", index+2),
				1,
			))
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
		case errors.Is(err, impl.ErrConcurrentChange):
		default:
			t.Fatalf("concurrent change error = %v, want nil or ErrConcurrentChange", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted changes = %d, want exactly 1", accepted)
	}
	if generation, _ := g.Generation(testTenant, testSubject); generation != 2 {
		t.Fatalf("generation after concurrent change = %d, want 2", generation)
	}
}

func TestVerifyAttemptBudgetLocksSubject(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	first, err := g.Verify(testTenant, testSubject, "Wrongpass1!")
	if err != nil || first.OK || first.RemainingAttempts != 2 {
		t.Fatalf("first wrong verify = %+v, %v; want failure with 2 attempts left", first, err)
	}
	second, err := g.Verify(testTenant, testSubject, "Wrongpass2!")
	if err != nil || second.OK || second.RemainingAttempts != 1 {
		t.Fatalf("second wrong verify = %+v, %v; want failure with 1 attempt left", second, err)
	}
	if _, err := g.Verify(testTenant, testSubject, "Wrongpass3!"); !errors.Is(err, impl.ErrSubjectLocked) {
		t.Fatalf("third wrong verify error = %v, want ErrSubjectLocked", err)
	}
	if !g.Locked(testTenant, testSubject) {
		t.Fatal("subject not locked after exhausting attempts")
	}
	if _, err := g.Verify(testTenant, testSubject, "Abcdefgh1!"); !errors.Is(err, impl.ErrSubjectLocked) {
		t.Fatalf("verify while locked error = %v, want ErrSubjectLocked", err)
	}
}

func TestUnlockClearsAttemptBudget(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	for i := 0; i < 3; i++ {
		_, _ = g.Verify(testTenant, testSubject, "Wrongpass1!")
	}
	if !g.Locked(testTenant, testSubject) {
		t.Fatal("subject not locked")
	}
	if err := g.Unlock(testTenant, testSubject); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	result, err := g.Verify(testTenant, testSubject, "Abcdefgh1!")
	if err != nil || !result.OK || result.Generation != 1 {
		t.Fatalf("verify after unlock = %+v, %v; want OK", result, err)
	}
}

func TestChangeInvalidatesBoundSessions(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	for _, sessionID := range []string{"session-1", "session-2", "session-3"} {
		if err := g.BindSession(testTenant, testSubject, sessionID); err != nil {
			t.Fatalf("BindSession(%q) failed: %v", sessionID, err)
		}
	}
	if got := g.SessionCount(testTenant, testSubject); got != 3 {
		t.Fatalf("session count = %d, want 3", got)
	}
	result := mustChange(t, g, "req-2", "Abcdefgh2!", 1)
	if result.InvalidatedSessions != 3 {
		t.Fatalf("invalidated sessions = %d, want 3", result.InvalidatedSessions)
	}
	if got := g.SessionCount(testTenant, testSubject); got != 0 {
		t.Fatalf("session count after change = %d, want 0", got)
	}
}

func TestExpiredPassphraseRequiresChange(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	g.SetNow(guardNow.Add(25 * time.Hour))
	if _, err := g.Verify(testTenant, testSubject, "Abcdefgh1!"); !errors.Is(err, impl.ErrPassphraseExpired) {
		t.Fatalf("expired verify error = %v, want ErrPassphraseExpired", err)
	}
	result := mustChange(t, g, "req-2", "Abcdefgh2!", 1)
	if result.Generation != 2 {
		t.Fatalf("generation after expired change = %d, want 2", result.Generation)
	}
	if want := guardNow.Add(25*time.Hour + 24*time.Hour); !result.ExpiresAt.Equal(want) {
		t.Fatalf("new expiry = %v, want %v", result.ExpiresAt, want)
	}
	if verify, err := g.Verify(testTenant, testSubject, "Abcdefgh2!"); err != nil || !verify.OK {
		t.Fatalf("verify after expired change = %+v, %v; want OK", verify, err)
	}
}

func TestSnapshotRestorePreservesHistory(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	mustChange(t, g, "req-2", "Abcdefgh2!", 1)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation, ok := restored.Generation(testTenant, testSubject); !ok || generation != 2 {
		t.Fatalf("restored generation = %d, %v; want 2, true", generation, ok)
	}
	if _, err := restored.Change(changeReq("req-3", "Abcdefgh1!", 2)); !errors.Is(err, impl.ErrPassphraseReused) {
		t.Fatalf("restored history reuse error = %v, want ErrPassphraseReused", err)
	}
	result := mustChange(t, restored, "req-4", "Abcdefgh3!", 2)
	if result.Generation != 3 {
		t.Fatalf("generation after restored change = %d, want 3", result.Generation)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newGuard(t)
	mustChange(t, g, "req-1", "Abcdefgh1!", 0)
	if err := g.Restore([]byte("not-a-guard")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if generation, ok := g.Generation(testTenant, testSubject); !ok || generation != 1 {
		t.Fatalf("generation after bad restore = %d, %v; want 1, true", generation, ok)
	}
	if result, err := g.Verify(testTenant, testSubject, "Abcdefgh1!"); err != nil || !result.OK {
		t.Fatalf("verify after bad restore = %+v, %v; want OK", result, err)
	}
}
