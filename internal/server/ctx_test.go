// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/woozymasta/dzmap/mapstore"
)

// TestMapsList keeps source settings private and derives layer availability from the cache.
func TestMapsList(t *testing.T) {
	ctx := NewInstalled([]*mapstore.Map{
		{
			Name:   "second",
			Zoom:   4,
			Layers: map[string]string{"satellite": "second-layer"},
			LayerInfo: map[string]mapstore.LayerInfo{
				"satellite": {Provider: "shared", Name: "Shared", Zoom: 4, TileSize: 512},
			},
		},
		{
			Name:    "first",
			Index:   new(int),
			ID:      42,
			Size:    5120,
			Zoom:    3,
			Aliases: []string{"alias"},
			Layers:  map[string]string{"topographic": "first-layer"},
			LayerInfo: map[string]mapstore.LayerInfo{
				"topographic": {Provider: "local", Name: "Local", Zoom: 3},
				"satellite":   {Name: "Not installed"},
			},
		},
	})
	if ctx.ByName["alias"] == nil || ctx.ByName["alias"] != ctx.ByName["first"] {
		t.Fatal("configured alias not resolved")
	}

	w := httptest.NewRecorder()
	ctx.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/maps", nil))

	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected /api/maps response: %d %v", w.Code, w.Header())
	}

	const want = `[{
  "index": 0,
  "layer_info": {
    "topographic": {
      "provider": "local",
      "name": "Local",
      "zoom": 3
    }
  },
  "name": "first",
  "id": 42,
  "zoom": 3,
  "size": 5120,
  "no_satellite": true
}, {
  "layer_info": {
    "satellite": {
      "provider": "shared",
      "name": "Shared",
      "zoom": 4,
      "tile_size": 512
    }
  },
  "name": "second",
  "id": 0,
  "zoom": 4,
  "size": 0,
  "no_topographic": true
}]`

	var expected bytes.Buffer

	if err := json.Compact(&expected, []byte(want)); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(bytes.TrimSpace(w.Body.Bytes()), expected.Bytes()) {
		t.Fatalf("unexpected /api/maps response: %s", w.Body)
	}
}
