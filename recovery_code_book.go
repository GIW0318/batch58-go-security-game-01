package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Sentinel errors reported by the recovery code book.
var (
	ErrInvalidRequest    = errors.New("invalid recovery code request")
	ErrNoActiveBook      = errors.New("no active recovery code book")
	ErrBookRevoked       = errors.New("recovery code book revoked")
	ErrBookExpired       = errors.New("recovery code book expired")
	ErrCodeRejected      = errors.New("recovery code rejected")
	ErrCodeConsumed      = errors.New("recovery code already consumed")
	ErrAttemptsExhausted = errors.New("recovery code attempt budget exhausted")
	ErrBadSnapshot       = errors.New("malformed recovery code snapshot")
)

// Book status values.
const (
	BookActive     = "active"
	BookSuperseded = "superseded"
	BookRevoked    = "revoked"
	BookExpired    = "expired"
)

const (
	snapshotFormat  = "gsb/batch58-go-safety-auth-14/recovery-code-book"
	snapshotVersion = 1
	digestDomain    = "gsb/batch58-go-safety-auth-14/recovery-code/v1\x00"

	codeAlphabet  = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codeGroups    = 3
	codeGroupSize = 4
)

// CodebookConfig carries the per-book limits and lifetime.
type CodebookConfig struct {
	MaxCodesPerBook    int
	MaxAttemptsPerBook int
	BookTTL            time.Duration
}

// BookIssue is returned once when a new recovery code book is issued.
type BookIssue struct {
	AccountID  string
	Generation int
	Codes      []string
	IssuedAt   time.Time
	ExpiresAt  time.Time
}

// BookStatus is the queryable summary of one generation of a book.
type BookStatus struct {
	AccountID    string
	Generation   int
	Status       string
	TotalCodes   int
	Remaining    int
	AttemptsUsed int
	AttemptsLeft int
	IssuedAt     time.Time
	ExpiresAt    time.Time
	RevokedAt    time.Time
}

// RedeemResult describes one successful recovery code redemption.
type RedeemResult struct {
	AccountID  string
	Generation int
	CodeIndex  int
	Remaining  int
}

// codeRecord holds only a code digest plus its consumption flag. Plaintext
// codes never enter the ledger state after IssueBook returns.
type codeRecord struct {
	Digest   string `json:"digest"`
	Consumed bool   `json:"consumed"`
}

// book is one generation of recovery codes for a single account.
type book struct {
	AccountID    string       `json:"account_id"`
	Generation   int          `json:"generation"`
	Status       string       `json:"status"`
	Codes        []codeRecord `json:"codes"`
	AttemptsUsed int          `json:"attempts_used"`
	IssuedAt     time.Time    `json:"issued_at"`
	ExpiresAt    time.Time    `json:"expires_at"`
	RevokedAt    time.Time    `json:"revoked_at"`
}

// RecoveryCodeBook owns the per-account recovery code generations. All state
// transitions happen under mu so issue/redeem/revoke are atomic and a code
// can be claimed by at most one concurrent redemption.
type RecoveryCodeBook struct {
	cfg      CodebookConfig
	now      time.Time
	mu       sync.Mutex
	accounts map[string][]*book
}

// NewRecoveryCodeBook builds an empty code book with the given limits.
func NewRecoveryCodeBook(cfg CodebookConfig) *RecoveryCodeBook {
	return &RecoveryCodeBook{
		cfg:      cfg,
		accounts: make(map[string][]*book),
	}
}

// Config returns the limits the book was built with.
func (b *RecoveryCodeBook) Config() CodebookConfig {
	return b.cfg
}

// SetNow moves the module clock used for expiry decisions. The ledger never
// reads the wall clock; every deadline is evaluated against this value.
func (b *RecoveryCodeBook) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// codeDigest returns the stored digest of a recovery code.
func codeDigest(code string) string {
	sum := sha256.Sum256([]byte(digestDomain + code))
	return hex.EncodeToString(sum[:])
}

// generateCode mints one recovery code in XXXX-XXXX-XXXX form. The alphabet
// size divides 256, so modulo selection over random bytes is unbiased.
func generateCode() (string, error) {
	raw := make([]byte, codeGroups*codeGroupSize)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	formatted := make([]byte, codeGroups*codeGroupSize+codeGroups-1)
	for group := 0; group < codeGroups; group++ {
		src := group * codeGroupSize
		dst := group * (codeGroupSize + 1)
		for i := 0; i < codeGroupSize; i++ {
			formatted[dst+i] = codeAlphabet[int(raw[src+i])%len(codeAlphabet)]
		}
		if group < codeGroups-1 {
			formatted[dst+codeGroupSize] = '-'
		}
	}
	return string(formatted), nil
}

// countUnusedCodes reports how many codes in the book are still unconsumed.
func countUnusedCodes(bk *book) int {
	remaining := 0
	for i := range bk.Codes {
		if !bk.Codes[i].Consumed {
			remaining++
		}
	}
	return remaining
}

// toStatus builds the public, plaintext-free status summary of one book.
func toStatus(accountID string, bk *book, maxAttempts int) BookStatus {
	attemptsLeft := maxAttempts - bk.AttemptsUsed
	if attemptsLeft < 0 {
		attemptsLeft = 0
	}
	return BookStatus{
		AccountID:    accountID,
		Generation:   bk.Generation,
		Status:       bk.Status,
		TotalCodes:   len(bk.Codes),
		Remaining:    countUnusedCodes(bk),
		AttemptsUsed: bk.AttemptsUsed,
		AttemptsLeft: attemptsLeft,
		IssuedAt:     bk.IssuedAt,
		ExpiresAt:    bk.ExpiresAt,
		RevokedAt:    bk.RevokedAt,
	}
}

// IssueBook replaces the active book of one account with a new generation.
func (b *RecoveryCodeBook) IssueBook(accountID string, count int) (BookIssue, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if accountID == "" {
		return BookIssue{}, ErrInvalidRequest
	}
	if count < 1 || count > b.cfg.MaxCodesPerBook {
		return BookIssue{}, ErrInvalidRequest
	}
	if b.cfg.MaxAttemptsPerBook <= 0 || b.cfg.BookTTL <= 0 {
		return BookIssue{}, ErrInvalidRequest
	}

	codes := make([]string, 0, count)
	records := make([]codeRecord, 0, count)
	seen := make(map[string]struct{}, count)
	for len(codes) < count {
		code, err := generateCode()
		if err != nil {
			return BookIssue{}, fmt.Errorf("mint recovery code: %w", err)
		}
		if _, duplicate := seen[code]; duplicate {
			continue
		}
		seen[code] = struct{}{}
		codes = append(codes, code)
		records = append(records, codeRecord{Digest: codeDigest(code)})
	}

	now := b.now
	generation := 1
	existing := b.accounts[accountID]
	if len(existing) > 0 {
		generation = existing[len(existing)-1].Generation + 1
		for _, old := range existing {
			if old.Status == BookActive {
				old.Status = BookSuperseded
			}
		}
	}

	newBook := &book{
		AccountID:  accountID,
		Generation: generation,
		Status:     BookActive,
		Codes:      records,
		IssuedAt:   now,
		ExpiresAt:  now.Add(b.cfg.BookTTL),
	}
	b.accounts[accountID] = append(existing, newBook)

	return BookIssue{
		AccountID:  accountID,
		Generation: generation,
		Codes:      codes,
		IssuedAt:   now,
		ExpiresAt:  newBook.ExpiresAt,
	}, nil
}

// Status returns the newest generation of one account.
func (b *RecoveryCodeBook) Status(accountID string) (BookStatus, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	books := b.accounts[accountID]
	if len(books) == 0 {
		return BookStatus{}, false
	}
	return toStatus(accountID, books[len(books)-1], b.cfg.MaxAttemptsPerBook), true
}

// LookupBook returns one exact generation of one account.
func (b *RecoveryCodeBook) LookupBook(accountID string, generation int) (BookStatus, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, bk := range b.accounts[accountID] {
		if bk.Generation == generation {
			return toStatus(accountID, bk, b.cfg.MaxAttemptsPerBook), true
		}
	}
	return BookStatus{}, false
}

// Remaining returns the unused code count of the newest book.
func (b *RecoveryCodeBook) Remaining(accountID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	books := b.accounts[accountID]
	if len(books) == 0 {
		return 0
	}
	return countUnusedCodes(books[len(books)-1])
}

// Generation returns the newest generation number of one account.
func (b *RecoveryCodeBook) Generation(accountID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	books := b.accounts[accountID]
	if len(books) == 0 {
		return 0
	}
	return books[len(books)-1].Generation
}

// AttemptsLeft returns the attempt budget left on the newest book.
func (b *RecoveryCodeBook) AttemptsLeft(accountID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	books := b.accounts[accountID]
	if len(books) == 0 {
		return 0
	}
	left := b.cfg.MaxAttemptsPerBook - books[len(books)-1].AttemptsUsed
	if left < 0 {
		return 0
	}
	return left
}

// Redeem consumes one unused code of the newest book. The whole check-and-claim
// runs under one mutex, so redemption and session establishment are a single
// atomic step and concurrent submissions of the same code have one winner.
func (b *RecoveryCodeBook) Redeem(accountID, code string) (RedeemResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	books := b.accounts[accountID]
	if len(books) == 0 {
		return RedeemResult{}, ErrNoActiveBook
	}
	bk := books[len(books)-1]

	switch bk.Status {
	case BookRevoked:
		return RedeemResult{}, ErrBookRevoked
	case BookExpired:
		return RedeemResult{}, ErrBookExpired
	}
	if !b.now.Before(bk.ExpiresAt) {
		bk.Status = BookExpired
		return RedeemResult{}, ErrBookExpired
	}

	if code == "" {
		return RedeemResult{}, ErrInvalidRequest
	}

	digest := codeDigest(code)
	matched := -1
	for i := range bk.Codes {
		if bk.Codes[i].Digest == digest {
			matched = i
			break
		}
	}

	// A replay of an already claimed code is reported as consumed even when
	// the per-book budget is already exhausted; the claim itself was settled
	// by the single winning redemption.
	if matched >= 0 && bk.Codes[matched].Consumed {
		bk.AttemptsUsed++
		return RedeemResult{}, ErrCodeConsumed
	}

	if bk.AttemptsUsed >= b.cfg.MaxAttemptsPerBook {
		return RedeemResult{}, ErrAttemptsExhausted
	}

	if matched < 0 {
		bk.AttemptsUsed++
		return RedeemResult{}, ErrCodeRejected
	}

	// Atomic claim: the mutex is held across the match check and the flag
	// transition, so the success result and the consumption commit are one
	// indivisible step.
	bk.Codes[matched].Consumed = true
	return RedeemResult{
		AccountID:  accountID,
		Generation: bk.Generation,
		CodeIndex:  matched + 1,
		Remaining:  countUnusedCodes(bk),
	}, nil
}

// RevokeBook revokes the newest active book and reports unused codes voided.
func (b *RecoveryCodeBook) RevokeBook(accountID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	books := b.accounts[accountID]
	if len(books) == 0 {
		return 0
	}
	bk := books[len(books)-1]
	if bk.Status != BookActive {
		return 0
	}

	voided := countUnusedCodes(bk)
	bk.Status = BookRevoked
	bk.RevokedAt = b.now
	return voided
}

// SweepExpired marks expired active books and reports how many were swept.
func (b *RecoveryCodeBook) SweepExpired() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	swept := 0
	for _, books := range b.accounts {
		for _, bk := range books {
			if bk.Status != BookActive {
				continue
			}
			if !b.now.Before(bk.ExpiresAt) {
				bk.Status = BookExpired
				swept++
			}
		}
	}
	return swept
}

// AccountCount returns the number of accounts with at least one book.
func (b *RecoveryCodeBook) AccountCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.accounts)
}

type snapshotEnvelope struct {
	Format   string            `json:"format"`
	Version  int               `json:"version"`
	Accounts []snapshotAccount `json:"accounts"`
}

type snapshotAccount struct {
	AccountID string  `json:"account_id"`
	Books     []*book `json:"books"`
}

// Snapshot exports every generation with digests, state and absolute expiry.
func (b *RecoveryCodeBook) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	env := snapshotEnvelope{
		Format:  snapshotFormat,
		Version: snapshotVersion,
	}
	for accountID, books := range b.accounts {
		env.Accounts = append(env.Accounts, snapshotAccount{
			AccountID: accountID,
			Books:     books,
		})
	}
	data, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("marshal recovery code snapshot: %w", err)
	}
	return data, nil
}

func validBookStatus(status string) bool {
	switch status {
	case BookActive, BookSuperseded, BookRevoked, BookExpired:
		return true
	default:
		return false
	}
}

// Restore replaces the whole book state from a snapshot. Any malformed payload
// is rejected and leaves the existing ledger untouched.
func (b *RecoveryCodeBook) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if env.Format != snapshotFormat || env.Version != snapshotVersion {
		return fmt.Errorf("%w: snapshot header mismatch", ErrBadSnapshot)
	}

	restored := make(map[string][]*book, len(env.Accounts))
	for _, account := range env.Accounts {
		if account.AccountID == "" || len(account.Books) == 0 {
			return fmt.Errorf("%w: empty account entry", ErrBadSnapshot)
		}
		books := make([]*book, 0, len(account.Books))
		previousGeneration := 0
		for _, bk := range account.Books {
			if bk == nil || bk.AccountID != account.AccountID || bk.Generation <= previousGeneration {
				return fmt.Errorf("%w: invalid generation chain", ErrBadSnapshot)
			}
			if !validBookStatus(bk.Status) {
				return fmt.Errorf("%w: invalid book status", ErrBadSnapshot)
			}
			if len(bk.Codes) == 0 {
				return fmt.Errorf("%w: book has no codes", ErrBadSnapshot)
			}
			for i := range bk.Codes {
				digest := bk.Codes[i].Digest
				if len(digest) != hex.EncodedLen(sha256.Size) {
					return fmt.Errorf("%w: invalid code digest", ErrBadSnapshot)
				}
				if _, err := hex.DecodeString(digest); err != nil {
					return fmt.Errorf("%w: invalid code digest", ErrBadSnapshot)
				}
			}
			if bk.AttemptsUsed < 0 {
				return fmt.Errorf("%w: negative attempt count", ErrBadSnapshot)
			}
			previousGeneration = bk.Generation
			books = append(books, bk)
		}
		restored[account.AccountID] = books
	}

	b.mu.Lock()
	b.accounts = restored
	b.mu.Unlock()
	return nil
}
