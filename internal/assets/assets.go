// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package assets embeds and serves the map viewer.
package assets

import (
	_ "embed"
	"net/http"
	"net/url"
	"strings"
	"testing/fstest"

	"github.com/woozymasta/dzmap/internal/version"

	"github.com/vearutop/statigz"
)

// viewerHTML references the viewer's versioned assets.
//
//go:embed index.html
var viewerHTML string

// managementHTML is served only behind the management access policy.
//
//go:embed manage.html
var managementHTML string

// EmptyTile shows installation instructions on a server without maps.
//
//go:embed empty.webp
var EmptyTile []byte

// TransparentTile is a 1x1 WebP for tiles missing from both layers.
var TransparentTile = []byte{
	0x52, 0x49, 0x46, 0x46, 0x1a, 0x00, 0x00, 0x00,
	0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x4c,
	0x0d, 0x00, 0x00, 0x00, 0x2f, 0x00, 0x00, 0x00,
	0x10, 0x07, 0x10, 0x11, 0x11, 0x88, 0x88, 0xfe,
	0x07, 0x00,
}

// Handler serves the viewer and its static files from a shared compression cache.
func Handler() http.Handler {
	static := statigz.FileServer(files, statigz.EncodeOnInit)
	viewer := page(viewerHTML)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, no-cache")

		switch r.URL.Path {
		case "/static/style.css",
			"/static/leaflet.css",
			"/static/leaflet.js",
			"/static/script.js",
			"/static/catalog.js",
			"/static/symbols.js",
			"/static/search.js",
			"/static/tools.js",
			"/static/overlays.js":
			// Only expose public URLs, never the underlying gzip files.

		case "/favicon.ico":
			w.Header().Set("Cache-Control", "public, max-age=86400")

		default:
			if strings.Contains(r.URL.Path, ".") || strings.HasPrefix(r.URL.Path, "/static/") {
				http.NotFound(w, r)

				return
			}

			viewer.ServeHTTP(w, r)

			return
		}

		static.ServeHTTP(w, r)
	})
}

// Management serves only the management document behind the server's access policy.
func Management() http.Handler {
	return page(managementHTML)
}

// page resolves the build version before statigz computes the ETag and gzip body.
func page(html string) http.Handler {
	body := strings.ReplaceAll(html, "{{version}}", url.QueryEscape(version.Version))
	static := statigz.FileServer(fstest.MapFS{
		"index.html": {Data: []byte(body)},
	}, statigz.EncodeOnInit)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			r.URL.RawPath = ""
		}

		static.ServeHTTP(w, r)
	})
}
