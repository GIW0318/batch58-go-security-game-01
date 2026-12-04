package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-other-01"
)

var privacyNow = time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)

func newPrivacyRegistry() *impl.PrivacyImpactRegistry {
	r := impl.NewPrivacyImpactRegistry(impl.PrivacyConfig{MaxConditions: 3})
	r.SetNow(privacyNow)
	return r
}

func mustRegisterActivity(t *testing.T, r *impl.PrivacyImpactRegistry, id string, version int, risk string) {
	t.Helper()
	if err := r.RegisterActivity(impl.ProcessingActivity{
		ActivityID:  id,
		Version:     version,
		RiskLevel:   risk,
		DataClasses: []string{"contact", "usage"},
	}); err != nil {
		t.Fatalf("RegisterActivity(%q,%d) failed: %v", id, version, err)
	}
}

func mustSubmitAssessment(t *testing.T, r *impl.PrivacyImpactRegistry, assessmentID, activityID string, version int) impl.PrivacyAssessment {
	t.Helper()
	assessment, err := r.Submit(impl.AssessmentRequest{
		AssessmentID:    assessmentID,
		ActivityID:      activityID,
		ActivityVersion: version,
		Assessor:        "assessor-1",
		Measures:        []string{"encrypt", "limit"},
	})
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", assessmentID, err)
	}
	return assessment
}

func mustDecideAssessment(t *testing.T, r *impl.PrivacyImpactRegistry, req impl.DecisionRequest) impl.PrivacyAssessment {
	t.Helper()
	assessment, err := r.Decide(req)
	if err != nil {
		t.Fatalf("Decide(%q) failed: %v", req.AssessmentID, err)
	}
	return assessment
}

func futureCondition(code string, offset time.Duration) impl.PrivacyCondition {
	return impl.PrivacyCondition{Code: code, ExpiresAt: privacyNow.Add(offset)}
}

func TestRegisterActivityInitialState(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "medium")
	if got := r.ActivityCount(); got != 1 {
		t.Fatalf("activity count = %d, want 1", got)
	}
	status, ok := r.Status("act-1")
	if !ok || status.Version != 1 || status.State != impl.ActivityUnassessed {
		t.Fatalf("status = %+v/%v, want unassessed version 1", status, ok)
	}
	due := r.ReassessDue()
	if len(due) != 1 || due[0] != "act-1" {
		t.Fatalf("due = %+v, want act-1", due)
	}
}

func TestRegisterActivityValidation(t *testing.T) {
	r := newPrivacyRegistry()
	cases := []impl.ProcessingActivity{
		{ActivityID: " ", Version: 1, RiskLevel: "low", DataClasses: []string{"a"}},
		{ActivityID: "act-1", Version: 0, RiskLevel: "low", DataClasses: []string{"a"}},
		{ActivityID: "act-1", Version: 1, RiskLevel: "extreme", DataClasses: []string{"a"}},
		{ActivityID: "act-1", Version: 1, RiskLevel: "low"},
	}
	for i, activity := range cases {
		if err := r.RegisterActivity(activity); !errors.Is(err, impl.ErrInvalidActivity) {
			t.Fatalf("case %d error = %v, want ErrInvalidActivity", i, err)
		}
	}
	mustRegisterActivity(t, r, "act-1", 1, "low")
	if err := r.RegisterActivity(impl.ProcessingActivity{
		ActivityID: "act-1", Version: 1, RiskLevel: "low", DataClasses: []string{"a"},
	}); !errors.Is(err, impl.ErrActivityExists) {
		t.Fatalf("duplicate version error = %v, want ErrActivityExists", err)
	}
}

func TestHigherVersionSupersedesApprovedAssessment(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
	})
	mustRegisterActivity(t, r, "act-1", 2, "low")
	old, ok := r.Assessment("assess-1")
	if !ok || old.State != impl.AssessmentSuperseded || old.SupersededBy != "act-1@2" {
		t.Fatalf("old assessment = %+v/%v, want superseded by act-1@2", old, ok)
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-2", Outcome: "rejected",
	}); !errors.Is(err, impl.ErrAssessmentSuperseded) {
		t.Fatalf("decision on superseded error = %v, want ErrAssessmentSuperseded", err)
	}
	status, ok := r.Status("act-1")
	if !ok || status.Version != 2 || status.State != impl.ActivityReassessment {
		t.Fatalf("status after upgrade = %+v/%v, want reassessment at version 2", status, ok)
	}
	due := r.ReassessDue()
	if len(due) != 1 || due[0] != "act-1" {
		t.Fatalf("due after upgrade = %+v, want act-1", due)
	}
}

func TestLowerOrEqualVersionRejected(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustRegisterActivity(t, r, "act-1", 2, "low")
	if err := r.RegisterActivity(impl.ProcessingActivity{
		ActivityID: "act-1", Version: 1, RiskLevel: "low", DataClasses: []string{"a"},
	}); !errors.Is(err, impl.ErrStaleActivityVersion) {
		t.Fatalf("lower version error = %v, want ErrStaleActivityVersion", err)
	}
	if err := r.RegisterActivity(impl.ProcessingActivity{
		ActivityID: "act-1", Version: 2, RiskLevel: "low", DataClasses: []string{"a"},
	}); !errors.Is(err, impl.ErrActivityExists) {
		t.Fatalf("equal version error = %v, want ErrActivityExists", err)
	}
}

func TestSubmitAssessmentValidation(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 2, "low")
	if _, err := r.Submit(impl.AssessmentRequest{
		AssessmentID: "assess-x", ActivityID: "missing", ActivityVersion: 1, Assessor: "a",
	}); !errors.Is(err, impl.ErrActivityNotFound) {
		t.Fatalf("unknown activity error = %v, want ErrActivityNotFound", err)
	}
	if _, err := r.Submit(impl.AssessmentRequest{
		AssessmentID: "assess-x", ActivityID: "act-1", ActivityVersion: 1, Assessor: "a",
	}); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("version mismatch error = %v, want ErrVersionMismatch", err)
	}
	if _, err := r.Submit(impl.AssessmentRequest{
		AssessmentID: "assess-x", ActivityID: "act-1", ActivityVersion: 2, Assessor: " ",
	}); !errors.Is(err, impl.ErrInvalidAssessment) {
		t.Fatalf("blank assessor error = %v, want ErrInvalidAssessment", err)
	}
	if _, err := r.Submit(impl.AssessmentRequest{
		AssessmentID: " ", ActivityID: "act-1", ActivityVersion: 2, Assessor: "a",
	}); !errors.Is(err, impl.ErrInvalidAssessment) {
		t.Fatalf("blank assessment id error = %v, want ErrInvalidAssessment", err)
	}
}

func TestSubmitRejectsSecondActiveAssessment(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	if _, err := r.Submit(impl.AssessmentRequest{
		AssessmentID: "assess-2", ActivityID: "act-1", ActivityVersion: 1, Assessor: "assessor-2",
	}); !errors.Is(err, impl.ErrActiveAssessment) {
		t.Fatalf("second active error = %v, want ErrActiveAssessment", err)
	}
	mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "rejected",
	})
	mustSubmitAssessment(t, r, "assess-2", "act-1", 1)
	mustRegisterActivity(t, r, "act-2", 1, "low")
	if _, err := r.Submit(impl.AssessmentRequest{
		AssessmentID: "assess-1", ActivityID: "act-2", ActivityVersion: 1, Assessor: "assessor-3",
	}); !errors.Is(err, impl.ErrAssessmentExists) {
		t.Fatalf("duplicate assessment id error = %v, want ErrAssessmentExists", err)
	}
}

func TestDecisionValidationAndTerminalState(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "missing", Approver: "a", Outcome: "approved",
	}); !errors.Is(err, impl.ErrAssessmentNotFound) {
		t.Fatalf("unknown assessment error = %v, want ErrAssessmentNotFound", err)
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: " ", Outcome: "approved",
	}); !errors.Is(err, impl.ErrInvalidDecision) {
		t.Fatalf("blank approver error = %v, want ErrInvalidDecision", err)
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "a", Outcome: "maybe",
	}); !errors.Is(err, impl.ErrInvalidDecision) {
		t.Fatalf("bad outcome error = %v, want ErrInvalidDecision", err)
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "a", Outcome: "rejected",
		Conditions: []impl.PrivacyCondition{futureCondition("c1", time.Hour)},
	}); !errors.Is(err, impl.ErrInvalidDecision) {
		t.Fatalf("rejected with conditions error = %v, want ErrInvalidDecision", err)
	}
	decided := mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
	})
	if decided.State != impl.AssessmentApproved || decided.Approver != "approver-1" {
		t.Fatalf("decided assessment = %+v, want approved by approver-1", decided)
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-2", Outcome: "rejected",
	}); !errors.Is(err, impl.ErrAlreadyDecided) {
		t.Fatalf("second decision error = %v, want ErrAlreadyDecided", err)
	}
}

func TestApproveLowRiskWithoutConditions(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	assessment := mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
	})
	if assessment.State != impl.AssessmentApproved || !assessment.DecidedAt.Equal(privacyNow) {
		t.Fatalf("assessment = %+v, want approved at %v", assessment, privacyNow)
	}
	status, ok := r.Status("act-1")
	if !ok || status.State != impl.ActivityApproved || status.AssessmentID != "assess-1" {
		t.Fatalf("status = %+v/%v, want approved by assess-1", status, ok)
	}
	if !status.EffectiveUntil.IsZero() {
		t.Fatalf("effective until = %v, want zero for unconditional approval", status.EffectiveUntil)
	}
	for _, id := range r.ReassessDue() {
		if id == "act-1" {
			t.Fatal("approved activity still listed as due for reassessment")
		}
	}
}

func TestRejectMovesActivityToReassessment(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "medium")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	assessment := mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "rejected",
	})
	if assessment.State != impl.AssessmentRejected {
		t.Fatalf("assessment = %+v, want rejected", assessment)
	}
	status, ok := r.Status("act-1")
	if !ok || status.State != impl.ActivityReassessment {
		t.Fatalf("status = %+v/%v, want reassessment", status, ok)
	}
	due := r.ReassessDue()
	if len(due) != 1 || due[0] != "act-1" {
		t.Fatalf("due = %+v, want act-1", due)
	}
}

func TestHighRiskRequiresCondition(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "high")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
	}); !errors.Is(err, impl.ErrConditionsRequired) {
		t.Fatalf("high risk without condition error = %v, want ErrConditionsRequired", err)
	}
	expiry := privacyNow.Add(2 * time.Hour)
	assessment := mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
		Conditions: []impl.PrivacyCondition{{Code: "annual-review", ExpiresAt: expiry}},
	})
	if len(assessment.Conditions) != 1 || !assessment.Conditions[0].ExpiresAt.Equal(expiry) {
		t.Fatalf("conditions = %+v, want one expiring at %v", assessment.Conditions, expiry)
	}
	status, ok := r.Status("act-1")
	if !ok || status.State != impl.ActivityApproved {
		t.Fatalf("status = %+v/%v, want approved", status, ok)
	}
	if !status.EffectiveUntil.Equal(expiry) {
		t.Fatalf("effective until = %v, want %v", status.EffectiveUntil, expiry)
	}
}

func TestConditionValidationAndBudget(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "high")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
		Conditions: []impl.PrivacyCondition{futureCondition(" ", time.Hour)},
	}); !errors.Is(err, impl.ErrInvalidDecision) {
		t.Fatalf("blank condition code error = %v, want ErrInvalidDecision", err)
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
		Conditions: []impl.PrivacyCondition{
			futureCondition("c1", time.Hour),
			futureCondition("c1", 2*time.Hour),
		},
	}); !errors.Is(err, impl.ErrInvalidDecision) {
		t.Fatalf("duplicate condition code error = %v, want ErrInvalidDecision", err)
	}
	over := []impl.PrivacyCondition{
		futureCondition("c1", time.Hour),
		futureCondition("c2", time.Hour),
		futureCondition("c3", time.Hour),
		futureCondition("c4", time.Hour),
	}
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved", Conditions: over,
	}); !errors.Is(err, impl.ErrConditionBudget) {
		t.Fatalf("condition budget error = %v, want ErrConditionBudget", err)
	}
	mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
		Conditions: []impl.PrivacyCondition{futureCondition("c1", time.Hour)},
	})
}

func TestConditionExpiryMakesApprovalIneffective(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "high")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	expiry := privacyNow.Add(time.Hour)
	mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
		Conditions: []impl.PrivacyCondition{{Code: "c1", ExpiresAt: expiry}},
	})
	r.SetNow(expiry)
	status, ok := r.Status("act-1")
	if !ok || status.State != impl.ActivityExpired {
		t.Fatalf("status at expiry = %+v/%v, want expired", status, ok)
	}
	if got := r.ExpireConditions(); got != 1 {
		t.Fatalf("ExpireConditions = %d, want 1", got)
	}
	if got := r.ExpireConditions(); got != 0 {
		t.Fatalf("second ExpireConditions = %d, want 0", got)
	}
	assessment, ok := r.Assessment("assess-1")
	if !ok || assessment.State != impl.AssessmentExpired {
		t.Fatalf("assessment = %+v/%v, want expired", assessment, ok)
	}
	due := r.ReassessDue()
	if len(due) != 1 || due[0] != "act-1" {
		t.Fatalf("due after expiry = %+v, want act-1", due)
	}
}

func TestDecisionIsImmutable(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
	})
	if _, err := r.Decide(impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-2", Outcome: "rejected",
	}); !errors.Is(err, impl.ErrAlreadyDecided) {
		t.Fatalf("immutable decision error = %v, want ErrAlreadyDecided", err)
	}
	assessment, ok := r.Assessment("assess-1")
	if !ok || assessment.Approver != "approver-1" || assessment.Outcome != "approved" {
		t.Fatalf("assessment after retry = %+v/%v, want original approver and outcome", assessment, ok)
	}
}

func TestConcurrentDecideSingleWinner(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "low")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		outcome := "approved"
		if i%2 == 1 {
			outcome = "rejected"
		}
		wg.Add(1)
		go func(result string) {
			defer wg.Done()
			_, err := r.Decide(impl.DecisionRequest{
				AssessmentID: "assess-1", Approver: "approver-1", Outcome: result,
			})
			errs <- err
		}(outcome)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrAlreadyDecided):
		default:
			t.Fatalf("concurrent decide error = %v, want nil or ErrAlreadyDecided", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted decisions = %d, want exactly 1", accepted)
	}
	assessment, ok := r.Assessment("assess-1")
	if !ok || (assessment.State != impl.AssessmentApproved && assessment.State != impl.AssessmentRejected) {
		t.Fatalf("assessment after race = %+v/%v, want one terminal state", assessment, ok)
	}
}

func TestSnapshotRestorePreservesVersionsAndConditions(t *testing.T) {
	r := newPrivacyRegistry()
	mustRegisterActivity(t, r, "act-1", 1, "high")
	mustSubmitAssessment(t, r, "assess-1", "act-1", 1)
	expiry := privacyNow.Add(2 * time.Hour)
	mustDecideAssessment(t, r, impl.DecisionRequest{
		AssessmentID: "assess-1", Approver: "approver-1", Outcome: "approved",
		Conditions: []impl.PrivacyCondition{{Code: "c1", ExpiresAt: expiry}},
	})
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPrivacyRegistry()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	status, ok := restored.Status("act-1")
	if !ok || status.State != impl.ActivityApproved || !status.EffectiveUntil.Equal(expiry) {
		t.Fatalf("restored status = %+v/%v, want approved until %v", status, ok, expiry)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if status, ok := restored.Status("act-1"); !ok || status.State != impl.ActivityApproved {
		t.Fatalf("status after bad restore = %+v/%v, want approved", status, ok)
	}
	mustRegisterActivity(t, restored, "act-1", 2, "high")
	old, ok := restored.Assessment("assess-1")
	if !ok || old.State != impl.AssessmentSuperseded {
		t.Fatalf("old assessment after upgrade = %+v/%v, want superseded", old, ok)
	}
}
