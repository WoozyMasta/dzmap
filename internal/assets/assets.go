// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package assets embeds and serves the map viewer.
package assets

import (
	_ "embed"
	"net/http"
	"strings"

	"github.com/vearutop/statigz"
)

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

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache := "public, no-cache"

		switch r.URL.Path {
		case "/",
			"/static/style.css",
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
			cache = "public, max-age=86400"

		default:
			if strings.Contains(r.URL.Path, ".") || strings.HasPrefix(r.URL.Path, "/static/") {
				http.NotFound(w, r)

				return
			}

			// Serve deep links such as /utes/satellite without changing the logged URL.
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			r.URL.RawPath = ""
		}

		w.Header().Set("Cache-Control", cache)
		static.ServeHTTP(w, r)
	})
}

// Management serves only the management document behind the server's access policy.
func Management() http.Handler {
	static := statigz.FileServer(files, statigz.EncodeOnInit)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.URL.Path = "/manage.html"
		r.URL.RawPath = ""
		static.ServeHTTP(w, r)
	})
}
