// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/woozymasta/dzmap/internal/geo"
)

// Calibration reports the fitted source grid and its accuracy on held-out points.
type Calibration struct {
	// Bounds gives the estimated extent of the source grid in game meters.
	Bounds geo.Bounds `json:"bounds"`

	// Fit counts the matched points used to estimate the bounds.
	Fit int `json:"fit_points"`

	// Checked counts the matched points reserved for independent validation.
	Checked int `json:"check_points"`

	// Median is the median position error across validation points in meters.
	Median float64 `json:"median_error_m"`

	// P90 is the 90th percentile of validation errors in meters.
	P90 float64 `json:"p90_error_m"`

	// Max is the largest position error among validation points in meters.
	Max float64 `json:"max_error_m"`
}

// controlPoints retains only unambiguous English labels and object classes.
type controlPoints map[string]*[2]float64

// control matches a normalized input position to a reference in game meters.
type control struct {
	from [2]float64 // Normalized source coordinates (u, v).
	to   [2]float64 // Reference coordinates (X, Z) in game meters.
}

// record permanently marks repeated names as ambiguous.
func (points controlPoints) record(u, v float64, p markerProperties) {
	key := "class/" + strings.ToLower(p.Class)
	if p.Class == "" {
		if p.Name == "" {
			return
		}

		key = "name/" + strings.ToLower(p.Name)
	}

	if _, ok := points[key]; ok {
		points[key] = nil

		return
	}

	points[key] = &[2]float64{u, v}
}

// Calibrate estimates bounds for a single iZurvive export relative to an Xam map.
// It never pairs unrelated points by proximity or writes the result into a catalog.
func Calibrate(reference, source []byte) (Calibration, error) {
	var head struct {
		Info struct {
			Size int `json:"size"`
		} `json:"info"`
	}

	if json.Unmarshal(reference, &head) != nil || head.Info.Size <= 0 {
		return Calibration{}, errors.New("expected Xam info.size")
	}

	size := float64(head.Info.Size)
	ref := markerWriter{size: size, controls: make(controlPoints)}

	if err := ref.xam(reference); err != nil {
		return Calibration{}, err
	}

	target := markerWriter{size: size, controls: make(controlPoints)}
	decode := target.loot

	if bytes.HasPrefix(bytes.TrimSpace(source), []byte("[")) {
		decode = target.cities
	}

	if err := decode(source); err != nil {
		return Calibration{}, err
	}

	pairs := make([]control, 0, len(target.controls))
	for _, key := range slices.Sorted(maps.Keys(target.controls)) {
		from, to := target.controls[key], ref.controls[key]
		if from == nil || to == nil {
			continue
		}

		pairs = append(pairs, control{from: *from, to: [2]float64{to[0] * size, to[1] * size}})
	}

	return calibrate(pairs)
}

// calibrate reserves one third of the matched objects for independent validation.
func calibrate(pairs []control) (Calibration, error) {
	if len(pairs) < 12 {
		return Calibration{}, fmt.Errorf("only %d unique matches, need at least 12", len(pairs))
	}

	var fit, check []control

	for i, p := range pairs {
		if i%3 == 0 {
			check = append(check, p)
		} else if len(fit) < 256 {
			fit = append(fit, p)
		}
	}

	minX, maxX := fitAxis(fit, 0)
	minZ, maxZ := fitAxis(fit, 1)
	bounds := geo.Bounds{MinX: minX, MinZ: minZ, MaxX: maxX, MaxZ: maxZ}

	if err := bounds.Validate(); err != nil {
		return Calibration{}, errors.New("insufficient spread or incompatible control points")
	}

	residuals := make([]float64, len(check))
	for i, p := range check {
		x, z := bounds.Game(p.from[0], p.from[1], 1)
		residuals[i] = math.Hypot(x-p.to[0], z-p.to[1])
	}

	mid := median(residuals)

	return Calibration{
		Bounds:  bounds,
		Fit:     len(fit),
		Checked: len(check),
		Median:  mid,
		P90:     residuals[(9*len(check)-1)/10],
		Max:     residuals[len(check)-1],
	}, nil
}

// fitAxis uses median pairwise slopes, excluding short baselines sensitive to rounding.
func fitAxis(points []control, axis int) (float64, float64) {
	slopes := make([]float64, 0, len(points)*(len(points)-1)/2)
	for i, a := range points {
		for _, b := range points[:i] {
			span := a.from[axis] - b.from[axis]
			if math.Abs(span) >= .08 {
				slopes = append(slopes, (a.to[axis]-b.to[axis])/span)
			}
		}
	}

	if len(slopes) < 3 {
		return 0, 0
	}

	scale := median(slopes)
	offsets := make([]float64, len(points))

	for i, p := range points {
		offsets[i] = p.to[axis] - p.from[axis]*scale
	}

	start := median(offsets)

	return start, start + scale
}

// median sorts the nonempty sample in place.
func median(values []float64) float64 {
	slices.Sort(values)

	return (values[len(values)/2] + values[(len(values)-1)/2]) / 2
}
