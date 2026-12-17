// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package config

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/woozymasta/dzmap/mapstore"
)

// segment keeps catalog substitutions within a single URL component.
var segment = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

// resolve validates names and settings before allowing any upstream requests.
func (c *Config) resolve() error {
	if c.Schema != 2 {
		return fmt.Errorf("expected schema: 2, got %d", c.Schema)
	}

	d := c.Defaults
	if d.Zoom < 1 || d.Zoom > 8 || d.TileSize < 1 || d.TileSize > 4096 {
		return errors.New("invalid default zoom or tile size")
	}

	if _, ok := c.Providers[d.Provider]; d.Provider != "" && !ok {
		return fmt.Errorf("unknown default provider %q", d.Provider)
	}

	for id, p := range c.Providers {
		if !segment.MatchString(id) || strings.TrimSpace(p.Name) == "" {
			return fmt.Errorf("invalid provider %q", id)
		}

		if p.URL != "" {
			u, err := url.Parse(p.URL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
				return fmt.Errorf("provider %s requires an HTTPS credit URL", id)
			}
		}
	}

	seen := make(map[string]bool)

	for i := range c.Maps {
		w := &c.Maps[i]
		for _, name := range append(slices.Clone(w.Aliases), w.Name) {
			if seen[name] || !mapstore.ValidName(name) {
				return fmt.Errorf("invalid or duplicate map name or alias %q", name)
			}

			seen[name] = true
		}

		if w.Disabled() {
			continue
		}

		if err := c.resolveMap(w); err != nil {
			return fmt.Errorf("map %s: %w", w.Name, err)
		}
	}

	return nil
}

// resolveMap keeps disabled entries out of all runtime consumers.
// The crawler writes through the original syntax tree, where these entries still exist.
func (c *Config) resolveMap(w *Map) error {
	w.Provider = cmp.Or(w.Provider, c.Defaults.Provider)
	if _, ok := c.Providers[w.Provider]; w.Provider != "" && !ok {
		return fmt.Errorf("unknown provider %q", w.Provider)
	}

	if w.Size < 0 || w.ZoomLimit < 0 || w.ZoomLimit > 8 || w.TileSize < 0 || w.TileSize > 4096 {
		return errors.New("invalid size, zoom or tile size")
	}

	w.LayerInfo = make(map[string]mapstore.LayerInfo)

	// Explicit entries, including disabled ones, take precedence over shared inputs.
	explicit := maps.Clone(w.Layers)

	var maxZoom int

	for _, key := range slices.Sorted(maps.Keys(w.Layers)) {
		l := w.Layers[key]
		if l == nil {
			return fmt.Errorf("empty layer %q", key)
		}

		if l.Enabled != nil && !*l.Enabled {
			delete(w.Layers, key)

			continue
		}

		raster := key == mapstore.Topographic || key == mapstore.Satellite
		name := key

		if !raster {
			name += ".geojson"
			if !mapstore.ValidGeoJSON(name) {
				return fmt.Errorf("invalid dataset %q", key)
			}
		}

		if l.Bounds != nil {
			if err := l.Bounds.Validate(); err != nil || w.Size <= 0 {
				return fmt.Errorf("layer %s requires valid bounds and a positive map size", key)
			}
		}

		if err := c.resolveLayer(w, key, l, raster); err != nil {
			return fmt.Errorf("layer %s: %w", key, err)
		}

		p := c.Providers[l.Provider]
		info := mapstore.LayerInfo{
			Provider: l.Provider,
			Name:     p.Name,
			URL:      p.URL,
			Version:  l.Version,
			Zoom:     l.Zoom,
		}

		if raster {
			maxZoom = max(maxZoom, l.Zoom)
			if !strings.Contains(l.Source, "{z}") {
				info.TileSize = l.TileSize
			}

			w.LayerInfo[name] = info

			continue
		}

		if len(l.Datasets) == 0 && l.Version != "" {
			l.Datasets = slices.Clone(p.Datasets[key])
		}

		if len(l.Datasets) == 0 {
			l.Datasets = []string{key}
		}

		outputs := l.Datasets[:0]
		for _, dataset := range l.Datasets {
			if dataset != key && explicit[dataset] != nil {
				continue
			}

			file := dataset + ".geojson"
			if _, used := w.LayerInfo[file]; used ||
				!mapstore.ValidGeoJSON(file) ||
				!validOutput(l.Format, dataset) {
				return fmt.Errorf("invalid or duplicate output %q for %s", dataset, key)
			}

			outputs = append(outputs, dataset)
			w.LayerInfo[file] = info
		}

		l.Datasets = outputs
		if len(outputs) == 0 {
			delete(w.Layers, key)
		}
	}

	if maxZoom == 0 {
		return errors.New("expected an enabled raster layer")
	}

	if len(w.LayerInfo) > 128 {
		return errors.New("too many layers")
	}

	w.ZoomLimit = maxZoom

	return nil
}

// resolveLayer inherits provider-specific settings only within the same provider.
// An explicit source or inline dataset has no implicit provider or decoder.
func (c *Config) resolveLayer(w *Map, key string, l *Layer, raster bool) error {
	direct := l.Source != "" || l.Inline != nil
	if (l.Source != "" && l.Inline != nil) || (direct && l.Version != "") {
		return errors.New("choose only one of version, source or inline")
	}

	if !direct {
		l.Provider = cmp.Or(l.Provider, w.Provider)
	}

	p, ok := c.Providers[l.Provider]
	if l.Provider != "" && !ok {
		return fmt.Errorf("unknown provider %q", l.Provider)
	}

	tms := false

	if !direct {
		pattern := p.Templates[key]
		if pattern == "" {
			return fmt.Errorf("provider %q has no template for %s", l.Provider, key)
		}

		tms = p.TMS

		if l.Provider == w.Provider {
			l.Key = cmp.Or(l.Key, w.Key)
			l.Ext = cmp.Or(l.Ext, w.Ext)

			if w.TMS != nil {
				tms = *w.TMS
			}
		}

		l.Key = cmp.Or(l.Key, w.Name)
		l.Ext = cmp.Or(l.Ext, p.Ext)
		l.Format = cmp.Or(l.Format, p.Formats[key])

		if !segment.MatchString(l.Key) ||
			(strings.Contains(pattern, "{version}") && !segment.MatchString(l.Version)) ||
			(strings.Contains(pattern, "{ext}") && !segment.MatchString(l.Ext)) {
			return errors.New("missing or invalid template key, version or extension")
		}

		l.Source = strings.NewReplacer("{map}", l.Key, "{version}", l.Version, "{ext}", l.Ext).Replace(pattern)
	}

	if l.TMS != nil {
		tms = *l.TMS
	}

	if raster {
		if l.Inline != nil || l.Bounds != nil || len(l.Datasets) > 0 {
			return errors.New("a raster cannot have vector settings")
		}

		l.Zoom = cmp.Or(l.Zoom, w.ZoomLimit, c.Defaults.Zoom)
		l.TileSize = cmp.Or(l.TileSize, w.TileSize, c.Defaults.TileSize)

		if l.Zoom < 1 || l.Zoom > 8 || l.TileSize < 1 || l.TileSize > 4096 {
			return errors.New("invalid zoom or tile size")
		}

		return resolveRaster(l, tms)
	}

	if l.Zoom != 0 || l.TileSize != 0 || l.TMS != nil {
		return errors.New("raster settings on a dataset")
	}

	l.Format = cmp.Or(l.Format, "geojson")
	if l.Format != "geojson" &&
		l.Format != "xam" &&
		l.Format != "izurvive" &&
		l.Format != "izurvive-loot" {
		return fmt.Errorf("unsupported dataset format %q", l.Format)
	}

	if l.Inline != nil && (l.Format != "geojson" || l.Inline["type"] != "FeatureCollection") {
		return errors.New("expected an inline GeoJSON FeatureCollection")
	}

	if l.Format == "geojson" && len(l.Datasets) > 1 {
		return errors.New("GeoJSON has a single output")
	}

	if strings.ContainsAny(l.Source, "{}") {
		return errors.New("unresolved dataset template")
	}

	return nil
}

// resolveRaster turns a row convention into the same canonical URL the tile worker uses.
// Equivalent shorthand and expanded inputs then hash identically.
func resolveRaster(l *Layer, tms bool) error {
	switch l.Format {
	case "", "image":
	case "xyz":
		tms = false

	case "tms":
		tms = true

	default:
		return fmt.Errorf("unsupported raster format %q", l.Format)
	}

	if tms {
		l.Source = strings.ReplaceAll(l.Source, "{y}", "{tms_y}")
	}

	rest := strings.NewReplacer("{z}", "", "{x}", "", "{y}", "", "{tms_y}", "").Replace(l.Source)
	if strings.ContainsAny(rest, "{}") {
		return errors.New("unknown tile placeholder")
	}

	if rest == l.Source {
		if l.Format == "xyz" || l.Format == "tms" || l.TileSize<<l.Zoom > 16384 {
			return errors.New("invalid whole-image settings")
		}

		return nil
	}

	if l.Format == "image" ||
		!strings.Contains(l.Source, "{z}") ||
		!strings.Contains(l.Source, "{x}") ||
		strings.Contains(l.Source, "{y}") == strings.Contains(l.Source, "{tms_y}") {
		return errors.New("expected {z}, {x} and one row placeholder")
	}

	if !strings.HasPrefix(l.Source, "https://") && !strings.HasPrefix(l.Source, "http://") {
		return errors.New("tile templates require HTTP or HTTPS")
	}

	return nil
}

// validOutput rejects misspelled themes before a large download starts.
func validOutput(format, name string) bool {
	switch format {
	case "geojson":
		return true

	case "izurvive":
		return name == "locations"

	case "xam", "izurvive-loot":
		switch name {
		case "locations":
			return format == "xam"

		case "water", "buildings", "poi", "vehicles", "spawns", "events", "animals", "infected", "vegetation", "zones":
			return true
		}
	}

	return false
}
