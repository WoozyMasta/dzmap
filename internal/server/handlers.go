// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package server handles HTTP requests and middleware.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/woozymasta/dzmap/internal/assets"
	"github.com/woozymasta/dzmap/internal/version"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
)

// Handler routes map data separately from the viewer's client-side paths.
func (s *Context) Handler() http.Handler {
	return routes(func() *Context { return s }, false)
}

// routes reads one immutable snapshot per request, including during installation.
func routes(current func() *Context, managed bool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/maps", func(w http.ResponseWriter, r *http.Request) {
		if managed {
			w.Header().Set("X-DZMap-Manage", "true")
		}

		current().HandleMapsList(w, r)
	})
	mux.HandleFunc("GET /api/", http.NotFound)

	if !managed {
		mux.HandleFunc("GET /manage", http.NotFound)
		mux.HandleFunc("GET /manage/", http.NotFound)
	}

	if !managed && len(current().Maps) == 0 {
		mux.HandleFunc("GET /", emptyTile)

		return mux
	}

	mux.HandleFunc("GET /maps/{name}/{dataset}", func(w http.ResponseWriter, r *http.Request) {
		current().handleDataset(w, r)
	})
	mux.HandleFunc("GET /maps/{name}/{layer}/{z}/{x}/{tile}", func(w http.ResponseWriter, r *http.Request) {
		current().handleTile(w, r)
	})
	mux.HandleFunc("GET /maps/", http.NotFound)

	viewer := assets.Handler()

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if len(current().Maps) == 0 && strings.HasSuffix(r.URL.Path, ".webp") {
			emptyTile(w, r)

			return
		}

		viewer.ServeHTTP(w, r)
	})

	return mux
}

// emptyTile preserves the setup instructions for external tile clients.
func emptyTile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "empty.webp", time.Time{}, bytes.NewReader(assets.EmptyTile))
}

// HandleMapsList serves the JSON configuration of available maps.
func (s *Context) HandleMapsList(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-DZMap-URL", version.URL)
	w.Header().Set("X-DZMap-Version", version.Version)

	// Ignoring error as we cannot handle client disconnects
	_ = json.NewEncoder(w).Encode(s.Maps)
}

// handleDataset exposes only named GeoJSON files from the active snapshot.
func (s *Context) handleDataset(w http.ResponseWriter, r *http.Request) {
	state := s.ByName[r.PathValue("name")]
	dataset := r.PathValue("dataset")

	if state == nil || !mapstore.ValidGeoJSON(dataset) || state.Layers[dataset] == "" {
		http.NotFound(w, r)

		return
	}

	file, err := state.OpenGeoJSON(dataset)
	if err != nil {
		storageError(w, state.Name, dataset, err)

		return
	}

	defer func() { _ = file.Close() }()

	w.Header().Set("ETag", strconv.Quote(state.Layers[dataset]))
	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("Content-Type", "application/geo+json")
	http.ServeContent(w, r, dataset, time.Time{}, file)
}

// handleTile tries the requested layer, the alternate layer and finally a transparent tile.
func (s *Context) handleTile(w http.ResponseWriter, r *http.Request) {
	if len(s.Maps) == 0 {
		emptyTile(w, r)

		return
	}

	state := s.ByName[r.PathValue("name")]
	layer := r.PathValue("layer")

	if state == nil || (layer != "topographic" && layer != "satellite") {
		http.NotFound(w, r)

		return
	}

	z, x, tile := r.PathValue("z"), r.PathValue("x"), r.PathValue("tile")
	y, ok := strings.CutSuffix(tile, ".webp")

	zoom, zErr := strconv.ParseUint(z, 10, 31)
	col, xErr := strconv.ParseUint(x, 10, 31)
	row, yErr := strconv.ParseUint(y, 10, 31)

	if !ok ||
		zErr != nil ||
		xErr != nil ||
		yErr != nil ||
		zoom > 30 ||
		col >= 1<<zoom ||
		row >= 1<<zoom {
		http.NotFound(w, r)

		return
	}

	alternate := "satellite"
	if layer == "satellite" {
		alternate = "topographic"
	}

	for _, current := range []string{layer, alternate} {
		file, err := state.OpenTile(current, int(zoom), int(col), int(row))
		if errors.Is(err, mapstore.ErrTileNotFound) {
			continue
		}

		if err != nil {
			storageError(w, state.Name, current, err)

			return
		}

		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Cache-Control", "public, no-cache")
		w.Header().Set("ETag", strconv.Quote(state.Layers[current]+"/"+z+"/"+x+"/"+tile))
		http.ServeContent(w, r, tile, time.Time{}, file)

		_ = file.Close()

		return
	}

	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("ETag", `"transparent-webp-v1"`)
	http.ServeContent(w, r, tile, time.Time{}, bytes.NewReader(assets.TransparentTile))
}

// storageError keeps local filesystem details out of HTTP responses.
func storageError(w http.ResponseWriter, name, layer string, err error) {
	log.Error().
		Err(err).
		Str("map", name).
		Str("layer", layer).
		Msg("Failed to read map layer")

	http.Error(w, "Map layer unavailable", http.StatusInternalServerError)
}
