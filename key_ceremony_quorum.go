package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the ceremony module.
var (
	ErrInvalidCeremony    = errors.New("invalid ceremony request")
	ErrCeremonyExists     = errors.New("ceremony already exists")
	ErrCeremonyNotFound   = errors.New("ceremony not found")
	ErrInvalidQuorum      = errors.New("invalid quorum")
	ErrCustodianLimit     = errors.New("custodian limit reached")
	ErrDuplicateCustodian = errors.New("duplicate custodian")
	ErrDuplicateShare     = errors.New("duplicate share")
	ErrInvalidShare       = errors.New("invalid share")
	ErrCustodianUnknown   = errors.New("unknown custodian")
	ErrShareMismatch      = errors.New("share mismatch")
	ErrCustodianLocked    = errors.New("custodian locked")
	ErrAlreadyAccepted    = errors.New("share already accepted")
	ErrQuorumReached      = errors.New("quorum already reached")
	ErrQuorumUnreachable  = errors.New("quorum unreachable")
	ErrNotQuorum          = errors.New("quorum not reached")
	ErrAlreadySealed      = errors.New("ceremony already sealed")
	ErrCeremonyAborted    = errors.New("ceremony aborted")
	ErrCeremonyExpired    = errors.New("ceremony expired")
	ErrCeremonyClosed     = errors.New("ceremony closed")
	ErrBadSnapshot        = errors.New("malformed ceremony snapshot")
)

// Ceremony status values.
const (
	CeremonyOpen        = "open"
	CeremonyQuorum      = "quorum"
	CeremonySealed      = "sealed"
	CeremonyAborted     = "aborted"
	CeremonyExpired     = "expired"
	CeremonyUnreachable = "unreachable"
)

// Transcript outcome values.
const (
	OutcomeAccepted    = "accepted"
	OutcomeRejected    = "rejected"
	OutcomeLocked      = "locked"
	OutcomeAborted     = "aborted"
	OutcomeExpired     = "expired"
	OutcomeUnreachable = "unreachable"
	OutcomeSealed      = "sealed"
)

// CeremonyConfig carries the custodian ceiling, window and attempt budget.
type CeremonyConfig struct {
	MaxCustodians int
	ShareTTL      time.Duration
	MaxAttempts   int
}

// CustodianShare is one custodian with the opaque share they hold.
type CustodianShare struct {
	CustodianID string
	Share       string
}

// CeremonyState is the observable state of one ceremony.
type CeremonyState struct {
	CeremonyID  string
	Status      string
	Quorum      int
	Accepted    int
	Rejected    int
	Locked      int
	OpenedAt    time.Time
	ExpiresAt   time.Time
	SealedAt    time.Time
	ReceiptID   string
	AbortReason string
}

// TranscriptEntry is one append-only, hash-chained ceremony event.
type TranscriptEntry struct {
	Seq         int
	CustodianID string
	Outcome     string
	ShareDigest string
	Detail      string
	ChainDigest string
	At          time.Time
}

// SealReceipt is issued exactly once when a quorum is sealed.
type SealReceipt struct {
	CeremonyID       string
	ReceiptID        string
	Witnesses        []string
	SealedAt         time.Time
	TranscriptDigest string
}

type custodianRecord struct {
	id       string
	digest   string
	attempts int
	locked   bool
	accepted bool
}

type ceremony struct {
	id            string
	quorum        int
	status        string
	openedAt      time.Time
	expiresAt     time.Time
	sealedAt      time.Time
	abortReason   string
	custodians    map[string]*custodianRecord
	acceptedOrder []string
	rejected      int
	transcript    []TranscriptEntry
	receipt       *SealReceipt
}

// KeyCeremonyQuorum owns the unseal ceremonies and their share ledgers.
type KeyCeremonyQuorum struct {
	cfg CeremonyConfig

	mu         sync.Mutex
	now        time.Time
	ceremonies map[string]*ceremony
}

// NewKeyCeremonyQuorum builds an empty ceremony registry.
func NewKeyCeremonyQuorum(cfg CeremonyConfig) *KeyCeremonyQuorum {
	return &KeyCeremonyQuorum{
		cfg:        cfg,
		ceremonies: make(map[string]*ceremony),
	}
}

// Config returns the ceremony configuration.
func (k *KeyCeremonyQuorum) Config() CeremonyConfig {
	return k.cfg
}

// SetNow moves the module clock used for window decisions.
func (k *KeyCeremonyQuorum) SetNow(now time.Time) {
	k.mu.Lock()
	k.now = now
	k.mu.Unlock()
}

func (k *KeyCeremonyQuorum) clock() time.Time {
	if k.now.IsZero() {
		return time.Now()
	}
	return k.now
}

func digestShare(share string) string {
	sum := sha256.Sum256([]byte(share))
	return hex.EncodeToString(sum[:])
}

const transcriptHashDomain = "kcq-transcript-v1"

func writeHashField(h hash.Hash, value string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	_, _ = h.Write(size[:])
	_, _ = h.Write([]byte(value))
}

func computeChainDigest(previous string, entry TranscriptEntry) string {
	h := sha256.New()
	fields := []string{
		transcriptHashDomain,
		previous,
		strconv.Itoa(entry.Seq),
		entry.CustodianID,
		entry.Outcome,
		entry.ShareDigest,
		entry.Detail,
		entry.At.UTC().Format(time.RFC3339Nano),
	}
	for _, field := range fields {
		writeHashField(h, field)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func makeReceiptID(ceremonyID, transcriptDigest string, at time.Time) string {
	payload := transcriptHashDomain + "|" + ceremonyID + "|" + transcriptDigest + "|" + at.UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(payload))
	return "seal-" + hex.EncodeToString(sum[:])[:24]
}

func (k *KeyCeremonyQuorum) appendTranscript(c *ceremony, custodianID, outcome, shareDigest, detail string) TranscriptEntry {
	previous := ""
	if len(c.transcript) > 0 {
		previous = c.transcript[len(c.transcript)-1].ChainDigest
	}
	entry := TranscriptEntry{
		Seq:         len(c.transcript) + 1,
		CustodianID: custodianID,
		Outcome:     outcome,
		ShareDigest: shareDigest,
		Detail:      detail,
		At:          k.clock(),
	}
	entry.ChainDigest = computeChainDigest(previous, entry)
	c.transcript = append(c.transcript, entry)
	return entry
}

func (c *ceremony) lockedCount() int {
	locked := 0
	for _, record := range c.custodians {
		if record.locked {
			locked++
		}
	}
	return locked
}

func (c *ceremony) state() CeremonyState {
	return CeremonyState{
		CeremonyID:  c.id,
		Status:      c.status,
		Quorum:      c.quorum,
		Accepted:    len(c.acceptedOrder),
		Rejected:    c.rejected,
		Locked:      c.lockedCount(),
		OpenedAt:    c.openedAt,
		ExpiresAt:   c.expiresAt,
		SealedAt:    c.sealedAt,
		ReceiptID:   receiptID(c),
		AbortReason: c.abortReason,
	}
}

func receiptID(c *ceremony) string {
	if c.receipt == nil {
		return ""
	}
	return c.receipt.ReceiptID
}

func cloneReceipt(receipt *SealReceipt) *SealReceipt {
	if receipt == nil {
		return nil
	}
	clone := *receipt
	clone.Witnesses = append([]string(nil), receipt.Witnesses...)
	return &clone
}

func (k *KeyCeremonyQuorum) expired(c *ceremony) bool {
	return !k.clock().Before(c.expiresAt)
}

// OpenCeremony registers custodians, their share digests and the quorum.
func (k *KeyCeremonyQuorum) OpenCeremony(ceremonyID string, shares []CustodianShare, quorum int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if strings.TrimSpace(ceremonyID) == "" {
		return ErrInvalidCeremony
	}
	if k.ceremonies == nil {
		k.ceremonies = make(map[string]*ceremony)
	}
	if _, exists := k.ceremonies[ceremonyID]; exists {
		return ErrCeremonyExists
	}
	if len(shares) > k.cfg.MaxCustodians {
		return ErrCustodianLimit
	}
	if quorum < 1 || quorum > len(shares) {
		return ErrInvalidQuorum
	}

	records := make(map[string]*custodianRecord, len(shares))
	seenDigests := make(map[string]string, len(shares))
	for _, share := range shares {
		if strings.TrimSpace(share.CustodianID) == "" || strings.TrimSpace(share.Share) == "" {
			return ErrInvalidShare
		}
		if _, exists := records[share.CustodianID]; exists {
			return ErrDuplicateCustodian
		}
		digest := digestShare(share.Share)
		if _, exists := seenDigests[digest]; exists {
			return ErrDuplicateShare
		}
		seenDigests[digest] = share.CustodianID
		records[share.CustodianID] = &custodianRecord{id: share.CustodianID, digest: digest}
	}

	now := k.clock()
	k.ceremonies[ceremonyID] = &ceremony{
		id:         ceremonyID,
		quorum:     quorum,
		status:     CeremonyOpen,
		openedAt:   now,
		expiresAt:  now.Add(k.cfg.ShareTTL),
		custodians: records,
	}
	return nil
}

// SubmitShare consumes one custodian share and appends a transcript entry.
func (k *KeyCeremonyQuorum) SubmitShare(ceremonyID, custodianID, share string) (CeremonyState, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	c, exists := k.ceremonies[ceremonyID]
	if !exists {
		return CeremonyState{}, ErrCeremonyNotFound
	}
	state := c.state()

	switch c.status {
	case CeremonyAborted:
		return state, ErrCeremonyAborted
	case CeremonyExpired:
		return state, ErrCeremonyExpired
	case CeremonySealed:
		return state, ErrAlreadySealed
	case CeremonyUnreachable:
		return state, ErrQuorumUnreachable
	}
	if k.expired(c) {
		return state, ErrCeremonyExpired
	}

	record, exists := c.custodians[custodianID]
	if !exists {
		return state, ErrCustodianUnknown
	}
	if record.locked {
		return state, ErrCustodianLocked
	}
	if record.accepted {
		return state, ErrAlreadyAccepted
	}
	if c.status == CeremonyQuorum {
		return state, ErrQuorumReached
	}

	digest := digestShare(share)
	if digest != record.digest {
		record.attempts++
		c.rejected++

		if record.attempts >= k.cfg.MaxAttempts {
			record.locked = true
			lockedDetail := fmt.Sprintf("locked after %d failed attempts", record.attempts)
			appendLocked := k.appendTranscript(c, custodianID, OutcomeLocked, digest, lockedDetail)
			_ = appendLocked

			if len(c.custodians)-c.lockedCount() < c.quorum {
				c.status = CeremonyUnreachable
				k.appendTranscript(c, custodianID, OutcomeUnreachable, "", "quorum unreachable after custodian lock")
			}
			return c.state(), ErrCustodianLocked
		}

		k.appendTranscript(c, custodianID, OutcomeRejected, digest,
			fmt.Sprintf("attempt %d/%d", record.attempts, k.cfg.MaxAttempts))
		return c.state(), ErrShareMismatch
	}

	record.accepted = true
	c.acceptedOrder = append(c.acceptedOrder, custodianID)
	detail := fmt.Sprintf("accepted %d/%d", len(c.acceptedOrder), c.quorum)
	if len(c.acceptedOrder) >= c.quorum {
		c.status = CeremonyQuorum
		detail = fmt.Sprintf("quorum reached %d/%d", len(c.acceptedOrder), c.quorum)
	}
	k.appendTranscript(c, custodianID, OutcomeAccepted, record.digest, detail)
	return c.state(), nil
}

// Seal commits the ceremony once and returns a stable receipt.
func (k *KeyCeremonyQuorum) Seal(ceremonyID string) (SealReceipt, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	c, exists := k.ceremonies[ceremonyID]
	if !exists {
		return SealReceipt{}, ErrCeremonyNotFound
	}

	switch c.status {
	case CeremonySealed:
		if c.receipt != nil {
			return *cloneReceipt(c.receipt), nil
		}
		return SealReceipt{}, ErrAlreadySealed
	case CeremonyAborted:
		return SealReceipt{}, ErrCeremonyAborted
	case CeremonyExpired:
		return SealReceipt{}, ErrCeremonyExpired
	case CeremonyUnreachable:
		return SealReceipt{}, ErrQuorumUnreachable
	}
	if k.expired(c) {
		return SealReceipt{}, ErrCeremonyExpired
	}
	if c.status != CeremonyQuorum || len(c.acceptedOrder) < c.quorum {
		return SealReceipt{}, ErrNotQuorum
	}

	sealedAt := k.clock()
	k.appendTranscript(c, "", OutcomeSealed, "", "sealed")
	finalDigest := c.transcript[len(c.transcript)-1].ChainDigest
	receipt := &SealReceipt{
		CeremonyID:       c.id,
		ReceiptID:        makeReceiptID(c.id, finalDigest, sealedAt),
		Witnesses:        append([]string(nil), c.acceptedOrder...),
		SealedAt:         sealedAt,
		TranscriptDigest: finalDigest,
	}
	c.status = CeremonySealed
	c.sealedAt = sealedAt
	c.receipt = receipt
	return *cloneReceipt(receipt), nil
}

// Abort closes an open or quorum ceremony and blocks sealing.
func (k *KeyCeremonyQuorum) Abort(ceremonyID, reason string) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	c, exists := k.ceremonies[ceremonyID]
	if !exists {
		return ErrCeremonyNotFound
	}
	if strings.TrimSpace(reason) == "" {
		return ErrInvalidCeremony
	}

	switch c.status {
	case CeremonyAborted:
		return nil
	case CeremonySealed:
		return ErrAlreadySealed
	case CeremonyExpired:
		return ErrCeremonyExpired
	case CeremonyUnreachable:
		return ErrQuorumUnreachable
	}
	if k.expired(c) {
		return ErrCeremonyExpired
	}

	c.status = CeremonyAborted
	c.abortReason = reason
	k.appendTranscript(c, "", OutcomeAborted, "", reason)
	return nil
}

// State returns one ceremony state.
func (k *KeyCeremonyQuorum) State(ceremonyID string) (CeremonyState, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	c, exists := k.ceremonies[ceremonyID]
	if !exists {
		return CeremonyState{}, false
	}
	return c.state(), true
}

// Transcript returns the append-only transcript of one ceremony.
func (k *KeyCeremonyQuorum) Transcript(ceremonyID string) ([]TranscriptEntry, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	c, exists := k.ceremonies[ceremonyID]
	if !exists {
		return nil, false
	}
	entries := make([]TranscriptEntry, len(c.transcript))
	copy(entries, c.transcript)
	return entries, true
}

// Receipt returns the seal receipt of one ceremony.
func (k *KeyCeremonyQuorum) Receipt(ceremonyID string) (SealReceipt, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	c, exists := k.ceremonies[ceremonyID]
	if !exists || c.receipt == nil {
		return SealReceipt{}, false
	}
	return *cloneReceipt(c.receipt), true
}

// CeremonyCount returns the number of ceremonies including terminal ones.
func (k *KeyCeremonyQuorum) CeremonyCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.ceremonies)
}

// SweepExpired marks open and quorum ceremonies past their window.
func (k *KeyCeremonyQuorum) SweepExpired() int {
	k.mu.Lock()
	defer k.mu.Unlock()

	now := k.clock()
	swept := 0
	for _, c := range k.ceremonies {
		if c.status != CeremonyOpen && c.status != CeremonyQuorum {
			continue
		}
		if now.Before(c.expiresAt) {
			continue
		}
		c.status = CeremonyExpired
		k.appendTranscript(c, "", OutcomeExpired, "", "share window expired")
		swept++
	}
	return swept
}

type custodianSnapshot struct {
	ID       string `json:"id"`
	Digest   string `json:"digest"`
	Attempts int    `json:"attempts"`
	Locked   bool   `json:"locked"`
	Accepted bool   `json:"accepted"`
}

type ceremonySnapshot struct {
	ID            string              `json:"id"`
	Status        string              `json:"status"`
	Quorum        int                 `json:"quorum"`
	OpenedAt      time.Time           `json:"opened_at"`
	ExpiresAt     time.Time           `json:"expires_at"`
	SealedAt      time.Time           `json:"sealed_at"`
	ReceiptID     string              `json:"receipt_id"`
	AbortReason   string              `json:"abort_reason"`
	Custodians    []custodianSnapshot `json:"custodians"`
	AcceptedOrder []string            `json:"accepted_order"`
	Rejected      int                 `json:"rejected"`
	Transcript    []TranscriptEntry   `json:"transcript"`
	Receipt       *SealReceipt        `json:"receipt,omitempty"`
}

type snapshotFile struct {
	Version    int                `json:"version"`
	Ceremonies []ceremonySnapshot `json:"ceremonies"`
}

const snapshotVersion = 1

// Snapshot exports ceremonies, transcripts, chain digests and receipts.
func (k *KeyCeremonyQuorum) Snapshot() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	file := snapshotFile{
		Version:    snapshotVersion,
		Ceremonies: make([]ceremonySnapshot, 0, len(k.ceremonies)),
	}
	ids := make([]string, 0, len(k.ceremonies))
	for id := range k.ceremonies {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		c := k.ceremonies[id]
		snap := ceremonySnapshot{
			ID:            c.id,
			Status:        c.status,
			Quorum:        c.quorum,
			OpenedAt:      c.openedAt,
			ExpiresAt:     c.expiresAt,
			SealedAt:      c.sealedAt,
			ReceiptID:     receiptID(c),
			AbortReason:   c.abortReason,
			AcceptedOrder: append([]string(nil), c.acceptedOrder...),
			Rejected:      c.rejected,
			Transcript:    append([]TranscriptEntry(nil), c.transcript...),
			Receipt:       cloneReceipt(c.receipt),
		}

		custodianIDs := make([]string, 0, len(c.custodians))
		for custodianID := range c.custodians {
			custodianIDs = append(custodianIDs, custodianID)
		}
		sort.Strings(custodianIDs)
		snap.Custodians = make([]custodianSnapshot, 0, len(custodianIDs))
		for _, custodianID := range custodianIDs {
			record := c.custodians[custodianID]
			snap.Custodians = append(snap.Custodians, custodianSnapshot{
				ID:       record.id,
				Digest:   record.digest,
				Attempts: record.attempts,
				Locked:   record.locked,
				Accepted: record.accepted,
			})
		}

		file.Ceremonies = append(file.Ceremonies, snap)
	}

	data, err := json.Marshal(file)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces all ceremonies from a snapshot after chain validation.
func (k *KeyCeremonyQuorum) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var file snapshotFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if file.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	built, err := k.buildSnapshot(file)
	if err != nil {
		return ErrBadSnapshot
	}

	k.mu.Lock()
	k.ceremonies = built
	k.mu.Unlock()
	return nil
}

func validStatus(status string) bool {
	switch status {
	case CeremonyOpen, CeremonyQuorum, CeremonySealed, CeremonyAborted, CeremonyExpired, CeremonyUnreachable:
		return true
	default:
		return false
	}
}

func validOutcome(outcome string) bool {
	switch outcome {
	case OutcomeAccepted, OutcomeRejected, OutcomeLocked, OutcomeAborted, OutcomeExpired, OutcomeUnreachable, OutcomeSealed:
		return true
	default:
		return false
	}
}

func (k *KeyCeremonyQuorum) buildSnapshot(file snapshotFile) (map[string]*ceremony, error) {
	built := make(map[string]*ceremony, len(file.Ceremonies))
	for _, snap := range file.Ceremonies {
		if strings.TrimSpace(snap.ID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := built[snap.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if !validStatus(snap.Status) {
			return nil, ErrBadSnapshot
		}
		if snap.Quorum < 1 || snap.Quorum > len(snap.Custodians) {
			return nil, ErrBadSnapshot
		}
		if snap.Rejected < 0 {
			return nil, ErrBadSnapshot
		}

		c := &ceremony{
			id:            snap.ID,
			quorum:        snap.Quorum,
			status:        snap.Status,
			openedAt:      snap.OpenedAt,
			expiresAt:     snap.ExpiresAt,
			sealedAt:      snap.SealedAt,
			abortReason:   snap.AbortReason,
			custodians:    make(map[string]*custodianRecord, len(snap.Custodians)),
			acceptedOrder: append([]string(nil), snap.AcceptedOrder...),
			rejected:      snap.Rejected,
			transcript:    append([]TranscriptEntry(nil), snap.Transcript...),
			receipt:       cloneReceipt(snap.Receipt),
		}

		digests := make(map[string]string, len(snap.Custodians))
		for _, recordSnap := range snap.Custodians {
			if strings.TrimSpace(recordSnap.ID) == "" || recordSnap.Digest == "" || recordSnap.Attempts < 0 {
				return nil, ErrBadSnapshot
			}
			if _, exists := c.custodians[recordSnap.ID]; exists {
				return nil, ErrBadSnapshot
			}
			if _, exists := digests[recordSnap.Digest]; exists {
				return nil, ErrBadSnapshot
			}
			if recordSnap.Locked && recordSnap.Accepted {
				return nil, ErrBadSnapshot
			}
			digests[recordSnap.Digest] = recordSnap.ID
			c.custodians[recordSnap.ID] = &custodianRecord{
				id:       recordSnap.ID,
				digest:   recordSnap.Digest,
				attempts: recordSnap.Attempts,
				locked:   recordSnap.Locked,
				accepted: recordSnap.Accepted,
			}
		}

		acceptedOrderSeen := make(map[string]bool, len(c.acceptedOrder))
		for _, custodianID := range c.acceptedOrder {
			record, exists := c.custodians[custodianID]
			if !exists || !record.accepted || acceptedOrderSeen[custodianID] {
				return nil, ErrBadSnapshot
			}
			acceptedOrderSeen[custodianID] = true
		}
		acceptedRecords := 0
		for _, record := range c.custodians {
			if record.accepted {
				acceptedRecords++
			}
		}
		if acceptedRecords != len(c.acceptedOrder) {
			return nil, ErrBadSnapshot
		}

		previous := ""
		acceptedEntries := make([]string, 0, len(c.acceptedOrder))
		rejectedEntries := 0
		lockedSeen := make(map[string]bool)
		attemptEntries := make(map[string]int)
		lastOutcome := ""
		for index := range c.transcript {
			entry := &c.transcript[index]
			if entry.Seq != index+1 || !validOutcome(entry.Outcome) {
				return nil, ErrBadSnapshot
			}
			computed := computeChainDigest(previous, *entry)
			if entry.ChainDigest != computed {
				return nil, ErrBadSnapshot
			}
			entry.ChainDigest = computed
			previous = computed
			lastOutcome = entry.Outcome

			switch entry.Outcome {
			case OutcomeAccepted:
				record, exists := c.custodians[entry.CustodianID]
				if !exists || !record.accepted || entry.ShareDigest != record.digest {
					return nil, ErrBadSnapshot
				}
				acceptedEntries = append(acceptedEntries, entry.CustodianID)
			case OutcomeRejected:
				if _, exists := c.custodians[entry.CustodianID]; !exists {
					return nil, ErrBadSnapshot
				}
				rejectedEntries++
				attemptEntries[entry.CustodianID]++
			case OutcomeLocked:
				record, exists := c.custodians[entry.CustodianID]
				if !exists || !record.locked || lockedSeen[entry.CustodianID] {
					return nil, ErrBadSnapshot
				}
				lockedSeen[entry.CustodianID] = true
				rejectedEntries++
				attemptEntries[entry.CustodianID]++
			case OutcomeUnreachable:
				if entry.CustodianID != "" {
					if _, exists := c.custodians[entry.CustodianID]; !exists {
						return nil, ErrBadSnapshot
					}
				}
			case OutcomeAborted:
				if entry.Detail != c.abortReason {
					return nil, ErrBadSnapshot
				}
			}
		}

		if len(acceptedEntries) != len(c.acceptedOrder) {
			return nil, ErrBadSnapshot
		}
		for index, custodianID := range acceptedEntries {
			if custodianID != c.acceptedOrder[index] {
				return nil, ErrBadSnapshot
			}
		}
		if rejectedEntries != c.rejected {
			return nil, ErrBadSnapshot
		}
		for _, record := range c.custodians {
			if record.attempts != attemptEntries[record.id] {
				return nil, ErrBadSnapshot
			}
			if record.locked && !lockedSeen[record.id] {
				return nil, ErrBadSnapshot
			}
		}

		switch c.status {
		case CeremonyOpen:
			if c.receipt != nil || !c.sealedAt.IsZero() || c.abortReason != "" {
				return nil, ErrBadSnapshot
			}
			if len(c.acceptedOrder) >= c.quorum {
				return nil, ErrBadSnapshot
			}
		case CeremonyQuorum:
			if c.receipt != nil || !c.sealedAt.IsZero() || c.abortReason != "" {
				return nil, ErrBadSnapshot
			}
			if len(c.acceptedOrder) < c.quorum {
				return nil, ErrBadSnapshot
			}
		case CeremonyUnreachable:
			if c.receipt != nil || !c.sealedAt.IsZero() || c.abortReason != "" {
				return nil, ErrBadSnapshot
			}
			if len(c.custodians)-c.lockedCount() >= c.quorum {
				return nil, ErrBadSnapshot
			}
			if lastOutcome != OutcomeUnreachable {
				return nil, ErrBadSnapshot
			}
		case CeremonyExpired:
			if c.receipt != nil || !c.sealedAt.IsZero() || c.abortReason != "" {
				return nil, ErrBadSnapshot
			}
			if lastOutcome != OutcomeExpired {
				return nil, ErrBadSnapshot
			}
		case CeremonyAborted:
			if c.receipt != nil || !c.sealedAt.IsZero() || strings.TrimSpace(c.abortReason) == "" {
				return nil, ErrBadSnapshot
			}
			if lastOutcome != OutcomeAborted {
				return nil, ErrBadSnapshot
			}
		case CeremonySealed:
			if c.abortReason != "" || c.receipt == nil {
				return nil, ErrBadSnapshot
			}
			if c.receipt.CeremonyID != c.id || c.receipt.ReceiptID != snap.ReceiptID || c.receipt.ReceiptID == "" {
				return nil, ErrBadSnapshot
			}
			if !c.receipt.SealedAt.IsZero() && !c.sealedAt.Equal(c.receipt.SealedAt) {
				return nil, ErrBadSnapshot
			}
			if c.sealedAt.IsZero() != c.receipt.SealedAt.IsZero() {
				return nil, ErrBadSnapshot
			}
			if len(c.receipt.Witnesses) != len(c.acceptedOrder) {
				return nil, ErrBadSnapshot
			}
			for index, witness := range c.receipt.Witnesses {
				if witness != c.acceptedOrder[index] {
					return nil, ErrBadSnapshot
				}
			}
			if len(c.acceptedOrder) < c.quorum {
				return nil, ErrBadSnapshot
			}
			if c.receipt.TranscriptDigest != previous {
				return nil, ErrBadSnapshot
			}
			if lastOutcome != OutcomeSealed {
				return nil, ErrBadSnapshot
			}
		}

		built[c.id] = c
	}
	return built, nil
}
