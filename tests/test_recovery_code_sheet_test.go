package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-auth-20"
)

func newSheetLedger() *impl.RecoveryCodeSheet {
	return impl.NewRecoveryCodeSheet(impl.SheetConfig{
		MaxCodesPerSheet: 8,
		MaxUsers:         16,
		WarnAt:           2,
	})
}

func mustIssueSheet(t *testing.T, s *impl.RecoveryCodeSheet, userID string, count int) impl.CodeSheet {
	t.Helper()
	sheet, err := s.Issue(userID, count)
	if err != nil {
		t.Fatalf("Issue(%q, %d) failed: %v", userID, count, err)
	}
	return sheet
}

func mustConsumeCode(t *testing.T, s *impl.RecoveryCodeSheet, userID, code string) impl.ConsumeResult {
	t.Helper()
	result, err := s.Consume(userID, code)
	if err != nil {
		t.Fatalf("Consume(%q, %q) failed: %v", userID, code, err)
	}
	return result
}

func mustRemaining(t *testing.T, s *impl.RecoveryCodeSheet, userID string) int {
	t.Helper()
	remaining, err := s.Remaining(userID)
	if err != nil {
		t.Fatalf("Remaining(%q) failed: %v", userID, err)
	}
	return remaining
}

func TestIssueRejectsInvalidCountAndReturnsUniqueCodes(t *testing.T) {
	s := newSheetLedger()
	if _, err := s.Issue("", 3); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	for _, count := range []int{0, -1, 99} {
		if _, err := s.Issue("u1", count); !errors.Is(err, impl.ErrInvalidCount) {
			t.Fatalf("Issue(u1, %d) error = %v, want ErrInvalidCount", count, err)
		}
	}
	sheet := mustIssueSheet(t, s, "u1", 4)
	if sheet.Generation != 1 || sheet.Total != 4 || sheet.Remaining != 4 {
		t.Fatalf("sheet = %+v, want generation 1 total 4 remaining 4", sheet)
	}
	if len(sheet.Codes) != 4 {
		t.Fatalf("codes = %d, want 4", len(sheet.Codes))
	}
	seen := make(map[string]bool)
	for _, code := range sheet.Codes {
		if code == "" {
			t.Fatal("issued blank recovery code")
		}
		if seen[code] {
			t.Fatalf("duplicate recovery code %q", code)
		}
		seen[code] = true
	}
}

func TestIssueReplacementMakesOldCodesStale(t *testing.T) {
	s := newSheetLedger()
	old := mustIssueSheet(t, s, "u1", 3)
	fresh := mustIssueSheet(t, s, "u1", 3)
	if fresh.Generation != 2 {
		t.Fatalf("replacement generation = %d, want 2", fresh.Generation)
	}
	if _, err := s.Consume("u1", old.Codes[0]); !errors.Is(err, impl.ErrStaleCode) {
		t.Fatalf("old code after replacement error = %v, want ErrStaleCode", err)
	}
	result := mustConsumeCode(t, s, "u1", fresh.Codes[0])
	if result.Generation != 2 || result.Remaining != 2 {
		t.Fatalf("fresh consume result = %+v, want generation 2 remaining 2", result)
	}
}

func TestUnknownUserErrors(t *testing.T) {
	s := newSheetLedger()
	if _, err := s.Consume("ghost", "code"); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("Consume(ghost) error = %v, want ErrUserNotFound", err)
	}
	if _, err := s.Remaining("ghost"); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("Remaining(ghost) error = %v, want ErrUserNotFound", err)
	}
	if _, err := s.Revoke("ghost"); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("Revoke(ghost) error = %v, want ErrUserNotFound", err)
	}
	if _, ok := s.Lookup("ghost"); ok {
		t.Fatal("Lookup(ghost) = found, want missing")
	}
	if got := s.CodeCount("ghost"); got != 0 {
		t.Fatalf("CodeCount(ghost) = %d, want 0", got)
	}
}

func TestConsumeRejectsWrongAndMalformedCode(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 3)
	if _, err := s.Consume("u1", "g1-wrong"); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("wrong code error = %v, want ErrCodeInvalid", err)
	}
	if _, err := s.Consume("u1", "nonsense"); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("malformed code error = %v, want ErrCodeInvalid", err)
	}
	if got := mustRemaining(t, s, "u1"); got != 3 {
		t.Fatalf("remaining after invalid codes = %d, want 3", got)
	}
	if result := mustConsumeCode(t, s, "u1", sheet.Codes[0]); result.Remaining != 2 {
		t.Fatalf("valid consume remaining = %d, want 2", result.Remaining)
	}
}

func TestConsumeMarksCodeUsedAndReportsRemaining(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 4)
	result := mustConsumeCode(t, s, "u1", sheet.Codes[0])
	if result.UserID != "u1" || result.Generation != 1 || result.Remaining != 3 || result.Warning {
		t.Fatalf("consume result = %+v, want generation 1 remaining 3 without warning", result)
	}
	if got := mustRemaining(t, s, "u1"); got != 3 {
		t.Fatalf("remaining = %d, want 3", got)
	}
	view, ok := s.Lookup("u1")
	if !ok || view.Used != 1 || view.Remaining != 3 || view.Status != impl.SheetActive {
		t.Fatalf("view after consume = %+v, %v; want active with 1 used", view, ok)
	}
}

func TestConsumeRejectsUsedCode(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 3)
	mustConsumeCode(t, s, "u1", sheet.Codes[0])
	if _, err := s.Consume("u1", sheet.Codes[0]); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("second consume error = %v, want ErrCodeUsed", err)
	}
	if got := mustRemaining(t, s, "u1"); got != 2 {
		t.Fatalf("remaining after used-code rejection = %d, want 2", got)
	}
}

func TestWarningAndExhaustion(t *testing.T) {
	s := impl.NewRecoveryCodeSheet(impl.SheetConfig{
		MaxCodesPerSheet: 4,
		MaxUsers:         8,
		WarnAt:           2,
	})
	sheet := mustIssueSheet(t, s, "u1", 4)
	steps := []struct {
		index   int
		want    int
		warning bool
	}{
		{0, 3, false},
		{1, 2, true},
		{2, 1, true},
		{3, 0, true},
	}
	for _, step := range steps {
		result := mustConsumeCode(t, s, "u1", sheet.Codes[step.index])
		if result.Remaining != step.want || result.Warning != step.warning {
			t.Fatalf("consume %d result = %+v, want remaining %d warning %v", step.index, result, step.want, step.warning)
		}
	}
	if _, err := s.Consume("u1", sheet.Codes[0]); !errors.Is(err, impl.ErrSheetExhausted) {
		t.Fatalf("exhausted consume error = %v, want ErrSheetExhausted", err)
	}
}

func TestRevokeInvalidatesRemainingCodes(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 3)
	mustConsumeCode(t, s, "u1", sheet.Codes[0])
	remaining, err := s.Revoke("u1")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if remaining != 2 {
		t.Fatalf("revoked remaining = %d, want 2", remaining)
	}
	if view, ok := s.Lookup("u1"); !ok || view.Status != impl.SheetRevoked {
		t.Fatalf("view after revoke = %+v, %v; want revoked", view, ok)
	}
	if _, err := s.Consume("u1", sheet.Codes[1]); !errors.Is(err, impl.ErrSheetRevoked) {
		t.Fatalf("consume after revoke error = %v, want ErrSheetRevoked", err)
	}
	again, err := s.Revoke("u1")
	if err != nil || again != 0 {
		t.Fatalf("second Revoke = %d, %v; want 0, nil", again, err)
	}
}

func TestLookupAndStats(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 5)
	view, ok := s.Lookup("u1")
	if !ok || view.Generation != sheet.Generation || view.Total != 5 || view.Remaining != 5 || view.Used != 0 {
		t.Fatalf("initial view = %+v, %v; want empty active sheet", view, ok)
	}
	if view.Status != impl.SheetActive || view.Warning {
		t.Fatalf("initial status/warning = %q/%v, want active/false", view.Status, view.Warning)
	}
	if got := s.CodeCount("u1"); got != 5 {
		t.Fatalf("CodeCount = %d, want 5", got)
	}
	if got := s.SheetCount(); got != 1 {
		t.Fatalf("SheetCount = %d, want 1", got)
	}
	stats := s.Stats()
	if stats.Users != 1 || stats.ActiveSheets != 1 || stats.RevokedSheets != 0 {
		t.Fatalf("stats = %+v, want 1 user and 1 active sheet", stats)
	}
}

func TestConcurrentSameCodeHasSingleWinner(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 4)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Consume("u1", sheet.Codes[0])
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
		case errors.Is(err, impl.ErrCodeUsed):
		default:
			t.Fatalf("concurrent consume error = %v, want ErrCodeUsed", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted consumptions = %d, want exactly 1", accepted)
	}
	if got := mustRemaining(t, s, "u1"); got != 3 {
		t.Fatalf("remaining after race = %d, want 3", got)
	}
}

func TestConcurrentDifferentCodesAllSucceed(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 4)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(code string) {
			defer wg.Done()
			_, err := s.Consume("u1", code)
			errs <- err
		}(sheet.Codes[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent distinct consume error = %v, want nil", err)
		}
	}
	if got := mustRemaining(t, s, "u1"); got != 0 {
		t.Fatalf("remaining after consuming all = %d, want 0", got)
	}
	if view, _ := s.Lookup("u1"); view.Status != impl.SheetExhausted {
		t.Fatalf("view status = %q, want exhausted", view.Status)
	}
	if stats := s.Stats(); stats.ActiveSheets != 0 {
		t.Fatalf("active sheets = %d, want 0", stats.ActiveSheets)
	}
}

func TestGenerationIncrementsOnIssue(t *testing.T) {
	s := newSheetLedger()
	first := mustIssueSheet(t, s, "u1", 2)
	second := mustIssueSheet(t, s, "u1", 3)
	if first.Generation != 1 || second.Generation != 2 {
		t.Fatalf("generations = %d then %d, want 1 then 2", first.Generation, second.Generation)
	}
	view, ok := s.Lookup("u1")
	if !ok || view.Generation != 2 || view.Total != 3 || view.Remaining != 3 {
		t.Fatalf("view after reissue = %+v, %v; want generation 2 total 3", view, ok)
	}
	if got := s.SheetCount(); got != 1 {
		t.Fatalf("SheetCount = %d, want 1", got)
	}
	if got := s.CodeCount("u1"); got != 3 {
		t.Fatalf("CodeCount = %d, want 3", got)
	}
}

func TestSnapshotRestorePreservesUsedCodes(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 3)
	mustConsumeCode(t, s, "u1", sheet.Codes[0])
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSheetLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustRemaining(t, restored, "u1"); got != 2 {
		t.Fatalf("restored remaining = %d, want 2", got)
	}
	view, ok := restored.Lookup("u1")
	if !ok || view.Used != 1 || view.Generation != 1 {
		t.Fatalf("restored view = %+v, %v; want generation 1 with 1 used", view, ok)
	}
	if _, err := restored.Consume("u1", sheet.Codes[0]); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("used code after restore error = %v, want ErrCodeUsed", err)
	}
	result := mustConsumeCode(t, restored, "u1", sheet.Codes[1])
	if result.Remaining != 1 {
		t.Fatalf("unused code after restore remaining = %d, want 1", result.Remaining)
	}
}

func TestSnapshotRestorePreservesRevokedAndRejectsMalformed(t *testing.T) {
	s := newSheetLedger()
	sheet := mustIssueSheet(t, s, "u1", 2)
	if _, err := s.Revoke("u1"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSheetLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if view, ok := restored.Lookup("u1"); !ok || view.Status != impl.SheetRevoked {
		t.Fatalf("restored view = %+v, %v; want revoked", view, ok)
	}
	if _, err := restored.Consume("u1", sheet.Codes[0]); !errors.Is(err, impl.ErrSheetRevoked) {
		t.Fatalf("consume after restored revoke error = %v, want ErrSheetRevoked", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if view, _ := restored.Lookup("u1"); view.Status != impl.SheetRevoked {
		t.Fatalf("status after malformed restore = %q, want revoked", view.Status)
	}
}

func TestMaxUsersLimit(t *testing.T) {
	s := impl.NewRecoveryCodeSheet(impl.SheetConfig{
		MaxCodesPerSheet: 4,
		MaxUsers:         2,
		WarnAt:           1,
	})
	mustIssueSheet(t, s, "u1", 2)
	mustIssueSheet(t, s, "u2", 2)
	if _, err := s.Issue("u3", 2); !errors.Is(err, impl.ErrUserLimit) {
		t.Fatalf("over-limit issue error = %v, want ErrUserLimit", err)
	}
	if got := mustRemaining(t, s, "u1"); got != 2 {
		t.Fatalf("u1 remaining = %d, want 2", got)
	}
}
