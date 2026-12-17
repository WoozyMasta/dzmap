// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package server

import (
	"sort"

	"github.com/woozymasta/dzmap/mapstore"
)

// Context holds dependencies for request handlers.
type Context struct {
	// ByName resolves canonical names and aliases to the same installed map.
	ByName map[string]*mapstore.Map

	// Maps lists the available maps in viewer order.
	Maps []MapInfo
}

// MapInfo exposes only viewer metadata through /api/maps.
// Source URLs, aliases and inline locations belong to the input configuration.
type MapInfo struct {
	// Index controls map order. A zero index sorts before unindexed maps.
	Index *int `json:"index,omitempty"`

	// LayerInfo provides structured credits and native zoom by layer.
	LayerInfo map[string]mapstore.LayerInfo `json:"layer_info,omitempty"`

	// Name is the canonical map name used in tile and location URLs.
	Name string `json:"name"`

	// Revision identifies the active artifact build.
	Revision string `json:"revision,omitempty"`

	// Datasets lists the installed GeoJSON filenames.
	Datasets []string `json:"datasets,omitempty"`

	// ID is the Steam Workshop item or application ID.
	ID uint64 `json:"id"`

	// ZoomLimit is the highest native zoom of the installed layers.
	ZoomLimit int `json:"zoom"`

	// Size is the side length of the game world in meters.
	Size int `json:"size"`

	// NoTopographic indicates an unavailable raster layer.
	NoTopographic bool `json:"no_topographic,omitempty"`

	// NoSatellite indicates an unavailable raster layer.
	NoSatellite bool `json:"no_satellite,omitempty"`
}

// NewInstalled builds an HTTP snapshot from active artifacts alone.
func NewInstalled(worlds []*mapstore.Map) *Context {
	ctx := &Context{
		ByName: make(map[string]*mapstore.Map, len(worlds)),
		Maps:   make([]MapInfo, 0, len(worlds)),
	}
	for _, w := range worlds {
		ctx.ByName[w.Name] = w
		for _, alias := range w.Aliases {
			if ctx.ByName[alias] == nil {
				ctx.ByName[alias] = w
			}
		}

		info := MapInfo{
			Index:         w.Index,
			Name:          w.Name,
			LayerInfo:     make(map[string]mapstore.LayerInfo),
			Revision:      w.Revision,
			ID:            w.ID,
			ZoomLimit:     w.Zoom,
			Size:          w.Size,
			NoSatellite:   w.Layers[mapstore.Satellite] == "",
			NoTopographic: w.Layers[mapstore.Topographic] == "",
		}
		for key := range w.Layers {
			if layer, ok := w.LayerInfo[key]; ok {
				info.LayerInfo[key] = layer
			}

			if mapstore.ValidGeoJSON(key) {
				info.Datasets = append(info.Datasets, key)
			}
		}

		sort.Strings(info.Datasets)

		ctx.Maps = append(ctx.Maps, info)
	}

	sortMaps(ctx.Maps)

	return ctx
}

// sortMaps orders installed maps by optional index then name.
func sortMaps(validMaps []MapInfo) {
	sort.Slice(validMaps, func(i, j int) bool {
		a, b := validMaps[i].Index, validMaps[j].Index
		if (a == nil) != (b == nil) {
			return a != nil
		}

		if a != nil && *a != *b {
			return *a < *b
		}

		return validMaps[i].Name < validMaps[j].Name
	})
}
