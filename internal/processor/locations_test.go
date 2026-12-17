// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"encoding/json"
	"testing"

	"github.com/woozymasta/dzmap/internal/geo"
)

// TestIzurviveLocations verifies that nameEN reaches the output feature.
func TestIzurviveLocations(t *testing.T) {
	src := []byte(`[{"nameEN":"Town","type":"City","lat":1,"lng":2}]`)
	markers := Markers{Size: 15360, Datasets: []string{"locations"}}

	outputs, err := markers.Decode(src, "izurvive")
	if err != nil {
		t.Fatal(err)
	}

	var fc geo.FeatureCollection

	data := outputs["locations"]
	if err := json.Unmarshal(data, &fc); err != nil {
		t.Fatal(err)
	}

	if len(fc.Features) != 1 || fc.Features[0].Properties["name"] != "Town" {
		t.Fatalf("unexpected GeoJSON: %s", data)
	}
}
