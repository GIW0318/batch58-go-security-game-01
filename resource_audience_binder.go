package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the audience binder.
var (
	ErrInvalidRequest   = errors.New("invalid audience request")
	ErrBadIndicator     = errors.New("invalid resource indicator")
	ErrUnknownResource  = errors.New("resource is not registered")
	ErrResourceRevoked  = errors.New("resource is revoked")
	ErrResourceBudget   = errors.New("resource budget exceeded")
	ErrGrantExists      = errors.New("grant already exists")
	ErrGrantNotFound    = errors.New("grant not found")
	ErrGrantRevoked     = errors.New("grant is revoked")
	ErrGrantExpired     = errors.New("grant is expired")
	ErrGrantTTL         = errors.New("grant ttl exceeds the limit")
	ErrAudienceMismatch = errors.New("resource is outside the granted audience")
	ErrAudienceWiden    = errors.New("audience rotation would widen the grant")
	ErrBadSnapshot      = errors.New("malformed audience snapshot")
)

// BinderConfig carries the grant limits.
type BinderConfig struct {
	MaxResourcesPerGrant int
	MaxGrantTTL          time.Duration
	DefaultGrantTTL      time.Duration
}

// Resource is one registered resource server identifier.
type Resource struct {
	Indicator string
	Canonical string
	Audience  string
	Active    bool
}

// AudienceGrant is one bound resource audience issued to a client.
type AudienceGrant struct {
	GrantID   string
	Subject   string
	ClientID  string
	Audience  []string
	Version   int
	IssuedAt  time.Time
	ExpiresAt time.Time
	Revoked   bool
}

// UseDecision reports one accepted use of a grant at a resource.
type UseDecision struct {
	GrantID    string
	Subject    string
	ClientID   string
	Resource   string
	Audience   string
	VerifiedAt time.Time
}

// BinderStats reports cumulative counters.
type BinderStats struct {
	GrantsIssued        int
	Verifications       int
	Allowed             int
	Denied              int
	ResourceRevocations int
	GrantsSwept         int
}

const snapshotVersion = 1

type binderSnapshot struct {
	Version   int             `json:"version"`
	Config    BinderConfig    `json:"config"`
	Now       time.Time       `json:"now"`
	Resources []Resource      `json:"resources"`
	Grants    []AudienceGrant `json:"grants"`
	Stats     BinderStats     `json:"stats"`
}

// ResourceAudienceBinder owns resource registrations and audience grants.
type ResourceAudienceBinder struct {
	cfg BinderConfig

	mu        sync.Mutex
	now       time.Time
	resources map[string]Resource
	grants    map[string]AudienceGrant
	stats     BinderStats
}

// NewResourceAudienceBinder builds an empty binder with the given limits.
func NewResourceAudienceBinder(cfg BinderConfig) *ResourceAudienceBinder {
	return &ResourceAudienceBinder{
		cfg:       cfg,
		now:       time.Now(),
		resources: make(map[string]Resource),
		grants:    make(map[string]AudienceGrant),
	}
}

// Config returns the limits the binder was built with.
func (b *ResourceAudienceBinder) Config() BinderConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (b *ResourceAudienceBinder) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// RegisterResource canonicalizes and registers one resource indicator.
func (b *ResourceAudienceBinder) RegisterResource(indicator, audience string) (Resource, error) {
	canonical, err := canonicalIndicator(indicator)
	if err != nil {
		return Resource{}, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if existing, ok := b.resources[canonical]; ok {
		if !existing.Active {
			return Resource{}, ErrResourceRevoked
		}
		return existing, nil
	}

	resource := Resource{
		Indicator: indicator,
		Canonical: canonical,
		Audience:  audience,
		Active:    true,
	}
	b.resources[canonical] = resource
	return resource, nil
}

// ResourceFor returns one registered resource located by any equivalent indicator.
func (b *ResourceAudienceBinder) ResourceFor(indicator string) (Resource, bool) {
	canonical, err := canonicalIndicator(indicator)
	if err != nil {
		return Resource{}, false
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	resource, ok := b.resources[canonical]
	return resource, ok
}

// IssueGrant binds one grant to a canonical resource audience.
func (b *ResourceAudienceBinder) IssueGrant(grantID, subject, clientID string, indicators []string, ttl time.Duration) (AudienceGrant, error) {
	if grantID == "" || subject == "" || clientID == "" || len(indicators) == 0 {
		return AudienceGrant{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.grants[grantID]; ok {
		return AudienceGrant{}, ErrGrantExists
	}

	if ttl < 0 {
		return AudienceGrant{}, ErrGrantTTL
	}
	if ttl == 0 {
		ttl = b.cfg.DefaultGrantTTL
	}
	if ttl < 0 || ttl > b.cfg.MaxGrantTTL {
		return AudienceGrant{}, ErrGrantTTL
	}

	audience := make([]string, 0, len(indicators))
	seen := make(map[string]struct{}, len(indicators))
	for _, indicator := range indicators {
		canonical, err := canonicalIndicator(indicator)
		if err != nil {
			return AudienceGrant{}, err
		}
		if _, ok := seen[canonical]; ok {
			continue
		}

		resource, ok := b.resources[canonical]
		if !ok {
			return AudienceGrant{}, ErrUnknownResource
		}
		if !resource.Active {
			return AudienceGrant{}, ErrResourceRevoked
		}

		seen[canonical] = struct{}{}
		audience = append(audience, canonical)
	}

	if len(audience) > b.cfg.MaxResourcesPerGrant {
		return AudienceGrant{}, ErrResourceBudget
	}

	grant := AudienceGrant{
		GrantID:   grantID,
		Subject:   subject,
		ClientID:  clientID,
		Audience:  audience,
		Version:   1,
		IssuedAt:  b.now,
		ExpiresAt: b.now.Add(ttl),
	}
	b.grants[grantID] = grant
	b.stats.GrantsIssued++
	return cloneGrant(grant), nil
}

// VerifyUse checks that one resource belongs to the grant audience.
func (b *ResourceAudienceBinder) VerifyUse(grantID, indicator string) (UseDecision, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.stats.Verifications++
	deny := func(err error) (UseDecision, error) {
		b.stats.Denied++
		return UseDecision{}, err
	}

	grant, ok := b.grants[grantID]
	if !ok {
		return deny(ErrGrantNotFound)
	}
	if grant.Revoked {
		return deny(ErrGrantRevoked)
	}
	if !b.now.Before(grant.ExpiresAt) {
		return deny(ErrGrantExpired)
	}

	canonical, err := canonicalIndicator(indicator)
	if err != nil {
		return deny(err)
	}
	if !grantContains(grant, canonical) {
		return deny(ErrAudienceMismatch)
	}

	resource, ok := b.resources[canonical]
	if !ok || !resource.Active {
		return deny(ErrResourceRevoked)
	}

	b.stats.Allowed++
	return UseDecision{
		GrantID:    grant.GrantID,
		Subject:    grant.Subject,
		ClientID:   grant.ClientID,
		Resource:   resource.Canonical,
		Audience:   resource.Audience,
		VerifiedAt: b.now,
	}, nil
}

// RotateGrant narrows an existing grant to a subset of its audience.
func (b *ResourceAudienceBinder) RotateGrant(grantID string, indicators []string) (AudienceGrant, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	grant, ok := b.grants[grantID]
	if !ok {
		return AudienceGrant{}, ErrGrantNotFound
	}
	if grant.Revoked {
		return AudienceGrant{}, ErrGrantRevoked
	}
	if !b.now.Before(grant.ExpiresAt) {
		return AudienceGrant{}, ErrGrantExpired
	}
	if len(indicators) == 0 {
		return AudienceGrant{}, ErrInvalidRequest
	}

	current := make(map[string]struct{}, len(grant.Audience))
	for _, canonical := range grant.Audience {
		current[canonical] = struct{}{}
	}

	audience := make([]string, 0, len(indicators))
	seen := make(map[string]struct{}, len(indicators))
	for _, indicator := range indicators {
		canonical, err := canonicalIndicator(indicator)
		if err != nil {
			return AudienceGrant{}, err
		}
		if _, ok := seen[canonical]; ok {
			continue
		}

		resource, ok := b.resources[canonical]
		if !ok {
			return AudienceGrant{}, ErrUnknownResource
		}
		if !resource.Active {
			return AudienceGrant{}, ErrResourceRevoked
		}
		if _, ok := current[canonical]; !ok {
			return AudienceGrant{}, ErrAudienceWiden
		}

		seen[canonical] = struct{}{}
		audience = append(audience, canonical)
	}

	if sameAudienceSet(audience, grant.Audience) {
		return cloneGrant(grant), nil
	}

	grant.Audience = audience
	grant.Version++
	b.grants[grantID] = grant
	return cloneGrant(grant), nil
}

// RevokeGrant marks one grant revoked.
func (b *ResourceAudienceBinder) RevokeGrant(grantID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	grant, ok := b.grants[grantID]
	if !ok {
		return ErrGrantNotFound
	}
	if grant.Revoked {
		return nil
	}
	grant.Revoked = true
	b.grants[grantID] = grant
	return nil
}

// RevokeResource marks one resource revoked and returns the affected grant count.
func (b *ResourceAudienceBinder) RevokeResource(indicator string) int {
	canonical, err := canonicalIndicator(indicator)
	if err != nil {
		return 0
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	resource, ok := b.resources[canonical]
	if !ok || !resource.Active {
		return 0
	}

	resource.Active = false
	b.resources[canonical] = resource

	affected := 0
	for _, grant := range b.grants {
		if !grant.Revoked && grantContains(grant, canonical) {
			affected++
		}
	}
	b.stats.ResourceRevocations++
	return affected
}

// GrantFor returns one grant by id.
func (b *ResourceAudienceBinder) GrantFor(grantID string) (AudienceGrant, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	grant, ok := b.grants[grantID]
	if !ok {
		return AudienceGrant{}, false
	}
	return cloneGrant(grant), true
}

// ResourceCount returns the number of registered resources, including revoked ones.
func (b *ResourceAudienceBinder) ResourceCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.resources)
}

// SweepExpired removes expired grants and returns how many were removed.
func (b *ResourceAudienceBinder) SweepExpired() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	removed := 0
	for grantID, grant := range b.grants {
		if !b.now.Before(grant.ExpiresAt) {
			delete(b.grants, grantID)
			removed++
		}
	}
	b.stats.GrantsSwept += removed
	return removed
}

// Stats returns cumulative counters.
func (b *ResourceAudienceBinder) Stats() BinderStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Snapshot exports every resource, grant and revocation marker.
func (b *ResourceAudienceBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := binderSnapshot{
		Version:   snapshotVersion,
		Config:    b.cfg,
		Now:       b.now,
		Resources: make([]Resource, 0, len(b.resources)),
		Grants:    make([]AudienceGrant, 0, len(b.grants)),
		Stats:     b.stats,
	}
	for _, resource := range b.resources {
		state.Resources = append(state.Resources, resource)
	}
	for _, grant := range b.grants {
		state.Grants = append(state.Grants, cloneGrant(grant))
	}

	sort.Slice(state.Resources, func(i, j int) bool {
		return state.Resources[i].Canonical < state.Resources[j].Canonical
	})
	sort.Slice(state.Grants, func(i, j int) bool {
		return state.Grants[i].GrantID < state.Grants[j].GrantID
	})

	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole binder state from a snapshot.
func (b *ResourceAudienceBinder) Restore(data []byte) error {
	var state binderSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	resources := make(map[string]Resource, len(state.Resources))
	for _, resource := range state.Resources {
		canonical, err := canonicalIndicator(resource.Canonical)
		if err != nil || canonical != resource.Canonical || resource.Indicator == "" {
			return ErrBadSnapshot
		}
		if _, ok := resources[canonical]; ok {
			return ErrBadSnapshot
		}
		resources[canonical] = resource
	}

	grants := make(map[string]AudienceGrant, len(state.Grants))
	for _, grant := range state.Grants {
		if grant.GrantID == "" || grant.Subject == "" || grant.ClientID == "" ||
			grant.Version < 1 || len(grant.Audience) == 0 {
			return ErrBadSnapshot
		}
		if _, ok := grants[grant.GrantID]; ok {
			return ErrBadSnapshot
		}

		seen := make(map[string]struct{}, len(grant.Audience))
		for _, audience := range grant.Audience {
			canonical, err := canonicalIndicator(audience)
			if err != nil || canonical != audience {
				return ErrBadSnapshot
			}
			if _, ok := seen[canonical]; ok {
				return ErrBadSnapshot
			}
			if _, ok := resources[canonical]; !ok {
				return ErrBadSnapshot
			}
			seen[canonical] = struct{}{}
		}

		grant.Audience = append([]string(nil), grant.Audience...)
		grants[grant.GrantID] = grant
	}

	if state.Stats.GrantsIssued < 0 || state.Stats.Verifications < 0 ||
		state.Stats.Allowed < 0 || state.Stats.Denied < 0 ||
		state.Stats.ResourceRevocations < 0 || state.Stats.GrantsSwept < 0 {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = state.Config
	b.now = state.Now
	b.resources = resources
	b.grants = grants
	b.stats = state.Stats
	return nil
}

func canonicalIndicator(indicator string) (string, error) {
	if indicator == "" || strings.Contains(indicator, "#") {
		return "", ErrBadIndicator
	}

	parsed, err := url.Parse(indicator)
	if err != nil || parsed.Opaque != "" || parsed.User != nil ||
		!strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" ||
		parsed.Hostname() == "" {
		return "", ErrBadIndicator
	}

	if hasDotSegment(parsed.Path) {
		return "", ErrBadIndicator
	}

	host := strings.ToLower(parsed.Host)
	port := parsed.Port()
	if p, err := strconv.Atoi(port); port != "" && err == nil && p == 443 {
		host = strings.TrimSuffix(host, ":"+port)
	}

	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}

	canonical := "https://" + host + path
	if parsed.RawQuery != "" {
		canonical += "?" + parsed.RawQuery
	}
	return canonical, nil
}

func hasDotSegment(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}

func grantContains(grant AudienceGrant, canonical string) bool {
	for _, audience := range grant.Audience {
		if audience == canonical {
			return true
		}
	}
	return false
}

func sameAudienceSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]struct{}, len(left))
	for _, canonical := range left {
		seen[canonical] = struct{}{}
	}
	for _, canonical := range right {
		if _, ok := seen[canonical]; !ok {
			return false
		}
	}
	return true
}

func cloneGrant(grant AudienceGrant) AudienceGrant {
	grant.Audience = append([]string(nil), grant.Audience...)
	return grant
}
