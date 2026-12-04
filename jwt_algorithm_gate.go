package task

import (
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Sentinel errors reported by the algorithm gate.
var (
	ErrInvalidRequest  = errors.New("invalid gate request")
	ErrInvalidPolicy   = errors.New("invalid issuer policy")
	ErrIssuerUnknown   = errors.New("issuer policy not found")
	ErrIssuerBudget    = errors.New("issuer budget exceeded")
	ErrInvalidKey      = errors.New("invalid signing key")
	ErrKeyVersion      = errors.New("signing key generation is not increasing")
	ErrKeyBudget       = errors.New("signing key budget exceeded")
	ErrKeyNotFound     = errors.New("signing key not found")
	ErrKeyRetired      = errors.New("signing key is retired")
	ErrKeyRevoked      = errors.New("signing key is revoked")
	ErrBadHeader       = errors.New("invalid token header")
	ErrAlgNone         = errors.New("none algorithm is rejected")
	ErrAlgNotAllowed   = errors.New("algorithm is not allowed for the issuer")
	ErrEmbeddedKey     = errors.New("embedded jwk is rejected")
	ErrUntrustedKeyURL = errors.New("key url is not pinned")
	ErrUnsupportedCrit = errors.New("unsupported critical header")
	ErrKidRequired     = errors.New("kid is required")
	ErrBadKid          = errors.New("kid is not a plain key id")
	ErrKeyTypeMismatch = errors.New("algorithm and key family do not match")
	ErrBadSnapshot     = errors.New("malformed gate snapshot")
)

// JwtAlgorithm is one JOSE signing algorithm name.
type JwtAlgorithm string

// Supported algorithm names.
const (
	AlgRS256 JwtAlgorithm = "RS256"
	AlgPS256 JwtAlgorithm = "PS256"
	AlgES256 JwtAlgorithm = "ES256"
	AlgHS256 JwtAlgorithm = "HS256"
	AlgNone  JwtAlgorithm = "none"
)

// KeyFamily is the material family of one signing key.
type KeyFamily string

// Supported key families.
const (
	FamilyRSA KeyFamily = "RSA"
	FamilyEC  KeyFamily = "EC"
	FamilyOct KeyFamily = "oct"
)

// KeyStatus is the lifecycle state of one signing key.
type KeyStatus string

// Supported key states.
const (
	KeyActive  KeyStatus = "active"
	KeyRetired KeyStatus = "retired"
	KeyRevoked KeyStatus = "revoked"
)

// IssuerPolicy is the accepted header shape of one issuer.
type IssuerPolicy struct {
	Issuer            string
	AllowedAlgorithms []JwtAlgorithm
	RequireKid        bool
	AllowEmbeddedJWK  bool
	PinnedKeyURLs     []string
	KnownCrit         []string
}

// SigningKey is one registered verification key.
type SigningKey struct {
	Issuer     string
	Kid        string
	Family     KeyFamily
	Status     KeyStatus
	Generation int
}

// TokenHeader is the untrusted JOSE header of one token.
type TokenHeader struct {
	Algorithm   JwtAlgorithm
	Kid         string
	KeyURL      string
	CertURL     string
	EmbeddedJWK bool
	Critical    []string
}

// KeyRef is the key reference returned by a successful inspection.
type KeyRef struct {
	Issuer     string
	Kid        string
	Family     KeyFamily
	Generation int
}

// Inspection is the accepted header summary.
type Inspection struct {
	Issuer    string
	Algorithm JwtAlgorithm
	Key       KeyRef
}

// GateConfig carries the issuer and key budgets.
type GateConfig struct {
	MaxIssuers       int
	MaxKeysPerIssuer int
}

// GateStats reports cumulative counters.
type GateStats struct {
	Issuers     int
	Keys        int
	Inspections int
	Accepted    int
	Rejected    int
}

// JwtAlgorithmGate owns issuer policies and their signing keys.
//
// All exported operations serialize on mu so that concurrent registration,
// rotation and inspection cannot interleave. The inspection pipeline is a
// fixed-order decision chain: the first failing stage owns the returned
// sentinel error.
type JwtAlgorithmGate struct {
	cfg      GateConfig
	mu       sync.Mutex
	policies map[string]IssuerPolicy
	keys     map[string]map[string]*keyRecord
	counts   GateStats
}

// keyRecord is the current state of one registered kid. Retired and revoked
// records are retained as tombstones instead of being deleted: they keep
// producing their specific rejection during Inspect, block resurrection via
// a higher generation, and are persisted by Snapshot.
type keyRecord struct {
	key SigningKey
}

const snapshotVersion = 1

// snapshotFile is the versioned JSON envelope produced by Snapshot.
type snapshotFile struct {
	Version int              `json:"version"`
	Stats   GateStats        `json:"stats"`
	Issuers []snapshotIssuer `json:"issuers"`
}

type snapshotIssuer struct {
	Policy IssuerPolicy `json:"policy"`
	Keys   []SigningKey `json:"keys"`
}

// NewJwtAlgorithmGate builds an empty gate with the given budgets. A
// non-positive budget means "unlimited"; the task's budgeted callers always
// pass explicit positive limits.
func NewJwtAlgorithmGate(cfg GateConfig) *JwtAlgorithmGate {
	return &JwtAlgorithmGate{
		cfg:      cfg,
		policies: make(map[string]IssuerPolicy),
		keys:     make(map[string]map[string]*keyRecord),
	}
}

// Config returns the budgets the gate was built with.
func (g *JwtAlgorithmGate) Config() GateConfig {
	return g.cfg
}

// PutPolicy registers or replaces one issuer policy. Replacing an existing
// issuer does not consume a new slot of the issuer budget.
func (g *JwtAlgorithmGate) PutPolicy(policy IssuerPolicy) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validatePolicy(policy); err != nil {
		return err
	}
	if _, exists := g.policies[policy.Issuer]; !exists &&
		g.cfg.MaxIssuers > 0 && len(g.policies) >= g.cfg.MaxIssuers {
		return ErrIssuerBudget
	}
	g.policies[policy.Issuer] = clonePolicy(policy)
	return nil
}

// PolicyFor returns a defensive copy of one issuer policy.
func (g *JwtAlgorithmGate) PolicyFor(issuer string) (IssuerPolicy, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	policy, ok := g.policies[issuer]
	if !ok {
		return IssuerPolicy{}, false
	}
	return clonePolicy(policy), true
}

// AddKey registers one signing key generation. The issuer must already have
// a policy. For an existing kid the generation must strictly increase; a
// revoked kid is a permanent tombstone and is always rejected.
func (g *JwtAlgorithmGate) AddKey(key SigningKey) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateKeyShape(key); err != nil {
		return err
	}
	if _, ok := g.policies[key.Issuer]; !ok {
		return ErrIssuerUnknown
	}

	registry := g.keys[key.Issuer]
	if registry == nil {
		registry = make(map[string]*keyRecord)
		g.keys[key.Issuer] = registry
	}

	if existing, ok := registry[key.Kid]; ok {
		if existing.key.Status == KeyRevoked {
			return ErrKeyRevoked
		}
		if key.Generation <= existing.key.Generation {
			return ErrKeyVersion
		}
		registry[key.Kid] = &keyRecord{key: normalizeKey(key)}
		return nil
	}

	if g.cfg.MaxKeysPerIssuer > 0 && len(registry) >= g.cfg.MaxKeysPerIssuer {
		return ErrKeyBudget
	}
	registry[key.Kid] = &keyRecord{key: normalizeKey(key)}
	return nil
}

// RotateIssuer validates the policy and the complete key batch before any
// state change, then atomically replaces the issuer policy and key registry.
// Any invalid entry aborts the whole batch and leaves the previous state
// untouched. A batch kid that collides with a revoked tombstone is rejected.
func (g *JwtAlgorithmGate) RotateIssuer(issuer string, policy IssuerPolicy, keys []SigningKey) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validatePolicy(policy); err != nil {
		return err
	}
	nextPolicy := clonePolicy(policy)
	nextPolicy.Issuer = issuer

	if _, exists := g.policies[issuer]; !exists &&
		g.cfg.MaxIssuers > 0 && len(g.policies) >= g.cfg.MaxIssuers {
		return ErrIssuerBudget
	}

	nextRegistry := make(map[string]*keyRecord, len(keys))
	for _, key := range keys {
		if err := validateKeyShape(key); err != nil {
			return err
		}
		if key.Issuer != issuer {
			return ErrInvalidKey
		}

		// Revocation is terminal across rotations too.
		if old := g.keys[issuer][key.Kid]; old != nil && old.key.Status == KeyRevoked {
			return ErrKeyRevoked
		}

		// Repeated kids inside one batch must advance generation strictly.
		if previous, duplicated := nextRegistry[key.Kid]; duplicated &&
			key.Generation <= previous.key.Generation {
			return ErrKeyVersion
		}

		record := normalizeKey(key)
		record.Issuer = issuer
		nextRegistry[key.Kid] = &keyRecord{key: record}
	}

	if g.cfg.MaxKeysPerIssuer > 0 && len(nextRegistry) > g.cfg.MaxKeysPerIssuer {
		return ErrKeyBudget
	}

	// Single commit point: policy and keys swap together under the lock.
	g.policies[issuer] = nextPolicy
	g.keys[issuer] = nextRegistry
	return nil
}

// RetireKey marks one registered kid retired. A revoked kid stays revoked;
// lifecycle transitions never downgrade a terminal tombstone.
func (g *JwtAlgorithmGate) RetireKey(issuer, kid string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.policies[issuer]; !ok {
		return ErrIssuerUnknown
	}
	record, ok := g.keys[issuer][kid]
	if !ok {
		return ErrKeyNotFound
	}
	if record.key.Status == KeyActive || record.key.Status == "" {
		record.key.Status = KeyRetired
	}
	return nil
}

// RevokeKey marks one registered kid revoked. Revocation is permanent.
func (g *JwtAlgorithmGate) RevokeKey(issuer, kid string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.policies[issuer]; !ok {
		return ErrIssuerUnknown
	}
	record, ok := g.keys[issuer][kid]
	if !ok {
		return ErrKeyNotFound
	}
	record.key.Status = KeyRevoked
	return nil
}

// Inspect runs the fixed-order header and key policy pipeline. Every call
// increments Inspections and exactly one of Accepted/Rejected. It is
// read-only with respect to key state, so repeating the same header never
// changes registration or lifecycle data.
func (g *JwtAlgorithmGate) Inspect(issuer string, header TokenHeader) (Inspection, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.counts.Inspections++
	inspection, err := g.inspectLocked(issuer, header)
	if err != nil {
		g.counts.Rejected++
		return Inspection{}, err
	}
	g.counts.Accepted++
	return inspection, nil
}

// KeyFor returns the reference of one registered kid, including tombstoned
// records. It is a registry lookup rather than an authorization decision.
func (g *JwtAlgorithmGate) KeyFor(issuer, kid string) (KeyRef, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.keys[issuer][kid]
	if !ok {
		return KeyRef{}, false
	}
	key := record.key
	return KeyRef{
		Issuer:     issuer,
		Kid:        key.Kid,
		Family:     key.Family,
		Generation: key.Generation,
	}, true
}

// IssuerCount returns the number of registered issuers.
func (g *JwtAlgorithmGate) IssuerCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.policies)
}

// KeyCount returns the number of distinct registered kids of one issuer,
// including retired and revoked tombstones.
func (g *JwtAlgorithmGate) KeyCount(issuer string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.keys[issuer])
}

// Stats returns current gauges plus cumulative inspection counters.
func (g *JwtAlgorithmGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

// Snapshot exports policies, every kid record (with status and generation,
// so retired/revoked tombstones survive) and the cumulative counters.
func (g *JwtAlgorithmGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	issuerIDs := make([]string, 0, len(g.policies))
	for issuerID := range g.policies {
		issuerIDs = append(issuerIDs, issuerID)
	}
	sort.Strings(issuerIDs)

	snapshot := snapshotFile{Version: snapshotVersion, Stats: g.statsLocked()}
	for _, issuerID := range issuerIDs {
		entry := snapshotIssuer{Policy: clonePolicy(g.policies[issuerID])}

		kids := make([]string, 0, len(g.keys[issuerID]))
		for kid := range g.keys[issuerID] {
			kids = append(kids, kid)
		}
		sort.Strings(kids)

		entry.Keys = make([]SigningKey, 0, len(kids))
		for _, kid := range kids {
			entry.Keys = append(entry.Keys, g.keys[issuerID][kid].key)
		}
		snapshot.Issuers = append(snapshot.Issuers, entry)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole gate state from a snapshot. The document is
// decoded and fully validated into fresh structures before the live maps are
// swapped, so corrupt content, an unknown version or a duplicate kid returns
// ErrBadSnapshot and leaves the current state unchanged.
func (g *JwtAlgorithmGate) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	nextPolicies := make(map[string]IssuerPolicy, len(snapshot.Issuers))
	nextKeys := make(map[string]map[string]*keyRecord, len(snapshot.Issuers))

	for _, issuerEntry := range snapshot.Issuers {
		policy := issuerEntry.Policy
		if err := validatePolicy(policy); err != nil {
			return ErrBadSnapshot
		}
		issuerID := policy.Issuer
		if _, duplicate := nextPolicies[issuerID]; duplicate {
			return ErrBadSnapshot
		}
		nextPolicies[issuerID] = clonePolicy(policy)

		registry := make(map[string]*keyRecord, len(issuerEntry.Keys))
		for _, key := range issuerEntry.Keys {
			if err := validateKeyShape(key); err != nil {
				return ErrBadSnapshot
			}
			if key.Issuer != issuerID {
				return ErrBadSnapshot
			}
			if _, duplicate := registry[key.Kid]; duplicate {
				return ErrBadSnapshot
			}
			record := normalizeKey(key)
			record.Issuer = issuerID
			registry[key.Kid] = &keyRecord{key: record}
		}
		nextKeys[issuerID] = registry
	}

	// Commit point: only reached when every entry is valid.
	g.policies = nextPolicies
	g.keys = nextKeys
	g.counts = GateStats{
		Inspections: snapshot.Stats.Inspections,
		Accepted:    snapshot.Stats.Accepted,
		Rejected:    snapshot.Stats.Rejected,
	}
	return nil
}

func (g *JwtAlgorithmGate) statsLocked() GateStats {
	totalKeys := 0
	for _, registry := range g.keys {
		totalKeys += len(registry)
	}
	return GateStats{
		Issuers:     len(g.policies),
		Keys:        totalKeys,
		Inspections: g.counts.Inspections,
		Accepted:    g.counts.Accepted,
		Rejected:    g.counts.Rejected,
	}
}

func (g *JwtAlgorithmGate) inspectLocked(issuer string, header TokenHeader) (Inspection, error) {
	policy, ok := g.policies[issuer]
	if !ok {
		return Inspection{}, ErrIssuerUnknown
	}

	// Stage 1: algorithm presence, the universal "none" ban, then the
	// issuer whitelist. Order is fixed so a combined header always reports
	// the same first failure.
	if header.Algorithm == "" {
		return Inspection{}, ErrBadHeader
	}
	if header.Algorithm == AlgNone {
		return Inspection{}, ErrAlgNone
	}
	if !containsAlgorithm(policy.AllowedAlgorithms, header.Algorithm) {
		return Inspection{}, ErrAlgNotAllowed
	}

	// Stage 2: header-carried key material and key URLs must be trusted.
	if header.EmbeddedJWK && !policy.AllowEmbeddedJWK {
		return Inspection{}, ErrEmbeddedKey
	}
	if header.KeyURL != "" && !containsString(policy.PinnedKeyURLs, header.KeyURL) {
		return Inspection{}, ErrUntrustedKeyURL
	}
	if header.CertURL != "" && !containsString(policy.PinnedKeyURLs, header.CertURL) {
		return Inspection{}, ErrUntrustedKeyURL
	}

	// Stage 3: every critical header parameter must be recognized.
	for _, critical := range header.Critical {
		if !containsString(policy.KnownCrit, critical) {
			return Inspection{}, ErrUnsupportedCrit
		}
	}

	// Stage 4: kid requirement and plain key-id shape.
	kid := header.Kid
	if policy.RequireKid && kid == "" {
		return Inspection{}, ErrKidRequired
	}
	if kid != "" && !validKidShape(kid) {
		return Inspection{}, ErrBadKid
	}

	// Stage 5: resolve the registry key and enforce lifecycle tombstones.
	record, err := g.resolveKeyLocked(issuer, kid)
	if err != nil {
		return Inspection{}, err
	}

	// Stage 6: the header algorithm must match the registered key family.
	if !algorithmMatchesFamily(header.Algorithm, record.key.Family) {
		return Inspection{}, ErrKeyTypeMismatch
	}

	return Inspection{
		Issuer:    issuer,
		Algorithm: header.Algorithm,
		Key: KeyRef{
			Issuer:     issuer,
			Kid:        record.key.Kid,
			Family:     record.key.Family,
			Generation: record.key.Generation,
		},
	}, nil
}

// resolveKeyLocked maps a kid to its record. An empty kid is only accepted
// when the issuer has exactly one usable (non-tombstoned) key.
func (g *JwtAlgorithmGate) resolveKeyLocked(issuer, kid string) (*keyRecord, error) {
	registry := g.keys[issuer]

	if kid == "" {
		var sole *keyRecord
		usable := 0
		for _, record := range registry {
			if record.key.Status != KeyRetired && record.key.Status != KeyRevoked {
				usable++
				sole = record
			}
		}
		if usable != 1 {
			return nil, ErrKidRequired
		}
		return sole, nil
	}

	record, ok := registry[kid]
	if !ok {
		return nil, ErrKeyNotFound
	}
	switch record.key.Status {
	case KeyRetired:
		return nil, ErrKeyRetired
	case KeyRevoked:
		return nil, ErrKeyRevoked
	}
	return record, nil
}

func validatePolicy(policy IssuerPolicy) error {
	if strings.TrimSpace(policy.Issuer) == "" {
		return ErrInvalidPolicy
	}
	if len(policy.AllowedAlgorithms) == 0 {
		return ErrInvalidPolicy
	}
	seen := make(map[string]struct{}, len(policy.AllowedAlgorithms))
	for _, algorithm := range policy.AllowedAlgorithms {
		name := string(algorithm)
		if name == "" || algorithm == AlgNone {
			return ErrInvalidPolicy
		}
		if _, duplicate := seen[name]; duplicate {
			return ErrInvalidPolicy
		}
		seen[name] = struct{}{}
	}
	for _, pinnedURL := range policy.PinnedKeyURLs {
		if !isHTTPSURL(pinnedURL) {
			return ErrInvalidPolicy
		}
	}
	return nil
}

func isHTTPSURL(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Scheme, "https") && parsed.Host != ""
}

func validateKeyShape(key SigningKey) error {
	if strings.TrimSpace(key.Issuer) == "" || strings.TrimSpace(key.Kid) == "" {
		return ErrInvalidKey
	}
	switch key.Family {
	case FamilyRSA, FamilyEC, FamilyOct:
	default:
		return ErrInvalidKey
	}
	if key.Generation <= 0 {
		return ErrInvalidKey
	}
	return nil
}

func normalizeKey(key SigningKey) SigningKey {
	if key.Status == "" {
		key.Status = KeyActive
	}
	return key
}

// validKidShape rejects path separators, whitespace and dot-segment
// traversal, leaving a plain key identifier.
func validKidShape(kid string) bool {
	if kid == "" {
		return false
	}
	if strings.ContainsAny(kid, `/\`) {
		return false
	}
	for _, r := range kid {
		if unicode.IsSpace(r) {
			return false
		}
	}
	if kid == "." || kid == ".." || strings.Contains(kid, "..") {
		return false
	}
	return true
}

func algorithmMatchesFamily(algorithm JwtAlgorithm, family KeyFamily) bool {
	var expected KeyFamily
	switch algorithm {
	case AlgRS256, AlgPS256:
		expected = FamilyRSA
	case AlgES256:
		expected = FamilyEC
	case AlgHS256:
		expected = FamilyOct
	default:
		return false
	}
	return family == expected
}

func containsAlgorithm(list []JwtAlgorithm, wanted JwtAlgorithm) bool {
	for _, algorithm := range list {
		if algorithm == wanted {
			return true
		}
	}
	return false
}

func containsString(list []string, wanted string) bool {
	for _, value := range list {
		if value == wanted {
			return true
		}
	}
	return false
}

func clonePolicy(policy IssuerPolicy) IssuerPolicy {
	clone := policy
	clone.AllowedAlgorithms = append([]JwtAlgorithm(nil), policy.AllowedAlgorithms...)
	clone.PinnedKeyURLs = append([]string(nil), policy.PinnedKeyURLs...)
	clone.KnownCrit = append([]string(nil), policy.KnownCrit...)
	return clone
}
