package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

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

const (
	rootPath        = "/"
	snapshotFormat  = "gsb/batch58-go-safety-sys-11/cgroup-delegation"
	snapshotVersion = 1
)

var leaseIDCounter atomic.Uint64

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

type groupNode struct {
	path        string
	parent      string
	name        string
	children    map[string]struct{}
	controllers map[string]struct{}
	processes   map[int]struct{}

	delegated  bool
	revoked    bool
	holder     string
	depth      int
	generation uint64
	leaseID    string
}

type snapshotFile struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Groups  []groupSnapshot `json:"groups"`
}

type groupSnapshot struct {
	Path             string   `json:"path"`
	Parent           string   `json:"parent"`
	Controllers      []string `json:"controllers"`
	Processes        []int    `json:"processes"`
	Delegated        bool     `json:"delegated"`
	DelegationHolder string   `json:"delegation_holder"`
	DelegationDepth  int      `json:"delegation_depth"`
	Generation       uint64   `json:"generation"`
	Revoked          bool     `json:"revoked"`
	LeaseID          string   `json:"lease_id,omitempty"`
}

// CgroupDelegationGuard owns the control group tree, controller inheritance,
// process placement and delegation leases.
type CgroupDelegationGuard struct {
	cfg              GuardConfig
	knownControllers map[string]struct{}
	mu               sync.Mutex
	groups           map[string]*groupNode
	processOwners    map[int]string
}

// NewCgroupDelegationGuard builds an empty tree with a root control group.
func NewCgroupDelegationGuard(cfg GuardConfig) *CgroupDelegationGuard {
	configCopy := cfg
	configCopy.KnownControllers = append([]string(nil), cfg.KnownControllers...)

	knownControllers := make(map[string]struct{}, len(configCopy.KnownControllers))
	for _, controller := range configCopy.KnownControllers {
		knownControllers[controller] = struct{}{}
	}

	guard := &CgroupDelegationGuard{
		cfg:              configCopy,
		knownControllers: knownControllers,
		groups:           make(map[string]*groupNode),
		processOwners:    make(map[int]string),
	}
	guard.groups[rootPath] = newGroupNode(rootPath, "")
	return guard
}

// Config returns the limits the guard was built with.
func (g *CgroupDelegationGuard) Config() GuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()

	config := g.cfg
	config.KnownControllers = append([]string(nil), g.cfg.KnownControllers...)
	return config
}

// CreateGroup creates one direct child group under parent.
func (g *CgroupDelegationGuard) CreateGroup(path, parent string) error {
	canonicalPathValue, canonicalParent, name, valid := directChildTarget(path, parent)
	if !valid {
		return ErrInvalidPath
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	parentNode, exists := g.groups[canonicalParent]
	if !exists {
		return ErrGroupNotFound
	}
	if g.isRevokedLocked(parentNode) {
		return ErrDelegationRevoked
	}
	if _, exists := g.groups[canonicalPathValue]; exists {
		return ErrGroupExists
	}
	if len(parentNode.children) >= g.cfg.MaxChildrenPerGroup {
		return ErrChildLimit
	}

	node := newGroupNode(canonicalPathValue, canonicalParent)
	node.name = name
	g.groups[canonicalPathValue] = node
	parentNode.children[canonicalPathValue] = struct{}{}
	return nil
}

// RemoveGroup removes one empty and undelegated control group.
func (g *CgroupDelegationGuard) RemoveGroup(path string) error {
	if path == rootPath {
		return ErrRootGroup
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.groups[path]
	if !exists {
		return ErrGroupNotFound
	}
	if len(node.children) > 0 || len(node.processes) > 0 {
		return ErrGroupNotEmpty
	}
	if node.delegated && !node.revoked {
		return ErrGroupDelegated
	}

	delete(g.groups, path)
	if node.parent != "" {
		if parent := g.groups[node.parent]; parent != nil {
			delete(parent.children, path)
		}
	}
	for pid := range node.processes {
		delete(g.processOwners, pid)
	}
	return nil
}

// EnableControllers adds controllers to one group, inheriting from its parent.
func (g *CgroupDelegationGuard) EnableControllers(path string, controllers []string) error {
	if len(controllers) == 0 {
		return ErrNoControllers
	}

	requested := make([]string, 0, len(controllers))
	requestedSet := make(map[string]struct{}, len(controllers))
	for _, controller := range controllers {
		if _, known := g.knownControllers[controller]; !known {
			return ErrUnknownController
		}
		if _, duplicate := requestedSet[controller]; !duplicate {
			requestedSet[controller] = struct{}{}
			requested = append(requested, controller)
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.groups[path]
	if !exists {
		return ErrGroupNotFound
	}
	if g.isRevokedLocked(node) {
		return ErrDelegationRevoked
	}
	if path != rootPath {
		parent := g.groups[node.parent]
		if parent == nil {
			return ErrGroupNotFound
		}
		for _, controller := range requested {
			if _, enabled := parent.controllers[controller]; !enabled {
				return ErrControllerUnavailable
			}
		}
	}

	for _, controller := range requested {
		node.controllers[controller] = struct{}{}
	}
	return nil
}

// ControllerSet returns the enabled controllers of one group in sorted order.
func (g *CgroupDelegationGuard) ControllerSet(path string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.groups[path]
	if !exists {
		return nil, ErrGroupNotFound
	}
	return sortedStringSet(node.controllers), nil
}

// MigrateProcess moves one process into the target control group.
func (g *CgroupDelegationGuard) MigrateProcess(pid int, path string) error {
	if pid <= 0 {
		return ErrInvalidProcess
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	target, exists := g.groups[path]
	if !exists {
		return ErrGroupNotFound
	}
	if g.isRevokedLocked(target) {
		return ErrDelegationRevoked
	}

	if oldPath, owned := g.processOwners[pid]; owned {
		if oldPath == path {
			return nil
		}
		if oldGroup := g.groups[oldPath]; oldGroup != nil {
			delete(oldGroup.processes, pid)
		}
	}

	target.processes[pid] = struct{}{}
	g.processOwners[pid] = path
	return nil
}

// ProcessCount returns the number of processes owned by one group.
func (g *CgroupDelegationGuard) ProcessCount(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.groups[path]
	if !exists {
		return -1
	}
	return len(node.processes)
}

// Delegate marks one subtree as delegated and returns its lease.
func (g *CgroupDelegationGuard) Delegate(path, holder string) (DelegationLease, error) {
	if strings.TrimSpace(holder) == "" {
		return DelegationLease{}, ErrInvalidHolder
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.groups[path]
	if !exists {
		return DelegationLease{}, ErrGroupNotFound
	}
	if node.delegated && !node.revoked {
		return DelegationLease{}, ErrAlreadyDelegated
	}
	if g.ancestorRevokedLocked(node) {
		return DelegationLease{}, ErrDelegationRevoked
	}

	depth := g.delegationDepthLocked(node)
	if depth > g.cfg.MaxDelegationDepth {
		return DelegationLease{}, ErrDepthLimit
	}

	generation := uint64(1)
	if node.generation > 0 {
		generation = node.generation + 1
	}
	leaseID := fmt.Sprintf("lease-%d", leaseIDCounter.Add(1))

	node.delegated = true
	node.revoked = false
	node.holder = holder
	node.depth = depth
	node.generation = generation
	node.leaseID = leaseID

	return DelegationLease{
		LeaseID:    leaseID,
		Root:       path,
		Holder:     holder,
		Depth:      depth,
		Generation: generation,
	}, nil
}

// RevokeDelegation revokes the subtree delegation and returns affected leases.
func (g *CgroupDelegationGuard) RevokeDelegation(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	root, exists := g.groups[path]
	if !exists {
		return 0
	}

	revokedLeases := 0
	for _, node := range g.subtreeLocked(root) {
		if node.delegated && !node.revoked {
			node.revoked = true
			revokedLeases++
		}
	}
	return revokedLeases
}

// GroupInfo returns the read view of one control group.
func (g *CgroupDelegationGuard) GroupInfo(path string) (GroupInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.groups[path]
	if !exists {
		return GroupInfo{}, false
	}

	return GroupInfo{
		Path:             node.path,
		Parent:           node.parent,
		Controllers:      sortedStringSet(node.controllers),
		Processes:        len(node.processes),
		Delegated:        node.delegated,
		DelegationHolder: node.holder,
		DelegationDepth:  node.depth,
		Generation:       node.generation,
		Revoked:          g.isRevokedLocked(node),
	}, true
}

// Snapshot exports the whole tree, process placement and delegation state.
func (g *CgroupDelegationGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	paths := make([]string, 0, len(g.groups))
	for path := range g.groups {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	snapshot := snapshotFile{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Groups:  make([]groupSnapshot, 0, len(paths)),
	}
	for _, path := range paths {
		node := g.groups[path]
		snapshot.Groups = append(snapshot.Groups, groupSnapshot{
			Path:             node.path,
			Parent:           node.parent,
			Controllers:      sortedStringSet(node.controllers),
			Processes:        sortedIntSet(node.processes),
			Delegated:        node.delegated,
			DelegationHolder: node.holder,
			DelegationDepth:  node.depth,
			Generation:       node.generation,
			Revoked:          node.revoked,
			LeaseID:          node.leaseID,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole tree from a snapshot.
func (g *CgroupDelegationGuard) Restore(data []byte) error {
	nodes, processOwners, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	for _, node := range nodes {
		if len(node.children) > g.cfg.MaxChildrenPerGroup {
			return ErrBadSnapshot
		}
		if node.delegated {
			expectedDepth := 1
			for parentPath := node.parent; parentPath != ""; {
				parent := nodes[parentPath]
				if parent.delegated {
					expectedDepth = parent.depth + 1
					break
				}
				parentPath = parent.parent
			}
			if node.depth != expectedDepth {
				return ErrBadSnapshot
			}
			if g.cfg.MaxDelegationDepth > 0 && node.depth > g.cfg.MaxDelegationDepth {
				return ErrBadSnapshot
			}
		}
	}

	g.groups = nodes
	g.processOwners = processOwners
	return nil
}

func newGroupNode(path, parent string) *groupNode {
	return &groupNode{
		path:        path,
		parent:      parent,
		name:        groupName(path),
		children:    make(map[string]struct{}),
		controllers: make(map[string]struct{}),
		processes:   make(map[int]struct{}),
	}
}

func groupName(path string) string {
	if path == rootPath {
		return rootPath
	}
	return path[strings.LastIndex(path, "/")+1:]
}

func canonicalPath(path string) (string, bool) {
	if path == rootPath {
		return rootPath, true
	}
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") {
		return "", false
	}
	for _, segment := range strings.Split(path[1:], "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", false
		}
	}
	return path, true
}

func directChildTarget(path, parent string) (string, string, string, bool) {
	canonicalPathValue, pathValid := canonicalPath(path)
	canonicalParentValue, parentValid := canonicalPath(parent)
	if !pathValid || !parentValid {
		return "", "", "", false
	}
	name, direct := directChildName(canonicalPathValue, canonicalParentValue)
	return canonicalPathValue, canonicalParentValue, name, direct
}

func directChildName(path, parent string) (string, bool) {
	if parent == rootPath {
		if path == rootPath {
			return "", false
		}
		name := strings.TrimPrefix(path, rootPath)
		return name, name != "" && !strings.Contains(name, "/")
	}
	prefix := parent + "/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	name := strings.TrimPrefix(path, prefix)
	return name, name != "" && !strings.Contains(name, "/")
}

func sortedStringSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func sortedIntSet(values map[int]struct{}) []int {
	result := make([]int, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Ints(result)
	return result
}

func (g *CgroupDelegationGuard) isRevokedLocked(node *groupNode) bool {
	for current := node; current != nil; {
		if current.revoked {
			return true
		}
		if current.parent == "" {
			break
		}
		current = g.groups[current.parent]
	}
	return false
}

func (g *CgroupDelegationGuard) ancestorRevokedLocked(node *groupNode) bool {
	for parentPath := node.parent; parentPath != ""; {
		parent := g.groups[parentPath]
		if parent == nil {
			return false
		}
		if parent.revoked {
			return true
		}
		parentPath = parent.parent
	}
	return false
}

func (g *CgroupDelegationGuard) delegationDepthLocked(node *groupNode) int {
	depth := 1
	for parentPath := node.parent; parentPath != ""; {
		parent := g.groups[parentPath]
		if parent == nil {
			break
		}
		if parent.delegated {
			return parent.depth + 1
		}
		parentPath = parent.parent
	}
	return depth
}

func (g *CgroupDelegationGuard) subtreeLocked(root *groupNode) []*groupNode {
	result := make([]*groupNode, 0, len(g.groups))
	queue := []*groupNode{root}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		result = append(result, current)
		for childPath := range current.children {
			if child, exists := g.groups[childPath]; exists {
				queue = append(queue, child)
			}
		}
	}
	return result
}

func decodeSnapshot(data []byte) (map[string]*groupNode, map[int]string, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil, ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, nil, ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion || len(snapshot.Groups) == 0 {
		return nil, nil, ErrBadSnapshot
	}

	nodes := make(map[string]*groupNode, len(snapshot.Groups))
	processOwners := make(map[int]string)

	for index := range snapshot.Groups {
		item := snapshot.Groups[index]
		path, valid := canonicalPath(item.Path)
		if !valid || path != item.Path {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := nodes[path]; exists {
			return nil, nil, ErrBadSnapshot
		}

		parent := item.Parent
		if path == rootPath {
			if parent != "" && parent != rootPath {
				return nil, nil, ErrBadSnapshot
			}
			parent = ""
		} else {
			canonicalParent, parentValid := canonicalPath(parent)
			if !parentValid {
				return nil, nil, ErrBadSnapshot
			}
			if _, direct := directChildName(path, canonicalParent); !direct {
				return nil, nil, ErrBadSnapshot
			}
			parent = canonicalParent
		}

		node := newGroupNode(path, parent)
		node.delegated = item.Delegated
		node.revoked = item.Revoked
		node.holder = item.DelegationHolder
		node.depth = item.DelegationDepth
		node.generation = item.Generation
		node.leaseID = item.LeaseID

		for _, controller := range item.Controllers {
			if controller == "" {
				return nil, nil, ErrBadSnapshot
			}
			node.controllers[controller] = struct{}{}
		}
		for _, pid := range item.Processes {
			if pid <= 0 {
				return nil, nil, ErrBadSnapshot
			}
			if owner, exists := processOwners[pid]; exists && owner != path {
				return nil, nil, ErrBadSnapshot
			}
			processOwners[pid] = path
			node.processes[pid] = struct{}{}
		}
		if node.delegated && (strings.TrimSpace(node.holder) == "" || node.depth <= 0 || node.generation == 0) {
			return nil, nil, ErrBadSnapshot
		}

		nodes[path] = node
	}

	if _, exists := nodes[rootPath]; !exists {
		return nil, nil, ErrBadSnapshot
	}
	for path, node := range nodes {
		if path == rootPath {
			continue
		}
		parent, exists := nodes[node.parent]
		if !exists {
			return nil, nil, ErrBadSnapshot
		}
		parent.children[path] = struct{}{}
	}

	return nodes, processOwners, nil
}
