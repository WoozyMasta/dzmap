// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package processor downloads and normalizes map inputs.
package processor

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/woozymasta/dzmap/internal/geo"
)

// Markers is the requested set of thematic outputs for one source grid.
type Markers struct {
	Bounds   *geo.Bounds
	Datasets []string
	Size     int
}

// markerProperties contains portable, presentation-independent attributes.
type markerProperties struct {
	Type     string  `json:"type"`
	Name     string  `json:"name,omitempty"`
	Category string  `json:"category,omitempty"`
	Class    string  `json:"class,omitempty"`
	X        float64 `json:"x"`
	Z        float64 `json:"z"`
	Radius   float64 `json:"radius,omitempty"`
}

// markerWriter builds the requested collections in a single traversal of a provider export.
type markerWriter struct {
	controls controlPoints
	outputs  map[string]*bytes.Buffer
	seen     map[[12]byte]int
	bounds   *geo.Bounds
	size     float64
}

// Decode reads one complete input. Empty optional themes are absent from the result.
func (m Markers) Decode(data []byte, format string) (map[string][]byte, error) {
	w := markerWriter{
		size:    float64(m.Size),
		bounds:  m.Bounds,
		outputs: make(map[string]*bytes.Buffer),
		seen:    make(map[[12]byte]int),
	}
	if m.Size <= 0 {
		return nil, fmt.Errorf("missing world size for %s", format)
	}

	for _, name := range m.Datasets {
		w.outputs[name] = new(bytes.Buffer)
	}

	var err error

	switch format {
	case "xam":
		err = w.xam(data)

	case "izurvive":
		err = w.cities(data)

	case "izurvive-loot":
		err = w.loot(data)

	default:
		return nil, fmt.Errorf("unknown marker format %q", format)
	}

	if err != nil {
		return nil, err
	}

	result := make(map[string][]byte)

	for name, buf := range w.outputs {
		if buf.Len() == 0 {
			continue
		}

		buf.WriteString("]}\n")

		result[name] = buf.Bytes()
	}

	return result, nil
}

// point filters off-map candidates before projection.
// Clamping would pile them up along the edges.
func (w *markerWriter) point(layer string, u, v float64, p markerProperties) error {
	if w.controls != nil {
		w.controls.record(u, v, p)

		return nil
	}

	buf := w.outputs[layer]
	if buf == nil {
		return nil
	}

	x, z := w.bounds.Game(u, v, w.size)
	if x < 0 || z < 0 || x > w.size || z > w.size {
		return nil
	}

	p.X = math.Round(x*1000) / 1000
	p.Z = math.Round(z*1000) / 1000
	p.Type = normalizeType(p.Type)
	lon, lat := geo.GameToMetricZ(x, z, w.size)

	feature := struct {
		Type       string           `json:"type"`
		ID         string           `json:"id"`
		Geometry   geo.Geometry     `json:"geometry"`
		Properties markerProperties `json:"properties"`
	}{
		Type:       "Feature",
		Properties: p,
		Geometry: geo.Geometry{
			Type:        "Point",
			Coordinates: []float64{math.Round(lon*1e7) / 1e7, math.Round(lat*1e7) / 1e7},
		},
	}

	key := fmt.Sprintf("%s/%s/%s/%s/%.3f/%.3f", layer, p.Type, p.Class, p.Name, p.X, p.Z)
	sum := sha256.Sum256([]byte(key))
	id := [12]byte(sum[:12])
	feature.ID = hex.EncodeToString(id[:])

	if n := w.seen[id]; n > 0 {
		feature.ID += "-" + strconv.Itoa(n)
	}

	w.seen[id]++

	encoded, err := json.Marshal(feature)
	if err != nil {
		return err
	}

	if buf.Len() == 0 {
		buf.WriteString(`{"type":"FeatureCollection","features":[`)
	} else {
		buf.WriteByte(',')
	}

	buf.Write(encoded)

	return nil
}

// normalizeType folds provider-specific spellings into stable filter names.
func normalizeType(kind string) string {
	kind = strings.ToLower(kind)
	switch kind {
	case "waterpump", "watertrough", "waterspring", "watertruck", "watertower":
		return "water_" + kind[5:]

	case "brickwell":
		return "well"

	case "fuelstation":
		return "fuel_station"

	case "playerspawnfresh", "playerspawnhop", "playerspawntravel", "playerspawnsafe":
		return strings.TrimPrefix(kind, "playerspawn")

	case "staticcontamination", "contaminatedarea_static":
		return "contamination_static"

	case "dynamiccontamination", "contaminatedarea_dynamic":
		return "contamination_dynamic"

	case "helicrash", "helicrashbig", "statichelicrash":
		return "helicrash"
	}

	return strings.TrimPrefix(kind, "trajectory")
}
