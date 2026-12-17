// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package crawler

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/geo"
	"github.com/woozymasta/dzmap/internal/processor"

	"github.com/rs/zerolog/log"
	"go.yaml.in/yaml/v3"
)

// calibrationMaps avoids keeping every upstream marker bundle in memory.
func calibrationMaps(cfg *config.Config) map[string]bool {
	names := make(map[string]bool)

	for i := range cfg.Maps {
		w := &cfg.Maps[i]
		if w.Disabled() || w.Pinned {
			continue
		}

		for _, layer := range w.Layers {
			if cfg.Providers[layer.Provider].Catalog != "izurvive" ||
				(layer.Format != "izurvive" && layer.Format != "izurvive-loot") {
				continue
			}

			names[canonical(w.Name)] = true

			for _, alias := range w.Aliases {
				names[canonical(alias)] = true
			}
		}
	}

	return names
}

// catalogEntry resolves the same aliases used to update version fields.
func catalogEntry(feed catalog, w *config.Map) entry {
	if e, ok := feed[canonical(w.Name)]; ok {
		return e
	}

	for _, alias := range w.Aliases {
		if e, ok := feed[canonical(alias)]; ok {
			return e
		}
	}

	return entry{}
}

// calibrateLayers never transfers a fit between independent source grids.
// In particular, tier polygons have no named control points of their own.
func calibrateLayers(
	client *http.Client,
	cfg *config.Config,
	w *config.Map,
	layers *yaml.Node,
	feeds map[string]catalog,
	changed bool,
	out *bytes.Buffer,
) bool {
	if layers == nil ||
		layers.Kind != yaml.MappingNode ||
		layers.Anchor != "" ||
		w.Size <= 0 {
		return false
	}

	var reference []byte

	for id, feed := range feeds {
		if cfg.Providers[id].Catalog == "xam" {
			e := catalogEntry(feed, w)
			if e.size == w.Size {
				reference = e.reference
			}
		}
	}

	if len(reference) == 0 {
		return false
	}

	updated := false

	for _, key := range slices.Sorted(maps.Keys(w.Layers)) {
		l := w.Layers[key]
		node := field(layers, key)

		if node == nil ||
			protected(node) ||
			l.Pinned ||
			l.Version == "" ||
			(l.Bounds != nil && !changed) ||
			cfg.Providers[l.Provider].Catalog != "izurvive" {
			continue
		}

		var asset string

		switch l.Format {
		case "izurvive":
			asset = "citynames"

		case "izurvive-loot":
			asset = "lootmap"

		default:
			continue
		}

		next, ok := catalogEntry(feeds[l.Provider], w).layers[key]
		if !ok {
			continue
		}

		logger := log.With().
			Str("map", w.Name).
			Str("layer", key).
			Logger()
		logger.Info().
			Msg("Checking coordinate calibration")

		src, err := fetch(client, izBase+"/assets/"+next.key+"/"+asset+"-"+next.version+".json")
		if err != nil {
			logger.Warn().Err(err).
				Msg("Keeping existing coordinates")

			continue
		}

		fit, err := processor.Calibrate(reference, src)
		if err != nil {
			logger.Debug().Err(err).
				Msg("Insufficient calibration data")

			continue
		}

		logger.Debug().
			Int("points", fit.Checked).
			Float64("median_m", fit.Median).
			Float64("p90_m", fit.P90).
			Msg("Validated coordinate fit")

		if !acceptFit(fit, w.Size, l.Bounds) {
			continue
		}

		writeBounds(node, fit.Bounds)

		fmt.Fprintf(
			out, "~ %s.%s bounds (%d checks, p90 %.2f m)\n",
			w.Name, key, fit.Checked, fit.P90,
		)

		updated = true
	}

	return updated
}

// acceptFit rejects poor holdout accuracy, implausible extents and sub-meter changes.
func acceptFit(fit processor.Calibration, size int, old *geo.Bounds) bool {
	if fit.Checked < 4 || fit.Median > 5 || fit.P90 > 10 || fit.Max > 100 {
		return false
	}

	var delta float64

	for _, corner := range []float64{0, 1} {
		x, z := fit.Bounds.Game(corner, corner, float64(size))
		base := corner * float64(size)

		if math.Max(math.Abs(x-base), math.Abs(z-base)) > float64(size)*0.1 {
			return false
		}

		prevX, prevZ := old.Game(corner, corner, float64(size))
		delta = max(delta, math.Abs(x-prevX), math.Abs(z-prevZ))
	}

	return delta >= 1
}

// writeBounds expands scalar releases only when a correction is needed.
func writeBounds(node *yaml.Node, bounds geo.Bounds) {
	if node.Kind == yaml.ScalarNode {
		version := node.Value
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
		node.Style = 0
		node.Value = ""
		set(node, "version", version)
	}

	dst := field(node, "bounds")
	if dst == nil {
		dst = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		node.Content = append(node.Content, textNode("bounds"), dst)
	}

	keys := []string{"min_x", "min_z", "max_x", "max_z"}
	for i, value := range []float64{bounds.MinX, bounds.MinZ, bounds.MaxX, bounds.MaxZ} {
		set(dst, keys[i], strconv.FormatFloat(value, 'f', 6, 64))

		field(dst, keys[i]).Tag = "!!float"
	}
}
