package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while loading policies and evaluating requests.
var (
	ErrInvalidPolicy  = errors.New("invalid policy")
	ErrPolicyNotFound = errors.New("policy not found")
	ErrPolicyBudget   = errors.New("policy budget exhausted")
	ErrInvalidRequest = errors.New("invalid resource request")
	ErrBadSnapshot    = errors.New("malformed policy snapshot")
)

// Resource categories accepted by the arbiter.
const (
	ResourceScript   = "script"
	ResourceStyle    = "style"
	ResourceImage    = "img"
	ResourceConnect  = "connect"
	ResourceFont     = "font"
	ResourceFrame    = "frame"
	ResourceAncestor = "frame-ancestors"
)

const snapshotVersion = 1

var allowedDirectiveNames = map[string]struct{}{
	"default-src":     {},
	"script-src":      {},
	"style-src":       {},
	"img-src":         {},
	"connect-src":     {},
	"font-src":        {},
	"frame-src":       {},
	"frame-ancestors": {},
}

var resourceDirectiveNames = map[string]string{
	ResourceScript:   "script-src",
	ResourceStyle:    "style-src",
	ResourceImage:    "img-src",
	ResourceConnect:  "connect-src",
	ResourceFont:     "font-src",
	ResourceFrame:    "frame-src",
	ResourceAncestor: "frame-ancestors",
}

// CspConfig carries the document origin and the policy and violation budgets.
type CspConfig struct {
	DocumentOrigin string
	MaxPolicies    int
	MaxViolations  int
}

// CspPolicy is one content security policy.
type CspPolicy struct {
	Name       string
	ReportOnly bool
	Directives map[string][]string
}

// CspRequest is one resource load to evaluate.
type CspRequest struct {
	ResourceType     string
	URL              string
	Nonce            string
	Integrity        string
	Inline           bool
	TrustedInitiator bool
}

// CspVerdict is the result of evaluating one request.
type CspVerdict struct {
	Allowed    bool
	Directive  string
	Policy     string
	Reason     string
	ReportOnly bool
}

// CspViolation is one recorded policy denial.
type CspViolation struct {
	Policy       string
	ResourceType string
	URL          string
	Directive    string
	Reason       string
}

type snapshotPayload struct {
	Version    int            `json:"version"`
	Policies   []CspPolicy    `json:"policies"`
	Violations []CspViolation `json:"violations"`
	Drops      int            `json:"drops"`
}

// CspSourceArbiter owns policies, violation records and evaluation.
type CspSourceArbiter struct {
	cfg        CspConfig
	docOrigin  *url.URL
	mu         sync.Mutex
	policies   map[string]CspPolicy
	violations []CspViolation
	seen       map[string]struct{}
	drops      int
}

// NewCspSourceArbiter builds an empty arbiter with the given limits.
func NewCspSourceArbiter(cfg CspConfig) *CspSourceArbiter {
	arbiter := &CspSourceArbiter{
		cfg:      cfg,
		policies: make(map[string]CspPolicy),
		seen:     make(map[string]struct{}),
	}
	if origin, err := url.Parse(strings.TrimSpace(cfg.DocumentOrigin)); err == nil &&
		origin.Scheme != "" && origin.Host != "" {
		arbiter.docOrigin = origin
	}
	return arbiter
}

// Config returns the limits the arbiter was built with.
func (a *CspSourceArbiter) Config() CspConfig {
	return a.cfg
}

// SetPolicy inserts or replaces one policy by name.
func (a *CspSourceArbiter) SetPolicy(policy CspPolicy) error {
	if strings.TrimSpace(policy.Name) == "" {
		return ErrInvalidPolicy
	}
	if !validDirectiveMap(policy.Directives) {
		return ErrInvalidPolicy
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.policies[policy.Name]; !exists && len(a.policies) >= a.cfg.MaxPolicies {
		return ErrPolicyBudget
	}
	a.policies[policy.Name] = clonePolicy(policy)
	return nil
}

// RemovePolicy removes one policy by name.
func (a *CspSourceArbiter) RemovePolicy(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.policies[name]; !exists {
		return ErrPolicyNotFound
	}
	delete(a.policies, name)
	return nil
}

// Policies returns the registered policy names in sorted order.
func (a *CspSourceArbiter) Policies() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	names := make([]string, 0, len(a.policies))
	for name := range a.policies {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Evaluate decides one resource load against every registered policy.
func (a *CspSourceArbiter) Evaluate(req CspRequest) (CspVerdict, error) {
	if !validResourceType(req.ResourceType) {
		return CspVerdict{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	names := make([]string, 0, len(a.policies))
	for name := range a.policies {
		names = append(names, name)
	}
	sort.Strings(names)

	var blocking *CspVerdict
	var allowedVerdict *CspVerdict

	for _, name := range names {
		policy := a.policies[name]
		directive, found := resolveDirective(policy.Directives, req.ResourceType)
		if !found {
			if allowedVerdict == nil {
				allowedVerdict = &CspVerdict{Allowed: true, Policy: name, Reason: "no-applicable-directive"}
			}
			continue
		}

		matched, reason := matchDirectiveSources(policy.Directives[directive], req, a.docOrigin)
		if matched {
			if allowedVerdict == nil {
				allowedVerdict = &CspVerdict{Allowed: true, Directive: directive, Policy: name}
			}
			continue
		}

		a.recordViolation(CspViolation{
			Policy:       name,
			ResourceType: req.ResourceType,
			URL:          req.URL,
			Directive:    directive,
			Reason:       reason,
		})

		if !policy.ReportOnly && blocking == nil {
			blocking = &CspVerdict{
				Allowed:   false,
				Directive: directive,
				Policy:    name,
				Reason:    reason,
			}
		}
	}

	if blocking != nil {
		return *blocking, nil
	}
	if allowedVerdict != nil {
		return *allowedVerdict, nil
	}
	return CspVerdict{Allowed: true, Reason: "no-policies-registered"}, nil
}

// EffectiveDirective returns the directive a resource type resolves to in a
// policy, including the default-src fallback.
func (a *CspSourceArbiter) EffectiveDirective(policyName, resourceType string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	policy, exists := a.policies[policyName]
	if !exists {
		return "", false
	}
	directive, ok := resolveDirective(policy.Directives, resourceType)
	if !ok {
		return "", false
	}
	return directive, true
}

// Violations returns a copy of the recorded violations.
func (a *CspSourceArbiter) Violations() []CspViolation {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := make([]CspViolation, len(a.violations))
	copy(records, a.violations)
	return records
}

// ResetViolations clears the record and returns how many entries were removed.
func (a *CspSourceArbiter) ResetViolations() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	removed := len(a.violations)
	a.violations = nil
	a.seen = make(map[string]struct{})
	a.drops = 0
	return removed
}

// ViolationDrops returns the number of violations dropped after the record
// reached its budget.
func (a *CspSourceArbiter) ViolationDrops() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.drops
}

// Snapshot exports policies, violations and the drop counter.
func (a *CspSourceArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotVersion,
		Policies:   make([]CspPolicy, 0, len(a.policies)),
		Violations: make([]CspViolation, len(a.violations)),
		Drops:      a.drops,
	}
	copy(payload.Violations, a.violations)

	names := make([]string, 0, len(a.policies))
	for name := range a.policies {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		payload.Policies = append(payload.Policies, clonePolicy(a.policies[name]))
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode csp snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CspSourceArbiter) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Drops < 0 {
		return ErrBadSnapshot
	}

	policyNames := make(map[string]struct{}, len(payload.Policies))
	for _, policy := range payload.Policies {
		if strings.TrimSpace(policy.Name) == "" || !validDirectiveMap(policy.Directives) {
			return ErrBadSnapshot
		}
		if _, duplicate := policyNames[policy.Name]; duplicate {
			return ErrBadSnapshot
		}
		policyNames[policy.Name] = struct{}{}
	}
	for _, violation := range payload.Violations {
		if !validResourceType(violation.ResourceType) {
			return ErrBadSnapshot
		}
	}

	policies := make(map[string]CspPolicy, len(payload.Policies))
	for _, policy := range payload.Policies {
		policies[policy.Name] = clonePolicy(policy)
	}
	violations := append([]CspViolation(nil), payload.Violations...)
	seen := make(map[string]struct{}, len(violations))
	for _, violation := range violations {
		seen[violationKey(violation.Policy, violation.ResourceType, violation.URL)] = struct{}{}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.policies = policies
	a.violations = violations
	a.seen = seen
	a.drops = payload.Drops
	return nil
}

func validResourceType(resourceType string) bool {
	_, ok := resourceDirectiveNames[resourceType]
	return ok
}

func validDirectiveMap(directives map[string][]string) bool {
	for name := range directives {
		if _, ok := allowedDirectiveNames[name]; !ok {
			return false
		}
	}
	return true
}

func clonePolicy(policy CspPolicy) CspPolicy {
	if policy.Directives != nil {
		directives := make(map[string][]string, len(policy.Directives))
		for name, sources := range policy.Directives {
			copiedSources := make([]string, len(sources))
			copy(copiedSources, sources)
			directives[name] = copiedSources
		}
		policy.Directives = directives
	}
	return policy
}

func resolveDirective(directives map[string][]string, resourceType string) (string, bool) {
	directive, ok := resourceDirectiveNames[resourceType]
	if !ok {
		return "", false
	}
	if _, exists := directives[directive]; exists {
		return directive, true
	}
	if resourceType == ResourceAncestor {
		return "", false
	}
	if _, exists := directives["default-src"]; exists {
		return "default-src", true
	}
	return "", false
}

func violationKey(policyName, resourceType, requestURL string) string {
	return policyName + "\x00" + resourceType + "\x00" + requestURL
}

func (a *CspSourceArbiter) recordViolation(record CspViolation) {
	key := violationKey(record.Policy, record.ResourceType, record.URL)
	if _, duplicate := a.seen[key]; duplicate {
		return
	}
	if len(a.violations) >= a.cfg.MaxViolations {
		a.drops++
		return
	}
	a.seen[key] = struct{}{}
	a.violations = append(a.violations, record)
}

func matchDirectiveSources(sources []string, req CspRequest, documentOrigin *url.URL) (bool, string) {
	if len(sources) == 0 {
		return false, "directive has no source expressions"
	}

	noneOnly := true
	hasNonce := false
	hasHash := false
	hasStrictDynamic := false
	for _, source := range sources {
		token := cspToken(source)
		normalized := strings.ToLower(token)
		if normalized != "none" {
			noneOnly = false
		}
		switch {
		case normalized == "strict-dynamic":
			hasStrictDynamic = true
		case strings.HasPrefix(normalized, "nonce-"):
			hasNonce = true
		case isHashSourceToken(token):
			hasHash = true
		}
	}
	if noneOnly {
		return false, "source 'none' rejects every resource"
	}

	scriptOrStyle := req.ResourceType == ResourceScript || req.ResourceType == ResourceStyle
	strictDynamicActive := req.ResourceType == ResourceScript &&
		hasStrictDynamic && (hasNonce || hasHash)

	requestURL, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil {
		requestURL = nil
	}

	if strictDynamicActive {
		if req.Inline {
			for _, source := range sources {
				if matchesNonceOrHash(source, req, scriptOrStyle) {
					return true, ""
				}
			}
			return false, "strict-dynamic requires a matching nonce or hash for inline script"
		}
		if req.TrustedInitiator {
			return true, ""
		}
		return false, "strict-dynamic ignores origin sources; external script needs a trusted initiator"
	}

	for _, source := range sources {
		token := cspToken(source)
		normalized := strings.ToLower(token)

		switch normalized {
		case "none":
			continue
		case "self":
			if requestURL != nil && matchesSelfOrigin(requestURL, documentOrigin) {
				return true, ""
			}
			continue
		case "*":
			if requestURL != nil && isHTTPOrHTTPS(requestURL.Scheme) {
				return true, ""
			}
			continue
		case "unsafe-inline":
			if !hasNonce && !hasHash && req.Inline {
				return true, ""
			}
			continue
		case "strict-dynamic":
			continue
		}

		if strings.HasPrefix(normalized, "nonce-") {
			if scriptOrStyle && req.Nonce != "" && req.Nonce == token[len("nonce-"):] {
				return true, ""
			}
			continue
		}
		if isHashSourceToken(token) {
			if scriptOrStyle && req.Integrity != "" && req.Integrity == token {
				return true, ""
			}
			continue
		}
		if isSchemeSource(token) {
			sourceScheme := strings.ToLower(strings.TrimSuffix(token, ":"))
			if requestURL != nil && strings.EqualFold(requestURL.Scheme, sourceScheme) {
				return true, ""
			}
			continue
		}
		if matchesHostSource(token, requestURL, documentOrigin) {
			return true, ""
		}
	}

	return false, "no source expression matches the request"
}

func cspToken(source string) string {
	token := strings.TrimSpace(source)
	if len(token) >= 2 {
		if (token[0] == '\'' && token[len(token)-1] == '\'') ||
			(token[0] == '"' && token[len(token)-1] == '"') {
			token = token[1 : len(token)-1]
		}
	}
	return token
}

func isHashSourceToken(token string) bool {
	lower := strings.ToLower(token)
	return strings.HasPrefix(lower, "sha256-") ||
		strings.HasPrefix(lower, "sha384-") ||
		strings.HasPrefix(lower, "sha512-")
}

func matchesNonceOrHash(source string, req CspRequest, scriptOrStyle bool) bool {
	token := cspToken(source)
	normalized := strings.ToLower(token)
	if strings.HasPrefix(normalized, "nonce-") {
		return scriptOrStyle && req.Nonce != "" && req.Nonce == token[len("nonce-"):]
	}
	if isHashSourceToken(token) {
		return scriptOrStyle && req.Integrity != "" && req.Integrity == token
	}
	return false
}

func isSchemeSource(token string) bool {
	return len(token) > 1 && strings.HasSuffix(token, ":") && !strings.Contains(token, "/")
}

func isHTTPOrHTTPS(scheme string) bool {
	return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

func defaultPort(scheme string) int {
	switch strings.ToLower(scheme) {
	case "http", "ws":
		return 80
	case "https", "wss":
		return 443
	default:
		return 0
	}
}

func effectivePort(requestURL *url.URL) int {
	if requestURL == nil {
		return 0
	}
	if explicit := requestURL.Port(); explicit != "" {
		if port, err := strconv.Atoi(explicit); err == nil {
			return port
		}
	}
	return defaultPort(requestURL.Scheme)
}

func matchesSelfOrigin(requestURL *url.URL, documentOrigin *url.URL) bool {
	if requestURL == nil || documentOrigin == nil {
		return false
	}
	if !strings.EqualFold(requestURL.Scheme, documentOrigin.Scheme) {
		return false
	}
	if !strings.EqualFold(strings.ToLower(requestURL.Hostname()), strings.ToLower(documentOrigin.Hostname())) {
		return false
	}
	return effectivePort(requestURL) == effectivePort(documentOrigin)
}

func splitHostAndPort(hostPort string) (string, string) {
	if strings.HasPrefix(hostPort, "[") {
		if closing := strings.Index(hostPort, "]"); closing >= 0 {
			host := hostPort[:closing+1]
			rest := hostPort[closing+1:]
			if strings.HasPrefix(rest, ":") {
				return host, rest[1:]
			}
			return host, ""
		}
	}
	if colon := strings.LastIndex(hostPort, ":"); colon >= 0 {
		return hostPort[:colon], hostPort[colon+1:]
	}
	return hostPort, ""
}

func matchesHostSource(source string, requestURL *url.URL, documentOrigin *url.URL) bool {
	if requestURL == nil {
		return false
	}

	expression := strings.TrimSpace(source)
	requiredScheme := ""
	remainder := expression
	if separator := strings.Index(expression, "://"); separator >= 0 {
		requiredScheme = strings.ToLower(expression[:separator])
		remainder = expression[separator+3:]
	} else {
		if documentOrigin == nil || documentOrigin.Scheme == "" {
			return false
		}
		requiredScheme = strings.ToLower(documentOrigin.Scheme)
	}

	if !strings.EqualFold(requestURL.Scheme, requiredScheme) {
		return false
	}

	hostPort := remainder
	pathExpression := ""
	if slash := strings.Index(remainder, "/"); slash >= 0 {
		hostPort = remainder[:slash]
		pathExpression = remainder[slash:]
	}

	sourceHostRaw, sourcePort := splitHostAndPort(hostPort)
	sourceHost := strings.ToLower(strings.TrimSpace(sourceHostRaw))
	requestHost := strings.ToLower(requestURL.Hostname())

	if strings.HasPrefix(sourceHost, "*.") {
		baseDomain := sourceHost[2:]
		if requestHost == baseDomain || !strings.HasSuffix(requestHost, "."+baseDomain) {
			return false
		}
	} else if requestHost != sourceHost {
		return false
	}

	requestPort := effectivePort(requestURL)
	if sourcePort != "" {
		port, err := strconv.Atoi(sourcePort)
		if err != nil || port <= 0 || port > 65535 || requestPort != port {
			return false
		}
	} else if requestPort != defaultPort(requiredScheme) {
		return false
	}

	if pathExpression != "" {
		requestPath := requestURL.Path
		if requestPath == "" {
			requestPath = "/"
		}
		if strings.HasSuffix(pathExpression, "/") {
			if !strings.HasPrefix(requestPath, pathExpression) {
				return false
			}
		} else if requestPath != pathExpression {
			return false
		}
	}

	return true
}
