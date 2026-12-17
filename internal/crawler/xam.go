// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package crawler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"
)

var (
	// xamBundle identifies the versioned script linked by the Xam homepage.
	xamBundle = regexp.MustCompile(`src=["'](/js/bundle[.a-zA-Z0-9_-]*\.js)["']`)

	// xamManifest finds the embedded version object without executing site JavaScript.
	xamManifest = regexp.MustCompile(`\{"[a-zA-Z0-9_-]+":\{"v":"[^"]+","i":[0-9]+\}`)

	// xamVisible selects the map menu entries and excludes hidden routes and redirects.
	xamVisible = regexp.MustCompile(`"/[^"]*":\["([a-zA-Z0-9_-]+)",[^\]]+,!0,[0-9]+\]`)
)

// xamVersion identifies a map metadata file, independently from its tile versions.
type xamVersion struct {
	Version   string `json:"v"` // Release label.
	Iteration int    `json:"i"` // Omitted from the URL when zero.
}

// xamCatalog follows the current bundle and its published DayZ map routes.
func xamCatalog(client *http.Client, progress Progress, retain map[string]bool) (catalog, error) {
	page, err := fetch(client, xamBase+"/")
	if err != nil {
		return nil, err
	}

	src := xamBundle.FindSubmatch(page)
	if src == nil {
		return nil, errors.New("xam bundle link not found")
	}

	script, err := fetch(client, xamBase+string(src[1]))
	if err != nil {
		return nil, err
	}

	urls, err := xamURLs(script)
	if err != nil {
		return nil, err
	}

	result := make(catalog, len(urls))
	progress("xam", 0, len(urls))

	for i, name := range slices.Sorted(maps.Keys(urls)) {
		log.Debug().
			Str("site", "xam").
			Str("map", name).
			Int("current", i+1).
			Int("total", len(urls)).
			Msg("Fetching map metadata")

		data, err := fetch(client, urls[name])
		if err != nil {
			return nil, err
		}

		world, err := xamEntry(data, urls[name])
		if err != nil {
			return nil, fmt.Errorf("xam %s: %w", name, err)
		}

		if retain[canonical(name)] {
			world.reference = data
		}

		result[canonical(name)] = world

		progress("xam", i+1, len(urls))
	}

	return result, nil
}

// xamURLs resolves the labels and optional iteration numbers in the map menu.
func xamURLs(script []byte) (map[string]string, error) {
	start := xamManifest.FindIndex(script)
	if start == nil {
		return nil, errors.New("xam version manifest not found")
	}

	var versions map[string]xamVersion

	if err := json.NewDecoder(bytes.NewReader(script[start[0]:])).Decode(&versions); err != nil {
		return nil, fmt.Errorf("xam versions: %w", err)
	}

	urls := make(map[string]string)

	for _, match := range xamVisible.FindAllSubmatch(script, -1) {
		name := string(match[1])
		v, ok := versions[name]

		if !ok || !segment.MatchString(v.Version) || v.Iteration < 0 {
			return nil, fmt.Errorf("invalid Xam version for %q", name)
		}

		file := v.Version
		if v.Iteration != 0 {
			file += "-" + strconv.Itoa(v.Iteration)
		}

		urls[name] = xamStatic + "json/" + name + "/" + file + ".json"
	}

	if len(urls) == 0 {
		return nil, errors.New("xam map menu not found")
	}

	return urls, nil
}

// xamEntry accepts both a shared tile version and a topographic/satellite pair.
func xamEntry(data []byte, locations string) (entry, error) {
	var doc struct {
		Info struct {
			Tiles       string          `json:"tiles"`
			Format      string          `json:"format"`
			TileVersion json.RawMessage `json:"tilev"`
			Size        int             `json:"size"`
		} `json:"info"`
	}

	if err := json.Unmarshal(data, &doc); err != nil {
		return entry{}, err
	}

	info := doc.Info
	if info.Format == "" {
		info.Format = "jpg"
	}

	if !segment.MatchString(info.Tiles) ||
		!segment.MatchString(info.Format) ||
		info.Size <= 0 {
		return entry{}, errors.New("invalid tile metadata")
	}

	var (
		versions []string
		shared   string
	)

	if err := json.Unmarshal(info.TileVersion, &shared); err == nil {
		versions = []string{shared, shared}
	} else if err := json.Unmarshal(info.TileVersion, &versions); err != nil {
		return entry{}, fmt.Errorf("decode tile versions: %w", err)
	}

	if len(versions) != 2 ||
		!segment.MatchString(versions[0]) ||
		!segment.MatchString(versions[1]) {
		return entry{}, errors.New("invalid tile versions")
	}

	key, file, ok := strings.Cut(
		strings.TrimPrefix(locations, xamStatic+"json/"), "/",
	)
	if !ok || !segment.MatchString(key) {
		return entry{}, errors.New("invalid Xam location path")
	}

	return entry{
		size: info.Size,
		layers: map[string]release{
			"topographic": {key: info.Tiles, version: versions[0], ext: info.Format},
			"satellite":   {key: info.Tiles, version: versions[1], ext: info.Format},
			"locations":   {key: key, version: strings.TrimSuffix(file, ".json")},
			"markers":     {key: key, version: strings.TrimSuffix(file, ".json")},
		},
	}, nil
}
