// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"context"
	"errors"
	"image"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// repair reads only original neighbours, never recursively repaired tiles.
func (r *Raster) repair(ctx context.Context, c TileCoordinate) (image.Image, string, error) {
	if c.Z < r.Zoom {
		img, err := r.fromChildren(ctx, c)
		if err != nil && !errors.Is(err, errRetriesExhausted) {
			return nil, "", err
		}

		if img != nil {
			return img, "children", nil
		}
	}

	if c.Z == 0 {
		return nil, "", errors.New("no complete set of children for root tile")
	}

	parent := TileCoordinate{Z: c.Z - 1, X: c.X / 2, Y: c.Y / 2}

	src, err := r.download(ctx, buildURL(r.Source, parent), true)
	if err != nil {
		return nil, "", err
	}

	if src == nil {
		return nil, "", errors.New("missing parent tile")
	}

	dst := image.NewRGBA(src.Bounds())
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, quadrant(src.Bounds(), c), draw.Src, nil)

	return dst, "parent", nil
}

// fromChildren scales each child directly into its quadrant to bound memory.
// An incomplete mosaic is discarded in favour of the parent.
func (r *Raster) fromChildren(ctx context.Context, c TileCoordinate) (image.Image, error) {
	var dst *image.RGBA

	for _, child := range children([]TileCoordinate{c}) {
		src, err := r.download(ctx, buildURL(r.Source, child), true)
		if err != nil || src == nil {
			return nil, err
		}

		if dst == nil {
			dst = image.NewRGBA(src.Bounds())
		}

		xdraw.CatmullRom.Scale(dst, quadrant(dst.Bounds(), child), src, src.Bounds(), draw.Src, nil)
	}

	return dst, nil
}

// quadrant uses XYZ coordinates even when the source URL uses inverted TMS rows.
func quadrant(bounds image.Rectangle, child TileCoordinate) image.Rectangle {
	mid := bounds.Min.Add(bounds.Size().Div(2))
	if child.X%2 == 0 {
		bounds.Max.X = mid.X
	} else {
		bounds.Min.X = mid.X
	}

	if child.Y%2 == 0 {
		bounds.Max.Y = mid.Y
	} else {
		bounds.Min.Y = mid.Y
	}

	return bounds
}
