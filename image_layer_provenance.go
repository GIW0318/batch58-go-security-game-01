package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

type packageRecord struct {
	Name       string
	Version    string
	Path       string
	LayerID    string
	LayerIndex int
	Status     string
}

// LayerProvenance owns the ordered layer stack and the resolved package index.
type LayerProvenance struct {
	cfg      ProvenanceConfig
	mu       sync.Mutex
	layers   []LayerManifest
	layerIDs map[string]struct{}
	digests  map[string]struct{}
	packages map[string]packageRecord
}

// NewLayerProvenance builds an empty provenance index with the given limits.
func NewLayerProvenance(cfg ProvenanceConfig) *LayerProvenance {
	return &LayerProvenance{
		cfg:      cfg,
		layerIDs: make(map[string]struct{}),
		digests:  make(map[string]struct{}),
		packages: make(map[string]packageRecord),
	}
}

// Config returns the limits the index was built with.
func (p *LayerProvenance) Config() ProvenanceConfig {
	return p.cfg
}

// AddLayer validates one manifest, applies it atomically and reports the result.
func (p *LayerProvenance) AddLayer(m LayerManifest) (LayerReport, error) {
	manifest := provenanceCloneManifest(m)
	if err := provenanceValidateManifest(manifest); err != nil {
		return LayerReport{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureRegistries()

	if _, exists := p.layerIDs[manifest.LayerID]; exists {
		return LayerReport{}, ErrLayerExists
	}
	if _, exists := p.digests[manifest.Digest]; exists {
		return LayerReport{}, ErrDigestReuse
	}
	if len(p.layers) >= p.cfg.MaxLayers {
		return LayerReport{}, ErrLayerBudget
	}
	if len(manifest.Entries) > p.cfg.MaxEntriesPerLayer {
		return LayerReport{}, ErrEntryBudget
	}

	nextIndex := len(p.layers)
	work := make(map[string]packageRecord, len(p.packages))
	for name, record := range p.packages {
		work[name] = record
	}
	provenanceApplyLayer(work, manifest, nextIndex)
	if len(work) > p.cfg.MaxTrackedPackages {
		return LayerReport{}, ErrEntryBudget
	}

	visible, hidden := provenanceCounts(work)
	p.packages = work
	p.layers = append(p.layers, manifest)
	p.layerIDs[manifest.LayerID] = struct{}{}
	p.digests[manifest.Digest] = struct{}{}
	return LayerReport{
		LayerID: manifest.LayerID,
		Index:   nextIndex,
		Visible: visible,
		Hidden:  hidden,
	}, nil
}

// Resolve returns the visible entry of one package name.
func (p *LayerProvenance) Resolve(name string) (ResolvedPackage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.packages[name]
	if !ok || record.Status != PackageVisible {
		return ResolvedPackage{}, false
	}
	return ResolvedPackage{
		Name:       record.Name,
		Version:    record.Version,
		Path:       record.Path,
		LayerID:    record.LayerID,
		LayerIndex: record.LayerIndex,
		Status:     record.Status,
	}, true
}

// Attribute returns the latest record of one package name, visible or removed.
func (p *LayerProvenance) Attribute(name string) (Attribution, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.packages[name]
	if !ok {
		return Attribution{}, false
	}
	return Attribution{
		Name:       record.Name,
		LayerID:    record.LayerID,
		LayerIndex: record.LayerIndex,
		Status:     record.Status,
	}, true
}

// VisiblePackages returns every visible package ordered by name.
func (p *LayerProvenance) VisiblePackages() []ResolvedPackage {
	p.mu.Lock()
	defer p.mu.Unlock()

	packages := make([]ResolvedPackage, 0, len(p.packages))
	for _, record := range p.packages {
		if record.Status != PackageVisible {
			continue
		}
		packages = append(packages, ResolvedPackage{
			Name:       record.Name,
			Version:    record.Version,
			Path:       record.Path,
			LayerID:    record.LayerID,
			LayerIndex: record.LayerIndex,
			Status:     record.Status,
		})
	}
	sort.Slice(packages, func(i, j int) bool { return packages[i].Name < packages[j].Name })
	return packages
}

// Audit answers whether one visible package has a listed bad version.
func (p *LayerProvenance) Audit(name string, badVersions []string) (AuditFinding, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.packages[name]
	if !ok || record.Status != PackageVisible {
		return AuditFinding{}, false
	}
	finding := AuditFinding{
		Name:    record.Name,
		Version: record.Version,
		LayerID: record.LayerID,
	}
	for _, version := range badVersions {
		if record.Version == version {
			finding.BadVersion = true
			break
		}
	}
	return finding, true
}

// Tombstones returns the sorted names currently hidden by a removal or an opaque marker.
func (p *LayerProvenance) Tombstones() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return provenanceTombstoneNames(p.packages)
}

// LayerCount returns the number of applied layers.
func (p *LayerProvenance) LayerCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.layers)
}

// PackageCount returns the number of visible packages.
func (p *LayerProvenance) PackageCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	visible, _ := provenanceCounts(p.packages)
	return visible
}

const provenanceSnapshotVersion = 1

type provenanceSnapshot struct {
	Version    int               `json:"version"`
	Layers     []LayerManifest   `json:"layers"`
	Digests    []string          `json:"digests"`
	Packages   []snapshotPackage `json:"packages"`
	Tombstones []string          `json:"tombstones"`
}

type snapshotPackage struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Path       string `json:"path"`
	LayerID    string `json:"layer_id"`
	LayerIndex int    `json:"layer_index"`
	Status     string `json:"status"`
}

// Snapshot exports the layer stack, the digest registry and the resolved index.
func (p *LayerProvenance) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	layers := make([]LayerManifest, len(p.layers))
	for i, manifest := range p.layers {
		layers[i] = provenanceCloneManifest(manifest)
	}

	packages := make([]snapshotPackage, 0, len(p.packages))
	for _, record := range p.packages {
		packages = append(packages, snapshotPackage{
			Name:       record.Name,
			Version:    record.Version,
			Path:       record.Path,
			LayerID:    record.LayerID,
			LayerIndex: record.LayerIndex,
			Status:     record.Status,
		})
	}
	sort.Slice(packages, func(i, j int) bool { return packages[i].Name < packages[j].Name })

	state := provenanceSnapshot{
		Version:    provenanceSnapshotVersion,
		Layers:     layers,
		Digests:    provenanceSortedSet(p.digests),
		Packages:   packages,
		Tombstones: provenanceTombstoneNames(p.packages),
	}
	return json.Marshal(state)
}

// Restore replaces the whole index from a snapshot.
func (p *LayerProvenance) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state provenanceSnapshot
	if err := decoder.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Version != provenanceSnapshotVersion ||
		state.Layers == nil || state.Digests == nil ||
		state.Packages == nil || state.Tombstones == nil {
		return ErrBadSnapshot
	}

	layers := make([]LayerManifest, len(state.Layers))
	layerIDs := make(map[string]struct{}, len(state.Layers))
	digests := make(map[string]struct{}, len(state.Layers))
	for i, manifest := range state.Layers {
		if err := provenanceValidateManifest(manifest); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := layerIDs[manifest.LayerID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := digests[manifest.Digest]; exists {
			return ErrBadSnapshot
		}
		layerIDs[manifest.LayerID] = struct{}{}
		digests[manifest.Digest] = struct{}{}
		layers[i] = provenanceCloneManifest(manifest)
	}

	if len(state.Digests) != len(digests) {
		return ErrBadSnapshot
	}
	seenDigests := make(map[string]struct{}, len(state.Digests))
	for _, digest := range state.Digests {
		if strings.TrimSpace(digest) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := seenDigests[digest]; duplicate {
			return ErrBadSnapshot
		}
		if _, registered := digests[digest]; !registered {
			return ErrBadSnapshot
		}
		seenDigests[digest] = struct{}{}
	}

	expected := make(map[string]packageRecord)
	for i, manifest := range layers {
		provenanceApplyLayer(expected, manifest, i)
	}

	given := make(map[string]packageRecord, len(state.Packages))
	for _, pkg := range state.Packages {
		if strings.TrimSpace(pkg.Name) == "" || pkg.Status != PackageVisible && pkg.Status != PackageRemoved {
			return ErrBadSnapshot
		}
		if _, duplicate := given[pkg.Name]; duplicate {
			return ErrBadSnapshot
		}
		given[pkg.Name] = packageRecord{
			Name:       pkg.Name,
			Version:    pkg.Version,
			Path:       pkg.Path,
			LayerID:    pkg.LayerID,
			LayerIndex: pkg.LayerIndex,
			Status:     pkg.Status,
		}
	}
	if len(given) != len(expected) {
		return ErrBadSnapshot
	}
	for name, want := range expected {
		got, ok := given[name]
		if !ok || got != want {
			return ErrBadSnapshot
		}
	}

	expectedTombstones := provenanceTombstoneNames(expected)
	givenTombstones := append([]string(nil), state.Tombstones...)
	sort.Strings(givenTombstones)
	if len(givenTombstones) != len(expectedTombstones) {
		return ErrBadSnapshot
	}
	for i, name := range expectedTombstones {
		if givenTombstones[i] != name {
			return ErrBadSnapshot
		}
	}

	p.layers = layers
	p.layerIDs = layerIDs
	p.digests = digests
	p.packages = expected
	return nil
}

func (p *LayerProvenance) ensureRegistries() {
	if p.layerIDs == nil {
		p.layerIDs = make(map[string]struct{})
	}
	if p.digests == nil {
		p.digests = make(map[string]struct{})
	}
	if p.packages == nil {
		p.packages = make(map[string]packageRecord)
	}
}

func provenanceCloneManifest(manifest LayerManifest) LayerManifest {
	return LayerManifest{
		LayerID: manifest.LayerID,
		Digest:  manifest.Digest,
		Entries: append([]LayerEntry(nil), manifest.Entries...),
	}
}

func provenanceValidateManifest(manifest LayerManifest) error {
	if strings.TrimSpace(manifest.LayerID) == "" || strings.TrimSpace(manifest.Digest) == "" {
		return ErrInvalidLayer
	}
	for _, entry := range manifest.Entries {
		switch entry.Action {
		case ActionAdd:
			if strings.TrimSpace(entry.Name) == "" ||
				strings.TrimSpace(entry.Version) == "" ||
				strings.TrimSpace(entry.Path) == "" {
				return ErrInvalidLayer
			}
		case ActionRemove:
			if strings.TrimSpace(entry.Name) == "" {
				return ErrInvalidLayer
			}
		case ActionOpaque:
			if strings.TrimSpace(entry.Path) == "" {
				return ErrInvalidLayer
			}
		default:
			return ErrInvalidLayer
		}
	}
	return nil
}

func provenanceApplyLayer(packages map[string]packageRecord, manifest LayerManifest, layerIndex int) {
	for _, entry := range manifest.Entries {
		switch entry.Action {
		case ActionAdd:
			packages[entry.Name] = packageRecord{
				Name:       entry.Name,
				Version:    entry.Version,
				Path:       entry.Path,
				LayerID:    manifest.LayerID,
				LayerIndex: layerIndex,
				Status:     PackageVisible,
			}
		case ActionRemove:
			packages[entry.Name] = packageRecord{
				Name:       entry.Name,
				LayerID:    manifest.LayerID,
				LayerIndex: layerIndex,
				Status:     PackageRemoved,
			}
		case ActionOpaque:
			for name, record := range packages {
				if record.Status != PackageVisible ||
					record.LayerIndex >= layerIndex ||
					!strings.HasPrefix(record.Path, entry.Path) {
					continue
				}
				packages[name] = packageRecord{
					Name:       record.Name,
					LayerID:    manifest.LayerID,
					LayerIndex: layerIndex,
					Status:     PackageRemoved,
				}
			}
		}
	}
}

func provenanceCounts(packages map[string]packageRecord) (visible, hidden int) {
	for _, record := range packages {
		switch record.Status {
		case PackageVisible:
			visible++
		case PackageRemoved:
			hidden++
		}
	}
	return visible, hidden
}

func provenanceTombstoneNames(packages map[string]packageRecord) []string {
	names := make([]string, 0)
	for _, record := range packages {
		if record.Status == PackageRemoved {
			names = append(names, record.Name)
		}
	}
	sort.Strings(names)
	return names
}

func provenanceSortedSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
