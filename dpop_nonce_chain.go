package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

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

type clientState struct {
	id       string
	thumb    string
	hasNonce bool
	nonce    NonceGrant
}

// DpopNonceChain owns clients, nonce generations, bound tokens and the
// bounded proof replay table.
type DpopNonceChain struct {
	cfg            DpopConfig
	now            time.Time
	mu             sync.Mutex
	clients        map[string]*clientState
	thumbprints    map[string]string
	tokens         map[string]AccessToken
	replay         map[string]time.Time
	acceptedProofs int
}

// NewDpopNonceChain builds an empty proof chain with the given limits.
func NewDpopNonceChain(cfg DpopConfig) *DpopNonceChain {
	return &DpopNonceChain{
		cfg:         cfg,
		clients:     make(map[string]*clientState),
		thumbprints: make(map[string]string),
		tokens:      make(map[string]AccessToken),
		replay:      make(map[string]time.Time),
	}
}

// Config returns the limits the chain was built with.
func (c *DpopNonceChain) Config() DpopConfig {
	return c.cfg
}

// SetNow moves the module clock used for every freshness decision.
func (c *DpopNonceChain) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func randomID(prefix string) string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(buf)
}

// RegisterClient records one client and its key thumbprint.
func (c *DpopNonceChain) RegisterClient(clientID, thumbprint string) error {
	if blank(clientID) || blank(thumbprint) {
		return ErrInvalidRequest
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.clients[clientID]; ok {
		return ErrClientExists
	}
	if _, ok := c.thumbprints[thumbprint]; ok {
		return ErrClientExists
	}
	c.clients[clientID] = &clientState{id: clientID, thumb: thumbprint}
	c.thumbprints[thumbprint] = clientID
	return nil
}

// IssueNonce issues the next nonce for one client and invalidates the
// previously active nonce.
func (c *DpopNonceChain) IssueNonce(clientID string) (NonceGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.clients[clientID]
	if !ok {
		return NonceGrant{}, ErrUnknownClient
	}
	grant := NonceGrant{
		ClientID:   clientID,
		Nonce:      randomID("nonce-"),
		Generation: client.nonce.Generation + 1,
		IssuedAt:   c.now,
		ExpiresAt:  c.now.Add(c.cfg.NonceTTL),
	}
	client.hasNonce = true
	client.nonce = grant
	return grant, nil
}

// IssueToken issues an access token bound to the client, key and request.
func (c *DpopNonceChain) IssueToken(req TokenRequest) (AccessToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.clients[req.ClientID]
	if !ok {
		return AccessToken{}, ErrUnknownClient
	}
	if req.Thumbprint != client.thumb {
		return AccessToken{}, ErrKeyMismatch
	}
	if blank(req.Method) || blank(req.URL) || req.TTL <= 0 {
		return AccessToken{}, ErrInvalidRequest
	}
	token := AccessToken{
		TokenID:    randomID("tok-"),
		ClientID:   req.ClientID,
		Thumbprint: req.Thumbprint,
		Method:     req.Method,
		URL:        req.URL,
		IssuedAt:   c.now,
		ExpiresAt:  c.now.Add(req.TTL),
	}
	c.tokens[token.TokenID] = token
	return token, nil
}

// Verify checks one proof and advances the nonce chain when it is accepted.
func (c *DpopNonceChain) Verify(proof DpopProof) (ProofResult, error) {
	if blank(proof.ClientID) || blank(proof.TokenID) || blank(proof.Thumbprint) ||
		blank(proof.Nonce) || blank(proof.JTI) || blank(proof.Method) ||
		blank(proof.URL) || proof.IssuedAt.IsZero() {
		return ProofResult{}, ErrInvalidRequest
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	client, ok := c.clients[proof.ClientID]
	if !ok {
		return ProofResult{}, ErrUnknownClient
	}
	token, ok := c.tokens[proof.TokenID]
	if !ok {
		return ProofResult{}, ErrTokenNotFound
	}
	if token.Revoked {
		return ProofResult{}, ErrTokenRevoked
	}
	if !c.now.Before(token.ExpiresAt) {
		return ProofResult{}, ErrTokenExpired
	}
	if token.ClientID != proof.ClientID {
		return ProofResult{}, ErrTokenMismatch
	}
	if token.Thumbprint != proof.Thumbprint {
		return ProofResult{}, ErrKeyMismatch
	}
	if token.Method != proof.Method || token.URL != proof.URL {
		return ProofResult{}, ErrRequestMismatch
	}
	if proof.IssuedAt.Before(c.now.Add(-c.cfg.ProofMaxAge)) ||
		proof.IssuedAt.After(c.now.Add(c.cfg.ClockSkew)) {
		return ProofResult{}, ErrProofStale
	}
	if !client.hasNonce {
		return ProofResult{}, ErrNonceMissing
	}
	if client.nonce.Nonce != proof.Nonce {
		return ProofResult{}, ErrNonceStale
	}
	if !c.now.Before(client.nonce.ExpiresAt) {
		return ProofResult{}, ErrNonceExpired
	}
	if expiry, ok := c.replay[proof.JTI]; ok && c.now.Before(expiry) {
		return ProofResult{}, ErrProofReplay
	}
	if _, ok := c.replay[proof.JTI]; !ok && len(c.replay) >= c.cfg.MaxReplayEntries {
		return ProofResult{}, ErrReplayBudget
	}

	next := NonceGrant{
		ClientID:   proof.ClientID,
		Nonce:      randomID("nonce-"),
		Generation: client.nonce.Generation + 1,
		IssuedAt:   c.now,
		ExpiresAt:  c.now.Add(c.cfg.NonceTTL),
	}
	client.nonce = next
	c.replay[proof.JTI] = c.now.Add(c.cfg.ProofMaxAge)
	c.acceptedProofs++
	return ProofResult{
		ClientID:   proof.ClientID,
		TokenID:    proof.TokenID,
		JTI:        proof.JTI,
		NextNonce:  next.Nonce,
		Generation: next.Generation,
		AcceptedAt: c.now,
	}, nil
}

// RevokeToken revokes one access token.
func (c *DpopNonceChain) RevokeToken(tokenID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	token, ok := c.tokens[tokenID]
	if !ok {
		return ErrTokenNotFound
	}
	if token.Revoked {
		return ErrTokenRevoked
	}
	token.Revoked = true
	c.tokens[tokenID] = token
	return nil
}

// TokenInfo returns one access token copy.
func (c *DpopNonceChain) TokenInfo(tokenID string) (AccessToken, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	token, ok := c.tokens[tokenID]
	return token, ok
}

// NonceInfo returns the active nonce of one client when it is still valid.
func (c *DpopNonceChain) NonceInfo(clientID string) (NonceGrant, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.clients[clientID]
	if !ok || !client.hasNonce || !c.now.Before(client.nonce.ExpiresAt) {
		return NonceGrant{}, false
	}
	return client.nonce, true
}

// ReplayStats reports replay table occupancy and accepted proof count.
func (c *DpopNonceChain) ReplayStats() ReplayStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ReplayStats{
		ReplayEntries:  len(c.replay),
		AcceptedProofs: c.acceptedProofs,
		Clients:        len(c.clients),
	}
}

// SweepExpired drops replay entries whose retention window has passed.
func (c *DpopNonceChain) SweepExpired() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for jti, expiry := range c.replay {
		if !c.now.Before(expiry) {
			delete(c.replay, jti)
			removed++
		}
	}
	return removed
}

type snapshotClient struct {
	ClientID   string
	Thumbprint string
	HasNonce   bool
	Nonce      NonceGrant
}

type snapshotReplayEntry struct {
	JTI       string
	ExpiresAt time.Time
}

type snapshotState struct {
	Config         DpopConfig
	Now            time.Time
	Clients        []snapshotClient
	Tokens         []AccessToken
	Replay         []snapshotReplayEntry
	AcceptedProofs int
}

// Snapshot exports clients, nonces, tokens and the replay table.
func (c *DpopNonceChain) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := snapshotState{
		Config:         c.cfg,
		Now:            c.now,
		Clients:        make([]snapshotClient, 0, len(c.clients)),
		Tokens:         make([]AccessToken, 0, len(c.tokens)),
		Replay:         make([]snapshotReplayEntry, 0, len(c.replay)),
		AcceptedProofs: c.acceptedProofs,
	}
	for _, client := range c.clients {
		state.Clients = append(state.Clients, snapshotClient{
			ClientID:   client.id,
			Thumbprint: client.thumb,
			HasNonce:   client.hasNonce,
			Nonce:      client.nonce,
		})
	}
	for _, token := range c.tokens {
		state.Tokens = append(state.Tokens, token)
	}
	for jti, expiry := range c.replay {
		state.Replay = append(state.Replay, snapshotReplayEntry{JTI: jti, ExpiresAt: expiry})
	}
	return json.Marshal(state)
}

// Restore replaces the whole chain state from a snapshot.
func (c *DpopNonceChain) Restore(data []byte) error {
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	clients := make(map[string]*clientState, len(state.Clients))
	thumbprints := make(map[string]string, len(state.Clients))
	for _, sc := range state.Clients {
		clients[sc.ClientID] = &clientState{
			id:       sc.ClientID,
			thumb:    sc.Thumbprint,
			hasNonce: sc.HasNonce,
			nonce:    sc.Nonce,
		}
		thumbprints[sc.Thumbprint] = sc.ClientID
	}
	tokens := make(map[string]AccessToken, len(state.Tokens))
	for _, token := range state.Tokens {
		tokens[token.TokenID] = token
	}
	replay := make(map[string]time.Time, len(state.Replay))
	for _, entry := range state.Replay {
		replay[entry.JTI] = entry.ExpiresAt
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = state.Config
	c.now = state.Now
	c.clients = clients
	c.thumbprints = thumbprints
	c.tokens = tokens
	c.replay = replay
	c.acceptedProofs = state.AcceptedProofs
	return nil
}
