// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"slices"
	"testing"

	"github.com/woozymasta/dzmap/internal/config"
)

// TestBuildOptions checks shared environment names, validation and CLI precedence.
func TestBuildOptions(t *testing.T) {
	t.Chdir(t.TempDir())

	t.Setenv("DZMAP_CONFIG", "worlds.yaml")
	t.Setenv("DZMAP_JOBS", "12")
	t.Setenv("JOBS", "0")
	t.Setenv("DZMAP_LOG_LEVEL", "warn")
	t.Setenv("DZMAP_LOG_FORMAT", "json")
	t.Setenv("DZMAP_LOG_TIMESTAMP", "unixms")
	t.Setenv("DZMAP_LOG_OUTPUT", "build.log")
	t.Setenv("DZMAP_CACHE_DIR", "test-layout")

	env, err := parseCommand("build", nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(env.Build.Args.Names) != 0 ||
		env.Sources.Config != "worlds.yaml" ||
		env.Cache.CacheDir != "test-layout" ||
		env.Build.Jobs != 12 {
		t.Fatalf("unexpected environment values: %+v", env)
	}

	if env.Logger.Level != "warn" ||
		env.Logger.Format != "json" ||
		env.Logger.TimestampFormat != "unixms" ||
		env.Logger.Output != "build.log" {
		t.Fatalf("unexpected logging options: %+v", env.Logger)
	}

	args := []string{"-j", "8", "--log-truncate", "-L", "debug", "sakhal", "utes"}

	opts, err := parseCommand("build", args)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(opts.Build.Args.Names, []string{"sakhal", "utes"}) ||
		opts.Logger.Level != "debug" ||
		!opts.Logger.FileTruncate ||
		opts.Build.Jobs != 8 {
		t.Fatalf("unexpected overrides: %+v", opts)
	}

	for _, invalid := range [][]string{
		{"--local"},
		{"--push"},
		{"--ephemeral"},
		{"--dry-run"},
		{"--game-version=1.30"},
		{"--revision=manual"},
		{"--jobs=257"},
		{"--jobs=0"},
		{"--timeout=-1s"},
		{"--zoom-limit=4"},
		{"--all"},
		{"--log-level=all"},
		{"--log-format=other"},
		{"--log-timestamp=other"},
	} {
		if _, err := parseCommand("build", invalid); err == nil {
			t.Errorf("accepted invalid options %q", invalid)
		}
	}

	t.Setenv("DZMAP_JOBS", "0")

	if _, err := parseCommand("build", nil); err == nil {
		t.Fatal("accepted invalid jobs from the environment")
	}
}

// TestBuildSelection rejects unknown maps and deduplicates selected names.
func TestBuildSelection(t *testing.T) {
	worlds := []config.Map{{Name: "utes", Size: 1}, {Name: "enoch"}}
	got, err := buildSelection(worlds, []string{"utes", "enoch", "utes"})

	if err != nil || len(got) != 2 || got[0].Name != "enoch" || got[1].Size != 1 {
		t.Fatalf("invalid selection: %v %v", got, err)
	}

	if _, err := buildSelection(worlds, []string{"remote"}); err == nil {
		t.Fatal("unknown map accepted without a registry")
	}

	if _, err := buildSelection(worlds, []string{"../world"}); err == nil {
		t.Fatal("invalid tag accepted")
	}
}

// TestBuildDisabled prevents a disabled map from being imported as an unknown tag.
func TestBuildDisabled(t *testing.T) {
	disabled := false
	worlds := []config.Map{{Name: "utes", Enabled: &disabled}, {Name: "enoch"}}
	got, err := buildSelection(worlds, nil)

	if err != nil || len(got) != 1 || got[0].Name != "enoch" {
		t.Fatalf("unexpected selection: %v %v", got, err)
	}

	if _, err := buildSelection(worlds, []string{"utes"}); err == nil {
		t.Fatal("disabled map selected")
	}
}
