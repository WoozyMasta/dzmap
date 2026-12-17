// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/rs/zerolog"
)

// TestAutoLayers preserves a partial installation until the user explicitly changes it.
func TestAutoLayers(t *testing.T) {
	opts, cleanup := exampleStore()
	t.Cleanup(cleanup)

	client, err := mapstore.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		request string // Requested raster selection.
		want    string // Concrete selection stored on disk.
	}{
		{mapstore.Auto, mapstore.Both},
		{mapstore.Topographic, mapstore.Topographic},
		{mapstore.Auto, mapstore.Topographic},
		{mapstore.Both, mapstore.Both},
	} {
		world, err := client.Pull(t.Context(), "utes", tc.request)
		if err != nil {
			t.Fatal(err)
		}

		if world.Filter != tc.want {
			t.Fatalf("selection %q stored %q, want %q", tc.request, world.Filter, tc.want)
		}
	}
}

// TestCacheRepair checks the fast path, read-only planning and recovery from a local origin.
func TestCacheRepair(t *testing.T) {
	opts, _, world := installExample(t)

	client, err := mapstore.New(mapstore.Options{CacheDir: opts.CacheDir})
	if err != nil {
		t.Fatal(err)
	}

	if world.Source.Layout != opts.Layout || world.Source.Registry != "" {
		t.Fatalf("unexpected origin: %+v", world.Source)
	}

	root, err := os.OpenRoot(opts.CacheDir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	path := filepath.Join("blobs", "sha256", world.Layers[mapstore.Topographic])
	for _, name := range []string{"truncated", "damaged"} {
		data, err := root.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		if name == "truncated" {
			data = data[:1]
		} else {
			data[0] ^= 1
		}

		if err := root.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}

		if world.Ready() || world.Verify() == nil {
			t.Fatal("accepted corrupt blob")
		}

		plan, err := client.Check(t.Context(), "utes", "")
		if err != nil {
			t.Fatal(err)
		}

		if n, _ := plan.DownloadSize(); plan.Current() || n != 1 || world.Ready() {
			t.Fatalf("invalid repair plan for %s", name)
		}

		if _, err := plan.Apply(t.Context()); err != nil {
			t.Fatal(err)
		}

		if err := world.Verify(); err != nil {
			t.Fatalf("failed to restore %s: %v", name, err)
		}
	}
}

// TestPayloadChecksum detects same-size damage even when timestamps are restored.
func TestPayloadChecksum(t *testing.T) {
	_, client, world := installExample(t)
	path := world.Path(mapstore.Topographic)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, make([]byte, info.Size()), 0o600); err != nil {
		t.Fatal(err)
	}

	stamp := info.ModTime()
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}

	if world.Verify() == nil {
		t.Fatal("full verification missed a same-size payload change")
	}

	changed := stamp.Add(time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}

	if world.Ready() {
		t.Fatal("modified payload skipped verification")
	}

	if _, err := client.Pull(t.Context(), world.Name, ""); err != nil {
		t.Fatal(err)
	}

	if err := world.Verify(); err != nil {
		t.Fatal(err)
	}
}

// TestIndexRetry checks that one failed read cannot poison a running server.
func TestIndexRetry(t *testing.T) {
	_, client, world := installExample(t)
	path := world.Path(mapstore.Topographic)

	if err := os.WriteFile(path, []byte(
		`{"0/0/0.webp":{"offset":100000,"size":4}}`,
	), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := world.OpenTile(mapstore.Topographic, 0, 0, 0); err == nil {
		t.Fatal("accepted a corrupt archive")
	}

	if _, err := client.Pull(t.Context(), "utes", ""); err != nil {
		t.Fatal(err)
	}

	tile, err := world.OpenTile(mapstore.Topographic, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	if err := tile.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestRecordIsolation checks partial results and explicitly authorized reconstruction.
func TestRecordIsolation(t *testing.T) {
	opts, client, world := installExample(t)

	layout, err := registry.OpenLayout(opts.CacheDir)
	if err != nil {
		t.Fatal(err)
	}

	bad := layout.Index.Manifests[0]
	bad.Annotations = map[string]string{v1.AnnotationRefName: "bad"}
	bad.Size++
	layout.Index.Manifests = append(layout.Index.Manifests, bad)

	if err := registry.WriteJSON(filepath.Join(opts.CacheDir, "index.json"), &layout.Index); err != nil {
		t.Fatal(err)
	}

	names, err := mapstore.InstalledNames(opts.CacheDir)
	if err != nil || !slices.Equal(names, []string{"bad", "utes"}) {
		t.Fatalf("names: %v, %v", names, err)
	}

	maps, err := mapstore.Installed(opts.CacheDir)
	if !errors.Is(err, mapstore.ErrInvalidRecord) ||
		len(maps) != 1 || maps[world.Name] == nil {
		t.Fatalf("partial results: %v, %v", maps, err)
	}

	if removed, err := world.Remove(t.Context()); removed ||
		!errors.Is(err, mapstore.ErrInvalidRecord) {
		t.Fatalf("removed map with uncertain shared references: %v, %v", removed, err)
	}

	manifest := registry.Store(opts.CacheDir).BlobPath(&layout.Index.Manifests[0])
	if err := os.WriteFile(manifest, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	auto, err := mapstore.New(mapstore.Options{CacheDir: opts.CacheDir})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := auto.Check(
		t.Context(), world.Name, "",
	); !errors.Is(err, mapstore.ErrInvalidRecord) {
		t.Fatalf("expected a broken record error, got %v", err)
	}

	restored, err := client.Pull(t.Context(), world.Name, "")
	if err != nil || restored.Digest != world.Digest || !restored.Ready() {
		t.Fatalf("failed to restore active record: %v", err)
	}
}

// TestRemove rejects stale handles and keeps the original OCI artifact available.
func TestRemove(t *testing.T) {
	opts, client, world := installExample(t)
	path := world.Path(mapstore.Topographic)

	stale, err := mapstore.Open(opts.CacheDir, world.Name)
	if err != nil {
		t.Fatal(err)
	}

	stale.Digest = "stale"
	if removed, err := stale.Remove(t.Context()); removed ||
		!errors.Is(err, mapstore.ErrMapChanged) {
		t.Fatalf("stale removal: %v, %v", removed, err)
	}

	if removed, err := world.Remove(t.Context()); !removed || err != nil {
		t.Fatalf("uninstall: %v, %v", removed, err)
	}

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unreferenced layer was not removed")
	}

	if _, err := mapstore.Open(
		opts.CacheDir, world.Name,
	); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removed map still installed")
	}

	if _, err := client.Pull(t.Context(), world.Name, ""); err != nil {
		t.Fatal(err)
	}
}

// TestPlanLogging distinguishes the fast path from per-blob trace diagnostics.
func TestPlanLogging(t *testing.T) {
	opts, _, _ := installExample(t)

	var output bytes.Buffer

	logger := zerolog.New(&output)
	ctx := logger.WithContext(t.Context())

	client, err := mapstore.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := client.Check(ctx, "utes", ""); err != nil {
		t.Fatal(err)
	}

	if !bytes.Contains(output.Bytes(), []byte("Installed map matches")) {
		t.Fatal("missing cached map decision")
	}

	opts.CacheDir = t.TempDir()

	client, err = mapstore.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	output.Reset()

	if _, err := client.Check(ctx, "utes", ""); err != nil {
		t.Fatal(err)
	}

	for _, field := range []string{
		`"level":"trace"`, `"cached":false`, `"missing_blobs":`, `"map":"utes"`,
	} {
		if !bytes.Contains(output.Bytes(), []byte(field)) {
			t.Errorf("missing plan diagnostic %s", field)
		}
	}
}

// installExample creates a private layout and cache for failure and recovery tests.
func installExample(t *testing.T) (mapstore.Options, *mapstore.Client, *mapstore.Map) {
	t.Helper()

	opts, cleanup := exampleStore()
	t.Cleanup(cleanup)

	client, err := mapstore.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	world, err := client.Pull(t.Context(), "utes", mapstore.Topographic)
	if err != nil {
		t.Fatal(err)
	}

	return opts, client, world
}
