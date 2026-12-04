package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-vuln-03"
)

var windowNow = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

func newWindow() *impl.ThreatIndicatorWindow {
	w := impl.NewThreatIndicatorWindow(impl.IndicatorConfig{
		MaxActive:                4,
		MaxMatchesPerObservation: 3,
		MaxHitsPerIndicator:      2,
		Retention:                24 * time.Hour,
	})
	w.SetNow(windowNow)
	return w
}

func domainIndicator(id string, revision int, value string, confidence int) impl.Indicator {
	return impl.Indicator{
		ID:         id,
		Revision:   revision,
		Kind:       "domain",
		Value:      value,
		Confidence: confidence,
		ValidFrom:  windowNow.Add(-time.Hour),
		ValidUntil: windowNow.Add(time.Hour),
	}
}

func domainObservation(value string) impl.Observation {
	return impl.Observation{
		Host:       "host-1",
		Tenant:     "tenant-a",
		Kind:       "domain",
		Value:      value,
		ObservedAt: windowNow,
	}
}

func mustRegister(t *testing.T, w *impl.ThreatIndicatorWindow, ind impl.Indicator) impl.IndicatorRecord {
	t.Helper()
	rec, err := w.Register(ind)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", ind.ID, err)
	}
	return rec
}

func TestRegisterRejectsBlankAndBadKind(t *testing.T) {
	w := newWindow()
	blankID := domainIndicator("", 1, "evil.example", 60)
	if _, err := w.Register(blankID); !errors.Is(err, impl.ErrInvalidIndicator) {
		t.Fatalf("blank id error = %v, want ErrInvalidIndicator", err)
	}
	blankValue := domainIndicator("ind-1", 1, "", 60)
	if _, err := w.Register(blankValue); !errors.Is(err, impl.ErrInvalidIndicator) {
		t.Fatalf("blank value error = %v, want ErrInvalidIndicator", err)
	}
	badKind := domainIndicator("ind-1", 1, "evil.example", 60)
	badKind.Kind = "url"
	if _, err := w.Register(badKind); !errors.Is(err, impl.ErrInvalidIndicator) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidIndicator", err)
	}
}

func TestRegisterRejectsBadConfidenceAndWindow(t *testing.T) {
	w := newWindow()
	low := domainIndicator("ind-1", 1, "evil.example", 0)
	if _, err := w.Register(low); !errors.Is(err, impl.ErrInvalidIndicator) {
		t.Fatalf("low confidence error = %v, want ErrInvalidIndicator", err)
	}
	high := domainIndicator("ind-1", 1, "evil.example", 101)
	if _, err := w.Register(high); !errors.Is(err, impl.ErrInvalidIndicator) {
		t.Fatalf("high confidence error = %v, want ErrInvalidIndicator", err)
	}
	emptyWindow := domainIndicator("ind-1", 1, "evil.example", 60)
	emptyWindow.ValidUntil = emptyWindow.ValidFrom
	if _, err := w.Register(emptyWindow); !errors.Is(err, impl.ErrInvalidIndicator) {
		t.Fatalf("empty window error = %v, want ErrInvalidIndicator", err)
	}
}

func TestRegisterRejectsStaleRevision(t *testing.T) {
	w := newWindow()
	mustRegister(t, w, domainIndicator("ind-1", 2, "evil.example", 60))
	if _, err := w.Register(domainIndicator("ind-1", 1, "evil.example", 60)); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("lower revision error = %v, want ErrRevisionStale", err)
	}
	if _, err := w.Register(domainIndicator("ind-1", 2, "evil.example", 60)); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("same revision error = %v, want ErrRevisionStale", err)
	}
}

func TestRegisterReplacesWithHigherRevision(t *testing.T) {
	w := newWindow()
	mustRegister(t, w, domainIndicator("ind-1", 1, "evil.example", 60))
	rec := mustRegister(t, w, domainIndicator("ind-1", 2, "evil.example", 80))
	if rec.Revision != 2 || rec.Confidence != 80 || rec.Status != impl.IndicatorActive {
		t.Fatalf("replacement record = %+v, want active revision 2 confidence 80", rec)
	}
	if got := w.ActiveCount(); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
	stored, ok := w.Lookup("ind-1")
	if !ok || stored.Revision != 2 || stored.Hits != 0 {
		t.Fatalf("lookup after replacement = %+v, %v; want revision 2 with zero hits", stored, ok)
	}
}

func TestRegisterRespectsActiveLimit(t *testing.T) {
	w := impl.NewThreatIndicatorWindow(impl.IndicatorConfig{
		MaxActive:                1,
		MaxMatchesPerObservation: 3,
		MaxHitsPerIndicator:      2,
		Retention:                24 * time.Hour,
	})
	w.SetNow(windowNow)
	mustRegister(t, w, domainIndicator("ind-1", 1, "evil.example", 60))
	if _, err := w.Register(domainIndicator("ind-2", 1, "other.example", 60)); !errors.Is(err, impl.ErrIndicatorLimit) {
		t.Fatalf("active limit error = %v, want ErrIndicatorLimit", err)
	}
}

func TestWithdrawStopsMatching(t *testing.T) {
	w := newWindow()
	mustRegister(t, w, domainIndicator("ind-1", 1, "evil.example", 60))
	if err := w.Withdraw("ind-1", 1); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	rec, ok := w.Lookup("ind-1")
	if !ok || rec.Status != impl.IndicatorWithdrawn {
		t.Fatalf("withdrawn record = %+v, %v; want withdrawn", rec, ok)
	}
	matches, err := w.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("Match after withdraw failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("matches after withdraw = %d, want 0", len(matches))
	}
	if err := w.Withdraw("ind-1", 1); !errors.Is(err, impl.ErrAlreadyWithdrawn) {
		t.Fatalf("second withdraw error = %v, want ErrAlreadyWithdrawn", err)
	}
}

func TestWithdrawRejectsStaleRevision(t *testing.T) {
	w := newWindow()
	mustRegister(t, w, domainIndicator("ind-1", 2, "evil.example", 60))
	if err := w.Withdraw("ind-1", 1); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("stale withdraw error = %v, want ErrRevisionStale", err)
	}
}

func TestMatchRespectsHostScope(t *testing.T) {
	w := newWindow()
	ind := domainIndicator("ind-1", 1, "evil.example", 60)
	ind.Hosts = []string{"host-1"}
	mustRegister(t, w, ind)
	matches, err := w.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("Match(host-1) failed: %v", err)
	}
	if len(matches) != 1 || matches[0].IndicatorID != "ind-1" {
		t.Fatalf("host-1 matches = %+v, want one ind-1", matches)
	}
	elsewhere := domainObservation("evil.example")
	elsewhere.Host = "host-9"
	matches, err = w.Match(elsewhere)
	if err != nil {
		t.Fatalf("Match(host-9) failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("host-9 matches = %d, want 0", len(matches))
	}
}

func TestMatchRespectsTenantScope(t *testing.T) {
	w := newWindow()
	ind := domainIndicator("ind-1", 1, "evil.example", 60)
	ind.Tenant = "tenant-a"
	mustRegister(t, w, ind)
	matches, err := w.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("Match(tenant-a) failed: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("tenant-a matches = %d, want 1", len(matches))
	}
	other := domainObservation("evil.example")
	other.Tenant = "tenant-b"
	matches, err = w.Match(other)
	if err != nil {
		t.Fatalf("Match(tenant-b) failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("tenant-b matches = %d, want 0", len(matches))
	}
}

func TestMatchRejectsInvalidObservation(t *testing.T) {
	w := newWindow()
	cases := []impl.Observation{
		{Host: "", Tenant: "tenant-a", Kind: "domain", Value: "evil.example", ObservedAt: windowNow},
		{Host: "host-1", Tenant: "", Kind: "domain", Value: "evil.example", ObservedAt: windowNow},
		{Host: "host-1", Tenant: "tenant-a", Kind: "url", Value: "evil.example", ObservedAt: windowNow},
		{Host: "host-1", Tenant: "tenant-a", Kind: "domain", Value: "", ObservedAt: windowNow},
		{Host: "host-1", Tenant: "tenant-a", Kind: "domain", Value: "evil.example"},
	}
	for i, obs := range cases {
		if _, err := w.Match(obs); !errors.Is(err, impl.ErrInvalidObservation) {
			t.Fatalf("case %d error = %v, want ErrInvalidObservation", i, err)
		}
	}
}

func TestMatchOrdersByConfidenceAndCaps(t *testing.T) {
	w := impl.NewThreatIndicatorWindow(impl.IndicatorConfig{
		MaxActive:                4,
		MaxMatchesPerObservation: 2,
		MaxHitsPerIndicator:      2,
		Retention:                24 * time.Hour,
	})
	w.SetNow(windowNow)
	mustRegister(t, w, domainIndicator("ind-low", 1, "evil.example", 50))
	mustRegister(t, w, domainIndicator("ind-high", 1, "evil.example", 90))
	mustRegister(t, w, domainIndicator("ind-mid", 1, "evil.example", 70))
	matches, err := w.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("match count = %d, want 2", len(matches))
	}
	if matches[0].IndicatorID != "ind-high" || matches[1].IndicatorID != "ind-mid" {
		t.Fatalf("match order = %q, %q; want ind-high, ind-mid", matches[0].IndicatorID, matches[1].IndicatorID)
	}
	if got := w.Stats().Truncated; got != 1 {
		t.Fatalf("truncated = %d, want 1", got)
	}
}

func TestMatchHitCap(t *testing.T) {
	w := impl.NewThreatIndicatorWindow(impl.IndicatorConfig{
		MaxActive:                4,
		MaxMatchesPerObservation: 3,
		MaxHitsPerIndicator:      2,
		Retention:                24 * time.Hour,
	})
	w.SetNow(windowNow)
	mustRegister(t, w, domainIndicator("ind-1", 1, "evil.example", 60))
	for i := 0; i < 2; i++ {
		matches, err := w.Match(domainObservation("evil.example"))
		if err != nil {
			t.Fatalf("Match %d failed: %v", i, err)
		}
		if len(matches) != 1 {
			t.Fatalf("Match %d returned %d matches, want 1", i, len(matches))
		}
	}
	matches, err := w.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("Match after cap failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("Match after cap returned %d matches, want 0", len(matches))
	}
	if got := w.MatchCount("ind-1"); got != 2 {
		t.Fatalf("match count = %d, want 2", got)
	}
}

func TestSuppressionBlocksMatch(t *testing.T) {
	w := newWindow()
	mustRegister(t, w, domainIndicator("ind-1", 1, "evil.example", 60))
	if err := w.Suppress(impl.Suppression{
		Host:      "host-1",
		Kind:      "domain",
		Reason:    "lab range",
		ExpiresAt: windowNow.Add(time.Hour),
	}); err != nil {
		t.Fatalf("Suppress failed: %v", err)
	}
	matches, err := w.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("Match suppressed failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("suppressed matches = %d, want 0", len(matches))
	}
	elsewhere := domainObservation("evil.example")
	elsewhere.Host = "host-2"
	matches, err = w.Match(elsewhere)
	if err != nil {
		t.Fatalf("Match elsewhere failed: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("unsuppressed matches = %d, want 1", len(matches))
	}
	if got := w.SuppressionCount(); got != 1 {
		t.Fatalf("suppression count = %d, want 1", got)
	}
}

func TestConcurrentRegisterSingleRevision(t *testing.T) {
	w := newWindow()
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Register(domainIndicator("ind-race", 1, "evil.example", 60))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrRevisionStale):
		default:
			t.Fatalf("concurrent register error = %v, want nil or ErrRevisionStale", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted registrations = %d, want exactly 1", accepted)
	}
	if got := w.ActiveCount(); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	w := newWindow()
	mustRegister(t, w, domainIndicator("ind-1", 2, "evil.example", 60))
	if _, err := w.Match(domainObservation("evil.example")); err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if err := w.Suppress(impl.Suppression{Host: "host-1", ExpiresAt: windowNow.Add(time.Hour), Reason: "range"}); err != nil {
		t.Fatalf("Suppress failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWindow()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	rec, ok := restored.Lookup("ind-1")
	if !ok || rec.Revision != 2 || rec.Hits != 1 {
		t.Fatalf("restored record = %+v, %v; want revision 2 with one hit", rec, ok)
	}
	matches, err := restored.Match(domainObservation("evil.example"))
	if err != nil {
		t.Fatalf("restored Match failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("restored matches = %d, want 0 because suppression is preserved", len(matches))
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.ActiveCount(); got != 1 {
		t.Fatalf("active count after bad restore = %d, want 1", got)
	}
}
