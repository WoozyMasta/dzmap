// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// xamGroup covers both point groups and circular areas on the 256-unit grid.
type xamGroup struct {
	Category string            `json:"f"`
	Kind     string            `json:"w"`
	Points   []json.RawMessage `json:"p"`
	Radius   float64           `json:"r"`
}

// xam decodes the common versioned document once, in deterministic class order.
func (w *markerWriter) xam(data []byte) error {
	var root struct {
		Markers *struct {
			Icons     map[string]xamGroup `json:"icons"`
			Areas     map[string]xamGroup `json:"areas"`
			Locations []struct {
				Kind     string    `json:"w"`
				Names    []string  `json:"s"`
				Position []float64 `json:"p"`
			} `json:"locations"`
		} `json:"markers"`
	}

	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}

	m := root.Markers
	if m == nil {
		return errors.New("missing Xam markers")
	}

	for _, loc := range m.Locations {
		if len(loc.Position) != 2 || len(loc.Names) == 0 {
			return errors.New("invalid Xam location")
		}

		err := w.point(
			"locations",
			loc.Position[1]/256,
			1+loc.Position[0]/256,
			markerProperties{Name: loc.Names[0], Type: loc.Kind},
		)
		if err != nil {
			return err
		}
	}

	for index, groups := range []map[string]xamGroup{m.Icons, m.Areas} {
		for _, class := range slices.Sorted(maps.Keys(groups)) {
			group := groups[class]
			if index == 1 {
				group.Category = "area"
			}

			layer, kind := group.theme(class)
			if w.outputs[layer] == nil && w.controls == nil {
				continue
			}

			for _, raw := range group.Points {
				pos, radius, err := group.position(raw, w.size)
				if err != nil {
					return fmt.Errorf("decode Xam %s: %w", class, err)
				}

				err = w.point(layer, pos[1]/256, 1+pos[0]/256, markerProperties{
					Type:     kind,
					Category: group.Category,
					Class:    class,
					Radius:   radius,
				})
				if err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// position also accepts sparse tuples, encoded by Xam as numeric object keys.
func (g *xamGroup) position(raw json.RawMessage, size float64) ([]float64, float64, error) {
	var parts [2]json.RawMessage

	if raw[0] == '{' {
		var sparse map[string]json.RawMessage

		if err := json.Unmarshal(raw, &sparse); err != nil {
			return nil, 0, err
		}

		parts[0], parts[1] = sparse["0"], sparse["1"]
	} else if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, 0, err
	}

	var pos []float64

	if json.Unmarshal(parts[0], &pos) != nil || len(pos) != 2 {
		return nil, 0, errors.New("invalid position")
	}

	radius := g.Radius * size / 256
	if g.Category == "animal" && parts[1] != nil {
		if err := json.Unmarshal(parts[1], &radius); err != nil {
			return nil, 0, err
		}
	}

	if g.Kind == "infected" && parts[1] != nil {
		var params []float64

		if err := json.Unmarshal(parts[1], &params); err != nil {
			return nil, 0, err
		}

		if len(params) > 0 {
			radius = params[0]
		}
	}

	return pos, radius, nil
}

// theme separates usage classes from marker detail levels.
func (g *xamGroup) theme(class string) (string, string) {
	switch g.Category {
	case "food":
		if strings.HasPrefix(g.Kind, "water") || g.Kind == "brickwell" {
			return "water", g.Kind
		}

		return "vegetation", g.Kind

	case "vehicle":
		return "vehicles", g.Kind

	case "animal":
		return "animals", g.Kind

	case "area":
		return "zones", g.Kind

	case "landmark":
		return "poi", g.Kind
	}

	if strings.HasPrefix(g.Kind, "playerspawn") {
		return "spawns", g.Kind
	}

	switch g.Kind {
	case "infected":
		return "infected", g.Kind

	case "dynamic", "helicrash", "helicrashbig", "airdrop", "bonfire", "cultcrash":
		return "events", g.Kind

	case "low", "medium", "high", "store", "bunker", "deerstand", "feedshack":
		if strings.Contains(class, "hospital") {
			return "buildings", "hospital"
		}

		return "buildings", g.Category

	default:
		return "poi", g.Kind
	}
}
