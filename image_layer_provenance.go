package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported while resolving image layer provenance.
var (
	ErrInvalidLayer = errors.New("invalid layer manifest")
	ErrLayerExists  = errors.New("layer already applied")
	ErrLayerBudget  = errors.New("layer budget exhausted")
	ErrEntryBudget  = errors.New("entry budget exhausted")
	ErrDigestReuse  = errors.New("layer digest already applied")
	ErrBadSnapshot  = errors.New("malformed provenance snapshot")
)

// Entry actions understood by a layer manifest.
const (
	ActionAdd    = "add"
	ActionRemove = "remove"
	ActionOpaque = "opaque"
)

// Package visibility values returned by the provenance index.
const (
	PackageVisible = "visible"
	PackageRemoved = "removed"
)

// ProvenanceConfig carries the hard limits of the provenance index.
type ProvenanceConfig struct {
	MaxLayers          int
	MaxEntriesPerLayer int
	MaxTrackedPackages int
}

// LayerEntry is one package action inside a layer manifest.
type LayerEntry struct {
	Name    string
	Version string
	Path    string
	Action  string
}

// LayerManifest is one ordered image layer along with its identity.
type LayerManifest struct {
	LayerID string
	Digest  string
	Entries []LayerEntry
}

// LayerReport summarizes the effect of one applied layer.
type LayerReport struct {
	LayerID string
	Index   int
	Visible int
	Hidden  int
}

// ResolvedPackage is the winning entry of one package name.
type ResolvedPackage struct {
	Name       string
	Version    string
	Path       string
	LayerID    string
	LayerIndex int
	Status     string
}

// Attribution is the latest record of one package name, visible or removed.
type Attribution struct {
	Name       string
	LayerID    string
	LayerIndex int
	Status     string
}

// AuditFinding is the vulnerability audit answer for one visible package.
type AuditFinding struct {
	Name       string
	Version    string
	LayerID    string
	BadVersion bool
}

// LayerProvenance owns the ordered layer stack and the resolved package index.
type LayerProvenance struct {
	cfg ProvenanceConfig
	mu  sync.Mutex
}

// NewLayerProvenance builds an empty provenance index with the given limits.
func NewLayerProvenance(cfg ProvenanceConfig) *LayerProvenance {
	return &LayerProvenance{cfg: cfg}
}

// Config returns the limits the index was built with.
func (p *LayerProvenance) Config() ProvenanceConfig {
	return p.cfg
}

// AddLayer validates one manifest, applies it atomically and reports the result.
func (p *LayerProvenance) AddLayer(m LayerManifest) (LayerReport, error) {
	return LayerReport{}, errNotImplemented
}

// Resolve returns the visible entry of one package name.
func (p *LayerProvenance) Resolve(name string) (ResolvedPackage, bool) {
	return ResolvedPackage{}, false
}

// Attribute returns the latest record of one package name, visible or removed.
func (p *LayerProvenance) Attribute(name string) (Attribution, bool) {
	return Attribution{}, false
}

// VisiblePackages returns every visible package ordered by name.
func (p *LayerProvenance) VisiblePackages() []ResolvedPackage {
	return nil
}

// Audit answers whether one visible package has a listed bad version.
func (p *LayerProvenance) Audit(name string, badVersions []string) (AuditFinding, bool) {
	return AuditFinding{}, false
}

// Tombstones returns the sorted names currently hidden by a removal or an opaque marker.
func (p *LayerProvenance) Tombstones() []string {
	return nil
}

// LayerCount returns the number of applied layers.
func (p *LayerProvenance) LayerCount() int {
	return 0
}

// PackageCount returns the number of visible packages.
func (p *LayerProvenance) PackageCount() int {
	return 0
}

// Snapshot exports the layer stack, the digest registry and the resolved index.
func (p *LayerProvenance) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole index from a snapshot.
func (p *LayerProvenance) Restore(data []byte) error {
	return errNotImplemented
}
