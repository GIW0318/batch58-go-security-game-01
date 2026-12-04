package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// ResourceAudienceBinder owns resource registrations and audience grants.
type ResourceAudienceBinder struct {
	cfg BinderConfig
	mu  sync.Mutex
}

// NewResourceAudienceBinder builds an empty binder with the given limits.
func NewResourceAudienceBinder(cfg BinderConfig) *ResourceAudienceBinder {
	return &ResourceAudienceBinder{cfg: cfg}
}

// Config returns the limits the binder was built with.
func (b *ResourceAudienceBinder) Config() BinderConfig {
	return b.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (b *ResourceAudienceBinder) SetNow(now time.Time) {
}

// RegisterResource canonicalizes and registers one resource indicator.
func (b *ResourceAudienceBinder) RegisterResource(indicator, audience string) (Resource, error) {
	return Resource{}, errNotImplemented
}

// ResourceFor returns one registered resource located by any equivalent indicator.
func (b *ResourceAudienceBinder) ResourceFor(indicator string) (Resource, bool) {
	return Resource{}, false
}

// IssueGrant binds one grant to a canonical resource audience.
func (b *ResourceAudienceBinder) IssueGrant(grantID, subject, clientID string, indicators []string, ttl time.Duration) (AudienceGrant, error) {
	return AudienceGrant{}, errNotImplemented
}

// VerifyUse checks that one resource belongs to the grant audience.
func (b *ResourceAudienceBinder) VerifyUse(grantID, indicator string) (UseDecision, error) {
	return UseDecision{}, errNotImplemented
}

// RotateGrant narrows an existing grant to a subset of its audience.
func (b *ResourceAudienceBinder) RotateGrant(grantID string, indicators []string) (AudienceGrant, error) {
	return AudienceGrant{}, errNotImplemented
}

// RevokeGrant marks one grant revoked.
func (b *ResourceAudienceBinder) RevokeGrant(grantID string) error {
	return errNotImplemented
}

// RevokeResource marks one resource revoked and returns the affected grant count.
func (b *ResourceAudienceBinder) RevokeResource(indicator string) int {
	return 0
}

// GrantFor returns one grant by id.
func (b *ResourceAudienceBinder) GrantFor(grantID string) (AudienceGrant, bool) {
	return AudienceGrant{}, false
}

// ResourceCount returns the number of registered resources, including revoked ones.
func (b *ResourceAudienceBinder) ResourceCount() int {
	return 0
}

// SweepExpired removes expired grants and returns how many were removed.
func (b *ResourceAudienceBinder) SweepExpired() int {
	return 0
}

// Stats returns cumulative counters.
func (b *ResourceAudienceBinder) Stats() BinderStats {
	return BinderStats{}
}

// Snapshot exports every resource, grant and revocation marker.
func (b *ResourceAudienceBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state from a snapshot.
func (b *ResourceAudienceBinder) Restore(data []byte) error {
	return errNotImplemented
}
