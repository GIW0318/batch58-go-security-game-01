package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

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

const snapshotVersion = 1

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

type nonceRecord struct {
	Value     string    `json:"value"`
	AccountID string    `json:"account_id"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
}

type snapshotData struct {
	Version        int                       `json:"version"`
	NonceSeq       uint64                    `json:"nonce_seq"`
	OrderSeq       uint64                    `json:"order_seq"`
	Nonces         map[string]*nonceRecord   `json:"nonces"`
	Orders         map[string]*Order         `json:"orders"`
	OrderKeys      map[string]string         `json:"order_keys"`
	Authorizations map[string]*Authorization `json:"authorizations"`
	Certificates   map[string]*Certificate   `json:"certificates"`
}

// AcmeOrderBroker owns nonce consumption, authorization progress and issuance.
type AcmeOrderBroker struct {
	cfg BrokerConfig
	now time.Time

	mu sync.Mutex

	nonceSeq uint64
	orderSeq uint64

	nonces         map[string]*nonceRecord
	orders         map[string]*Order
	orderKeys      map[string]string
	authorizations map[string]*Authorization
	certificates   map[string]*Certificate
}

// NewAcmeOrderBroker builds an empty broker with the given limits.
func NewAcmeOrderBroker(cfg BrokerConfig) *AcmeOrderBroker {
	return &AcmeOrderBroker{
		cfg:            cloneConfig(cfg),
		nonces:         make(map[string]*nonceRecord),
		orders:         make(map[string]*Order),
		orderKeys:      make(map[string]string),
		authorizations: make(map[string]*Authorization),
		certificates:   make(map[string]*Certificate),
	}
}

// Config returns the limits the broker was built with.
func (b *AcmeOrderBroker) Config() BrokerConfig {
	return cloneConfig(b.cfg)
}

// SetNow moves the module clock used for expiry decisions.
func (b *AcmeOrderBroker) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// IssueNonce creates one anti-replay nonce for an account.
func (b *AcmeOrderBroker) IssueNonce(accountID string) (Nonce, error) {
	account := strings.TrimSpace(accountID)
	if account == "" {
		return Nonce{}, ErrInvalidAccount
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.currentTimeLocked()

	activeUnused := 0
	for _, record := range b.nonces {
		if record.AccountID == account && !record.Used && now.Before(record.ExpiresAt) {
			activeUnused++
		}
	}
	if activeUnused >= b.cfg.MaxUnusedNoncesPerAccount {
		return Nonce{}, ErrNonceLimit
	}

	b.nonceSeq++
	value, err := newNonceValue(b.nonceSeq)
	if err != nil {
		return Nonce{}, err
	}
	expiresAt := now.Add(b.cfg.NonceTTL)
	record := &nonceRecord{
		Value:     value,
		AccountID: account,
		ExpiresAt: expiresAt,
		Used:      false,
	}
	b.nonces[value] = record

	return Nonce{
		Value:     value,
		AccountID: account,
		ExpiresAt: expiresAt,
	}, nil
}

// NewOrder validates the nonce and creates one pending order.
func (b *AcmeOrderBroker) NewOrder(req NewOrderRequest) (Order, error) {
	account := strings.TrimSpace(req.AccountID)
	orderKey := strings.TrimSpace(req.OrderKey)
	if account == "" || orderKey == "" || strings.TrimSpace(req.Nonce) == "" {
		return Order{}, ErrInvalidOrder
	}

	identifiers, err := normalizeIdentifiers(req.Identifiers, b.cfg.MaxIdentifiers)
	if err != nil {
		return Order{}, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.currentTimeLocked()

	accountKey := orderAccountKey(account, orderKey)
	if existingID, exists := b.orderKeys[accountKey]; exists {
		existing, ok := b.orders[existingID]
		if !ok {
			return Order{}, ErrBadSnapshot
		}
		return cloneOrder(existing), nil
	}

	nonce, exists := b.nonces[req.Nonce]
	if !exists {
		return Order{}, ErrNonceUnknown
	}
	if nonce.AccountID != account {
		return Order{}, ErrNonceAccount
	}
	if nonce.Used {
		return Order{}, ErrNonceUsed
	}
	if !now.Before(nonce.ExpiresAt) {
		return Order{}, ErrNonceExpired
	}

	if b.pendingOrderCountLocked(account) >= b.cfg.MaxPendingOrdersPerAccount {
		return Order{}, ErrOrderLimit
	}

	b.orderSeq++
	orderID := fmt.Sprintf("order-%012d", b.orderSeq)
	authzIDs := make([]string, 0, len(identifiers))
	for index, identifier := range identifiers {
		authzID := fmt.Sprintf("authz-%012d-%d", b.orderSeq, index+1)
		b.authorizations[authzID] = &Authorization{
			ID:         authzID,
			OrderID:    orderID,
			Identifier: identifier,
			Status:     AuthzPending,
		}
		authzIDs = append(authzIDs, authzID)
	}

	order := &Order{
		ID:          orderID,
		AccountID:   account,
		OrderKey:    orderKey,
		Identifiers: identifiers,
		Status:      OrderPending,
		AuthzIDs:    authzIDs,
		CreatedAt:   now,
		ExpiresAt:   now.Add(b.cfg.OrderTTL),
	}
	b.orders[orderID] = order
	b.orderKeys[accountKey] = orderID
	nonce.Used = true

	return cloneOrder(order), nil
}

// GetOrder returns one order by identifier.
func (b *AcmeOrderBroker) GetOrder(orderID string) (Order, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	order, ok := b.orders[orderID]
	if !ok {
		return Order{}, false
	}
	return cloneOrder(order), true
}

// GetAuthorization returns one authorization by identifier.
func (b *AcmeOrderBroker) GetAuthorization(authzID string) (Authorization, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	authz, ok := b.authorizations[authzID]
	if !ok {
		return Authorization{}, false
	}
	return *authz, true
}

// CompleteChallenge marks one challenge valid and readies the order when complete.
func (b *AcmeOrderBroker) CompleteChallenge(authzID string, challengeType string) (Authorization, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	authz, ok := b.authorizations[authzID]
	if !ok {
		return Authorization{}, ErrAuthzNotFound
	}
	if authz.Status == AuthzValid {
		return *authz, ErrAuthzAlreadyValid
	}
	if !b.challengeAllowed(challengeType) {
		return Authorization{}, ErrInvalidChallenge
	}

	authz.Status = AuthzValid
	order, ok := b.orders[authz.OrderID]
	if ok && (order.Status == OrderPending || order.Status == OrderReady || order.Status == OrderProcessing) {
		if b.allAuthorizationsValidLocked(order) {
			order.Status = OrderReady
		}
	}

	return *authz, nil
}

// Finalize binds a csr digest and issues the certificate once.
func (b *AcmeOrderBroker) Finalize(orderID string, csrDigest string) (Certificate, error) {
	if strings.TrimSpace(csrDigest) == "" {
		return Certificate{}, ErrInvalidCsr
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.currentTimeLocked()

	order, ok := b.orders[orderID]
	if !ok {
		return Certificate{}, ErrOrderNotFound
	}

	if certificate, exists := b.certificates[orderID]; exists {
		return *certificate, ErrOrderAlreadyValid
	}

	if order.Status == OrderExpired || !now.Before(order.ExpiresAt) {
		order.Status = OrderExpired
		return Certificate{}, ErrOrderExpired
	}
	if order.Status == OrderValid || order.Status == OrderInvalid {
		if certificate, exists := b.certificates[orderID]; exists {
			return *certificate, ErrOrderAlreadyValid
		}
		return Certificate{}, ErrOrderAlreadyValid
	}
	if order.Status != OrderReady {
		return Certificate{}, ErrOrderNotReady
	}

	order.Status = OrderProcessing
	certificate := &Certificate{
		ID:        fmt.Sprintf("cert-%012d", b.orderSeq),
		OrderID:   orderID,
		CSRDigest: csrDigest,
		IssuedAt:  now,
	}
	b.certificates[orderID] = certificate
	order.Status = OrderValid

	return *certificate, nil
}

// GetCertificate returns the certificate of one order.
func (b *AcmeOrderBroker) GetCertificate(orderID string) (Certificate, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	certificate, ok := b.certificates[orderID]
	if !ok {
		return Certificate{}, false
	}
	return *certificate, true
}

// PendingOrders returns the number of non-terminal orders of one account.
func (b *AcmeOrderBroker) PendingOrders(accountID string) int {
	account := strings.TrimSpace(accountID)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingOrderCountLocked(account)
}

// SweepExpired marks overdue orders as expired.
func (b *AcmeOrderBroker) SweepExpired() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.currentTimeLocked()

	expired := 0
	for _, order := range b.orders {
		if !isPendingOrderStatus(order.Status) {
			continue
		}
		if !now.Before(order.ExpiresAt) {
			order.Status = OrderExpired
			expired++
		}
	}
	return expired
}

// Stats returns the summary of the broker.
func (b *AcmeOrderBroker) Stats() BrokerStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := BrokerStats{
		Nonces:       len(b.nonces),
		Orders:       len(b.orders),
		Certificates: len(b.certificates),
	}
	for _, nonce := range b.nonces {
		if nonce.Used {
			stats.UsedNonces++
		}
	}
	for _, order := range b.orders {
		if isPendingOrderStatus(order.Status) {
			stats.Pending++
		}
	}
	return stats
}

// Snapshot exports nonces, orders, authorizations and certificates.
func (b *AcmeOrderBroker) Snapshot() ([]byte, error) {
	b.mu.Lock()
	snapshot := snapshotData{
		Version:        snapshotVersion,
		NonceSeq:       b.nonceSeq,
		OrderSeq:       b.orderSeq,
		Nonces:         make(map[string]*nonceRecord, len(b.nonces)),
		Orders:         make(map[string]*Order, len(b.orders)),
		OrderKeys:      make(map[string]string, len(b.orderKeys)),
		Authorizations: make(map[string]*Authorization, len(b.authorizations)),
		Certificates:   make(map[string]*Certificate, len(b.certificates)),
	}
	for value, record := range b.nonces {
		copied := *record
		snapshot.Nonces[value] = &copied
	}
	for id, order := range b.orders {
		copiedOrder := cloneOrder(order)
		snapshot.Orders[id] = &copiedOrder
	}
	for key, orderID := range b.orderKeys {
		snapshot.OrderKeys[key] = orderID
	}
	for id, authz := range b.authorizations {
		copied := *authz
		snapshot.Authorizations[id] = &copied
	}
	for id, certificate := range b.certificates {
		copied := *certificate
		snapshot.Certificates[id] = &copied
	}
	b.mu.Unlock()

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal broker snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole broker state from a snapshot.
func (b *AcmeOrderBroker) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	b.mu.Lock()
	b.nonceSeq = snapshot.NonceSeq
	b.orderSeq = snapshot.OrderSeq
	b.nonces = snapshot.Nonces
	b.orders = snapshot.Orders
	b.orderKeys = snapshot.OrderKeys
	b.authorizations = snapshot.Authorizations
	b.certificates = snapshot.Certificates
	b.mu.Unlock()

	return nil
}

func (b *AcmeOrderBroker) currentTimeLocked() time.Time {
	if b.now.IsZero() {
		return time.Now().UTC()
	}
	return b.now
}

func (b *AcmeOrderBroker) challengeAllowed(challengeType string) bool {
	for _, allowed := range b.cfg.AllowedChallenges {
		if challengeType == allowed {
			return true
		}
	}
	return false
}

func (b *AcmeOrderBroker) pendingOrderCountLocked(accountID string) int {
	count := 0
	for _, order := range b.orders {
		if order.AccountID == accountID && isPendingOrderStatus(order.Status) {
			count++
		}
	}
	return count
}

func (b *AcmeOrderBroker) allAuthorizationsValidLocked(order *Order) bool {
	for _, authzID := range order.AuthzIDs {
		authz, exists := b.authorizations[authzID]
		if !exists || authz.Status != AuthzValid {
			return false
		}
	}
	return len(order.AuthzIDs) > 0
}

func normalizeIdentifiers(values []string, maxIdentifiers int) ([]string, error) {
	if len(values) == 0 {
		return nil, ErrInvalidIdentifiers
	}
	if len(values) > maxIdentifiers {
		return nil, ErrInvalidIdentifiers
	}

	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		identifier := strings.ToLower(strings.TrimSpace(value))
		if identifier == "" {
			return nil, ErrInvalidIdentifiers
		}
		if _, duplicate := seen[identifier]; duplicate {
			return nil, ErrInvalidIdentifiers
		}
		seen[identifier] = struct{}{}
		normalized = append(normalized, identifier)
	}
	return normalized, nil
}

func isPendingOrderStatus(status string) bool {
	switch status {
	case OrderPending, OrderReady, OrderProcessing:
		return true
	default:
		return false
	}
}

func orderAccountKey(accountID, orderKey string) string {
	return accountID + "\x00" + orderKey
}

func cloneConfig(cfg BrokerConfig) BrokerConfig {
	copied := cfg
	if cfg.AllowedChallenges != nil {
		copied.AllowedChallenges = make([]string, len(cfg.AllowedChallenges))
		copy(copied.AllowedChallenges, cfg.AllowedChallenges)
	}
	return copied
}

func cloneOrder(order *Order) Order {
	if order == nil {
		return Order{}
	}
	copied := *order
	if order.Identifiers != nil {
		copied.Identifiers = append([]string(nil), order.Identifiers...)
	}
	if order.AuthzIDs != nil {
		copied.AuthzIDs = append([]string(nil), order.AuthzIDs...)
	}
	return copied
}

func newNonceValue(sequence uint64) (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	return fmt.Sprintf("nonce-%012d-%s", sequence, hex.EncodeToString(random)), nil
}

func validateSnapshot(snapshot *snapshotData) error {
	if snapshot == nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Nonces == nil || snapshot.Orders == nil || snapshot.OrderKeys == nil ||
		snapshot.Authorizations == nil || snapshot.Certificates == nil {
		return ErrBadSnapshot
	}

	for value, record := range snapshot.Nonces {
		if record == nil || record.Value != value || record.AccountID == "" || record.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
	}

	for orderID, order := range snapshot.Orders {
		if order == nil || order.ID != orderID || order.AccountID == "" || order.OrderKey == "" {
			return ErrBadSnapshot
		}
		switch order.Status {
		case OrderPending, OrderReady, OrderProcessing, OrderValid, OrderInvalid, OrderExpired:
		default:
			return ErrBadSnapshot
		}
		if len(order.Identifiers) == 0 || len(order.AuthzIDs) != len(order.Identifiers) {
			return ErrBadSnapshot
		}
		for _, identifier := range order.Identifiers {
			if strings.TrimSpace(identifier) == "" || identifier != strings.ToLower(strings.TrimSpace(identifier)) {
				return ErrBadSnapshot
			}
		}
		for index, authzID := range order.AuthzIDs {
			authz, exists := snapshot.Authorizations[authzID]
			if !exists || authz == nil || authz.ID != authzID || authz.OrderID != orderID {
				return ErrBadSnapshot
			}
			if authz.Identifier != order.Identifiers[index] {
				return ErrBadSnapshot
			}
			switch authz.Status {
			case AuthzPending, AuthzValid:
			default:
				return ErrBadSnapshot
			}
		}
		key := orderAccountKey(order.AccountID, order.OrderKey)
		if snapshot.OrderKeys[key] != orderID {
			return ErrBadSnapshot
		}
	}

	for key, orderID := range snapshot.OrderKeys {
		order, exists := snapshot.Orders[orderID]
		if !exists || order == nil {
			return ErrBadSnapshot
		}
		expectedKey := orderAccountKey(order.AccountID, order.OrderKey)
		if key != expectedKey || snapshot.OrderKeys[expectedKey] != orderID {
			return ErrBadSnapshot
		}
	}

	for authzID, authz := range snapshot.Authorizations {
		if authz == nil || authz.ID != authzID {
			return ErrBadSnapshot
		}
		order, exists := snapshot.Orders[authz.OrderID]
		if !exists || order == nil {
			return ErrBadSnapshot
		}
		if !containsString(order.AuthzIDs, authzID) || !containsString(order.Identifiers, authz.Identifier) {
			return ErrBadSnapshot
		}
	}

	for orderID, certificate := range snapshot.Certificates {
		if certificate == nil || certificate.OrderID != orderID || certificate.ID == "" || certificate.CSRDigest == "" || certificate.IssuedAt.IsZero() {
			return ErrBadSnapshot
		}
		order, exists := snapshot.Orders[orderID]
		if !exists || order == nil {
			return ErrBadSnapshot
		}
		if order.Status != OrderValid {
			return ErrBadSnapshot
		}
	}

	return nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
