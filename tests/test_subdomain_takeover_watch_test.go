package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-vuln-08"
)

var watchNow = time.Date(2026, 6, 5, 8, 45, 0, 0, time.UTC)

func newWatch() *impl.SubdomainTakeoverWatch {
	w := impl.NewSubdomainTakeoverWatch(impl.WatchConfig{MaxClaimWindow: 24 * time.Hour})
	w.SetNow(watchNow)
	return w
}

func claimableProvider(suffix, fingerprint string) impl.ProviderProfile {
	return impl.ProviderProfile{Suffix: suffix, Claimable: true, Fingerprint: fingerprint, Active: true}
}

func mustProvider(t *testing.T, w *impl.SubdomainTakeoverWatch, p impl.ProviderProfile) {
	t.Helper()
	if err := w.RegisterProvider(p); err != nil {
		t.Fatalf("RegisterProvider(%q) failed: %v", p.Suffix, err)
	}
}

func observation(name string, round uint64, cname, address string, status int, body string) impl.DNSObservation {
	return impl.DNSObservation{
		Name:            name,
		Round:           round,
		CNAME:           cname,
		Address:         address,
		HTTPStatus:      status,
		BodyFingerprint: body,
	}
}

func mustObserve(t *testing.T, w *impl.SubdomainTakeoverWatch, obs impl.DNSObservation) impl.Finding {
	t.Helper()
	finding, err := w.Observe(obs)
	if err != nil {
		t.Fatalf("Observe(%q, round %d) failed: %v", obs.Name, obs.Round, err)
	}
	return finding
}

func TestRegisterProviderValidationAndDuplicate(t *testing.T) {
	w := newWatch()
	if err := w.RegisterProvider(impl.ProviderProfile{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank suffix error = %v, want ErrInvalidRequest", err)
	}
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	if err := w.RegisterProvider(claimableProvider("CDN.EXAMPLE.", "other")); !errors.Is(err, impl.ErrProviderExists) {
		t.Fatalf("duplicate suffix error = %v, want ErrProviderExists", err)
	}
}

func TestProviderLongestSuffixWins(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	mustProvider(t, w, claimableProvider("edge.cdn.example", "edge-missing"))
	edge := mustObserve(t, w, observation("a.edge.cdn.example", 1, "x.edge.cdn.example", "", 404, "edge-missing"))
	if edge.Provider != "edge.cdn.example" {
		t.Fatalf("provider = %q, want edge.cdn.example", edge.Provider)
	}
	if edge.Status != impl.FindingDangling {
		t.Fatalf("status = %q, want dangling", edge.Status)
	}
	base := mustObserve(t, w, observation("b.cdn.example", 1, "x.cdn.example", "", 404, "no-such-app"))
	if base.Provider != "cdn.example" {
		t.Fatalf("provider = %q, want cdn.example", base.Provider)
	}
}

func TestClaimTargetValidationAndExtension(t *testing.T) {
	w := newWatch()
	if err := w.ClaimTarget(" ", watchNow.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	if err := w.ClaimTarget("vendor.example", watchNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expired claim error = %v, want ErrInvalidRequest", err)
	}
	if err := w.ClaimTarget("vendor.example", watchNow.Add(25*time.Hour)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("claim beyond window error = %v, want ErrInvalidRequest", err)
	}
	if err := w.ClaimTarget("vendor.example", watchNow.Add(time.Hour)); err != nil {
		t.Fatalf("ClaimTarget failed: %v", err)
	}
	if err := w.ClaimTarget("vendor.example", watchNow.Add(30*time.Minute)); !errors.Is(err, impl.ErrClaimShortened) {
		t.Fatalf("shortened claim error = %v, want ErrClaimShortened", err)
	}
	if err := w.ClaimTarget("vendor.example", watchNow.Add(2*time.Hour)); err != nil {
		t.Fatalf("extended claim failed: %v", err)
	}
}

func TestObserveRejectsBlankAndZeroRound(t *testing.T) {
	w := newWatch()
	if _, err := w.Observe(observation("", 1, "", "", 0, "")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Observe(observation("a.example", 0, "", "", 0, "")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero round error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := w.Inspect("a.example"); ok {
		t.Fatal("Inspect after rejected observations = found, want missing")
	}
}

func TestObserveNoCNAMEIsSafe(t *testing.T) {
	w := newWatch()
	finding := mustObserve(t, w, observation("www.example", 1, "", "192.0.2.10", 200, ""))
	if finding.Status != impl.FindingSafe || finding.Severity != impl.SeverityNone {
		t.Fatalf("finding = %+v, want safe/none", finding)
	}
	if finding.EvidenceDigest == "" {
		t.Fatal("evidence digest is empty")
	}
	if got := w.FindingCount(impl.FindingSafe); got != 1 {
		t.Fatalf("safe count = %d, want 1", got)
	}
}

func TestObserveOwnedTargetIsSafe(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	if err := w.ClaimTarget("vendor.example", watchNow.Add(time.Hour)); err != nil {
		t.Fatalf("ClaimTarget failed: %v", err)
	}
	owned := mustObserve(t, w, observation("app.vendor.example", 1, "old.vendor.example", "", 404, "no-such-app"))
	if owned.Status != impl.FindingSafe {
		t.Fatalf("owned target status = %q, want safe", owned.Status)
	}
}

func TestObserveUnknownOrInactiveProviderIsUnknown(t *testing.T) {
	w := newWatch()
	unknown := mustObserve(t, w, observation("a.unknown.example", 1, "x.unknown.example", "", 404, ""))
	if unknown.Status != impl.FindingUnknown {
		t.Fatalf("unknown provider status = %q, want unknown", unknown.Status)
	}
	mustProvider(t, w, impl.ProviderProfile{Suffix: "idle.example", Claimable: true, Fingerprint: "gone", Active: false})
	inactive := mustObserve(t, w, observation("b.idle.example", 1, "x.idle.example", "", 404, "gone"))
	if inactive.Status != impl.FindingUnknown {
		t.Fatalf("inactive provider status = %q, want unknown", inactive.Status)
	}
}

func TestObserveNonClaimableProviderIsSafe(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, impl.ProviderProfile{Suffix: "managed.example", Claimable: false, Fingerprint: "gone", Active: true})
	finding := mustObserve(t, w, observation("a.managed.example", 1, "x.managed.example", "", 404, "gone"))
	if finding.Status != impl.FindingSafe {
		t.Fatalf("non-claimable status = %q, want safe", finding.Status)
	}
}

func TestObserveClaimableFingerprintIsDangling(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	finding := mustObserve(t, w, observation("a.cdn.example", 1, "x.cdn.example", "", 404, "no-such-app"))
	if finding.Status != impl.FindingDangling || finding.Severity != impl.SeverityMedium {
		t.Fatalf("finding = %+v, want dangling/medium", finding)
	}
	if finding.Target != "x.cdn.example" || finding.Provider != "cdn.example" {
		t.Fatalf("finding target/provider = %+v, want x.cdn.example/cdn.example", finding)
	}
	if got := w.FindingCount(impl.FindingDangling); got != 1 {
		t.Fatalf("dangling count = %d, want 1", got)
	}
}

func TestObserveClaimableServingIsTakeover(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	finding := mustObserve(t, w, observation("a.cdn.example", 1, "x.cdn.example", "203.0.113.9", 200, "attacker-page"))
	if finding.Status != impl.FindingTakeover || finding.Severity != impl.SeverityHigh {
		t.Fatalf("finding = %+v, want takeover/high", finding)
	}
}

func TestObserveKeepsDigestStableForSameEvidence(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	first := mustObserve(t, w, observation("a.cdn.example", 1, "x.cdn.example", "", 404, "no-such-app"))
	second := mustObserve(t, w, observation("a.cdn.example", 2, "x.cdn.example", "", 404, "no-such-app"))
	if first.EvidenceDigest == "" || first.EvidenceDigest != second.EvidenceDigest {
		t.Fatalf("digest first/second = %q/%q, want equal non-empty", first.EvidenceDigest, second.EvidenceDigest)
	}
	third := mustObserve(t, w, observation("a.cdn.example", 3, "x.cdn.example", "203.0.113.9", 200, "attacker-page"))
	if third.EvidenceDigest == first.EvidenceDigest {
		t.Fatal("digest did not change after evidence changed")
	}
}

func TestAcknowledgeAndRelease(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	mustObserve(t, w, observation("a.cdn.example", 1, "x.cdn.example", "203.0.113.9", 200, "attacker-page"))
	changed, err := w.Acknowledge("a.cdn.example", watchNow.Add(time.Hour))
	if err != nil || !changed {
		t.Fatalf("Acknowledge = %v, %v; want true, nil", changed, err)
	}
	finding, _ := w.Inspect("a.cdn.example")
	if !finding.Acknowledged || !finding.AckExpiresAt.Equal(watchNow.Add(time.Hour)) {
		t.Fatalf("finding = %+v, want acknowledged for one hour", finding)
	}
	changed, err = w.Acknowledge("a.cdn.example", watchNow.Add(30*time.Minute))
	if err != nil || changed {
		t.Fatalf("shorter ack = %v, %v; want false, nil", changed, err)
	}
	changed, err = w.Acknowledge("a.cdn.example", watchNow.Add(2*time.Hour))
	if err != nil || !changed {
		t.Fatalf("extended ack = %v, %v; want true, nil", changed, err)
	}
	mustObserve(t, w, observation("a.cdn.example", 2, "x.cdn.example", "203.0.113.9", 200, "attacker-page-v2"))
	finding, _ = w.Inspect("a.cdn.example")
	if !finding.Acknowledged {
		t.Fatal("acknowledgement lost after same-status observation")
	}
	if !w.ReleaseAck("a.cdn.example") {
		t.Fatal("ReleaseAck = false, want true")
	}
	if w.ReleaseAck("a.cdn.example") {
		t.Fatal("second ReleaseAck = true, want false")
	}
	if _, err := w.Acknowledge("missing.example", watchNow.Add(time.Hour)); !errors.Is(err, impl.ErrNotActionable) {
		t.Fatalf("missing finding ack error = %v, want ErrNotActionable", err)
	}
}

func TestSweepExpiredClearsClaimsAndAcks(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	if err := w.ClaimTarget("vendor.example", watchNow.Add(30*time.Minute)); err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	mustObserve(t, w, observation("shop.vendor.example", 1, "old.vendor.example", "", 404, "no-such-app"))
	mustObserve(t, w, observation("a.cdn.example", 1, "x.cdn.example", "203.0.113.9", 200, "attacker-page"))
	if _, err := w.Acknowledge("a.cdn.example", watchNow.Add(20*time.Minute)); err != nil {
		t.Fatalf("ack failed: %v", err)
	}
	w.SetNow(watchNow.Add(31 * time.Minute))
	if got := w.SweepExpired(); got != 2 {
		t.Fatalf("SweepExpired = %d, want 2", got)
	}
	finding, _ := w.Inspect("a.cdn.example")
	if finding.Acknowledged {
		t.Fatal("acknowledgement survived sweep")
	}
	next := mustObserve(t, w, observation("shop.vendor.example", 2, "old.vendor.example", "", 404, "no-such-app"))
	if next.Status != impl.FindingUnknown {
		t.Fatalf("observation after claim expiry = %q, want unknown", next.Status)
	}
}

func TestConcurrentSameRoundObservation(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	mustObserve(t, w, observation("a.cdn.example", 1, "x.cdn.example", "", 404, "no-such-app"))
	const workers = 12
	var wg sync.WaitGroup
	digests := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			addr := ""
			status := 404
			body := "no-such-app"
			if idx%2 == 0 {
				addr = "203.0.113.9"
				status = 200
				body = "attacker-page"
			}
			finding, err := w.Observe(observation("a.cdn.example", 2, "x.cdn.example", addr, status, body))
			if err != nil {
				digests <- "error:" + err.Error()
				return
			}
			digests <- finding.EvidenceDigest
		}(i)
	}
	wg.Wait()
	close(digests)
	final, ok := w.Inspect("a.cdn.example")
	if !ok {
		t.Fatal("finding missing after concurrent observations")
	}
	for digest := range digests {
		if digest != final.EvidenceDigest {
			t.Fatalf("worker digest = %q, final = %q; want all equal", digest, final.EvidenceDigest)
		}
	}
	if final.Round != 2 {
		t.Fatalf("final round = %d, want 2", final.Round)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	w := newWatch()
	mustProvider(t, w, claimableProvider("cdn.example", "no-such-app"))
	if err := w.ClaimTarget("vendor.example", watchNow.Add(time.Hour)); err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	mustObserve(t, w, observation("b.cdn.example", 1, "x.cdn.example", "203.0.113.9", 200, "attacker-page"))
	mustObserve(t, w, observation("a.vendor.example", 1, "old.vendor.example", "", 404, "no-such-app"))
	if _, err := w.Acknowledge("b.cdn.example", watchNow.Add(time.Hour)); err != nil {
		t.Fatalf("ack failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWatch()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	finding, ok := restored.Inspect("b.cdn.example")
	if !ok || finding.Status != impl.FindingTakeover || !finding.Acknowledged {
		t.Fatalf("restored finding = %+v, %v; want takeover acknowledged", finding, ok)
	}
	owned := mustObserve(t, restored, observation("new.vendor.example", 1, "old.vendor.example", "", 404, ""))
	if owned.Status != impl.FindingSafe {
		t.Fatalf("restored claim status = %q, want safe", owned.Status)
	}
	list := restored.ListFindings()
	if len(list) != 3 || list[0].Name != "a.vendor.example" || list[1].Name != "b.cdn.example" || list[2].Name != "new.vendor.example" {
		t.Fatalf("finding list = %+v, want sorted a.vendor.example/b.cdn.example/new.vendor.example", list)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.FindingCount(impl.FindingTakeover); got != 1 {
		t.Fatalf("takeover count after bad restore = %d, want 1", got)
	}
}
