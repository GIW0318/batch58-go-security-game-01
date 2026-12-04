package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-17"
)

var quorumNow = time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)

func newQuorum() *impl.RecoveryTrusteeQuorum {
	q := impl.NewRecoveryTrusteeQuorum(impl.QuorumConfig{
		MaxTrustees:       8,
		MaxOpenPerSubject: 2,
		VouchWindow:       15 * time.Minute,
	})
	q.SetNow(quorumNow)
	return q
}

func openRecoveryCase(t *testing.T, q *impl.RecoveryTrusteeQuorum, caseID, subject string, trustees []string, quorum int) impl.RecoveryCase {
	t.Helper()
	c, err := q.OpenCase(impl.CaseRequest{
		CaseID:         caseID,
		SubjectID:      subject,
		Trustees:       trustees,
		RequiredQuorum: quorum,
		EvidenceDigest: "evidence-" + caseID,
	})
	if err != nil {
		t.Fatalf("OpenCase(%q) failed: %v", caseID, err)
	}
	return c
}

func vouchTrustee(t *testing.T, q *impl.RecoveryTrusteeQuorum, caseID, trustee, assertion string) impl.VouchReceipt {
	t.Helper()
	r, err := q.Vouch(impl.VouchRequest{
		CaseID:         caseID,
		TrusteeID:      trustee,
		AssertionID:    assertion,
		EvidenceDigest: "evidence-" + assertion,
	})
	if err != nil {
		t.Fatalf("Vouch(%q,%q) failed: %v", caseID, trustee, err)
	}
	return r
}

func TestOpenCaseValidatesTrusteesAndQuorum(t *testing.T) {
	q := newQuorum()
	base := []string{"t1", "t2", "t3"}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "", SubjectID: "s1", Trustees: base, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank case id error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "", Trustees: base, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank subject error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: []string{"t1"}, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("single trustee error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: []string{"t1", "t1"}, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrTrusteeDuplicate) {
		t.Fatalf("duplicate trustee error = %v, want ErrTrusteeDuplicate", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: []string{"t1", "s1"}, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("subject as trustee error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: base, RequiredQuorum: 1, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("quorum one error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: base, RequiredQuorum: 4, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("quorum above trustees error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: base, RequiredQuorum: 2, EvidenceDigest: ""}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank evidence error = %v, want ErrInvalidCase", err)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "c1", SubjectID: "s1", Trustees: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("too many trustees error = %v, want ErrInvalidCase", err)
	}
}

func TestOpenCaseReturnsPendingCase(t *testing.T) {
	q := newQuorum()
	trustees := []string{"t1", "t2", "t3"}
	c := openRecoveryCase(t, q, "case-1", "subject-1", trustees, 2)
	if c.Status != impl.CasePending || c.VouchCount != 0 || c.GrantID != "" {
		t.Fatalf("case = %+v, want pending without grant", c)
	}
	if !c.Deadline.Equal(quorumNow.Add(15 * time.Minute)) {
		t.Fatalf("deadline = %v, want %v", c.Deadline, quorumNow.Add(15*time.Minute))
	}
	if len(c.Trustees) != 3 || c.RequiredQuorum != 2 || c.SubjectID != "subject-1" {
		t.Fatalf("case summary = %+v, want 3 trustees and quorum 2", c)
	}
	if got := q.CaseCount(); got != 1 {
		t.Fatalf("CaseCount = %d, want 1", got)
	}
	if got := q.PendingForSubject("subject-1"); got != 1 {
		t.Fatalf("PendingForSubject = %d, want 1", got)
	}
}

func TestOpenCaseRejectsDuplicateAndSubjectLimit(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2"}, 2)
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "case-1", SubjectID: "subject-2", Trustees: []string{"t1", "t2"}, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrCaseExists) {
		t.Fatalf("duplicate case error = %v, want ErrCaseExists", err)
	}
	openRecoveryCase(t, q, "case-2", "subject-1", []string{"t3", "t4"}, 2)
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "case-3", SubjectID: "subject-1", Trustees: []string{"t5", "t6"}, RequiredQuorum: 2, EvidenceDigest: "d"}); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("subject limit error = %v, want ErrSubjectLimit", err)
	}
}

func TestVouchRejectsUnknownCase(t *testing.T) {
	q := newQuorum()
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "missing", TrusteeID: "t1", AssertionID: "a1", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("unknown case error = %v, want ErrCaseNotFound", err)
	}
	if got := q.VouchCount("missing"); got != 0 {
		t.Fatalf("VouchCount(missing) = %d, want 0", got)
	}
}

func TestVouchCountsDistinctTrustees(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2", "t3", "t4"}, 3)
	r1 := vouchTrustee(t, q, "case-1", "t1", "a1")
	if r1.AcceptedCount != 1 || r1.Status != impl.CasePending {
		t.Fatalf("first receipt = %+v, want count 1 pending", r1)
	}
	r2 := vouchTrustee(t, q, "case-1", "t2", "a2")
	if r2.AcceptedCount != 2 || r2.Status != impl.CasePending {
		t.Fatalf("second receipt = %+v, want count 2 pending", r2)
	}
	if got := q.VouchCount("case-1"); got != 2 {
		t.Fatalf("VouchCount = %d, want 2", got)
	}
}

func TestVouchRejectsUnknownTrustee(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2"}, 2)
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t9", AssertionID: "a9", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrTrusteeUnknown) {
		t.Fatalf("unknown trustee error = %v, want ErrTrusteeUnknown", err)
	}
	if got := q.VouchCount("case-1"); got != 0 {
		t.Fatalf("VouchCount = %d, want 0", got)
	}
}

func TestVouchRejectsReusedAssertion(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2", "t3"}, 3)
	vouchTrustee(t, q, "case-1", "t1", "assert-1")
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t2", AssertionID: "assert-1", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrAssertionReused) {
		t.Fatalf("reused assertion error = %v, want ErrAssertionReused", err)
	}
	if got := q.VouchCount("case-1"); got != 1 {
		t.Fatalf("VouchCount = %d, want 1", got)
	}
}

func TestQuorumApprovalIsAtomicUnderConcurrency(t *testing.T) {
	q := newQuorum()
	trustees := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8"}
	openRecoveryCase(t, q, "case-race", "subject-1", trustees, 3)
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := q.Vouch(impl.VouchRequest{
				CaseID:         "case-race",
				TrusteeID:      trustees[idx],
				AssertionID:    "assert-" + trustees[idx],
				EvidenceDigest: "d",
			})
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrCaseClosed):
		default:
			t.Fatalf("concurrent vouch error = %v, want nil or ErrCaseClosed", err)
		}
	}
	if accepted != 3 {
		t.Fatalf("accepted vouches = %d, want exactly 3", accepted)
	}
	c, err := q.CaseStatus("case-race")
	if err != nil {
		t.Fatalf("CaseStatus failed: %v", err)
	}
	if c.Status != impl.CaseApproved || c.GrantID == "" || c.VouchCount != 3 {
		t.Fatalf("approved case = %+v, want approved with grant and 3 vouches", c)
	}
}

func TestVouchAfterApprovalIsClosed(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2", "t3"}, 2)
	vouchTrustee(t, q, "case-1", "t1", "a1")
	vouchTrustee(t, q, "case-1", "t2", "a2")
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t3", AssertionID: "a3", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrCaseClosed) {
		t.Fatalf("vouch after approval error = %v, want ErrCaseClosed", err)
	}
	if err := q.WithdrawVouch("case-1", "t1"); !errors.Is(err, impl.ErrCaseClosed) {
		t.Fatalf("withdraw after approval error = %v, want ErrCaseClosed", err)
	}
	if err := q.ReplaceTrustee("case-1", "t3", "t4"); !errors.Is(err, impl.ErrCaseClosed) {
		t.Fatalf("replace after approval error = %v, want ErrCaseClosed", err)
	}
	if err := q.CancelCase("case-1"); !errors.Is(err, impl.ErrCaseClosed) {
		t.Fatalf("cancel after approval error = %v, want ErrCaseClosed", err)
	}
}

func TestWithdrawVouchAllowsNewConfirmation(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2", "t3"}, 3)
	vouchTrustee(t, q, "case-1", "t1", "a1")
	vouchTrustee(t, q, "case-1", "t2", "a2")
	if err := q.WithdrawVouch("case-1", "t1"); err != nil {
		t.Fatalf("WithdrawVouch failed: %v", err)
	}
	if got := q.VouchCount("case-1"); got != 1 {
		t.Fatalf("VouchCount after withdraw = %d, want 1", got)
	}
	if err := q.WithdrawVouch("case-1", "t1"); !errors.Is(err, impl.ErrVouchNotFound) {
		t.Fatalf("second withdraw error = %v, want ErrVouchNotFound", err)
	}
	r, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t1", AssertionID: "a3", EvidenceDigest: "d"})
	if err != nil {
		t.Fatalf("revouch failed: %v", err)
	}
	if r.AcceptedCount != 2 {
		t.Fatalf("accepted count after revouch = %d, want 2", r.AcceptedCount)
	}
}

func TestReplaceTrusteeSwapsRoster(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2", "t3"}, 2)
	if err := q.ReplaceTrustee("case-1", "t9", "t4"); !errors.Is(err, impl.ErrTrusteeUnknown) {
		t.Fatalf("unknown old trustee error = %v, want ErrTrusteeUnknown", err)
	}
	if err := q.ReplaceTrustee("case-1", "t3", "t1"); !errors.Is(err, impl.ErrTrusteeDuplicate) {
		t.Fatalf("existing new trustee error = %v, want ErrTrusteeDuplicate", err)
	}
	if err := q.ReplaceTrustee("case-1", "t3", "subject-1"); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("subject as new trustee error = %v, want ErrInvalidCase", err)
	}
	if err := q.ReplaceTrustee("case-1", "t3", "t4"); err != nil {
		t.Fatalf("ReplaceTrustee failed: %v", err)
	}
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t3", AssertionID: "a3", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrTrusteeUnknown) {
		t.Fatalf("old trustee vouch error = %v, want ErrTrusteeUnknown", err)
	}
	vouchTrustee(t, q, "case-1", "t4", "a4")
}

func TestSweepExpiredClosesPending(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2"}, 2)
	q.SetNow(quorumNow.Add(15 * time.Minute))
	if got := q.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	c, err := q.CaseStatus("case-1")
	if err != nil {
		t.Fatalf("CaseStatus failed: %v", err)
	}
	if c.Status != impl.CaseExpired {
		t.Fatalf("case status = %q, want expired", c.Status)
	}
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t1", AssertionID: "a1", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrCaseExpired) {
		t.Fatalf("vouch on expired case error = %v, want ErrCaseExpired", err)
	}
	if got := q.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
}

func TestCancelCaseIsTerminal(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-1", "subject-1", []string{"t1", "t2"}, 2)
	if err := q.CancelCase("case-1"); err != nil {
		t.Fatalf("CancelCase failed: %v", err)
	}
	if err := q.CancelCase("case-1"); !errors.Is(err, impl.ErrCaseCancelled) {
		t.Fatalf("second cancel error = %v, want ErrCaseCancelled", err)
	}
	if _, err := q.Vouch(impl.VouchRequest{CaseID: "case-1", TrusteeID: "t1", AssertionID: "a1", EvidenceDigest: "d"}); !errors.Is(err, impl.ErrCaseCancelled) {
		t.Fatalf("vouch on cancelled case error = %v, want ErrCaseCancelled", err)
	}
	if got := q.PendingForSubject("subject-1"); got != 0 {
		t.Fatalf("PendingForSubject after cancel = %d, want 0", got)
	}
	if _, err := q.OpenCase(impl.CaseRequest{CaseID: "case-2", SubjectID: "subject-1", Trustees: []string{"t3", "t4"}, RequiredQuorum: 2, EvidenceDigest: "d"}); err != nil {
		t.Fatalf("open after cancel failed: %v", err)
	}
}

func TestCaseSummaryTrusteesAreCopied(t *testing.T) {
	q := newQuorum()
	trustees := []string{"t1", "t2", "t3"}
	openRecoveryCase(t, q, "case-1", "subject-1", trustees, 2)
	trustees[0] = "mutated"
	c, err := q.CaseStatus("case-1")
	if err != nil {
		t.Fatalf("CaseStatus failed: %v", err)
	}
	if c.Trustees[0] != "t1" {
		t.Fatalf("stored trustees mutated: %v", c.Trustees)
	}
	c.Trustees[1] = "changed-by-caller"
	again, err := q.CaseStatus("case-1")
	if err != nil {
		t.Fatalf("CaseStatus again failed: %v", err)
	}
	if again.Trustees[1] != "t2" {
		t.Fatalf("returned trustees share internal slice: %v", again.Trustees)
	}
}

func TestSnapshotRestorePreservesVouchesAndApproval(t *testing.T) {
	q := newQuorum()
	openRecoveryCase(t, q, "case-pending", "subject-1", []string{"t1", "t2", "t3"}, 3)
	vouchTrustee(t, q, "case-pending", "t1", "a1")
	vouchTrustee(t, q, "case-pending", "t2", "a2")
	openRecoveryCase(t, q, "case-approved", "subject-2", []string{"t4", "t5"}, 2)
	vouchTrustee(t, q, "case-approved", "t4", "a4")
	approved := vouchTrustee(t, q, "case-approved", "t5", "a5")
	if approved.Status != impl.CaseApproved || approved.GrantID == "" {
		t.Fatalf("setup approval = %+v, want approved with grant", approved)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newQuorum()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(quorumNow)
	pending, err := restored.CaseStatus("case-pending")
	if err != nil {
		t.Fatalf("CaseStatus pending failed: %v", err)
	}
	if pending.Status != impl.CasePending || pending.VouchCount != 2 {
		t.Fatalf("restored pending case = %+v, want pending with 2 vouches", pending)
	}
	vouchTrustee(t, restored, "case-pending", "t3", "a3")
	pending, _ = restored.CaseStatus("case-pending")
	if pending.Status != impl.CaseApproved || pending.GrantID == "" {
		t.Fatalf("pending case did not approve after restore: %+v", pending)
	}
	again, err := restored.CaseStatus("case-approved")
	if err != nil {
		t.Fatalf("CaseStatus approved failed: %v", err)
	}
	if again.Status != impl.CaseApproved || again.GrantID != approved.GrantID {
		t.Fatalf("restored approved case = %+v, want grant %q", again, approved.GrantID)
	}
	if err := restored.Restore([]byte("bad-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	after, err := restored.CaseStatus("case-pending")
	if err != nil || after.Status != impl.CaseApproved {
		t.Fatalf("state lost after malformed restore: %+v, %v", after, err)
	}
}
