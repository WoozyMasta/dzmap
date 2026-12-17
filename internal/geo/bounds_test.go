// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package geo

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
)

// TestBoundsRoundTrip checks both axes and the southwest origin.
func TestBoundsRoundTrip(t *testing.T) {
	const size = 15360

	for _, p := range [][2]float64{
		{0, 0},
		{size, 0},
		{0, size},
		{size, size},
		{459.23, 7812.32},
	} {
		u, v := Unit(GameToMetricZ(p[0], p[1], size))
		x, z := (*Bounds)(nil).Game(u, v, size)

		if math.Hypot(p[0]-x, p[1]-z) > 1e-5 {
			t.Fatal(p, x, z)
		}
	}
}

// TestGeoJSON checks nested holes, open rings, invalid positions and foreign fields.
func TestGeoJSON(t *testing.T) {
	data := []byte(`{
  "type": "FeatureCollection",
  "features": [{
    "id": 17,
    "type": "Feature",
    "properties": {
      "tier": 999
    },
    "geometry": {
      "type": "MultiPolygon",
      "coordinates": [
        [
          [
            [0, 0],
            [2, 0],
            [2, 2],
            [0, 2],
            [0, 0]
          ],
          [
            [0.5, 0.5],
            [0.5, 1],
            [1, 1],
            [1, 0.5],
            [0.5, 0.5]
          ]
        ]
      ]
    }
  }]
}`)
	bounds := Bounds{MaxX: 500, MaxZ: 500}

	projected, err := Transform(data, &bounds, 1000)
	if err != nil {
		t.Fatal(err)
	}

	if err := Check(projected); err != nil {
		t.Fatal(err)
	}

	for _, part := range []string{`"id":17`, `"tier":999`} {
		if !bytes.Contains(projected, []byte(part)) {
			t.Fatalf("missing %s in %s", part, projected)
		}
	}

	var doc struct {
		Features []struct {
			Geometry struct {
				Coordinates [][][][2]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}

	if err := json.Unmarshal(projected, &doc); err != nil {
		t.Fatal(err)
	}

	rings := doc.Features[0].Geometry.Coordinates[0]
	if len(rings) != 2 ||
		math.Abs(rings[0][0][0]+90) > 1e-8 ||
		math.Abs(rings[1][0][0]+89.75) > 1e-8 {
		t.Fatalf("unexpected projected rings: %v", rings)
	}

	var compact bytes.Buffer

	if err := json.Compact(&compact, data); err != nil {
		t.Fatal(err)
	}

	first := []byte("[0,0]")
	if !bytes.Contains(compact.Bytes(), first) {
		t.Fatal("missing ring origin in GeoJSON fixture")
	}

	for _, bad := range []string{
		"[1,2]", "[null,0]", "[181,0]", "[0,91]", "[0]",
	} {
		if Check(bytes.Replace(compact.Bytes(), first, []byte(bad), 1)) == nil {
			t.Errorf("accepted %s", bad)
		}
	}

	if Check([]byte(`{"type":"FeatureCollection"}`)) == nil {
		t.Error("accepted a missing features array")
	}
}
