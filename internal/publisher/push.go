// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package publisher builds, reuses and publishes independent OCI map layers.
package publisher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/woozymasta/dzmap/internal/registry"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog/log"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
)

// artifact retains the exact manifest bytes for a digest-preserving pull or push.
type artifact struct {
	target v1.Descriptor   // Manifest identity.
	config v1.Descriptor   // Config identity.
	raw    []byte          // Manifest bytes.
	cfg    []byte          // Config bytes.
	layers []v1.Descriptor // Ordered immutable layer descriptors.
	meta   description     // Decoded viewer and build information.
}

// Push publishes a finished local artifact without reloading any source configuration.
func (b *Builder) Push(ctx context.Context, name string) (string, error) {
	a, err := read(ctx, b.Local, name)
	if err != nil {
		return "", err
	}

	if a == nil {
		return "", fmt.Errorf("no local artifact for %q", name)
	}

	if a.target.Annotations[registry.Upstream] != "" {
		return "", fmt.Errorf("cannot publish incomplete map %s", name)
	}

	for i := range a.layers {
		d := &a.layers[i]
		if !b.Local.Verified(d) {
			return "", fmt.Errorf("missing or corrupt layer %s", d.Digest)
		}
	}

	if err := b.publish(ctx, a); err != nil {
		return "", err
	}

	return a.target.Digest.String(), nil
}

// inspect validates both control objects before trusting a layer reference.
func inspect(ctx context.Context, store content.Fetcher, name string, d *v1.Descriptor) (*artifact, error) {
	m, raw, err := registry.Manifest(ctx, store, d)
	if err != nil {
		return nil, err
	}

	a := &artifact{
		raw:    raw,
		layers: m.Layers,
		target: *d,
		config: m.Config,
	}

	a.cfg, err = registry.ReadJSON(ctx, store, &m.Config, registry.ConfigType, &a.meta)
	if err != nil {
		return nil, err
	}

	if a.meta.Name != name || a.meta.Validate() != nil {
		return nil, errors.New("map metadata does not match tag")
	}

	return a, nil
}

// assemble omits wall-clock time so rebuilding identical inputs preserves the digest.
func assemble(meta *description, layers []v1.Descriptor) (*artifact, error) {
	meta.Revision = ""

	data, err := json.Marshal([]any{meta, layers})
	if err != nil {
		return nil, err
	}

	meta.Revision = digest.FromBytes(data).Encoded()[:16]

	if err := meta.Validate(); err != nil {
		return nil, err
	}

	cfg, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}

	desc := content.NewDescriptorFromBytes(registry.ConfigType, cfg)
	if !registry.ValidDescriptor(&desc, registry.ConfigType, registry.MaxMetadata) {
		return nil, errors.New("oversized map config")
	}

	manifest := v1.Manifest{
		SchemaVersion: 2,
		MediaType:     v1.MediaTypeImageManifest,
		ArtifactType:  registry.ArtifactType,
		Config:        desc,
		Layers:        layers,
		Annotations:   manifestAnnotations(meta),
	}

	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}

	return &artifact{
		meta:   *meta,
		raw:    raw,
		cfg:    cfg,
		layers: layers,
		config: desc,
		target: content.NewDescriptorFromBytes(v1.MediaTypeImageManifest, raw),
	}, nil
}

// manifestAnnotations lets registry clients describe a map without fetching blobs.
func manifestAnnotations(meta *description) map[string]string {
	a := map[string]string{
		v1.AnnotationTitle:       meta.Name,
		v1.AnnotationVersion:     meta.Revision,
		v1.AnnotationSource:      "https://github.com/woozymasta/dzmap",
		v1.AnnotationDescription: "DayZ map " + meta.Name,
	}

	if meta.Size > 0 {
		side := strconv.Itoa(meta.Size)
		area := float64(meta.Size) * float64(meta.Size) / 1_000_000
		a[registry.SideMeters] = side
		a[registry.AreaKM2] = strconv.FormatFloat(area, 'f', -1, 64)
		a[v1.AnnotationDescription] += fmt.Sprintf(" · %s × %s m · %.2f km²", side, side, area)
	}

	if meta.ID != 0 {
		id := strconv.FormatUint(meta.ID, 10)
		a[registry.SteamID] = id

		// Match the viewer's convention for the shared Steam ID field.
		if meta.ID < 100_000_000 {
			a[v1.AnnotationURL] = "https://store.steampowered.com/app/" + id + "/"
			a[v1.AnnotationDescription] += " · Steam Store ID " + id
		} else {
			a[v1.AnnotationURL] = "https://steamcommunity.com/sharedfiles/filedetails/?id=" + id
			a[v1.AnnotationDescription] += " · Steam Workshop ID " + id
		}
	}

	return a
}

// publish moves the tag only when every required blob is available remotely.
func (b *Builder) publish(ctx context.Context, a *artifact) error {
	old, err := b.Repo.Resolve(ctx, a.meta.Name)
	if err != nil && !errors.Is(err, errdef.ErrNotFound) {
		return err
	}

	if err == nil && old.Digest == a.target.Digest {
		log.Ctx(ctx).Debug().
			Str("map", a.meta.Name).
			Msg("Published manifest already matches")

		return nil
	}

	if err := registry.TransferLayers(
		ctx, a.meta.Name, a.layers, b.OnProgress, b.upload,
	); err != nil {
		return err
	}

	ok, err := b.Repo.Exists(ctx, a.config)
	if err != nil {
		return err
	}

	if !ok {
		if err := b.Repo.Push(
			ctx,
			a.config,
			bytes.NewReader(a.cfg),
		); err != nil &&
			!errors.Is(err, errdef.ErrAlreadyExists) {
			return err
		}
	}

	log.Ctx(ctx).Debug().
		Str("map", a.meta.Name).
		Str("digest", a.target.Digest.String()).
		Msg("Publishing manifest")

	return b.Repo.PushReference(ctx, a.target, bytes.NewReader(a.raw), a.meta.Name)
}

// upload skips blobs already stored in the repository.
func (b *Builder) upload(ctx context.Context, d *v1.Descriptor, track func(io.Reader) io.Reader) error {
	ok, err := b.Repo.Exists(ctx, *d)
	if err != nil {
		return err
	}

	log.Ctx(ctx).Trace().
		Str("layer", d.Annotations[v1.AnnotationTitle]).
		Str("digest", d.Digest.String()).
		Bool("exists", ok).
		Msg("Checked registry blob")

	if ok {
		return nil
	}

	f, err := os.Open(b.Local.BlobPath(d))
	if err != nil {
		return err
	}

	defer func() { _ = f.Close() }()

	err = b.Repo.Push(ctx, *d, track(f))
	if errors.Is(err, errdef.ErrAlreadyExists) {
		return nil
	}

	return err
}
