// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/woozymasta/dzmap/internal/registry"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

var (
	// identifier keeps map and dataset names portable and independent of paths.
	identifier = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

	// revision limits build labels to portable characters.
	revision = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

	// checksum identifies a verified SHA-256 layer.
	checksum = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// LayerInfo describes one installed layer without exposing its build inputs.
type LayerInfo struct {
	// Provider is the stable identifier from the catalog.
	Provider string `json:"provider,omitempty"`

	// Name is the plain text credit for the layer.
	Name string `json:"name,omitempty"`

	// URL is the optional HTTPS link accompanying the credit.
	URL string `json:"url,omitempty"`

	// Version is the upstream release label, independent of the map revision.
	Version string `json:"version,omitempty"`

	// Zoom is the highest native zoom of a raster layer.
	Zoom int `json:"zoom,omitempty"`

	// TileSize is the pixel edge for a sliced image.
	TileSize int `json:"tile_size,omitempty"`
}

// Metadata is the public map contract in the OCI config blob.
// It deliberately excludes source URLs and loader-specific fields.
type Metadata struct {
	// Index is the optional position in the viewer.
	Index *int `json:"index,omitempty"`

	// LayerInfo is keyed by the same names as the installed blobs.
	LayerInfo map[string]LayerInfo `json:"layer_info,omitempty"`

	// Name is the canonical world name.
	Name string `json:"name"`

	// Revision identifies a published build of this map.
	Revision string `json:"revision"`

	// Aliases are additional names supported by the HTTP server.
	Aliases []string `json:"aliases,omitempty"`

	// ID identifies the corresponding application or workshop item.
	ID uint64 `json:"id,omitempty"`

	// Zoom is the highest native tile zoom.
	Zoom int `json:"zoom"`

	// Size is the world side length in meters.
	Size int `json:"size"`
}

// Map represents a pinned map revision in the local OCI layout.
type Map struct {
	dir      string       // Absolute store root.
	manifest *v1.Manifest // Only the selected layer descriptors.

	// Layers maps logical names to the hex SHA-256 of each installed blob.
	Layers map[string]string `json:"layers"`

	// Source identifies the original installation for subsequent updates.
	Source Source `json:"source"`

	// Digest identifies the remote manifest at installation time.
	Digest string `json:"digest"`

	// Filter records the requested tile layer or both.
	Filter string `json:"filter"`

	// Datasets records the requested vector subset. An empty value selects all.
	Datasets string `json:"datasets,omitempty"`

	// Metadata describes the installed revision.
	Metadata
}

// ValidName reports whether a name is safe as a single path component.
func ValidName(name string) bool {
	return identifier.MatchString(name) &&
		filepath.IsLocal(name) &&
		name != "all" &&
		name != "vanilla" &&
		name != "latest"
}

// ValidGeoJSON restricts datasets to named files in the map root.
func ValidGeoJSON(name string) bool {
	return registry.ValidGeoJSON(name)
}

// Validate checks metadata before publication or activation.
func (m *Metadata) Validate() error {
	if !ValidName(m.Name) ||
		!revision.MatchString(m.Revision) ||
		m.Revision == "latest" ||
		m.Zoom < 0 ||
		m.Zoom > 30 ||
		m.Size < 0 {
		return fmt.Errorf("invalid map metadata for %q", m.Name)
	}

	for _, alias := range m.Aliases {
		if !ValidName(alias) {
			return fmt.Errorf("invalid alias %q", alias)
		}
	}

	return nil
}

// Path returns the absolute OCI blob path, or an empty string if not installed.
func (s *Map) Path(layer string) string {
	hash := s.Layers[layer]
	if s.dir == "" || !checksum.MatchString(hash) {
		return ""
	}

	return filepath.Join(s.dir, "blobs", "sha256", hash)
}

// InstalledNames lists active map names in lexical order without reading their records.
func InstalledNames(cacheDir string) ([]string, error) {
	root, err := CacheDir(cacheDir)
	if err != nil {
		return nil, err
	}

	layout, err := registry.Store(root).Snapshot()
	if err != nil {
		return nil, err
	}

	var names []string

	for i := range layout.Index.Manifests {
		name := layout.Index.Manifests[i].Annotations[v1.AnnotationRefName]
		if ValidName(name) {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return names, nil
}

// Installed returns readable records together with any per-map errors.
// A nil result indicates that the cache itself could not be listed.
func Installed(cacheDir string) (map[string]*Map, error) {
	root, err := CacheDir(cacheDir)
	if err != nil {
		return nil, err
	}

	layout, err := registry.Store(root).Snapshot()
	if err != nil {
		return nil, err
	}

	installed := make(map[string]*Map, len(layout.Index.Manifests))

	var failures []error

	for i := range layout.Index.Manifests {
		d := &layout.Index.Manifests[i]
		name := d.Annotations[v1.AnnotationRefName]

		if !ValidName(name) {
			continue
		}

		m, err := openMap(root, layout, name, d)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))

			continue
		}

		installed[name] = m
	}

	return installed, errors.Join(failures...)
}

// Open reopens a cached map without any registry access.
// A missing map returns an error matching os.ErrNotExist.
func Open(cacheDir, name string) (*Map, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("invalid map name %q", name)
	}

	root, err := CacheDir(cacheDir)
	if err != nil {
		return nil, err
	}

	layout, err := registry.OpenLayout(root)
	if err != nil {
		return nil, err
	}

	i := layout.Find(name)
	if i < 0 {
		return nil, os.ErrNotExist
	}

	return openMap(root, layout, name, &layout.Index.Manifests[i])
}

// openMap validates one descriptor from the caller's index snapshot.
func openMap(root string, layout *registry.Layout, name string, d *v1.Descriptor) (*Map, error) {
	a := d.Annotations
	s := &Map{
		dir:      root,
		Filter:   cmp.Or(a[filterKey], Both),
		Datasets: a[datasetsKey],
		Digest:   cmp.Or(a[registry.Upstream], d.Digest.String()),
		Source:   Source{Registry: a[registryKey], Layout: a[layoutKey]},
	}
	s.Source.Built = s.Source.Registry == "" && s.Source.Layout == ""
	datasets, err := datasetSelection(s.Datasets)

	if err != nil || datasets != s.Datasets || !s.Source.valid() ||
		(s.Filter != Both && s.Filter != Topographic && s.Filter != Satellite) ||
		!strings.HasPrefix(s.Digest, "sha256:") || !checksum.MatchString(strings.TrimPrefix(s.Digest, "sha256:")) {
		return nil, ErrInvalidRecord
	}

	ctx := context.Background()

	m, _, err := registry.Manifest(ctx, layout, d)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRecord, err)
	}

	if _, err := registry.ReadJSON(ctx, layout, &m.Config, registry.ConfigType, &s.Metadata); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRecord, err)
	}

	if s.Name != name || s.Validate() != nil {
		return nil, ErrInvalidRecord
	}

	s.selectLayers(m)

	return s, nil
}

// Ready reports whether all selected OCI blobs are present and intact.
func (s *Map) Ready() bool { return s.Verify() == nil }

// Verify checks the selected blobs against the digests pinned in the manifest.
func (s *Map) Verify() error {
	if s.manifest == nil {
		return ErrInvalidRecord
	}

	for i := range s.manifest.Layers {
		d := &s.manifest.Layers[i]
		if !registry.Store(s.dir).Verified(d) {
			return fmt.Errorf("missing or corrupt blob %s", d.Digest)
		}
	}

	return nil
}

// selectLayers keeps the displayed credits and zoom consistent with a partial pull.
func (s *Map) selectLayers(m *v1.Manifest) {
	s.manifest = m
	s.Layers = make(map[string]string, len(m.Layers))

	for i := range m.Layers {
		d := &m.Layers[i]
		key, _ := registry.LayerName(d)
		s.Layers[key] = d.Digest.Encoded()
	}

	for key := range s.LayerInfo {
		if s.Layers[key] == "" {
			delete(s.LayerInfo, key)
		}
	}

	if zoom := s.LayerInfo[s.Filter].Zoom; s.Filter != Both && zoom > 0 {
		s.Zoom = zoom
	}
}
