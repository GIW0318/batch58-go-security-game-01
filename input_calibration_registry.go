package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the calibration registry.
var (
	ErrInvalidProfile   = errors.New("invalid calibration profile")
	ErrProfileLimit     = errors.New("profile limit reached")
	ErrProfileNotFound  = errors.New("calibration profile not found")
	ErrInvalidDevice    = errors.New("invalid device")
	ErrDeviceNotFound   = errors.New("device not bound")
	ErrDeviceLimit      = errors.New("device binding limit reached")
	ErrNoDefaultProfile = errors.New("no default profile")
	ErrNoPending        = errors.New("no pending binding")
	ErrTickOrder        = errors.New("commit tick not after stage tick")
	ErrBadSnapshot      = errors.New("malformed calibration snapshot")
)

// Calibration modes.
const (
	ModeRadial = "radial"
	ModeAxial  = "axial"
)

// CalibrationConfig carries the profile and device limits.
type CalibrationConfig struct {
	MaxProfiles int
	MaxDevices  int
}

// CalibrationProfile is one analog stick response profile.
type CalibrationProfile struct {
	ID             string
	Deadzone       float64
	OuterThreshold float64
	CurveExponent  float64
	InvertX        bool
	InvertY        bool
	Mode           string
}

// InputVector is one raw or calibrated stick sample.
type InputVector struct {
	X float64
	Y float64
}

// DeviceBinding is the active profile binding of one device.
type DeviceBinding struct {
	DeviceID  string
	ProfileID string
	Revision  uint64
}

// PendingBinding is one staged profile change waiting for a tick boundary.
type PendingBinding struct {
	DeviceID  string
	ProfileID string
	Revision  uint64
	StageTick uint64
}

// CalibrationStats is a read-only summary of the registry.
type CalibrationStats struct {
	Profiles       int
	Devices        int
	DefaultProfile string
	Pending        int
}

// registrySnapshot is the on-wire representation of the registry state.
type registrySnapshot struct {
	DefaultID string               `json:"default_id"`
	Profiles  []CalibrationProfile `json:"profiles"`
	Bindings  []DeviceBinding      `json:"bindings"`
	Pending   []PendingBinding     `json:"pending"`
}

// InputCalibrationRegistry owns profiles, device bindings and staged changes.
type InputCalibrationRegistry struct {
	mu        sync.RWMutex
	cfg       CalibrationConfig
	profiles  map[string]CalibrationProfile
	bindings  map[string]DeviceBinding
	pending   map[string]PendingBinding
	defaultID string
}

// NewInputCalibrationRegistry builds an empty registry with the given limits.
func NewInputCalibrationRegistry(cfg CalibrationConfig) *InputCalibrationRegistry {
	return &InputCalibrationRegistry{
		cfg:      cfg,
		profiles: make(map[string]CalibrationProfile),
		bindings: make(map[string]DeviceBinding),
		pending:  make(map[string]PendingBinding),
	}
}

// Config returns the limits the registry was built with.
func (r *InputCalibrationRegistry) Config() CalibrationConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

// PutProfile inserts or replaces one calibration profile.
func (r *InputCalibrationRegistry) PutProfile(profile CalibrationProfile) error {
	if !validProfile(profile) {
		return ErrInvalidProfile
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.profiles[profile.ID]; !exists {
		if r.cfg.MaxProfiles > 0 && len(r.profiles) >= r.cfg.MaxProfiles {
			return ErrProfileLimit
		}
	}
	r.profiles[profile.ID] = profile
	return nil
}

// SetDefaultProfile selects the fallback profile for unbound devices.
func (r *InputCalibrationRegistry) SetDefaultProfile(profileID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.profiles[profileID]; !ok {
		return ErrProfileNotFound
	}
	r.defaultID = profileID
	return nil
}

// BindDevice binds one device to a profile immediately.
func (r *InputCalibrationRegistry) BindDevice(deviceID string, profileID string) (DeviceBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.TrimSpace(deviceID) == "" {
		return DeviceBinding{}, ErrInvalidDevice
	}
	if _, ok := r.profiles[profileID]; !ok {
		return DeviceBinding{}, ErrProfileNotFound
	}
	if current, ok := r.bindings[deviceID]; ok {
		if current.ProfileID == profileID {
			return current, nil
		}
		current.ProfileID = profileID
		current.Revision++
		r.bindings[deviceID] = current
		delete(r.pending, deviceID)
		return current, nil
	}
	if r.cfg.MaxDevices > 0 && len(r.bindings) >= r.cfg.MaxDevices {
		return DeviceBinding{}, ErrDeviceLimit
	}
	binding := DeviceBinding{DeviceID: deviceID, ProfileID: profileID, Revision: 1}
	r.bindings[deviceID] = binding
	return binding, nil
}

// UnbindDevice removes one explicit binding and reports whether it existed.
func (r *InputCalibrationRegistry) UnbindDevice(deviceID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.bindings[deviceID]; !ok {
		return false
	}
	delete(r.bindings, deviceID)
	delete(r.pending, deviceID)
	return true
}

// StageDeviceProfile stages one profile change for the next tick boundary.
func (r *InputCalibrationRegistry) StageDeviceProfile(deviceID string, profileID string, tick uint64) (PendingBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	binding, ok := r.bindings[deviceID]
	if !ok {
		return PendingBinding{}, ErrDeviceNotFound
	}
	if _, ok := r.profiles[profileID]; !ok {
		return PendingBinding{}, ErrProfileNotFound
	}
	revision := binding.Revision + 1
	if staged, ok := r.pending[deviceID]; ok {
		revision = staged.Revision + 1
	}
	pending := PendingBinding{
		DeviceID:  deviceID,
		ProfileID: profileID,
		Revision:  revision,
		StageTick: tick,
	}
	r.pending[deviceID] = pending
	return pending, nil
}

// CommitPending applies the staged binding when the tick has advanced.
func (r *InputCalibrationRegistry) CommitPending(deviceID string, tick uint64) (DeviceBinding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending, ok := r.pending[deviceID]
	if !ok {
		return DeviceBinding{}, ErrNoPending
	}
	if tick <= pending.StageTick {
		return DeviceBinding{}, ErrTickOrder
	}
	binding := r.bindings[deviceID]
	binding.ProfileID = pending.ProfileID
	binding.Revision = pending.Revision
	r.bindings[deviceID] = binding
	delete(r.pending, deviceID)
	return binding, nil
}

// DiscardPending drops one staged binding and reports whether it existed.
func (r *InputCalibrationRegistry) DiscardPending(deviceID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[deviceID]; !ok {
		return false
	}
	delete(r.pending, deviceID)
	return true
}

// Apply maps one raw stick sample through the effective profile.
func (r *InputCalibrationRegistry) Apply(deviceID string, raw InputVector) (InputVector, error) {
	r.mu.RLock()
	profile, ok := r.effectiveProfileLocked(deviceID)
	r.mu.RUnlock()
	if !ok {
		return InputVector{}, ErrNoDefaultProfile
	}
	return mapVector(profile, raw), nil
}

// ProfileFor returns the effective profile of one device.
func (r *InputCalibrationRegistry) ProfileFor(deviceID string) (CalibrationProfile, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.effectiveProfileLocked(deviceID)
}

// Stats returns the summary of the registry.
func (r *InputCalibrationRegistry) Stats() CalibrationStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return CalibrationStats{
		Profiles:       len(r.profiles),
		Devices:        len(r.bindings),
		DefaultProfile: r.defaultID,
		Pending:        len(r.pending),
	}
}

// Snapshot exports profiles, bindings and staged changes.
func (r *InputCalibrationRegistry) Snapshot() ([]byte, error) {
	r.mu.RLock()
	snapshot := registrySnapshot{
		DefaultID: r.defaultID,
		Profiles:  make([]CalibrationProfile, 0, len(r.profiles)),
		Bindings:  make([]DeviceBinding, 0, len(r.bindings)),
		Pending:   make([]PendingBinding, 0, len(r.pending)),
	}
	for _, profile := range r.profiles {
		snapshot.Profiles = append(snapshot.Profiles, profile)
	}
	for _, binding := range r.bindings {
		snapshot.Bindings = append(snapshot.Bindings, binding)
	}
	for _, pending := range r.pending {
		snapshot.Pending = append(snapshot.Pending, pending)
	}
	r.mu.RUnlock()
	sort.Slice(snapshot.Profiles, func(i, j int) bool {
		return snapshot.Profiles[i].ID < snapshot.Profiles[j].ID
	})
	sort.Slice(snapshot.Bindings, func(i, j int) bool {
		return snapshot.Bindings[i].DeviceID < snapshot.Bindings[j].DeviceID
	})
	sort.Slice(snapshot.Pending, func(i, j int) bool {
		return snapshot.Pending[i].DeviceID < snapshot.Pending[j].DeviceID
	})
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot.
func (r *InputCalibrationRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot registrySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	profiles := make(map[string]CalibrationProfile, len(snapshot.Profiles))
	for _, profile := range snapshot.Profiles {
		if !validProfile(profile) {
			return ErrBadSnapshot
		}
		if _, dup := profiles[profile.ID]; dup {
			return ErrBadSnapshot
		}
		profiles[profile.ID] = profile
	}
	if r.cfg.MaxProfiles > 0 && len(profiles) > r.cfg.MaxProfiles {
		return ErrBadSnapshot
	}
	if snapshot.DefaultID != "" {
		if _, ok := profiles[snapshot.DefaultID]; !ok {
			return ErrBadSnapshot
		}
	}
	if r.cfg.MaxDevices > 0 && len(snapshot.Bindings) > r.cfg.MaxDevices {
		return ErrBadSnapshot
	}
	bindings := make(map[string]DeviceBinding, len(snapshot.Bindings))
	for _, binding := range snapshot.Bindings {
		if binding.DeviceID == "" || binding.Revision == 0 {
			return ErrBadSnapshot
		}
		if _, ok := profiles[binding.ProfileID]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := bindings[binding.DeviceID]; dup {
			return ErrBadSnapshot
		}
		bindings[binding.DeviceID] = binding
	}
	pending := make(map[string]PendingBinding, len(snapshot.Pending))
	for _, staged := range snapshot.Pending {
		if staged.DeviceID == "" || staged.Revision == 0 {
			return ErrBadSnapshot
		}
		binding, ok := bindings[staged.DeviceID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, ok := profiles[staged.ProfileID]; !ok {
			return ErrBadSnapshot
		}
		if staged.Revision <= binding.Revision {
			return ErrBadSnapshot
		}
		if _, dup := pending[staged.DeviceID]; dup {
			return ErrBadSnapshot
		}
		pending[staged.DeviceID] = staged
	}

	r.mu.Lock()
	r.profiles = profiles
	r.bindings = bindings
	r.pending = pending
	r.defaultID = snapshot.DefaultID
	r.mu.Unlock()
	return nil
}

func (r *InputCalibrationRegistry) effectiveProfileLocked(deviceID string) (CalibrationProfile, bool) {
	if binding, ok := r.bindings[deviceID]; ok {
		if profile, ok := r.profiles[binding.ProfileID]; ok {
			return profile, true
		}
	}
	if r.defaultID == "" {
		return CalibrationProfile{}, false
	}
	profile, ok := r.profiles[r.defaultID]
	return profile, ok
}

func validProfile(profile CalibrationProfile) bool {
	if profile.ID == "" {
		return false
	}
	if profile.Deadzone < 0 {
		return false
	}
	if profile.OuterThreshold <= profile.Deadzone || profile.OuterThreshold > 1 {
		return false
	}
	if profile.CurveExponent <= 0 {
		return false
	}
	if profile.Mode != ModeRadial && profile.Mode != ModeAxial {
		return false
	}
	return true
}

func mapVector(profile CalibrationProfile, raw InputVector) InputVector {
	x := clampUnit(raw.X)
	y := clampUnit(raw.Y)
	if profile.Mode == ModeAxial {
		x = mapAxis(profile, x)
		y = mapAxis(profile, y)
	} else {
		x, y = mapRadial(profile, x, y)
	}
	if profile.InvertX {
		x = -x
	}
	if profile.InvertY {
		y = -y
	}
	return InputVector{X: x, Y: y}
}

func mapAxis(profile CalibrationProfile, value float64) float64 {
	magnitude := math.Abs(value)
	if magnitude <= profile.Deadzone {
		return 0
	}
	scaled := (magnitude - profile.Deadzone) / (1 - profile.Deadzone)
	curved := math.Pow(scaled, profile.CurveExponent)
	if curved >= profile.OuterThreshold {
		curved = 1
	}
	return math.Copysign(curved, value)
}

func mapRadial(profile CalibrationProfile, x, y float64) (float64, float64) {
	length := math.Hypot(x, y)
	if length == 0 || length <= profile.Deadzone {
		return 0, 0
	}
	scaled := (length - profile.Deadzone) / (1 - profile.Deadzone)
	curved := math.Pow(scaled, profile.CurveExponent)
	if curved >= profile.OuterThreshold {
		curved = 1
	}
	scale := curved / length
	return x * scale, y * scale
}

func clampUnit(value float64) float64 {
	if value > 1 {
		return 1
	}
	if value < -1 {
		return -1
	}
	return value
}
