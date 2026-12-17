// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/geo"
	"github.com/woozymasta/dzmap/internal/processor"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/opencontainers/go-digest"
	"github.com/rs/zerolog/log"
)

// description extends viewer metadata with reproducible build inputs.
type description struct {
	// Sources records stable inputs keyed by logical layer name.
	Sources map[string]source `json:"sources"`

	// Build describes the encoding profile used for raster outputs.
	Build profile `json:"build"`

	mapstore.Metadata
}

// profile is independent of the CLI release number.
type profile struct {
	Encoder     string `json:"encoder"`             // Raster codec.
	Compression string `json:"compression"`         // Outer compression format.
	Pipeline    int    `json:"pipeline"`            // Increment for incompatible processing changes.
	Quality     int    `json:"quality"`             // WebP quality.
	Method      int    `json:"method"`              // WebP compression effort.
	TileSize    int    `json:"tile_size,omitempty"` // Output edge for slicing.
}

// source excludes credentials, query parameters and local paths from public metadata.
type source struct {
	Origin      string `json:"origin"`          // Sanitized origin or local input kind.
	Fingerprint string `json:"fingerprint"`     // SHA-256 of effective inputs.
	Empty       bool   `json:"empty,omitempty"` // An optional theme with no features in this revision.
}

// input defers all source downloads until after the plan has been checked.
type input struct {
	write  func(io.Writer) error // Writes uncompressed USTAR or GeoJSON.
	raster *processor.Raster     // Nil for datasets.
	key    string                // Logical layer name.
	title  string                // Compressed layer filename.
	media  string                // OCI layer media type.

	source
}

// inputs normalizes only the settings affecting each individual layer.
func (b *Builder) inputs(ctx context.Context, w *config.Map, meta *description) ([]input, error) {
	if !mapstore.ValidName(w.Name) ||
		meta.Name != w.Name ||
		meta.Zoom < 0 ||
		meta.Zoom > 8 {
		return nil, fmt.Errorf("invalid map or zoom for %q", w.Name)
	}

	meta.Sources = make(map[string]source)
	meta.Build = profile{
		Encoder:     "go-webp/v2",
		Compression: "zstd",
		Pipeline:    1,
		Quality:     processor.Quality,
		Method:      processor.Method,
	}

	var inputs []input

	for _, key := range []string{mapstore.Topographic, mapstore.Satellite} {
		l := w.Layers[key]
		if l == nil {
			continue
		}

		r := processor.Raster{
			Client:   b.HTTP,
			Source:   l.Source,
			Workers:  b.Workers,
			NoRepair: b.NoRepair,
			Zoom:     l.Zoom,
		}
		if !processor.Template(l.Source) {
			r.TileSize = l.TileSize
		}

		if b.OnTiles != nil {
			r.Progress = func(z, done, total int) { b.OnTiles(w.Name, key, z, done, total) }
		}

		settings := meta.Build
		settings.TileSize = r.TileSize

		src, err := identify(l.Source, settings, r.Zoom)
		if err != nil {
			return nil, err
		}

		inputs = append(inputs, input{
			raster: &r,
			key:    key,
			title:  key + ".tar.zst",
			media:  registry.TileType,
			source: src,
			write: func(out io.Writer) error {
				logger := log.Ctx(ctx).With().
					Str("map", w.Name).
					Str("layer", key).
					Logger()

				return r.Write(logger.WithContext(ctx), out)
			},
		})
	}

	if len(inputs) == 0 {
		return nil, errors.New("no configured tile layers")
	}

	for _, key := range slices.Sorted(maps.Keys(w.Layers)) {
		if key == mapstore.Topographic || key == mapstore.Satellite {
			continue
		}

		l := w.Layers[key]
		names := l.Datasets

		if len(names) == 0 {
			names = []string{key}
		}

		if l.Format == "" && l.Inline == nil {
			return nil, fmt.Errorf("missing format for %s", key)
		}

		src, err := identify(l.Source, "geojson-zstd-v2", l.Format, w.Size, l.Bounds, l.Inline)
		if err != nil {
			return nil, err
		}

		// Defer the single read and decode until some output actually needs rebuilding.
		var outputs map[string][]byte

		for _, dataset := range names {
			name := dataset + ".geojson"
			if !mapstore.ValidGeoJSON(name) {
				return nil, fmt.Errorf("invalid dataset %q", dataset)
			}

			inputs = append(inputs, input{
				key: name, title: name + ".zst", media: registry.GeoType, source: src,
				write: func(out io.Writer) error {
					if outputs == nil {
						data, readErr := b.datasets(ctx, l, w.Size, names)
						if readErr != nil {
							return readErr
						}

						log.Ctx(ctx).Debug().
							Str("map", w.Name).
							Str("layer", key).
							Str("format", l.Format).
							Int("datasets", len(data)).
							Msg("Decoded map datasets")

						outputs = data
					}

					data, ok := outputs[dataset]
					if !ok {
						return errEmptyDataset
					}

					delete(outputs, dataset)

					return writeDataset(out, data)
				},
			})
		}
	}

	if len(inputs) > 128 {
		return nil, errors.New("too many layers")
	}

	for i := range inputs {
		meta.Sources[inputs[i].key] = inputs[i].source
	}

	return inputs, nil
}

// identify hashes the full template or local contents without publishing private paths.
func identify(path string, settings ...any) (source, error) {
	origin := "inline"
	identity := path

	switch {
	case strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://"):
		u, err := url.Parse(path)
		if err != nil {
			return source{}, err
		}

		origin = u.Scheme + "://" + u.Host + u.Path

	case path != "":
		f, err := os.Open(path)
		if err != nil {
			return source{}, err
		}

		defer func() { _ = f.Close() }()

		hash, err := digest.FromReader(f)
		if err != nil {
			return source{}, err
		}

		origin = "local"
		identity = hash.String()
	}

	data, err := json.Marshal([]any{identity, settings})
	if err != nil {
		return source{}, err
	}

	return source{Origin: origin, Fingerprint: digest.FromBytes(data).String()}, nil
}

// datasets decodes one shared resource into its requested output files.
func (b *Builder) datasets(
	ctx context.Context,
	l *config.Layer,
	size int,
	names []string,
) (map[string][]byte, error) {
	data, err := b.readSource(ctx, l)
	if err != nil {
		return nil, err
	}

	if l.Format == "geojson" || l.Inline != nil {
		projected, err := geo.Transform(data, l.Bounds, float64(size))
		if err != nil {
			return nil, err
		}

		return map[string][]byte{names[0]: projected}, nil
	}

	m := processor.Markers{Size: size, Bounds: l.Bounds, Datasets: names}

	return m.Decode(data, l.Format)
}

// readSource bounds both remote and local vector inputs.
func (b *Builder) readSource(ctx context.Context, l *config.Layer) ([]byte, error) {
	if l.Inline != nil {
		return json.Marshal(l.Inline)
	}

	var (
		reader io.ReadCloser
		err    error
	)

	if strings.HasPrefix(l.Source, "https://") ||
		strings.HasPrefix(l.Source, "http://") {
		reader, err = processor.OpenSource(ctx, b.HTTP, l.Source)
	} else {
		reader, err = os.Open(l.Source)
	}

	if err != nil {
		return nil, err
	}

	defer func() { _ = reader.Close() }()

	data, err := io.ReadAll(io.LimitReader(reader, registry.MaxGeoJSON+1))
	if err != nil {
		return nil, err
	}

	if len(data) > registry.MaxGeoJSON {
		return nil, errors.New("dataset exceeds size limit")
	}

	return data, nil
}

// writeDataset rejects invalid input before the local tag can be changed.
func writeDataset(dst io.Writer, data []byte) error {
	if err := registry.ValidateGeoJSON(data); err != nil {
		return err
	}

	_, err := dst.Write(data)

	return err
}
