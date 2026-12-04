package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-14"
)

var codebookNow = time.Date(2026, 7, 8, 9, 30, 0, 0, time.UTC)

func newRecoveryBook() *impl.RecoveryCodeBook {
	b := impl.NewRecoveryCodeBook(impl.CodebookConfig{
		MaxCodesPerBook:    8,
		MaxAttemptsPerBook: 3,
		BookTTL:            10 * time.Minute,
	})
	b.SetNow(codebookNow)
	return b
}

func mustIssueBook(t *testing.T, b *impl.RecoveryCodeBook, account string, count int) impl.BookIssue {
	t.Helper()
	issue, err := b.IssueBook(account, count)
	if err != nil {
		t.Fatalf("IssueBook(%q, %d) failed: %v", account, count, err)
	}
	if len(issue.Codes) != count {
		t.Fatalf("IssueBook(%q, %d) returned %d codes, want %d", account, count, len(issue.Codes), count)
	}
	return issue
}

func mustBookStatus(t *testing.T, b *impl.RecoveryCodeBook, account string) impl.BookStatus {
	t.Helper()
	status, ok := b.Status(account)
	if !ok {
		t.Fatalf("Status(%q) not found", account)
	}
	return status
}

func TestIssueRejectsInvalidInput(t *testing.T) {
	b := newRecoveryBook()
	if _, err := b.IssueBook("", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.IssueBook("acct-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero count error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.IssueBook("acct-1", 9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over count error = %v, want ErrInvalidRequest", err)
	}
	issue := mustIssueBook(t, b, "acct-1", 3)
	if issue.Generation != 1 || issue.AccountID != "acct-1" {
		t.Fatalf("first issue = %+v, want account acct-1 generation 1", issue)
	}
}

func TestIssueReturnsPlaintextOnce(t *testing.T) {
	b := newRecoveryBook()
	issue := mustIssueBook(t, b, "acct-2", 4)
	seen := map[string]bool{}
	for _, code := range issue.Codes {
		if code == "" {
			t.Fatal("issued code is empty")
		}
		if seen[code] {
			t.Fatalf("duplicate issued code %q", code)
		}
		seen[code] = true
	}
	status := mustBookStatus(t, b, "acct-2")
	if status.Status != impl.BookActive {
		t.Fatalf("book status = %q, want active", status.Status)
	}
	if status.TotalCodes != 4 || status.Remaining != 4 {
		t.Fatalf("book counts = %d/%d, want 4/4", status.TotalCodes, status.Remaining)
	}
	if status.AttemptsUsed != 0 || status.AttemptsLeft != 3 {
		t.Fatalf("book attempts = %d/%d, want 0/3", status.AttemptsUsed, status.AttemptsLeft)
	}
	if !status.IssuedAt.Equal(codebookNow) {
		t.Fatalf("issued at = %v, want %v", status.IssuedAt, codebookNow)
	}
	if want := codebookNow.Add(10 * time.Minute); !status.ExpiresAt.Equal(want) {
		t.Fatalf("expires at = %v, want %v", status.ExpiresAt, want)
	}
}

func TestIssueSupersedesPreviousGeneration(t *testing.T) {
	b := newRecoveryBook()
	first := mustIssueBook(t, b, "acct-3", 2)
	second := mustIssueBook(t, b, "acct-3", 2)
	if second.Generation != 2 {
		t.Fatalf("second generation = %d, want 2", second.Generation)
	}
	latest := mustBookStatus(t, b, "acct-3")
	if latest.Generation != 2 || latest.Status != impl.BookActive || latest.Remaining != 2 {
		t.Fatalf("latest book = %+v, want generation 2 active with 2 codes", latest)
	}
	old, ok := b.LookupBook("acct-3", first.Generation)
	if !ok {
		t.Fatalf("LookupBook(acct-3, %d) not found", first.Generation)
	}
	if old.Status != impl.BookSuperseded || old.TotalCodes != 2 || old.Remaining != 2 {
		t.Fatalf("old book = %+v, want superseded 2/2", old)
	}
}

func TestLookupBookUnknownAccount(t *testing.T) {
	b := newRecoveryBook()
	if _, ok := b.LookupBook("ghost", 1); ok {
		t.Fatal("LookupBook(ghost) = found, want missing")
	}
	mustIssueBook(t, b, "acct-4", 2)
	if _, ok := b.LookupBook("acct-4", 1); !ok {
		t.Fatal("LookupBook(acct-4, 1) not found after issue")
	}
	if _, ok := b.LookupBook("acct-4", 2); ok {
		t.Fatal("LookupBook(acct-4, 2) = found, want missing generation")
	}
}

func TestRedeemRejectsUnknownAccount(t *testing.T) {
	b := newRecoveryBook()
	if _, err := b.Redeem("ghost", "ABCD-1234"); !errors.Is(err, impl.ErrNoActiveBook) {
		t.Fatalf("unknown account error = %v, want ErrNoActiveBook", err)
	}
}

func TestRedeemWrongCodeConsumesAttempt(t *testing.T) {
	b := newRecoveryBook()
	mustIssueBook(t, b, "acct-5", 2)
	if _, err := b.Redeem("acct-5", "NOT-A-CODE"); !errors.Is(err, impl.ErrCodeRejected) {
		t.Fatalf("wrong code error = %v, want ErrCodeRejected", err)
	}
	if got := b.AttemptsLeft("acct-5"); got != 2 {
		t.Fatalf("attempts left = %d, want 2", got)
	}
	status := mustBookStatus(t, b, "acct-5")
	if status.AttemptsUsed != 1 || status.Remaining != 2 {
		t.Fatalf("status after wrong code = %+v, want 1 attempt used and 2 remaining", status)
	}
}

func TestRedeemConsumesCodeOnce(t *testing.T) {
	b := newRecoveryBook()
	issue := mustIssueBook(t, b, "acct-6", 3)
	result, err := b.Redeem("acct-6", issue.Codes[0])
	if err != nil {
		t.Fatalf("Redeem(first code) failed: %v", err)
	}
	if result.CodeIndex != 1 || result.Remaining != 2 || result.Generation != 1 {
		t.Fatalf("redeem result = %+v, want index 1, remaining 2, generation 1", result)
	}
	if _, err := b.Redeem("acct-6", issue.Codes[0]); !errors.Is(err, impl.ErrCodeConsumed) {
		t.Fatalf("second redeem error = %v, want ErrCodeConsumed", err)
	}
	if got := b.Remaining("acct-6"); got != 2 {
		t.Fatalf("remaining after repeated redeem = %d, want 2", got)
	}
}

func TestRedeemExpiredBook(t *testing.T) {
	b := newRecoveryBook()
	issue := mustIssueBook(t, b, "acct-7", 2)
	b.SetNow(codebookNow.Add(10 * time.Minute))
	if _, err := b.Redeem("acct-7", issue.Codes[0]); !errors.Is(err, impl.ErrBookExpired) {
		t.Fatalf("expired redeem error = %v, want ErrBookExpired", err)
	}
	status := mustBookStatus(t, b, "acct-7")
	if status.Status != impl.BookExpired {
		t.Fatalf("status after expired redeem = %q, want expired", status.Status)
	}
}

func TestRedeemAttemptBudgetExhausted(t *testing.T) {
	b := impl.NewRecoveryCodeBook(impl.CodebookConfig{
		MaxCodesPerBook:    5,
		MaxAttemptsPerBook: 2,
		BookTTL:            10 * time.Minute,
	})
	b.SetNow(codebookNow)
	issue := mustIssueBook(t, b, "acct-8", 2)
	for i := 0; i < 2; i++ {
		if _, err := b.Redeem("acct-8", "WRONG-CODE"); !errors.Is(err, impl.ErrCodeRejected) {
			t.Fatalf("wrong attempt %d error = %v, want ErrCodeRejected", i, err)
		}
	}
	if got := b.AttemptsLeft("acct-8"); got != 0 {
		t.Fatalf("attempts left at budget end = %d, want 0", got)
	}
	if _, err := b.Redeem("acct-8", issue.Codes[0]); !errors.Is(err, impl.ErrAttemptsExhausted) {
		t.Fatalf("correct code after exhausted budget error = %v, want ErrAttemptsExhausted", err)
	}
}

func TestRevokeBookInvalidatesRemaining(t *testing.T) {
	b := newRecoveryBook()
	issue := mustIssueBook(t, b, "acct-9", 3)
	if got := b.RevokeBook("acct-9"); got != 3 {
		t.Fatalf("RevokeBook = %d, want 3", got)
	}
	status := mustBookStatus(t, b, "acct-9")
	if status.Status != impl.BookRevoked {
		t.Fatalf("revoked status = %q, want revoked", status.Status)
	}
	if _, err := b.Redeem("acct-9", issue.Codes[0]); !errors.Is(err, impl.ErrBookRevoked) {
		t.Fatalf("redeem revoked book error = %v, want ErrBookRevoked", err)
	}
	if got := b.RevokeBook("acct-9"); got != 0 {
		t.Fatalf("second RevokeBook = %d, want 0", got)
	}
}

func TestReissueInvalidatesOldCodes(t *testing.T) {
	b := newRecoveryBook()
	oldIssue := mustIssueBook(t, b, "acct-10", 2)
	newIssue := mustIssueBook(t, b, "acct-10", 2)
	if _, err := b.Redeem("acct-10", oldIssue.Codes[0]); !errors.Is(err, impl.ErrCodeRejected) {
		t.Fatalf("old code after reissue error = %v, want ErrCodeRejected", err)
	}
	result, err := b.Redeem("acct-10", newIssue.Codes[0])
	if err != nil {
		t.Fatalf("new code redeem failed: %v", err)
	}
	if result.Generation != 2 || result.Remaining != 1 {
		t.Fatalf("new code result = %+v, want generation 2 with 1 remaining", result)
	}
}

func TestConcurrentRedeemSingleWinner(t *testing.T) {
	b := newRecoveryBook()
	issue := mustIssueBook(t, b, "acct-11", 4)
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Redeem("acct-11", issue.Codes[0])
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	consumed := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrCodeConsumed):
			consumed++
		default:
			t.Fatalf("concurrent redeem error = %v, want nil or ErrCodeConsumed", err)
		}
	}
	if success != 1 || consumed != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d consumed, want 1 / %d", success, consumed, workers-1)
	}
	if got := b.Remaining("acct-11"); got != 3 {
		t.Fatalf("remaining after concurrent redeem = %d, want 3", got)
	}
}

func TestSweepExpiredMarksActiveOnly(t *testing.T) {
	b := newRecoveryBook()
	mustIssueBook(t, b, "acct-12", 2)
	mustIssueBook(t, b, "acct-13", 2)
	if got := b.RevokeBook("acct-13"); got != 2 {
		t.Fatalf("RevokeBook(acct-13) = %d, want 2", got)
	}
	b.SetNow(codebookNow.Add(10 * time.Minute))
	if got := b.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if status := mustBookStatus(t, b, "acct-12"); status.Status != impl.BookExpired {
		t.Fatalf("acct-12 status = %q, want expired", status.Status)
	}
	if status := mustBookStatus(t, b, "acct-13"); status.Status != impl.BookRevoked {
		t.Fatalf("acct-13 status = %q, want revoked", status.Status)
	}
	if got := b.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesBooks(t *testing.T) {
	b := newRecoveryBook()
	issue := mustIssueBook(t, b, "acct-14", 3)
	if _, err := b.Redeem("acct-14", issue.Codes[0]); err != nil {
		t.Fatalf("Redeem before snapshot failed: %v", err)
	}
	before := mustBookStatus(t, b, "acct-14")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRecoveryBook()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(codebookNow)
	after := mustBookStatus(t, restored, "acct-14")
	if after.Generation != before.Generation || after.Remaining != 2 || after.AttemptsUsed != before.AttemptsUsed {
		t.Fatalf("restored status = %+v, want generation %d with 2 remaining", after, before.Generation)
	}
	if !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Fatalf("restored expiry = %v, want %v", after.ExpiresAt, before.ExpiresAt)
	}
	if _, err := restored.Redeem("acct-14", issue.Codes[0]); !errors.Is(err, impl.ErrCodeConsumed) {
		t.Fatalf("restored consumed code error = %v, want ErrCodeConsumed", err)
	}
	result, err := restored.Redeem("acct-14", issue.Codes[1])
	if err != nil {
		t.Fatalf("restored unused code failed: %v", err)
	}
	if result.Remaining != 1 {
		t.Fatalf("remaining after restored redeem = %d, want 1", result.Remaining)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newRecoveryBook()
	mustIssueBook(t, b, "acct-15", 2)
	if err := b.Restore([]byte("not-a-codebook-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	status := mustBookStatus(t, b, "acct-15")
	if status.Status != impl.BookActive || status.Remaining != 2 {
		t.Fatalf("status after bad restore = %+v, want active with 2 remaining", status)
	}
}
