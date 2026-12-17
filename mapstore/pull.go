// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/woozymasta/dzmap/internal/registry"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog/log"
	"oras.land/oras-go/v2/content"
)

const (
	// registryKey keeps the original repository for refreshes.
	registryKey = "io.dzmap.registry"
	// layoutKey records an explicit local source for library callers.
	layoutKey = "io.dzmap.layout"
	// filterKey retains a partial raster selection across updates.
	filterKey = "io.dzmap.filter"
	// datasetsKey retains a GeoJSON subset across updates.
	datasetsKey = "io.dzmap.datasets"
)

// Plan describes a pinned manifest and the exact missing layers.
// Use Apply to install the checked revision without resolving its tag again.
type Plan struct {
	repo    registry.Repository // Repository pinned by Check.
	client  *Client             // Owner of the cache and registry.
	state   *Map                // Proposed installation.
	raw     []byte              // Exact selected manifest.
	config  []byte              // Original OCI configuration.
	missing []v1.Descriptor     // Selected blobs that were not cached.
	current bool                // Matching digest and complete selection.
}

// Current reports whether the requested selection is ready in the local cache.
func (p *Plan) Current() bool { return p.current }

// Digest identifies the exact manifest that Apply will install.
func (p *Plan) Digest() string { return p.state.Digest }

// Metadata returns a copy of the selected map's viewer metadata before download.
func (p *Plan) Metadata() Metadata {
	m := p.state.Metadata
	m.LayerInfo = maps.Clone(m.LayerInfo)
	m.Aliases = slices.Clone(m.Aliases)

	if m.Index != nil {
		m.Index = new(*m.Index)
	}

	return m
}

// DownloadSize returns the missing blob count and compressed payload bytes.
func (p *Plan) DownloadSize() (int, int64) {
	var size int64

	for i := range p.missing {
		size += p.missing[i].Size
	}

	return len(p.missing), size
}

// Pull installs or refreshes one map.
//
// Pass Auto, Both, Topographic or Satellite.
// An empty selection is equivalent to Auto.
func (c *Client) Pull(ctx context.Context, name, filter string) (*Map, error) {
	p, err := c.Check(ctx, name, filter)
	if err != nil {
		return nil, err
	}

	return p.Apply(ctx)
}

// Check resolves the tag once without modifying the cache.
//
// An unchanged installation only needs a manifest HEAD request.
// Auto or an empty filter preserves the previous selection. Without an explicit
// registry or layout, existing maps follow their original source.
func (c *Client) Check(ctx context.Context, name, filter string) (*Plan, error) {
	old, err := Open(c.opts.CacheDir, name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// Never guess the origin of a broken record. An explicit source can repair it.
		if (c.opts.Registry == "" && c.opts.Layout == "") || !errors.Is(err, ErrInvalidRecord) {
			return nil, err
		}
	}

	if filter == "" || filter == Auto {
		filter = Both
		if old != nil {
			filter = old.Filter
		}
	}

	if filter != Both && filter != Topographic && filter != Satellite {
		return nil, errors.New("invalid layer selection")
	}

	source := c.source(old)

	repo, err := c.repository(source)
	if err != nil {
		return nil, err
	}

	logger := log.Ctx(ctx).With().Str("map", name).Logger()

	logger.Debug().
		Str("registry", source.Registry).
		Str("layout", source.Layout).
		Bool("installed", old != nil).
		Str("layers", filter).
		Msg("Resolving map tag")

	desc, err := repo.Resolve(ctx, name)
	if err != nil {
		return nil, err
	}

	datasets := c.opts.Datasets
	if datasets == "" && old != nil {
		datasets = old.Datasets
	}

	if datasets == "all" {
		datasets = ""
	}

	state := &Map{
		Datasets: datasets,
		dir:      c.opts.CacheDir,
		Source:   source,
		Digest:   desc.Digest.String(),
		Filter:   filter,
	}
	logger.Debug().
		Str("digest", state.Digest).
		Str("datasets", datasets).
		Msg("Resolved map manifest")

	if old != nil {
		matches := old.Source == state.Source &&
			old.Digest == state.Digest &&
			old.Filter == filter &&
			old.Datasets == datasets

		logger.Debug().
			Str("installed_digest", old.Digest).
			Bool("source_changed", old.Source != state.Source).
			Bool("selection_changed", old.Filter != filter || old.Datasets != datasets).
			Msg("Compared installed map")

		if matches {
			if old.Ready() {
				logger.Debug().Msg("Installed map matches manifest and selection")

				return &Plan{client: c, state: old, current: true}, nil
			}

			logger.Debug().Msg("Installed map is incomplete, checking blobs for repair")
		}
	}

	m, raw, err := registry.Manifest(ctx, repo, &desc)
	if err != nil {
		return nil, err
	}

	cfg, err := registry.ReadJSON(
		ctx, repo, &m.Config, registry.ConfigType, &state.Metadata,
	)
	if err != nil {
		return nil, err
	}

	if err := state.Validate(); err != nil {
		return nil, err
	}

	if state.Name != name {
		return nil, errors.New("map name does not match the requested tag")
	}

	p := &Plan{client: c, repo: repo, state: state, config: cfg, raw: raw}
	planned := make(map[string]bool)
	selected := strings.Split(datasets, ",")
	layers := make([]v1.Descriptor, 0, len(m.Layers))

	for i := range m.Layers {
		d := &m.Layers[i]

		key, err := registry.LayerName(d)
		if err != nil {
			return nil, err
		}

		if d.MediaType == registry.TileType && filter != Both && filter != key {
			logger.Trace().
				Str("layer", key).
				Msg("Excluded raster by selection")

			continue
		}

		if d.MediaType == registry.GeoType && datasets != "" &&
			(datasets == "none" || !slices.Contains(selected, strings.TrimSuffix(key, ".geojson"))) {
			logger.Trace().
				Str("layer", key).
				Msg("Excluded dataset by selection")

			continue
		}

		hash := d.Digest.Encoded()
		layers = append(layers, *d)

		duplicate := planned[hash]
		planned[hash] = true
		cached := !duplicate && registry.Store(state.dir).Verified(d)

		logger.Trace().
			Str("layer", key).
			Str("digest", d.Digest.String()).
			Int64("bytes", d.Size).
			Bool("cached", cached).
			Bool("already_planned", duplicate).
			Msg("Checked layer blob")

		if !duplicate && !cached {
			p.missing = append(p.missing, *d)
		}
	}

	if len(layers) != len(m.Layers) {
		m.Layers = layers

		p.raw, err = json.Marshal(m)
		if err != nil {
			return nil, err
		}
	}

	state.selectLayers(m)

	if state.Layers[Topographic] == "" && state.Layers[Satellite] == "" {
		return nil, fmt.Errorf("no matching tile layer for %q", filter)
	}

	count, size := p.DownloadSize()

	logger.Debug().
		Int("selected_layers", len(state.Layers)).
		Int("missing_blobs", count).
		Int64("download_bytes", size).
		Msg("Prepared installation plan")

	return p, nil
}

// Apply downloads only the blobs in a checked plan, then switches the active map.
func (p *Plan) Apply(ctx context.Context) (*Map, error) {
	if p.current {
		return p.state, nil
	}

	s := p.state
	store := registry.Store(s.dir)
	unlock, err := store.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()

	// Recheck under the store lock: other jobs may have added or removed blobs.
	var missing []v1.Descriptor

	for i := range s.manifest.Layers {
		d := &s.manifest.Layers[i]
		if !store.Verified(d) {
			missing = append(missing, *d)
		}
	}

	if err := store.Download(
		ctx, p.repo, s.Name, missing, p.client.opts.OnProgress,
	); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := store.Save(&s.manifest.Config, p.config); err != nil {
		return nil, err
	}

	desc := content.NewDescriptorFromBytes(v1.MediaTypeImageManifest, p.raw)
	if err := store.Save(&desc, p.raw); err != nil {
		return nil, err
	}

	// Keep origin and selection local even when publishing the exact same bytes.
	desc.Annotations = map[string]string{
		registryKey: s.Source.Registry,
		layoutKey:   s.Source.Layout,
		filterKey:   s.Filter,
		datasetsKey: s.Datasets,
	}
	if desc.Digest.String() != s.Digest {
		desc.Annotations[registry.Upstream] = s.Digest
	}

	if _, err := store.Tag(s.Name, desc); err != nil {
		return nil, err
	}

	log.Ctx(ctx).Debug().
		Str("map", s.Name).
		Str("digest", s.Digest).
		Msg("Activated map revision")

	return s, nil
}
