package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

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

const (
	snapshotFormat  = "gsb-otp-counter-warden"
	snapshotVersion = 1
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

type credentialCounter struct {
	highWater int
	failures  int
	locked    bool
	revoked   bool
	usedSteps []int
}

// OtpCounterWarden owns the monotonic counter state of every enrolled credential.
type OtpCounterWarden struct {
	cfg         OtpConfig
	verify      VerifyFunc
	mu          sync.Mutex
	currentStep int
	credentials map[string]*credentialCounter
}

type snapshotDocument struct {
	Format      string                         `json:"format"`
	Version     int                            `json:"version"`
	CurrentStep *int                           `json:"current_step"`
	Credentials *map[string]snapshotCredential `json:"credentials"`
}

type snapshotCredential struct {
	HighWater *int   `json:"high_water"`
	Failures  *int   `json:"failures"`
	Locked    *bool  `json:"locked"`
	Revoked   *bool  `json:"revoked"`
	UsedSteps *[]int `json:"used_steps"`
}

// NewOtpCounterWarden builds an empty warden with the supplied code checker.
func NewOtpCounterWarden(cfg OtpConfig, verify VerifyFunc) *OtpCounterWarden {
	return &OtpCounterWarden{
		cfg:         cfg,
		verify:      verify,
		credentials: make(map[string]*credentialCounter),
	}
}

// Config returns the limits the warden was built with.
func (w *OtpCounterWarden) Config() OtpConfig {
	return w.cfg
}

// SetCurrentStep sets the server-side reference step used by drift decisions.
func (w *OtpCounterWarden) SetCurrentStep(step int) {
	w.mu.Lock()
	w.currentStep = step
	w.mu.Unlock()
}

// CurrentStep returns the server-side reference step.
func (w *OtpCounterWarden) CurrentStep() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.currentStep
}

// Enroll registers one credential at the given starting counter.
func (w *OtpCounterWarden) Enroll(credentialID string, startStep int) error {
	if credentialID == "" || startStep < 0 {
		return ErrInvalidCredential
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if state, ok := w.credentials[credentialID]; ok {
		if state.revoked {
			return ErrCredentialRevoked
		}
		return ErrCredentialExists
	}

	w.credentials[credentialID] = &credentialCounter{
		highWater: startStep - 1,
		usedSteps: make([]int, 0),
	}
	return nil
}

// Verify checks one proof and advances the credential high-water mark.
func (w *OtpCounterWarden) Verify(proof OtpProof) (OtpResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if proof.CredentialID == "" || proof.Step <= 0 || proof.Code == "" {
		return OtpResult{}, ErrInvalidProof
	}

	state, ok := w.credentials[proof.CredentialID]
	if !ok {
		return OtpResult{}, ErrUnknownCredential
	}
	if state.revoked {
		return OtpResult{}, ErrCredentialRevoked
	}
	if state.locked {
		return OtpResult{}, ErrCredentialLocked
	}

	if !w.stepWithinDrift(proof.Step) {
		if err := w.countFailure(state); err != nil {
			return OtpResult{}, err
		}
		return OtpResult{}, ErrStepOutOfWindow
	}
	if proof.Step <= state.highWater {
		if err := w.countFailure(state); err != nil {
			return OtpResult{}, err
		}
		return OtpResult{}, ErrStepReplayed
	}

	if w.verify == nil || !w.verify(proof.CredentialID, proof.Step, proof.Code) {
		if err := w.countFailure(state); err != nil {
			return OtpResult{}, err
		}
		return OtpResult{}, ErrCodeMismatch
	}

	state.highWater = proof.Step
	state.failures = 0
	w.rememberStep(state, proof.Step)

	return OtpResult{
		CredentialID: proof.CredentialID,
		AcceptedStep: proof.Step,
		HighWater:    state.highWater,
	}, nil
}

// StepState returns the read view of one credential.
func (w *OtpCounterWarden) StepState(credentialID string) (OtpState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	state, ok := w.credentials[credentialID]
	if !ok {
		return OtpState{}, false
	}

	return OtpState{
		CredentialID: credentialID,
		HighWater:    state.highWater,
		CurrentStep:  w.currentStep,
		Failures:     state.failures,
		Locked:       state.locked,
		Revoked:      state.revoked,
		UsedSteps:    copySteps(state.usedSteps),
	}, true
}

// Resync accepts two consecutive codes ahead of the normal drift window.
func (w *OtpCounterWarden) Resync(first, second OtpProof) (ResyncResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	maxInt := int(^uint(0) >> 1)
	if first.CredentialID != second.CredentialID ||
		first.CredentialID == "" ||
		first.Step <= 0 ||
		second.Step <= 0 ||
		first.Code == "" ||
		second.Code == "" ||
		first.Step == maxInt ||
		second.Step != first.Step+1 {
		return ResyncResult{}, ErrResyncMismatch
	}

	state, ok := w.credentials[first.CredentialID]
	if !ok {
		return ResyncResult{}, ErrUnknownCredential
	}
	if state.revoked {
		return ResyncResult{}, ErrCredentialRevoked
	}
	if state.locked {
		return ResyncResult{}, ErrCredentialLocked
	}
	if first.Step <= state.highWater {
		return ResyncResult{}, ErrStepReplayed
	}

	if !w.stepBeyondDrift(first.Step) || !w.stepWithinResyncAhead(second.Step) {
		return ResyncResult{}, ErrResyncWindow
	}
	if w.verify == nil ||
		!w.verify(first.CredentialID, first.Step, first.Code) ||
		!w.verify(second.CredentialID, second.Step, second.Code) {
		return ResyncResult{}, ErrResyncMismatch
	}

	state.highWater = second.Step
	state.failures = 0
	w.rememberStep(state, first.Step)
	w.rememberStep(state, second.Step)

	return ResyncResult{
		CredentialID: first.CredentialID,
		FirstStep:    first.Step,
		SecondStep:   second.Step,
		NewHighWater: state.highWater,
	}, nil
}

// Revoke permanently disables one credential.
func (w *OtpCounterWarden) Revoke(credentialID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()

	state, ok := w.credentials[credentialID]
	if !ok || state.revoked {
		return 0
	}
	state.revoked = true
	return 1
}

// Unlock clears the lockout state of one credential.
func (w *OtpCounterWarden) Unlock(credentialID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	state, ok := w.credentials[credentialID]
	if !ok {
		return ErrUnknownCredential
	}
	if state.locked {
		state.locked = false
		state.failures = 0
	}
	return nil
}

// UsedSteps returns the accepted steps kept by the bounded history.
func (w *OtpCounterWarden) UsedSteps(credentialID string) []int {
	w.mu.Lock()
	defer w.mu.Unlock()

	state, ok := w.credentials[credentialID]
	if !ok {
		return nil
	}
	return copySteps(state.usedSteps)
}

// Stats returns a summary of the enrolled credentials.
func (w *OtpCounterWarden) Stats() OtpStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	var stats OtpStats
	for _, state := range w.credentials {
		stats.Enrolled++
		if state.locked {
			stats.Locked++
		}
		if state.revoked {
			stats.Revoked++
		}
	}
	return stats
}

// Snapshot exports every credential counter and the server reference step.
func (w *OtpCounterWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	currentStep := w.currentStep
	credentials := make(map[string]snapshotCredential, len(w.credentials))
	for credentialID, state := range w.credentials {
		highWater := state.highWater
		failures := state.failures
		locked := state.locked
		revoked := state.revoked
		usedSteps := copySteps(state.usedSteps)
		credentials[credentialID] = snapshotCredential{
			HighWater: &highWater,
			Failures:  &failures,
			Locked:    &locked,
			Revoked:   &revoked,
			UsedSteps: &usedSteps,
		}
	}

	data, err := json.Marshal(snapshotDocument{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		CurrentStep: &currentStep,
		Credentials: &credentials,
	})
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole warden state from a snapshot.
func (w *OtpCounterWarden) Restore(data []byte) error {
	restoredCurrentStep, restoredCredentials, err := w.decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	w.currentStep = restoredCurrentStep
	w.credentials = restoredCredentials
	w.mu.Unlock()
	return nil
}

func (w *OtpCounterWarden) countFailure(state *credentialCounter) error {
	state.failures++
	if state.failures >= w.failureLimit() {
		state.locked = true
		return ErrCredentialLocked
	}
	return nil
}

func (w *OtpCounterWarden) failureLimit() int {
	if w.cfg.MaxFailures <= 0 {
		return 1
	}
	return w.cfg.MaxFailures
}

func (w *OtpCounterWarden) stepWithinDrift(step int) bool {
	return stepInclusive(step, w.currentStep, w.cfg.DriftSteps)
}

func (w *OtpCounterWarden) stepBeyondDrift(step int) bool {
	if w.cfg.DriftSteps < 0 || step <= w.currentStep {
		return false
	}
	return !differenceAtMost(step, w.currentStep, w.cfg.DriftSteps)
}

func (w *OtpCounterWarden) stepWithinResyncAhead(step int) bool {
	if w.cfg.ResyncAhead < 0 {
		return false
	}
	if step <= w.currentStep {
		return true
	}
	return differenceAtMost(step, w.currentStep, w.cfg.ResyncAhead)
}

func stepInclusive(step, reference, distance int) bool {
	if distance < 0 {
		return false
	}
	if step <= reference {
		return differenceAtMost(reference, step, distance)
	}
	return differenceAtMost(step, reference, distance)
}

func differenceAtMost(larger, smaller, limit int) bool {
	if larger < smaller || limit < 0 {
		return false
	}
	return uint(larger)-uint(smaller) <= uint(limit)
}

func (w *OtpCounterWarden) rememberStep(state *credentialCounter, step int) {
	limit := w.cfg.HistoryLimit
	if limit <= 0 {
		state.usedSteps = make([]int, 0)
		return
	}

	for _, used := range state.usedSteps {
		if used == step {
			return
		}
	}
	state.usedSteps = append(state.usedSteps, step)
	if len(state.usedSteps) > limit {
		state.usedSteps = append([]int(nil), state.usedSteps[len(state.usedSteps)-limit:]...)
	}
}

func copySteps(steps []int) []int {
	out := make([]int, len(steps))
	copy(out, steps)
	return out
}

func (w *OtpCounterWarden) decodeSnapshot(data []byte) (int, map[string]*credentialCounter, error) {
	if len(data) == 0 {
		return 0, nil, ErrBadSnapshot
	}

	var document snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return 0, nil, ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return 0, nil, ErrBadSnapshot
	}
	if document.Format != snapshotFormat ||
		document.Version != snapshotVersion ||
		document.CurrentStep == nil ||
		document.Credentials == nil {
		return 0, nil, ErrBadSnapshot
	}

	credentials := make(map[string]*credentialCounter, len(*document.Credentials))
	for credentialID, encoded := range *document.Credentials {
		if credentialID == "" ||
			encoded.HighWater == nil ||
			encoded.Failures == nil ||
			encoded.Locked == nil ||
			encoded.Revoked == nil ||
			encoded.UsedSteps == nil {
			return 0, nil, ErrBadSnapshot
		}
		if *encoded.HighWater < -1 || *encoded.Failures < 0 {
			return 0, nil, ErrBadSnapshot
		}
		failureLimit := w.failureLimit()
		if *encoded.Failures > failureLimit {
			return 0, nil, ErrBadSnapshot
		}
		if *encoded.Failures >= failureLimit && !*encoded.Locked {
			return 0, nil, ErrBadSnapshot
		}

		historyLimit := w.cfg.HistoryLimit
		if historyLimit < 0 {
			historyLimit = 0
		}
		usedSteps := copySteps(*encoded.UsedSteps)
		if len(usedSteps) > historyLimit {
			return 0, nil, ErrBadSnapshot
		}
		previous := 0
		for index, step := range usedSteps {
			if step <= 0 || step > *encoded.HighWater {
				return 0, nil, ErrBadSnapshot
			}
			if index > 0 && step <= previous {
				return 0, nil, ErrBadSnapshot
			}
			previous = step
		}

		credentials[credentialID] = &credentialCounter{
			highWater: *encoded.HighWater,
			failures:  *encoded.Failures,
			locked:    *encoded.Locked,
			revoked:   *encoded.Revoked,
			usedSteps: usedSteps,
		}
	}

	return *document.CurrentStep, credentials, nil
}
