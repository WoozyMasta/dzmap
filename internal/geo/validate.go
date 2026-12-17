// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package geo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

// Check validates a dataset, including each feature and its coordinate nesting.
func Check(data []byte) error {
	_, err := process(data, nil, 0)

	return err
}

// Transform preserves custom properties and projects every vertex, including holes.
func Transform(data []byte, bounds *Bounds, size float64) ([]byte, error) {
	if bounds == nil {
		return data, nil
	}

	if size <= 0 || bounds.Validate() != nil {
		return nil, errors.New("invalid GeoJSON calibration")
	}

	return process(data, bounds, size)
}

// process keeps opaque attributes out of the coordinate decoder.
func process(data []byte, bounds *Bounds, size float64) ([]byte, error) {
	var doc struct {
		Type     string            `json:"type"`
		Features []json.RawMessage `json:"features"`
	}

	if json.Unmarshal(data, &doc) != nil ||
		doc.Type != "FeatureCollection" ||
		doc.Features == nil {
		return nil, errors.New("expected a GeoJSON FeatureCollection with a features array")
	}

	for i, raw := range doc.Features {
		var feature struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
			Geometry   struct {
				Type        string `json:"type"`
				Coordinates any    `json:"coordinates"`
			} `json:"geometry"`
		}

		if json.Unmarshal(raw, &feature) != nil || feature.Type != "Feature" {
			return nil, fmt.Errorf("invalid GeoJSON feature %d", i)
		}

		props := feature.Properties
		if len(props) == 0 || (props[0] != '{' && !bytes.Equal(props, []byte("null"))) {
			return nil, fmt.Errorf("invalid properties in feature %d", i)
		}

		g := feature.Geometry
		if err := geometry(g.Type, g.Coordinates, bounds, size); err != nil {
			return nil, fmt.Errorf("feature %d: %w", i, err)
		}

		if bounds == nil {
			continue
		}

		var fields map[string]json.RawMessage

		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}

		delete(fields, "bbox")

		encoded, err := json.Marshal(g)
		if err != nil {
			return nil, err
		}

		fields["geometry"] = encoded

		doc.Features[i], err = json.Marshal(fields)
		if err != nil {
			return nil, err
		}
	}

	if bounds == nil {
		return data, nil
	}

	return json.Marshal(doc)
}

// geometry checks RFC 7946 positions and normalizes winding on reprojection.
func geometry(kind string, coords any, b *Bounds, size float64) error {
	a, ok := coords.([]any)
	if !ok || len(a) == 0 {
		return errors.New("missing coordinates")
	}

	var child string

	switch kind {
	case "Point":
		if len(a) < 2 || len(a) > 3 {
			return errors.New("invalid position length")
		}

		lon, lonOK := a[0].(float64)
		lat, latOK := a[1].(float64)

		if !lonOK || !latOK || math.Abs(lon) > 180 || math.Abs(lat) > 90 {
			return errors.New("invalid longitude or latitude")
		}

		if len(a) == 3 {
			if _, ok := a[2].(float64); !ok {
				return errors.New("invalid elevation")
			}
		}

		if b != nil {
			u, v := Unit(lon, lat)
			x, z := b.Game(u, v, size)
			// Rounded tile-edge vertices can be a fraction of a millimeter outside the grid.
			if x < -0.001 || x > size+0.001 || z < -0.001 || z > size+0.001 {
				return errors.New("calibrated vertex outside world")
			}

			a[0], a[1] = GameToMetricZ(max(0, min(size, x)), max(0, min(size, z)), size)
		}

		return nil

	case "LineString", "MultiPoint":
		if kind == "LineString" && len(a) < 2 {
			return errors.New("short line")
		}

		child = "Point"

	case "MultiLineString", "Polygon":
		child = "LineString"

	case "MultiPolygon":
		child = "Polygon"

	default:
		return fmt.Errorf("unsupported geometry %q", kind)
	}

	for i, c := range a {
		if err := geometry(child, c, b, size); err != nil {
			return err
		}

		if kind == "Polygon" {
			if err := ring(c, i == 0, b != nil); err != nil {
				return err
			}
		}
	}

	return nil
}

// ring receives an already checked line of numeric positions.
func ring(value any, outer, orient bool) error {
	r := value.([]any)
	if len(r) < 4 || !slices.Equal(r[0].([]any), r[len(r)-1].([]any)) {
		return errors.New("short or open polygon ring")
	}

	var area float64

	for i := 1; i < len(r); i++ {
		a, b := r[i-1].([]any), r[i].([]any)
		area += a[0].(float64)*b[1].(float64) - b[0].(float64)*a[1].(float64)
	}

	if area == 0 {
		return errors.New("degenerate polygon ring")
	}

	if orient && (area > 0) != outer {
		slices.Reverse(r)
	}

	return nil
}
