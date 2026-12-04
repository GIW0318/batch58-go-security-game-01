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

// Errors reported by the connection identifier registry.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrCIDExists            = errors.New("connection id already registered")
	ErrSeqNotIncreasing     = errors.New("sequence number not increasing")
	ErrLocalLimit           = errors.New("active local id limit reached")
	ErrPeerLimit            = errors.New("active peer id limit reached")
	ErrUnknownCID           = errors.New("unknown connection id")
	ErrCIDRetired           = errors.New("connection id retired")
	ErrPeerMismatch         = errors.New("peer mismatch")
	ErrInvalidRetirePriorTo = errors.New("invalid retire prior to")
	ErrChallengeInvalid     = errors.New("path challenge invalid")
	ErrChallengeExpired     = errors.New("path challenge expired")
	ErrBadSnapshot          = errors.New("malformed registry snapshot")
)

// Route actions.
const (
	RouteAccept    = "accept"
	RouteChallenge = "challenge"
)

const snapshotVersion = 1

// CIDConfig carries the peer identity and the identifier budgets.
type CIDConfig struct {
	PeerID         string
	MaxActiveLocal int
	MaxActivePeer  int
	ChallengeTTL   time.Duration
	BindingTTL     time.Duration
}

// LocalCID is one connection identifier issued to the peer.
type LocalCID struct {
	CID       string
	Seq       uint64
	IssuedAt  time.Time
	Retired   bool
	RetiredAt time.Time
}

// PeerCID is one connection identifier supplied by the peer.
type PeerCID struct {
	CID          string
	Seq          uint64
	RegisteredAt time.Time
	Retired      bool
	RetiredAt    time.Time
}

// PathInfo is one observed network path for an inbound packet.
type PathInfo struct {
	PeerID     string
	RemoteAddr string
	Token      string
}

// RouteDecision tells the caller whether the packet may be accepted or
// whether a path challenge must be answered first.
type RouteDecision struct {
	CID       string
	Action    string
	Token     string
	ExpiresAt time.Time
}

type pathRef struct {
	CID  string
	Addr string
}

type pathBinding struct {
	CID       string    `json:"cid"`
	PeerID    string    `json:"peer_id"`
	Addr      string    `json:"addr"`
	BoundAt   time.Time `json:"bound_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type pathChallenge struct {
	Token     string    `json:"token"`
	CID       string    `json:"cid"`
	PeerID    string    `json:"peer_id"`
	Addr      string    `json:"addr"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
}

type snapshotData struct {
	Version           int                      `json:"version"`
	LocalSeq          uint64                   `json:"local_seq"`
	PeerSeq           uint64                   `json:"peer_seq"`
	PeerRetirePriorTo uint64                   `json:"peer_retire_prior_to"`
	Locals            map[string]LocalCID      `json:"locals"`
	Peers             map[string]PeerCID       `json:"peers"`
	Bindings          map[string]pathBinding   `json:"bindings"`
	Challenges        map[string]pathChallenge `json:"challenges"`
}

// QuicCIDRegistry owns connection identifiers, retirement watermarks and
// validated paths for one connection.
type QuicCIDRegistry struct {
	cfg       CIDConfig
	now       time.Time
	mu        sync.Mutex
	localSeq  uint64
	peerSeq   uint64
	peerWater uint64

	locals          map[string]LocalCID
	peers           map[string]PeerCID
	bindings        map[string]pathBinding
	challenges      map[string]pathChallenge
	latestChallenge map[pathRef]string
}

// NewQuicCIDRegistry builds an empty registry.
func NewQuicCIDRegistry(cfg CIDConfig) *QuicCIDRegistry {
	return &QuicCIDRegistry{
		cfg:             cfg,
		locals:          make(map[string]LocalCID),
		peers:           make(map[string]PeerCID),
		bindings:        make(map[string]pathBinding),
		challenges:      make(map[string]pathChallenge),
		latestChallenge: make(map[pathRef]string),
	}
}

// Config returns the configuration the registry was built with.
func (r *QuicCIDRegistry) Config() CIDConfig {
	return r.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (r *QuicCIDRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

func (r *QuicCIDRegistry) currentTimeLocked() time.Time {
	if r.now.IsZero() {
		return time.Now()
	}
	return r.now
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func newChallengeToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func (r *QuicCIDRegistry) activeLocalCountLocked() int {
	count := 0
	for _, record := range r.locals {
		if !record.Retired {
			count++
		}
	}
	return count
}

func (r *QuicCIDRegistry) activePeerCountLocked() int {
	count := 0
	for _, record := range r.peers {
		if !record.Retired {
			count++
		}
	}
	return count
}

func (r *QuicCIDRegistry) issueChallengeLocked(cid string, path PathInfo, now time.Time) (RouteDecision, error) {
	token, err := newChallengeToken()
	if err != nil {
		return RouteDecision{}, err
	}
	expiresAt := now.Add(r.cfg.ChallengeTTL)
	ref := pathRef{CID: cid, Addr: path.RemoteAddr}
	if previousToken, exists := r.latestChallenge[ref]; exists {
		delete(r.challenges, previousToken)
	}
	challenge := pathChallenge{
		Token:     token,
		CID:       cid,
		PeerID:    path.PeerID,
		Addr:      path.RemoteAddr,
		IssuedAt:  now,
		ExpiresAt: expiresAt,
	}
	r.challenges[token] = challenge
	r.latestChallenge[ref] = token
	return RouteDecision{
		CID:       cid,
		Action:    RouteChallenge,
		Token:     token,
		ExpiresAt: expiresAt,
	}, nil
}

func (r *QuicCIDRegistry) discardLocalPathStateLocked(cid string) {
	delete(r.bindings, cid)
	for token, challenge := range r.challenges {
		if challenge.CID != cid {
			continue
		}
		delete(r.challenges, token)
		delete(r.latestChallenge, pathRef{CID: cid, Addr: challenge.Addr})
	}
}

// IssueLocal registers one locally chosen connection identifier.
func (r *QuicCIDRegistry) IssueLocal(seq uint64, cid string) (LocalCID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(cid) {
		return LocalCID{}, ErrInvalidRequest
	}
	if len(r.locals) > 0 && seq <= r.localSeq {
		return LocalCID{}, ErrSeqNotIncreasing
	}
	if _, exists := r.locals[cid]; exists {
		return LocalCID{}, ErrCIDExists
	}
	if _, exists := r.peers[cid]; exists {
		return LocalCID{}, ErrCIDExists
	}
	if r.activeLocalCountLocked() >= r.cfg.MaxActiveLocal {
		return LocalCID{}, ErrLocalLimit
	}

	now := r.currentTimeLocked()
	record := LocalCID{
		CID:      cid,
		Seq:      seq,
		IssuedAt: now,
	}
	r.locals[cid] = record
	r.localSeq = seq
	return record, nil
}

// RegisterPeer registers one peer supplied connection identifier.
func (r *QuicCIDRegistry) RegisterPeer(seq uint64, retirePriorTo uint64, cid string) (PeerCID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(cid) {
		return PeerCID{}, ErrInvalidRequest
	}
	if len(r.peers) > 0 && seq <= r.peerSeq {
		return PeerCID{}, ErrSeqNotIncreasing
	}
	if seq < r.peerWater {
		return PeerCID{}, ErrCIDRetired
	}
	if retirePriorTo > seq || retirePriorTo < r.peerWater {
		return PeerCID{}, ErrInvalidRetirePriorTo
	}
	if _, exists := r.locals[cid]; exists {
		return PeerCID{}, ErrCIDExists
	}
	if _, exists := r.peers[cid]; exists {
		return PeerCID{}, ErrCIDExists
	}

	activeAfterRegistration := r.activePeerCountLocked()
	for _, record := range r.peers {
		if !record.Retired && record.Seq < retirePriorTo {
			activeAfterRegistration--
		}
	}
	activeAfterRegistration++
	if activeAfterRegistration > r.cfg.MaxActivePeer {
		return PeerCID{}, ErrPeerLimit
	}

	now := r.currentTimeLocked()
	for existingCID, record := range r.peers {
		if !record.Retired && record.Seq < retirePriorTo {
			record.Retired = true
			record.RetiredAt = now
			r.peers[existingCID] = record
		}
	}

	record := PeerCID{
		CID:          cid,
		Seq:          seq,
		RegisteredAt: now,
	}
	r.peers[cid] = record
	r.peerSeq = seq
	r.peerWater = retirePriorTo
	return record, nil
}

// RetireLocal retires one local identifier.
func (r *QuicCIDRegistry) RetireLocal(cid string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.locals[cid]
	if !exists || record.Retired {
		return false
	}
	record.Retired = true
	record.RetiredAt = r.currentTimeLocked()
	r.locals[cid] = record
	r.discardLocalPathStateLocked(cid)
	return true
}

// RetirePeer retires one peer identifier.
func (r *QuicCIDRegistry) RetirePeer(cid string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.peers[cid]
	if !exists || record.Retired {
		return false
	}
	record.Retired = true
	record.RetiredAt = r.currentTimeLocked()
	r.peers[cid] = record
	return true
}

// AdvancePeerRetirePriorTo raises the peer retirement watermark.
func (r *QuicCIDRegistry) AdvancePeerRetirePriorTo(seq uint64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if seq < r.peerWater {
		return 0, ErrInvalidRetirePriorTo
	}

	now := r.currentTimeLocked()
	retiredCount := 0
	for cid, record := range r.peers {
		if record.Retired || record.Seq >= seq {
			continue
		}
		record.Retired = true
		record.RetiredAt = now
		r.peers[cid] = record
		retiredCount++
	}
	r.peerWater = seq
	return retiredCount, nil
}

// RouteInbound decides whether an inbound packet on a path is accepted.
func (r *QuicCIDRegistry) RouteInbound(cid string, path PathInfo) (RouteDecision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	local, exists := r.locals[cid]
	if !exists {
		return RouteDecision{}, ErrUnknownCID
	}
	if local.Retired {
		return RouteDecision{}, ErrCIDRetired
	}
	if isBlank(path.PeerID) || isBlank(path.RemoteAddr) {
		return RouteDecision{}, ErrInvalidRequest
	}
	if path.PeerID != r.cfg.PeerID {
		return RouteDecision{}, ErrPeerMismatch
	}

	now := r.currentTimeLocked()
	if binding, exists := r.bindings[cid]; exists {
		bound := now.Before(binding.ExpiresAt)
		if bound && binding.Addr == path.RemoteAddr && binding.PeerID == path.PeerID {
			return RouteDecision{CID: cid, Action: RouteAccept}, nil
		}
		if !bound {
			delete(r.bindings, cid)
		}
	}

	return r.issueChallengeLocked(cid, path, now)
}

// ConfirmPath resolves one path challenge and binds the path.
func (r *QuicCIDRegistry) ConfirmPath(token string, path PathInfo) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	challenge, exists := r.challenges[token]
	if !exists {
		return false, ErrChallengeInvalid
	}
	local, exists := r.locals[challenge.CID]
	if !exists || local.Retired {
		return false, ErrChallengeInvalid
	}
	if path.PeerID != challenge.PeerID || path.RemoteAddr != challenge.Addr {
		return false, ErrChallengeInvalid
	}

	now := r.currentTimeLocked()
	if !now.Before(challenge.ExpiresAt) {
		return false, ErrChallengeExpired
	}
	if challenge.Used {
		return false, ErrChallengeInvalid
	}

	challenge.Used = true
	r.challenges[token] = challenge
	r.bindings[challenge.CID] = pathBinding{
		CID:       challenge.CID,
		PeerID:    challenge.PeerID,
		Addr:      challenge.Addr,
		BoundAt:   now,
		ExpiresAt: now.Add(r.cfg.BindingTTL),
	}
	return true, nil
}

// LookupLocal returns one local identifier.
func (r *QuicCIDRegistry) LookupLocal(cid string) (LocalCID, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.locals[cid]
	return record, exists
}

// LookupPeer returns one peer identifier.
func (r *QuicCIDRegistry) LookupPeer(cid string) (PeerCID, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.peers[cid]
	return record, exists
}

// ActiveLocalCount returns the number of active local identifiers.
func (r *QuicCIDRegistry) ActiveLocalCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.activeLocalCountLocked()
}

// ActivePeerCount returns the number of active peer identifiers.
func (r *QuicCIDRegistry) ActivePeerCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.activePeerCountLocked()
}

func validateSnapshot(snapshot *snapshotData) error {
	for cid, record := range snapshot.Locals {
		if cid == "" || record.CID != cid || isBlank(cid) {
			return ErrBadSnapshot
		}
	}
	for cid, record := range snapshot.Peers {
		if cid == "" || record.CID != cid || isBlank(cid) {
			return ErrBadSnapshot
		}
		if _, duplicated := snapshot.Locals[cid]; duplicated {
			return ErrBadSnapshot
		}
		if record.Seq < snapshot.PeerRetirePriorTo && !record.Retired {
			return ErrBadSnapshot
		}
	}
	for cid, binding := range snapshot.Bindings {
		local, exists := snapshot.Locals[cid]
		if !exists || local.Retired || binding.CID != cid || isBlank(binding.PeerID) || isBlank(binding.Addr) {
			return ErrBadSnapshot
		}
	}
	for token, challenge := range snapshot.Challenges {
		if token == "" || challenge.Token != token || isBlank(challenge.CID) || isBlank(challenge.PeerID) || isBlank(challenge.Addr) {
			return ErrBadSnapshot
		}
		local, exists := snapshot.Locals[challenge.CID]
		if !exists || local.Retired {
			return ErrBadSnapshot
		}
	}
	return nil
}

func decodeSnapshot(data []byte) (*snapshotData, error) {
	if len(data) == 0 || isBlank(string(data)) {
		return nil, ErrBadSnapshot
	}
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion ||
		snapshot.Locals == nil ||
		snapshot.Peers == nil ||
		snapshot.Bindings == nil ||
		snapshot.Challenges == nil {
		return nil, ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return nil, ErrBadSnapshot
	}
	return &snapshot, nil
}

// Snapshot exports identifiers, watermarks, path bindings and challenges.
func (r *QuicCIDRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotData{
		Version:           snapshotVersion,
		LocalSeq:          r.localSeq,
		PeerSeq:           r.peerSeq,
		PeerRetirePriorTo: r.peerWater,
		Locals:            r.locals,
		Peers:             r.peers,
		Bindings:          r.bindings,
		Challenges:        r.challenges,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole registry state from a snapshot.
func (r *QuicCIDRegistry) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.localSeq = snapshot.LocalSeq
	r.peerSeq = snapshot.PeerSeq
	r.peerWater = snapshot.PeerRetirePriorTo
	r.locals = snapshot.Locals
	r.peers = snapshot.Peers
	r.bindings = snapshot.Bindings
	r.challenges = snapshot.Challenges
	r.latestChallenge = make(map[pathRef]string, len(snapshot.Challenges))
	for token, challenge := range snapshot.Challenges {
		ref := pathRef{CID: challenge.CID, Addr: challenge.Addr}
		previousToken, exists := r.latestChallenge[ref]
		if !exists || snapshot.Challenges[previousToken].IssuedAt.Before(challenge.IssuedAt) {
			r.latestChallenge[ref] = token
		}
	}
	return nil
}
