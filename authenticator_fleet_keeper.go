package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported while enrolling authenticators, replacing one
// authenticator with another and removing credentials from an account.
var (
	ErrInvalidConfig          = errors.New("invalid config")
	ErrInvalidRequest         = errors.New("invalid request")
	ErrRequestConflict        = errors.New("request identifier reused with different arguments")
	ErrAuthenticatorExists    = errors.New("authenticator already enrolled")
	ErrAuthenticatorRetired   = errors.New("authenticator identifier retired")
	ErrAuthenticatorNotFound  = errors.New("authenticator not found")
	ErrAuthenticatorNotActive = errors.New("authenticator not active")
	ErrReplacementPending     = errors.New("account already has a pending replacement")
	ErrFleetLimit             = errors.New("active authenticator limit reached")
	ErrLastAuthenticator      = errors.New("last active authenticator cannot be removed")
	ErrPermitNotFound         = errors.New("replacement permit not found")
	ErrPermitClosed           = errors.New("replacement permit already closed")
	ErrPermitExpired          = errors.New("replacement permit expired")
	ErrPermitMismatch         = errors.New("permit does not match authenticator")
	ErrActivationRejected     = errors.New("activation code rejected")
	ErrBadSnapshot            = errors.New("malformed fleet snapshot")
)

// FleetConfig carries the per-account active credential cap and the lifetime
// of one replacement permit.
type FleetConfig struct {
	MaxActivePerAccount int
	PermitTTL           time.Duration
}

// AuthenticatorState is the lifecycle state of one enrolled credential.
type AuthenticatorState string

const (
	AuthenticatorActive   AuthenticatorState = "active"
	AuthenticatorRetiring AuthenticatorState = "retiring"
	AuthenticatorRetired  AuthenticatorState = "retired"
)

// PermitState is the lifecycle state of one replacement permit.
type PermitState string

const (
	PermitPending   PermitState = "pending"
	PermitConfirmed PermitState = "confirmed"
	PermitCanceled  PermitState = "canceled"
	PermitExpired   PermitState = "expired"
)

// AuthenticatorRecord is one credential enrolled for one account.
type AuthenticatorRecord struct {
	AccountID       string
	AuthenticatorID string
	Kind            string
	State           AuthenticatorState
	Generation      int
	EnrolledAt      time.Time
	RetiredAt       time.Time
}

// ReplacementPermit authorizes one old-to-new authenticator handover.
type ReplacementPermit struct {
	PermitID           string
	AccountID          string
	OldAuthenticatorID string
	NewAuthenticatorID string
	NewKind            string
	ActivationCode     string
	State              PermitState
	Generation         int
	IssuedAt           time.Time
	ExpiresAt          time.Time
	ClosedAt           time.Time
}

// FleetStats summarizes the current fleet and permit occupancy.
type FleetStats struct {
	Accounts       int
	Active         int
	Retiring       int
	Retired        int
	PendingPermits int
}

const (
	requestMethodEnroll  = "enroll"
	requestMethodBegin   = "begin"
	requestMethodConfirm = "confirm"
	requestMethodCancel  = "cancel"
	requestMethodRemove  = "remove"

	snapshotVersion = 1
)

// requestReceipt is the first successful result bound to a request ID.
type requestReceipt struct {
	Method string               `json:"method"`
	Args   []string             `json:"args"`
	Auth   *AuthenticatorRecord `json:"auth,omitempty"`
	Permit *ReplacementPermit   `json:"permit,omitempty"`
}

// fleetSnapshot is the versioned, self-contained persistence format.
type fleetSnapshot struct {
	Version     int                       `json:"version"`
	Config      FleetConfig               `json:"config"`
	Now         time.Time                 `json:"now"`
	Generations map[string]int            `json:"generations"`
	Credentials []AuthenticatorRecord     `json:"credentials"`
	Permits     []ReplacementPermit       `json:"permits"`
	Requests    map[string]requestReceipt `json:"requests"`
}

// AuthenticatorFleetKeeper owns enrolled credentials and replacement permits.
type AuthenticatorFleetKeeper struct {
	cfg         FleetConfig
	now         time.Time
	mu          sync.Mutex
	accounts    map[string]map[string]AuthenticatorRecord
	generations map[string]int
	permits     map[string]ReplacementPermit
	requests    map[string]requestReceipt
}

// NewAuthenticatorFleetKeeper validates the config and builds an empty keeper.
func NewAuthenticatorFleetKeeper(cfg FleetConfig) (*AuthenticatorFleetKeeper, error) {
	if cfg.MaxActivePerAccount <= 0 || cfg.PermitTTL <= 0 {
		return nil, ErrInvalidConfig
	}
	return &AuthenticatorFleetKeeper{
		cfg:         cfg,
		now:         time.Now(),
		accounts:    make(map[string]map[string]AuthenticatorRecord),
		generations: make(map[string]int),
		permits:     make(map[string]ReplacementPermit),
		requests:    make(map[string]requestReceipt),
	}, nil
}

// Config returns the validated configuration.
func (k *AuthenticatorFleetKeeper) Config() FleetConfig {
	return k.cfg
}

// SetNow moves the module clock used for permit expiry decisions.
func (k *AuthenticatorFleetKeeper) SetNow(now time.Time) {
	k.mu.Lock()
	k.now = now
	k.mu.Unlock()
}

func validateRequired(values ...string) error {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return ErrInvalidRequest
		}
	}
	return nil
}

func equalStringArgs(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func newToken(prefix string) string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return prefix + "-" + hex.EncodeToString(buffer)
}

func (k *AuthenticatorFleetKeeper) nextGenerationLocked(accountID string) int {
	k.generations[accountID]++
	return k.generations[accountID]
}

func countFleetStates(records map[string]AuthenticatorRecord) (active, retiring, retired int) {
	for _, record := range records {
		switch record.State {
		case AuthenticatorActive:
			active++
		case AuthenticatorRetiring:
			retiring++
		case AuthenticatorRetired:
			retired++
		}
	}
	return active, retiring, retired
}

func permitIsExpired(now, expiresAt time.Time) bool {
	return !now.Before(expiresAt)
}

// reclaimExpiredPermitLocked rolls the old credential back to active and closes
// the permit as expired. The caller must hold k.mu.
func (k *AuthenticatorFleetKeeper) reclaimExpiredPermitLocked(permit ReplacementPermit, now time.Time) {
	account := k.accounts[permit.AccountID]
	generation := k.nextGenerationLocked(permit.AccountID)
	if account != nil {
		if old, ok := account[permit.OldAuthenticatorID]; ok && old.State == AuthenticatorRetiring {
			old.State = AuthenticatorActive
			old.Generation = generation
			old.RetiredAt = time.Time{}
			account[old.AuthenticatorID] = old
		}
	}
	permit.State = PermitExpired
	permit.ClosedAt = now
	k.permits[permit.PermitID] = permit
}

func (k *AuthenticatorFleetKeeper) sweepExpiredAccountLocked(accountID string, now time.Time) int {
	expiredIDs := make([]string, 0)
	for permitID, permit := range k.permits {
		if permit.AccountID == accountID &&
			permit.State == PermitPending &&
			permitIsExpired(now, permit.ExpiresAt) {
			expiredIDs = append(expiredIDs, permitID)
		}
	}
	sort.Strings(expiredIDs)

	reclaimed := 0
	for _, permitID := range expiredIDs {
		permit := k.permits[permitID]
		if permit.State != PermitPending || !permitIsExpired(now, permit.ExpiresAt) {
			continue
		}
		k.reclaimExpiredPermitLocked(permit, now)
		reclaimed++
	}
	return reclaimed
}

func (k *AuthenticatorFleetKeeper) storeReceiptLocked(requestID, method string, args []string, auth *AuthenticatorRecord, permit *ReplacementPermit) {
	receipt := requestReceipt{
		Method: method,
		Args:   append([]string(nil), args...),
	}
	if auth != nil {
		copiedAuth := *auth
		receipt.Auth = &copiedAuth
	}
	if permit != nil {
		copiedPermit := *permit
		receipt.Permit = &copiedPermit
	}
	k.requests[requestID] = receipt
}

// EnrollAuthenticator adds one active credential to an account.
func (k *AuthenticatorFleetKeeper) EnrollAuthenticator(accountID, authenticatorID, kind, requestID string) (AuthenticatorRecord, error) {
	if err := validateRequired(accountID, authenticatorID, kind, requestID); err != nil {
		return AuthenticatorRecord{}, err
	}
	args := []string{accountID, authenticatorID, kind}

	k.mu.Lock()
	defer k.mu.Unlock()

	if receipt, ok := k.requests[requestID]; ok {
		if receipt.Method != requestMethodEnroll || !equalStringArgs(receipt.Args, args) {
			return AuthenticatorRecord{}, ErrRequestConflict
		}
		if receipt.Auth != nil {
			return *receipt.Auth, nil
		}
	}

	k.sweepExpiredAccountLocked(accountID, k.now)
	account := k.accounts[accountID]
	if account == nil {
		account = make(map[string]AuthenticatorRecord)
		k.accounts[accountID] = account
	}

	if existing, ok := account[authenticatorID]; ok {
		if existing.State == AuthenticatorRetired {
			return AuthenticatorRecord{}, ErrAuthenticatorRetired
		}
		return AuthenticatorRecord{}, ErrAuthenticatorExists
	}

	active, retiring, _ := countFleetStates(account)
	if active+retiring >= k.cfg.MaxActivePerAccount {
		return AuthenticatorRecord{}, ErrFleetLimit
	}

	record := AuthenticatorRecord{
		AccountID:       accountID,
		AuthenticatorID: authenticatorID,
		Kind:            kind,
		State:           AuthenticatorActive,
		Generation:      k.nextGenerationLocked(accountID),
		EnrolledAt:      k.now,
	}
	account[authenticatorID] = record
	k.storeReceiptLocked(requestID, requestMethodEnroll, args, &record, nil)
	return record, nil
}

// BeginReplacement moves the old credential to retiring and issues a permit.
func (k *AuthenticatorFleetKeeper) BeginReplacement(accountID, oldAuthenticatorID, newAuthenticatorID, newKind, requestID string) (ReplacementPermit, error) {
	if err := validateRequired(accountID, oldAuthenticatorID, newAuthenticatorID, newKind, requestID); err != nil {
		return ReplacementPermit{}, err
	}
	args := []string{accountID, oldAuthenticatorID, newAuthenticatorID, newKind}

	k.mu.Lock()
	defer k.mu.Unlock()

	if receipt, ok := k.requests[requestID]; ok {
		if receipt.Method != requestMethodBegin || !equalStringArgs(receipt.Args, args) {
			return ReplacementPermit{}, ErrRequestConflict
		}
		if receipt.Permit != nil {
			return *receipt.Permit, nil
		}
	}

	k.sweepExpiredAccountLocked(accountID, k.now)

	for _, permit := range k.permits {
		if permit.AccountID == accountID && permit.State == PermitPending {
			return ReplacementPermit{}, ErrReplacementPending
		}
	}

	account := k.accounts[accountID]
	oldRecord, ok := account[oldAuthenticatorID]
	if !ok {
		return ReplacementPermit{}, ErrAuthenticatorNotFound
	}
	switch oldRecord.State {
	case AuthenticatorActive:
	case AuthenticatorRetired:
		return ReplacementPermit{}, ErrAuthenticatorNotActive
	case AuthenticatorRetiring:
		return ReplacementPermit{}, ErrReplacementPending
	default:
		return ReplacementPermit{}, ErrAuthenticatorNotActive
	}

	if newAuthenticatorID == oldAuthenticatorID {
		return ReplacementPermit{}, ErrInvalidRequest
	}
	if existing, exists := account[newAuthenticatorID]; exists {
		if existing.State == AuthenticatorRetired {
			return ReplacementPermit{}, ErrAuthenticatorRetired
		}
		return ReplacementPermit{}, ErrAuthenticatorExists
	}

	generation := k.nextGenerationLocked(accountID)
	permit := ReplacementPermit{
		PermitID:           newToken("permit"),
		AccountID:          accountID,
		OldAuthenticatorID: oldAuthenticatorID,
		NewAuthenticatorID: newAuthenticatorID,
		NewKind:            newKind,
		ActivationCode:     newToken("activation"),
		State:              PermitPending,
		Generation:         generation,
		IssuedAt:           k.now,
		ExpiresAt:          k.now.Add(k.cfg.PermitTTL),
	}

	oldRecord.State = AuthenticatorRetiring
	oldRecord.Generation = generation
	account[oldAuthenticatorID] = oldRecord
	k.permits[permit.PermitID] = permit
	k.storeReceiptLocked(requestID, requestMethodBegin, args, nil, &permit)
	return permit, nil
}

// ConfirmReplacement commits the new credential and retires the old one.
func (k *AuthenticatorFleetKeeper) ConfirmReplacement(permitID, authenticatorID, activationCode, requestID string) (AuthenticatorRecord, error) {
	if err := validateRequired(permitID, authenticatorID, activationCode, requestID); err != nil {
		return AuthenticatorRecord{}, err
	}
	args := []string{permitID, authenticatorID, activationCode}

	k.mu.Lock()
	defer k.mu.Unlock()

	if receipt, ok := k.requests[requestID]; ok {
		if receipt.Method != requestMethodConfirm || !equalStringArgs(receipt.Args, args) {
			return AuthenticatorRecord{}, ErrRequestConflict
		}
		if receipt.Auth != nil {
			return *receipt.Auth, nil
		}
	}

	permit, ok := k.permits[permitID]
	if !ok {
		return AuthenticatorRecord{}, ErrPermitNotFound
	}
	if permit.State != PermitPending {
		return AuthenticatorRecord{}, ErrPermitClosed
	}
	if permitIsExpired(k.now, permit.ExpiresAt) {
		k.reclaimExpiredPermitLocked(permit, k.now)
		return AuthenticatorRecord{}, ErrPermitExpired
	}
	if authenticatorID != permit.NewAuthenticatorID {
		return AuthenticatorRecord{}, ErrPermitMismatch
	}
	if activationCode != permit.ActivationCode {
		return AuthenticatorRecord{}, ErrActivationRejected
	}

	account := k.accounts[permit.AccountID]
	if account == nil {
		return AuthenticatorRecord{}, ErrPermitNotFound
	}
	if _, occupied := account[permit.NewAuthenticatorID]; occupied {
		return AuthenticatorRecord{}, ErrAuthenticatorExists
	}
	oldRecord, ok := account[permit.OldAuthenticatorID]
	if !ok || oldRecord.State != AuthenticatorRetiring {
		return AuthenticatorRecord{}, ErrPermitClosed
	}

	generation := k.nextGenerationLocked(permit.AccountID)
	now := k.now
	newRecord := AuthenticatorRecord{
		AccountID:       permit.AccountID,
		AuthenticatorID: permit.NewAuthenticatorID,
		Kind:            permit.NewKind,
		State:           AuthenticatorActive,
		Generation:      generation,
		EnrolledAt:      now,
	}
	oldRecord.State = AuthenticatorRetired
	oldRecord.Generation = generation
	oldRecord.RetiredAt = now
	permit.State = PermitConfirmed
	permit.ClosedAt = now

	account[newRecord.AuthenticatorID] = newRecord
	account[oldRecord.AuthenticatorID] = oldRecord
	k.permits[permit.PermitID] = permit
	k.storeReceiptLocked(requestID, requestMethodConfirm, args, &newRecord, nil)
	return newRecord, nil
}

// CancelReplacement rolls a pending permit back and restores the old credential.
func (k *AuthenticatorFleetKeeper) CancelReplacement(permitID, requestID string) (ReplacementPermit, error) {
	if err := validateRequired(permitID, requestID); err != nil {
		return ReplacementPermit{}, err
	}
	args := []string{permitID}

	k.mu.Lock()
	defer k.mu.Unlock()

	if receipt, ok := k.requests[requestID]; ok {
		if receipt.Method != requestMethodCancel || !equalStringArgs(receipt.Args, args) {
			return ReplacementPermit{}, ErrRequestConflict
		}
		if receipt.Permit != nil {
			return *receipt.Permit, nil
		}
	}

	permit, ok := k.permits[permitID]
	if !ok {
		return ReplacementPermit{}, ErrPermitNotFound
	}
	if permit.State != PermitPending {
		return ReplacementPermit{}, ErrPermitClosed
	}
	if permitIsExpired(k.now, permit.ExpiresAt) {
		k.reclaimExpiredPermitLocked(permit, k.now)
		return ReplacementPermit{}, ErrPermitExpired
	}

	account := k.accounts[permit.AccountID]
	oldRecord, ok := account[permit.OldAuthenticatorID]
	if !ok || oldRecord.State != AuthenticatorRetiring {
		return ReplacementPermit{}, ErrPermitClosed
	}

	generation := k.nextGenerationLocked(permit.AccountID)
	now := k.now
	oldRecord.State = AuthenticatorActive
	oldRecord.Generation = generation
	oldRecord.RetiredAt = time.Time{}
	permit.State = PermitCanceled
	permit.ClosedAt = now

	account[oldRecord.AuthenticatorID] = oldRecord
	k.permits[permit.PermitID] = permit
	k.storeReceiptLocked(requestID, requestMethodCancel, args, nil, &permit)
	return permit, nil
}

// RemoveAuthenticator retires one active credential when another stays active.
func (k *AuthenticatorFleetKeeper) RemoveAuthenticator(accountID, authenticatorID, requestID string) error {
	if err := validateRequired(accountID, authenticatorID, requestID); err != nil {
		return err
	}
	args := []string{accountID, authenticatorID}

	k.mu.Lock()
	defer k.mu.Unlock()

	if receipt, ok := k.requests[requestID]; ok {
		if receipt.Method != requestMethodRemove || !equalStringArgs(receipt.Args, args) {
			return ErrRequestConflict
		}
		return nil
	}

	k.sweepExpiredAccountLocked(accountID, k.now)
	account := k.accounts[accountID]
	record, ok := account[authenticatorID]
	if !ok {
		return ErrAuthenticatorNotFound
	}
	switch record.State {
	case AuthenticatorActive:
	case AuthenticatorRetiring:
		return ErrReplacementPending
	case AuthenticatorRetired:
		return ErrAuthenticatorNotActive
	default:
		return ErrAuthenticatorNotActive
	}

	activeCount := 0
	for _, candidate := range account {
		if candidate.State == AuthenticatorActive {
			activeCount++
		}
	}
	if activeCount <= 1 {
		return ErrLastAuthenticator
	}

	record.State = AuthenticatorRetired
	record.Generation = k.nextGenerationLocked(accountID)
	record.RetiredAt = k.now
	account[authenticatorID] = record
	k.storeReceiptLocked(requestID, requestMethodRemove, args, nil, nil)
	return nil
}

// AuthenticatorInfo returns one credential copy.
func (k *AuthenticatorFleetKeeper) AuthenticatorInfo(accountID, authenticatorID string) (AuthenticatorRecord, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	account := k.accounts[accountID]
	record, ok := account[authenticatorID]
	if !ok {
		return AuthenticatorRecord{}, false
	}
	return record, true
}

// PermitInfo returns one replacement permit copy.
func (k *AuthenticatorFleetKeeper) PermitInfo(permitID string) (ReplacementPermit, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	permit, ok := k.permits[permitID]
	if !ok {
		return ReplacementPermit{}, false
	}
	return permit, true
}

// Fleet returns all credentials of one account ordered by identifier.
func (k *AuthenticatorFleetKeeper) Fleet(accountID string) []AuthenticatorRecord {
	k.mu.Lock()
	defer k.mu.Unlock()

	account := k.accounts[accountID]
	fleet := make([]AuthenticatorRecord, 0, len(account))
	for _, record := range account {
		fleet = append(fleet, record)
	}
	sort.Slice(fleet, func(i, j int) bool {
		return fleet[i].AuthenticatorID < fleet[j].AuthenticatorID
	})
	return fleet
}

// FleetStats reports account and credential counts.
func (k *AuthenticatorFleetKeeper) FleetStats() FleetStats {
	k.mu.Lock()
	defer k.mu.Unlock()

	stats := FleetStats{Accounts: len(k.accounts)}
	for _, account := range k.accounts {
		active, retiring, retired := countFleetStates(account)
		stats.Active += active
		stats.Retiring += retiring
		stats.Retired += retired
	}
	for _, permit := range k.permits {
		if permit.State == PermitPending {
			stats.PendingPermits++
		}
	}
	return stats
}

// SweepExpiredPermits closes all due permits and restores their old credentials.
func (k *AuthenticatorFleetKeeper) SweepExpiredPermits() int {
	k.mu.Lock()
	defer k.mu.Unlock()

	expiredIDs := make([]string, 0)
	for permitID, permit := range k.permits {
		if permit.State == PermitPending && permitIsExpired(k.now, permit.ExpiresAt) {
			expiredIDs = append(expiredIDs, permitID)
		}
	}
	sort.Strings(expiredIDs)

	reclaimed := 0
	for _, permitID := range expiredIDs {
		permit := k.permits[permitID]
		if permit.State != PermitPending || !permitIsExpired(k.now, permit.ExpiresAt) {
			continue
		}
		k.reclaimExpiredPermitLocked(permit, k.now)
		reclaimed++
	}
	return reclaimed
}

// Snapshot exports credentials, permits, generations and request outcomes.
func (k *AuthenticatorFleetKeeper) Snapshot() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	snapshot := fleetSnapshot{
		Version:     snapshotVersion,
		Config:      k.cfg,
		Now:         k.now,
		Generations: make(map[string]int, len(k.generations)),
		Credentials: make([]AuthenticatorRecord, 0),
		Permits:     make([]ReplacementPermit, 0, len(k.permits)),
		Requests:    make(map[string]requestReceipt, len(k.requests)),
	}
	for accountID, generation := range k.generations {
		snapshot.Generations[accountID] = generation
	}
	for _, account := range k.accounts {
		for _, record := range account {
			snapshot.Credentials = append(snapshot.Credentials, record)
		}
	}
	sort.Slice(snapshot.Credentials, func(i, j int) bool {
		left := snapshot.Credentials[i]
		right := snapshot.Credentials[j]
		if left.AccountID != right.AccountID {
			return left.AccountID < right.AccountID
		}
		return left.AuthenticatorID < right.AuthenticatorID
	})
	for _, permit := range k.permits {
		snapshot.Permits = append(snapshot.Permits, permit)
	}
	sort.Slice(snapshot.Permits, func(i, j int) bool {
		return snapshot.Permits[i].PermitID < snapshot.Permits[j].PermitID
	})
	for requestID, receipt := range k.requests {
		copiedReceipt := receipt
		copiedReceipt.Args = append([]string(nil), receipt.Args...)
		if receipt.Auth != nil {
			copiedAuth := *receipt.Auth
			copiedReceipt.Auth = &copiedAuth
		}
		if receipt.Permit != nil {
			copiedPermit := *receipt.Permit
			copiedReceipt.Permit = &copiedPermit
		}
		snapshot.Requests[requestID] = copiedReceipt
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole keeper state from a validated snapshot.
func (k *AuthenticatorFleetKeeper) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot fleetSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateFleetSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	accounts := make(map[string]map[string]AuthenticatorRecord, len(snapshot.Generations))
	for _, record := range snapshot.Credentials {
		account := accounts[record.AccountID]
		if account == nil {
			account = make(map[string]AuthenticatorRecord)
			accounts[record.AccountID] = account
		}
		account[record.AuthenticatorID] = record
	}

	generations := make(map[string]int, len(snapshot.Generations))
	for accountID, generation := range snapshot.Generations {
		generations[accountID] = generation
	}

	permits := make(map[string]ReplacementPermit, len(snapshot.Permits))
	for _, permit := range snapshot.Permits {
		permits[permit.PermitID] = permit
	}

	requests := make(map[string]requestReceipt, len(snapshot.Requests))
	for requestID, receipt := range snapshot.Requests {
		copiedReceipt := receipt
		copiedReceipt.Args = append([]string(nil), receipt.Args...)
		if receipt.Auth != nil {
			copiedAuth := *receipt.Auth
			copiedReceipt.Auth = &copiedAuth
		}
		if receipt.Permit != nil {
			copiedPermit := *receipt.Permit
			copiedReceipt.Permit = &copiedPermit
		}
		requests[requestID] = copiedReceipt
	}

	k.mu.Lock()
	k.cfg = snapshot.Config
	k.now = snapshot.Now
	k.accounts = accounts
	k.generations = generations
	k.permits = permits
	k.requests = requests
	k.mu.Unlock()
	return nil
}

func validateFleetSnapshot(snapshot *fleetSnapshot) error {
	if snapshot == nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Config.MaxActivePerAccount <= 0 || snapshot.Config.PermitTTL <= 0 {
		return ErrBadSnapshot
	}
	if snapshot.Generations == nil || snapshot.Requests == nil {
		return ErrBadSnapshot
	}

	accounts := make(map[string]map[string]AuthenticatorRecord)
	for _, record := range snapshot.Credentials {
		if record.AccountID == "" || record.AuthenticatorID == "" || record.Kind == "" || record.Generation < 0 {
			return ErrBadSnapshot
		}
		switch record.State {
		case AuthenticatorActive, AuthenticatorRetiring, AuthenticatorRetired:
		default:
			return ErrBadSnapshot
		}
		account := accounts[record.AccountID]
		if account == nil {
			account = make(map[string]AuthenticatorRecord)
			accounts[record.AccountID] = account
		}
		if _, duplicate := account[record.AuthenticatorID]; duplicate {
			return ErrBadSnapshot
		}
		account[record.AuthenticatorID] = record
	}

	for accountID, generation := range snapshot.Generations {
		if accountID == "" || generation < 0 {
			return ErrBadSnapshot
		}
		account := accounts[accountID]
		if account == nil {
			return ErrBadSnapshot
		}
		for _, record := range account {
			if record.Generation > generation {
				return ErrBadSnapshot
			}
		}
	}
	for accountID := range accounts {
		if _, ok := snapshot.Generations[accountID]; !ok {
			return ErrBadSnapshot
		}
	}

	permitIDs := make(map[string]bool)
	pendingByAccount := make(map[string]int)
	for _, permit := range snapshot.Permits {
		if permit.PermitID == "" || permit.AccountID == "" ||
			permit.OldAuthenticatorID == "" || permit.NewAuthenticatorID == "" ||
			permit.NewKind == "" || permit.ActivationCode == "" ||
			permit.Generation < 0 || permit.IssuedAt.IsZero() || permit.ExpiresAt.IsZero() ||
			!permit.ExpiresAt.After(permit.IssuedAt) ||
			permit.NewAuthenticatorID == permit.OldAuthenticatorID {
			return ErrBadSnapshot
		}
		if permitIDs[permit.PermitID] {
			return ErrBadSnapshot
		}
		permitIDs[permit.PermitID] = true

		account := accounts[permit.AccountID]
		if account == nil || permit.Generation > snapshot.Generations[permit.AccountID] {
			return ErrBadSnapshot
		}
		oldRecord, ok := account[permit.OldAuthenticatorID]
		if !ok {
			return ErrBadSnapshot
		}
		newRecord, newExists := account[permit.NewAuthenticatorID]

		switch permit.State {
		case PermitPending:
			if oldRecord.State != AuthenticatorRetiring || newExists || !permit.ClosedAt.IsZero() {
				return ErrBadSnapshot
			}
			pendingByAccount[permit.AccountID]++
		case PermitExpired, PermitCanceled:
			if oldRecord.State != AuthenticatorActive || newExists || permit.ClosedAt.IsZero() ||
				permit.ClosedAt.Before(permit.IssuedAt) {
				return ErrBadSnapshot
			}
		case PermitConfirmed:
			if oldRecord.State != AuthenticatorRetired || oldRecord.RetiredAt.IsZero() ||
				!newExists || newRecord.State != AuthenticatorActive ||
				newRecord.Kind != permit.NewKind || newRecord.AccountID != permit.AccountID ||
				permit.ClosedAt.IsZero() || permit.ClosedAt.Before(permit.IssuedAt) ||
				!oldRecord.RetiredAt.Equal(permit.ClosedAt) ||
				!newRecord.EnrolledAt.Equal(permit.ClosedAt) {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}
	for accountID, count := range pendingByAccount {
		if count > 1 || accounts[accountID] == nil {
			return ErrBadSnapshot
		}
	}

	for requestID, receipt := range snapshot.Requests {
		if requestID == "" || receipt.Method == "" || len(receipt.Args) == 0 {
			return ErrBadSnapshot
		}
		switch receipt.Method {
		case requestMethodEnroll:
			if len(receipt.Args) != 3 || receipt.Auth == nil || receipt.Permit != nil ||
				receipt.Auth.AccountID != receipt.Args[0] ||
				receipt.Auth.AuthenticatorID != receipt.Args[1] ||
				receipt.Auth.Kind != receipt.Args[2] {
				return ErrBadSnapshot
			}
		case requestMethodBegin:
			if len(receipt.Args) != 4 || receipt.Permit == nil || receipt.Auth != nil ||
				receipt.Permit.AccountID != receipt.Args[0] ||
				receipt.Permit.OldAuthenticatorID != receipt.Args[1] ||
				receipt.Permit.NewAuthenticatorID != receipt.Args[2] ||
				receipt.Permit.NewKind != receipt.Args[3] {
				return ErrBadSnapshot
			}
		case requestMethodConfirm:
			if len(receipt.Args) != 3 || receipt.Auth == nil || receipt.Permit != nil ||
				receipt.Auth.AuthenticatorID != receipt.Args[1] {
				return ErrBadSnapshot
			}
		case requestMethodCancel:
			if len(receipt.Args) != 1 || receipt.Permit == nil || receipt.Auth != nil ||
				receipt.Permit.PermitID != receipt.Args[0] {
				return ErrBadSnapshot
			}
		case requestMethodRemove:
			if len(receipt.Args) != 2 || receipt.Auth != nil || receipt.Permit != nil {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}
	return nil
}
