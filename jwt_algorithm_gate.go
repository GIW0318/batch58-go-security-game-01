package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
type JwtAlgorithmGate struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewJwtAlgorithmGate builds an empty gate with the given budgets.
func NewJwtAlgorithmGate(cfg GateConfig) *JwtAlgorithmGate {
	return &JwtAlgorithmGate{cfg: cfg}
}

// Config returns the budgets the gate was built with.
func (g *JwtAlgorithmGate) Config() GateConfig {
	return g.cfg
}

// PutPolicy registers or replaces one issuer policy.
func (g *JwtAlgorithmGate) PutPolicy(policy IssuerPolicy) error {
	return errNotImplemented
}

// PolicyFor returns one issuer policy.
func (g *JwtAlgorithmGate) PolicyFor(issuer string) (IssuerPolicy, bool) {
	return IssuerPolicy{}, false
}

// AddKey registers one signing key generation.
func (g *JwtAlgorithmGate) AddKey(key SigningKey) error {
	return errNotImplemented
}

// RotateIssuer applies one policy and key batch atomically.
func (g *JwtAlgorithmGate) RotateIssuer(issuer string, policy IssuerPolicy, keys []SigningKey) error {
	return errNotImplemented
}

// RetireKey marks one signing key retired.
func (g *JwtAlgorithmGate) RetireKey(issuer, kid string) error {
	return errNotImplemented
}

// RevokeKey marks one signing key revoked.
func (g *JwtAlgorithmGate) RevokeKey(issuer, kid string) error {
	return errNotImplemented
}

// Inspect checks one token header against the issuer policy and key registry.
func (g *JwtAlgorithmGate) Inspect(issuer string, header TokenHeader) (Inspection, error) {
	return Inspection{}, errNotImplemented
}

// KeyFor returns one registered key by issuer and kid.
func (g *JwtAlgorithmGate) KeyFor(issuer, kid string) (KeyRef, bool) {
	return KeyRef{}, false
}

// IssuerCount returns the number of registered issuers.
func (g *JwtAlgorithmGate) IssuerCount() int {
	return 0
}

// KeyCount returns the number of registered keys of one issuer.
func (g *JwtAlgorithmGate) KeyCount(issuer string) int {
	return 0
}

// Stats returns cumulative counters.
func (g *JwtAlgorithmGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports policies, keys, tombstones and counters.
func (g *JwtAlgorithmGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *JwtAlgorithmGate) Restore(data []byte) error {
	return errNotImplemented
}
