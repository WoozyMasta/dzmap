// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore_test

import (
	"bytes"
	"context"
	"image"
	"os"
	"path/filepath"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/publisher"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/woozymasta/png"
)

// exampleStore builds a single tile locally
// so examples never contact a registry or change the reader's installed maps.
func exampleStore() (mapstore.Options, func()) {
	dir, err := os.MkdirTemp("", "dzmap-example-*")
	if err != nil {
		panic(err)
	}

	opts := mapstore.Options{
		Layout:   filepath.Join(dir, "maps"),
		CacheDir: filepath.Join(dir, "cache"),
	}

	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := buildExampleMap(dir, opts.Layout); err != nil {
		cleanup()
		panic(err)
	}

	return opts, cleanup
}

// buildExampleMap uses the same local image pipeline as dzmap build.
func buildExampleMap(dir, layout string) error {
	var data bytes.Buffer

	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		return err
	}

	source := filepath.Join(dir, "utes.png")
	if err := os.WriteFile(source, data.Bytes(), 0o600); err != nil {
		return err
	}

	world := config.Map{
		Name: "utes",
		Layers: map[string]*config.Layer{
			mapstore.Topographic: {Source: source, TileSize: 16},
		},
	}
	builder := publisher.Builder{Local: registry.Store(layout), Workers: 1}
	_, err := builder.Build(context.Background(), &world, &mapstore.Metadata{Name: world.Name})

	return err
}
