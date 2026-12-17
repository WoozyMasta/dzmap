// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // Register JPEG decoding for image.Decode.
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/kolesa-team/go-webp/v2/encoder"
	"github.com/kolesa-team/go-webp/v2/webp"
	"github.com/rs/zerolog/log"
	"github.com/woozymasta/dzmap/internal/registry"
	_ "github.com/woozymasta/png" // Register PNG decoding for image.Decode.
	_ "golang.org/x/image/bmp"    // Register BMP decoding for image.Decode.
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff" // Register TIFF decoding for image.Decode.
)

const (
	// Quality applies to every raster source including upstream WebP.
	Quality = 75
	// Method chooses the compression effort for all generated tiles.
	Method = 6
)

// Raster describes one layer, with bounded parallelism and ordered output.
type Raster struct {
	cooldown sourceCooldown              // Shared by all workers of this layer.
	Client   *http.Client                // Connection pool shared across maps.
	Progress func(zoom, done, total int) // Serialized updates for each discovered level.
	Source   string                      // Tile template or whole image.
	Repaired []string                    // Coordinates and repair methods in archive order.
	Zoom     int                         // Highest requested zoom.
	TileSize int                         // Pixel width for whole-image slicing.
	Workers  int                         // Concurrent requests and encodes.
	NoRepair bool                        // Fail if a tile exhausts its retries.
}

// TileCoordinate locates a tile on the XYZ grid.
type TileCoordinate struct {
	Z int // Zoom level.
	X int // Column.
	Y int // Row.
}

// result carries one encoded tile or a missing-tile sentinel.
type result struct {
	err    error  // Request or encoding failure.
	repair string // Empty for original tiles.
	data   []byte // Nil for placeholders and 404 responses.
}

// tileJob owns its output slot until the ordered writer consumes it.
type tileJob struct {
	out   chan result    // Single response, buffered for early cancellation.
	coord TileCoordinate // Grid position for this request.
}

// Template reports whether a source is addressed by tile coordinates.
func Template(source string) bool {
	return strings.Contains(source, "{z}") || strings.Contains(source, "{x}")
}

// Write emits canonical USTAR entries. The caller owns compression and publication.
func (r *Raster) Write(ctx context.Context, dst io.Writer) error {
	r.Repaired = nil

	if r.Zoom < 0 || r.Zoom > 8 || r.Workers < 1 || r.Workers > 256 {
		return errors.New("invalid zoom or worker count")
	}

	var source image.Image

	if !Template(r.Source) {
		if r.TileSize < 1 || r.TileSize > 4096 || r.TileSize<<r.Zoom > 16384 {
			return errors.New("invalid whole-image dimensions")
		}

		img, err := r.load(ctx)
		if err != nil {
			return err
		}

		source = img
	}

	tw := tar.NewWriter(dst)
	coords := []TileCoordinate{{}}

	var size int64

	for z := 0; z <= r.Zoom && len(coords) > 0; z++ {
		var scaled *image.RGBA

		if source != nil {
			edge := r.TileSize << z
			scaled = image.NewRGBA(image.Rect(0, 0, edge, edge))
			xdraw.CatmullRom.Scale(
				scaled, scaled.Bounds(), source, source.Bounds(), draw.Src, nil,
			)
		}

		valid, err := r.level(ctx, tw, coords, scaled, &size)
		if err != nil {
			return err
		}

		if z == 0 && len(valid) == 0 {
			return errors.New("no root tile")
		}

		if z == r.Zoom {
			break
		}

		coords = children(valid)
	}

	return tw.Close()
}

// level keeps at most two waves of tiles in flight.
// A slow response can only block its bounded window,
// never accumulate the remaining pyramid in memory.
func (r *Raster) level(
	ctx context.Context,
	tw *tar.Writer,
	coords []TileCoordinate,
	scaled *image.RGBA,
	size *int64,
) ([]TileCoordinate, error) {
	ctx, cancel := context.WithCancel(ctx)
	workers := min(r.Workers, len(coords))
	jobs := make(chan tileJob, workers*2)

	var wg sync.WaitGroup

	for range workers {
		wg.Go(func() {
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}

				j.out <- r.tile(ctx, j.coord, scaled)
			}
		})
	}

	defer func() {
		cancel()
		close(jobs)
		wg.Wait()
	}()

	slots := make([]chan result, min(len(coords), cap(jobs)))
	for i := range slots {
		slots[i] = make(chan result, 1)
		jobs <- tileJob{coord: coords[i], out: slots[i]}
	}

	if r.Progress != nil {
		r.Progress(coords[0].Z, 0, len(coords))
	}

	valid := make([]TileCoordinate, 0, len(coords))
	for i, c := range coords {
		slot := slots[i%len(slots)]

		var res result

		select {
		case res = <-slot:
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		if res.err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			return nil, fmt.Errorf("tile %d/%d/%d: %w", c.Z, c.X, c.Y, res.err)
		}

		if res.repair != "" {
			r.Repaired = append(r.Repaired, fmt.Sprintf("%d/%d/%d:%s", c.Z, c.X, c.Y, res.repair))
		}

		if next := i + len(slots); next < len(coords) {
			jobs <- tileJob{coord: coords[next], out: slot}
		}

		log.Ctx(ctx).Trace().
			Int("z", c.Z).
			Int("x", c.X).
			Int("y", c.Y).
			Int("bytes", len(res.data)).
			Bool("missing", res.data == nil).
			Msg("Processed tile")

		if res.data != nil {
			*size += int64(len(res.data))
			if *size > registry.MaxArchive || len(res.data) > registry.MaxTile {
				return nil, errors.New("tile layer exceeds size limit")
			}

			h := tar.Header{
				Name:   fmt.Sprintf("%d/%d/%d.webp", c.Z, c.X, c.Y),
				Size:   int64(len(res.data)),
				Mode:   0o600,
				Format: tar.FormatUSTAR,
			}
			if err := tw.WriteHeader(&h); err != nil {
				return nil, err
			}

			if _, err := tw.Write(res.data); err != nil {
				return nil, err
			}

			valid = append(valid, c)
		}

		if r.Progress != nil {
			r.Progress(c.Z, i+1, len(coords))
		}
	}

	log.Ctx(ctx).Debug().
		Int("zoom", coords[0].Z).
		Int("written", len(valid)).
		Int("missing", len(coords)-len(valid)).
		Msg("Tile level complete")

	return valid, nil
}

// tile encodes the original source once, without ever transcoding cached output.
func (r *Raster) tile(ctx context.Context, c TileCoordinate, scaled *image.RGBA) result {
	if scaled != nil {
		x, y := c.X*r.TileSize, c.Y*r.TileSize
		img := scaled.SubImage(image.Rect(x, y, x+r.TileSize, y+r.TileSize))

		return encodeTile(img, "")
	}

	img, err := r.download(ctx, buildURL(r.Source, c), true)
	if err == nil && img != nil {
		return encodeTile(img, "")
	}

	if r.NoRepair || !errors.Is(err, errRetriesExhausted) {
		return result{err: err}
	}

	img, method, repairErr := r.repair(ctx, c)
	if repairErr != nil {
		return result{err: fmt.Errorf("%w; repair failed: %w", err, repairErr)}
	}

	return encodeTile(img, method)
}

// encodeTile applies the same WebP profile to downloaded, sliced and repaired tiles.
func encodeTile(img image.Image, repair string) result {
	opts, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, Quality)
	if err != nil {
		return result{err: err}
	}

	opts.Method = Method

	var buf bytes.Buffer

	if err := webp.Encode(&buf, img, opts); err != nil {
		return result{err: err}
	}

	return result{data: buf.Bytes(), repair: repair}
}

// load opens a full source once for all zoom levels.
func (r *Raster) load(ctx context.Context) (image.Image, error) {
	if strings.HasPrefix(r.Source, "https://") || strings.HasPrefix(r.Source, "http://") {
		return r.download(ctx, r.Source, false)
	}

	f, err := os.Open(r.Source)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	img, _, err := image.Decode(f)

	return img, err
}

// download distinguishes absent XYZ entries from failed builds.
func (r *Raster) download(ctx context.Context, url string, tile bool) (image.Image, error) {
	body, err := r.cooldown.open(ctx, r.Client, url)
	if tile && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	defer func() { _ = body.Close() }()

	var reader io.Reader = body

	if tile {
		data, err := io.ReadAll(io.LimitReader(body, registry.MaxTile+1))
		if err != nil {
			return nil, err
		}

		if len(data) > registry.MaxTile {
			return nil, errors.New("oversized source tile")
		}

		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}

		if cfg.Width > 4096 || cfg.Height > 4096 {
			return nil, errors.New("oversized tile dimensions")
		}

		reader = bytes.NewReader(data)
	}

	img, _, err := image.Decode(reader)
	if err != nil {
		return nil, err
	}

	if tile && (img.Bounds().Dx() <= 1 || img.Bounds().Dy() <= 1) {
		return nil, nil
	}

	return img, nil
}

// children prunes missing quadrants and keeps traversal order independent of the worker count.
func children(parents []TileCoordinate) []TileCoordinate {
	out := make([]TileCoordinate, 0, len(parents)*4)
	for _, p := range parents {
		for x := range 2 {
			for y := range 2 {
				out = append(out, TileCoordinate{Z: p.Z + 1, X: 2*p.X + x, Y: 2*p.Y + y})
			}
		}
	}

	return out
}

// buildURL expands XYZ coordinates and the optional inverted TMS row.
func buildURL(tpl string, c TileCoordinate) string {
	s := strings.ReplaceAll(tpl, "{z}", strconv.Itoa(c.Z))
	s = strings.ReplaceAll(s, "{x}", strconv.Itoa(c.X))
	s = strings.ReplaceAll(s, "{y}", strconv.Itoa(c.Y))

	if strings.Contains(s, "{tms_y}") {
		maxCoord := (1 << c.Z) - 1
		tmsY := maxCoord - c.Y
		s = strings.ReplaceAll(s, "{tms_y}", strconv.Itoa(tmsY))
	}

	return s
}
