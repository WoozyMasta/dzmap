// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package geo handles geographic data structures and coordinate conversions.
package geo

// FeatureCollection represents a collection of geographic features.
// It follows the standard GeoJSON structure.
type FeatureCollection struct {
	// Type identifies a GeoJSON FeatureCollection.
	Type string `json:"type"`

	// Features lists the locations in source order.
	Features []Feature `json:"features"`
}

// Feature represents a single geographic feature with geometry and properties.
type Feature struct {
	// Properties holds the location name, category and optional source metadata.
	Properties map[string]any `json:"properties"`

	// Type identifies a GeoJSON Feature.
	Type string `json:"type"`

	// Geometry positions the location on the map.
	Geometry Geometry `json:"geometry"`
}

// Geometry represents a location point.
type Geometry struct {
	// Type identifies a GeoJSON Point.
	Type string `json:"type"`

	// Coordinates stores longitude followed by latitude in degrees.
	Coordinates []float64 `json:"coordinates"`
}
