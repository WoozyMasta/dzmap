// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package crawler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/geo"
)

// catalogHeader deliberately uses identifiers different from the adapter names.
const catalogHeader = `schema: 2
defaults: {provider: primary}
providers:
  primary:
    name: My Xam credit
    catalog: xam
    ext: webp
    templates:
      topographic: https://static.xam.nu/dayz/maps/{map}/{version}/topographic/{z}/{x}/{y}.{ext}
      satellite: https://static.xam.nu/dayz/maps/{map}/{version}/satellite/{z}/{x}/{y}.{ext}
      locations: https://static.xam.nu/dayz/json/{map}/{version}.json
    formats:
      locations: xam
  other:
    name: iZurvive
    catalog: izurvive
    ext: webp
    templates:
      topographic: https://maps.izurvive.com/maps/{map}-Top/{version}/tiles/{z}/{x}/{y}.{ext}
      satellite: https://maps.izurvive.com/maps/{map}-Sat/{version}/tiles/{z}/{x}/{y}.{ext}
      locations: https://www.izurvive.com/assets/{map}/citynames-{version}.json
    formats:
      locations: izurvive
`

// pages restricts test traffic to a local copy of each provider's relevant metadata.
type pages map[string]string

// RoundTrip turns unknown URLs into missing assets without contacting the network.
func (p pages) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := p[req.URL.String()]
	status := http.StatusOK

	if !ok {
		status = http.StatusNotFound
	}

	return &http.Response{
		Request:    req,
		StatusCode: status,
		Status:     http.StatusText(status),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

// TestUpdate checks the same discovery and merge path in preview and write modes.
func TestUpdate(t *testing.T) {
	const input = catalogHeader + `# a comment
maps:
  - name: enoch
    key: livonia
    aliases: [livonia]
    id: 9007199254740993
    zoom: 5
    layers:
      topographic: "old"
      satellite: {version: old, zoom: 4}
      locations: old
  - name: varlind
    provider: other
    layers:
      satellite: "old"
      locations: old
  - name: custom
    layers:
      satellite: {source: "${DZMAP_TEST_PATH}/map.tif"}
      locations:
        inline: {type: FeatureCollection, features: []}
`

	t.Setenv("DZMAP_TEST_PATH", "source")

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: testPages(t)}

	var preview, applied bytes.Buffer

	var events []string

	progress := func(site string, done, total int) {
		events = append(events, fmt.Sprintf("%s %d/%d", site, done, total))
	}

	if err := Update(client, path, true, &preview, progress); err != nil {
		t.Fatal(err)
	}

	const want = "izurvive 0/0,izurvive 0/1,izurvive 1/1,xam 0/0,xam 0/2,xam 1/2,xam 2/2"

	if got := strings.Join(events, ","); got != want {
		t.Fatalf("crawl progress = %q, want %q", got, want)
	}

	if got := readFile(t, path); got != input {
		t.Fatal("preview modified the file")
	}

	if err := Update(client, path, false, &applied, nil); err != nil {
		t.Fatal(err)
	}

	if strings.Replace(preview.String(), "Dry run: ", "", 1) != applied.String() {
		t.Fatal("preview and applied changes differ")
	}

	got := readFile(t, path)
	for _, want := range []string{
		"# a comment",
		"My Xam credit",
		"${DZMAP_TEST_PATH}",
		"1.30-2",
		"newmap2",
		"Jun.1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in updated file", want)
		}
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(cfg.Maps) != 4 ||
		cfg.Maps[0].ID != 9007199254740993 ||
		cfg.Maps[0].ZoomLimit != 5 ||
		cfg.Maps[0].Layers["satellite"].Zoom != 4 ||
		!strings.Contains(cfg.Maps[0].Layers["topographic"].Source, "/one/topographic/") ||
		!strings.Contains(cfg.Maps[0].Layers["satellite"].Source, "/two/satellite/") ||
		!strings.Contains(cfg.Maps[1].Layers["satellite"].Source, "/Arland-Sat/2/tiles/{z}/{x}/{tms_y}.png") ||
		!strings.Contains(cfg.Maps[1].Layers["locations"].Source, "citynames-abcdef.json") ||
		cfg.Maps[1].Layers["locations"].Format != "izurvive" ||
		cfg.Maps[2].Layers["locations"].Inline == nil ||
		cfg.Maps[3].Name != "newmap" ||
		!strings.Contains(cfg.Maps[3].Layers["topographic"].Source, "/newmap2/April/topographic/{z}/{x}/{y}.jpg") ||
		!strings.Contains(cfg.Maps[3].Layers["locations"].Source, "/newmap/Jun.1.json") {
		t.Fatalf("unexpected map metadata: %+v", cfg.Maps)
	}

	if err := Update(client, path, false, io.Discard, nil); err != nil {
		t.Fatal(err)
	}

	if readFile(t, path) != got {
		t.Fatal("second run modified the configuration")
	}
}

// TestUpdateJSON preserves numeric IDs, direct sources and the selected file format.
func TestUpdateJSON(t *testing.T) {
	const input = `{
  "schema": 2,
  "providers": {
    "xam": {
      "catalog": "xam",
      "name": "Xam",
      "templates": {
        "satellite": "https://example.org/{map}/{version}/{z}/{x}/{y}.{ext}"
      }
    }
  },
  "maps": [{
    "name": "enoch",
    "id": 9007199254740993,
    "layers": {
      "satellite": {
        "source": "local.tif"
      }
    }
  }]
}`

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Update(
		&http.Client{Transport: testPages(t)}, path, false, io.Discard, nil,
	); err != nil {
		t.Fatal(err)
	}

	data := readFile(t, path)
	if !json.Valid([]byte(data)) ||
		!strings.Contains(data, "9007199254740993") ||
		!strings.Contains(data, "local.tif") ||
		!strings.Contains(data, `"April"`) {
		t.Fatalf("unexpected JSON output: %s", data)
	}
}

// TestIncompleteCatalog protects the original file if discovery fails on either site.
func TestIncompleteCatalog(t *testing.T) {
	const input = catalogHeader + "maps: []\n"

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, url := range []string{
		xamBase + "/js/bundle.123.js",
		xamStatic + "json/newmap/Jun.1.json",
		izBase + "/",
		izBase + "/arland",
	} {
		fixture := testPages(t)
		fixture[url] = "invalid"

		if err := Update(
			&http.Client{Transport: fixture}, path, false, io.Discard, nil,
		); err == nil {
			t.Fatalf("accepted invalid document at %s", url)
		}

		if readFile(t, path) != input {
			t.Fatal("partial update after source failure")
		}
	}
}

// TestProtectedEntries ensures discovery cannot reintroduce disabled sources.
func TestProtectedEntries(t *testing.T) {
	const input = catalogHeader + `maps:
  - name: enoch
    layers:
      topographic: {pinned: true, version: "pinned"}
      satellite: {enabled: false, version: "old"}
      locations: "${DZMAP_TEST_VERSION:-old}"
  - name: varlind
    enabled: false
  - name: newmap
    pinned: true
    layers: {satellite: "frozen"}
`

	path := filepath.Join(t.TempDir(), "config.yaml")

	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Update(
		&http.Client{Transport: testPages(t)}, path, false, io.Discard, nil,
	); err != nil {
		t.Fatal(err)
	}

	if readFile(t, path) != input {
		t.Fatal("modified a protected entry")
	}
}

// TestVectorVersions checks independent revisions and case-sensitive asset paths.
func TestVectorVersions(t *testing.T) {
	fixture := testPages(t)

	world, err := izEntry([]byte(fixture[izBase+"/arland"]))
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]release{
		"locations": {key: "arland", version: "abcdef"},
		"loot":      {key: "Arland", version: "ef01"},
		"tiers":     {key: "arland", version: "34ab"},
	}
	for key, version := range want {
		if got := world.layers[key]; got != version {
			t.Errorf("%s: got %+v, want %+v", key, got, version)
		}
	}

	url := xamStatic + "json/livonia/1.30-2.json"

	world, err = xamEntry([]byte(fixture[url]), url)
	if err != nil {
		t.Fatal(err)
	}

	if got := world.layers["markers"]; got.key != "livonia" || got.version != "1.30-2" {
		t.Fatalf("unexpected Xam marker revision: %+v", got)
	}
}

// TestCrawlCalibration matches aliases across providers and checks preview and repeat runs.
func TestCrawlCalibration(t *testing.T) {
	const input = catalogHeader + `maps:
  - name: enoch
    key: livonia
    aliases: [livonia, arland]
    size: 12800
    layers:
      topographic: one
      locations: {provider: other, key: arland, version: abcdef}
`

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	fixture := testPages(t)

	ref := make([]string, 0, 24)
	cities := make([]string, 0, 24)

	for i := range 24 {
		lon, lat := i*10-120, (i*37)%120-60
		u, v := geo.Unit(float64(lon), float64(lat))
		ref = append(ref, fmt.Sprintf(`{"s":["Town%d"],"p":[%.12f,%.12f]}`, i, (v-1)*256, (u+0.002)*256))
		cities = append(cities, fmt.Sprintf(`{"nameEN":"Town%d","lat":%d,"lng":%d}`, i, lat, lon))
	}

	url := xamStatic + "json/livonia/1.30-2.json"
	fixture[url] = strings.TrimSuffix(strings.TrimSpace(fixture[url]), "}") +
		`,"markers":{"locations":[` + strings.Join(ref, ",") + "]}}"
	fixture[izBase+"/assets/arland/citynames-abcdef.json"] = "[" + strings.Join(cities, ",") + "]"

	client := &http.Client{Transport: fixture}

	for _, preview := range []bool{true, false} {
		var report bytes.Buffer

		if err := Update(client, path, preview, &report, nil); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(report.String(), "enoch.locations bounds") {
			t.Fatal(report.String())
		}

		if preview && readFile(t, path) != input {
			t.Fatal("preview modified catalog")
		}
	}

	first := readFile(t, path)
	if !strings.Contains(first, "min_x: 25.6") {
		t.Fatal(first)
	}

	if err := Update(client, path, false, io.Discard, nil); err != nil {
		t.Fatal(err)
	}

	if readFile(t, path) != first {
		t.Fatal("repeated calibration changed catalog")
	}
}

// testPages includes a split Xam tile version and a TMS layer from iZurvive.
func testPages(t *testing.T) pages {
	t.Helper()

	return pages{
		xamBase + "/":                          readFile(t, "testdata/xam/index.html"),
		xamBase + "/js/bundle.123.js":          readFile(t, "testdata/xam/bundle.123.js"),
		xamStatic + "json/livonia/1.30-2.json": readFile(t, "testdata/xam/livonia.json"),
		xamStatic + "json/newmap/Jun.1.json":   readFile(t, "testdata/xam/newmap.json"),

		izBase + "/":       readFile(t, "testdata/izurvive/index.html"),
		izBase + "/arland": readFile(t, "testdata/izurvive/arland.html"),
	}
}

// readFile preserves whitespace for exact comparisons and parsing of provider responses.
func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
