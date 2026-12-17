// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package registry defines the OCI wire format and transport shared by readers and publishers.
package registry

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/woozymasta/orascope"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
)

const (
	// ArtifactType identifies the map format independently of the program version.
	ArtifactType = "application/vnd.dzmap.map.v1"
	// ConfigType identifies the JSON viewer metadata in the config descriptor.
	ConfigType = "application/vnd.dzmap.map.config.v1+json"
	// TileType contains one deterministic Zstandard archive of XYZ WebP tiles.
	TileType = "application/vnd.dzmap.tiles.v1.tar+zstd"
	// GeoType marks a single, named GeoJSON dataset.
	GeoType = "application/vnd.dzmap.geojson.v1+zstd"
	// SteamID identifies a Steam application or Workshop item in decimal.
	SteamID = "io.dzmap.steam-id"
	// SideMeters gives the side length of the square game world.
	SideMeters = "io.dzmap.side-m"
	// AreaKM2 gives the full world area, including water.
	AreaKM2 = "io.dzmap.area-km2"
	// MaxMetadata bounds both the manifest and the viewer metadata before decoding.
	MaxMetadata = 1 << 20
	// MaxGeoJSON bounds one vector dataset.
	MaxGeoJSON = 32 << 20
	// MaxArchive bounds one compressed tile layer.
	MaxArchive = 1 << 30
)

// New uses the same scoped credential discovery as Inverz. An explicit
// config replaces discovery. Plain HTTP is restricted to anonymous transfers.
func New(name, authConfig string, plain bool) (*remote.Repository, error) {
	repo, err := remote.NewRepository(name)
	if err != nil {
		return nil, err
	}

	if repo.Reference.Reference != "" || repo.Reference.ValidateRepository() != nil {
		return nil, errors.New("expected an OCI repository without a tag or digest")
	}

	repo.Client = &auth.Client{Client: &http.Client{Timeout: 5 * time.Minute}, Cache: auth.NewCache()}
	repo.PlainHTTP = plain

	if plain && authConfig != "" {
		return nil, errors.New("registry authentication requires HTTPS")
	}

	if !plain {
		var adapter *orascope.Adapter

		if authConfig == "" {
			adapter, err = orascope.NewDefault()
		} else {
			adapter, err = orascope.New(orascope.WithDockerConfigPath(authConfig), orascope.WithoutDiscovery())
		}

		if err != nil {
			return nil, fmt.Errorf("configure registry authentication: %w", err)
		}

		if err := adapter.WrapRepository(repo); err != nil {
			return nil, err
		}
	}

	return repo, nil
}

// ValidDescriptor permits only registry-backed SHA-256 blobs of the requested type.
func ValidDescriptor(d *v1.Descriptor, media string, limit int64) bool {
	return d.MediaType == media &&
		d.Size > 0 &&
		d.Size <= limit &&
		d.Digest.Validate() == nil &&
		d.Digest.Algorithm() == digest.SHA256 &&
		len(d.URLs) == 0 &&
		len(d.Data) == 0
}
