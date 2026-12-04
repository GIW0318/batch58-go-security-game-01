package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-other-02"
)

var ceremonyNow = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

func newQuorum() *impl.KeyCeremonyQuorum {
	q := impl.NewKeyCeremonyQuorum(impl.CeremonyConfig{
		MaxCustodians: 6,
		ShareTTL:      10 * time.Minute,
		MaxAttempts:   3,
	})
	q.SetNow(ceremonyNow)
	return q
}

func threeShares() []impl.CustodianShare {
	return []impl.CustodianShare{
		{CustodianID: "alice", Share: "share-alice"},
		{CustodianID: "bob", Share: "share-bob"},
		{CustodianID: "carol", Share: "share-carol"},
	}
}

func mustOpen(t *testing.T, q *impl.KeyCeremonyQuorum, id string, shares []impl.CustodianShare, quorum int) {
	t.Helper()
	if err := q.OpenCeremony(id, shares, quorum); err != nil {
		t.Fatalf("OpenCeremony(%q) failed: %v", id, err)
	}
}

func mustSubmit(t *testing.T, q *impl.KeyCeremonyQuorum, id, custodian, share string) impl.CeremonyState {
	t.Helper()
	state, err := q.SubmitShare(id, custodian, share)
	if err != nil {
		t.Fatalf("SubmitShare(%q, %q) failed: %v", id, custodian, err)
	}
	return state
}

func TestOpenCeremonyRegistersCustodians(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-1", threeShares(), 2)
	state, ok := q.State("cer-1")
	if !ok {
		t.Fatal("State(cer-1) not found")
	}
	if state.Status != impl.CeremonyOpen || state.Quorum != 2 || state.Accepted != 0 {
		t.Fatalf("state = %+v, want open quorum 2", state)
	}
	if !state.OpenedAt.Equal(ceremonyNow) || !state.ExpiresAt.Equal(ceremonyNow.Add(10*time.Minute)) {
		t.Fatalf("window = %v..%v, want module clock window", state.OpenedAt, state.ExpiresAt)
	}
	if got := q.CeremonyCount(); got != 1 {
		t.Fatalf("ceremony count = %d, want 1", got)
	}
	if err := q.OpenCeremony("cer-1", threeShares(), 1); !errors.Is(err, impl.ErrCeremonyExists) {
		t.Fatalf("duplicate open error = %v, want ErrCeremonyExists", err)
	}
}

func TestOpenCeremonyRejectsInvalidRegistrations(t *testing.T) {
	q := newQuorum()
	if err := q.OpenCeremony(" ", threeShares(), 1); !errors.Is(err, impl.ErrInvalidCeremony) {
		t.Fatalf("blank id error = %v, want ErrInvalidCeremony", err)
	}
	if err := q.OpenCeremony("zero", threeShares(), 0); !errors.Is(err, impl.ErrInvalidQuorum) {
		t.Fatalf("zero quorum error = %v, want ErrInvalidQuorum", err)
	}
	if err := q.OpenCeremony("too-many", threeShares(), 4); !errors.Is(err, impl.ErrInvalidQuorum) {
		t.Fatalf("oversized quorum error = %v, want ErrInvalidQuorum", err)
	}
	dupCustodian := []impl.CustodianShare{
		{CustodianID: "alice", Share: "one"},
		{CustodianID: "alice", Share: "two"},
	}
	if err := q.OpenCeremony("dup-custodian", dupCustodian, 1); !errors.Is(err, impl.ErrDuplicateCustodian) {
		t.Fatalf("duplicate custodian error = %v, want ErrDuplicateCustodian", err)
	}
	if err := q.OpenCeremony("blank-share", []impl.CustodianShare{{CustodianID: "alice", Share: ""}}, 1); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("blank share error = %v, want ErrInvalidShare", err)
	}
	if err := q.OpenCeremony("blank-id", []impl.CustodianShare{{CustodianID: "", Share: "x"}}, 1); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("blank custodian error = %v, want ErrInvalidShare", err)
	}
	dupShare := []impl.CustodianShare{
		{CustodianID: "alice", Share: "same"},
		{CustodianID: "bob", Share: "same"},
	}
	if err := q.OpenCeremony("dup-share", dupShare, 1); !errors.Is(err, impl.ErrDuplicateShare) {
		t.Fatalf("duplicate share error = %v, want ErrDuplicateShare", err)
	}
	if got := q.CeremonyCount(); got != 0 {
		t.Fatalf("ceremony count after rejected opens = %d, want 0", got)
	}
}

func TestOpenCeremonyEnforcesCustodianLimit(t *testing.T) {
	q := impl.NewKeyCeremonyQuorum(impl.CeremonyConfig{
		MaxCustodians: 2,
		ShareTTL:      10 * time.Minute,
		MaxAttempts:   3,
	})
	q.SetNow(ceremonyNow)
	if err := q.OpenCeremony("too-wide", threeShares(), 1); !errors.Is(err, impl.ErrCustodianLimit) {
		t.Fatalf("custodian limit error = %v, want ErrCustodianLimit", err)
	}
}

func TestSubmitUnknownCustodianWritesNothing(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-unknown", threeShares(), 2)
	if _, err := q.SubmitShare("cer-unknown", "mallory", "share-mallory"); !errors.Is(err, impl.ErrCustodianUnknown) {
		t.Fatalf("unknown custodian error = %v, want ErrCustodianUnknown", err)
	}
	if _, err := q.SubmitShare("missing", "alice", "share-alice"); !errors.Is(err, impl.ErrCeremonyNotFound) {
		t.Fatalf("missing ceremony error = %v, want ErrCeremonyNotFound", err)
	}
	state, _ := q.State("cer-unknown")
	if state.Accepted != 0 || state.Rejected != 0 {
		t.Fatalf("state = %+v, want no submissions", state)
	}
	transcript, _ := q.Transcript("cer-unknown")
	if len(transcript) != 0 {
		t.Fatalf("transcript = %+v, want empty", transcript)
	}
}

func TestSubmitShareAcceptsOncePerCustodian(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-accept", threeShares(), 3)
	state := mustSubmit(t, q, "cer-accept", "alice", "share-alice")
	if state.Accepted != 1 || state.Status != impl.CeremonyOpen {
		t.Fatalf("state after one share = %+v, want accepted 1 open", state)
	}
	mustSubmit(t, q, "cer-accept", "bob", "share-bob")
	transcript, _ := q.Transcript("cer-accept")
	if len(transcript) != 2 {
		t.Fatalf("transcript length = %d, want 2", len(transcript))
	}
	for i, entry := range transcript {
		if entry.Seq != i+1 || entry.Outcome != impl.OutcomeAccepted {
			t.Fatalf("entry %d = %+v, want accepted with sequential number", i, entry)
		}
		if entry.ShareDigest == "" || entry.ShareDigest == "share-alice" || entry.ShareDigest == "share-bob" {
			t.Fatalf("entry digest = %q, want opaque digest", entry.ShareDigest)
		}
		if entry.ChainDigest == "" {
			t.Fatalf("entry chain digest missing: %+v", entry)
		}
	}
	if _, err := q.SubmitShare("cer-accept", "alice", "share-alice"); !errors.Is(err, impl.ErrAlreadyAccepted) {
		t.Fatalf("duplicate accepted share error = %v, want ErrAlreadyAccepted", err)
	}
	transcript, _ = q.Transcript("cer-accept")
	if len(transcript) != 2 {
		t.Fatalf("transcript after duplicate = %d, want 2", len(transcript))
	}
}

func TestSubmitWrongShareThenCorrect(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-wrong", threeShares(), 2)
	state, err := q.SubmitShare("cer-wrong", "alice", "wrong")
	if !errors.Is(err, impl.ErrShareMismatch) {
		t.Fatalf("wrong share error = %v, want ErrShareMismatch", err)
	}
	if state.Accepted != 0 || state.Rejected != 1 {
		t.Fatalf("state after wrong share = %+v, want rejected 1", state)
	}
	state = mustSubmit(t, q, "cer-wrong", "alice", "share-alice")
	if state.Accepted != 1 || state.Status != impl.CeremonyOpen {
		t.Fatalf("state after retry = %+v, want accepted 1 open", state)
	}
	transcript, _ := q.Transcript("cer-wrong")
	if len(transcript) != 2 || transcript[0].Outcome != impl.OutcomeRejected || transcript[1].Outcome != impl.OutcomeAccepted {
		t.Fatalf("transcript = %+v, want rejected then accepted", transcript)
	}
}

func TestCustodianLocksAfterAttemptBudget(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-lock", threeShares(), 2)
	first, err := q.SubmitShare("cer-lock", "alice", "bad-1")
	if !errors.Is(err, impl.ErrShareMismatch) {
		t.Fatalf("first wrong error = %v, want ErrShareMismatch", err)
	}
	second, err := q.SubmitShare("cer-lock", "alice", "bad-2")
	if !errors.Is(err, impl.ErrShareMismatch) {
		t.Fatalf("second wrong error = %v, want ErrShareMismatch", err)
	}
	third, err := q.SubmitShare("cer-lock", "alice", "bad-3")
	if !errors.Is(err, impl.ErrCustodianLocked) {
		t.Fatalf("third wrong error = %v, want ErrCustodianLocked", err)
	}
	if first.Rejected != 1 || second.Rejected != 2 || third.Locked != 1 {
		t.Fatalf("lock progression = %+v / %+v / %+v", first, second, third)
	}
	if _, err := q.SubmitShare("cer-lock", "alice", "share-alice"); !errors.Is(err, impl.ErrCustodianLocked) {
		t.Fatalf("correct share after lock error = %v, want ErrCustodianLocked", err)
	}
	state, _ := q.State("cer-lock")
	if state.Locked != 1 || state.Rejected != 3 || state.Accepted != 0 {
		t.Fatalf("locked state = %+v, want 1 locked 3 rejected", state)
	}
	transcript, _ := q.Transcript("cer-lock")
	if len(transcript) != 3 || transcript[2].Outcome != impl.OutcomeLocked {
		t.Fatalf("transcript = %+v, want third outcome locked", transcript)
	}
}

func TestQuorumThenSealIsStable(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-seal", threeShares(), 2)
	mustSubmit(t, q, "cer-seal", "alice", "share-alice")
	state := mustSubmit(t, q, "cer-seal", "bob", "share-bob")
	if state.Status != impl.CeremonyQuorum || state.Accepted != 2 {
		t.Fatalf("state at quorum = %+v, want quorum 2", state)
	}
	if _, err := q.SubmitShare("cer-seal", "carol", "share-carol"); !errors.Is(err, impl.ErrQuorumReached) {
		t.Fatalf("submit after quorum error = %v, want ErrQuorumReached", err)
	}
	receipt, err := q.Seal("cer-seal")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if receipt.ReceiptID == "" || !receipt.SealedAt.Equal(ceremonyNow) {
		t.Fatalf("receipt = %+v, want id and module clock", receipt)
	}
	if len(receipt.Witnesses) != 2 || receipt.Witnesses[0] != "alice" || receipt.Witnesses[1] != "bob" {
		t.Fatalf("witnesses = %v, want alice,bob", receipt.Witnesses)
	}
	if receipt.TranscriptDigest == "" {
		t.Fatal("transcript digest missing")
	}
	sealed, _ := q.State("cer-seal")
	if sealed.Status != impl.CeremonySealed || sealed.ReceiptID != receipt.ReceiptID {
		t.Fatalf("sealed state = %+v", sealed)
	}
	transcript, _ := q.Transcript("cer-seal")
	before := len(transcript)
	again, err := q.Seal("cer-seal")
	if err != nil || again.ReceiptID != receipt.ReceiptID {
		t.Fatalf("second seal = %+v, %v; want same receipt", again, err)
	}
	transcript, _ = q.Transcript("cer-seal")
	if len(transcript) != before {
		t.Fatalf("transcript grew after repeat seal: %d -> %d", before, len(transcript))
	}
}

func TestSealBeforeQuorum(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-early", threeShares(), 2)
	if _, err := q.Seal("cer-early"); !errors.Is(err, impl.ErrNotQuorum) {
		t.Fatalf("seal empty error = %v, want ErrNotQuorum", err)
	}
	mustSubmit(t, q, "cer-early", "alice", "share-alice")
	if _, err := q.Seal("cer-early"); !errors.Is(err, impl.ErrNotQuorum) {
		t.Fatalf("seal one share error = %v, want ErrNotQuorum", err)
	}
	if _, err := q.Seal("missing"); !errors.Is(err, impl.ErrCeremonyNotFound) {
		t.Fatalf("missing seal error = %v, want ErrCeremonyNotFound", err)
	}
}

func TestAbortBlocksSealAndIsIdempotent(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-abort", threeShares(), 2)
	mustSubmit(t, q, "cer-abort", "alice", "share-alice")
	if err := q.Abort("cer-abort", "custodian withdrew"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	state, _ := q.State("cer-abort")
	if state.Status != impl.CeremonyAborted || state.AbortReason != "custodian withdrew" {
		t.Fatalf("aborted state = %+v", state)
	}
	if _, err := q.Seal("cer-abort"); !errors.Is(err, impl.ErrCeremonyAborted) {
		t.Fatalf("seal aborted error = %v, want ErrCeremonyAborted", err)
	}
	if _, err := q.SubmitShare("cer-abort", "bob", "share-bob"); !errors.Is(err, impl.ErrCeremonyAborted) {
		t.Fatalf("submit aborted error = %v, want ErrCeremonyAborted", err)
	}
	if err := q.Abort("cer-abort", "again"); err != nil {
		t.Fatalf("repeat abort failed: %v", err)
	}
	if err := q.Abort("missing", "reason"); !errors.Is(err, impl.ErrCeremonyNotFound) {
		t.Fatalf("missing abort error = %v, want ErrCeremonyNotFound", err)
	}
}

func TestSweepExpiredMarksTerminalState(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-expire", threeShares(), 2)
	q.SetNow(ceremonyNow.Add(10 * time.Minute))
	if got := q.SweepExpired(); got != 1 {
		t.Fatalf("swept = %d, want 1", got)
	}
	state, _ := q.State("cer-expire")
	if state.Status != impl.CeremonyExpired {
		t.Fatalf("status = %q, want expired", state.Status)
	}
	if _, err := q.SubmitShare("cer-expire", "alice", "share-alice"); !errors.Is(err, impl.ErrCeremonyExpired) {
		t.Fatalf("submit expired error = %v, want ErrCeremonyExpired", err)
	}
	if _, err := q.Seal("cer-expire"); !errors.Is(err, impl.ErrCeremonyExpired) {
		t.Fatalf("seal expired error = %v, want ErrCeremonyExpired", err)
	}
	if got := q.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
}

func TestSnapshotRestoreKeepsCeremoniesAndReceipt(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-open", threeShares(), 3)
	mustSubmit(t, q, "cer-open", "alice", "share-alice")
	mustOpen(t, q, "cer-done", threeShares(), 2)
	mustSubmit(t, q, "cer-done", "alice", "share-alice")
	mustSubmit(t, q, "cer-done", "bob", "share-bob")
	receipt, err := q.Seal("cer-done")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newQuorum()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CeremonyCount(); got != 2 {
		t.Fatalf("restored count = %d, want 2", got)
	}
	open, _ := restored.State("cer-open")
	if open.Status != impl.CeremonyOpen || open.Accepted != 1 {
		t.Fatalf("restored open = %+v, want open accepted 1", open)
	}
	done, _ := restored.State("cer-done")
	if done.Status != impl.CeremonySealed || done.ReceiptID != receipt.ReceiptID {
		t.Fatalf("restored sealed = %+v", done)
	}
	again, err := restored.Seal("cer-done")
	if err != nil || again.ReceiptID != receipt.ReceiptID || again.TranscriptDigest != receipt.TranscriptDigest {
		t.Fatalf("seal after restore = %+v, %v; want original receipt", again, err)
	}
	mustSubmit(t, restored, "cer-open", "bob", "share-bob")
	state := mustSubmit(t, restored, "cer-open", "carol", "share-carol")
	if state.Status != impl.CeremonyQuorum {
		t.Fatalf("restored ceremony after shares = %+v, want quorum", state)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-keep", threeShares(), 2)
	mustSubmit(t, q, "cer-keep", "alice", "share-alice")
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := q.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := q.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := q.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := q.State("cer-keep")
	if !ok || state.Accepted != 1 || state.Status != impl.CeremonyOpen {
		t.Fatalf("state after bad restore = %+v, %v", state, ok)
	}
	transcript, _ := q.Transcript("cer-keep")
	if len(transcript) != 1 {
		t.Fatalf("transcript after bad restore = %d, want 1", len(transcript))
	}
}

func TestConcurrentSameCustodianSingleAcceptance(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-race", threeShares(), 2)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := q.SubmitShare("cer-race", "alice", "share-alice")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrAlreadyAccepted):
		default:
			t.Fatalf("concurrent submit error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("accepted winners = %d, want 1", wins)
	}
	state, _ := q.State("cer-race")
	if state.Accepted != 1 {
		t.Fatalf("accepted = %d, want 1", state.Accepted)
	}
	transcript, _ := q.Transcript("cer-race")
	if len(transcript) != 1 {
		t.Fatalf("transcript = %d, want 1", len(transcript))
	}
}

func TestConcurrentDistinctCustodiansReachQuorum(t *testing.T) {
	q := newQuorum()
	mustOpen(t, q, "cer-multi", threeShares(), 3)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i, custodian := range []string{"alice", "bob", "carol"} {
		share := "share-" + custodian
		wg.Add(1)
		go func(index int, id, value string) {
			defer wg.Done()
			_, err := q.SubmitShare("cer-multi", id, value)
			errs <- err
		}(i, custodian, share)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent distinct submit error = %v", err)
		}
	}
	state, _ := q.State("cer-multi")
	if state.Status != impl.CeremonyQuorum || state.Accepted != 3 {
		t.Fatalf("state = %+v, want quorum with 3 accepted", state)
	}
	transcript, _ := q.Transcript("cer-multi")
	if len(transcript) != 3 {
		t.Fatalf("transcript = %d, want 3", len(transcript))
	}
	for i, entry := range transcript {
		if entry.Seq != i+1 || entry.ChainDigest == "" {
			t.Fatalf("entry %d = %+v, want sequential chained entry", i, entry)
		}
	}
}
