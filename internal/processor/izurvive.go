// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/woozymasta/dzmap/internal/geo"
)

// izGroup contains one category in a loot map section.
type izGroup struct {
	Name  string `json:"name"`
	Types []struct {
		Name      string      `json:"name"`
		Positions [][]float64 `json:"positions"`
		Objects   []struct {
			Name      string            `json:"name"`
			Positions []json.RawMessage `json:"positions"`
		} `json:"objects"`
		Territories [][]struct {
			Position []float64 `json:"position"`
			Radius   float64   `json:"r"`
		} `json:"territories"`
	} `json:"types"`
}

// cities reads iZurvive's independent citynames file.
func (w *markerWriter) cities(data []byte) error {
	var locs []struct {
		Lat  *float64 `json:"lat"`
		Lng  *float64 `json:"lng"`
		Name string   `json:"nameEN"` //nolint:tagliatelle // iZurvive field.
		Kind string   `json:"type"`
	}

	if err := json.Unmarshal(data, &locs); err != nil {
		return err
	}

	if locs == nil {
		return errors.New("expected city names array")
	}

	for _, loc := range locs {
		if loc.Lat == nil || loc.Lng == nil {
			return errors.New("missing city coordinates")
		}

		err := w.izPoint(
			"locations",
			[]float64{*loc.Lat, *loc.Lng},
			markerProperties{Name: loc.Name, Type: loc.Kind},
		)
		if err != nil {
			return err
		}
	}

	return nil
}

// loot visits supported sections in a fixed order and ignores non-spatial catalog data.
func (w *markerWriter) loot(data []byte) error {
	var doc map[string]json.RawMessage

	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}

	found := false

	for _, section := range []string{
		"static", "events", "animals", "nature", "areas", "infected",
	} {
		if w.controls != nil && section != "static" {
			continue
		}

		if doc[section] == nil {
			continue
		}

		found = true

		var groups []izGroup

		if err := json.Unmarshal(doc[section], &groups); err != nil {
			return fmt.Errorf("%s: %w", section, err)
		}

		for i := range groups {
			if err := w.izGroup(section, &groups[i]); err != nil {
				return fmt.Errorf("%s: %w", section, err)
			}
		}
	}

	if !found {
		return errors.New("missing iZurvive loot map sections")
	}

	return nil
}

// izGroup reads each geometry from its owning level to avoid repeating event candidates per object.
func (w *markerWriter) izGroup(section string, g *izGroup) error {
	for i := range g.Types {
		t := &g.Types[i]
		theme := izTheme(section, g.Name, t.Name)

		if w.outputs[theme] == nil && w.controls == nil {
			continue
		}

		props := markerProperties{Type: t.Name, Category: strings.ToLower(g.Name)}
		for _, pos := range t.Positions {
			if err := w.izPoint(theme, pos, props); err != nil {
				return err
			}
		}

		for _, territory := range t.Territories {
			for _, zone := range territory {
				props.Radius = zone.Radius
				if err := w.izPoint(theme, zone.Position, props); err != nil {
					return err
				}
			}
		}

		for _, obj := range t.Objects {
			props.Class = strings.ToLower(obj.Name)
			for _, raw := range obj.Positions {
				pos, radius, err := izPosition(raw, section)
				if err != nil {
					return err
				}

				if section == "areas" {
					props.Type = obj.Name
				}

				props.Radius = radius
				if err := w.izPoint(theme, pos, props); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// izPosition ignores heterogeneous loot metadata following the first two numbers.
func izPosition(raw json.RawMessage, section string) ([]float64, float64, error) {
	if section == "areas" {
		var area struct {
			Position []float64 `json:"position"`
			Radius   float64   `json:"dayzRadius"` //nolint:tagliatelle // iZurvive field.
		}

		if err := json.Unmarshal(raw, &area); err != nil {
			return nil, 0, err
		}

		return area.Position, area.Radius, nil
	}

	var pair [2]*float64

	if json.Unmarshal(raw, &pair) != nil || pair[0] == nil || pair[1] == nil {
		return nil, 0, errors.New("invalid object position")
	}

	return []float64{*pair[0], *pair[1]}, 0, nil
}

// izPoint reverses iZurvive's latitude-first representation.
func (w *markerWriter) izPoint(theme string, pos []float64, props markerProperties) error {
	if len(pos) != 2 || math.Abs(pos[0]) > 90 {
		return errors.New("invalid marker position")
	}

	u, v := geo.Unit(pos[1], pos[0])

	return w.point(theme, u, v, props)
}

// izTheme routes provider categories to the common dataset names.
func izTheme(section, group, kind string) string {
	switch section {
	case "static":
		switch group {
		case "Landmark":
			return "poi"

		case "Water":
			return "water"

		case "Wreck":
			return "vehicles"
		}

		if kind == "Fuelstation" {
			return "poi"
		}

		return "buildings"

	case "events":
		switch group {
		case "Vehicle":
			return "vehicles"

		case "PlayerSpawn":
			return "spawns"
		}

	case "nature":
		return "vegetation"

	case "areas":
		return "zones"
	}

	return section
}
