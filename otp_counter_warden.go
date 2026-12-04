package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the one-time password counter warden.
var (
	ErrInvalidCredential = errors.New("invalid credential")
	ErrCredentialExists  = errors.New("credential already enrolled")
	ErrUnknownCredential = errors.New("credential not enrolled")
	ErrCredentialRevoked = errors.New("credential revoked")
	ErrCredentialLocked  = errors.New("credential locked")
	ErrInvalidProof      = errors.New("invalid one-time proof")
	ErrStepOutOfWindow   = errors.New("step outside drift window")
	ErrStepReplayed      = errors.New("step already used")
	ErrCodeMismatch      = errors.New("one-time code mismatch")
	ErrResyncMismatch    = errors.New("resync steps are not consecutive")
	ErrResyncWindow      = errors.New("resync steps outside allowed range")
	ErrBadSnapshot       = errors.New("malformed counter snapshot")
)

// OtpConfig carries the drift, resync, lockout and history limits.
type OtpConfig struct {
	DriftSteps   int
	ResyncAhead  int
	MaxFailures  int
	HistoryLimit int
}

// OtpProof is one one-time code presented for one counter step.
type OtpProof struct {
	CredentialID string
	Step         int
	Code         string
}

// OtpResult reports an accepted verification.
type OtpResult struct {
	CredentialID string
	AcceptedStep int
	HighWater    int
}

// OtpState is the read view of one credential counter.
type OtpState struct {
	CredentialID string
	HighWater    int
	CurrentStep  int
	Failures     int
	Locked       bool
	Revoked      bool
	UsedSteps    []int
}

// ResyncResult reports an accepted resynchronisation.
type ResyncResult struct {
	CredentialID string
	FirstStep    int
	SecondStep   int
	NewHighWater int
}

// OtpStats summarises the enrolled credentials.
type OtpStats struct {
	Enrolled int
	Locked   int
	Revoked  int
}

// VerifyFunc checks an opaque one-time code against one counter step.
type VerifyFunc func(credentialID string, step int, code string) bool

// OtpCounterWarden owns the monotonic counter state of every enrolled credential.
type OtpCounterWarden struct {
	cfg    OtpConfig
	verify VerifyFunc
	mu     sync.Mutex
}

// NewOtpCounterWarden builds an empty warden with the supplied code checker.
func NewOtpCounterWarden(cfg OtpConfig, verify VerifyFunc) *OtpCounterWarden {
	return &OtpCounterWarden{cfg: cfg, verify: verify}
}

// Config returns the limits the warden was built with.
func (w *OtpCounterWarden) Config() OtpConfig {
	return w.cfg
}

// SetCurrentStep sets the server-side reference step used by drift decisions.
func (w *OtpCounterWarden) SetCurrentStep(step int) {
}

// CurrentStep returns the server-side reference step.
func (w *OtpCounterWarden) CurrentStep() int {
	return 0
}

// Enroll registers one credential at the given starting counter.
func (w *OtpCounterWarden) Enroll(credentialID string, startStep int) error {
	return errNotImplemented
}

// Verify checks one proof and advances the credential high-water mark.
func (w *OtpCounterWarden) Verify(proof OtpProof) (OtpResult, error) {
	return OtpResult{}, errNotImplemented
}

// StepState returns the read view of one credential.
func (w *OtpCounterWarden) StepState(credentialID string) (OtpState, bool) {
	return OtpState{}, false
}

// Resync accepts two consecutive codes ahead of the normal drift window.
func (w *OtpCounterWarden) Resync(first, second OtpProof) (ResyncResult, error) {
	return ResyncResult{}, errNotImplemented
}

// Revoke permanently disables one credential.
func (w *OtpCounterWarden) Revoke(credentialID string) int {
	return 0
}

// Unlock clears the lockout state of one credential.
func (w *OtpCounterWarden) Unlock(credentialID string) error {
	return errNotImplemented
}

// UsedSteps returns the accepted steps kept by the bounded history.
func (w *OtpCounterWarden) UsedSteps(credentialID string) []int {
	return nil
}

// Stats returns a summary of the enrolled credentials.
func (w *OtpCounterWarden) Stats() OtpStats {
	return OtpStats{}
}

// Snapshot exports every credential counter and the server reference step.
func (w *OtpCounterWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *OtpCounterWarden) Restore(data []byte) error {
	return errNotImplemented
}
