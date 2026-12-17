// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"github.com/woozymasta/dzmap/internal/geo"
)

// TestSharedThemes checks axis conversion, sparse tuples, radius units and repeatable output.
func TestSharedThemes(t *testing.T) {
	data := []byte(`{
  "markers": {
    "icons": {
      "well": {
        "w": "waterpump",
        "f": "food",
        "p": [{
            "0": [-128, 64],
            "2": []
          },
          [
            [-128, 64]
          ]
        ]
      },
      "tree": {
        "w": "apple",
        "f": "food",
        "p": [
          [
            [-100, 200]
          ]
        ]
      }
    },
    "areas": {
      "area": {
        "w": "staticcontamination",
        "r": 2,
        "p": [
          [
            [-100, 100]
          ]
        ]
      }
    }
  }
}`)
	m := Markers{Size: 2560, Datasets: []string{"water", "zones", "animals"}}

	out, err := m.Decode(data, "xam")
	if err != nil {
		t.Fatal(err)
	}

	if len(out) != 2 || !bytes.Contains(out["zones"], []byte(`"radius":20`)) {
		t.Fatalf("unexpected themes: %s", out)
	}

	var water struct {
		Features []struct {
			ID         string           `json:"id"`
			Properties markerProperties `json:"properties"`
		} `json:"features"`
	}

	if err := json.Unmarshal(out["water"], &water); err != nil {
		t.Fatal(err)
	}

	if len(water.Features) != 2 || water.Features[0].ID == water.Features[1].ID {
		t.Fatal("missing or duplicate feature ID")
	}

	p := water.Features[0].Properties
	if p.X != 640 || p.Z != 1280 || p.Type != "water_pump" {
		t.Fatal(p)
	}

	m.Datasets = []string{"water"}
	again, err := m.Decode(data, "xam")

	if err != nil || !bytes.Equal(again["water"], out["water"]) {
		t.Fatal("unstable water output", err)
	}
}

// TestLootSections distinguishes event candidates, animal territories, areas and static objects.
func TestLootSections(t *testing.T) {
	data := []byte(`{
  "events": [{
    "name": "PlayerSpawn",
    "types": [{
      "name": "PlayerSpawnFresh",
      "positions": [
        [0, 0]
      ]
    }]
  }],
  "static": [{
    "name": "Water",
    "types": [{
      "name": "WaterPump",
      "objects": [{
        "name": "well",
        "positions": [
          [0, 0, 1, []]
        ]
      }]
    }]
  }],
  "animals": [{
    "types": [{
      "name": "Deer",
      "territories": [
        [{
          "position": [0, 0],
          "r": 90
        }]
      ]
    }]
  }],
  "areas": [{
    "types": [{
      "objects": [{
        "name": "area",
        "positions": [{
          "position": [0, 0],
          "dayzRadius": 100
        }]
      }]
    }]
  }]
}`)
	m := Markers{
		Size:     1000,
		Bounds:   &geo.Bounds{MinX: 100, MaxX: 500, MaxZ: 800},
		Datasets: []string{"spawns", "water", "animals", "zones"},
	}

	out, err := m.Decode(data, "izurvive-loot")
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"spawns":  `"type":"fresh"`,
		"water":   `"type":"water_pump"`,
		"animals": `"radius":90`,
		"zones":   `"radius":100`,
	}
	for key, part := range want {
		if !bytes.Contains(out[key], []byte(part)) ||
			!bytes.Contains(out[key], []byte(`"x":300,"z":400`)) {
			t.Error(key, string(out[key]))
		}
	}
}

// TestCalibration uses independent control points and rejects degenerate fits.
func TestCalibration(t *testing.T) {
	samples := make([]control, 0, 24)

	for i := range 24 {
		u, v := float64(i)/24, float64((7*i)%23)/23
		samples = append(samples, control{from: [2]float64{u, v}, to: [2]float64{u*1200 - 10, v*1150 + 5}})
	}

	samples[1].to[0] += 300

	result, err := calibrate(samples)
	if err != nil {
		t.Fatal(err)
	}

	if result.Checked != 8 || result.Max > 1e-6 || math.Abs(result.Bounds.MaxX-1190) > 1e-6 {
		t.Fatalf("%+v", result)
	}

	for _, bad := range [][]control{samples[:6], make([]control, 20)} {
		if _, err := calibrate(bad); err == nil {
			t.Fatal("unreliable calibration accepted")
		}
	}
}
