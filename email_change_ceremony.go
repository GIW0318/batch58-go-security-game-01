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

// Sentinel errors reported by the email change ceremony.
var (
	ErrInvalidRequest = errors.New("invalid change request")
	ErrPendingExists  = errors.New("account already has a pending change")
	ErrEmailInUse     = errors.New("email is already in use or reserved")
	ErrGrantNotFound  = errors.New("change grant not found")
	ErrGrantClosed    = errors.New("change grant already closed")
	ErrGrantExpired   = errors.New("change grant expired")
	ErrGrantLocked    = errors.New("change grant locked after too many bad proofs")
	ErrProofMismatch  = errors.New("proof does not match the expected side")
	ErrBadSnapshot    = errors.New("malformed change snapshot")
)

// Change grant status values.
const (
	ChangePending   = "pending"
	ChangeCommitted = "committed"
	ChangeExpired   = "expired"
	ChangeCancelled = "cancelled"
	ChangeLocked    = "locked"
)

// Confirmation sides.
const (
	SideOld = "old"
	SideNew = "new"
)

const snapshotVersion = 1

// ChangeConfig carries the confirmation window and alias cooldown limits.
type ChangeConfig struct {
	ConfirmWindow    time.Duration
	AliasCooldown    time.Duration
	MaxProofAttempts int
}

// ChangeRequestInput is one account asking to move to a new email address.
type ChangeRequestInput struct {
	AccountID string
	OldEmail  string
	NewEmail  string
}

// ChangeGrant is the stored state of one change request.
type ChangeGrant struct {
	ID           string
	AccountID    string
	OldEmail     string
	NewEmail     string
	Status       string
	OldConfirmed bool
	NewConfirmed bool
	Attempts     int
	IssuedAt     time.Time
	ExpiresAt    time.Time
	CommittedAt  time.Time
	AliasUntil   time.Time
}

// ChangeIssued is the acceptance result carrying both one-time proof codes.
type ChangeIssued struct {
	Grant   ChangeGrant
	OldCode string
	NewCode string
}

// ChangeProof is a confirmation presented for one side of a grant.
type ChangeProof struct {
	GrantID string
	Side    string
	Email   string
	Code    string
}

// AliasRecord marks an old email that is still in cooldown.
type AliasRecord struct {
	Email     string
	AccountID string
	Until     time.Time
}

// ChangeStats holds ceremony counters.
type ChangeStats struct {
	Requests  int
	Commits   int
	Expired   int
	Cancelled int
	Locked    int
	Pending   int
}

type snapshotData struct {
	Version      int                    `json:"version"`
	Seq          int                    `json:"seq"`
	Stats        ChangeStats            `json:"stats"`
	Accounts     map[string]string      `json:"accounts"`
	EmailOwners  map[string]string      `json:"email_owners"`
	Aliases      map[string]AliasRecord `json:"aliases"`
	Grants       map[string]ChangeGrant `json:"grants"`
	Codes        map[string][2]string   `json:"codes"`
	Reservations map[string]string      `json:"reservations"`
}

// EmailChangeCeremony owns pending email changes, account addresses and the
// cooldown aliases of retired addresses.
type EmailChangeCeremony struct {
	cfg          ChangeConfig
	now          time.Time
	mu           sync.Mutex
	seq          int
	current      map[string]string
	emailOwners  map[string]string
	grants       map[string]ChangeGrant
	codes        map[string][2]string
	aliases      map[string]AliasRecord
	reservations map[string]string
	stats        ChangeStats
}

// NewEmailChangeCeremony builds an empty ceremony with the given limits.
func NewEmailChangeCeremony(cfg ChangeConfig) *EmailChangeCeremony {
	return &EmailChangeCeremony{
		cfg:          cfg,
		current:      make(map[string]string),
		emailOwners:  make(map[string]string),
		grants:       make(map[string]ChangeGrant),
		codes:        make(map[string][2]string),
		aliases:      make(map[string]AliasRecord),
		reservations: make(map[string]string),
	}
}

// Config returns the limits the ceremony was built with.
func (c *EmailChangeCeremony) Config() ChangeConfig {
	return c.cfg
}

// SetNow moves the module clock used for windows and cooldowns.
func (c *EmailChangeCeremony) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func normalizeAccountID(accountID string) string {
	return strings.ToLower(strings.TrimSpace(accountID))
}

func canonicalEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func normalizeEmail(email string) (string, error) {
	normalized := canonicalEmail(email)
	if normalized == "" {
		return "", ErrInvalidRequest
	}

	at := strings.IndexByte(normalized, '@')
	if at < 0 || at == 0 || strings.IndexByte(normalized[at+1:], '@') >= 0 {
		return "", ErrInvalidRequest
	}
	if normalized[at+1:] == "" {
		return "", ErrInvalidRequest
	}
	return normalized, nil
}

func proofSideIndex(side string) (int, bool) {
	switch side {
	case SideOld:
		return 0, true
	case SideNew:
		return 1, true
	default:
		return -1, false
	}
}

func currentClock(c *EmailChangeCeremony) time.Time {
	if c.now.IsZero() {
		return time.Now().UTC()
	}
	return c.now
}

func newProofCode() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// RegisterAccount records the current primary email of one account.
func (c *EmailChangeCeremony) RegisterAccount(accountID, email string) error {
	account := normalizeAccountID(accountID)
	normalizedEmail, err := normalizeEmail(email)
	if err != nil {
		return err
	}
	if account == "" {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.current[account]; exists {
		return fmt.Errorf("%w: account %q is already registered", ErrInvalidRequest, account)
	}
	if err := c.ensureEmailAvailableLocked(normalizedEmail); err != nil {
		return err
	}

	c.current[account] = normalizedEmail
	c.emailOwners[normalizedEmail] = account
	return nil
}

// Request registers one pending email change and returns both proof codes.
func (c *EmailChangeCeremony) Request(input ChangeRequestInput) (ChangeIssued, error) {
	account := normalizeAccountID(input.AccountID)
	oldEmail, err := normalizeEmail(input.OldEmail)
	if err != nil {
		return ChangeIssued{}, err
	}
	newEmail, err := normalizeEmail(input.NewEmail)
	if err != nil {
		return ChangeIssued{}, err
	}
	if account == "" {
		return ChangeIssued{}, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	currentEmail, registered := c.current[account]
	if !registered {
		return ChangeIssued{}, fmt.Errorf("%w: account %q is not registered", ErrInvalidRequest, account)
	}
	if currentEmail != oldEmail {
		return ChangeIssued{}, fmt.Errorf("%w: old email does not match the current address", ErrInvalidRequest)
	}
	if oldEmail == newEmail {
		return ChangeIssued{}, fmt.Errorf("%w: new email must differ from the current address", ErrInvalidRequest)
	}

	for _, grant := range c.grants {
		if grant.AccountID == account && grant.Status == ChangePending {
			return ChangeIssued{}, ErrPendingExists
		}
	}
	if err := c.ensureEmailAvailableLocked(newEmail); err != nil {
		return ChangeIssued{}, err
	}

	oldCode, err := newProofCode()
	if err != nil {
		return ChangeIssued{}, fmt.Errorf("generate old proof code: %w", err)
	}
	newCode, err := newProofCode()
	if err != nil {
		return ChangeIssued{}, fmt.Errorf("generate new proof code: %w", err)
	}

	c.seq++
	grantID := fmt.Sprintf("grant-%d", c.seq)
	issuedAt := currentClock(c)
	grant := ChangeGrant{
		ID:        grantID,
		AccountID: account,
		OldEmail:  oldEmail,
		NewEmail:  newEmail,
		Status:    ChangePending,
		IssuedAt:  issuedAt,
		ExpiresAt: issuedAt.Add(c.cfg.ConfirmWindow),
	}

	c.grants[grantID] = grant
	c.codes[grantID] = [2]string{oldCode, newCode}
	c.reservations[newEmail] = grantID
	c.stats.Requests++

	return ChangeIssued{Grant: grant, OldCode: oldCode, NewCode: newCode}, nil
}

// Confirm records one side proof and commits once both sides are confirmed.
func (c *EmailChangeCeremony) Confirm(proof ChangeProof) (ChangeGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	grant, ok := c.grants[proof.GrantID]
	if !ok {
		return ChangeGrant{}, ErrGrantNotFound
	}

	switch grant.Status {
	case ChangeCommitted, ChangeCancelled:
		return grant, fmt.Errorf("%w: grant %s is %s", ErrGrantClosed, proof.GrantID, grant.Status)
	case ChangeExpired:
		return grant, fmt.Errorf("%w: grant %s", ErrGrantExpired, proof.GrantID)
	case ChangeLocked:
		return grant, fmt.Errorf("%w: grant %s", ErrGrantLocked, proof.GrantID)
	case ChangePending:
	default:
		return grant, fmt.Errorf("%w: grant %s has unknown status", ErrGrantClosed, proof.GrantID)
	}

	now := currentClock(c)
	if !now.Before(grant.ExpiresAt) {
		grant = c.transitionExpiredLocked(grant.ID)
		return grant, ErrGrantExpired
	}

	sideIndex, validSide := proofSideIndex(proof.Side)
	if !validSide {
		return grant, fmt.Errorf("%w: unknown confirmation side %q", ErrInvalidRequest, proof.Side)
	}
	if strings.TrimSpace(proof.Code) == "" {
		return grant, fmt.Errorf("%w: proof code is blank", ErrInvalidRequest)
	}

	expectedEmail := grant.OldEmail
	if sideIndex == 1 {
		expectedEmail = grant.NewEmail
	}
	if canonicalEmail(proof.Email) != expectedEmail {
		cause := fmt.Errorf("%w: proof email does not match the %s side", ErrProofMismatch, proof.Side)
		return c.recordProofFailureLocked(grant, cause)
	}

	storedCodes := c.codes[grant.ID]
	if proof.Code != storedCodes[sideIndex] {
		cause := fmt.Errorf("%w: proof code does not match the %s side", ErrProofMismatch, proof.Side)
		return c.recordProofFailureLocked(grant, cause)
	}

	alreadyConfirmed := (sideIndex == 0 && grant.OldConfirmed) ||
		(sideIndex == 1 && grant.NewConfirmed)
	if alreadyConfirmed {
		return grant, nil
	}

	if sideIndex == 0 {
		grant.OldConfirmed = true
	} else {
		grant.NewConfirmed = true
	}
	c.grants[grant.ID] = grant

	if grant.OldConfirmed && grant.NewConfirmed {
		return c.commitGrantLocked(grant, now), nil
	}
	return grant, nil
}

// Lookup returns one grant by identifier.
func (c *EmailChangeCeremony) Lookup(grantID string) (ChangeGrant, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	grant, ok := c.grants[grantID]
	return grant, ok
}

// Cancel closes a pending grant without changing the account address.
func (c *EmailChangeCeremony) Cancel(grantID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	grant, ok := c.grants[grantID]
	if !ok {
		return ErrGrantNotFound
	}
	if grant.Status != ChangePending {
		return fmt.Errorf("%w: grant %s is %s", ErrGrantClosed, grantID, grant.Status)
	}

	grant.Status = ChangeCancelled
	c.grants[grantID] = grant
	c.releaseReservationLocked(grant)
	c.stats.Cancelled++
	return nil
}

// CurrentEmail returns the current primary email of one account.
func (c *EmailChangeCeremony) CurrentEmail(accountID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	email, ok := c.current[normalizeAccountID(accountID)]
	return email, ok
}

// AliasState reports a retired email that is still inside its cooldown.
func (c *EmailChangeCeremony) AliasState(email string) (AliasRecord, bool) {
	normalizedEmail := canonicalEmail(email)
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.aliases[normalizedEmail]
	if !ok {
		return AliasRecord{}, false
	}

	now := currentClock(c)
	if !now.Before(record.Until) {
		delete(c.aliases, normalizedEmail)
		return AliasRecord{}, false
	}
	return record, true
}

// PendingForAccount returns the number of pending grants of one account.
func (c *EmailChangeCeremony) PendingForAccount(accountID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	account := normalizeAccountID(accountID)
	pending := 0
	for _, grant := range c.grants {
		if grant.AccountID == account && grant.Status == ChangePending {
			pending++
		}
	}
	return pending
}

// SweepExpired marks pending grants past their confirmation window as expired.
func (c *EmailChangeCeremony) SweepExpired() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := currentClock(c)
	expired := 0
	for grantID, grant := range c.grants {
		if grant.Status == ChangePending && !now.Before(grant.ExpiresAt) {
			c.transitionExpiredLocked(grantID)
			expired++
		}
	}
	return expired
}

// Stats returns ceremony counters.
func (c *EmailChangeCeremony) Stats() ChangeStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	for _, grant := range c.grants {
		if grant.Status == ChangePending {
			stats.Pending++
		}
	}
	return stats
}

// Snapshot serialises addresses, aliases and all grants.
func (c *EmailChangeCeremony) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := currentClock(c)
	for email, alias := range c.aliases {
		if !now.Before(alias.Until) {
			delete(c.aliases, email)
		}
	}

	snapshot := snapshotData{
		Version:      snapshotVersion,
		Seq:          c.seq,
		Stats:        c.stats,
		Accounts:     c.current,
		EmailOwners:  c.emailOwners,
		Aliases:      c.aliases,
		Grants:       c.grants,
		Codes:        c.codes,
		Reservations: c.reservations,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the ceremony state from a snapshot.
func (c *EmailChangeCeremony) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	c.seq = snapshot.Seq
	c.stats = snapshot.Stats
	c.current = snapshot.Accounts
	c.emailOwners = snapshot.EmailOwners
	c.aliases = snapshot.Aliases
	c.grants = snapshot.Grants
	c.codes = snapshot.Codes
	c.reservations = snapshot.Reservations
	return nil
}

func (c *EmailChangeCeremony) ensureEmailAvailableLocked(email string) error {
	if owner, ok := c.emailOwners[email]; ok {
		return fmt.Errorf("%w: %s is currently owned by account %q", ErrEmailInUse, email, owner)
	}

	now := currentClock(c)
	if alias, ok := c.aliases[email]; ok {
		if now.Before(alias.Until) {
			return fmt.Errorf("%w: %s is in retired-address cooldown until %s", ErrEmailInUse, email, alias.Until.Format(time.RFC3339Nano))
		}
		delete(c.aliases, email)
	}

	if grantID, ok := c.reservations[email]; ok {
		return fmt.Errorf("%w: %s is reserved by grant %s", ErrEmailInUse, email, grantID)
	}
	return nil
}

func (c *EmailChangeCeremony) releaseReservationLocked(grant ChangeGrant) {
	if grantID, ok := c.reservations[grant.NewEmail]; ok && grantID == grant.ID {
		delete(c.reservations, grant.NewEmail)
	}
}

func (c *EmailChangeCeremony) transitionExpiredLocked(grantID string) ChangeGrant {
	grant := c.grants[grantID]
	if grant.Status != ChangePending {
		return grant
	}

	grant.Status = ChangeExpired
	c.grants[grantID] = grant
	c.stats.Expired++
	c.releaseReservationLocked(grant)
	return grant
}

func (c *EmailChangeCeremony) recordProofFailureLocked(grant ChangeGrant, cause error) (ChangeGrant, error) {
	grant.Attempts++
	c.grants[grant.ID] = grant

	maxAttempts := c.cfg.MaxProofAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if grant.Attempts >= maxAttempts {
		grant.Status = ChangeLocked
		c.grants[grant.ID] = grant
		c.stats.Locked++
		c.releaseReservationLocked(grant)
		return grant, fmt.Errorf("%w: %d bad proof attempts", ErrGrantLocked, grant.Attempts)
	}
	return grant, cause
}

func (c *EmailChangeCeremony) commitGrantLocked(grant ChangeGrant, now time.Time) ChangeGrant {
	grant.Status = ChangeCommitted
	grant.CommittedAt = now
	grant.AliasUntil = now.Add(c.cfg.AliasCooldown)

	accountID := grant.AccountID
	oldEmail := grant.OldEmail
	newEmail := grant.NewEmail

	c.current[accountID] = newEmail
	delete(c.emailOwners, oldEmail)
	c.emailOwners[newEmail] = accountID
	c.aliases[oldEmail] = AliasRecord{
		Email:     oldEmail,
		AccountID: accountID,
		Until:     grant.AliasUntil,
	}
	delete(c.reservations, newEmail)
	c.stats.Commits++
	c.grants[grant.ID] = grant
	return grant
}

func validateSnapshot(snapshot *snapshotData) error {
	if snapshot.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if snapshot.Accounts == nil || snapshot.EmailOwners == nil || snapshot.Aliases == nil ||
		snapshot.Grants == nil || snapshot.Codes == nil || snapshot.Reservations == nil {
		return errors.New("snapshot is missing required state maps")
	}
	if len(snapshot.Codes) != len(snapshot.Grants) {
		return errors.New("code map does not match grant map")
	}

	for accountID, email := range snapshot.Accounts {
		if accountID == "" || normalizeAccountID(accountID) != accountID {
			return errors.New("invalid account key")
		}
		normalizedEmail, err := normalizeEmail(email)
		if err != nil || normalizedEmail != email {
			return errors.New("invalid account email")
		}
		owner, ok := snapshot.EmailOwners[email]
		if !ok || owner != accountID {
			return errors.New("account and email ownership indexes disagree")
		}
	}

	for email, accountID := range snapshot.EmailOwners {
		normalizedEmail, err := normalizeEmail(email)
		if err != nil || normalizedEmail != email {
			return errors.New("invalid owner email key")
		}
		if accountID == "" || normalizeAccountID(accountID) != accountID {
			return errors.New("invalid owner account")
		}
		if snapshot.Accounts[accountID] != email {
			return errors.New("owner index points to inconsistent account")
		}
	}

	pendingByAccount := make(map[string]string)
	statusCounts := map[string]int{}
	for grantID, grant := range snapshot.Grants {
		if grantID == "" || grant.ID != grantID {
			return errors.New("grant key and grant ID disagree")
		}
		if grant.AccountID == "" || normalizeAccountID(grant.AccountID) != grant.AccountID {
			return errors.New("invalid grant account")
		}
		oldEmail, err := normalizeEmail(grant.OldEmail)
		if err != nil || oldEmail != grant.OldEmail {
			return errors.New("invalid grant old email")
		}
		newEmail, err := normalizeEmail(grant.NewEmail)
		if err != nil || newEmail != grant.NewEmail {
			return errors.New("invalid grant new email")
		}
		if grant.IssuedAt.IsZero() || grant.ExpiresAt.IsZero() || grant.ExpiresAt.Before(grant.IssuedAt) {
			return errors.New("invalid grant time window")
		}
		codes, ok := snapshot.Codes[grantID]
		if !ok || len(codes) != 2 || codes[0] == "" || codes[1] == "" {
			return errors.New("grant proof codes are missing")
		}

		statusCounts[grant.Status]++
		switch grant.Status {
		case ChangePending:
			if grant.OldConfirmed && grant.NewConfirmed {
				return errors.New("pending grant has both sides confirmed")
			}
			if _, exists := pendingByAccount[grant.AccountID]; exists {
				return errors.New("snapshot contains multiple pending grants for one account")
			}
			pendingByAccount[grant.AccountID] = grantID
			reservedGrantID, ok := snapshot.Reservations[grant.NewEmail]
			if !ok || reservedGrantID != grantID {
				return errors.New("pending grant reservation is inconsistent")
			}
		case ChangeCommitted:
			if !grant.OldConfirmed || !grant.NewConfirmed {
				return errors.New("committed grant is missing confirmations")
			}
			if grant.CommittedAt.IsZero() || grant.AliasUntil.IsZero() {
				return errors.New("committed grant is missing commit timing")
			}
			if snapshot.Accounts[grant.AccountID] != grant.NewEmail ||
				snapshot.EmailOwners[grant.NewEmail] != grant.AccountID {
				return errors.New("committed grant primary email is inconsistent")
			}
			alias, ok := snapshot.Aliases[grant.OldEmail]
			if !ok || alias.Email != grant.OldEmail || alias.AccountID != grant.AccountID ||
				!alias.Until.Equal(grant.AliasUntil) {
				return errors.New("committed grant retired alias is inconsistent")
			}
			if reservedGrantID, ok := snapshot.Reservations[grant.NewEmail]; ok && reservedGrantID == grantID {
				return errors.New("committed grant still has a reservation")
			}
		case ChangeExpired, ChangeCancelled:
			if reservedGrantID, ok := snapshot.Reservations[grant.NewEmail]; ok && reservedGrantID == grantID {
				return errors.New("closed grant still has a reservation")
			}
		case ChangeLocked:
			if grant.Attempts < 1 {
				return errors.New("locked grant has no failed attempts")
			}
		default:
			return errors.New("unknown grant status")
		}
	}

	for email, grantID := range snapshot.Reservations {
		grant, ok := snapshot.Grants[grantID]
		if !ok || grant.Status != ChangePending || grant.NewEmail != email {
			return errors.New("reservation index is inconsistent")
		}
	}

	for email, alias := range snapshot.Aliases {
		normalizedEmail, err := normalizeEmail(email)
		if err != nil || normalizedEmail != email {
			return errors.New("invalid alias email key")
		}
		if alias.Email != email || alias.AccountID == "" || alias.Until.IsZero() {
			return errors.New("invalid alias record")
		}
		if normalizeAccountID(alias.AccountID) != alias.AccountID {
			return errors.New("invalid alias account")
		}
		if _, isCurrent := snapshot.EmailOwners[email]; isCurrent {
			return errors.New("retired alias overlaps a current email")
		}
		if _, accountExists := snapshot.Accounts[alias.AccountID]; !accountExists {
			return errors.New("alias references an unknown account")
		}
	}

	if snapshot.Stats.Requests != len(snapshot.Grants) {
		return errors.New("request counter does not match grants")
	}
	if snapshot.Stats.Commits != statusCounts[ChangeCommitted] ||
		snapshot.Stats.Expired != statusCounts[ChangeExpired] ||
		snapshot.Stats.Cancelled != statusCounts[ChangeCancelled] ||
		snapshot.Stats.Locked != statusCounts[ChangeLocked] {
		return errors.New("snapshot counters are inconsistent")
	}
	return nil
}
