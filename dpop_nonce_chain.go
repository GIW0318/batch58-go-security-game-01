package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering clients, issuing credentials and
// verifying proof-of-possession evidence.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrUnknownClient   = errors.New("unknown client")
	ErrClientExists    = errors.New("client or key thumbprint already registered")
	ErrKeyMismatch     = errors.New("key thumbprint mismatch")
	ErrTokenNotFound   = errors.New("access token not found")
	ErrTokenRevoked    = errors.New("access token revoked")
	ErrTokenExpired    = errors.New("access token expired")
	ErrTokenMismatch   = errors.New("access token belongs to another client")
	ErrRequestMismatch = errors.New("proof method or address does not match the token")
	ErrProofStale      = errors.New("proof outside the accepted time window")
	ErrNonceMissing    = errors.New("client has no active nonce")
	ErrNonceStale      = errors.New("nonce was superseded or already used")
	ErrNonceExpired    = errors.New("nonce expired")
	ErrProofReplay     = errors.New("proof identifier already accepted")
	ErrReplayBudget    = errors.New("proof replay table budget exhausted")
	ErrBadSnapshot     = errors.New("malformed proof chain snapshot")
)

// DpopConfig carries the nonce lifetime, the proof freshness window, the
// accepted clock skew and the bound on the replay table.
type DpopConfig struct {
	NonceTTL         time.Duration
	ProofMaxAge      time.Duration
	ClockSkew        time.Duration
	MaxReplayEntries int
}

// DpopClient is a caller together with the key thumbprint it registered.
type DpopClient struct {
	ClientID   string
	Thumbprint string
}

// NonceGrant is one server nonce handed to a client.
type NonceGrant struct {
	ClientID   string
	Nonce      string
	Generation int
	IssuedAt   time.Time
	ExpiresAt  time.Time
}

// TokenRequest asks for an access token bound to a client, a key thumbprint
// and one request method and address.
type TokenRequest struct {
	ClientID   string
	Thumbprint string
	Method     string
	URL        string
	TTL        time.Duration
}

// AccessToken is the bound credential returned to a client.
type AccessToken struct {
	TokenID    string
	ClientID   string
	Thumbprint string
	Method     string
	URL        string
	IssuedAt   time.Time
	ExpiresAt  time.Time
	Revoked    bool
}

// DpopProof is one proof-of-possession assertion presented with a request.
type DpopProof struct {
	ClientID   string
	TokenID    string
	Thumbprint string
	Nonce      string
	JTI        string
	Method     string
	URL        string
	IssuedAt   time.Time
}

// ProofResult describes an accepted proof and the next nonce in the chain.
type ProofResult struct {
	ClientID   string
	TokenID    string
	JTI        string
	NextNonce  string
	Generation int
	AcceptedAt time.Time
}

// ReplayStats reports the current size of the proof replay table.
type ReplayStats struct {
	ReplayEntries  int
	AcceptedProofs int
	Clients        int
}

// DpopNonceChain owns clients, nonce generations, bound tokens and the
// bounded proof replay table.
type DpopNonceChain struct {
	cfg DpopConfig
	now time.Time
	mu  sync.Mutex
}

// NewDpopNonceChain builds an empty proof chain with the given limits.
func NewDpopNonceChain(cfg DpopConfig) *DpopNonceChain {
	return &DpopNonceChain{cfg: cfg}
}

// Config returns the limits the chain was built with.
func (c *DpopNonceChain) Config() DpopConfig {
	return c.cfg
}

// SetNow moves the module clock used for every freshness decision.
func (c *DpopNonceChain) SetNow(now time.Time) {
	c.now = now
}

// RegisterClient records one client and its key thumbprint.
func (c *DpopNonceChain) RegisterClient(clientID, thumbprint string) error {
	return errNotImplemented
}

// IssueNonce issues the next nonce for one client and invalidates the
// previously active nonce.
func (c *DpopNonceChain) IssueNonce(clientID string) (NonceGrant, error) {
	return NonceGrant{}, errNotImplemented
}

// IssueToken issues an access token bound to the client, key and request.
func (c *DpopNonceChain) IssueToken(req TokenRequest) (AccessToken, error) {
	return AccessToken{}, errNotImplemented
}

// Verify checks one proof and advances the nonce chain when it is accepted.
func (c *DpopNonceChain) Verify(proof DpopProof) (ProofResult, error) {
	return ProofResult{}, errNotImplemented
}

// RevokeToken revokes one access token.
func (c *DpopNonceChain) RevokeToken(tokenID string) error {
	return errNotImplemented
}

// TokenInfo returns one access token copy.
func (c *DpopNonceChain) TokenInfo(tokenID string) (AccessToken, bool) {
	return AccessToken{}, false
}

// NonceInfo returns the active nonce of one client when it is still valid.
func (c *DpopNonceChain) NonceInfo(clientID string) (NonceGrant, bool) {
	return NonceGrant{}, false
}

// ReplayStats reports replay table occupancy and accepted proof count.
func (c *DpopNonceChain) ReplayStats() ReplayStats {
	return ReplayStats{}
}

// SweepExpired drops replay entries whose retention window has passed.
func (c *DpopNonceChain) SweepExpired() int {
	return 0
}

// Snapshot exports clients, nonces, tokens and the replay table.
func (c *DpopNonceChain) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole chain state from a snapshot.
func (c *DpopNonceChain) Restore(data []byte) error {
	return errNotImplemented
}
