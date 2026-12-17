// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/woozymasta/dzmap/internal/publisher"
)

// TestCheckActions avoids recommending a push when publication state is uncertain.
func TestCheckActions(t *testing.T) {
	for _, tc := range []struct {
		local  string // State of the installed artifact.
		remote string // State of the registry tag.
		want   string // Suggested next command.
	}{
		{"current", "current", "-"},
		{"current", "missing", "push"},
		{"current", "different", "push"},
		{"missing", "current", "pull"},
		{"different", "current", "pull"},
		{"missing", "missing", "build"},
		{"different", "different", "build"},
		{"partial", "current", "-"},
		{"partial", "missing", "-"},
		{"current", "unknown", "-"},
		{"unknown", "missing", "-"},
		{"current", "offline", "-"},
		{"different", "offline", "build"},
	} {
		row := checkRow{
			local:  publisher.Comparison{State: tc.local},
			remote: publisher.Comparison{State: tc.remote},
		}
		if got := row.action(); got != tc.want {
			t.Errorf("%s / %s: got %q, want %q", tc.local, tc.remote, got, tc.want)
		}
	}

	row := checkRow{
		local:  publisher.Comparison{State: "current", Digest: "first"},
		remote: publisher.Comparison{State: "current", Digest: "second"},
	}
	if row.action() != "review" {
		t.Fatal("different digests do not establish which build is newer")
	}

	row.local = publisher.Comparison{
		State:   "different",
		Digest:  "local",
		Changes: []string{"water.geojson", "satellite"},
	}

	var out bytes.Buffer

	row.print(&out, true)

	if !strings.Contains(out.String(), "pull\tsat,geo:1") || !strings.Contains(out.String(), "water.geojson") {
		t.Fatal(out.String())
	}
}

// TestCheckOffline verifies that a preview needs neither a registry nor a writable store.
func TestCheckOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_LOG_OUTPUT", "stderr")

	const catalog = `schema: 2
maps:
  - name: utes
    size: 5120
    layers:
      satellite: {source: "https://example.invalid/{z}/{x}/{y}.webp"}
`

	if err := os.WriteFile("config.yaml", []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}

	if code := Run([]string{"check", "-o", "-d", "maps", "-c", "config.yaml", "utes"}); code != 0 {
		t.Fatalf("offline check exited with %d", code)
	}

	if _, err := os.Stat("maps"); !os.IsNotExist(err) {
		t.Fatal("check created the local store")
	}
}
