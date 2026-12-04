package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// QuicCIDRegistry owns connection identifiers, retirement watermarks and
// validated paths for one connection.
type QuicCIDRegistry struct {
	cfg CIDConfig
	now time.Time
	mu  sync.Mutex
}

// NewQuicCIDRegistry builds an empty registry.
func NewQuicCIDRegistry(cfg CIDConfig) *QuicCIDRegistry {
	return &QuicCIDRegistry{cfg: cfg}
}

// Config returns the configuration the registry was built with.
func (r *QuicCIDRegistry) Config() CIDConfig {
	return r.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (r *QuicCIDRegistry) SetNow(now time.Time) {
	r.now = now
}

// IssueLocal registers one locally chosen connection identifier.
func (r *QuicCIDRegistry) IssueLocal(seq uint64, cid string) (LocalCID, error) {
	return LocalCID{}, errNotImplemented
}

// RegisterPeer registers one peer supplied connection identifier.
func (r *QuicCIDRegistry) RegisterPeer(seq uint64, retirePriorTo uint64, cid string) (PeerCID, error) {
	return PeerCID{}, errNotImplemented
}

// RetireLocal retires one local identifier.
func (r *QuicCIDRegistry) RetireLocal(cid string) bool {
	return false
}

// RetirePeer retires one peer identifier.
func (r *QuicCIDRegistry) RetirePeer(cid string) bool {
	return false
}

// AdvancePeerRetirePriorTo raises the peer retirement watermark.
func (r *QuicCIDRegistry) AdvancePeerRetirePriorTo(seq uint64) (int, error) {
	return 0, errNotImplemented
}

// RouteInbound decides whether an inbound packet on a path is accepted.
func (r *QuicCIDRegistry) RouteInbound(cid string, path PathInfo) (RouteDecision, error) {
	return RouteDecision{}, errNotImplemented
}

// ConfirmPath resolves one path challenge and binds the path.
func (r *QuicCIDRegistry) ConfirmPath(token string, path PathInfo) (bool, error) {
	return false, errNotImplemented
}

// LookupLocal returns one local identifier.
func (r *QuicCIDRegistry) LookupLocal(cid string) (LocalCID, bool) {
	return LocalCID{}, false
}

// LookupPeer returns one peer identifier.
func (r *QuicCIDRegistry) LookupPeer(cid string) (PeerCID, bool) {
	return PeerCID{}, false
}

// ActiveLocalCount returns the number of active local identifiers.
func (r *QuicCIDRegistry) ActiveLocalCount() int {
	return 0
}

// ActivePeerCount returns the number of active peer identifiers.
func (r *QuicCIDRegistry) ActivePeerCount() int {
	return 0
}

// Snapshot exports identifiers, watermarks, path bindings and challenges.
func (r *QuicCIDRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *QuicCIDRegistry) Restore(data []byte) error {
	return errNotImplemented
}
