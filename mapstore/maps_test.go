// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/woozymasta/dzmap/mapstore"
)

// TestCacheDir checks path precedence without touching the actual user cache.
func TestCacheDir(t *testing.T) {
	base := t.TempDir()
	t.Setenv("DZMAP_CACHE_DIR", "")
	t.Setenv("LocalAppData", base)
	t.Setenv("XDG_CACHE_HOME", base)
	t.Setenv("HOME", base)

	system, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}

	check := func(input, want string) {
		t.Helper()

		got, err := mapstore.CacheDir(input)
		if err != nil || got != want {
			t.Fatalf("CacheDir(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
	check("", filepath.Join(system, "dzmap"))

	custom := filepath.Join(base, "custom")
	t.Setenv("DZMAP_CACHE_DIR", custom)
	check("", custom)
	check(filepath.Join(base, "other"), filepath.Join(base, "other"))

	maps, err := mapstore.Installed("")
	if err != nil || len(maps) != 0 {
		t.Fatalf("empty cache: %v %v", maps, err)
	}

	if _, err := mapstore.Open("", "namalsk"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("open missing: %v", err)
	}

	if _, err := os.Stat(custom); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache lookup wrote to disk")
	}
}

// TestMapPaths covers invalid coordinates and attempts to open arbitrary files.
func TestMapPaths(t *testing.T) {
	m := new(mapstore.Map)

	for _, name := range []string{"../world", "test:1", "all", "upperCase"} {
		if _, err := mapstore.Open(t.TempDir(), name); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("accepted %q", name)
		}
	}

	if _, err := m.OpenTile(mapstore.Satellite, 1, 2, 0); !errors.Is(err, os.ErrInvalid) {
		t.Errorf("invalid X: %v", err)
	}

	if _, err := m.OpenTile(mapstore.Topographic, 0, 0, 0); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing tile: %v", err)
	}

	if _, err := m.OpenGeoJSON("../zones.geojson"); !errors.Is(err, os.ErrInvalid) {
		t.Errorf("invalid dataset: %v", err)
	}
}
