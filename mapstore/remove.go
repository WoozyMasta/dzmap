// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/woozymasta/dzmap/internal/registry"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// Remove drops the exact pinned tag before deleting any unshared OCI blobs.
// A true result means the index was committed even if subsequent cleanup failed.
func (s *Map) Remove(ctx context.Context) (bool, error) {
	if s.dir == "" || !ValidName(s.Name) {
		return false, ErrInvalidRecord
	}

	unlock, err := registry.Store(s.dir).Lock(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()

	layout, err := registry.OpenLayout(s.dir)
	if err != nil {
		return false, err
	}

	i := layout.Find(s.Name)
	if i < 0 {
		return false, os.ErrNotExist
	}

	current, err := openMap(s.dir, layout, s.Name, &layout.Index.Manifests[i])
	if err != nil {
		return false, err
	}

	if current.Digest != s.Digest || !maps.Equal(current.Layers, s.Layers) {
		return false, ErrMapChanged
	}

	candidates := make(map[string]bool)
	candidates[layout.Index.Manifests[i].Digest.Encoded()] = true
	candidates[current.manifest.Config.Digest.Encoded()] = true

	for _, hash := range current.Layers {
		candidates[hash] = true
	}

	layout.Index.Manifests = slices.Delete(layout.Index.Manifests, i, i+1)
	// Check all references, including untagged manifests, before changing the index.
	for j := range layout.Index.Manifests {
		d := &layout.Index.Manifests[j]
		m, _, err := registry.Manifest(ctx, layout, d)

		if err != nil || !registry.ValidDescriptor(&m.Config, registry.ConfigType, registry.MaxMetadata) {
			return false, ErrInvalidRecord
		}

		delete(candidates, d.Digest.Encoded())
		delete(candidates, m.Config.Digest.Encoded())

		for _, layer := range m.Layers {
			delete(candidates, layer.Digest.Encoded())
		}
	}

	if err := ctx.Err(); err != nil {
		return false, err
	}

	if err := registry.WriteJSON(filepath.Join(s.dir, v1.ImageIndexFile), &layout.Index); err != nil {
		return false, err
	}

	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return true, err
	}

	defer func() { _ = root.Close() }()

	var failures []error

	for hash := range candidates {
		path := filepath.Join(v1.ImageBlobsDir, "sha256", hash)
		if err := root.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, fmt.Errorf("clean blob %s: %w", hash, err))
		}
	}

	return true, errors.Join(failures...)
}
