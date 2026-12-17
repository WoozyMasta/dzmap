// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package crawler

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"

	"github.com/rs/zerolog/log"
)

var (
	// izSections separates Standalone maps from Reforger, DayZ Mod and Arma III.
	izSections = regexp.MustCompile(
		`(?s)>(DayZ(?: [^<]+)?|Steam Workshop)</span>\s*<span[^>]*>[^<]*</span>\s*<ul[^>]*>(.*?)</ul>`,
	)

	// izLink extracts a map page slug without accepting arbitrary outbound URLs.
	izLink = regexp.MustCompile(`href="/([a-zA-Z0-9_-]+)"`)

	// izConfig contains the map settings embedded in a page's HTML attribute.
	izConfig = regexp.MustCompile(`data-map-config-value=(?:'([^']+)'|"([^"]+)")`)

	// izDatasets captures independently versioned vector assets.
	izDatasets = regexp.MustCompile(
		`/assets/([a-zA-Z0-9_-]+)/(citynames|lootmap|loottiers)-([a-zA-Z0-9_-]+)\.(?:geo)?json`,
	)
)

// izCatalog follows the DayZ and Workshop menus, skipping alternative tourist views.
func izCatalog(client *http.Client, progress Progress) (catalog, error) {
	page, err := fetch(client, izBase+"/")
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)

	var slugs []string

	var workshop bool

	for _, section := range izSections.FindAllSubmatch(page, -1) {
		title := string(section[1])
		if title == "DayZ MOD" {
			continue
		}

		for _, link := range izLink.FindAllSubmatch(section[2], -1) {
			slug := string(link[1])
			name := canonical(slug)

			if seen[name] || strings.HasSuffix(name, "hiking") {
				continue
			}

			seen[name] = true

			slugs = append(slugs, slug)

			if title == "Steam Workshop" {
				workshop = true
			}
		}
	}

	if !workshop {
		return nil, errors.New("iZurvive Workshop map menu not found")
	}

	result := make(catalog, len(slugs))

	progress("izurvive", 0, len(slugs))

	for i, slug := range slugs {
		log.Debug().
			Str("site", "izurvive").
			Str("map", slug).
			Int("current", i+1).
			Int("total", len(slugs)).
			Msg("Fetching map metadata")

		data, err := fetch(client, izBase+"/"+slug)
		if err != nil {
			return nil, err
		}

		world, err := izEntry(data)
		if err != nil {
			return nil, fmt.Errorf("iZurvive %s: %w", slug, err)
		}

		result[canonical(slug)] = world

		progress("izurvive", i+1, len(slugs))
	}

	return result, nil
}

// izEntry reads only map data, including the TMS row convention used by older layers.
func izEntry(page []byte) (entry, error) {
	match := izConfig.FindSubmatch(page)
	if match == nil {
		return entry{}, errors.New("missing map settings")
	}

	data := html.UnescapeString(string(match[1]) + string(match[2]))

	//nolint:tagliatelle // iZurvive publishes its map settings in camelCase.
	var settings struct {
		Map struct {
			Version string `json:"mapVersion"`
			Format  string `json:"imageFormat"`
			Views   []struct {
				Name string `json:"name"`
			} `json:"views"`
			TMS bool `json:"tms"`
		} `json:"izMap"`
		Modules struct {
			Search struct {
				Bounds struct {
					MaxX int `json:"maxX"`
				} `json:"bounds"`
			} `json:"locSearch"`
		} `json:"modules"`
	}

	if err := json.Unmarshal([]byte(data), &settings); err != nil {
		return entry{}, err
	}

	m := settings.Map
	if !segment.MatchString(m.Version) || !segment.MatchString(m.Format) {
		return entry{}, errors.New("missing map version or image format")
	}

	world := entry{
		size:   settings.Modules.Search.Bounds.MaxX,
		layers: make(map[string]release),
	}

	for _, view := range m.Views {
		if !segment.MatchString(view.Name) {
			return entry{}, errors.New("invalid tile directory")
		}

		for _, kind := range []struct{ suffix, layer string }{
			{"-Top", "topographic"},
			{"-Sat", "satellite"},
		} {
			if key, ok := strings.CutSuffix(view.Name, kind.suffix); ok {
				world.layers[kind.layer] = release{
					key:     key,
					version: m.Version,
					ext:     m.Format,
					tms:     m.TMS,
				}
			}
		}
	}

	if len(world.layers) == 0 {
		return entry{}, errors.New("no DayZ tile layers found")
	}

	names := map[string]string{
		"citynames": "locations",
		"lootmap":   "loot",
		"loottiers": "tiers",
	}
	for _, asset := range izDatasets.FindAllSubmatch(page, -1) {
		world.layers[names[string(asset[2])]] = release{
			key:     string(asset[1]),
			version: string(asset[3]),
		}
	}

	return world, nil
}
