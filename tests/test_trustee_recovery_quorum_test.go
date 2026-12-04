package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-auth-10"
)

func newQuorum() *impl.TrusteeRecoveryQuorum {
	return impl.NewTrusteeRecoveryQuorum(impl.Config{MaxTrustees: 4, MaxActiveCases: 4, WindowTicks: 5})
}

func configure(t *testing.T, q *impl.TrusteeRecoveryQuorum, subject string, trustees []string, threshold int) {
	t.Helper()
	if err := q.SetTrustees(subject, trustees, threshold); err != nil {
		t.Fatalf("set trustees %s: %v", subject, err)
	}
}

func openCase(t *testing.T, q *impl.TrusteeRecoveryQuorum, subject string) impl.CaseView {
	t.Helper()
	c, err := q.OpenCase(subject, "lost device")
	if err != nil {
		t.Fatalf("open case: %v", err)
	}
	return c
}

func closeCase(t *testing.T, q *impl.TrusteeRecoveryQuorum, caseID, trustee string) {
	t.Helper()
	if _, err := q.Approve(caseID, trustee); err != nil {
		t.Fatalf("approve %s: %v", trustee, err)
	}
}

func TestSetTrusteesStoresSortedSet(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t3", "t1", "t2"}, 2)
	view, ok := q.Trustees("alice")
	if !ok {
		t.Fatal("trustee set not found")
	}
	if !reflect.DeepEqual(view.Trustees, []string{"t1", "t2", "t3"}) {
		t.Fatalf("trustees = %v, want sorted t1,t2,t3", view.Trustees)
	}
	if view.Threshold != 2 || view.Generation != 1 {
		t.Fatalf("threshold/generation = %d/%d, want 2/1", view.Threshold, view.Generation)
	}
}

func TestSetTrusteesRejectsInvalidSets(t *testing.T) {
	q := newQuorum()
	if err := q.SetTrustees("", []string{"a", "b", "c"}, 2); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("empty subject err = %v, want ErrInvalidSubject", err)
	}
	if err := q.SetTrustees("u1", []string{"a", "b"}, 2); !errors.Is(err, impl.ErrInvalidTrustees) {
		t.Fatalf("two trustees err = %v, want ErrInvalidTrustees", err)
	}
	if err := q.SetTrustees("u1", []string{"a", "b", "c"}, 1); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("threshold one err = %v, want ErrThreshold", err)
	}
	if err := q.SetTrustees("u1", []string{"a", "b", "c", "d", "e"}, 2); !errors.Is(err, impl.ErrTrusteeLimit) {
		t.Fatalf("trustee limit err = %v, want ErrTrusteeLimit", err)
	}
	if err := q.SetTrustees("u1", []string{"a", "b", "c"}, 4); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("threshold above set err = %v, want ErrThreshold", err)
	}
}

func TestSetTrusteesAdvancesGeneration(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	view, ok := q.Trustees("alice")
	if !ok || view.Generation != 2 {
		t.Fatalf("generation = %d, want 2", view.Generation)
	}
}

func TestRevokeTrusteeRejectsUnreachableQuorum(t *testing.T) {
	q := newQuorum()
	configure(t, q, "carol", []string{"c1", "c2", "c3"}, 2)
	if _, err := q.RevokeTrustee("carol", "nobody"); !errors.Is(err, impl.ErrNotTrustee) {
		t.Fatalf("unknown trustee err = %v, want ErrNotTrustee", err)
	}
	if _, err := q.RevokeTrustee("carol", "c3"); err != nil {
		t.Fatalf("first revoke: %v", err)
	}
	if _, err := q.RevokeTrustee("carol", "c2"); !errors.Is(err, impl.ErrQuorumUnreachable) {
		t.Fatalf("unreachable err = %v, want ErrQuorumUnreachable", err)
	}
}

func TestOpenCaseRequiresTrustees(t *testing.T) {
	q := newQuorum()
	if _, err := q.OpenCase("nobody", "lost device"); !errors.Is(err, impl.ErrNoTrustees) {
		t.Fatalf("no trustees err = %v, want ErrNoTrustees", err)
	}
}

func TestOpenCaseEnforcesExpiryAndSingleActive(t *testing.T) {
	q := impl.NewTrusteeRecoveryQuorum(impl.Config{MaxTrustees: 4, MaxActiveCases: 1, WindowTicks: 7})
	configure(t, q, "u1", []string{"a", "b", "c"}, 2)
	configure(t, q, "u2", []string{"a", "b", "c"}, 2)
	c1 := openCase(t, q, "u1")
	if c1.ExpiresTick != 7 || c1.OpenedTick != 0 || c1.Status != impl.CaseOpen || c1.Threshold != 2 {
		t.Fatalf("unexpected case: %+v", c1)
	}
	if _, err := q.OpenCase("u1", "again"); !errors.Is(err, impl.ErrCaseActive) {
		t.Fatalf("duplicate case err = %v, want ErrCaseActive", err)
	}
	if _, err := q.OpenCase("u2", "other"); !errors.Is(err, impl.ErrCaseLimit) {
		t.Fatalf("case limit err = %v, want ErrCaseLimit", err)
	}
}

func TestOpenCaseRejectsInvalidInput(t *testing.T) {
	q := newQuorum()
	configure(t, q, "u1", []string{"a", "b", "c"}, 2)
	if _, err := q.OpenCase("", "lost device"); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("empty subject err = %v, want ErrInvalidSubject", err)
	}
	if _, err := q.OpenCase("u1", ""); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("empty reason err = %v, want ErrInvalidCase", err)
	}
}

func TestApproveRejectsNonTrustee(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	if _, err := q.Approve(c.ID, "stranger"); !errors.Is(err, impl.ErrNotTrustee) {
		t.Fatalf("non trustee err = %v, want ErrNotTrustee", err)
	}
}

func TestApproveDuplicateIsIdempotent(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	first, err := q.Approve(c.ID, "t1")
	if err != nil {
		t.Fatalf("first approve: %v", err)
	}
	second, err := q.Approve(c.ID, "t1")
	if err != nil {
		t.Fatalf("duplicate approve: %v", err)
	}
	if first.Approved != 1 || second.Approved != 1 {
		t.Fatalf("approved counts = %d/%d, want 1/1", first.Approved, second.Approved)
	}
	if second.Status != impl.CaseOpen || second.Remaining != 1 {
		t.Fatalf("unexpected duplicate state: %+v", second)
	}
}

func TestApproveReachesQuorum(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	if _, err := q.Approve(c.ID, "t1"); err != nil {
		t.Fatalf("t1: %v", err)
	}
	state, err := q.Approve(c.ID, "t2")
	if err != nil {
		t.Fatalf("t2: %v", err)
	}
	if state.Approved != 2 || state.Remaining != 0 || state.Status != impl.CaseApproved {
		t.Fatalf("unexpected quorum state: %+v", state)
	}
}

func TestCompleteBeforeQuorumFails(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	closeCase(t, q, c.ID, "t1")
	if _, err := q.Complete(c.ID, "fp-new"); !errors.Is(err, impl.ErrQuorumNotMet) {
		t.Fatalf("complete before quorum err = %v, want ErrQuorumNotMet", err)
	}
}

func TestCompleteConcurrentHasSingleGrant(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	closeCase(t, q, c.ID, "t1")
	closeCase(t, q, c.ID, "t2")
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	closed := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := q.Complete(c.ID, "fp-new")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrCaseClosed):
				closed++
			}
		}(i)
	}
	wg.Wait()
	if success != 1 || closed != 1 {
		t.Fatalf("success=%d closed=%d, want 1/1", success, closed)
	}
	if got := len(q.ActiveGrants("alice")); got != 1 {
		t.Fatalf("active grants = %d, want 1", got)
	}
	if _, err := q.Complete(c.ID, "fp-again"); !errors.Is(err, impl.ErrCaseClosed) {
		t.Fatalf("second complete err = %v, want ErrCaseClosed", err)
	}
}

func TestExpiredCaseRejectsApprovalAndCompletion(t *testing.T) {
	q := newQuorum()
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	if err := q.SetTick(5); err != nil {
		t.Fatalf("set tick: %v", err)
	}
	view, ok := q.Case(c.ID)
	if !ok || view.Status != impl.CaseExpired {
		t.Fatalf("case status = %+v, want expired", view)
	}
	if _, err := q.Approve(c.ID, "t1"); !errors.Is(err, impl.ErrCaseExpired) {
		t.Fatalf("approve expired err = %v, want ErrCaseExpired", err)
	}
	if _, err := q.Complete(c.ID, "fp-new"); !errors.Is(err, impl.ErrCaseExpired) {
		t.Fatalf("complete expired err = %v, want ErrCaseExpired", err)
	}
}

func TestRevokeTrusteeWithdrawsApprovalAndReopens(t *testing.T) {
	q := newQuorum()
	configure(t, q, "bob", []string{"b1", "b2", "b3"}, 2)
	c := openCase(t, q, "bob")
	closeCase(t, q, c.ID, "b1")
	closeCase(t, q, c.ID, "b2")
	changed, err := q.RevokeTrustee("bob", "b2")
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if changed != 1 {
		t.Fatalf("changed cases = %d, want 1", changed)
	}
	view, ok := q.Case(c.ID)
	if !ok || view.Status != impl.CaseOpen || !reflect.DeepEqual(view.Approvals, []string{"b1"}) {
		t.Fatalf("case after revoke = %+v", view)
	}
	if _, err := q.Complete(c.ID, "fp-new"); !errors.Is(err, impl.ErrQuorumNotMet) {
		t.Fatalf("complete after revoke err = %v, want ErrQuorumNotMet", err)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	q := newQuorum()
	if err := q.SetTick(2); err != nil {
		t.Fatalf("tick: %v", err)
	}
	configure(t, q, "alice", []string{"t1", "t2", "t3"}, 2)
	c := openCase(t, q, "alice")
	closeCase(t, q, c.ID, "t1")
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := impl.NewTrusteeRecoveryQuorum(impl.Config{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.CurrentTick() != 2 {
		t.Fatalf("restored tick = %d, want 2", restored.CurrentTick())
	}
	view, ok := restored.Case(c.ID)
	if !ok || view.Status != impl.CaseOpen || !reflect.DeepEqual(view.Approvals, []string{"t1"}) {
		t.Fatalf("restored case = %+v", view)
	}
	closeCase(t, restored, c.ID, "t2")
	grant, err := restored.Complete(c.ID, "fp-new")
	if err != nil {
		t.Fatalf("complete after restore: %v", err)
	}
	if grant.ID == "" || !grant.Active {
		t.Fatalf("unexpected grant: %+v", grant)
	}
	if err := restored.Restore([]byte("nope")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Case(c.ID); !ok {
		t.Fatal("case lost after bad restore")
	}
}
