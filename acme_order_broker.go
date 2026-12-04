package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the order broker.
var (
	ErrInvalidAccount     = errors.New("invalid account")
	ErrNonceLimit         = errors.New("unused nonce limit reached")
	ErrNonceUnknown       = errors.New("nonce not issued")
	ErrNonceUsed          = errors.New("nonce already used")
	ErrNonceExpired       = errors.New("nonce expired")
	ErrNonceAccount       = errors.New("nonce issued to another account")
	ErrInvalidOrder       = errors.New("invalid order request")
	ErrInvalidIdentifiers = errors.New("invalid identifier set")
	ErrOrderLimit         = errors.New("pending order limit reached")
	ErrOrderNotFound      = errors.New("order not found")
	ErrAuthzNotFound      = errors.New("authorization not found")
	ErrInvalidChallenge   = errors.New("unsupported challenge type")
	ErrAuthzAlreadyValid  = errors.New("authorization already valid")
	ErrOrderNotReady      = errors.New("order is not ready")
	ErrInvalidCsr         = errors.New("invalid csr digest")
	ErrOrderAlreadyValid  = errors.New("order already finalized")
	ErrOrderExpired       = errors.New("order expired")
	ErrBadSnapshot        = errors.New("malformed broker snapshot")
)

// Order status values.
const (
	OrderPending    = "pending"
	OrderReady      = "ready"
	OrderProcessing = "processing"
	OrderValid      = "valid"
	OrderInvalid    = "invalid"
	OrderExpired    = "expired"
)

// Authorization status values.
const (
	AuthzPending = "pending"
	AuthzValid   = "valid"
)

// BrokerConfig carries the nonce, order and identifier limits.
type BrokerConfig struct {
	NonceTTL                   time.Duration
	OrderTTL                   time.Duration
	MaxUnusedNoncesPerAccount  int
	MaxPendingOrdersPerAccount int
	MaxIdentifiers             int
	AllowedChallenges          []string
}

// Nonce is one issued anti-replay value.
type Nonce struct {
	Value     string
	AccountID string
	ExpiresAt time.Time
}

// NewOrderRequest is one order creation request.
type NewOrderRequest struct {
	AccountID   string
	Nonce       string
	OrderKey    string
	Identifiers []string
}

// Order is one certificate order.
type Order struct {
	ID          string
	AccountID   string
	OrderKey    string
	Identifiers []string
	Status      string
	AuthzIDs    []string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// Authorization is one identifier authorization.
type Authorization struct {
	ID         string
	OrderID    string
	Identifier string
	Status     string
}

// Certificate is one issued certificate summary.
type Certificate struct {
	ID        string
	OrderID   string
	CSRDigest string
	IssuedAt  time.Time
}

// BrokerStats is a read-only summary of the broker.
type BrokerStats struct {
	Nonces       int
	UsedNonces   int
	Orders       int
	Pending      int
	Certificates int
}

// AcmeOrderBroker owns nonce consumption, authorization progress and issuance.
type AcmeOrderBroker struct {
	cfg BrokerConfig
	now time.Time
}

// NewAcmeOrderBroker builds an empty broker with the given limits.
func NewAcmeOrderBroker(cfg BrokerConfig) *AcmeOrderBroker {
	return &AcmeOrderBroker{cfg: cfg}
}

// Config returns the limits the broker was built with.
func (b *AcmeOrderBroker) Config() BrokerConfig {
	return b.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (b *AcmeOrderBroker) SetNow(now time.Time) {
	b.now = now
}

// IssueNonce creates one anti-replay nonce for an account.
func (b *AcmeOrderBroker) IssueNonce(accountID string) (Nonce, error) {
	return Nonce{}, errNotImplemented
}

// NewOrder validates the nonce and creates one pending order.
func (b *AcmeOrderBroker) NewOrder(req NewOrderRequest) (Order, error) {
	return Order{}, errNotImplemented
}

// GetOrder returns one order by identifier.
func (b *AcmeOrderBroker) GetOrder(orderID string) (Order, bool) {
	return Order{}, false
}

// GetAuthorization returns one authorization by identifier.
func (b *AcmeOrderBroker) GetAuthorization(authzID string) (Authorization, bool) {
	return Authorization{}, false
}

// CompleteChallenge marks one challenge valid and readies the order when complete.
func (b *AcmeOrderBroker) CompleteChallenge(authzID string, challengeType string) (Authorization, error) {
	return Authorization{}, errNotImplemented
}

// Finalize binds a csr digest and issues the certificate once.
func (b *AcmeOrderBroker) Finalize(orderID string, csrDigest string) (Certificate, error) {
	return Certificate{}, errNotImplemented
}

// GetCertificate returns the certificate of one order.
func (b *AcmeOrderBroker) GetCertificate(orderID string) (Certificate, bool) {
	return Certificate{}, false
}

// PendingOrders returns the number of non-terminal orders of one account.
func (b *AcmeOrderBroker) PendingOrders(accountID string) int {
	return 0
}

// SweepExpired marks overdue orders as expired.
func (b *AcmeOrderBroker) SweepExpired() int {
	return 0
}

// Stats returns the summary of the broker.
func (b *AcmeOrderBroker) Stats() BrokerStats {
	return BrokerStats{}
}

// Snapshot exports nonces, orders, authorizations and certificates.
func (b *AcmeOrderBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole broker state from a snapshot.
func (b *AcmeOrderBroker) Restore(data []byte) error {
	return errNotImplemented
}
