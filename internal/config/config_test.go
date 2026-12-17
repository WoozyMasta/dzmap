// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestLoadFormats exercises short and long layers through both input formats.
func TestLoadFormats(t *testing.T) {
	const (
		file = `schema: 2
defaults: {provider: a}
providers:
  a:
    name: Example
    ext: webp
    templates:
      satellite: "https://example.org/{map}/{version}/{z}/{x}/{y}.{ext}"
maps:
  - name: test
    index: 0
    id: 9007199254740993
    aliases: [alternate]
    layers:
      satellite: "1.30"
      locations:
        inline: {type: FeatureCollection, features: []}
`
		jsonFile = `{
  "schema": 2,
  "defaults": {
    "provider": "a"
  },
  "providers": {
    "a": {
      "name": "Example",
      "ext": "webp",
      "templates": {
        "satellite": "https://example.org/{map}/{version}/{z}/{x}/{y}.{ext}"
      }
    }
  },
  "maps": [{
    "name": "test",
    "index": 0,
    "id": 9007199254740993,
    "aliases": ["alternate"],
    "layers": {
      "satellite": {
        "version": "1.30"
      },
      "locations": {
        "inline": {
          "type": "FeatureCollection",
          "features": []
        }
      }
    }
  }]
}`
	)

	a, err := Load(writeConfig(t, "config.yaml", file))
	if err != nil {
		t.Fatal(err)
	}

	b, err := Load(writeConfig(t, "config.json", jsonFile))
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(a, b) {
		t.Fatalf("different normalized catalogs: %+v %+v", a, b)
	}

	w := a.Maps[0]
	l := w.Layers["satellite"]

	if w.ID != 9007199254740993 ||
		*w.Index != 0 ||
		l.Source != "https://example.org/test/1.30/{z}/{x}/{y}.webp" ||
		l.TileSize != 256 ||
		l.Zoom != 6 ||
		w.Layers["locations"].Provider != "" {
		t.Fatalf("unexpected defaults: %+v %+v", w, l)
	}
}

// TestOverrides checks inheritance boundaries and explicit false values.
func TestOverrides(t *testing.T) {
	const input = `schema: 2
defaults: {provider: a, zoom: 5, tile_size: 128}
providers:
  a:
    name: A
    templates: {topographic: "https://a/{map}/{version}/{z}/{x}/{y}.{ext}"}
  b:
    name: B
    ext: png
    tms: true
    templates: {satellite: "https://b/{map}/{version}/{z}/{x}/{y}.{ext}"}
maps:
  - name: world
    key: alias
    ext: jpg
    tms: true
    layers:
      topographic: "01.20"
      satellite: {provider: b, version: "2", tms: false, zoom: 3, tile_size: 512}
      roads: {enabled: false}
      zones: {source: ./zones.geojson}
  - name: later
    enabled: false
`

	cfg, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}

	w := cfg.Maps[0]
	a, b := w.Layers["topographic"], w.Layers["satellite"]

	if a.Source != "https://a/alias/01.20/{z}/{x}/{tms_y}.jpg" ||
		a.Zoom != 5 ||
		a.TileSize != 128 ||
		b.Source != "https://b/world/2/{z}/{x}/{y}.png" ||
		b.Zoom != 3 ||
		b.TileSize != 512 {
		t.Fatalf("unexpected inheritance: %+v %+v", a, b)
	}

	if w.Layers["roads"] != nil || w.Layers["zones"].Provider != "" || !cfg.Maps[1].Disabled() {
		t.Fatal("disabled or direct source resolved incorrectly")
	}
}

// TestLoadEnvironment checks the default zoom and side-effect-free variable expansion.
func TestLoadEnvironment(t *testing.T) {
	t.Setenv("DZMAP_TEST_ROOT", "")

	const data = `{
  "schema": 2,
  "maps": [{
    "name": "test",
    "layers": {
      "satellite": {
        "source": "${DZMAP_TEST_ROOT:=tiles}/sat.tif"
      }
    }
  }]
}`

	cfg, err := Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Maps[0].Layers["satellite"].Source != "tiles/sat.tif" ||
		os.Getenv("DZMAP_TEST_ROOT") != "" ||
		cfg.Maps[0].ZoomLimit != 6 {
		t.Fatal("fallback or environment expansion failed")
	}
}

// TestLoadInvalid rejects stale fields, invalid settings and ambiguous identities.
func TestLoadInvalid(t *testing.T) {
	for _, body := range []string{
		"schema: 1", "schema: 2\nattribution: old", "schema: 2\nmaps: []\n---\nmaps: []",
		"schema: 2\ndefaults: {provider: unknown}",
		"schema: 2\nmaps: [{name: w, satellite: file}]",
		"schema: 2\nmaps: [{name: w, layers: {satellite: {source: f, unkn: 1}}}]",
		"schema: 2\nmaps: [{name: w, layers: {satellite: {source: f, version: x}}}]",
		"schema: 2\nmaps: [{name: w, layers: {satellite: {source: f, zoom: 9}}}]",
		"schema: 2\nmaps: [{name: w, aliases: [w], layers: {satellite: {source: f}}}]",
		"schema: 2\nmaps: [{name: w, layers: {satellite: {source: f}, roads: {inline: {}, source: f}}}]",
	} {
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
}

// TestProjectCatalog catches malformed templates without accessing the network.
func TestProjectCatalog(t *testing.T) {
	cfg, err := Load("../../config.yaml")
	if err != nil {
		t.Fatal(err)
	}

	for i := range cfg.Maps {
		w := &cfg.Maps[i]
		if w.Disabled() {
			continue
		}

		for key, l := range w.Layers {
			if strings.Contains(l.Source, "{version}") || strings.Contains(l.Source, "{map}") {
				t.Error(w.Name, key)
			}
		}
	}
}

// TestSharedOverrides keeps explicit and disabled datasets out of the default export.
func TestSharedOverrides(t *testing.T) {
	const catalog = `schema: 2
defaults: {provider: custom}
providers:
  custom:
    name: Custom
    templates:
      markers: https://example.org/{version}.json
    formats: {markers: xam}
    datasets: {markers: [locations, water, animals]}
maps:
  - name: test
    size: 1000
    layers:
      topographic: {source: image.png}
      markers: "v1"
      water: {enabled: false}
      locations: {format: izurvive, source: cities.json, bounds: {min_x: -1, max_x: 1000, max_z: 999}}
`

	cfg, err := Parse([]byte(catalog))
	if err != nil {
		t.Fatal(err)
	}

	w := cfg.Maps[0]
	if len(w.LayerInfo) != 3 ||
		len(w.Layers["markers"].Datasets) != 1 ||
		w.Layers["markers"].Datasets[0] != "animals" {
		t.Fatal(w.LayerInfo)
	}

	if w.Layers["locations"].Bounds.MinX != -1 {
		t.Fatal("missing calibration")
	}

	if _, err := Parse([]byte(
		strings.Replace(catalog, "max_z: 999", "max_z: -1", 1),
	)); err == nil {
		t.Fatal("invalid bounds")
	}
}

// writeConfig creates an isolated configuration for the file-based loader.
func writeConfig(t *testing.T, name, data string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}

	return path
}
