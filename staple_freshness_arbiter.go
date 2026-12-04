package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the staple arbiter.
var (
	ErrInvalidConfig = errors.New("invalid arbiter config")
	ErrInvalidStaple = errors.New("invalid staple")
	ErrInvalidChain  = errors.New("invalid certificate chain")
	ErrStapleLimit   = errors.New("staple limit reached for certificate")
	ErrChainTooLong  = errors.New("certificate chain too long")
	ErrTickOrder     = errors.New("tick order violation")
	ErrBadSnapshot   = errors.New("malformed staple snapshot")
)

// Staple status values.
const (
	StapleGood    = "good"
	StapleRevoked = "revoked"
	StapleUnknown = "unknown"
)

// Staple verdict reasons.
const (
	ReasonOK            = "ok"
	ReasonStapleMissing = "staple-missing"
	ReasonRevoked       = "revoked"
	ReasonUnknown       = "unknown"
)

// Config carries the hard limits and clock policy.
type Config struct {
	MaxStaplesPerCert int
	MaxChainLength    int
	ClockSkewTicks    uint64
	RequireStaple     bool
}

// Staple is one submitted certificate status statement.
type Staple struct {
	CertFingerprint     string
	Serial              string
	Status              string
	ThisUpdate          uint64
	NextUpdate          uint64
	ResponderID         string
	ResponderAuthorized bool
}

// StapleView is the stored form of a staple.
type StapleView struct {
	CertFingerprint     string
	Serial              string
	Status              string
	ThisUpdate          uint64
	NextUpdate          uint64
	ResponderID         string
	ResponderAuthorized bool
}

// ChainCert is one certificate to evaluate.
type ChainCert struct {
	Fingerprint string
	Serial      string
	MustStaple  bool
}

// ChainRequest is one certificate chain presented by a peer.
type ChainRequest struct {
	Leaf                   ChainCert
	Intermediates          []ChainCert
	TrustAnchorFingerprint string
}

// ChainVerdict is the policy verdict of one chain.
type ChainVerdict struct {
	Allowed bool
	Reason  string
	Used    []StapleView
}

// ArbiterStats summarizes the staple table.
type ArbiterStats struct {
	Staples int
	Certs   int
	Tick    uint64
}

// StapleFreshnessArbiter evaluates certificate staples per chain.
type StapleFreshnessArbiter struct {
	mu      sync.Mutex
	cfg     Config
	tick    uint64
	staples map[certInstanceKey]map[string]StapleView
}

type certInstanceKey struct {
	fingerprint string
	serial      string
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version int          `json:"version"`
	Config  Config       `json:"config"`
	Tick    uint64       `json:"tick"`
	Staples []StapleView `json:"staples"`
}

type snapshotEnvelope struct {
	Version  int          `json:"version"`
	Config   Config       `json:"config"`
	Tick     uint64       `json:"tick"`
	Staples  []StapleView `json:"staples"`
	Checksum string       `json:"checksum"`
}

// NewStapleFreshnessArbiter creates an empty arbiter.
func NewStapleFreshnessArbiter(cfg Config) *StapleFreshnessArbiter {
	return &StapleFreshnessArbiter{
		cfg:     cfg,
		staples: make(map[certInstanceKey]map[string]StapleView),
	}
}

// Config returns the configured limits.
func (a *StapleFreshnessArbiter) Config() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetTick advances the logical tick.
func (a *StapleFreshnessArbiter) SetTick(tick uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validConfig(a.cfg) {
		return ErrInvalidConfig
	}
	if tick < a.tick {
		return ErrTickOrder
	}
	a.tick = tick
	return nil
}

// CurrentTick returns the logical tick.
func (a *StapleFreshnessArbiter) CurrentTick() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

// SubmitStaple stores or replaces one staple.
func (a *StapleFreshnessArbiter) SubmitStaple(st Staple) (StapleView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validConfig(a.cfg) {
		return StapleView{}, ErrInvalidConfig
	}
	if !validStaple(st) {
		return StapleView{}, ErrInvalidStaple
	}
	if a.staples == nil {
		a.staples = make(map[certInstanceKey]map[string]StapleView)
	}

	key := certInstanceKey{fingerprint: st.CertFingerprint, serial: st.Serial}
	respStaples := a.staples[key]
	if _, exists := respStaples[st.ResponderID]; !exists && len(respStaples) >= a.cfg.MaxStaplesPerCert {
		return StapleView{}, ErrStapleLimit
	}
	if respStaples == nil {
		respStaples = make(map[string]StapleView)
		a.staples[key] = respStaples
	}

	view := stapleView(st)
	respStaples[st.ResponderID] = view
	return view, nil
}

// EvaluateChain evaluates one certificate chain against stored staples.
func (a *StapleFreshnessArbiter) EvaluateChain(req ChainRequest) (ChainVerdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validConfig(a.cfg) {
		return ChainVerdict{}, ErrInvalidConfig
	}
	if !validChain(req) {
		return ChainVerdict{}, ErrInvalidChain
	}
	if len(req.Intermediates)+1 > a.cfg.MaxChainLength {
		return ChainVerdict{}, ErrChainTooLong
	}

	used := make([]StapleView, 0)
	for i := 0; i <= len(req.Intermediates); i++ {
		cert := req.Leaf
		if i > 0 {
			cert = req.Intermediates[i-1]
		}

		selected, ok := a.selectStaple(cert, a.tick)
		if !ok {
			if cert.MustStaple || a.cfg.RequireStaple {
				return ChainVerdict{Allowed: false, Reason: ReasonStapleMissing, Used: used}, nil
			}
			continue
		}

		used = append(used, selected)
		switch selected.Status {
		case StapleRevoked:
			return ChainVerdict{Allowed: false, Reason: ReasonRevoked, Used: used}, nil
		case StapleUnknown:
			return ChainVerdict{Allowed: false, Reason: ReasonUnknown, Used: used}, nil
		case StapleGood:
			continue
		}
	}

	return ChainVerdict{Allowed: true, Reason: ReasonOK, Used: used}, nil
}

// Staples returns the stored staples of one certificate instance.
func (a *StapleFreshnessArbiter) Staples(certFingerprint, serial string) ([]StapleView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	respStaples, ok := a.staples[certInstanceKey{fingerprint: certFingerprint, serial: serial}]
	if !ok {
		return nil, false
	}

	views := make([]StapleView, 0, len(respStaples))
	for _, view := range respStaples {
		views = append(views, view)
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].ResponderID < views[j].ResponderID
	})
	return views, true
}

// PurgeExpired removes staples whose freshness window has ended.
func (a *StapleFreshnessArbiter) PurgeExpired() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := 0
	for key, respStaples := range a.staples {
		for responderID, view := range respStaples {
			if view.NextUpdate <= a.tick {
				delete(respStaples, responderID)
				removed++
			}
		}
		if len(respStaples) == 0 {
			delete(a.staples, key)
		}
	}
	return removed
}

// Stats returns staple counters.
func (a *StapleFreshnessArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := ArbiterStats{Certs: len(a.staples), Tick: a.tick}
	for _, respStaples := range a.staples {
		stats.Staples += len(respStaples)
	}
	return stats
}

// Snapshot serializes the whole staple table.
func (a *StapleFreshnessArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validConfig(a.cfg) {
		return nil, ErrInvalidConfig
	}

	payload := snapshotPayload{
		Version: snapshotVersion,
		Config:  a.cfg,
		Tick:    a.tick,
		Staples: a.snapshotStaplesLocked(),
	}
	checksum, err := checksumPayload(payload)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		Version:  payload.Version,
		Config:   payload.Config,
		Tick:     payload.Tick,
		Staples:  payload.Staples,
		Checksum: checksum,
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

// Restore replaces the whole staple table from a snapshot.
func (a *StapleFreshnessArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || envelope.Checksum == "" {
		return ErrBadSnapshot
	}
	payload := snapshotPayload{
		Version: envelope.Version,
		Config:  envelope.Config,
		Tick:    envelope.Tick,
		Staples: envelope.Staples,
	}
	checksum, err := checksumPayload(payload)
	if err != nil || checksum != envelope.Checksum {
		return ErrBadSnapshot
	}
	if !validConfig(envelope.Config) {
		return ErrBadSnapshot
	}

	restored, err := buildStapleTable(envelope.Staples, envelope.Config)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if envelope.Tick < a.tick {
		return ErrTickOrder
	}
	a.cfg = envelope.Config
	a.tick = envelope.Tick
	a.staples = restored
	return nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxStaplesPerCert > 0 && cfg.MaxChainLength > 0
}

func validStaple(st Staple) bool {
	return nonBlank(st.CertFingerprint) &&
		nonBlank(st.Serial) &&
		nonBlank(st.ResponderID) &&
		validStatus(st.Status) &&
		st.NextUpdate > st.ThisUpdate
}

func validView(view StapleView) bool {
	return nonBlank(view.CertFingerprint) &&
		nonBlank(view.Serial) &&
		nonBlank(view.ResponderID) &&
		validStatus(view.Status) &&
		view.NextUpdate > view.ThisUpdate
}

func validStatus(status string) bool {
	switch status {
	case StapleGood, StapleRevoked, StapleUnknown:
		return true
	default:
		return false
	}
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func stapleView(st Staple) StapleView {
	return StapleView{
		CertFingerprint:     st.CertFingerprint,
		Serial:              st.Serial,
		Status:              st.Status,
		ThisUpdate:          st.ThisUpdate,
		NextUpdate:          st.NextUpdate,
		ResponderID:         st.ResponderID,
		ResponderAuthorized: st.ResponderAuthorized,
	}
}

func validChain(req ChainRequest) bool {
	if !nonBlank(req.Leaf.Fingerprint) || !nonBlank(req.TrustAnchorFingerprint) {
		return false
	}
	for _, cert := range req.Intermediates {
		if !nonBlank(cert.Fingerprint) {
			return false
		}
	}
	return true
}

func withinClockSkew(thisUpdate, tick, skew uint64) bool {
	if thisUpdate <= tick {
		return true
	}
	return thisUpdate-tick <= skew
}

func (a *StapleFreshnessArbiter) selectStaple(cert ChainCert, tick uint64) (StapleView, bool) {
	respStaples := a.staples[certInstanceKey{fingerprint: cert.Fingerprint, serial: cert.Serial}]
	var selected StapleView
	found := false
	for _, view := range respStaples {
		if !view.ResponderAuthorized ||
			!withinClockSkew(view.ThisUpdate, tick, a.cfg.ClockSkewTicks) ||
			view.NextUpdate <= tick {
			continue
		}
		if !found ||
			view.ThisUpdate > selected.ThisUpdate ||
			(view.ThisUpdate == selected.ThisUpdate && view.ResponderID < selected.ResponderID) {
			selected = view
			found = true
		}
	}
	return selected, found
}

func (a *StapleFreshnessArbiter) snapshotStaplesLocked() []StapleView {
	views := make([]StapleView, 0)
	for _, respStaples := range a.staples {
		for _, view := range respStaples {
			views = append(views, view)
		}
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].CertFingerprint != views[j].CertFingerprint {
			return views[i].CertFingerprint < views[j].CertFingerprint
		}
		if views[i].Serial != views[j].Serial {
			return views[i].Serial < views[j].Serial
		}
		return views[i].ResponderID < views[j].ResponderID
	})
	return views
}

func checksumPayload(payload snapshotPayload) (string, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func buildStapleTable(views []StapleView, cfg Config) (map[certInstanceKey]map[string]StapleView, error) {
	table := make(map[certInstanceKey]map[string]StapleView)
	for _, view := range views {
		if !validView(view) {
			return nil, ErrBadSnapshot
		}
		key := certInstanceKey{fingerprint: view.CertFingerprint, serial: view.Serial}
		respStaples := table[key]
		if respStaples == nil {
			respStaples = make(map[string]StapleView)
			table[key] = respStaples
		}
		if _, duplicate := respStaples[view.ResponderID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if len(respStaples) >= cfg.MaxStaplesPerCert {
			return nil, ErrStapleLimit
		}
		respStaples[view.ResponderID] = view
	}
	return table, nil
}
