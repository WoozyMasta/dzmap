// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package crawler refreshes dzmap's source URLs from the two public map catalogs.
package crawler

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

const (
	// xamBase hosts the public map application and its version manifest.
	xamBase = "https://dayz.xam.nu"

	// xamStatic serves versioned map metadata and XYZ tiles.
	xamStatic = "https://static.xam.nu/dayz/"

	// izBase hosts the DayZ map selector and location files.
	izBase = "https://www.izurvive.com"

	// maxResponse bounds a single page, bundle or map document.
	maxResponse = 16 << 20
)

// segment limits provider-supplied path components to map names and versions.
var segment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// catalog maps dzmap's canonical names to the latest sources from one site.
type catalog map[string]entry

// entry contains only the source parameters advertised by a catalog.
type entry struct {
	layers    map[string]release // Independent tile and location versions.
	reference []byte             // Xam document retained only for matching iZurvive layers.
	size      int                // World side in meters, zero if the site omits it.
}

// release records the inputs needed to fill a provider template.
type release struct {
	key     string // Case-sensitive directory or map identifier.
	version string // Version label including any iteration.
	ext     string // Tile extension, empty for location data.
	tms     bool   // Inverted rows for older tile sets.
}

// canonical maps site identifiers to the world names already used by dzmap.
func canonical(name string) string {
	switch strings.ToLower(name) {
	case "livonia":
		return "enoch"

	case "arland":
		return "varlind"

	default:
		return strings.ToLower(name)
	}
}

// fetch reads only the document needed for discovery, never a tile pyramid.
func fetch(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}

	if len(data) > maxResponse {
		return nil, fmt.Errorf("%s exceeds %d bytes", url, maxResponse)
	}

	return data, nil
}
