package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-vuln-01"
)

const documentOrigin = "https://app.example.test"

func newCspArbiter() *impl.CspSourceArbiter {
	return impl.NewCspSourceArbiter(impl.CspConfig{
		DocumentOrigin: documentOrigin,
		MaxPolicies:    4,
		MaxViolations:  3,
	})
}

func cspPolicy(name string, reportOnly bool, directives map[string][]string) impl.CspPolicy {
	return impl.CspPolicy{Name: name, ReportOnly: reportOnly, Directives: directives}
}

func mustSetPolicy(t *testing.T, a *impl.CspSourceArbiter, policy impl.CspPolicy) {
	t.Helper()
	if err := a.SetPolicy(policy); err != nil {
		t.Fatalf("SetPolicy(%q) failed: %v", policy.Name, err)
	}
}

func scriptRequest(url string) impl.CspRequest {
	return impl.CspRequest{ResourceType: impl.ResourceScript, URL: url}
}

func inlineScript(nonce string) impl.CspRequest {
	return impl.CspRequest{ResourceType: impl.ResourceScript, URL: documentOrigin + "/app", Nonce: nonce, Inline: true}
}

func TestSetPolicyAndEffectiveDirective(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("base", false, map[string][]string{
		"script-src":  {"https://cdn.example.test"},
		"default-src": {"'self'"},
	}))
	if got, ok := a.EffectiveDirective("base", impl.ResourceScript); !ok || got != "script-src" {
		t.Fatalf("script directive = %q/%v, want script-src", got, ok)
	}
	if got, ok := a.EffectiveDirective("base", impl.ResourceImage); !ok || got != "default-src" {
		t.Fatalf("image directive = %q/%v, want default-src", got, ok)
	}
	if _, ok := a.EffectiveDirective("missing", impl.ResourceScript); ok {
		t.Fatal("EffectiveDirective reported a missing policy")
	}
	if err := a.SetPolicy(impl.CspPolicy{Name: " ", Directives: map[string][]string{"default-src": {"'self'"}}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank policy name error = %v, want ErrInvalidPolicy", err)
	}
	if err := a.SetPolicy(impl.CspPolicy{Name: "bad", Directives: map[string][]string{"bad-src": {"'self'"}}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("unknown directive error = %v, want ErrInvalidPolicy", err)
	}
}

func TestDefaultDirectiveFallback(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("base", false, map[string][]string{"default-src": {"'self'"}}))
	allowed, err := a.Evaluate(scriptRequest(documentOrigin + "/app.js"))
	if err != nil {
		t.Fatalf("same origin evaluate failed: %v", err)
	}
	if !allowed.Allowed || allowed.Directive != "default-src" || allowed.Policy != "base" {
		t.Fatalf("same origin verdict = %+v, want allowed by default-src", allowed)
	}
	denied, err := a.Evaluate(scriptRequest("https://evil.example.test/app.js"))
	if err != nil {
		t.Fatalf("cross origin evaluate failed: %v", err)
	}
	if denied.Allowed || denied.Directive != "default-src" || denied.Policy != "base" {
		t.Fatalf("cross origin verdict = %+v, want denied by default-src", denied)
	}
}

func TestExactDirectiveOverridesDefault(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("base", false, map[string][]string{
		"script-src":  {"'none'"},
		"default-src": {"*"},
	}))
	denied, err := a.Evaluate(scriptRequest("https://cdn.example.test/app.js"))
	if err != nil {
		t.Fatalf("script evaluate failed: %v", err)
	}
	if denied.Allowed || denied.Directive != "script-src" {
		t.Fatalf("script verdict = %+v, want denied by script-src", denied)
	}
	image := impl.CspRequest{ResourceType: impl.ResourceImage, URL: "https://images.example.test/a.png"}
	allowed, err := a.Evaluate(image)
	if err != nil {
		t.Fatalf("image evaluate failed: %v", err)
	}
	if !allowed.Allowed || allowed.Directive != "default-src" {
		t.Fatalf("image verdict = %+v, want allowed by default-src", allowed)
	}
	empty := newCspArbiter()
	mustSetPolicy(t, empty, cspPolicy("empty", false, nil))
	allowed, err = empty.Evaluate(scriptRequest("https://anything.example.test/app.js"))
	if err != nil {
		t.Fatalf("empty policy evaluate failed: %v", err)
	}
	if !allowed.Allowed || allowed.Policy != "empty" {
		t.Fatalf("empty policy verdict = %+v, want allowed", allowed)
	}
}

func TestNoneSourceSemantics(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("none", false, map[string][]string{"script-src": {"'none'"}}))
	verdict, err := a.Evaluate(scriptRequest(documentOrigin + "/app.js"))
	if err != nil {
		t.Fatalf("none evaluate failed: %v", err)
	}
	if verdict.Allowed {
		t.Fatalf("none verdict = %+v, want denied", verdict)
	}
	mixed := newCspArbiter()
	mustSetPolicy(t, mixed, cspPolicy("mixed", false, map[string][]string{
		"script-src": {"'none'", "https://cdn.example.test"},
	}))
	cdn, err := mixed.Evaluate(scriptRequest("https://cdn.example.test/app.js"))
	if err != nil {
		t.Fatalf("mixed cdn evaluate failed: %v", err)
	}
	if !cdn.Allowed {
		t.Fatalf("mixed cdn verdict = %+v, want allowed", cdn)
	}
	other, err := mixed.Evaluate(scriptRequest("https://other.example.test/app.js"))
	if err != nil {
		t.Fatalf("mixed other evaluate failed: %v", err)
	}
	if other.Allowed {
		t.Fatalf("mixed other verdict = %+v, want denied", other)
	}
}

func TestSelfSourceMatchesOriginOnly(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("self", false, map[string][]string{"default-src": {"'self'"}}))
	same, err := a.Evaluate(scriptRequest(documentOrigin + "/app.js"))
	if err != nil {
		t.Fatalf("same origin evaluate failed: %v", err)
	}
	if !same.Allowed {
		t.Fatalf("same origin verdict = %+v, want allowed", same)
	}
	for _, url := range []string{
		"http://app.example.test/app.js",
		"https://app.example.test:8443/app.js",
		"https://sub.app.example.test/app.js",
	} {
		verdict, err := a.Evaluate(scriptRequest(url))
		if err != nil {
			t.Fatalf("Evaluate(%q) failed: %v", url, err)
		}
		if verdict.Allowed {
			t.Fatalf("Evaluate(%q) = %+v, want denied", url, verdict)
		}
	}
}

func TestHostSourceWildcardPortAndPath(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("hosts", false, map[string][]string{
		"default-src": {"*.example.test", "https://api.example.test:8443/v1/", "https://static.example.org/exact"},
	}))
	cases := []struct {
		url  string
		want bool
	}{
		{"https://a.example.test/x", true},
		{"https://example.test/x", false},
		{"http://a.example.test/x", false},
		{"https://api.example.test:8443/v1/items", true},
		{"https://api.example.test:9443/v1/items", false},
		{"https://api.example.test:8443/v2/items", false},
		{"https://static.example.org/exact", true},
		{"https://static.example.org/exact/child", false},
	}
	for _, tc := range cases {
		verdict, err := a.Evaluate(scriptRequest(tc.url))
		if err != nil {
			t.Fatalf("Evaluate(%q) failed: %v", tc.url, err)
		}
		if verdict.Allowed != tc.want {
			t.Fatalf("Evaluate(%q).Allowed = %v, want %v", tc.url, verdict.Allowed, tc.want)
		}
	}
}

func TestSchemeSourceAndStar(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("scheme", false, map[string][]string{"default-src": {"https:"}}))
	httpsVerdict, err := a.Evaluate(scriptRequest("https://any.example.test/a.js"))
	if err != nil {
		t.Fatalf("https evaluate failed: %v", err)
	}
	if !httpsVerdict.Allowed {
		t.Fatalf("https verdict = %+v, want allowed", httpsVerdict)
	}
	httpVerdict, err := a.Evaluate(scriptRequest("http://any.example.test/a.js"))
	if err != nil {
		t.Fatalf("http evaluate failed: %v", err)
	}
	if httpVerdict.Allowed {
		t.Fatalf("http verdict = %+v, want denied", httpVerdict)
	}
	star := newCspArbiter()
	mustSetPolicy(t, star, cspPolicy("star", false, map[string][]string{"default-src": {"*"}}))
	for _, url := range []string{"https://any.example.test/a", "http://any.example.test/a"} {
		verdict, err := star.Evaluate(scriptRequest(url))
		if err != nil {
			t.Fatalf("star Evaluate(%q) failed: %v", url, err)
		}
		if !verdict.Allowed {
			t.Fatalf("star Evaluate(%q) = %+v, want allowed", url, verdict)
		}
	}
}

func TestNonceSource(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("nonce", false, map[string][]string{"script-src": {"'nonce-abc123'"}}))
	good, err := a.Evaluate(inlineScript("abc123"))
	if err != nil {
		t.Fatalf("nonce evaluate failed: %v", err)
	}
	if !good.Allowed {
		t.Fatalf("matching nonce verdict = %+v, want allowed", good)
	}
	bad, err := a.Evaluate(inlineScript("wrong"))
	if err != nil {
		t.Fatalf("wrong nonce evaluate failed: %v", err)
	}
	if bad.Allowed {
		t.Fatalf("wrong nonce verdict = %+v, want denied", bad)
	}
}

func TestHashSource(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("hash", false, map[string][]string{"script-src": {"'sha256-goodhash'"}}))
	req := scriptRequest("https://cdn.example.test/app.js")
	req.Integrity = "sha256-goodhash"
	good, err := a.Evaluate(req)
	if err != nil {
		t.Fatalf("hash evaluate failed: %v", err)
	}
	if !good.Allowed {
		t.Fatalf("matching hash verdict = %+v, want allowed", good)
	}
	req.Integrity = "sha256-other"
	bad, err := a.Evaluate(req)
	if err != nil {
		t.Fatalf("wrong hash evaluate failed: %v", err)
	}
	if bad.Allowed {
		t.Fatalf("wrong hash verdict = %+v, want denied", bad)
	}
}

func TestUnsafeInlineIgnoredWhenNoncePresent(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("inline", false, map[string][]string{
		"script-src": {"'unsafe-inline'", "'nonce-abc123'"},
	}))
	bad, err := a.Evaluate(inlineScript("wrong"))
	if err != nil {
		t.Fatalf("wrong nonce evaluate failed: %v", err)
	}
	if bad.Allowed {
		t.Fatalf("wrong nonce with unsafe-inline verdict = %+v, want denied", bad)
	}
	good, err := a.Evaluate(inlineScript("abc123"))
	if err != nil {
		t.Fatalf("good nonce evaluate failed: %v", err)
	}
	if !good.Allowed {
		t.Fatalf("good nonce verdict = %+v, want allowed", good)
	}
}

func TestStrictDynamicIgnoresHostList(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("strict", false, map[string][]string{
		"script-src": {"'nonce-abc123'", "'strict-dynamic'", "https://cdn.example.test"},
	}))
	untrusted := scriptRequest("https://cdn.example.test/app.js")
	denied, err := a.Evaluate(untrusted)
	if err != nil {
		t.Fatalf("untrusted evaluate failed: %v", err)
	}
	if denied.Allowed {
		t.Fatalf("untrusted strict-dynamic verdict = %+v, want denied", denied)
	}
	trusted := untrusted
	trusted.TrustedInitiator = true
	allowed, err := a.Evaluate(trusted)
	if err != nil {
		t.Fatalf("trusted evaluate failed: %v", err)
	}
	if !allowed.Allowed {
		t.Fatalf("trusted strict-dynamic verdict = %+v, want allowed", allowed)
	}
	inline, err := a.Evaluate(inlineScript("abc123"))
	if err != nil {
		t.Fatalf("inline evaluate failed: %v", err)
	}
	if !inline.Allowed {
		t.Fatalf("inline nonce verdict = %+v, want allowed", inline)
	}
}

func TestMultiplePoliciesAndReportOnly(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("aaa-allow", false, map[string][]string{"default-src": {"*"}}))
	mustSetPolicy(t, a, cspPolicy("bbb-deny", false, map[string][]string{"script-src": {"'none'"}}))
	denied, err := a.Evaluate(scriptRequest("https://cdn.example.test/app.js"))
	if err != nil {
		t.Fatalf("multi policy evaluate failed: %v", err)
	}
	if denied.Allowed || denied.Policy != "bbb-deny" {
		t.Fatalf("multi policy verdict = %+v, want denied by bbb-deny", denied)
	}

	report := newCspArbiter()
	mustSetPolicy(t, report, cspPolicy("aaa-allow", false, map[string][]string{"default-src": {"*"}}))
	mustSetPolicy(t, report, cspPolicy("zzz-report", true, map[string][]string{"script-src": {"'none'"}}))
	allowed, err := report.Evaluate(scriptRequest("https://cdn.example.test/app.js"))
	if err != nil {
		t.Fatalf("report only evaluate failed: %v", err)
	}
	if !allowed.Allowed {
		t.Fatalf("report only verdict = %+v, want allowed", allowed)
	}
	violations := report.Violations()
	if len(violations) != 1 || violations[0].Policy != "zzz-report" {
		t.Fatalf("report violations = %+v, want one from zzz-report", violations)
	}
}

func TestViolationBudgetAndReset(t *testing.T) {
	a := impl.NewCspSourceArbiter(impl.CspConfig{
		DocumentOrigin: documentOrigin,
		MaxPolicies:    2,
		MaxViolations:  2,
	})
	mustSetPolicy(t, a, cspPolicy("block", false, map[string][]string{"script-src": {"'none'"}}))
	for _, url := range []string{
		"https://one.example.test/a.js",
		"https://two.example.test/a.js",
		"https://three.example.test/a.js",
	} {
		if _, err := a.Evaluate(scriptRequest(url)); err != nil {
			t.Fatalf("Evaluate(%q) failed: %v", url, err)
		}
	}
	if got := len(a.Violations()); got != 2 {
		t.Fatalf("violation count = %d, want 2", got)
	}
	if got := a.ViolationDrops(); got != 1 {
		t.Fatalf("violation drops = %d, want 1", got)
	}
	if got := a.ResetViolations(); got != 2 {
		t.Fatalf("ResetViolations = %d, want 2", got)
	}
	if got := len(a.Violations()); got != 0 {
		t.Fatalf("violations after reset = %d, want 0", got)
	}
	if got := a.ViolationDrops(); got != 0 {
		t.Fatalf("drops after reset = %d, want 0", got)
	}
}

func TestConcurrentRemovePolicySingleWinner(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("one", false, map[string][]string{"default-src": {"'self'"}}))
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.RemovePolicy("one")
		}()
	}
	wg.Wait()
	close(errs)
	removed := 0
	for err := range errs {
		switch {
		case err == nil:
			removed++
		case errors.Is(err, impl.ErrPolicyNotFound):
		default:
			t.Fatalf("concurrent remove error = %v, want nil or ErrPolicyNotFound", err)
		}
	}
	if removed != 1 {
		t.Fatalf("successful removals = %d, want exactly 1", removed)
	}
	if got := len(a.Policies()); got != 0 {
		t.Fatalf("policy count = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesPoliciesAndViolations(t *testing.T) {
	a := newCspArbiter()
	mustSetPolicy(t, a, cspPolicy("allow", false, map[string][]string{"default-src": {"'self'"}}))
	mustSetPolicy(t, a, cspPolicy("deny", true, map[string][]string{"script-src": {"'none'"}}))
	if _, err := a.Evaluate(scriptRequest(documentOrigin + "/app.js")); err != nil {
		t.Fatalf("evaluate failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCspArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := len(restored.Policies()); got != 2 {
		t.Fatalf("restored policy count = %d, want 2", got)
	}
	if got := len(restored.Violations()); got != 1 {
		t.Fatalf("restored violation count = %d, want 1", got)
	}
	verdict, err := restored.Evaluate(scriptRequest(documentOrigin + "/app.js"))
	if err != nil {
		t.Fatalf("restored evaluate failed: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("restored verdict = %+v, want allowed", verdict)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Policies()); got != 2 {
		t.Fatalf("policy count after bad restore = %d, want 2", got)
	}
}
