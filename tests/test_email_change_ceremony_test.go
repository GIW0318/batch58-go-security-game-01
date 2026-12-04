package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-13"
)

var changeNow = time.Date(2026, 7, 9, 9, 0, 0, 0, time.UTC)

func newEmailCeremony() *impl.EmailChangeCeremony {
	c := impl.NewEmailChangeCeremony(impl.ChangeConfig{
		ConfirmWindow:    10 * time.Minute,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 3,
	})
	c.SetNow(changeNow)
	return c
}

func mustRegisterEmail(t *testing.T, c *impl.EmailChangeCeremony, account, email string) {
	t.Helper()
	if err := c.RegisterAccount(account, email); err != nil {
		t.Fatalf("RegisterAccount(%q, %q) failed: %v", account, email, err)
	}
}

func mustRequestChange(t *testing.T, c *impl.EmailChangeCeremony, account, oldEmail, newEmail string) impl.ChangeIssued {
	t.Helper()
	issued, err := c.Request(impl.ChangeRequestInput{AccountID: account, OldEmail: oldEmail, NewEmail: newEmail})
	if err != nil {
		t.Fatalf("Request(%q, %q -> %q) failed: %v", account, oldEmail, newEmail, err)
	}
	return issued
}

func confirmSide(t *testing.T, c *impl.EmailChangeCeremony, issued impl.ChangeIssued, side, email, code string) (impl.ChangeGrant, error) {
	t.Helper()
	proof := impl.ChangeProof{GrantID: issued.Grant.ID, Side: side, Email: email, Code: code}
	return c.Confirm(proof)
}

func TestRegisterAccountValidatesAndNormalizes(t *testing.T) {
	c := newEmailCeremony()
	if err := c.RegisterAccount("", "alice@example.com"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterAccount("alice", "not-an-email"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad email error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterEmail(t, c, "alice", "  Alice@Example.COM ")
	if got, ok := c.CurrentEmail("alice"); !ok || got != "alice@example.com" {
		t.Fatalf("CurrentEmail(alice) = %q, %v; want normalized address", got, ok)
	}
	if err := c.RegisterAccount("alice", "other@example.com"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate account error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterAccount("bob", "ALICE@example.com"); !errors.Is(err, impl.ErrEmailInUse) {
		t.Fatalf("shared address error = %v, want ErrEmailInUse", err)
	}
}

func TestRequestValidatesAndKeepsOnePending(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	input := impl.ChangeRequestInput{AccountID: "alice", OldEmail: "wrong@example.com", NewEmail: "alice.new@example.com"}
	if _, err := c.Request(input); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("stale old email error = %v, want ErrInvalidRequest", err)
	}
	badNew := impl.ChangeRequestInput{AccountID: "alice", OldEmail: "alice@example.com", NewEmail: "broken"}
	if _, err := c.Request(badNew); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad new email error = %v, want ErrInvalidRequest", err)
	}
	same := impl.ChangeRequestInput{AccountID: "alice", OldEmail: "alice@example.com", NewEmail: "ALICE@example.com"}
	if _, err := c.Request(same); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unchanged email error = %v, want ErrInvalidRequest", err)
	}
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "alice.new@example.com")
	if issued.Grant.Status != impl.ChangePending || issued.Grant.OldConfirmed || issued.Grant.NewConfirmed {
		t.Fatalf("grant = %+v, want pending with no confirmations", issued.Grant)
	}
	if issued.OldCode == "" || issued.NewCode == "" {
		t.Fatalf("proof codes = %q/%q, want both issued", issued.OldCode, issued.NewCode)
	}
	if want := changeNow.Add(10 * time.Minute); !issued.Grant.ExpiresAt.Equal(want) {
		t.Fatalf("grant expiry = %v, want %v", issued.Grant.ExpiresAt, want)
	}
	if _, err := c.Request(impl.ChangeRequestInput{AccountID: "alice", OldEmail: "alice@example.com", NewEmail: "second@example.com"}); !errors.Is(err, impl.ErrPendingExists) {
		t.Fatalf("second pending error = %v, want ErrPendingExists", err)
	}
	stats := c.Stats()
	if stats.Requests != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want 1 request and 1 pending", stats)
	}
}

func TestRequestRejectsAddressesInUseOrReserved(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	mustRegisterEmail(t, c, "bob", "bob@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "carol@example.com")
	if _, err := c.Request(impl.ChangeRequestInput{AccountID: "bob", OldEmail: "bob@example.com", NewEmail: "carol@example.com"}); !errors.Is(err, impl.ErrEmailInUse) {
		t.Fatalf("reserved address error = %v, want ErrEmailInUse", err)
	}
	if _, err := c.Request(impl.ChangeRequestInput{AccountID: "bob", OldEmail: "bob@example.com", NewEmail: "alice@example.com"}); !errors.Is(err, impl.ErrEmailInUse) {
		t.Fatalf("current address error = %v, want ErrEmailInUse", err)
	}
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode); err != nil {
		t.Fatalf("old confirmation failed: %v", err)
	}
	if _, err := confirmSide(t, c, issued, impl.SideNew, "carol@example.com", issued.NewCode); err != nil {
		t.Fatalf("new confirmation failed: %v", err)
	}
	if _, err := c.Request(impl.ChangeRequestInput{AccountID: "bob", OldEmail: "bob@example.com", NewEmail: "alice@example.com"}); !errors.Is(err, impl.ErrEmailInUse) {
		t.Fatalf("cooldown alias error = %v, want ErrEmailInUse", err)
	}
}

func TestLookupCurrentAndPendingCount(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	if _, ok := c.Lookup("missing"); ok {
		t.Fatal("Lookup(missing) = found, want missing")
	}
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	got, ok := c.Lookup(issued.Grant.ID)
	if !ok || got.AccountID != "alice" || got.NewEmail != "next@example.com" || got.Status != impl.ChangePending {
		t.Fatalf("Lookup = %+v, %v; want pending grant for alice", got, ok)
	}
	if current, ok := c.CurrentEmail("alice"); !ok || current != "alice@example.com" {
		t.Fatalf("CurrentEmail before commit = %q, %v; want old address", current, ok)
	}
	if got := c.PendingForAccount("alice"); got != 1 {
		t.Fatalf("PendingForAccount = %d, want 1", got)
	}
}

func TestConfirmOldOnlyLeavesGrantPending(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	grant, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode)
	if err != nil {
		t.Fatalf("old confirmation failed: %v", err)
	}
	if grant.Status != impl.ChangePending || !grant.OldConfirmed || grant.NewConfirmed {
		t.Fatalf("grant after old confirmation = %+v, want pending with only old confirmed", grant)
	}
	if current, _ := c.CurrentEmail("alice"); current != "alice@example.com" {
		t.Fatalf("CurrentEmail after one side = %q, want old address", current)
	}
}

func TestConfirmNewFirstThenOldCommits(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	if _, err := confirmSide(t, c, issued, impl.SideNew, "next@example.com", issued.NewCode); err != nil {
		t.Fatalf("new confirmation failed: %v", err)
	}
	grant, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode)
	if err != nil {
		t.Fatalf("old confirmation failed: %v", err)
	}
	if grant.Status != impl.ChangeCommitted || !grant.OldConfirmed || !grant.NewConfirmed {
		t.Fatalf("grant after both sides = %+v, want committed", grant)
	}
}

func TestBothConfirmationsCommitOnce(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode); err != nil {
		t.Fatalf("old confirmation failed: %v", err)
	}
	grant, err := confirmSide(t, c, issued, impl.SideNew, "next@example.com", issued.NewCode)
	if err != nil {
		t.Fatalf("new confirmation failed: %v", err)
	}
	if grant.Status != impl.ChangeCommitted || !grant.CommittedAt.Equal(changeNow) {
		t.Fatalf("committed grant = %+v, want committed at %v", grant, changeNow)
	}
	if want := changeNow.Add(30 * time.Minute); !grant.AliasUntil.Equal(want) {
		t.Fatalf("alias until = %v, want %v", grant.AliasUntil, want)
	}
	if current, _ := c.CurrentEmail("alice"); current != "next@example.com" {
		t.Fatalf("CurrentEmail after commit = %q, want next@example.com", current)
	}
	alias, ok := c.AliasState("alice@example.com")
	if !ok || alias.AccountID != "alice" {
		t.Fatalf("AliasState = %+v, %v; want retired alias for alice", alias, ok)
	}
	if got := c.PendingForAccount("alice"); got != 0 {
		t.Fatalf("pending after commit = %d, want 0", got)
	}
	if got := c.Stats().Commits; got != 1 {
		t.Fatalf("commit count = %d, want 1", got)
	}
}

func TestConfirmRejectsMismatchedProof(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	if _, err := confirmSide(t, c, issued, impl.SideOld, "next@example.com", issued.OldCode); !errors.Is(err, impl.ErrProofMismatch) {
		t.Fatalf("wrong side address error = %v, want ErrProofMismatch", err)
	}
	badSide := impl.ChangeProof{GrantID: issued.Grant.ID, Side: "middle", Email: "alice@example.com", Code: issued.OldCode}
	if _, err := c.Confirm(badSide); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown side error = %v, want ErrInvalidRequest", err)
	}
	blankCode := impl.ChangeProof{GrantID: issued.Grant.ID, Side: impl.SideOld, Email: "alice@example.com", Code: "   "}
	if _, err := c.Confirm(blankCode); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank code error = %v, want ErrInvalidRequest", err)
	}
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode); err != nil {
		t.Fatalf("valid old confirmation after rejects failed: %v", err)
	}
}

func TestBadProofAttemptsLockTheGrant(t *testing.T) {
	c := impl.NewEmailChangeCeremony(impl.ChangeConfig{
		ConfirmWindow:    10 * time.Minute,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 2,
	})
	c.SetNow(changeNow)
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", "wrong-code"); !errors.Is(err, impl.ErrProofMismatch) {
		t.Fatalf("first bad proof error = %v, want ErrProofMismatch", err)
	}
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", "wrong-code"); !errors.Is(err, impl.ErrGrantLocked) {
		t.Fatalf("second bad proof error = %v, want ErrGrantLocked", err)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != impl.ChangeLocked || grant.Attempts != 2 {
		t.Fatalf("locked grant = %+v, %v; want locked with 2 attempts", grant, ok)
	}
	if got := c.Stats().Locked; got != 1 {
		t.Fatalf("locked count = %d, want 1", got)
	}
}

func TestConfirmAfterWindowExpires(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	c.SetNow(changeNow.Add(10 * time.Minute))
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired confirmation error = %v, want ErrGrantExpired", err)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != impl.ChangeExpired {
		t.Fatalf("grant after window = %+v, %v; want expired", grant, ok)
	}
	if got := c.Stats().Expired; got != 1 {
		t.Fatalf("expired count = %d, want 1", got)
	}
}

func TestSweepExpiredReleasesReservation(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	mustRegisterEmail(t, c, "bob", "bob@example.com")
	mustRequestChange(t, c, "alice", "alice@example.com", "shared@example.com")
	c.SetNow(changeNow.Add(11 * time.Minute))
	if got := c.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	issued := mustRequestChange(t, c, "bob", "bob@example.com", "shared@example.com")
	if issued.Grant.Status != impl.ChangePending {
		t.Fatalf("new request after sweep = %+v, want pending", issued.Grant)
	}
}

func TestCancelReleasesReservation(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	mustRegisterEmail(t, c, "bob", "bob@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "shared@example.com")
	if err := c.Cancel(issued.Grant.ID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != impl.ChangeCancelled {
		t.Fatalf("cancelled grant = %+v, %v; want cancelled", grant, ok)
	}
	if err := c.Cancel(issued.Grant.ID); !errors.Is(err, impl.ErrGrantClosed) {
		t.Fatalf("second Cancel error = %v, want ErrGrantClosed", err)
	}
	mustRequestChange(t, c, "bob", "bob@example.com", "shared@example.com")
}

func TestConcurrentConfirmCommitsOnce(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	if _, err := confirmSide(t, c, issued, impl.SideOld, "alice@example.com", issued.OldCode); err != nil {
		t.Fatalf("old confirmation failed: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	closed := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := confirmSide(t, c, issued, impl.SideNew, "next@example.com", issued.NewCode)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, impl.ErrGrantClosed):
				closed++
			default:
				t.Errorf("concurrent confirmation error = %v, want nil or ErrGrantClosed", err)
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful confirmations = %d, want exactly 1", successes)
	}
	if closed != workers-1 {
		t.Fatalf("closed confirmations = %d, want %d", closed, workers-1)
	}
	if got := c.Stats().Commits; got != 1 {
		t.Fatalf("commit count = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsPendingAndCommitted(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	mustRegisterEmail(t, c, "bob", "bob@example.com")
	aliceIssued := mustRequestChange(t, c, "alice", "alice@example.com", "alice.next@example.com")
	if _, err := confirmSide(t, c, aliceIssued, impl.SideOld, "alice@example.com", aliceIssued.OldCode); err != nil {
		t.Fatalf("alice old confirmation failed: %v", err)
	}
	bobIssued := mustRequestChange(t, c, "bob", "bob@example.com", "bob.next@example.com")
	if _, err := confirmSide(t, c, bobIssued, impl.SideOld, "bob@example.com", bobIssued.OldCode); err != nil {
		t.Fatalf("bob old confirmation failed: %v", err)
	}
	if _, err := confirmSide(t, c, bobIssued, impl.SideNew, "bob.next@example.com", bobIssued.NewCode); err != nil {
		t.Fatalf("bob new confirmation failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEmailCeremony()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	aliceGrant, ok := restored.Lookup(aliceIssued.Grant.ID)
	if !ok || aliceGrant.Status != impl.ChangePending || !aliceGrant.OldConfirmed {
		t.Fatalf("restored alice grant = %+v, %v; want pending with old confirmed", aliceGrant, ok)
	}
	if current, _ := restored.CurrentEmail("bob"); current != "bob.next@example.com" {
		t.Fatalf("restored bob email = %q, want bob.next@example.com", current)
	}
	if alias, ok := restored.AliasState("bob@example.com"); !ok || alias.AccountID != "bob" {
		t.Fatalf("restored alias = %+v, %v; want bob alias", alias, ok)
	}
	if _, err := confirmSide(t, restored, aliceIssued, impl.SideNew, "alice.next@example.com", aliceIssued.NewCode); err != nil {
		t.Fatalf("restored new confirmation failed: %v", err)
	}
	if current, _ := restored.CurrentEmail("alice"); current != "alice.next@example.com" {
		t.Fatalf("restored alice email = %q, want alice.next@example.com", current)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := newEmailCeremony()
	mustRegisterEmail(t, c, "alice", "alice@example.com")
	issued := mustRequestChange(t, c, "alice", "alice@example.com", "next@example.com")
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if current, _ := c.CurrentEmail("alice"); current != "alice@example.com" {
		t.Fatalf("CurrentEmail after bad restore = %q, want old address", current)
	}
	if grant, ok := c.Lookup(issued.Grant.ID); !ok || grant.Status != impl.ChangePending {
		t.Fatalf("grant after bad restore = %+v, %v; want pending kept", grant, ok)
	}
}
