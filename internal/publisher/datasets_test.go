// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"bytes"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/geo"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/woozymasta/png"
)

// TestSharedSource checks empty-theme caching, one source read and persisted subset installs.
func TestSharedSource(t *testing.T) {
	t.Chdir(t.TempDir())

	var payload bytes.Buffer

	if err := png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}

	var reads atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/markers" {
			reads.Add(1)

			_, _ = w.Write([]byte(`{
  "markers": {
    "locations": [{
      "w": "city",
      "p": [-128, 128],
      "s": ["City"]
    }],
    "icons": {
      "pump": {
        "w": "waterpump",
        "f": "food",
        "p": [
          [
            [-100, 100]
          ]
        ]
      }
    }
  }
}`))

			return
		}

		_, _ = w.Write(payload.Bytes())
	}))

	defer server.Close()

	layout := registry.Store("out")

	b := Builder{Local: layout, HTTP: server.Client(), Workers: 1}
	markers := &config.Layer{
		Source:   server.URL + "/markers",
		Format:   "xam",
		Datasets: []string{"locations", "water", "zones"},
	}
	world := &config.Map{
		Name: "world",
		Size: 1000,
		Layers: map[string]*config.Layer{
			"topographic": {Source: server.URL + "/tiles/{z}/{x}/{y}", Zoom: 1},
			"markers":     markers,
		},
	}
	meta := &mapstore.Metadata{Name: "world", Zoom: 1, Size: 1000}
	run := func() Report {
		t.Helper()

		report, err := b.Build(t.Context(), world, meta)
		if err != nil {
			t.Fatal(err)
		}

		return report
	}
	first := run()

	if !first.Changed || run().Changed || reads.Load() != 1 {
		t.Fatal("shared source fetched more than once")
	}

	markers.Bounds = &geo.Bounds{MaxX: 900, MaxZ: 950}

	if next := run(); next.Digest == first.Digest || reads.Load() != 2 {
		t.Fatal("calibration did not invalidate datasets")
	}

	pull := func(selection string) *mapstore.Map {
		t.Helper()

		c, err := mapstore.New(mapstore.Options{
			Layout:   "out",
			CacheDir: "cache",
			Datasets: selection,
		})
		if err != nil {
			t.Fatal(err)
		}

		world, err := c.Pull(t.Context(), "world", "")
		if err != nil {
			t.Fatal(err)
		}

		return world
	}
	if m := pull("water"); len(m.Layers) != 2 || m.Layers["water.geojson"] == "" {
		t.Fatal(m.Layers)
	}

	selected := pull("")
	if len(selected.Layers) != 2 || selected.Layers["locations.geojson"] != "" {
		t.Fatal(selected.Layers)
	}

	if err := os.WriteFile(selected.Path("water.geojson"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	if selected.Ready() {
		t.Fatal("truncated GeoJSON accepted")
	}

	if m := pull(""); len(m.Layers) != 2 || m.Verify() != nil {
		t.Fatal(m.Layers)
	}

	if m := pull("all"); len(m.Layers) != 3 || m.Layers["zones.geojson"] != "" {
		t.Fatal(m.Layers)
	}

	if m := pull("none"); len(m.Layers) != 1 {
		t.Fatal(m.Layers)
	}
}
