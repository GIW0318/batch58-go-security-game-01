package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Sentinel errors reported by the skill charge ledger.
var (
	ErrInvalidSkill    = errors.New("invalid skill spec")
	ErrInvalidAction   = errors.New("invalid action id")
	ErrInvalidConfig   = errors.New("invalid charge config")
	ErrSkillExists     = errors.New("skill already registered")
	ErrSkillNotFound   = errors.New("skill not found")
	ErrNoCharges       = errors.New("no skill charge available")
	ErrSkillLocked     = errors.New("skill locked")
	ErrGlobalCooldown  = errors.New("global cooldown active")
	ErrFrameRegression = errors.New("frame regression")
	ErrBadSnapshot     = errors.New("malformed skill charge snapshot")
)

// ChargeConfig carries the per-skill cap, recharge floor and global cooldown.
type ChargeConfig struct {
	MaxChargesPerSkill   int
	MinRechargeFrames    int64
	GlobalCooldownFrames int64
}

// SkillSpec is one registered skill definition.
type SkillSpec struct {
	SkillID        string
	MaxCharges     int
	RechargeFrames int64
}

// SkillState is the queryable charge state of one skill.
type SkillState struct {
	SkillID         string
	MaxCharges      int
	Charges         int
	RechargeFrames  int64
	NextChargeFrame int64
	LockedUntil     int64
}

// ConsumeResult is the receipt of one charge consumption.
type ConsumeResult struct {
	SkillID         string
	ActionID        string
	Frame           int64
	ChargesLeft     int
	NextChargeFrame int64
	Replay          bool
}

// ChargeGain reports charges restored for one skill by a frame advance.
type ChargeGain struct {
	SkillID string
	Gained  int
}

// AdvanceReport summarizes one frame advance.
type AdvanceReport struct {
	FromFrame int64
	ToFrame   int64
	Gains     []ChargeGain
}

type skillRecord struct {
	skillID         string
	maxCharges      int
	charges         int
	rechargeFrames  int64
	nextChargeFrame int64
	lockedUntil     int64
}

type snapshotConfig struct {
	MaxChargesPerSkill   int   `json:"maxChargesPerSkill"`
	MinRechargeFrames    int64 `json:"minRechargeFrames"`
	GlobalCooldownFrames int64 `json:"globalCooldownFrames"`
}

type snapshotSkill struct {
	SkillID         string `json:"skillID"`
	MaxCharges      int    `json:"maxCharges"`
	Charges         int    `json:"charges"`
	RechargeFrames  int64  `json:"rechargeFrames"`
	NextChargeFrame int64  `json:"nextChargeFrame"`
	LockedUntil     int64  `json:"lockedUntil"`
}

type snapshotReceipt struct {
	SkillID         string `json:"skillID"`
	ActionID        string `json:"actionID"`
	Frame           int64  `json:"frame"`
	ChargesLeft     int    `json:"chargesLeft"`
	NextChargeFrame int64  `json:"nextChargeFrame"`
	Replay          bool   `json:"replay"`
}

type ledgerSnapshot struct {
	Magic               string            `json:"magic"`
	Version             int               `json:"version"`
	Frame               int64             `json:"frame"`
	GlobalCooldownUntil int64             `json:"globalCooldownUntil"`
	Config              snapshotConfig    `json:"config"`
	Skills              []snapshotSkill   `json:"skills"`
	Receipts            []snapshotReceipt `json:"receipts"`
	Checksum            string            `json:"checksum"`
}

const (
	snapshotMagic   = "skill-charge-ledger/v1"
	snapshotVersion = 1
)

// SkillChargeLedger owns charge states and the deterministic frame clock.
type SkillChargeLedger struct {
	cfg         ChargeConfig
	mu          sync.Mutex
	frame       int64
	globalUntil int64
	skills      map[string]*skillRecord
	receipts    map[string]ConsumeResult
}

// NewSkillChargeLedger builds an empty ledger with the given limits.
func NewSkillChargeLedger(cfg ChargeConfig) *SkillChargeLedger {
	return &SkillChargeLedger{
		cfg:      cfg,
		skills:   make(map[string]*skillRecord),
		receipts: make(map[string]ConsumeResult),
	}
}

// Config returns the limits the ledger was built with.
func (l *SkillChargeLedger) Config() ChargeConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Frame returns the current frame.
func (l *SkillChargeLedger) Frame() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frame
}

// AdvanceTo moves the frame forward and restores due charges.
func (l *SkillChargeLedger) AdvanceTo(frame int64) (AdvanceReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if frame < l.frame {
		return AdvanceReport{}, ErrFrameRegression
	}
	report := AdvanceReport{FromFrame: l.frame, ToFrame: frame}
	if frame == l.frame {
		return report, nil
	}

	skillIDs := make([]string, 0, len(l.skills))
	for skillID := range l.skills {
		skillIDs = append(skillIDs, skillID)
	}
	sort.Strings(skillIDs)

	for _, skillID := range skillIDs {
		skill := l.skills[skillID]
		gained := skill.restoreThrough(frame)
		if gained > 0 {
			report.Gains = append(report.Gains, ChargeGain{SkillID: skillID, Gained: gained})
		}
	}
	l.frame = frame
	return report, nil
}

// RegisterSkill adds one skill at full charges.
func (l *SkillChargeLedger) RegisterSkill(spec SkillSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validConfig(l.cfg) {
		return ErrInvalidConfig
	}
	if spec.SkillID == "" ||
		spec.MaxCharges < 1 ||
		spec.MaxCharges > l.cfg.MaxChargesPerSkill ||
		spec.RechargeFrames < l.cfg.MinRechargeFrames {
		return ErrInvalidSkill
	}
	if _, exists := l.skills[spec.SkillID]; exists {
		return ErrSkillExists
	}

	l.skills[spec.SkillID] = &skillRecord{
		skillID:        spec.SkillID,
		maxCharges:     spec.MaxCharges,
		charges:        spec.MaxCharges,
		rechargeFrames: spec.RechargeFrames,
	}
	return nil
}

// SkillCount returns the number of registered skills.
func (l *SkillChargeLedger) SkillCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.skills)
}

// Lookup returns the charge state of one skill.
func (l *SkillChargeLedger) Lookup(skillID string) (SkillState, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	skill, ok := l.skills[skillID]
	if !ok {
		return SkillState{}, false
	}
	return skill.state(), true
}

// Charges returns the current charge count of one skill.
func (l *SkillChargeLedger) Charges(skillID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	skill, ok := l.skills[skillID]
	if !ok {
		return 0, ErrSkillNotFound
	}
	return skill.charges, nil
}

// Ready reports whether one skill can be consumed now.
func (l *SkillChargeLedger) Ready(skillID string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	skill, ok := l.skills[skillID]
	if !ok {
		return false, ErrSkillNotFound
	}
	return l.readyLocked(skill), nil
}

// NextChargeFrame returns the next recharge frame, or zero when full.
func (l *SkillChargeLedger) NextChargeFrame(skillID string) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	skill, ok := l.skills[skillID]
	if !ok {
		return 0, ErrSkillNotFound
	}
	return skill.nextChargeFrame, nil
}

// Consume spends one charge and records an idempotent action receipt.
func (l *SkillChargeLedger) Consume(skillID, actionID string) (ConsumeResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	skill, ok := l.skills[skillID]
	if !ok {
		return ConsumeResult{}, ErrSkillNotFound
	}
	if actionID == "" {
		return ConsumeResult{}, ErrInvalidAction
	}
	if receipt, exists := l.receipts[actionID]; exists {
		if receipt.SkillID != skillID {
			return ConsumeResult{}, ErrInvalidAction
		}
		receipt.Replay = true
		return receipt, nil
	}
	if l.frame < skill.lockedUntil {
		return ConsumeResult{}, ErrSkillLocked
	}
	if l.frame < l.globalUntil {
		return ConsumeResult{}, ErrGlobalCooldown
	}
	if skill.charges == 0 {
		return ConsumeResult{}, ErrNoCharges
	}

	wasFull := skill.charges == skill.maxCharges
	skill.charges--
	if wasFull {
		skill.nextChargeFrame = saturatingAdd(l.frame, skill.rechargeFrames)
	}

	result := ConsumeResult{
		SkillID:         skillID,
		ActionID:        actionID,
		Frame:           l.frame,
		ChargesLeft:     skill.charges,
		NextChargeFrame: skill.nextChargeFrame,
	}
	l.receipts[actionID] = result
	l.globalUntil = saturatingAdd(l.frame, l.cfg.GlobalCooldownFrames)
	return result, nil
}

// LockUntil disables one skill until the given frame.
func (l *SkillChargeLedger) LockUntil(skillID string, frame int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	skill, ok := l.skills[skillID]
	if !ok {
		return ErrSkillNotFound
	}
	if frame < l.frame || frame < skill.lockedUntil {
		return ErrFrameRegression
	}
	skill.lockedUntil = frame
	return nil
}

// GlobalReady reports whether the global cooldown has ended.
func (l *SkillChargeLedger) GlobalReady() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frame >= l.globalUntil
}

// Snapshot exports the frame, every skill state and the action receipts.
func (l *SkillChargeLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snapshot := ledgerSnapshot{
		Magic:               snapshotMagic,
		Version:             snapshotVersion,
		Frame:               l.frame,
		GlobalCooldownUntil: l.globalUntil,
		Config: snapshotConfig{
			MaxChargesPerSkill:   l.cfg.MaxChargesPerSkill,
			MinRechargeFrames:    l.cfg.MinRechargeFrames,
			GlobalCooldownFrames: l.cfg.GlobalCooldownFrames,
		},
		Skills:   make([]snapshotSkill, 0, len(l.skills)),
		Receipts: make([]snapshotReceipt, 0, len(l.receipts)),
	}

	skillIDs := make([]string, 0, len(l.skills))
	for skillID := range l.skills {
		skillIDs = append(skillIDs, skillID)
	}
	sort.Strings(skillIDs)
	for _, skillID := range skillIDs {
		skill := l.skills[skillID]
		snapshot.Skills = append(snapshot.Skills, snapshotSkill{
			SkillID:         skill.skillID,
			MaxCharges:      skill.maxCharges,
			Charges:         skill.charges,
			RechargeFrames:  skill.rechargeFrames,
			NextChargeFrame: skill.nextChargeFrame,
			LockedUntil:     skill.lockedUntil,
		})
	}

	actionIDs := make([]string, 0, len(l.receipts))
	for actionID := range l.receipts {
		actionIDs = append(actionIDs, actionID)
	}
	sort.Strings(actionIDs)
	for _, actionID := range actionIDs {
		receipt := l.receipts[actionID]
		snapshot.Receipts = append(snapshot.Receipts, snapshotReceipt{
			SkillID:         receipt.SkillID,
			ActionID:        receipt.ActionID,
			Frame:           receipt.Frame,
			ChargesLeft:     receipt.ChargesLeft,
			NextChargeFrame: receipt.NextChargeFrame,
			Replay:          false,
		})
	}

	snapshot.Checksum = snapshotChecksum(snapshot)
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (l *SkillChargeLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot ledgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Checksum == "" || snapshot.Checksum != snapshotChecksum(snapshot) {
		return ErrBadSnapshot
	}
	if !validSnapshot(snapshot) {
		return ErrBadSnapshot
	}

	cfg := ChargeConfig{
		MaxChargesPerSkill:   snapshot.Config.MaxChargesPerSkill,
		MinRechargeFrames:    snapshot.Config.MinRechargeFrames,
		GlobalCooldownFrames: snapshot.Config.GlobalCooldownFrames,
	}
	skills := make(map[string]*skillRecord, len(snapshot.Skills))
	for _, skill := range snapshot.Skills {
		skills[skill.SkillID] = &skillRecord{
			skillID:         skill.SkillID,
			maxCharges:      skill.MaxCharges,
			charges:         skill.Charges,
			rechargeFrames:  skill.RechargeFrames,
			nextChargeFrame: skill.NextChargeFrame,
			lockedUntil:     skill.LockedUntil,
		}
	}
	receipts := make(map[string]ConsumeResult, len(snapshot.Receipts))
	for _, receipt := range snapshot.Receipts {
		receipts[receipt.ActionID] = ConsumeResult{
			SkillID:         receipt.SkillID,
			ActionID:        receipt.ActionID,
			Frame:           receipt.Frame,
			ChargesLeft:     receipt.ChargesLeft,
			NextChargeFrame: receipt.NextChargeFrame,
		}
	}

	l.cfg = cfg
	l.frame = snapshot.Frame
	l.globalUntil = snapshot.GlobalCooldownUntil
	l.skills = skills
	l.receipts = receipts
	return nil
}

func (s *skillRecord) state() SkillState {
	return SkillState{
		SkillID:         s.skillID,
		MaxCharges:      s.maxCharges,
		Charges:         s.charges,
		RechargeFrames:  s.rechargeFrames,
		NextChargeFrame: s.nextChargeFrame,
		LockedUntil:     s.lockedUntil,
	}
}

func (s *skillRecord) restoreThrough(frame int64) int {
	if s.charges >= s.maxCharges || s.nextChargeFrame <= 0 || s.nextChargeFrame > frame {
		return 0
	}

	deficit := s.maxCharges - s.charges
	due := (frame-s.nextChargeFrame)/s.rechargeFrames + 1
	gained := deficit
	if due < int64(gained) {
		gained = int(due)
	}

	s.charges += gained
	if s.charges >= s.maxCharges {
		s.charges = s.maxCharges
		s.nextChargeFrame = 0
	} else {
		lastDueFrame := s.nextChargeFrame + (int64(gained)-1)*s.rechargeFrames
		s.nextChargeFrame = saturatingAdd(lastDueFrame, s.rechargeFrames)
	}
	return gained
}

func (l *SkillChargeLedger) readyLocked(skill *skillRecord) bool {
	return skill.charges > 0 && l.frame >= skill.lockedUntil && l.frame >= l.globalUntil
}

func validConfig(cfg ChargeConfig) bool {
	return cfg.MaxChargesPerSkill >= 1 &&
		cfg.MinRechargeFrames >= 1 &&
		cfg.GlobalCooldownFrames >= 0
}

func validSnapshot(snapshot ledgerSnapshot) bool {
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion ||
		snapshot.Frame < 0 || snapshot.GlobalCooldownUntil < 0 {
		return false
	}

	cfg := ChargeConfig{
		MaxChargesPerSkill:   snapshot.Config.MaxChargesPerSkill,
		MinRechargeFrames:    snapshot.Config.MinRechargeFrames,
		GlobalCooldownFrames: snapshot.Config.GlobalCooldownFrames,
	}
	if !validConfig(cfg) {
		return false
	}

	skills := make(map[string]snapshotSkill, len(snapshot.Skills))
	for _, skill := range snapshot.Skills {
		if skill.SkillID == "" ||
			skill.MaxCharges < 1 ||
			skill.MaxCharges > cfg.MaxChargesPerSkill ||
			skill.RechargeFrames < cfg.MinRechargeFrames ||
			skill.Charges < 0 ||
			skill.Charges > skill.MaxCharges ||
			skill.NextChargeFrame < 0 ||
			skill.LockedUntil < 0 {
			return false
		}
		if _, exists := skills[skill.SkillID]; exists {
			return false
		}
		if skill.Charges == skill.MaxCharges {
			if skill.NextChargeFrame != 0 {
				return false
			}
		} else {
			if skill.NextChargeFrame <= 0 {
				return false
			}
			if skill.NextChargeFrame <= snapshot.Frame &&
				!(snapshot.Frame == math.MaxInt64 && skill.NextChargeFrame == math.MaxInt64) {
				return false
			}
		}
		skills[skill.SkillID] = skill
	}

	actions := make(map[string]struct{}, len(snapshot.Receipts))
	for _, receipt := range snapshot.Receipts {
		if receipt.ActionID == "" || receipt.Replay || receipt.Frame < 0 || receipt.Frame > snapshot.Frame {
			return false
		}
		skill, exists := skills[receipt.SkillID]
		if !exists || receipt.ChargesLeft < 0 || receipt.ChargesLeft >= skill.MaxCharges {
			return false
		}
		if receipt.NextChargeFrame <= 0 {
			return false
		}
		if receipt.NextChargeFrame <= receipt.Frame &&
			!(receipt.Frame == math.MaxInt64 && receipt.NextChargeFrame == math.MaxInt64) {
			return false
		}
		if _, exists := actions[receipt.ActionID]; exists {
			return false
		}
		actions[receipt.ActionID] = struct{}{}
	}
	return true
}

func snapshotChecksum(snapshot ledgerSnapshot) string {
	snapshot.Checksum = ""
	data, err := json.Marshal(snapshot)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func saturatingAdd(left, right int64) int64 {
	if right > 0 && left > math.MaxInt64-right {
		return math.MaxInt64
	}
	return left + right
}
