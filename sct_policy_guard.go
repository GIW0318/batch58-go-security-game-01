package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the certificate timestamp guard.
var (
	ErrInvalidConfig    = errors.New("invalid sct policy config")
	ErrInvalidLog       = errors.New("invalid certificate log")
	ErrInvalidCert      = errors.New("invalid certificate id")
	ErrInvalidSignature = errors.New("invalid sct signature")
	ErrInvalidTimestamp = errors.New("invalid sct timestamp")
	ErrInvalidTick      = errors.New("invalid revocation tick")
	ErrInvalidRequest   = errors.New("invalid evaluation request")
	ErrLogExists        = errors.New("certificate log already registered")
	ErrLogNotFound      = errors.New("certificate log not found")
	ErrLogRevoked       = errors.New("certificate log already revoked")
	ErrLogLimit         = errors.New("certificate log limit reached")
	ErrUnknownLog       = errors.New("unknown certificate log")
	ErrDuplicateSct     = errors.New("duplicate sct for log")
	ErrSctLimit         = errors.New("sct limit reached for certificate")
	ErrCertNotFound     = errors.New("certificate has no timestamps")
	ErrBadSnapshot      = errors.New("malformed sct snapshot")
)

// Verdict reasons.
const (
	ReasonFutureTimestamp       = "future_timestamp"
	ReasonAfterExpiry           = "after_expiry"
	ReasonRevokedLog            = "revoked_log"
	ReasonInsufficientScts      = "insufficient_scts"
	ReasonInsufficientOperators = "insufficient_operators"
)

const (
	sctSignatureValid = "valid"
	snapshotFormat    = "gsb-batch58-sct-policy-guard"
	snapshotVersion   = 1
)

// SctConfig carries the policy thresholds and the registry limits.
type SctConfig struct {
	MinScts        int
	MinOperators   int
	MaxLogs        int
	MaxSctsPerCert int
}

// CertificateLog is one trusted log identity.
type CertificateLog struct {
	LogID         string
	Operator      string
	RevokedAtTick int64
}

// SignedCertificateTimestamp is one timestamp submitted for a certificate.
type SignedCertificateTimestamp struct {
	LogID     string
	Timestamp int64
	Signature string
}

// SctVerdict is the policy conclusion for one certificate.
type SctVerdict struct {
	CertificateID string
	Valid         bool
	ValidSctCount int
	OperatorCount int
	Reasons       []string
}

// SctPolicyGuard owns the log registry and the submitted timestamps.
type SctPolicyGuard struct {
	mu           sync.RWMutex
	cfg          SctConfig
	logs         map[string]CertificateLog
	certificates map[string]map[string]SignedCertificateTimestamp
}

type snapshotData struct {
	Format       string                `json:"format"`
	Version      int                   `json:"version"`
	Logs         []CertificateLog      `json:"logs"`
	Certificates []snapshotCertificate `json:"certificates"`
}

type snapshotCertificate struct {
	CertificateID string                       `json:"certificate_id"`
	SCTs          []SignedCertificateTimestamp `json:"scts"`
}

// NewSctPolicyGuard builds an empty guard.
func NewSctPolicyGuard(cfg SctConfig) *SctPolicyGuard {
	return &SctPolicyGuard{
		cfg:          cfg,
		logs:         make(map[string]CertificateLog),
		certificates: make(map[string]map[string]SignedCertificateTimestamp),
	}
}

// Config returns the policy configuration.
func (g *SctPolicyGuard) Config() SctConfig {
	return g.cfg
}

func validConfig(cfg SctConfig) bool {
	return cfg.MinScts > 0 &&
		cfg.MinOperators > 0 &&
		cfg.MaxLogs > 0 &&
		cfg.MaxSctsPerCert > 0 &&
		cfg.MinOperators <= cfg.MinScts &&
		cfg.MaxSctsPerCert >= cfg.MinScts &&
		cfg.MaxLogs >= cfg.MinScts
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

// RegisterLog adds one trusted log identity.
func (g *SctPolicyGuard) RegisterLog(logID, operator string) (CertificateLog, error) {
	if !validConfig(g.cfg) {
		return CertificateLog{}, ErrInvalidConfig
	}
	if !nonBlank(logID) || !nonBlank(operator) {
		return CertificateLog{}, ErrInvalidLog
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.logs[logID]; exists {
		return CertificateLog{}, ErrLogExists
	}
	if len(g.logs) >= g.cfg.MaxLogs {
		return CertificateLog{}, ErrLogLimit
	}

	record := CertificateLog{LogID: logID, Operator: operator}
	g.logs[logID] = record
	return record, nil
}

// RevokeLog marks one log as untrusted from the given tick.
func (g *SctPolicyGuard) RevokeLog(logID string, tick int64) (CertificateLog, error) {
	if !validConfig(g.cfg) {
		return CertificateLog{}, ErrInvalidConfig
	}
	if tick <= 0 {
		return CertificateLog{}, ErrInvalidTick
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.logs[logID]
	if !exists {
		return CertificateLog{}, ErrLogNotFound
	}
	if record.RevokedAtTick != 0 {
		return CertificateLog{}, ErrLogRevoked
	}

	record.RevokedAtTick = tick
	g.logs[logID] = record
	return record, nil
}

// LogOf returns one registered log.
func (g *SctPolicyGuard) LogOf(logID string) (CertificateLog, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	record, exists := g.logs[logID]
	return record, exists
}

// Submit attaches one signed timestamp to a certificate.
func (g *SctPolicyGuard) Submit(certID string, sct SignedCertificateTimestamp) error {
	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if !nonBlank(certID) {
		return ErrInvalidCert
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.logs[sct.LogID]; !exists {
		return ErrUnknownLog
	}
	if sct.Signature != sctSignatureValid {
		return ErrInvalidSignature
	}
	if sct.Timestamp < 0 {
		return ErrInvalidTimestamp
	}

	timestamps, exists := g.certificates[certID]
	if !exists {
		timestamps = make(map[string]SignedCertificateTimestamp)
		g.certificates[certID] = timestamps
	}

	if _, duplicate := timestamps[sct.LogID]; duplicate {
		return ErrDuplicateSct
	}
	if len(timestamps) >= g.cfg.MaxSctsPerCert {
		return ErrSctLimit
	}

	timestamps[sct.LogID] = sct
	return nil
}

// Count returns how many timestamps are stored for one certificate.
func (g *SctPolicyGuard) Count(certID string) int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	return len(g.certificates[certID])
}

// Evaluate applies the policy to one certificate at a logical moment.
func (g *SctPolicyGuard) Evaluate(certID string, nowTick, certNotAfterTick int64) (SctVerdict, error) {
	if !validConfig(g.cfg) {
		return SctVerdict{}, ErrInvalidConfig
	}
	if !nonBlank(certID) {
		return SctVerdict{}, ErrInvalidCert
	}
	if nowTick < 0 || certNotAfterTick < 0 {
		return SctVerdict{}, ErrInvalidRequest
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	timestamps, exists := g.certificates[certID]
	if !exists || len(timestamps) == 0 {
		return SctVerdict{}, ErrCertNotFound
	}

	violationReasons := make(map[string]struct{})
	validLogIDs := make(map[string]struct{})
	operators := make(map[string]struct{})

	for logID, sct := range timestamps {
		excluded := false

		if sct.Timestamp > nowTick {
			violationReasons[ReasonFutureTimestamp] = struct{}{}
			excluded = true
		}
		if sct.Timestamp > certNotAfterTick {
			violationReasons[ReasonAfterExpiry] = struct{}{}
			excluded = true
		}

		logRecord, logExists := g.logs[logID]
		logTrusted := false
		if !logExists {
			violationReasons[ReasonRevokedLog] = struct{}{}
			excluded = true
		} else if logRecord.RevokedAtTick == 0 || sct.Timestamp < logRecord.RevokedAtTick {
			logTrusted = true
		} else {
			violationReasons[ReasonRevokedLog] = struct{}{}
			excluded = true
		}

		if logTrusted && !excluded {
			validLogIDs[logID] = struct{}{}
			operators[logRecord.Operator] = struct{}{}
		}
	}

	validSctCount := len(validLogIDs)
	operatorCount := len(operators)
	passed := validSctCount >= g.cfg.MinScts && operatorCount >= g.cfg.MinOperators

	verdict := SctVerdict{
		CertificateID: certID,
		Valid:         passed,
		ValidSctCount: validSctCount,
		OperatorCount: operatorCount,
		Reasons:       []string{},
	}
	if passed {
		return verdict, nil
	}

	if validSctCount < g.cfg.MinScts {
		violationReasons[ReasonInsufficientScts] = struct{}{}
	}
	if operatorCount < g.cfg.MinOperators {
		violationReasons[ReasonInsufficientOperators] = struct{}{}
	}

	reasons := make([]string, 0, len(violationReasons))
	for reason := range violationReasons {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons)
	verdict.Reasons = reasons

	return verdict, nil
}

// LogCount returns the number of registered logs.
func (g *SctPolicyGuard) LogCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	return len(g.logs)
}

// RevokedLogCount returns how many logs are revoked.
func (g *SctPolicyGuard) RevokedLogCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	count := 0
	for _, record := range g.logs {
		if record.RevokedAtTick != 0 {
			count++
		}
	}
	return count
}

// CertCount returns how many certificates have timestamps.
func (g *SctPolicyGuard) CertCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	return len(g.certificates)
}

// Snapshot exports the log registry and all submitted timestamps.
func (g *SctPolicyGuard) Snapshot() ([]byte, error) {
	if !validConfig(g.cfg) {
		return nil, ErrInvalidConfig
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	snapshot := snapshotData{
		Format:       snapshotFormat,
		Version:      snapshotVersion,
		Logs:         make([]CertificateLog, 0, len(g.logs)),
		Certificates: make([]snapshotCertificate, 0, len(g.certificates)),
	}

	for _, record := range g.logs {
		snapshot.Logs = append(snapshot.Logs, record)
	}
	sort.Slice(snapshot.Logs, func(i, j int) bool {
		return snapshot.Logs[i].LogID < snapshot.Logs[j].LogID
	})

	for certID, timestamps := range g.certificates {
		entry := snapshotCertificate{
			CertificateID: certID,
			SCTs:          make([]SignedCertificateTimestamp, 0, len(timestamps)),
		}
		for _, sct := range timestamps {
			entry.SCTs = append(entry.SCTs, sct)
		}
		sort.Slice(entry.SCTs, func(i, j int) bool {
			return entry.SCTs[i].LogID < entry.SCTs[j].LogID
		})
		snapshot.Certificates = append(snapshot.Certificates, entry)
	}
	sort.Slice(snapshot.Certificates, func(i, j int) bool {
		return snapshot.Certificates[i].CertificateID < snapshot.Certificates[j].CertificateID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the log registry and certificate timestamps from a snapshot.
func (g *SctPolicyGuard) Restore(data []byte) error {
	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot snapshotData
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}

	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	logs, err := restoreLogs(snapshot.Logs, g.cfg.MaxLogs)
	if err != nil {
		return ErrBadSnapshot
	}
	certificates, err := restoreCertificates(snapshot.Certificates, logs, g.cfg.MaxSctsPerCert)
	if err != nil {
		return ErrBadSnapshot
	}

	g.logs = logs
	g.certificates = certificates
	return nil
}

func restoreLogs(records []CertificateLog, maxLogs int) (map[string]CertificateLog, error) {
	if len(records) > maxLogs {
		return nil, ErrBadSnapshot
	}

	logs := make(map[string]CertificateLog, len(records))
	for _, record := range records {
		if !nonBlank(record.LogID) || !nonBlank(record.Operator) || record.RevokedAtTick < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := logs[record.LogID]; exists {
			return nil, ErrBadSnapshot
		}
		logs[record.LogID] = record
	}
	return logs, nil
}

func restoreCertificates(entries []snapshotCertificate, logs map[string]CertificateLog, maxSctsPerCert int) (map[string]map[string]SignedCertificateTimestamp, error) {
	certificates := make(map[string]map[string]SignedCertificateTimestamp, len(entries))

	for _, entry := range entries {
		if !nonBlank(entry.CertificateID) || len(entry.SCTs) == 0 || len(entry.SCTs) > maxSctsPerCert {
			return nil, ErrBadSnapshot
		}
		if _, exists := certificates[entry.CertificateID]; exists {
			return nil, ErrBadSnapshot
		}

		timestamps := make(map[string]SignedCertificateTimestamp, len(entry.SCTs))
		for _, sct := range entry.SCTs {
			if !nonBlank(sct.LogID) || sct.Signature != sctSignatureValid || sct.Timestamp < 0 {
				return nil, ErrBadSnapshot
			}
			if _, exists := logs[sct.LogID]; !exists {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := timestamps[sct.LogID]; duplicate {
				return nil, ErrBadSnapshot
			}
			timestamps[sct.LogID] = sct
		}
		certificates[entry.CertificateID] = timestamps
	}

	return certificates, nil
}
