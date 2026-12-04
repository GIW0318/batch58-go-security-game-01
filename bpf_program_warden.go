package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while admitting, attaching and revoking programs.
var (
	ErrInvalidProgram      = errors.New("invalid program request")
	ErrInvalidAttach       = errors.New("invalid attach request")
	ErrUnsupportedType     = errors.New("unsupported program type")
	ErrLicenseRejected     = errors.New("license rejected")
	ErrProgramExists       = errors.New("program identifier already registered")
	ErrProgramNotFound     = errors.New("program not found")
	ErrProgramRevoked      = errors.New("program identifier is a retired tombstone")
	ErrProgramBudget       = errors.New("active program budget exhausted")
	ErrHookMismatch        = errors.New("program type is not compatible with hook")
	ErrTargetBusy          = errors.New("target hook already has an attachment")
	ErrProgramAttachBudget = errors.New("per-program attachment budget exhausted")
	ErrTargetAttachBudget  = errors.New("per-target attachment budget exhausted")
	ErrAttachmentNotFound  = errors.New("attachment not found")
	ErrBadSnapshot         = errors.New("malformed program warden snapshot")
)

// Program states kept by the warden.
const (
	ProgramLoaded   = "loaded"
	ProgramAttached = "attached"
	ProgramRevoked  = "revoked"
)

// BpfConfig carries the program and attachment budgets.
type BpfConfig struct {
	MaxPrograms              int
	MaxAttachmentsPerProgram int
	MaxAttachmentsPerTarget  int
}

// BpfProgramRequest asks to register one program.
type BpfProgramRequest struct {
	ProgramID    string
	ProgramType  string
	License      string
	BytecodeHash string
}

// BpfProgram is one admitted program.
type BpfProgram struct {
	ProgramID    string
	ProgramType  string
	License      string
	BytecodeHash string
	State        string
	LoadedAt     time.Time
}

// BpfAttachRequest asks to attach one program to a target hook.
type BpfAttachRequest struct {
	ProgramID string
	TargetID  string
	Hook      string
}

// BpfAttachment is one active program-to-target relationship.
type BpfAttachment struct {
	ProgramID  string
	TargetID   string
	Hook       string
	Generation int
	AttachedAt time.Time
}

// BpfStats reports active programs, tombstones and cumulative operations.
type BpfStats struct {
	ActivePrograms  int
	RevokedPrograms int
	Attachments     int
	Registered      int
	Attached        int
	Detached        int
	Rejected        int
}

// BpfProgramWarden owns programs, attachments and retired identifiers.
type BpfProgramWarden struct {
	cfg BpfConfig
	now time.Time
	mu  sync.Mutex
}

// NewBpfProgramWarden builds an empty warden with the given limits.
func NewBpfProgramWarden(cfg BpfConfig) *BpfProgramWarden {
	return &BpfProgramWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *BpfProgramWarden) Config() BpfConfig {
	return w.cfg
}

// SetNow moves the module clock recorded on programs and attachments.
func (w *BpfProgramWarden) SetNow(now time.Time) {
	w.now = now
}

// RegisterProgram admits one program after type, license and identifier checks.
func (w *BpfProgramWarden) RegisterProgram(req BpfProgramRequest) (BpfProgram, error) {
	return BpfProgram{}, errNotImplemented
}

// RevokeProgram removes every attachment of one program and retires its ID.
func (w *BpfProgramWarden) RevokeProgram(programID string) (int, error) {
	return 0, errNotImplemented
}

// Attach binds one admitted program to a target hook.
func (w *BpfProgramWarden) Attach(req BpfAttachRequest) (BpfAttachment, error) {
	return BpfAttachment{}, errNotImplemented
}

// Detach removes one program from a target hook.
func (w *BpfProgramWarden) Detach(req BpfAttachRequest) error {
	return errNotImplemented
}

// LookupProgram returns one program copy, including retired tombstones.
func (w *BpfProgramWarden) LookupProgram(programID string) (BpfProgram, bool) {
	return BpfProgram{}, false
}

// Attachments lists the attachments of one target ordered by hook.
func (w *BpfProgramWarden) Attachments(targetID string) []BpfAttachment {
	return nil
}

// ProgramCount returns the number of active programs, excluding tombstones.
func (w *BpfProgramWarden) ProgramCount() int {
	return 0
}

// Stats reports active programs, tombstones and cumulative operations.
func (w *BpfProgramWarden) Stats() BpfStats {
	return BpfStats{}
}

// Snapshot exports programs, attachments, tombstones and counters.
func (w *BpfProgramWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *BpfProgramWarden) Restore(data []byte) error {
	return errNotImplemented
}
