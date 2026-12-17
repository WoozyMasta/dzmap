// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/woozymasta/dzmap/mapstore"
	"github.com/woozymasta/png"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// TestTransferDisplay checks independent counters, map transitions and cleanup.
func TestTransferDisplay(t *testing.T) {
	var p transferProgress

	p.startMap("Publishing map", "island", 1, 2)

	for _, layer := range []string{"topo", "sat", "water"} {
		p.report(mapstore.ProgressEvent{Layer: layer, State: "queued", Total: 100})
	}

	for _, layer := range []string{"sat", "topo"} {
		p.report(mapstore.ProgressEvent{Layer: layer, State: "started", Total: 100})
	}

	p.report(mapstore.ProgressEvent{Layer: "sat", State: "progress", Bytes: 75, Total: 100})
	p.report(mapstore.ProgressEvent{Layer: "topo", State: "progress", Bytes: 25, Total: 100})
	p.report(mapstore.ProgressEvent{Layer: "water", State: "skipped"})

	if len(p.layers) != 2 || p.layers["sat"].bar.Current() != 75 || p.layers["topo"].bar.Current() != 25 {
		t.Fatal("layer counters are not independent")
	}

	p.report(mapstore.ProgressEvent{Layer: "sat", State: "completed", Total: 100})
	p.report(mapstore.ProgressEvent{Layer: "topo", State: "completed", Total: 100})
	p.success("island\tinstalled\n")
	p.startMap("Publishing map", "coast", 2, 2)

	if len(p.layers) != 0 || p.overall.Current() != 1 {
		t.Fatal("completed map did not advance the batch")
	}

	p.report(mapstore.ProgressEvent{Layer: "sat", State: "queued", Total: 100})
	p.report(mapstore.ProgressEvent{Layer: "sat", State: "failed"})
	p.stop()

	var single transferProgress

	single.startMap("Checking map", "island", 1, 1)

	if single.overall != nil || single.header == nil {
		t.Fatal("single map should have only a header")
	}

	single.stop()
}

// TestRegistryOptions covers the container environment and the publication workflow.
func TestRegistryOptions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_REGISTRY", "example.com/dzmap-maps")
	t.Setenv("DZMAP_MAPS", "vanilla,namalsk")
	t.Setenv("DZMAP_LAYERS", "topographic")
	t.Setenv("DZMAP_CACHE_DIR", "test-cache")
	t.Setenv("DZMAP_OFFLINE", "true")
	t.Setenv("DZMAP_NO_MANAGE", "true")

	opts, err := parseCommand("serve", nil)
	if err != nil {
		t.Fatal(err)
	}

	if opts.Serve.Names != "vanilla,namalsk" ||
		!opts.Offline ||
		!opts.Serve.NoManage ||
		opts.Selection.Layers != "topographic" ||
		opts.Cache.CacheDir != "test-cache" ||
		opts.Registry.Repository != "example.com/dzmap-maps" {
		t.Fatal("container environment was not applied")
	}

	names, err := expandMaps([]string{opts.Serve.Names})
	if err != nil || !slices.Equal(names, []string{
		"chernarusplus", "enoch", "namalsk", "nasdara", "sakhal",
	}) {
		t.Fatalf("unexpected selection %v: %v", names, err)
	}

	opts, err = parseCommand("build", []string{"namalsk"})
	if err != nil ||
		opts.Registry.Repository != "example.com/dzmap-maps" ||
		!slices.Equal(opts.Build.Args.Names, []string{"namalsk"}) {
		t.Fatalf("unexpected build arguments: %v", err)
	}

	opts, err = parseCommand("pull", []string{"-l", "satellite", "enoch", "namalsk"})
	if err != nil || opts.Selection.Layers != "satellite" || len(opts.Pull.Args.Names) != 2 {
		t.Fatalf("unexpected pull arguments: %v", err)
	}

	for _, name := range []string{"../world", "example:v2", "test/map", "latest", "all", ""} {
		if _, err := expandMaps([]string{name}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

// TestOfflineStartup reopens a selected installation without config.yaml or a registry.
func TestOfflineStartup(t *testing.T) {
	t.Chdir(t.TempDir())

	cache := t.TempDir()
	cmd := serverCommand{}
	opts := &options{Cache: cacheOptions{CacheDir: cache}}

	for _, offline := range []bool{false, true} {
		opts.Offline = offline

		empty := serverCommand{}

		state, err := empty.loadMaps(t.Context(), opts)
		if err != nil || len(state.Maps) != 0 {
			t.Fatalf("unexpected empty startup (offline=%t): %v", offline, err)
		}
	}

	requested := serverCommand{Names: "namalsk"}
	if _, err := requested.loadMaps(t.Context(), opts); err == nil {
		t.Fatal("explicit missing selection silently served")
	}

	const catalog = `schema: 2
defaults: {zoom: 1, tile_size: 16}
maps:
  - name: namalsk
    aliases: [testalias]
    size: 1024
    layers:
      satellite: {source: map.png}
`

	var data bytes.Buffer

	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("map.png", data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("catalog.yaml", []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DZMAP_CACHE_DIR", cache)
	t.Setenv("DZMAP_LOG_OUTPUT", "stderr")

	for _, args := range [][]string{
		{"build", "--config=catalog.yaml", "--offline"},
		{"ls", "--offline", "namalsk"},
		{"build", "--config=catalog.yaml", "--offline", "--force"},
	} {
		if code := Run(args); code != 0 {
			t.Fatalf("%q exited with %d", args, code)
		}
	}

	if _, err := os.Stat(filepath.Join(cache, "index.json")); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(cache, "active")); !os.IsNotExist(err) {
		t.Fatal("unexpected second store")
	}

	ctx, err := cmd.loadMaps(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}

	if len(ctx.Maps) != 1 ||
		ctx.ByName["testalias"] == nil ||
		ctx.ByName["testalias"] != ctx.ByName["namalsk"] ||
		!ctx.Maps[0].NoTopographic ||
		ctx.Maps[0].NoSatellite {
		t.Fatal("bad installed map context")
	}

	t.Run("transfer diagnostics", func(t *testing.T) {
		testMapDiagnostics(t, cache)
	})
}

// TestPullTargets checks source selection before any registry traffic.
func TestPullTargets(t *testing.T) {
	var opts options

	opts.Registry.Repository = "example.org/maps"

	got, err := pullTargets([]string{
		"sakhal,sakhal",
		"localhost:5000/maps:enoch",
	}, &opts)
	if err != nil {
		t.Fatal(err)
	}

	want := []pullTarget{
		{name: "enoch", repository: "localhost:5000/maps"},
		{name: "sakhal", repository: "example.org/maps"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	const ref = "localhost:5000/maps:sakhal"

	for _, args := range [][]string{
		{"sakhal", ref},
		{"example.org/maps"},
		{"all"},
	} {
		if _, err := pullTargets(args, &opts); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}

	opts.Offline = true
	if _, err := pullTargets([]string{ref}, &opts); err == nil {
		t.Fatal("accepted remote source offline")
	}
}

// testMapDiagnostics pulls the local fixture twice to exercise both plan paths.
func testMapDiagnostics(t *testing.T, layout string) {
	t.Helper()

	previous, level := log.Logger, zerolog.GlobalLevel()

	t.Cleanup(func() {
		log.Logger = previous

		zerolog.SetGlobalLevel(level)
	})

	var output bytes.Buffer

	log.Logger = zerolog.New(&output)

	zerolog.SetGlobalLevel(zerolog.TraceLevel)

	ctx, stop := commandContext()
	defer stop()

	client, err := mapstore.New(mapstore.Options{Layout: layout, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if _, err := client.Pull(ctx, "namalsk", mapstore.Auto); err != nil {
			t.Fatal(err)
		}
	}

	for _, field := range []string{
		"Fetching OCI metadata",
		"Checked layer blob",
		"Activated map revision",
		"Installed map matches",
		`"level":"trace"`,
		`"cached":false`,
		`"missing_blobs":1`,
	} {
		if !bytes.Contains(output.Bytes(), []byte(field)) {
			t.Errorf("missing transfer diagnostic %s", field)
		}
	}
}
