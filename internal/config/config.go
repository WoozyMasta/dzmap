// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package config resolves the declarative map catalog into independent layer inputs.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/woozymasta/dzmap/internal/geo"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/woozymasta/jamle"
	"go.yaml.in/yaml/v3"
)

// Config is the shared YAML and JSON catalog. Load resolves inherited settings once.
type Config struct {
	// Providers indexes source definitions by their local identifiers.
	Providers map[string]Provider `json:"providers,omitempty"`

	// Maps preserves declaration order, including disabled maps.
	Maps []Map `json:"maps"`

	// Defaults supplies settings omitted from individual maps.
	Defaults Defaults `json:"defaults,omitzero"`

	// Schema selects the catalog contract.
	Schema int `json:"schema"`
}

// Defaults applies to all maps unless overridden.
type Defaults struct {
	// Provider selects templates for versioned layers.
	Provider string `json:"provider,omitempty"`

	// Zoom is the highest native zoom to build.
	Zoom int `json:"zoom,omitempty" default:"6"`

	// TileSize sets the edge length when slicing a whole image.
	TileSize int `json:"tile_size,omitempty" default:"256"`
}

// Provider supplies presentation and URL data independently of discovery.
type Provider struct {
	// Datasets lists the output names for each multi-dataset template.
	Datasets map[string][]string `json:"datasets,omitempty"`

	// Templates maps layer names to URL patterns.
	Templates map[string]string `json:"templates,omitempty"`

	// Formats selects decoders for templated layers.
	Formats map[string]string `json:"formats,omitempty"`

	// Name is the plain text credit.
	Name string `json:"name"`

	// URL links to the provider's public page.
	URL string `json:"url,omitempty"`

	// Catalog opts into a supported discovery adapter.
	Catalog string `json:"catalog,omitempty"`

	// Ext supplies the default file extension without a leading dot.
	Ext string `json:"ext,omitempty"`

	// TMS inverts tile rows when using a {y} placeholder.
	TMS bool `json:"tms,omitempty"`
}

// Map holds a world's identity and its independently versioned layers.
type Map struct {
	// Index controls display order. Zero is distinct from an omitted index.
	Index *int `json:"index,omitempty"`

	// Enabled can exclude a map without removing its catalog entry.
	Enabled *bool `json:"enabled,omitempty"`

	// TMS overrides the provider's row convention.
	TMS *bool `json:"tms,omitempty"`

	// Layers maps raster or dataset names to source settings.
	Layers map[string]*Layer `json:"layers,omitempty"`

	// LayerInfo contains public metadata only, populated during resolution.
	LayerInfo map[string]mapstore.LayerInfo `json:"-"`

	// Name identifies the map in URLs and on disk.
	Name string `json:"name"`

	// Provider overrides the catalog default.
	Provider string `json:"provider,omitempty"`

	// Key is the provider's spelling of the map name.
	Key string `json:"key,omitempty"`

	// Ext overrides the provider's raster extension.
	Ext string `json:"ext,omitempty"`

	// Aliases are additional names accepted in map URLs.
	Aliases []string `json:"aliases,omitempty"`

	// ID identifies the Steam Workshop item or application.
	ID uint64 `json:"id,omitempty"`

	// ZoomLimit is the map default, then the maximum resolved raster zoom.
	ZoomLimit int `json:"zoom,omitempty"`

	// Size is the world side length in meters.
	Size int `json:"size,omitempty"`

	// TileSize sets the edge for slicing single images.
	TileSize int `json:"tile_size,omitempty"`

	// Pinned prevents discovery from updating the entire map.
	Pinned bool `json:"pinned,omitempty"`
}

// Layer accepts either a version string or an explicit source definition.
type Layer struct {
	// Bounds maps a vector source into the target game grid.
	Bounds *geo.Bounds `json:"bounds,omitempty"`

	// Enabled excludes this layer from builds when explicitly false.
	Enabled *bool `json:"enabled,omitempty"`

	// TMS overrides the map's tile row convention.
	TMS *bool `json:"tms,omitempty"`

	// Inline contains a complete GeoJSON FeatureCollection.
	Inline map[string]any `json:"inline,omitempty"`

	// Provider chooses templates or explicitly credits a direct source.
	Provider string `json:"provider,omitempty"`

	// Key replaces {map} for this layer only.
	Key string `json:"key,omitempty"`

	// Version replaces {version} in the selected template.
	Version string `json:"version,omitempty"`

	// Source is a direct URL or local path, or the expanded template after loading.
	Source string `json:"source,omitempty"`

	// Format selects the input decoder independently of the provider.
	Format string `json:"format,omitempty"`

	// Ext replaces {ext} without a leading dot.
	Ext string `json:"ext,omitempty"`

	// Datasets overrides the outputs of a shared vector source.
	Datasets []string `json:"datasets,omitempty"`

	// Zoom overrides the map's native zoom.
	Zoom int `json:"zoom,omitempty"`

	// TileSize controls single-image slicing.
	TileSize int `json:"tile_size,omitempty"`

	// Pinned keeps the current source during discovery.
	Pinned bool `json:"pinned,omitempty"`
}

// UnmarshalYAML preserves version labels such as "1.30" without numeric conversion.
// Custom YAML unmarshallers form an opaque boundary for Jamle.
// Decode the underlying fields with the same strictness and expansion as the catalog.
func (l *Layer) UnmarshalYAML(node *yaml.Node) error {
	short := node.Kind == yaml.ScalarNode && node.Tag == "!!str"
	if short && !strings.Contains(node.Value, "$") {
		l.Version = node.Value

		return nil
	}

	if !short && node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a quoted version or layer object", node.Line)
	}

	data, err := yaml.Marshal(node)
	if err != nil {
		return err
	}

	if short {
		return decode(data, &l.Version)
	}

	type fields Layer

	return decode(data, (*fields)(l))
}

// Disabled reports whether the map is explicitly excluded from processing.
func (m *Map) Disabled() bool { return m.Enabled != nil && !*m.Enabled }

// Load reads a YAML or JSON map configuration with the built-in defaults.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}

	return cfg, nil
}

// Parse validates the entire catalog before any build or crawler writes.
func Parse(data []byte) (*Config, error) {
	var cfg Config

	if err := decode(data, &cfg); err != nil {
		return nil, err
	}

	if err := cfg.resolve(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// decode rejects typos and never assigns environment variables.
func decode(data []byte, target any) error {
	opts := jamle.UnmarshalOptions{Strict: true, Assignment: jamle.AssignmentIgnore}

	return jamle.UnmarshalWithOptions(data, target, opts)
}
