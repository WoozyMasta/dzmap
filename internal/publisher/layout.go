// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/woozymasta/dzmap/internal/registry"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// checkpoint keeps completed layers reachable until the whole map is committed.
type checkpoint map[string]completedLayer

// completedLayer ties an unpublished blob to the inputs that produced it.
type completedLayer struct {
	// Fingerprint identifies the effective source and processing profile.
	Fingerprint string `json:"fingerprint"`

	// Blob identifies the finished, compressed layer.
	Blob v1.Descriptor `json:"blob"`
}

// read loads only the manifest and config, leaving layer data on disk.
func read(ctx context.Context, l registry.Store, name string) (*artifact, error) {
	layout, err := l.Snapshot()
	if err != nil {
		return nil, err
	}

	return readAt(ctx, layout, name)
}

// readAt resolves the manifest from one index snapshot.
func readAt(ctx context.Context, layout *registry.Layout, name string) (*artifact, error) {
	i := layout.Find(name)
	if i < 0 {
		return nil, nil
	}

	return inspect(ctx, layout, name, &layout.Index.Manifests[i])
}

// pendingPath is separate from index.json so readers never see partial builds.
func pendingPath(l registry.Store, name string) string {
	return filepath.Join(string(l), ".pending-"+name+".json")
}

// resume accepts only complete layers matching the current configuration.
func resume(l registry.Store, name string, inputs []input) (checkpoint, error) {
	state := make(checkpoint)
	data, err := os.ReadFile(pendingPath(l, name))

	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}

	if err != nil {
		return nil, err
	}

	var saved checkpoint

	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}

	for i := range inputs {
		in := &inputs[i]
		entry, ok := saved[in.key]

		if !ok || entry.Fingerprint != in.Fingerprint {
			continue
		}

		key, err := registry.LayerName(&entry.Blob)
		if err == nil && key == in.key && in.accepts(&entry.Blob) && l.Verified(&entry.Blob) {
			state[key] = entry
		}
	}

	return state, nil
}
