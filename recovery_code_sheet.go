package task

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sentinel errors reported by the recovery code sheet.
var (
	ErrInvalidCount   = errors.New("invalid recovery code count")
	ErrInvalidUser    = errors.New("invalid recovery sheet user")
	ErrUserLimit      = errors.New("tracked user limit reached")
	ErrUserNotFound   = errors.New("recovery sheet user not found")
	ErrCodeInvalid    = errors.New("recovery code invalid")
	ErrCodeUsed       = errors.New("recovery code already used")
	ErrStaleCode      = errors.New("recovery code from an old generation")
	ErrSheetRevoked   = errors.New("recovery sheet revoked")
	ErrSheetExhausted = errors.New("recovery sheet exhausted")
	ErrBadSnapshot    = errors.New("malformed recovery sheet snapshot")
)

// Sheet status values.
const (
	SheetActive    = "active"
	SheetExhausted = "exhausted"
	SheetRevoked   = "revoked"
)

const (
	snapshotVersion = 1
	snapshotMagic   = "recovery-code-sheet-v1"
)

// SheetConfig carries the hard limits of the recovery code sheet.
type SheetConfig struct {
	MaxCodesPerSheet int
	MaxUsers         int
	WarnAt           int
}

// CodeSheet is the one-time plaintext result of an issue call.
type CodeSheet struct {
	UserID     string
	Generation uint64
	Codes      []string
	Total      int
	Remaining  int
}

// SheetView is the read-only state of one user's current sheet.
type SheetView struct {
	UserID     string
	Generation uint64
	Total      int
	Remaining  int
	Used       int
	Status     string
	Warning    bool
}

// ConsumeResult reports one successful code redemption.
type ConsumeResult struct {
	UserID     string
	Generation uint64
	Remaining  int
	Warning    bool
}

// SheetStats is a read-only summary of the sheet ledger.
type SheetStats struct {
	Users         int
	ActiveSheets  int
	RevokedSheets int
}

type storedCode struct {
	digest [sha256.Size]byte
	used   bool
}

type storedSheet struct {
	generation uint64
	codes      []storedCode
	remaining  int
	revoked    bool
}

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotState struct {
	Version int             `json:"version"`
	Users   []snapshotSheet `json:"users"`
}

type snapshotSheet struct {
	UserID     string         `json:"user_id"`
	Generation uint64         `json:"generation"`
	Revoked    bool           `json:"revoked"`
	Codes      []snapshotCode `json:"codes"`
}

type snapshotCode struct {
	Digest string `json:"digest"`
	Used   bool   `json:"used"`
}

// RecoveryCodeSheet owns one active recovery code sheet per user.
type RecoveryCodeSheet struct {
	cfg    SheetConfig
	mu     sync.Mutex
	sheets map[string]*storedSheet
}

// NewRecoveryCodeSheet builds an empty sheet ledger with the given limits.
func NewRecoveryCodeSheet(cfg SheetConfig) *RecoveryCodeSheet {
	return &RecoveryCodeSheet{
		cfg:    cfg,
		sheets: make(map[string]*storedSheet),
	}
}

// Config returns the limits the ledger was built with.
func (s *RecoveryCodeSheet) Config() SheetConfig {
	return s.cfg
}

// Issue creates a new generation and returns the only plaintext copy.
func (s *RecoveryCodeSheet) Issue(userID string, count int) (CodeSheet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if userID == "" {
		return CodeSheet{}, ErrInvalidUser
	}
	if count < 1 || count > s.cfg.MaxCodesPerSheet {
		return CodeSheet{}, ErrInvalidCount
	}

	current, exists := s.sheets[userID]
	if !exists && len(s.sheets) >= s.cfg.MaxUsers {
		return CodeSheet{}, ErrUserLimit
	}

	generation := uint64(1)
	if exists {
		generation = current.generation + 1
	}

	codes := make([]string, 0, count)
	records := make([]storedCode, 0, count)
	byDigest := make(map[[sha256.Size]byte]struct{}, count)
	for len(codes) < count {
		randomPart := make([]byte, 20)
		if _, err := rand.Read(randomPart); err != nil {
			return CodeSheet{}, fmt.Errorf("generate recovery code: %w", err)
		}
		code := fmt.Sprintf("g%d-%s", generation, hex.EncodeToString(randomPart))
		digest := sha256.Sum256([]byte(code))
		if _, duplicate := byDigest[digest]; duplicate {
			continue
		}
		byDigest[digest] = struct{}{}
		codes = append(codes, code)
		records = append(records, storedCode{digest: digest})
	}

	s.sheets[userID] = &storedSheet{
		generation: generation,
		codes:      records,
		remaining:  count,
	}
	return CodeSheet{
		UserID:     userID,
		Generation: generation,
		Codes:      codes,
		Total:      count,
		Remaining:  count,
	}, nil
}

// Consume redeems one unused code of the current generation.
func (s *RecoveryCodeSheet) Consume(userID, code string) (ConsumeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sheet := s.sheets[userID]
	if sheet == nil {
		return ConsumeResult{}, ErrUserNotFound
	}
	if sheet.revoked {
		return ConsumeResult{}, ErrSheetRevoked
	}
	if sheet.remaining <= 0 {
		return ConsumeResult{}, ErrSheetExhausted
	}

	generation, valid := recoveryCodeGeneration(code)
	if !valid {
		return ConsumeResult{}, ErrCodeInvalid
	}
	if generation != sheet.generation {
		return ConsumeResult{}, ErrStaleCode
	}

	digest := sha256.Sum256([]byte(code))
	for i := range sheet.codes {
		record := &sheet.codes[i]
		if record.digest != digest {
			continue
		}
		if record.used {
			return ConsumeResult{}, ErrCodeUsed
		}
		record.used = true
		sheet.remaining--
		return ConsumeResult{
			UserID:     userID,
			Generation: sheet.generation,
			Remaining:  sheet.remaining,
			Warning:    s.warning(sheet.remaining),
		}, nil
	}
	return ConsumeResult{}, ErrCodeInvalid
}

// Remaining returns the unused code count of one user's current sheet.
func (s *RecoveryCodeSheet) Remaining(userID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sheet := s.sheets[userID]
	if sheet == nil {
		return 0, ErrUserNotFound
	}
	return sheet.remaining, nil
}

// Revoke invalidates the current sheet and returns the remaining count.
func (s *RecoveryCodeSheet) Revoke(userID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sheet := s.sheets[userID]
	if sheet == nil {
		return 0, ErrUserNotFound
	}
	if sheet.revoked {
		return 0, nil
	}
	sheet.revoked = true
	return sheet.remaining, nil
}

// Lookup returns the view of one user's current sheet.
func (s *RecoveryCodeSheet) Lookup(userID string) (SheetView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sheet := s.sheets[userID]
	if sheet == nil {
		return SheetView{}, false
	}
	status := SheetActive
	if sheet.revoked {
		status = SheetRevoked
	} else if sheet.remaining <= 0 {
		status = SheetExhausted
	}
	return SheetView{
		UserID:     userID,
		Generation: sheet.generation,
		Total:      len(sheet.codes),
		Remaining:  sheet.remaining,
		Used:       len(sheet.codes) - sheet.remaining,
		Status:     status,
		Warning:    s.warning(sheet.remaining),
	}, true
}

// CodeCount returns the total code count of one user's current sheet.
func (s *RecoveryCodeSheet) CodeCount(userID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	sheet := s.sheets[userID]
	if sheet == nil {
		return 0
	}
	return len(sheet.codes)
}

// SheetCount returns the number of tracked users.
func (s *RecoveryCodeSheet) SheetCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sheets)
}

// Stats returns the current sheet counters.
func (s *RecoveryCodeSheet) Stats() SheetStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := SheetStats{Users: len(s.sheets)}
	for _, sheet := range s.sheets {
		switch {
		case sheet.revoked:
			stats.RevokedSheets++
		case sheet.remaining > 0:
			stats.ActiveSheets++
		}
	}
	return stats
}

// Snapshot exports generations, digests and used marks without plaintext.
func (s *RecoveryCodeSheet) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	userIDs := make([]string, 0, len(s.sheets))
	for userID := range s.sheets {
		userIDs = append(userIDs, userID)
	}
	sort.Strings(userIDs)

	state := snapshotState{
		Version: snapshotVersion,
		Users:   make([]snapshotSheet, 0, len(userIDs)),
	}
	for _, userID := range userIDs {
		sheet := s.sheets[userID]
		codes := make([]snapshotCode, 0, len(sheet.codes))
		for _, code := range sheet.codes {
			codes = append(codes, snapshotCode{
				Digest: hex.EncodeToString(code.digest[:]),
				Used:   code.used,
			})
		}
		state.Users = append(state.Users, snapshotSheet{
			UserID:     userID,
			Generation: sheet.generation,
			Revoked:    sheet.revoked,
			Codes:      codes,
		})
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("marshal recovery sheet snapshot: %w", err)
	}
	checksum := sha256.Sum256(payload)
	envelope, err := json.Marshal(snapshotEnvelope{
		Magic:    snapshotMagic,
		Payload:  payload,
		Checksum: hex.EncodeToString(checksum[:]),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal recovery sheet snapshot envelope: %w", err)
	}
	return envelope, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (s *RecoveryCodeSheet) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sheets, err := decodeSnapshot(data, s.cfg)
	if err != nil {
		return ErrBadSnapshot
	}
	s.sheets = sheets
	return nil
}

func (s *RecoveryCodeSheet) warning(remaining int) bool {
	return remaining == 0 || remaining <= s.cfg.WarnAt
}

func recoveryCodeGeneration(code string) (uint64, bool) {
	if !strings.HasPrefix(code, "g") {
		return 0, false
	}
	rest := code[1:]
	separator := strings.IndexByte(rest, '-')
	if separator <= 0 || separator == len(rest)-1 {
		return 0, false
	}
	generationText := rest[:separator]
	for i := range generationText {
		if generationText[i] < '0' || generationText[i] > '9' {
			return 0, false
		}
	}
	generation, err := strconv.ParseUint(generationText, 10, 64)
	if err != nil || generation == 0 {
		return 0, false
	}
	return generation, true
}

func decodeSnapshot(data []byte, cfg SheetConfig) (map[string]*storedSheet, error) {
	var envelope snapshotEnvelope
	if err := strictJSON(data, &envelope); err != nil {
		return nil, err
	}
	if envelope.Magic != snapshotMagic || envelope.Payload == nil || envelope.Checksum == "" {
		return nil, ErrBadSnapshot
	}
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(checksum) != sha256.Size {
		return nil, ErrBadSnapshot
	}
	actual := sha256.Sum256(envelope.Payload)
	if !bytes.Equal(actual[:], checksum) {
		return nil, ErrBadSnapshot
	}

	var state snapshotState
	if err := strictJSON(envelope.Payload, &state); err != nil {
		return nil, err
	}
	if state.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if len(state.Users) > cfg.MaxUsers {
		return nil, ErrBadSnapshot
	}

	sheets := make(map[string]*storedSheet, len(state.Users))
	for _, encodedSheet := range state.Users {
		if encodedSheet.UserID == "" || encodedSheet.Generation == 0 {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := sheets[encodedSheet.UserID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if len(encodedSheet.Codes) < 1 || len(encodedSheet.Codes) > cfg.MaxCodesPerSheet {
			return nil, ErrBadSnapshot
		}

		sheet := &storedSheet{
			generation: encodedSheet.Generation,
			codes:      make([]storedCode, 0, len(encodedSheet.Codes)),
			revoked:    encodedSheet.Revoked,
		}
		seen := make(map[[sha256.Size]byte]struct{}, len(encodedSheet.Codes))
		for _, encodedCode := range encodedSheet.Codes {
			digestBytes, err := hex.DecodeString(encodedCode.Digest)
			if err != nil || len(digestBytes) != sha256.Size {
				return nil, ErrBadSnapshot
			}
			var digest [sha256.Size]byte
			copy(digest[:], digestBytes)
			if _, duplicate := seen[digest]; duplicate {
				return nil, ErrBadSnapshot
			}
			seen[digest] = struct{}{}
			sheet.codes = append(sheet.codes, storedCode{digest: digest, used: encodedCode.Used})
			if !encodedCode.Used {
				sheet.remaining++
			}
		}
		sheets[encodedSheet.UserID] = sheet
	}
	return sheets, nil
}

func strictJSON(data []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("trailing JSON value")
		}
		return err
	}
	return nil
}
