package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-net-04"
)

func sctConfig() impl.SctConfig {
	return impl.SctConfig{
		MinScts:        2,
		MinOperators:   2,
		MaxLogs:        4,
		MaxSctsPerCert: 3,
	}
}

func newSctGuard(cfg impl.SctConfig) *impl.SctPolicyGuard {
	return impl.NewSctPolicyGuard(cfg)
}

func mustLog(t *testing.T, g *impl.SctPolicyGuard, logID, operator string) {
	t.Helper()
	if _, err := g.RegisterLog(logID, operator); err != nil {
		t.Fatalf("RegisterLog(%q) failed: %v", logID, err)
	}
}

func mustSct(t *testing.T, g *impl.SctPolicyGuard, certID, logID string, timestamp int64) {
	t.Helper()
	err := g.Submit(certID, impl.SignedCertificateTimestamp{
		LogID:     logID,
		Timestamp: timestamp,
		Signature: "valid",
	})
	if err != nil {
		t.Fatalf("Submit(%q,%q,%d) failed: %v", certID, logID, timestamp, err)
	}
}

func TestConfigValidationRejectsImpossiblePolicy(t *testing.T) {
	cases := []impl.SctConfig{
		{MinScts: 0, MinOperators: 1, MaxLogs: 4, MaxSctsPerCert: 3},
		{MinScts: 2, MinOperators: 0, MaxLogs: 4, MaxSctsPerCert: 3},
		{MinScts: 2, MinOperators: 3, MaxLogs: 4, MaxSctsPerCert: 3},
		{MinScts: 3, MinOperators: 2, MaxLogs: 4, MaxSctsPerCert: 2},
		{MinScts: 3, MinOperators: 2, MaxLogs: 2, MaxSctsPerCert: 3},
	}
	for i, cfg := range cases {
		g := newSctGuard(cfg)
		if _, err := g.RegisterLog("log-a", "operator-a"); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestRegisterLogValidationAndLimit(t *testing.T) {
	g := newSctGuard(sctConfig())
	if _, err := g.RegisterLog("", "operator-a"); !errors.Is(err, impl.ErrInvalidLog) {
		t.Fatalf("blank log error = %v, want ErrInvalidLog", err)
	}
	if _, err := g.RegisterLog("log-a", " "); !errors.Is(err, impl.ErrInvalidLog) {
		t.Fatalf("blank operator error = %v, want ErrInvalidLog", err)
	}
	record, err := g.RegisterLog("log-a", "operator-a")
	if err != nil {
		t.Fatalf("RegisterLog failed: %v", err)
	}
	if record.LogID != "log-a" || record.Operator != "operator-a" || record.RevokedAtTick != 0 {
		t.Fatalf("record = %+v, want active log-a", record)
	}
	if _, err := g.RegisterLog("log-a", "operator-b"); !errors.Is(err, impl.ErrLogExists) {
		t.Fatalf("duplicate log error = %v, want ErrLogExists", err)
	}
	cfg := sctConfig()
	cfg.MaxLogs = 2
	limited := newSctGuard(cfg)
	mustLog(t, limited, "log-a", "operator-a")
	mustLog(t, limited, "log-b", "operator-b")
	if _, err := limited.RegisterLog("log-c", "operator-c"); !errors.Is(err, impl.ErrLogLimit) {
		t.Fatalf("third log error = %v, want ErrLogLimit", err)
	}
}

func TestRevokeLogLifecycle(t *testing.T) {
	g := newSctGuard(sctConfig())
	if _, err := g.RevokeLog("missing", 150); !errors.Is(err, impl.ErrLogNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrLogNotFound", err)
	}
	mustLog(t, g, "log-a", "operator-a")
	if _, err := g.RevokeLog("log-a", 0); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("zero tick error = %v, want ErrInvalidTick", err)
	}
	record, err := g.RevokeLog("log-a", 150)
	if err != nil {
		t.Fatalf("RevokeLog failed: %v", err)
	}
	if record.RevokedAtTick != 150 {
		t.Fatalf("revoked tick = %d, want 150", record.RevokedAtTick)
	}
	if _, err := g.RevokeLog("log-a", 160); !errors.Is(err, impl.ErrLogRevoked) {
		t.Fatalf("second revoke error = %v, want ErrLogRevoked", err)
	}
	stored, ok := g.LogOf("log-a")
	if !ok || stored.RevokedAtTick != 150 {
		t.Fatalf("stored log = %+v/%v, want revoked at 150", stored, ok)
	}
}

func TestSubmitValidation(t *testing.T) {
	g := newSctGuard(sctConfig())
	mustLog(t, g, "log-a", "operator-a")
	if err := g.Submit("", impl.SignedCertificateTimestamp{LogID: "log-a", Timestamp: 100, Signature: "valid"}); !errors.Is(err, impl.ErrInvalidCert) {
		t.Fatalf("blank cert error = %v, want ErrInvalidCert", err)
	}
	if err := g.Submit("cert-x", impl.SignedCertificateTimestamp{LogID: "log-missing", Timestamp: 100, Signature: "valid"}); !errors.Is(err, impl.ErrUnknownLog) {
		t.Fatalf("unknown log error = %v, want ErrUnknownLog", err)
	}
	if err := g.Submit("cert-x", impl.SignedCertificateTimestamp{LogID: "log-a", Timestamp: 100, Signature: "invalid"}); !errors.Is(err, impl.ErrInvalidSignature) {
		t.Fatalf("invalid signature error = %v, want ErrInvalidSignature", err)
	}
	if err := g.Submit("cert-x", impl.SignedCertificateTimestamp{LogID: "log-a", Timestamp: -1, Signature: "valid"}); !errors.Is(err, impl.ErrInvalidTimestamp) {
		t.Fatalf("negative timestamp error = %v, want ErrInvalidTimestamp", err)
	}
	if count := g.Count("cert-x"); count != 0 {
		t.Fatalf("count after rejected submits = %d, want 0", count)
	}
}

func TestSubmitRejectsDuplicatesAndCertificateLimit(t *testing.T) {
	cfg := sctConfig()
	cfg.MaxSctsPerCert = 2
	cfg.MinOperators = 1
	g := newSctGuard(cfg)
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	mustLog(t, g, "log-c", "operator-c")
	mustSct(t, g, "cert-x", "log-a", 100)
	mustSct(t, g, "cert-x", "log-b", 100)
	if err := g.Submit("cert-x", impl.SignedCertificateTimestamp{LogID: "log-a", Timestamp: 120, Signature: "valid"}); !errors.Is(err, impl.ErrDuplicateSct) {
		t.Fatalf("duplicate error = %v, want ErrDuplicateSct", err)
	}
	if err := g.Submit("cert-x", impl.SignedCertificateTimestamp{LogID: "log-c", Timestamp: 100, Signature: "valid"}); !errors.Is(err, impl.ErrSctLimit) {
		t.Fatalf("over limit error = %v, want ErrSctLimit", err)
	}
	if count := g.Count("cert-x"); count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
}

func TestEvaluateRejectsUnknownCertificateAndBadRequest(t *testing.T) {
	g := newSctGuard(sctConfig())
	if _, err := g.Evaluate("", 200, 300); !errors.Is(err, impl.ErrInvalidCert) {
		t.Fatalf("blank cert error = %v, want ErrInvalidCert", err)
	}
	if _, err := g.Evaluate("cert-missing", 200, 300); !errors.Is(err, impl.ErrCertNotFound) {
		t.Fatalf("missing cert error = %v, want ErrCertNotFound", err)
	}
	mustLog(t, g, "log-a", "operator-a")
	mustSct(t, g, "cert-x", "log-a", 100)
	if _, err := g.Evaluate("cert-x", -1, 300); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative now error = %v, want ErrInvalidRequest", err)
	}
}

func TestEvaluateAcceptsCertificateMeetingPolicy(t *testing.T) {
	g := newSctGuard(sctConfig())
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	mustSct(t, g, "cert-x", "log-a", 100)
	mustSct(t, g, "cert-x", "log-b", 120)
	verdict, err := g.Evaluate("cert-x", 200, 300)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !verdict.Valid || verdict.ValidSctCount != 2 || verdict.OperatorCount != 2 {
		t.Fatalf("verdict = %+v, want valid with 2 scts from 2 operators", verdict)
	}
	if len(verdict.Reasons) != 0 {
		t.Fatalf("reasons = %v, want none", verdict.Reasons)
	}
}

func TestEvaluateReportsInsufficientScts(t *testing.T) {
	cfg := sctConfig()
	cfg.MinOperators = 1
	g := newSctGuard(cfg)
	mustLog(t, g, "log-a", "operator-a")
	mustSct(t, g, "cert-x", "log-a", 100)
	verdict, err := g.Evaluate("cert-x", 200, 300)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Valid || verdict.ValidSctCount != 1 {
		t.Fatalf("verdict = %+v, want invalid with 1 sct", verdict)
	}
	if !reflect.DeepEqual(verdict.Reasons, []string{impl.ReasonInsufficientScts}) {
		t.Fatalf("reasons = %v, want [insufficient_scts]", verdict.Reasons)
	}
}

func TestEvaluateReportsOperatorDiversity(t *testing.T) {
	g := newSctGuard(sctConfig())
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-c", "operator-a")
	mustSct(t, g, "cert-x", "log-a", 100)
	mustSct(t, g, "cert-x", "log-c", 100)
	verdict, err := g.Evaluate("cert-x", 200, 300)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Valid || verdict.OperatorCount != 1 {
		t.Fatalf("verdict = %+v, want invalid with one operator", verdict)
	}
	if !reflect.DeepEqual(verdict.Reasons, []string{impl.ReasonInsufficientOperators}) {
		t.Fatalf("reasons = %v, want [insufficient_operators]", verdict.Reasons)
	}
}

func TestEvaluateExcludesFutureTimestamp(t *testing.T) {
	cfg := sctConfig()
	cfg.MinOperators = 1
	g := newSctGuard(cfg)
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	mustSct(t, g, "cert-x", "log-a", 250)
	mustSct(t, g, "cert-x", "log-b", 100)
	verdict, err := g.Evaluate("cert-x", 200, 300)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Valid || verdict.ValidSctCount != 1 {
		t.Fatalf("verdict = %+v, want invalid with 1 counted sct", verdict)
	}
	want := []string{impl.ReasonFutureTimestamp, impl.ReasonInsufficientScts}
	if !reflect.DeepEqual(verdict.Reasons, want) {
		t.Fatalf("reasons = %v, want %v", verdict.Reasons, want)
	}
}

func TestEvaluateExcludesTimestampAfterExpiry(t *testing.T) {
	cfg := sctConfig()
	cfg.MinOperators = 1
	g := newSctGuard(cfg)
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	mustSct(t, g, "cert-x", "log-a", 350)
	mustSct(t, g, "cert-x", "log-b", 100)
	verdict, err := g.Evaluate("cert-x", 400, 300)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Valid || verdict.ValidSctCount != 1 {
		t.Fatalf("verdict = %+v, want invalid with 1 counted sct", verdict)
	}
	want := []string{impl.ReasonAfterExpiry, impl.ReasonInsufficientScts}
	if !reflect.DeepEqual(verdict.Reasons, want) {
		t.Fatalf("reasons = %v, want %v", verdict.Reasons, want)
	}
}

func TestRevokedLogKeepsEarlierTimestamps(t *testing.T) {
	cfg := sctConfig()
	cfg.MinOperators = 1
	g := newSctGuard(cfg)
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	if _, err := g.RevokeLog("log-a", 150); err != nil {
		t.Fatalf("RevokeLog failed: %v", err)
	}
	mustSct(t, g, "cert-late", "log-a", 151)
	mustSct(t, g, "cert-late", "log-b", 100)
	late, err := g.Evaluate("cert-late", 200, 300)
	if err != nil {
		t.Fatalf("Evaluate(late) failed: %v", err)
	}
	if late.Valid || late.ValidSctCount != 1 {
		t.Fatalf("late verdict = %+v, want invalid with 1 counted sct", late)
	}
	want := []string{impl.ReasonInsufficientScts, impl.ReasonRevokedLog}
	if !reflect.DeepEqual(late.Reasons, want) {
		t.Fatalf("late reasons = %v, want %v", late.Reasons, want)
	}
	mustSct(t, g, "cert-early", "log-a", 149)
	mustSct(t, g, "cert-early", "log-b", 100)
	early, err := g.Evaluate("cert-early", 200, 300)
	if err != nil {
		t.Fatalf("Evaluate(early) failed: %v", err)
	}
	if !early.Valid || early.ValidSctCount != 2 {
		t.Fatalf("early verdict = %+v, want valid with 2 scts", early)
	}
}

func TestConcurrentSubmitStoresSingleTimestamp(t *testing.T) {
	g := newSctGuard(sctConfig())
	mustLog(t, g, "log-a", "operator-a")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.Submit("cert-x", impl.SignedCertificateTimestamp{
				LogID:     "log-a",
				Timestamp: 100,
				Signature: "valid",
			})
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrDuplicateSct):
		default:
			t.Fatalf("concurrent submit error = %v, want ErrDuplicateSct", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted submissions = %d, want exactly 1", accepted)
	}
	if count := g.Count("cert-x"); count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}

func TestSnapshotRestoreKeepsLogsAndTimestamps(t *testing.T) {
	g := newSctGuard(sctConfig())
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	if _, err := g.RevokeLog("log-b", 150); err != nil {
		t.Fatalf("RevokeLog failed: %v", err)
	}
	mustSct(t, g, "cert-x", "log-a", 100)
	mustSct(t, g, "cert-x", "log-b", 100)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSctGuard(sctConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	verdict, err := restored.Evaluate("cert-x", 200, 300)
	if err != nil {
		t.Fatalf("restored Evaluate failed: %v", err)
	}
	if !verdict.Valid || verdict.ValidSctCount != 2 {
		t.Fatalf("restored verdict = %+v, want valid with 2 scts", verdict)
	}
	logRecord, ok := restored.LogOf("log-b")
	if !ok || logRecord.RevokedAtTick != 150 {
		t.Fatalf("restored log = %+v/%v, want revoked at 150", logRecord, ok)
	}
	if err := restored.Submit("cert-x", impl.SignedCertificateTimestamp{LogID: "log-a", Timestamp: 130, Signature: "valid"}); !errors.Is(err, impl.ErrDuplicateSct) {
		t.Fatalf("duplicate after restore error = %v, want ErrDuplicateSct", err)
	}
	if count := restored.LogCount(); count != 2 {
		t.Fatalf("log count = %d, want 2", count)
	}
	if count := restored.RevokedLogCount(); count != 1 {
		t.Fatalf("revoked log count = %d, want 1", count)
	}
	if count := restored.CertCount(); count != 1 {
		t.Fatalf("cert count = %d, want 1", count)
	}
	if !reflect.DeepEqual(restored.Config(), sctConfig()) {
		t.Fatalf("config = %+v, want %+v", restored.Config(), sctConfig())
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	g := newSctGuard(sctConfig())
	mustLog(t, g, "log-a", "operator-a")
	mustLog(t, g, "log-b", "operator-b")
	mustSct(t, g, "cert-x", "log-a", 100)
	mustSct(t, g, "cert-x", "log-b", 100)
	if err := g.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if count := g.Count("cert-x"); count != 2 {
		t.Fatalf("count after bad restore = %d, want 2", count)
	}
	if count := g.LogCount(); count != 2 {
		t.Fatalf("log count after bad restore = %d, want 2", count)
	}
	verdict, err := g.Evaluate("cert-x", 200, 300)
	if err != nil || !verdict.Valid {
		t.Fatalf("evaluate after bad restore = %+v/%v, want valid", verdict, err)
	}
}
