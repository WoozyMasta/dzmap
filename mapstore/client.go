// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package mapstore lists, downloads and opens DayZ map artifacts from an OCI registry.
// It shares a content-addressed user cache with the dzmap CLI.
package mapstore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/woozymasta/dzmap/internal/registry"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog/log"
)

const (
	// DefaultRegistry stores the application and its maps.
	DefaultRegistry = "ghcr.io/woozymasta/dzmap"

	// Auto keeps the installed raster selection and defaults to Both on first use.
	Auto = "auto"

	// Both selects all available raster layers.
	Both = "both"

	// Topographic selects terrain tiles.
	Topographic = "topographic"

	// Satellite selects satellite imagery.
	Satellite = "satellite"
)

// ProgressEvent reports a streamed layer transfer in bytes.
type ProgressEvent = registry.ProgressEvent

// Source identifies the original map repository or local OCI layout.
// Credentials and transport overrides are never persisted.
type Source struct {
	// Registry is an OCI repository without a tag or digest.
	Registry string `json:"registry,omitempty"`

	// Layout is the absolute directory of a local OCI image layout.
	Layout string `json:"layout,omitempty"`

	// Built marks a local build that must not be refreshed from a remote tag.
	Built bool `json:"built,omitempty"`
}

// Options configures a map client.
// By default, new maps come from the public repository
// and installed maps retain their original source.
type Options struct {
	// OnProgress receives synchronous transfer events. Concurrent pulls may call it concurrently.
	OnProgress func(ProgressEvent)

	// Registry overrides DefaultRegistry with a dedicated OCI repository.
	Registry string

	// Layout selects a local OCI image layout in place of a remote registry.
	Layout string

	// CacheDir selects an exact directory instead of the user cache.
	CacheDir string

	// AuthConfig restricts credential discovery to one Docker-compatible configuration.
	AuthConfig string

	// Datasets selects comma-separated dataset names, "all" or "none".
	// The zero value keeps a previous selection and installs all on first use.
	Datasets string

	// PlainHTTP enables anonymous HTTP for testing with a local registry.
	PlainHTTP bool
}

// Summary describes a published map without downloading its layer data.
type Summary struct {
	// Map tag.
	Name string `json:"name"`

	// Publisher's content revision.
	Revision string `json:"revision"`

	// Immutable manifest identity.
	Digest string `json:"digest"`

	// Compressed bytes per layer.
	Sizes map[string]int64 `json:"sizes,omitempty"`

	// Description is the human-readable OCI manifest description.
	Description string `json:"description,omitempty"`

	// SteamID preserves the full decimal application or Workshop ID.
	SteamID string `json:"steam_id,omitempty"`

	// SteamURL links to the Steam store or Workshop item.
	SteamURL string `json:"steam_url,omitempty"`

	// Layers lists raster and GeoJSON layer names.
	Layers []string `json:"layers"`

	// Size counts compressed bytes of unique blobs.
	Size int64 `json:"size"`

	// SideMeters is the game world side length, if advertised.
	SideMeters int `json:"side_m,omitempty"`

	// AreaKM2 includes both land and water.
	AreaKM2 float64 `json:"area_km2,omitempty"`
}

// Client shares registry authentication and a content-addressed cache across requests.
type Client struct {
	origin string              // Registry associated with repo.
	repo   registry.Repository // Last successfully opened transport.
	opts   Options             // Normalized settings shared across checks.
	mu     sync.Mutex          // Guards reuse and replacement of the most recent transport.
}

// New configures a client without creating directories or making network requests.
// With no explicit source, repository setup is deferred until the first request.
func New(opts Options) (*Client, error) {
	var err error

	opts.Datasets, err = datasetSelection(opts.Datasets)
	if err != nil {
		return nil, err
	}

	opts.CacheDir, err = CacheDir(opts.CacheDir)
	if err != nil {
		return nil, err
	}

	if opts.Layout != "" {
		if opts.Registry != "" {
			return nil, errors.New("use either a local layout or a registry")
		}

		opts.Layout, err = filepath.Abs(opts.Layout)
		if err != nil {
			return nil, err
		}
	}

	c := &Client{opts: opts}
	if opts.Registry != "" || opts.Layout != "" {
		if _, err := c.repository(c.source(nil)); err != nil {
			return nil, err
		}
	}

	return c, nil
}

// CacheDir resolves the explicit directory, DZMAP_CACHE_DIR or the OS user cache, in that order.
// Resolution does not write to the filesystem.
func CacheDir(dir string) (string, error) {
	dir = cmp.Or(dir, os.Getenv("DZMAP_CACHE_DIR"))
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}

		dir = filepath.Join(base, "dzmap")
	}

	return filepath.Abs(dir)
}

// List returns only map names, even when the repository also stores images.
func (c *Client) List(ctx context.Context) ([]string, error) {
	catalog, err := c.Catalog(ctx)
	names := make([]string, len(catalog))

	for i := range catalog {
		names[i] = catalog[i].Name
	}

	return names, err
}

// Catalog reads map summaries without fetching layers.
// Discovery skips unrelated images.
// Explicit requests report them as errors. Valid results survive failures.
func (c *Client) Catalog(ctx context.Context, names ...string) ([]Summary, error) {
	discover := len(names) == 0
	if discover {
		tags, err := c.tags(ctx)
		if err != nil {
			return nil, err
		}

		names = tags
	}

	const workers = 4

	rows := make([]Summary, len(names))
	failures := make([]error, len(names))

	var wg sync.WaitGroup

	for worker := range min(workers, len(names)) {
		wg.Go(func() {
			for i := worker; i < len(names) && ctx.Err() == nil; i += workers {
				info, err := c.Inspect(ctx, names[i])
				if err == nil {
					rows[i] = info
				} else if !discover || !errors.Is(err, registry.ErrNotMap) {
					failures[i] = fmt.Errorf("inspect %s: %w", names[i], err)
				}
			}
		})
	}

	wg.Wait()

	rows = slices.DeleteFunc(rows, func(row Summary) bool { return row.Name == "" })

	return rows, errors.Join(ctx.Err(), errors.Join(failures...))
}

// Inspect reads a tag and its manifest from the same source as List.
func (c *Client) Inspect(ctx context.Context, name string) (Summary, error) {
	if !ValidName(name) {
		return Summary{}, fmt.Errorf("invalid map name %q", name)
	}

	repo, err := c.repository(c.source(nil))
	if err != nil {
		return Summary{}, err
	}

	log.Ctx(ctx).Trace().
		Str("map", name).
		Msg("Inspecting map tag")

	desc, err := repo.Resolve(ctx, name)
	if err != nil {
		return Summary{}, err
	}

	m, _, err := registry.Manifest(ctx, repo, &desc)
	if err != nil {
		return Summary{}, err
	}

	return summarize(name, desc.Digest.String(), m, nil), nil
}

// Summary describes only the layers available in this installation.
func (s *Map) Summary() Summary {
	if s.manifest == nil {
		return Summary{Name: s.Name, Revision: s.Revision, Digest: s.Digest}
	}

	return summarize(s.Name, s.Digest, s.manifest, s.Layers)
}

// summarize counts shared blobs once, even when both rasters are identical.
func summarize(name, hash string, m *v1.Manifest, installed map[string]string) Summary {
	info := Summary{
		Name:        name,
		Digest:      hash,
		Revision:    m.Annotations[v1.AnnotationVersion],
		Description: m.Annotations[v1.AnnotationDescription],
		SteamID:     m.Annotations[registry.SteamID],
		Sizes:       make(map[string]int64),
	}

	if info.SteamID != "" {
		info.SteamURL = m.Annotations[v1.AnnotationURL]
	}

	if side, err := strconv.Atoi(m.Annotations[registry.SideMeters]); err == nil && side > 0 {
		info.SideMeters = side
		info.AreaKM2 = float64(side) * float64(side) / 1_000_000
	}

	seen := make(map[string]bool)

	for i := range m.Layers {
		d := &m.Layers[i]

		key, err := registry.LayerName(d)
		if err != nil || (installed != nil && installed[key] == "") {
			continue
		}

		info.Sizes[key] = d.Size
		info.Layers = append(info.Layers, key)

		if hash := d.Digest.String(); !seen[hash] {
			info.Size += d.Size
			seen[hash] = true
		}
	}

	return info
}

// tags lists candidate names before checking the type of each manifest.
func (c *Client) tags(ctx context.Context) ([]string, error) {
	source := c.source(nil)

	repo, err := c.repository(source)
	if err != nil {
		return nil, err
	}

	log.Ctx(ctx).Debug().
		Str("registry", source.Registry).
		Str("layout", source.Layout).
		Msg("Listing map tags")

	var names []string

	err = repo.Tags(ctx, "", func(tags []string) error {
		log.Ctx(ctx).Trace().
			Int("tags", len(tags)).
			Msg("Received tag page")

		for _, tag := range tags {
			if ValidName(tag) {
				names = append(names, tag)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	slices.Sort(names)

	return slices.Compact(names), nil
}

// source follows the installed map unless the caller chose a different origin.
func (c *Client) source(old *Map) Source {
	switch {
	case c.opts.Layout != "":
		return Source{Layout: c.opts.Layout}

	case c.opts.Registry != "":
		return Source{Registry: c.opts.Registry}

	case old != nil && !old.Source.Built:
		return old.Source

	default:
		return Source{Registry: DefaultRegistry}
	}
}

// repository reads a fresh local index or reuses the most recent remote transport.
func (c *Client) repository(source Source) (registry.Repository, error) {
	if source.Layout != "" {
		return registry.OpenLayout(source.Layout)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.origin == source.Registry && c.repo != nil {
		return c.repo, nil
	}

	repo, err := registry.New(source.Registry, c.opts.AuthConfig, c.opts.PlainHTTP)
	if err != nil {
		return nil, err
	}

	c.origin, c.repo = source.Registry, repo

	return repo, nil
}

// datasetSelection makes requests independent of name order and duplicate flags.
func datasetSelection(selection string) (string, error) {
	switch selection {
	case "", "all", "none":
		return selection, nil
	}

	names := strings.Split(selection, ",")
	for i, name := range names {
		name = strings.TrimSuffix(strings.TrimSpace(name), ".geojson")
		if !ValidGeoJSON(name+".geojson") || name == "all" || name == "none" {
			return "", fmt.Errorf("invalid dataset %q", name)
		}

		names[i] = name
	}

	slices.Sort(names)

	return strings.Join(slices.Compact(names), ","), nil
}

// valid requires exactly one persisted origin and a stable absolute layout path.
func (s Source) valid() bool {
	if s.Built {
		return s.Registry == "" && s.Layout == ""
	}

	if s.Layout != "" {
		return s.Registry == "" && filepath.IsAbs(s.Layout)
	}

	return s.Registry != ""
}
