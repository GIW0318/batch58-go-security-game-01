package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// InputCalibrationRegistry owns profiles, device bindings and staged changes.
type InputCalibrationRegistry struct {
	cfg CalibrationConfig
}

// NewInputCalibrationRegistry builds an empty registry with the given limits.
func NewInputCalibrationRegistry(cfg CalibrationConfig) *InputCalibrationRegistry {
	return &InputCalibrationRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *InputCalibrationRegistry) Config() CalibrationConfig {
	return r.cfg
}

// PutProfile inserts or replaces one calibration profile.
func (r *InputCalibrationRegistry) PutProfile(profile CalibrationProfile) error {
	return errNotImplemented
}

// SetDefaultProfile selects the fallback profile for unbound devices.
func (r *InputCalibrationRegistry) SetDefaultProfile(profileID string) error {
	return errNotImplemented
}

// BindDevice binds one device to a profile immediately.
func (r *InputCalibrationRegistry) BindDevice(deviceID string, profileID string) (DeviceBinding, error) {
	return DeviceBinding{}, errNotImplemented
}

// UnbindDevice removes one explicit binding and reports whether it existed.
func (r *InputCalibrationRegistry) UnbindDevice(deviceID string) bool {
	return false
}

// StageDeviceProfile stages one profile change for the next tick boundary.
func (r *InputCalibrationRegistry) StageDeviceProfile(deviceID string, profileID string, tick uint64) (PendingBinding, error) {
	return PendingBinding{}, errNotImplemented
}

// CommitPending applies the staged binding when the tick has advanced.
func (r *InputCalibrationRegistry) CommitPending(deviceID string, tick uint64) (DeviceBinding, error) {
	return DeviceBinding{}, errNotImplemented
}

// DiscardPending drops one staged binding and reports whether it existed.
func (r *InputCalibrationRegistry) DiscardPending(deviceID string) bool {
	return false
}

// Apply maps one raw stick sample through the effective profile.
func (r *InputCalibrationRegistry) Apply(deviceID string, raw InputVector) (InputVector, error) {
	return InputVector{}, errNotImplemented
}

// ProfileFor returns the effective profile of one device.
func (r *InputCalibrationRegistry) ProfileFor(deviceID string) (CalibrationProfile, bool) {
	return CalibrationProfile{}, false
}

// Stats returns the summary of the registry.
func (r *InputCalibrationRegistry) Stats() CalibrationStats {
	return CalibrationStats{}
}

// Snapshot exports profiles, bindings and staged changes.
func (r *InputCalibrationRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *InputCalibrationRegistry) Restore(data []byte) error {
	return errNotImplemented
}
