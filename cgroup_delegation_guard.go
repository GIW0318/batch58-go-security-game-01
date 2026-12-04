package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the control group delegation guard.
var (
	ErrInvalidPath           = errors.New("invalid control group path")
	ErrGroupExists           = errors.New("control group already exists")
	ErrGroupNotFound         = errors.New("control group not found")
	ErrGroupNotEmpty         = errors.New("control group still has children or processes")
	ErrRootGroup             = errors.New("root control group cannot be removed")
	ErrGroupDelegated        = errors.New("control group is delegated")
	ErrChildLimit            = errors.New("child group limit reached")
	ErrNoControllers         = errors.New("no controllers requested")
	ErrUnknownController     = errors.New("unknown controller")
	ErrControllerUnavailable = errors.New("controller not enabled on parent")
	ErrDelegationRevoked     = errors.New("delegation subtree is revoked")
	ErrAlreadyDelegated      = errors.New("control group is already delegated")
	ErrInvalidHolder         = errors.New("delegation holder is blank")
	ErrDepthLimit            = errors.New("delegation depth limit reached")
	ErrInvalidProcess        = errors.New("invalid process id")
	ErrBadSnapshot           = errors.New("malformed control group snapshot")
)

// GuardConfig carries the known controller names and hard limits.
type GuardConfig struct {
	KnownControllers    []string
	MaxChildrenPerGroup int
	MaxDelegationDepth  int
}

// GroupInfo is the read view of one control group.
type GroupInfo struct {
	Path             string
	Parent           string
	Controllers      []string
	Processes        int
	Delegated        bool
	DelegationHolder string
	DelegationDepth  int
	Generation       uint64
	Revoked          bool
}

// DelegationLease is issued when a control group subtree is delegated.
type DelegationLease struct {
	LeaseID    string
	Root       string
	Holder     string
	Depth      int
	Generation uint64
}

// CgroupDelegationGuard owns the control group tree, controller inheritance,
// process placement and delegation leases.
type CgroupDelegationGuard struct {
	cfg GuardConfig
	mu  sync.Mutex
}

// NewCgroupDelegationGuard builds an empty tree with a root control group.
func NewCgroupDelegationGuard(cfg GuardConfig) *CgroupDelegationGuard {
	return &CgroupDelegationGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *CgroupDelegationGuard) Config() GuardConfig {
	return g.cfg
}

// CreateGroup creates one direct child group under parent.
func (g *CgroupDelegationGuard) CreateGroup(path, parent string) error {
	return errNotImplemented
}

// RemoveGroup removes one empty and undelegated control group.
func (g *CgroupDelegationGuard) RemoveGroup(path string) error {
	return errNotImplemented
}

// EnableControllers adds controllers to one group, inheriting from its parent.
func (g *CgroupDelegationGuard) EnableControllers(path string, controllers []string) error {
	return errNotImplemented
}

// ControllerSet returns the enabled controllers of one group in sorted order.
func (g *CgroupDelegationGuard) ControllerSet(path string) ([]string, error) {
	return nil, errNotImplemented
}

// MigrateProcess moves one process into the target control group.
func (g *CgroupDelegationGuard) MigrateProcess(pid int, path string) error {
	return errNotImplemented
}

// ProcessCount returns the number of processes owned by one group.
func (g *CgroupDelegationGuard) ProcessCount(path string) int {
	return 0
}

// Delegate marks one subtree as delegated and returns its lease.
func (g *CgroupDelegationGuard) Delegate(path, holder string) (DelegationLease, error) {
	return DelegationLease{}, errNotImplemented
}

// RevokeDelegation revokes the subtree delegation and returns affected leases.
func (g *CgroupDelegationGuard) RevokeDelegation(path string) int {
	return 0
}

// GroupInfo returns the read view of one control group.
func (g *CgroupDelegationGuard) GroupInfo(path string) (GroupInfo, bool) {
	return GroupInfo{}, false
}

// Snapshot exports the whole tree, process placement and delegation state.
func (g *CgroupDelegationGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tree from a snapshot.
func (g *CgroupDelegationGuard) Restore(data []byte) error {
	return errNotImplemented
}
