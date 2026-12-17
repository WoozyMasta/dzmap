// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog/log"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
)

// repairedTiles lists space-separated z/x/y:method entries in archive order.
const repairedTiles = "io.dzmap.repaired-tiles"

// errEmptyDataset keeps unavailable themes out of the manifest.
var errEmptyDataset = errors.New("empty optional dataset")

// Builder processes one map at a time, optionally using the remote repository as a build cache.
type Builder struct {
	Repo       *remote.Repository                              // Nil disables registry reads.
	HTTP       *http.Client                                    // Client used for upstream inputs.
	OnProgress func(mapstore.ProgressEvent)                    // Registry transfer events.
	OnTiles    func(name, layer string, zoom, done, total int) // Actual raster work only.
	Local      registry.Store                                  // Local OCI image layout.
	Workers    int                                             // Maximum simultaneous tile operations.
	NoRepair   bool                                            // Require original tiles in both new and cached layers.
	Force      bool                                            // Rebuild every source, even on a fingerprint match.
}

// Report describes the work completed for one map.
type Report struct {
	Repaired map[string][]string // Recovered coordinates and methods by layer.
	Digest   string              // Exact manifest digest if known.
	Build    []string            // Layers to generate from sources.
	Pull     []string            // Layers to fetch from the registry.
	Reuse    []string            // Existing local or remote layers.
	Changed  bool                // The local manifest changed.
}

// Build resolves configured inputs and writes the local OCI layout.
func (b Builder) Build(ctx context.Context, w *config.Map, meta *mapstore.Metadata) (Report, error) {
	report := Report{Repaired: make(map[string][]string)}

	if !mapstore.ValidName(meta.Name) {
		return report, fmt.Errorf("invalid map name %q", meta.Name)
	}

	if b.Local == "" {
		return report, errors.New("missing build layout")
	}

	store := b.Local
	unlock, err := store.Lock(ctx)
	if err != nil {
		return report, err
	}

	defer unlock()

	idx, err := store.Snapshot()
	if err != nil {
		return report, err
	}

	logger := log.Ctx(ctx).With().Str("map", meta.Name).Logger()

	if w == nil {
		return report, errors.New("missing map configuration")
	}

	desc := description{Metadata: *meta}
	desc.LayerInfo = maps.Clone(meta.LayerInfo)

	inputs, err := b.inputs(ctx, w, &desc)
	if err != nil {
		return report, err
	}

	var needRemote bool

	layers := make([]v1.Descriptor, len(inputs))
	pending := make(checkpoint)

	if !b.Force {
		local, err := readAt(ctx, idx, meta.Name)
		if err != nil {
			return report, err
		}

		pending, err = resume(store, meta.Name, inputs)
		if err != nil {
			return report, err
		}

		for i := range inputs {
			if local.empty(&inputs[i]) {
				desc.omit(inputs[i].key)

				continue
			}

			if d := local.match(&inputs[i]); d != nil && store.Verified(d) {
				layers[i] = *d
			} else if entry, ok := pending[inputs[i].key]; ok {
				layers[i] = entry.Blob

				logger.Trace().
					Str("layer", inputs[i].key).
					Msg("Resumed checkpoint")
			} else {
				needRemote = true
			}
		}
	}

	var published *artifact

	if needRemote && b.Repo != nil {
		logger.Debug().Msg("Checking published layers for reuse")

		published, err = b.lookup(ctx, meta.Name)
		if err != nil {
			return report, err
		}
	}

	for i := range inputs {
		in := &inputs[i]
		d := &layers[i]

		if desc.Sources[in.key].Empty || (d.Digest == "" && published.empty(in)) {
			desc.omit(in.key)

			logger.Debug().
				Str("layer", in.key).
				Msg("Skipping known empty dataset")

			continue
		}

		known := d
		if d.Digest == "" {
			known = published.match(in)
		}

		if known != nil && known.Annotations[repairedTiles] != "" {
			report.Repaired[in.key] = strings.Fields(known.Annotations[repairedTiles])
		}

		if known != nil {
			available := d.Digest != "" || store.Verified(known)
			*d = *known

			if available {
				report.Reuse = append(report.Reuse, in.key)

				logger.Debug().
					Str("layer", in.key).
					Msg("Reusing local blob")

				continue
			}

			report.Pull = append(report.Pull, in.key)

			logger.Debug().
				Str("layer", in.key).
				Msg("Reusing published layer")

			if err := b.fetch(ctx, meta.Name, d); err != nil {
				return report, err
			}
		} else {
			report.Build = append(report.Build, in.key)

			logger.Debug().
				Str("layer", in.key).
				Msg("Building layer from source")

			*d, err = store.Put(in.media, nil, func(out io.Writer) error {
				return registry.Compress(out, in.write)
			})
			if errors.Is(err, errEmptyDataset) {
				desc.omit(in.key)

				continue
			}

			if err != nil {
				return report, fmt.Errorf("%s: %w", in.key, err)
			}

			d.Annotations = map[string]string{v1.AnnotationTitle: in.title}
			if in.raster != nil && len(in.raster.Repaired) > 0 {
				d.Annotations[repairedTiles] = strings.Join(in.raster.Repaired, " ")
				report.Repaired[in.key] = in.raster.Repaired
			}

			if in.media == registry.GeoType && d.Size > registry.MaxGeoJSON {
				return report, errors.New("compressed GeoJSON exceeds limit")
			}
		}

		logger.Trace().
			Str("layer", in.key).
			Str("digest", d.Digest.String()).
			Int64("bytes", d.Size).
			Msg("Recording completed layer")

		pending[in.key] = completedLayer{Fingerprint: in.Fingerprint, Blob: *d}
		if err := registry.WriteJSON(pendingPath(store, meta.Name), pending); err != nil {
			return report, err
		}
	}

	layers = slices.DeleteFunc(layers, func(d v1.Descriptor) bool {
		return d.Digest == ""
	})

	a, err := assemble(&desc, layers)
	if err != nil {
		return report, err
	}

	report.Digest = a.target.Digest.String()

	if err := ctx.Err(); err != nil {
		return report, err
	}

	if err := store.Save(&a.config, a.cfg); err != nil {
		return report, err
	}

	if err := store.Save(&a.target, a.raw); err != nil {
		return report, err
	}

	report.Changed, err = store.Tag(meta.Name, a.target)
	if err != nil {
		return report, err
	}

	if len(pending) > 0 {
		if err := os.Remove(pendingPath(store, meta.Name)); err != nil &&
			!errors.Is(err, os.ErrNotExist) {
			return report, err
		}
	}

	return report, nil
}

// accepts rejects old transparent placeholders and, for strict builds, any repair.
func (in *input) accepts(d *v1.Descriptor) bool {
	return in.raster == nil || (d.Annotations["io.dzmap.replaced-tiles"] == "" &&
		(!in.raster.NoRepair || d.Annotations[repairedTiles] == ""))
}

// match compares effective inputs before downloading or encoding any tile.
func (a *artifact) match(in *input) *v1.Descriptor {
	if a == nil || a.meta.Sources[in.key].Fingerprint != in.Fingerprint {
		return nil
	}

	for i := range a.layers {
		d := &a.layers[i]
		if d.MediaType == in.media && d.Annotations[v1.AnnotationTitle] == in.title && in.accepts(d) {
			return d
		}
	}

	return nil
}

// lookup treats only a missing tag as a cache miss.
// An authorization failure, timeout or missing referenced blob
// must not trigger a complete source rebuild.
func (b *Builder) lookup(ctx context.Context, name string) (*artifact, error) {
	if b.Repo == nil {
		return nil, errors.New("registry access is disabled")
	}

	desc, err := b.Repo.Resolve(ctx, name)
	if errors.Is(err, errdef.ErrNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return inspect(ctx, b.Repo, name, &desc)
}

// fetch imports a verified compressed blob without unpacking it.
func (b *Builder) fetch(ctx context.Context, name string, d *v1.Descriptor) error {
	return b.Local.Download(ctx, b.Repo, name, []v1.Descriptor{*d}, b.OnProgress)
}

// omit remembers an empty result without publishing an empty layer.
func (d *description) omit(name string) {
	src := d.Sources[name]
	src.Empty = true
	d.Sources[name] = src
	delete(d.LayerInfo, name)
}

// empty avoids repeated downloads for maps without a configured theme.
func (a *artifact) empty(in *input) bool {
	if a == nil || in.media != registry.GeoType {
		return false
	}

	src := a.meta.Sources[in.key]

	return src.Empty && src.Fingerprint == in.Fingerprint
}
