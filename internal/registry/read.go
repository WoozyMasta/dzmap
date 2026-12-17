// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog/log"
	"oras.land/oras-go/v2/content"
)

var (
	// ErrNotMap distinguishes unrelated OCI artifacts from broken map manifests.
	ErrNotMap = errors.New("not a DZMap map artifact")

	// datasetName restricts GeoJSON names to portable path components.
	datasetName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}\.geojson$`)
)

// Repository is the common read surface of a registry and a local OCI layout.
type Repository interface {
	content.ReadOnlyStorage
	content.Resolver
	Tags(context.Context, string, func([]string) error) error
}

// Manifest verifies the map contract and preserves the exact bytes for republication.
func Manifest(ctx context.Context, repo content.Fetcher, desc *v1.Descriptor) (*v1.Manifest, []byte, error) {
	if desc.MediaType != v1.MediaTypeImageManifest {
		return nil, nil, ErrNotMap
	}

	var m v1.Manifest

	raw, err := ReadJSON(ctx, repo, desc, v1.MediaTypeImageManifest, &m)
	if err != nil {
		return nil, nil, err
	}

	if m.ArtifactType != ArtifactType && m.Config.MediaType != ConfigType {
		return nil, nil, ErrNotMap
	}

	if m.SchemaVersion != 2 ||
		m.ArtifactType != ArtifactType ||
		!ValidDescriptor(&m.Config, ConfigType, MaxMetadata) ||
		m.MediaType != v1.MediaTypeImageManifest ||
		len(m.Layers) > 128 {
		return nil, nil, errors.New("unsupported dzmap manifest")
	}

	seen := make(map[string]bool, len(m.Layers))
	for i := range m.Layers {
		key, err := LayerName(&m.Layers[i])
		if err != nil {
			return nil, nil, err
		}

		if seen[key] {
			return nil, nil, fmt.Errorf("duplicate layer %q", key)
		}

		seen[key] = true
	}

	if !seen["topographic"] && !seen["satellite"] {
		return nil, nil, errors.New("no tile layers")
	}

	return &m, raw, nil
}

// ReadJSON verifies a control object before decoding and returns the original bytes.
func ReadJSON(ctx context.Context, repo content.Fetcher, desc *v1.Descriptor, media string, out any) ([]byte, error) {
	if !ValidDescriptor(desc, media, MaxMetadata) {
		return nil, fmt.Errorf("invalid %s descriptor", media)
	}

	log.Ctx(ctx).Trace().
		Str("media_type", media).
		Str("digest", desc.Digest.String()).
		Int64("bytes", desc.Size).
		Msg("Fetching OCI metadata")

	data, err := content.FetchAll(ctx, repo, *desc)
	if err != nil {
		return nil, err
	}

	return data, json.Unmarshal(data, out)
}

// ValidGeoJSON reports whether name identifies one GeoJSON dataset.
func ValidGeoJSON(name string) bool { return datasetName.MatchString(name) && filepath.IsLocal(name) }

// LayerName is a closed contract for raster layers and an open set of named datasets.
func LayerName(d *v1.Descriptor) (string, error) {
	title := d.Annotations[v1.AnnotationTitle]
	switch {
	case ValidDescriptor(d, TileType, MaxArchive):
		switch title {
		case "topographic.tar.zst":
			return "topographic", nil

		case "satellite.tar.zst":
			return "satellite", nil
		}

	case ValidDescriptor(d, GeoType, MaxGeoJSON):
		name, ok := strings.CutSuffix(title, ".zst")
		if ok && ValidGeoJSON(name) {
			return name, nil
		}
	}

	return "", fmt.Errorf("invalid layer %q", title)
}
