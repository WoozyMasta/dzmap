// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package geo

import (
	"errors"
	"math"
)

// Bounds describes the source grid in target game meters, starting at its southwest corner.
type Bounds struct {
	// MinX is the game X coordinate of the western edge.
	MinX float64 `json:"min_x"`

	// MinZ is the game Z coordinate of the southern edge.
	MinZ float64 `json:"min_z"`

	// MaxX is the game X coordinate of the eastern edge.
	MaxX float64 `json:"max_x"`

	// MaxZ is the game Z coordinate of the northern edge.
	MaxZ float64 `json:"max_z"`
}

// Validate checks a complete calibration before processing the source.
func (b Bounds) Validate() error {
	if !(b.MaxX > b.MinX && b.MaxZ > b.MinZ) ||
		math.IsInf(b.MaxX-b.MinX, 0) ||
		math.IsInf(b.MaxZ-b.MinZ, 0) {
		return errors.New("expected finite bounds with positive width and height")
	}

	return nil
}

// Game maps a unit square to the game world. Uncalibrated sources span the world.
func (b *Bounds) Game(u, v, size float64) (x, z float64) {
	if b == nil {
		return u * size, v * size
	}

	return b.MinX + u*(b.MaxX-b.MinX), b.MinZ + v*(b.MaxZ-b.MinZ)
}

// Unit reverses the web projection before applying any planar correction.
func Unit(lon, lat float64) (u, v float64) {
	return (lon + 180) / 360, .5 + math.Asinh(math.Tan(lat*math.Pi/180))/(2*math.Pi)
}
