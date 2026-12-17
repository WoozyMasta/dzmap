// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"bytes"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/woozymasta/png"
)

// TestBuildCache covers first builds, selective invalidation and a failed replacement.
func TestBuildCache(t *testing.T) {
	t.Chdir(t.TempDir())

	var payload bytes.Buffer

	if err := png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}

	var requests atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)

		if strings.HasPrefix(r.URL.Path, "/bad/") {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		_, _ = w.Write(payload.Bytes())
	}))

	defer upstream.Close()

	layout := registry.Store("out")

	b := Builder{Local: layout, HTTP: upstream.Client(), Workers: 2}
	w := &config.Map{
		Name: "world",
		Layers: map[string]*config.Layer{
			"topographic": {Source: upstream.URL + "/a/{z}/{x}/{y}", Zoom: 1},
			"satellite":   {Source: upstream.URL + "/b/{z}/{x}/{y}", Zoom: 1},
		},
	}
	meta := &mapstore.Metadata{Name: w.Name, Zoom: 1}
	run := func() Report {
		t.Helper()

		report, err := b.Build(t.Context(), w, meta)
		if err != nil {
			t.Fatal(err)
		}

		return report
	}

	first := run()

	if len(first.Build) != 2 || requests.Load() != 10 {
		t.Fatal("unexpected first build")
	}

	second := run()
	if second.Changed || second.Digest != first.Digest || requests.Load() != 10 {
		t.Fatal("cache hit requested source tiles")
	}

	meta.LayerInfo = map[string]mapstore.LayerInfo{"satellite": {Name: "changed credit"}}

	if r := run(); !r.Changed || len(r.Build) > 0 || requests.Load() != 10 {
		t.Fatal("metadata update rebuilt tiles")
	}

	w.Layers["satellite"].Source = upstream.URL + "/v2/{z}/{x}/{y}"
	changed := run()

	if !slices.Equal(changed.Build, []string{"satellite"}) || requests.Load() != 15 {
		t.Fatalf("invalid update: %+v", changed)
	}

	w.Layers["topographic"].Source = upstream.URL + "/v3/{z}/{x}/{y}"
	w.Layers["satellite"].Source = upstream.URL + "/bad/{z}/{x}/{y}"

	if _, err := b.Build(t.Context(), w, meta); err == nil {
		t.Fatal("broken layer was published")
	}

	current, err := read(t.Context(), layout, w.Name)
	if err != nil || current == nil || current.target.Digest.String() != changed.Digest {
		t.Fatal("failed build changed the active tag")
	}

	w.Layers["satellite"].Source = upstream.URL + "/v4/{z}/{x}/{y}"
	before := requests.Load()

	if r := run(); !slices.Equal(r.Build, []string{"satellite"}) || requests.Load()-before != 5 {
		t.Fatalf("completed topographic layer was not resumed: %+v", r)
	}

	if _, err := os.Stat(pendingPath(layout, w.Name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("completed build left a checkpoint")
	}

	current, err = read(t.Context(), layout, "world")
	if err != nil {
		t.Fatal(err)
	}

	path := layout.BlobPath(&current.target)
	if err := os.WriteFile(
		path, bytes.Repeat([]byte{'x'}, len(current.raw)), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := b.Build(t.Context(), w, meta); err == nil {
		t.Fatal("damaged manifest accepted")
	}

	b.Force = true

	if r := run(); r.Changed || len(r.Build) != 2 {
		t.Fatalf("unexpected forced rebuild: %+v", r)
	}

	if _, err := read(t.Context(), b.Local, w.Name); err != nil {
		t.Fatal(err)
	}
}

// TestRepairCache verifies repair annotations and strict cache selection.
func TestRepairCache(t *testing.T) {
	t.Chdir(t.TempDir())

	var payload bytes.Buffer

	if err := png.Encode(
		&payload, image.NewRGBA(image.Rect(0, 0, 16, 16)),
	); err != nil {
		t.Fatal(err)
	}

	var healthy atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() && strings.HasSuffix(r.URL.Path, "/1/0/0") {
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}

		_, _ = w.Write(payload.Bytes())
	}))
	defer server.Close()

	b := Builder{Local: "store", HTTP: server.Client(), Workers: 4}
	w := &config.Map{
		Name: "world",
		Layers: map[string]*config.Layer{
			"topographic": {Source: server.URL + "/topo/{z}/{x}/{y}", Zoom: 1},
			"satellite":   {Source: server.URL + "/sat/{z}/{x}/{y}", Zoom: 1},
		},
	}
	meta := &mapstore.Metadata{Name: w.Name, Zoom: 1}

	for _, built := range []int{2, 0} {
		report, err := b.Build(t.Context(), w, meta)
		if err != nil || len(report.Build) != built {
			t.Fatalf("expected %d rebuilt layers, got %+v: %v", built, report, err)
		}

		for _, layer := range []string{"topographic", "satellite"} {
			if !slices.Equal(report.Repaired[layer], []string{"1/0/0:parent"}) {
				t.Fatalf("unexpected repairs: %v", report.Repaired)
			}
		}
	}

	healthy.Store(true)

	b.NoRepair = true

	report, err := b.Build(t.Context(), w, meta)
	if err != nil || len(report.Build) != 2 || len(report.Repaired) != 0 {
		t.Fatalf("strict build reused repairs: %+v, %v", report, err)
	}
}

// TestConcurrentBuilds checks shared blobs, independent tags and same-map checkpoints.
func TestConcurrentBuilds(t *testing.T) {
	prepareSource(t)

	var wg sync.WaitGroup

	var built atomic.Int32

	for _, name := range []string{"island", "world", "island", "coast", "world"} {
		wg.Go(func() {
			r, err := buildSource(t, name, false)
			if err != nil {
				t.Error(err)

				return
			}

			if len(r.Build) != 0 {
				built.Add(1)
			}
		})
	}

	wg.Wait()

	names, err := mapstore.InstalledNames("out")
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(names, []string{"coast", "island", "world"}) || built.Load() != 3 {
		t.Fatalf("got tags %v from %d builds", names, built.Load())
	}
}

// TestLayoutIsolation keeps a damaged neighbor from blocking local pulls.
func TestLayoutIsolation(t *testing.T) {
	prepareSource(t)

	layout := registry.Store("out")

	for _, name := range []string{"good", "broken"} {
		if _, err := buildSource(t, name, false); err != nil {
			t.Fatal(err)
		}
	}

	broken, err := read(t.Context(), layout, "broken")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(layout.BlobPath(&broken.target), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	client, err := mapstore.New(mapstore.Options{Layout: "out", CacheDir: "cache"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := client.Pull(t.Context(), "good", ""); err != nil {
		t.Fatal(err)
	}

	if _, err := client.Pull(t.Context(), "broken", ""); err == nil {
		t.Fatal("broken manifest accepted")
	}
}

// TestInvalidIndex prevents a forced rebuild from silently dropping other tags.
func TestInvalidIndex(t *testing.T) {
	prepareSource(t)

	if _, err := buildSource(t, "world", false); err != nil {
		t.Fatal(err)
	}

	const damaged = `{"schemaVersion":2}`

	if err := os.WriteFile("out/index.json", []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := buildSource(t, "world", true); err == nil {
		t.Fatal("invalid index accepted")
	}

	if data, err := os.ReadFile("out/index.json"); err != nil || string(data) != damaged {
		t.Fatal("damaged index was replaced")
	}
}

// TestRegistryFailure checks that only a missing tag triggers a source build.
func TestRegistryFailure(t *testing.T) {
	var requests atomic.Int32

	srv := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/v2/") {
				requests.Add(1)
			}

			w.WriteHeader(http.StatusForbidden)
		}),
	)

	defer srv.Close()

	repo, err := registry.New(
		strings.TrimPrefix(srv.URL, "http://")+"/maps", "", true,
	)
	if err != nil {
		t.Fatal(err)
	}

	layout := registry.Store(t.TempDir())

	b := Builder{Local: layout, Repo: repo, HTTP: srv.Client(), Workers: 1}
	w := &config.Map{Name: "world", Layers: map[string]*config.Layer{
		"topographic": {Source: srv.URL + "/tiles/{z}/{x}/{y}"},
	}}

	local, remote, err := b.Check(t.Context(), w, mapstore.Metadata{Name: w.Name})
	if err == nil || local.State != "missing" || remote.State != "unknown" || requests.Load() != 0 {
		t.Fatalf("unexpected registry failure: %+v %+v %v", local, remote, err)
	}

	if _, err := b.Build(
		t.Context(), w, &mapstore.Metadata{Name: w.Name},
	); err == nil || requests.Load() != 0 {
		t.Fatal("unavailable registry triggered source rebuild")
	}
}

// prepareSource provides a single shared raster in a fresh directory.
func prepareSource(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())

	var payload bytes.Buffer

	if err := png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("source.png", payload.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// buildSource creates an independent builder for the same layout.
func buildSource(t *testing.T, name string, force bool) (Report, error) {
	t.Helper()

	b := Builder{Local: "out", Workers: 1, Force: force}
	w := config.Map{Name: name, Layers: map[string]*config.Layer{
		mapstore.Topographic: {Source: "source.png", TileSize: 16},
	}}

	return b.Build(t.Context(), &w, &mapstore.Metadata{Name: name})
}
