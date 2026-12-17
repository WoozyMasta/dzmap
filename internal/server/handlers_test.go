// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package server

import (
	"bytes"
	"compress/gzip"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/woozymasta/dzmap/internal/assets"
	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/publisher"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/internal/version"
	"github.com/woozymasta/dzmap/mapstore"
	"github.com/woozymasta/png"

	"github.com/kolesa-team/go-webp/v2/webp"
)

// TestMapCache checks alias resolution, tile fallback and conditional requests.
func TestMapCache(t *testing.T) {
	cache := t.TempDir()
	source := filepath.Join(cache, "input.png")

	var data bytes.Buffer

	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(source, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	const dataset = `{"type":"FeatureCollection","features":[]}`

	locations := filepath.Join(cache, "locations.geojson")

	if err := os.WriteFile(locations, []byte(dataset), 0o600); err != nil {
		t.Fatal(err)
	}

	builder := publisher.Builder{Local: registry.Store(cache), Workers: 1}
	w := config.Map{
		Name: "utes",
		Layers: map[string]*config.Layer{
			mapstore.Satellite: {Source: source, TileSize: 16},
			"locations":        {Source: locations, Format: "geojson"},
		},
	}
	meta := mapstore.Metadata{Name: "utes", Aliases: []string{"alias"}}

	if _, err := builder.Build(t.Context(), &w, &meta); err != nil {
		t.Fatal(err)
	}

	world, err := mapstore.Open(cache, "utes")
	if err != nil {
		t.Fatal(err)
	}

	handler := NewInstalled([]*mapstore.Map{world}).Handler()

	get := func(path, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		return w
	}

	for _, path := range []string{
		"/maps/utes/satellite/0/0/0.webp",
		"/maps/alias/topographic/0/0/0.webp",
	} {
		tile := get(path, "")
		if tile.Code != http.StatusOK ||
			tile.Header().Get("Content-Type") != "image/webp" ||
			!bytes.HasPrefix(tile.Body.Bytes(), []byte("RIFF")) {
			t.Fatalf(
				"%s: unexpected tile response %d %v %q",
				path, tile.Code, tile.Header(), tile.Body,
			)
		}

		etag := tile.Header().Get("ETag")
		cached := get(path, etag)

		if etag == "" ||
			cached.Code != http.StatusNotModified ||
			cached.Body.Len() != 0 {
			t.Fatalf(
				"%s: unexpected cached response %d %v",
				path, cached.Code, cached.Header(),
			)
		}
	}

	missing := get("/maps/utes/satellite/1/0/0.webp", "")
	if missing.Code != http.StatusOK ||
		!bytes.Equal(missing.Body.Bytes(), assets.TransparentTile) {
		t.Fatalf(
			"expected transparent tile, got %d %v",
			missing.Code, missing.Header(),
		)
	}

	etag := missing.Header().Get("ETag")
	if etag == "" || missing.Header().Get("Cache-Control") != "public, no-cache" ||
		get("/maps/utes/satellite/1/0/0.webp", etag).Code != http.StatusNotModified ||
		get("/maps/utes/satellite/0/0/0.webp", etag).Code != http.StatusOK {
		t.Fatal("transparent tile did not revalidate independently of a real tile")
	}

	loc := get("/maps/alias/locations.geojson", "")
	if loc.Code != http.StatusOK ||
		loc.Header().Get("Content-Type") != "application/geo+json" ||
		!bytes.Contains(loc.Body.Bytes(), []byte("FeatureCollection")) {
		t.Fatalf(
			"unexpected locations response %d %v %q",
			loc.Code, loc.Header(), loc.Body,
		)
	}

	if w := get(
		"/maps/utes/locations.geojson", loc.Header().Get("ETag"),
	); w.Code != http.StatusNotModified {
		t.Fatal("expected a conditional GeoJSON cache hit")
	}

	for _, path := range []string{
		"/maps/enoch/locations.geojson",
		"/maps/utes/unknown/0/0/0.webp",
		"/maps/utes/satellite/z/0/1.webp",
		"/maps/utes/satellite/1/-1/1.webp",
		"/maps/utes/satellite/1/0/y.webp",
		"/maps/utes/satellite/1/0/1.png",
		"/maps/utes/satellite/0/0/0.webp/extra",
	} {
		if w := get(path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s returned %d, want 404", path, w.Code)
		}
	}

	if err := os.Rename(
		world.Path("satellite"),
		filepath.Join(cache, "unavailable"),
	); err != nil {
		t.Fatal(err)
	}

	if w := get(
		"/maps/utes/satellite/0/0/0.webp", "",
	); w.Code != http.StatusInternalServerError {
		t.Fatalf("storage failure returned %d", w.Code)
	}
}

// TestEmptyServer keeps the catalog empty while serving setup instructions at legacy URLs.
func TestEmptyServer(t *testing.T) {
	handler := NewInstalled(nil).Handler()

	for _, path := range []string{
		"/", "/utes/satellite", "/maps/utes/topographic/7/12/43.webp", "/legacy/1/0/0.png",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))

		if w.Code != http.StatusOK ||
			w.Header().Get("Content-Type") != "image/webp" ||
			w.Header().Get("Cache-Control") != "no-store" ||
			!bytes.Equal(w.Body.Bytes(), assets.EmptyTile) {
			t.Fatalf("%s: unexpected setup tile response %d %v", path, w.Code, w.Header())
		}
	}

	if _, err := webp.Decode(bytes.NewReader(assets.EmptyTile), nil); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/maps", nil))

	if w.Header().Get("X-DZMap-URL") != version.URL || w.Header().Get("X-DZMap-Version") != version.Version {
		t.Fatal("viewer metadata differs from the CLI build")
	}

	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("unexpected empty catalog: %d %q", w.Code, w.Body)
	}
}

// TestViewerAssets exercises the same routes with source files and precompressed builds.
func TestViewerAssets(t *testing.T) {
	handler := NewInstalled([]*mapstore.Map{{Name: "utes"}}).Handler()
	get := func(path, encoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", encoding)

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		return w
	}

	for _, path := range []string{"/", "/api/maps", "/maps/world/topographic/0/0/0.webp"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))

		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s returned %d", path, w.Code)
		}
	}

	index := get("/", "identity")

	var suffix string

	if _, rest, ok := strings.Cut(index.Body.String(), "/static/style.css?v="); ok {
		tag, _, _ := strings.Cut(rest, `"`)
		if tag == "" || (version.Version != "dev" && tag != version.Version) {
			t.Fatalf("unexpected asset version %q", tag)
		}

		suffix = "?v=" + tag
	}

	for path, contentType := range map[string]string{
		"/":                   "text/html",
		"/static/style.css":   "text/css",
		"/static/script.js":   "application/javascript",
		"/static/symbols.js":  "application/javascript",
		"/static/search.js":   "application/javascript",
		"/static/tools.js":    "application/javascript",
		"/static/overlays.js": "application/javascript",
		"/favicon.ico":        "image/",
	} {
		t.Run(path, func(t *testing.T) {
			if path != "/" {
				path += suffix

				if !strings.Contains(index.Body.String(), `"`+path+`"`) {
					t.Fatalf("index is missing a reference to %s", path)
				}
			}

			plain := get(path, "identity")
			if plain.Code != http.StatusOK ||
				plain.Body.Len() == 0 ||
				plain.Header().Get("Content-Encoding") != "" {
				t.Fatalf("unexpected identity response: %d %v", plain.Code, plain.Header())
			}

			if got := plain.Header().Get("Content-Type"); !strings.HasPrefix(got, contentType) {
				t.Fatalf("Content-Type = %q, want %q", got, contentType)
			}

			compressed := get(path, "gzip")
			if compressed.Code != http.StatusOK ||
				compressed.Header().Get("Content-Encoding") != "gzip" ||
				compressed.Header().Get("Vary") != "Accept-Encoding" {
				t.Fatalf("unexpected gzip response: %d %v", compressed.Code, compressed.Header())
			}

			reader, err := gzip.NewReader(compressed.Body)
			if err != nil {
				t.Fatal(err)
			}

			data, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}

			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(data, plain.Body.Bytes()) {
				t.Fatal("gzip and identity responses differ")
			}
		})
	}

	deep := get("/utes/satellite", "identity")
	if deep.Code != http.StatusOK || !bytes.Equal(deep.Body.Bytes(), index.Body.Bytes()) {
		t.Fatal("map link did not serve the viewer")
	}

	etag := index.Header().Get("ETag")
	req := httptest.NewRequest(http.MethodGet, "/utes/satellite", nil)
	req.Header.Set("If-None-Match", etag)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if etag == "" || w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("unexpected cached response: %d %v", w.Code, w.Header())
	}

	for _, path := range []string{
		"/missing.js",
		"/static/missing",
		"/static/script.js.gz",
		"/static/steam.svg",
		"/maps/unknown/locations.geojson",
	} {
		if got := get(path, "gzip").Code; got != http.StatusNotFound {
			t.Errorf("%s returned %d, want 404", path, got)
		}
	}
}
