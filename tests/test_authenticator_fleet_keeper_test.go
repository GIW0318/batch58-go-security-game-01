package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-21"
)

var fleetClock = time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)

const (
	fleetAccount = "account-1"
	authOld      = "auth-old"
	authNew      = "auth-new"
	authKind     = "security-key"
	backupKind   = "backup-key"
)

func newFleet(t *testing.T) *impl.AuthenticatorFleetKeeper {
	t.Helper()
	return newFleetWith(t, impl.FleetConfig{MaxActivePerAccount: 4, PermitTTL: 10 * time.Minute})
}

func newFleetWith(t *testing.T, cfg impl.FleetConfig) *impl.AuthenticatorFleetKeeper {
	t.Helper()
	keeper, err := impl.NewAuthenticatorFleetKeeper(cfg)
	if err != nil {
		t.Fatalf("NewAuthenticatorFleetKeeper(%+v) failed: %v", cfg, err)
	}
	if keeper == nil {
		t.Fatal("NewAuthenticatorFleetKeeper returned nil keeper")
	}
	keeper.SetNow(fleetClock)
	return keeper
}

func mustEnroll(t *testing.T, keeper *impl.AuthenticatorFleetKeeper, accountID, authenticatorID, kind, requestID string) impl.AuthenticatorRecord {
	t.Helper()
	record, err := keeper.EnrollAuthenticator(accountID, authenticatorID, kind, requestID)
	if err != nil {
		t.Fatalf("EnrollAuthenticator(%q, %q) failed: %v", accountID, authenticatorID, err)
	}
	return record
}

func mustBeginReplacement(t *testing.T, keeper *impl.AuthenticatorFleetKeeper, accountID, oldID, newID, newKind, requestID string) impl.ReplacementPermit {
	t.Helper()
	permit, err := keeper.BeginReplacement(accountID, oldID, newID, newKind, requestID)
	if err != nil {
		t.Fatalf("BeginReplacement(%q, %q) failed: %v", oldID, newID, err)
	}
	return permit
}

func TestConfigValidation(t *testing.T) {
	keeper := newFleet(t)
	cfg := keeper.Config()
	if cfg.MaxActivePerAccount != 4 || cfg.PermitTTL != 10*time.Minute {
		t.Fatalf("config = %+v, want 4 and 10m", cfg)
	}
	invalid := []impl.FleetConfig{
		{MaxActivePerAccount: 0, PermitTTL: time.Minute},
		{MaxActivePerAccount: 4, PermitTTL: 0},
		{MaxActivePerAccount: 4, PermitTTL: -time.Second},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewAuthenticatorFleetKeeper(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("invalid config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestEnrollValidatesFieldsAndLimit(t *testing.T) {
	keeper := newFleetWith(t, impl.FleetConfig{MaxActivePerAccount: 2, PermitTTL: time.Minute})
	invalid := [][4]string{
		{"", "auth-a", authKind, "req-1"},
		{fleetAccount, "", authKind, "req-2"},
		{fleetAccount, "auth-a", "", "req-3"},
		{fleetAccount, "auth-a", authKind, ""},
	}
	for i, args := range invalid {
		if _, err := keeper.EnrollAuthenticator(args[0], args[1], args[2], args[3]); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid enroll %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	first := mustEnroll(t, keeper, fleetAccount, "auth-a", authKind, "req-a")
	if first.State != impl.AuthenticatorActive || first.AuthenticatorID != "auth-a" || first.Kind != authKind {
		t.Fatalf("first record = %+v, want active auth-a of %q", first, authKind)
	}
	mustEnroll(t, keeper, fleetAccount, "auth-b", authKind, "req-b")
	if _, err := keeper.EnrollAuthenticator(fleetAccount, "auth-c", authKind, "req-c"); !errors.Is(err, impl.ErrFleetLimit) {
		t.Fatalf("over limit error = %v, want ErrFleetLimit", err)
	}
	if _, err := keeper.EnrollAuthenticator(fleetAccount, "auth-a", authKind, "req-dup"); !errors.Is(err, impl.ErrAuthenticatorExists) {
		t.Fatalf("duplicate error = %v, want ErrAuthenticatorExists", err)
	}
	if got := keeper.FleetStats().Active; got != 2 {
		t.Fatalf("active count = %d, want 2", got)
	}
}

func TestEnrollIdempotentByRequestID(t *testing.T) {
	keeper := newFleet(t)
	first := mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-enroll")
	replayed, err := keeper.EnrollAuthenticator(fleetAccount, authOld, authKind, "req-enroll")
	if err != nil {
		t.Fatalf("replayed enroll failed: %v", err)
	}
	if replayed != first {
		t.Fatalf("replayed record = %+v, want %+v", replayed, first)
	}
	if got := len(keeper.Fleet(fleetAccount)); got != 1 {
		t.Fatalf("fleet length after replay = %d, want 1", got)
	}
	if _, err := keeper.EnrollAuthenticator(fleetAccount, "auth-other", authKind, "req-enroll"); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("request reuse error = %v, want ErrRequestConflict", err)
	}
}

func TestBeginReplacementMovesOldToRetiring(t *testing.T) {
	keeper := newFleet(t)
	oldRecord := mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")
	if permit.State != impl.PermitPending || permit.PermitID == "" || permit.ActivationCode == "" {
		t.Fatalf("permit = %+v, want pending with identifiers", permit)
	}
	if permit.AccountID != fleetAccount || permit.OldAuthenticatorID != authOld || permit.NewAuthenticatorID != authNew || permit.NewKind != backupKind {
		t.Fatalf("permit binding = %+v, want account/old/new/kind bound", permit)
	}
	if !permit.ExpiresAt.Equal(fleetClock.Add(10 * time.Minute)) {
		t.Fatalf("permit expiry = %v, want %v", permit.ExpiresAt, fleetClock.Add(10*time.Minute))
	}
	oldInfo, ok := keeper.AuthenticatorInfo(fleetAccount, authOld)
	if !ok || oldInfo.State != impl.AuthenticatorRetiring {
		t.Fatalf("old record = %+v/%v, want retiring", oldInfo, ok)
	}
	if oldInfo.Generation <= oldRecord.Generation {
		t.Fatalf("retiring generation = %d, want above %d", oldInfo.Generation, oldRecord.Generation)
	}
	if _, ok := keeper.AuthenticatorInfo(fleetAccount, authNew); ok {
		t.Fatal("new authenticator became visible before confirmation")
	}
	permitInfo, ok := keeper.PermitInfo(permit.PermitID)
	if !ok || permitInfo != permit {
		t.Fatalf("PermitInfo = %+v/%v, want the issued permit", permitInfo, ok)
	}
}

func TestBeginReplacementRejectsInvalid(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	if _, err := keeper.BeginReplacement(fleetAccount, "missing", authNew, backupKind, "req-missing"); !errors.Is(err, impl.ErrAuthenticatorNotFound) {
		t.Fatalf("unknown old error = %v, want ErrAuthenticatorNotFound", err)
	}
	if _, err := keeper.BeginReplacement(fleetAccount, authOld, authOld, backupKind, "req-self"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self replacement error = %v, want ErrInvalidRequest", err)
	}
	if _, err := keeper.BeginReplacement(fleetAccount, authOld, authNew, " ", "req-kind"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank new kind error = %v, want ErrInvalidRequest", err)
	}
	mustEnroll(t, keeper, fleetAccount, "auth-other", authKind, "req-other")
	if _, err := keeper.BeginReplacement(fleetAccount, authOld, "auth-other", backupKind, "req-taken"); !errors.Is(err, impl.ErrAuthenticatorExists) {
		t.Fatalf("enrolled new id error = %v, want ErrAuthenticatorExists", err)
	}
	mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-first")
	if _, err := keeper.BeginReplacement(fleetAccount, authOld, "auth-third", backupKind, "req-second"); !errors.Is(err, impl.ErrReplacementPending) {
		t.Fatalf("second pending replacement error = %v, want ErrReplacementPending", err)
	}
}

func TestConfirmReplacementCommitsAtomically(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")
	record, err := keeper.ConfirmReplacement(permit.PermitID, authNew, permit.ActivationCode, "req-confirm")
	if err != nil {
		t.Fatalf("ConfirmReplacement failed: %v", err)
	}
	if record.AuthenticatorID != authNew || record.State != impl.AuthenticatorActive || record.Kind != backupKind {
		t.Fatalf("new record = %+v, want active %q of %q", record, authNew, backupKind)
	}
	if record.Generation <= permit.Generation {
		t.Fatalf("confirmed generation = %d, want above permit %d", record.Generation, permit.Generation)
	}
	if !record.EnrolledAt.Equal(fleetClock) {
		t.Fatalf("enrolled at = %v, want %v", record.EnrolledAt, fleetClock)
	}
	oldInfo, ok := keeper.AuthenticatorInfo(fleetAccount, authOld)
	if !ok || oldInfo.State != impl.AuthenticatorRetired || !oldInfo.RetiredAt.Equal(fleetClock) {
		t.Fatalf("old record = %+v/%v, want retired at %v", oldInfo, ok, fleetClock)
	}
	permitInfo, ok := keeper.PermitInfo(permit.PermitID)
	if !ok || permitInfo.State != impl.PermitConfirmed || !permitInfo.ClosedAt.Equal(fleetClock) {
		t.Fatalf("permit = %+v/%v, want confirmed and closed", permitInfo, ok)
	}
	stats := keeper.FleetStats()
	if stats.Active != 1 || stats.Retiring != 0 || stats.Retired != 1 || stats.PendingPermits != 0 {
		t.Fatalf("stats = %+v, want one active and one retired", stats)
	}
}

func TestConfirmRejectsWrongBindingWithoutConsuming(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	mustEnroll(t, keeper, fleetAccount, "auth-other", authKind, "req-other")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")
	if _, err := keeper.ConfirmReplacement(permit.PermitID, "auth-other", permit.ActivationCode, "req-wrong-id"); !errors.Is(err, impl.ErrPermitMismatch) {
		t.Fatalf("wrong authenticator error = %v, want ErrPermitMismatch", err)
	}
	if _, err := keeper.ConfirmReplacement(permit.PermitID, authNew, "wrong-code", "req-wrong-code"); !errors.Is(err, impl.ErrActivationRejected) {
		t.Fatalf("wrong code error = %v, want ErrActivationRejected", err)
	}
	permitInfo, ok := keeper.PermitInfo(permit.PermitID)
	if !ok || permitInfo.State != impl.PermitPending {
		t.Fatalf("permit after rejections = %+v/%v, want pending", permitInfo, ok)
	}
	oldInfo, ok := keeper.AuthenticatorInfo(fleetAccount, authOld)
	if !ok || oldInfo.State != impl.AuthenticatorRetiring {
		t.Fatalf("old record after rejections = %+v/%v, want retiring", oldInfo, ok)
	}
	if _, ok := keeper.AuthenticatorInfo(fleetAccount, authNew); ok {
		t.Fatal("new authenticator appeared after rejected confirmations")
	}
	if _, err := keeper.ConfirmReplacement(permit.PermitID, authNew, permit.ActivationCode, "req-correct"); err != nil {
		t.Fatalf("correct confirmation failed: %v", err)
	}
}

func TestConfirmConcurrentSingleWinner(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")

	const workers = 24
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			_, err := keeper.ConfirmReplacement(permit.PermitID, authNew, permit.ActivationCode, fmt.Sprintf("req-race-%d", index))
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrPermitClosed):
		default:
			t.Fatalf("concurrent confirm error = %v, want nil or ErrPermitClosed", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted confirmations = %d, want exactly 1", accepted)
	}
	stats := keeper.FleetStats()
	if stats.Active != 1 || stats.Retired != 1 || stats.PendingPermits != 0 {
		t.Fatalf("stats after race = %+v, want one active, one retired, no pending permit", stats)
	}
}

func TestCancelReplacementRollsBack(t *testing.T) {
	keeper := newFleet(t)
	oldRecord := mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")
	canceled, err := keeper.CancelReplacement(permit.PermitID, "req-cancel")
	if err != nil {
		t.Fatalf("CancelReplacement failed: %v", err)
	}
	if canceled.State != impl.PermitCanceled || !canceled.ClosedAt.Equal(fleetClock) {
		t.Fatalf("canceled permit = %+v, want canceled and closed", canceled)
	}
	oldInfo, ok := keeper.AuthenticatorInfo(fleetAccount, authOld)
	if !ok || oldInfo.State != impl.AuthenticatorActive {
		t.Fatalf("old record after cancel = %+v/%v, want active", oldInfo, ok)
	}
	if oldInfo.Generation <= permit.Generation {
		t.Fatalf("restored generation = %d, want above permitted %d", oldInfo.Generation, oldRecord.Generation)
	}
	if _, ok := keeper.AuthenticatorInfo(fleetAccount, authNew); ok {
		t.Fatal("new authenticator appeared after cancel")
	}
	if _, err := keeper.CancelReplacement(permit.PermitID, "req-cancel-again"); !errors.Is(err, impl.ErrPermitClosed) {
		t.Fatalf("second cancel error = %v, want ErrPermitClosed", err)
	}
	if _, err := keeper.CancelReplacement("missing", "req-missing-cancel"); !errors.Is(err, impl.ErrPermitNotFound) {
		t.Fatalf("unknown permit error = %v, want ErrPermitNotFound", err)
	}
	if _, err := keeper.BeginReplacement(fleetAccount, authOld, "auth-second", backupKind, "req-begin-again"); err != nil {
		t.Fatalf("replacement after cancel failed: %v", err)
	}
}

func TestRemoveRespectsLastAuthenticator(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, "auth-a", authKind, "req-a")
	mustEnroll(t, keeper, fleetAccount, "auth-b", authKind, "req-b")
	if err := keeper.RemoveAuthenticator(fleetAccount, "auth-a", "req-remove-a"); err != nil {
		t.Fatalf("RemoveAuthenticator(auth-a) failed: %v", err)
	}
	info, ok := keeper.AuthenticatorInfo(fleetAccount, "auth-a")
	if !ok || info.State != impl.AuthenticatorRetired || !info.RetiredAt.Equal(fleetClock) {
		t.Fatalf("removed record = %+v/%v, want retired", info, ok)
	}
	if err := keeper.RemoveAuthenticator(fleetAccount, "auth-b", "req-remove-b"); !errors.Is(err, impl.ErrLastAuthenticator) {
		t.Fatalf("last removal error = %v, want ErrLastAuthenticator", err)
	}
	info, ok = keeper.AuthenticatorInfo(fleetAccount, "auth-b")
	if !ok || info.State != impl.AuthenticatorActive {
		t.Fatalf("last record = %+v/%v, want active", info, ok)
	}
	if err := keeper.RemoveAuthenticator(fleetAccount, "auth-a", "req-remove-retired"); !errors.Is(err, impl.ErrAuthenticatorNotActive) {
		t.Fatalf("retired removal error = %v, want ErrAuthenticatorNotActive", err)
	}
	if err := keeper.RemoveAuthenticator(fleetAccount, "missing", "req-remove-missing"); !errors.Is(err, impl.ErrAuthenticatorNotFound) {
		t.Fatalf("unknown removal error = %v, want ErrAuthenticatorNotFound", err)
	}
}

func TestConcurrentRemoveSingleWinner(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, "auth-a", authKind, "req-a")
	mustEnroll(t, keeper, fleetAccount, "auth-b", authKind, "req-b")

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, id := range []string{"auth-a", "auth-b"} {
		wg.Add(1)
		go func(authenticatorID string) {
			defer wg.Done()
			<-start
			errs <- keeper.RemoveAuthenticator(fleetAccount, authenticatorID, "req-remove-"+authenticatorID)
		}(id)
	}
	close(start)
	wg.Wait()
	close(errs)

	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrLastAuthenticator):
			rejected++
		default:
			t.Fatalf("concurrent removal error = %v, want nil or ErrLastAuthenticator", err)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatalf("removal outcome = accepted %d rejected %d, want 1/1", accepted, rejected)
	}
	stats := keeper.FleetStats()
	if stats.Active != 1 || stats.Retired != 1 {
		t.Fatalf("stats after concurrent removal = %+v, want one active and one retired", stats)
	}
}

func TestRemoveRejectsRetiringAndRetiredOld(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	mustEnroll(t, keeper, fleetAccount, "auth-other", authKind, "req-other")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")
	if err := keeper.RemoveAuthenticator(fleetAccount, authOld, "req-remove-retiring"); !errors.Is(err, impl.ErrReplacementPending) {
		t.Fatalf("remove retiring error = %v, want ErrReplacementPending", err)
	}
	if _, err := keeper.CancelReplacement(permit.PermitID, "req-cancel"); err != nil {
		t.Fatalf("CancelReplacement failed: %v", err)
	}
	if err := keeper.RemoveAuthenticator(fleetAccount, authOld, "req-remove-old"); err != nil {
		t.Fatalf("remove restored authenticator failed: %v", err)
	}
	if _, err := keeper.BeginReplacement(fleetAccount, authOld, "auth-next", backupKind, "req-begin-retired"); !errors.Is(err, impl.ErrAuthenticatorNotActive) {
		t.Fatalf("replace retired error = %v, want ErrAuthenticatorNotActive", err)
	}
}

func TestFleetOrderAndCopies(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, "auth-b", authKind, "req-b")
	mustEnroll(t, keeper, fleetAccount, "auth-a", authKind, "req-a")
	fleet := keeper.Fleet(fleetAccount)
	if len(fleet) != 2 || fleet[0].AuthenticatorID != "auth-a" || fleet[1].AuthenticatorID != "auth-b" {
		t.Fatalf("fleet order = %+v, want auth-a then auth-b", fleet)
	}
	fleet[0].Kind = "tampered"
	info, ok := keeper.AuthenticatorInfo(fleetAccount, "auth-a")
	if !ok || info.Kind != authKind {
		t.Fatalf("info after copy mutation = %+v/%v, want kind %q", info, ok, authKind)
	}
	if _, ok := keeper.AuthenticatorInfo(fleetAccount, "missing"); ok {
		t.Fatal("unknown authenticator reported present")
	}
	if _, ok := keeper.PermitInfo("missing"); ok {
		t.Fatal("unknown permit reported present")
	}
	if got := keeper.Fleet("missing"); len(got) != 0 {
		t.Fatalf("unknown account fleet = %+v, want empty", got)
	}
}

func TestFleetStatsTransitions(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, "auth-a", authKind, "req-a")
	mustEnroll(t, keeper, fleetAccount, "auth-b", authKind, "req-b")
	permit := mustBeginReplacement(t, keeper, fleetAccount, "auth-a", "auth-c", backupKind, "req-begin")
	stats := keeper.FleetStats()
	if stats.Accounts != 1 || stats.Active != 1 || stats.Retiring != 1 || stats.Retired != 0 || stats.PendingPermits != 1 {
		t.Fatalf("stats while pending = %+v, want 1/1/1/0/1", stats)
	}
	if _, err := keeper.ConfirmReplacement(permit.PermitID, "auth-c", permit.ActivationCode, "req-confirm"); err != nil {
		t.Fatalf("ConfirmReplacement failed: %v", err)
	}
	stats = keeper.FleetStats()
	if stats.Accounts != 1 || stats.Active != 2 || stats.Retiring != 0 || stats.Retired != 1 || stats.PendingPermits != 0 {
		t.Fatalf("stats after confirm = %+v, want 1/2/0/1/0", stats)
	}
	mustEnroll(t, keeper, "account-2", "auth-d", authKind, "req-d")
	stats = keeper.FleetStats()
	if stats.Accounts != 2 || stats.Active != 3 || stats.Retired != 1 {
		t.Fatalf("stats after second account = %+v, want 2 accounts and 3 active", stats)
	}
}

func TestSnapshotRestoreKeepsPermitsAndTombstones(t *testing.T) {
	keeper := newFleet(t)
	mustEnroll(t, keeper, fleetAccount, authOld, authKind, "req-old")
	mustEnroll(t, keeper, fleetAccount, "auth-other", authKind, "req-other")
	permit := mustBeginReplacement(t, keeper, fleetAccount, authOld, authNew, backupKind, "req-begin")

	data, err := keeper.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFleet(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != keeper.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), keeper.Config())
	}
	if got := len(restored.Fleet(fleetAccount)); got != 2 {
		t.Fatalf("restored fleet length = %d, want 2", got)
	}
	oldInfo, ok := restored.AuthenticatorInfo(fleetAccount, authOld)
	if !ok || oldInfo.State != impl.AuthenticatorRetiring {
		t.Fatalf("restored old record = %+v/%v, want retiring", oldInfo, ok)
	}
	permitInfo, ok := restored.PermitInfo(permit.PermitID)
	if !ok || permitInfo.State != impl.PermitPending || !permitInfo.ExpiresAt.Equal(permit.ExpiresAt) {
		t.Fatalf("restored permit = %+v/%v, want pending with original expiry", permitInfo, ok)
	}
	if _, ok := restored.AuthenticatorInfo(fleetAccount, authNew); ok {
		t.Fatal("restored keeper exposed the new authenticator before confirmation")
	}
	record, err := restored.ConfirmReplacement(permit.PermitID, authNew, permit.ActivationCode, "req-restored-confirm")
	if err != nil {
		t.Fatalf("confirmation on restored keeper failed: %v", err)
	}
	if record.State != impl.AuthenticatorActive || record.AuthenticatorID != authNew {
		t.Fatalf("restored confirmation record = %+v, want active %q", record, authNew)
	}
	oldInfo, ok = restored.AuthenticatorInfo(fleetAccount, authOld)
	if !ok || oldInfo.State != impl.AuthenticatorRetired {
		t.Fatalf("restored old record after confirm = %+v/%v, want retired", oldInfo, ok)
	}
	before := restored.FleetStats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := restored.FleetStats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	info, ok := restored.AuthenticatorInfo(fleetAccount, authNew)
	if !ok || info.State != impl.AuthenticatorActive {
		t.Fatalf("new record after bad restore = %+v/%v, want active", info, ok)
	}
}
