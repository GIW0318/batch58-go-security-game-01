package task_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	task "gsb/batch58-go-safety-auth-13"
)

var behaviorNow = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

func newBehaviorCeremony(t *testing.T) *task.EmailChangeCeremony {
	t.Helper()
	c := task.NewEmailChangeCeremony(task.ChangeConfig{
		ConfirmWindow:    10 * time.Minute,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 3,
	})
	c.SetNow(behaviorNow)
	return c
}

func mustRegisterBehavior(t *testing.T, c *task.EmailChangeCeremony, accountID, email string) {
	t.Helper()
	if err := c.RegisterAccount(accountID, email); err != nil {
		t.Fatalf("RegisterAccount(%q, %q) failed: %v", accountID, email, err)
	}
}

func mustRequestBehavior(t *testing.T, c *task.EmailChangeCeremony, accountID, oldEmail, newEmail string) task.ChangeIssued {
	t.Helper()
	issued, err := c.Request(task.ChangeRequestInput{
		AccountID: accountID,
		OldEmail:  oldEmail,
		NewEmail:  newEmail,
	})
	if err != nil {
		t.Fatalf("Request(%q, %q -> %q) failed: %v", accountID, oldEmail, newEmail, err)
	}
	return issued
}

func confirmBehavior(t *testing.T, c *task.EmailChangeCeremony, issued task.ChangeIssued, side, email, code string) (task.ChangeGrant, error) {
	t.Helper()
	return c.Confirm(task.ChangeProof{
		GrantID: issued.Grant.ID,
		Side:    side,
		Email:   email,
		Code:    code,
	})
}

func TestBehaviorNormalizationAndValidationBoundaries(t *testing.T) {
	c := newBehaviorCeremony(t)

	invalidEmails := []string{
		"",
		"   ",
		"not-an-email",
		"local@",
		"@example.com",
		"a@b@example.com",
	}
	for _, email := range invalidEmails {
		if err := c.RegisterAccount("invalid-account", email); !errors.Is(err, task.ErrInvalidRequest) {
			t.Fatalf("RegisterAccount with email %q error = %v, want ErrInvalidRequest", email, err)
		}
	}
	if err := c.RegisterAccount("  ", "ok@example.com"); !errors.Is(err, task.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}

	mustRegisterBehavior(t, c, "  Alice ", "  Alice@Example.COM  ")
	if got, ok := c.CurrentEmail("alice"); !ok || got != "alice@example.com" {
		t.Fatalf("CurrentEmail normalized = %q, %v; want alice@example.com", got, ok)
	}
	if err := c.RegisterAccount("Alice", "other@example.com"); !errors.Is(err, task.ErrInvalidRequest) {
		t.Fatalf("duplicate account error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterAccount("bob", "ALICE@example.com"); !errors.Is(err, task.ErrEmailInUse) {
		t.Fatalf("case-insensitive occupied email error = %v, want ErrEmailInUse", err)
	}

	mustRegisterBehavior(t, c, "short-domain", "a@b")
	if got, ok := c.CurrentEmail("short-domain"); !ok || got != "a@b" {
		t.Fatalf("single-label domain email = %q, %v; want a@b", got, ok)
	}
	if got := c.Config(); got.ConfirmWindow != 10*time.Minute || got.AliasCooldown != 30*time.Minute || got.MaxProofAttempts != 3 {
		t.Fatalf("Config = %+v; want configured limits", got)
	}
}

func TestBehaviorRejectedRequestCreatesNoRecord(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")

	cases := []struct {
		name  string
		input task.ChangeRequestInput
		want  error
	}{
		{
			name:  "unregistered account",
			input: task.ChangeRequestInput{AccountID: "ghost", OldEmail: "ghost@example.com", NewEmail: "new@example.com"},
			want:  task.ErrInvalidRequest,
		},
		{
			name:  "old address mismatch",
			input: task.ChangeRequestInput{AccountID: "alice", OldEmail: "wrong@example.com", NewEmail: "new@example.com"},
			want:  task.ErrInvalidRequest,
		},
		{
			name:  "malformed old address",
			input: task.ChangeRequestInput{AccountID: "alice", OldEmail: "bad", NewEmail: "new@example.com"},
			want:  task.ErrInvalidRequest,
		},
		{
			name:  "malformed new address",
			input: task.ChangeRequestInput{AccountID: "alice", OldEmail: "alice@example.com", NewEmail: "broken"},
			want:  task.ErrInvalidRequest,
		},
		{
			name:  "normalized unchanged address",
			input: task.ChangeRequestInput{AccountID: "alice", OldEmail: "alice@example.com", NewEmail: "ALICE@EXAMPLE.COM"},
			want:  task.ErrInvalidRequest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := c.Request(tc.input); !errors.Is(err, tc.want) {
				t.Fatalf("Request error = %v, want %v", err, tc.want)
			}
		})
	}

	if stats := c.Stats(); stats.Requests != 0 || stats.Pending != 0 {
		t.Fatalf("stats after rejected requests = %+v; want zero requests/pending", stats)
	}
	if got := c.PendingForAccount("alice"); got != 0 {
		t.Fatalf("PendingForAccount(alice) = %d, want 0", got)
	}

	issued, err := c.Request(task.ChangeRequestInput{
		AccountID: "  alice ",
		OldEmail:  "  ALICE@EXAMPLE.COM ",
		NewEmail:  "  Alice.New@Example.COM ",
	})
	if err != nil {
		t.Fatalf("normalized valid Request failed: %v", err)
	}
	if issued.Grant.OldEmail != "alice@example.com" || issued.Grant.NewEmail != "alice.new@example.com" {
		t.Fatalf("normalized grant addresses = %q -> %q", issued.Grant.OldEmail, issued.Grant.NewEmail)
	}
	if want := behaviorNow.Add(10 * time.Minute); !issued.Grant.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt = %v, want %v", issued.Grant.ExpiresAt, want)
	}
}

func TestBehaviorAliasCooldownBlocksAndThenReleases(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	mustRegisterBehavior(t, c, "bob", "bob@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "alice-next@example.com")

	if _, err := confirmBehavior(t, c, issued, task.SideOld, "alice@example.com", issued.OldCode); err != nil {
		t.Fatalf("old confirmation failed: %v", err)
	}
	if grant, err := confirmBehavior(t, c, issued, task.SideNew, "alice-next@example.com", issued.NewCode); err != nil || grant.Status != task.ChangeCommitted {
		t.Fatalf("new confirmation = %+v, %v; want committed", grant, err)
	}

	alias, ok := c.AliasState("  ALICE@EXAMPLE.COM ")
	if !ok {
		t.Fatal("AliasState after commit = missing, want active cooldown alias")
	}
	if alias.Email != "alice@example.com" || alias.AccountID != "alice" {
		t.Fatalf("AliasRecord = %+v; want alice@example.com owned by alice", alias)
	}
	if want := behaviorNow.Add(30 * time.Minute); !alias.Until.Equal(want) {
		t.Fatalf("AliasUntil = %v, want %v", alias.Until, want)
	}

	if err := c.RegisterAccount("carol", "alice@example.com"); !errors.Is(err, task.ErrEmailInUse) {
		t.Fatalf("registering cooling alias error = %v, want ErrEmailInUse", err)
	}
	if _, err := c.Request(task.ChangeRequestInput{
		AccountID: "bob", OldEmail: "bob@example.com", NewEmail: "alice@example.com",
	}); !errors.Is(err, task.ErrEmailInUse) {
		t.Fatalf("request to cooling alias error = %v, want ErrEmailInUse", err)
	}
	if _, err := c.Request(task.ChangeRequestInput{
		AccountID: "alice", OldEmail: "alice-next@example.com", NewEmail: "alice@example.com",
	}); !errors.Is(err, task.ErrEmailInUse) {
		t.Fatalf("same account request to its cooling alias error = %v, want ErrEmailInUse", err)
	}

	c.SetNow(behaviorNow.Add(29 * time.Minute))
	if _, ok := c.AliasState("alice@example.com"); !ok {
		t.Fatal("alias disappeared before cooldown deadline")
	}

	c.SetNow(behaviorNow.Add(30 * time.Minute))
	if _, ok := c.AliasState("alice@example.com"); ok {
		t.Fatal("alias still reported at cooldown deadline")
	}
	mustRegisterBehavior(t, c, "carol", "alice@example.com")
	if got, ok := c.CurrentEmail("carol"); !ok || got != "alice@example.com" {
		t.Fatalf("carol current email = %q, %v; want reused alice@example.com", got, ok)
	}
	if got := c.Stats().Commits; got != 1 {
		t.Fatalf("Commits = %d, want exactly 1", got)
	}
}

func TestBehaviorSameSideReplayIsIdempotent(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "next@example.com")
	oldProof := task.ChangeProof{
		GrantID: issued.Grant.ID, Side: task.SideOld,
		Email: "alice@example.com", Code: issued.OldCode,
	}

	first, err := c.Confirm(oldProof)
	if err != nil || !first.OldConfirmed || first.NewConfirmed || first.Attempts != 0 {
		t.Fatalf("first old confirm = %+v, %v; want pending with old confirmed", first, err)
	}
	for range 3 {
		replayed, err := c.Confirm(oldProof)
		if err != nil {
			t.Fatalf("idempotent old replay failed: %v", err)
		}
		if !replayed.OldConfirmed || replayed.NewConfirmed || replayed.Attempts != 0 || replayed.Status != task.ChangePending {
			t.Fatalf("replayed grant = %+v; want unchanged pending old confirmation", replayed)
		}
	}

	committed, err := confirmBehavior(t, c, issued, task.SideNew, "next@example.com", issued.NewCode)
	if err != nil || committed.Status != task.ChangeCommitted {
		t.Fatalf("new confirmation = %+v, %v; want committed", committed, err)
	}
	for _, proof := range []task.ChangeProof{oldProof, task.ChangeProof{
		GrantID: issued.Grant.ID, Side: task.SideNew,
		Email: "next@example.com", Code: issued.NewCode,
	}} {
		if _, err := c.Confirm(proof); !errors.Is(err, task.ErrGrantClosed) {
			t.Fatalf("post-commit replay error = %v, want ErrGrantClosed", err)
		}
	}
	if got := c.Stats().Commits; got != 1 {
		t.Fatalf("Commits after replays = %d, want 1", got)
	}
}

func TestBehaviorProofValidationAndFailureAttempts(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "next@example.com")

	if _, err := c.Confirm(task.ChangeProof{
		GrantID: issued.Grant.ID, Side: "middle", Email: "alice@example.com", Code: issued.OldCode,
	}); !errors.Is(err, task.ErrInvalidRequest) {
		t.Fatalf("unknown side error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Confirm(task.ChangeProof{
		GrantID: issued.Grant.ID, Side: task.SideOld, Email: "alice@example.com", Code: "   ",
	}); !errors.Is(err, task.ErrInvalidRequest) {
		t.Fatalf("blank code error = %v, want ErrInvalidRequest", err)
	}
	if _, err := confirmBehavior(t, c, issued, task.SideOld, "next@example.com", issued.OldCode); !errors.Is(err, task.ErrProofMismatch) {
		t.Fatalf("side email mismatch error = %v, want ErrProofMismatch", err)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Attempts != 1 {
		t.Fatalf("grant after mismatch = %+v, %v; want one attempt", grant, ok)
	}
	if grant, err := confirmBehavior(t, c, issued, task.SideOld, "alice@example.com", issued.OldCode); err != nil || !grant.OldConfirmed {
		t.Fatalf("valid old proof after mismatch = %+v, %v; want old confirmed", grant, err)
	}
}

func TestBehaviorLockKeepsAttemptsAndBlocksValidProofs(t *testing.T) {
	c := task.NewEmailChangeCeremony(task.ChangeConfig{
		ConfirmWindow:    10 * time.Minute,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 2,
	})
	c.SetNow(behaviorNow)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	mustRegisterBehavior(t, c, "bob", "bob@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "locked-target@example.com")

	if _, err := confirmBehavior(t, c, issued, task.SideOld, "alice@example.com", "wrong"); !errors.Is(err, task.ErrProofMismatch) {
		t.Fatalf("first bad proof = %v, want ErrProofMismatch", err)
	}
	if _, err := confirmBehavior(t, c, issued, task.SideOld, "alice@example.com", "wrong"); !errors.Is(err, task.ErrGrantLocked) {
		t.Fatalf("second bad proof = %v, want ErrGrantLocked", err)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != task.ChangeLocked || grant.Attempts != 2 {
		t.Fatalf("locked grant = %+v, %v; want locked with attempts 2", grant, ok)
	}
	if _, err := confirmBehavior(t, c, issued, task.SideOld, "alice@example.com", issued.OldCode); !errors.Is(err, task.ErrGrantLocked) {
		t.Fatalf("valid old proof on locked grant = %v, want ErrGrantLocked", err)
	}
	if _, err := confirmBehavior(t, c, issued, task.SideNew, "locked-target@example.com", issued.NewCode); !errors.Is(err, task.ErrGrantLocked) {
		t.Fatalf("valid new proof on locked grant = %v, want ErrGrantLocked", err)
	}
	grant, _ = c.Lookup(issued.Grant.ID)
	if grant.Attempts != 2 || grant.Status != task.ChangeLocked {
		t.Fatalf("locked grant changed after valid proofs: %+v", grant)
	}
	if stats := c.Stats(); stats.Locked != 1 || stats.Commits != 0 || stats.Pending != 0 {
		t.Fatalf("stats after lock = %+v; want locked=1 commits=0 pending=0", stats)
	}

	if got := c.PendingForAccount("alice"); got != 0 {
		t.Fatalf("PendingForAccount after lock = %d, want 0", got)
	}
	retry := mustRequestBehavior(t, c, "alice", "alice@example.com", "retry@example.com")
	if retry.Grant.Status != task.ChangePending || c.PendingForAccount("alice") != 1 {
		t.Fatalf("new request after lock = %+v; want one pending grant", retry.Grant)
	}
	if _, err := c.Request(task.ChangeRequestInput{
		AccountID: "bob", OldEmail: "bob@example.com", NewEmail: "locked-target@example.com",
	}); err != nil {
		t.Fatalf("locked target released after terminal lock; bob request failed: %v", err)
	}
}

func TestBehaviorSweepExpiredIsIdempotentAndReleasesReservation(t *testing.T) {
	c := task.NewEmailChangeCeremony(task.ChangeConfig{
		ConfirmWindow:    time.Minute,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 3,
	})
	c.SetNow(behaviorNow)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	mustRegisterBehavior(t, c, "bob", "bob@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "shared@example.com")

	c.SetNow(behaviorNow.Add(time.Minute))
	if got := c.SweepExpired(); got != 1 {
		t.Fatalf("first SweepExpired = %d, want 1", got)
	}
	if got := c.SweepExpired(); got != 0 {
		t.Fatalf("repeat SweepExpired = %d, want 0", got)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != task.ChangeExpired {
		t.Fatalf("swept grant = %+v, %v; want expired", grant, ok)
	}
	if stats := c.Stats(); stats.Expired != 1 {
		t.Fatalf("Expired stats = %d, want 1", stats.Expired)
	}
	if _, err := confirmBehavior(t, c, issued, task.SideOld, "alice@example.com", issued.OldCode); !errors.Is(err, task.ErrGrantExpired) {
		t.Fatalf("confirm after sweep error = %v, want ErrGrantExpired", err)
	}
	if err := c.Cancel(issued.Grant.ID); !errors.Is(err, task.ErrGrantClosed) {
		t.Fatalf("cancel expired grant error = %v, want ErrGrantClosed", err)
	}

	bobIssued := mustRequestBehavior(t, c, "bob", "bob@example.com", "shared@example.com")
	if bobIssued.Grant.Status != task.ChangePending {
		t.Fatalf("bob request after sweep = %+v; want pending", bobIssued.Grant)
	}
}

func TestBehaviorCancelReleasesForSameAccountRetry(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "shared@example.com")

	if err := c.Cancel(issued.Grant.ID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if err := c.Cancel(issued.Grant.ID); !errors.Is(err, task.ErrGrantClosed) {
		t.Fatalf("second Cancel error = %v, want ErrGrantClosed", err)
	}
	if _, err := c.Confirm(task.ChangeProof{GrantID: issued.Grant.ID, Side: task.SideOld}); !errors.Is(err, task.ErrGrantClosed) {
		t.Fatalf("Confirm cancelled grant error = %v, want ErrGrantClosed", err)
	}
	if stats := c.Stats(); stats.Cancelled != 1 {
		t.Fatalf("Cancelled stats = %d, want 1", stats.Cancelled)
	}

	retry := mustRequestBehavior(t, c, "alice", "alice@example.com", "shared@example.com")
	if retry.Grant.ID == issued.Grant.ID || c.PendingForAccount("alice") != 1 {
		t.Fatalf("retry after cancel = %+v; want a new pending grant", retry.Grant)
	}
}

func TestBehaviorConcurrentBothSidesCommitsOnce(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "next@example.com")

	const workers = 24
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, oldErr := c.Confirm(task.ChangeProof{
				GrantID: issued.Grant.ID, Side: task.SideOld,
				Email: "alice@example.com", Code: issued.OldCode,
			})
			errCh <- oldErr
			_, newErr := c.Confirm(task.ChangeProof{
				GrantID: issued.Grant.ID, Side: task.SideNew,
				Email: "next@example.com", Code: issued.NewCode,
			})
			errCh <- newErr
		}()
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil && !errors.Is(err, task.ErrGrantClosed) {
			t.Fatalf("concurrent valid proof returned unexpected error: %v", err)
		}
	}

	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != task.ChangeCommitted || !grant.OldConfirmed || !grant.NewConfirmed {
		t.Fatalf("final grant = %+v, %v; want committed with both sides", grant, ok)
	}
	if current, _ := c.CurrentEmail("alice"); current != "next@example.com" {
		t.Fatalf("CurrentEmail = %q, want next@example.com", current)
	}
	if alias, ok := c.AliasState("alice@example.com"); !ok || alias.AccountID != "alice" {
		t.Fatalf("alias = %+v, %v; want retired alice alias", alias, ok)
	}
	if got := c.Stats().Commits; got != 1 {
		t.Fatalf("Commits = %d, want exactly one atomic commit", got)
	}
}

func TestBehaviorSnapshotRoundTripPreservesProgressAndLocked(t *testing.T) {
	c := task.NewEmailChangeCeremony(task.ChangeConfig{
		ConfirmWindow:    time.Hour,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 2,
	})
	c.SetNow(behaviorNow)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	mustRegisterBehavior(t, c, "bob", "bob@example.com")
	mustRegisterBehavior(t, c, "carol", "carol@example.com")

	aliceIssued := mustRequestBehavior(t, c, "alice", "alice@example.com", "alice-next@example.com")
	if _, err := confirmBehavior(t, c, aliceIssued, task.SideOld, "alice@example.com", aliceIssued.OldCode); err != nil {
		t.Fatalf("alice old confirmation failed: %v", err)
	}
	if _, err := confirmBehavior(t, c, aliceIssued, task.SideNew, "alice-next@example.com", aliceIssued.NewCode); err != nil {
		t.Fatalf("alice new confirmation failed: %v", err)
	}

	bobIssued := mustRequestBehavior(t, c, "bob", "bob@example.com", "bob-next@example.com")
	if _, err := confirmBehavior(t, c, bobIssued, task.SideOld, "bob@example.com", bobIssued.OldCode); err != nil {
		t.Fatalf("bob old confirmation failed: %v", err)
	}
	if _, err := confirmBehavior(t, c, bobIssued, task.SideNew, "bob-next@example.com", "bad-code"); !errors.Is(err, task.ErrProofMismatch) {
		t.Fatalf("bob bad proof = %v, want ErrProofMismatch", err)
	}

	carolIssued := mustRequestBehavior(t, c, "carol", "carol@example.com", "carol-next@example.com")
	if _, err := confirmBehavior(t, c, carolIssued, task.SideOld, "carol@example.com", "bad"); !errors.Is(err, task.ErrProofMismatch) {
		t.Fatalf("carol first bad proof = %v, want ErrProofMismatch", err)
	}
	if _, err := confirmBehavior(t, c, carolIssued, task.SideOld, "carol@example.com", "bad"); !errors.Is(err, task.ErrGrantLocked) {
		t.Fatalf("carol lock proof = %v, want ErrGrantLocked", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := task.NewEmailChangeCeremony(task.ChangeConfig{
		ConfirmWindow:    time.Hour,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 2,
	})
	restored.SetNow(behaviorNow.Add(15 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	if current, _ := restored.CurrentEmail("alice"); current != "alice-next@example.com" {
		t.Fatalf("restored alice email = %q, want alice-next@example.com", current)
	}
	alias, ok := restored.AliasState("alice@example.com")
	if !ok || !alias.Until.Equal(behaviorNow.Add(30*time.Minute)) {
		t.Fatalf("restored alice alias = %+v, %v; want original cooldown deadline", alias, ok)
	}
	bobGrant, ok := restored.Lookup(bobIssued.Grant.ID)
	if !ok || bobGrant.Status != task.ChangePending || !bobGrant.OldConfirmed || bobGrant.NewConfirmed || bobGrant.Attempts != 1 {
		t.Fatalf("restored bob grant = %+v, %v; want old confirmed with one attempt", bobGrant, ok)
	}
	carolGrant, ok := restored.Lookup(carolIssued.Grant.ID)
	if !ok || carolGrant.Status != task.ChangeLocked || carolGrant.Attempts != 2 {
		t.Fatalf("restored carol grant = %+v, %v; want locked attempts 2", carolGrant, ok)
	}
	if _, err := restored.Confirm(task.ChangeProof{
		GrantID: carolIssued.Grant.ID, Side: task.SideNew,
		Email: "carol-next@example.com", Code: carolIssued.NewCode,
	}); !errors.Is(err, task.ErrGrantLocked) {
		t.Fatalf("restored locked grant proof error = %v, want ErrGrantLocked", err)
	}

	committedBob, err := confirmBehavior(t, restored, bobIssued, task.SideNew, "bob-next@example.com", bobIssued.NewCode)
	if err != nil {
		t.Fatalf("restored bob new confirmation failed: %v", err)
	}
	if !committedBob.CommittedAt.Equal(behaviorNow.Add(15*time.Minute)) ||
		!committedBob.AliasUntil.Equal(behaviorNow.Add(45*time.Minute)) {
		t.Fatalf("restored commit timing = %v until %v; want %v and %v",
			committedBob.CommittedAt, committedBob.AliasUntil, behaviorNow.Add(15*time.Minute), behaviorNow.Add(45*time.Minute))
	}
	if current, _ := restored.CurrentEmail("bob"); current != "bob-next@example.com" {
		t.Fatalf("restored bob current = %q, want bob-next@example.com", current)
	}
	if got := restored.Stats().Commits; got != 2 {
		t.Fatalf("restored Commits = %d, want 2 including snapshot history", got)
	}

	secondSnapshot, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	secondRestored := task.NewEmailChangeCeremony(task.ChangeConfig{
		ConfirmWindow:    time.Hour,
		AliasCooldown:    30 * time.Minute,
		MaxProofAttempts: 2,
	})
	secondRestored.SetNow(behaviorNow.Add(15 * time.Minute))
	if err := secondRestored.Restore(secondSnapshot); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	if current, _ := secondRestored.CurrentEmail("bob"); current != "bob-next@example.com" {
		t.Fatalf("second restored bob email = %q, want bob-next@example.com", current)
	}
	if _, ok := secondRestored.AliasState("bob@example.com"); !ok {
		t.Fatal("second restored bob alias missing")
	}
}

func TestBehaviorRestoreRejectsMalformedSnapshotAtomically(t *testing.T) {
	c := newBehaviorCeremony(t)
	mustRegisterBehavior(t, c, "alice", "alice@example.com")
	issued := mustRequestBehavior(t, c, "alice", "alice@example.com", "next@example.com")
	valid, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	malformed := [][]byte{
		nil,
		[]byte(""),
		[]byte("   "),
		[]byte("not-json"),
		[]byte(`{"version":2}`),
		[]byte(`{"version":1}`),
		valid[:len(valid)/2],
	}
	for _, data := range malformed {
		if err := c.Restore(data); !errors.Is(err, task.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if current, _ := c.CurrentEmail("alice"); current != "alice@example.com" {
		t.Fatalf("current email changed after malformed restores: %q", current)
	}
	grant, ok := c.Lookup(issued.Grant.ID)
	if !ok || grant.Status != task.ChangePending || grant.NewEmail != "next@example.com" {
		t.Fatalf("grant changed after malformed restores: %+v, %v", grant, ok)
	}
}
