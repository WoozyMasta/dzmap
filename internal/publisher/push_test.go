// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"archive/tar"
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/woozymasta/png"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// repositoryFixture implements the small subset of OCI Distribution used by the client.
type repositoryFixture struct {
	data map[string][]byte // Blobs by digest and manifests by both tag and digest.
	gets map[string]int    // Body transfers excluding HEAD checks.
	mu   sync.Mutex        // Protects simultaneous HTTP connections.
}

// ServeHTTP accepts monolithic uploads and preserves older manifests by digest.
func (f *repositoryFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	const root = "/v2/example/maps/"

	path := strings.TrimPrefix(r.URL.Path, root)
	key := filepath.Base(path)
	manifest := strings.HasPrefix(path, "manifests/")

	switch r.Method {
	case http.MethodPost:
		w.Header().Set("Location", root+"blobs/uploads/1")
		w.WriteHeader(http.StatusAccepted)

	case http.MethodPut:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		hash := digest.FromBytes(data).String()
		f.data[hash] = data

		if manifest {
			f.data[key] = data
		}

		w.Header().Set("Docker-Content-Digest", hash)
		w.WriteHeader(http.StatusCreated)

	case http.MethodGet, http.MethodHead:
		if path == "tags/list" {
			w.Header().Set("Content-Type", "application/json")

			_, _ = io.WriteString(w, `{"name":"example/maps","tags":["0","full","slim","other","testmap"]}`)

			return
		}

		data, ok := f.data[key]
		if !ok {
			http.NotFound(w, r)

			return
		}

		media := "application/octet-stream"
		if manifest {
			media = v1.MediaTypeImageManifest
			if key == "0" {
				media = v1.MediaTypeImageIndex
			}

			if key == "full" {
				media = "application/vnd.docker.distribution.manifest.v2+json"
			}
		}

		w.Header().Set("Content-Type", media)
		w.Header().Set("Docker-Content-Digest", digest.FromBytes(data).String())
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))

		if r.Method == http.MethodGet {
			f.gets[key]++
			_, _ = w.Write(data)
		}

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// TestParallelUpload holds the first four PUTs open until they overlap.
func TestParallelUpload(t *testing.T) {
	fixture := &repositoryFixture{data: make(map[string][]byte), gets: make(map[string]int)}
	gate := make(chan struct{})

	var puts atomic.Int32

	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				if puts.Add(1) == 4 {
					close(gate)
				}

				select {
				case <-gate:
				case <-time.After(5 * time.Second):
					t.Error("four uploads did not overlap")
					w.WriteHeader(http.StatusBadRequest)

					return
				}
			}

			fixture.ServeHTTP(w, r)
		}),
	)
	defer server.Close()

	repo, err := registry.New(
		strings.TrimPrefix(server.URL, "http://")+"/example/maps", "", true,
	)
	if err != nil {
		t.Fatal(err)
	}

	b := Builder{Local: registry.Store(t.TempDir()), Repo: repo}
	a := &artifact{}
	a.meta.Name = "world"

	for i := range 7 {
		title := strconv.Itoa(i) + ".geojson.zst"

		d, err := b.Local.Put(
			registry.GeoType, nil, func(w io.Writer) error {
				_, err := io.WriteString(w, title)

				return err
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		d.Annotations = map[string]string{v1.AnnotationTitle: title}
		a.layers = append(a.layers, d)
	}

	a.layers = append(a.layers, a.layers[0])
	fixture.data[a.layers[6].Digest.String()] = []byte("6.geojson.zst")

	var queued, active, peak, completed, skipped int

	b.OnProgress = func(e registry.ProgressEvent) {
		switch e.State {
		case "queued":
			queued++

		case "started":
			if queued != 7 {
				t.Errorf("started with %d queued layers", queued)
			}

			active++
			peak = max(peak, active)

		case "completed":
			active--
			completed++

		case "skipped":
			skipped++
		}
	}

	if err := registry.TransferLayers(
		t.Context(), a.meta.Name, a.layers, b.OnProgress, b.upload,
	); err != nil {
		t.Fatal(err)
	}

	if peak != 4 || active != 0 || completed != 6 || skipped != 1 || puts.Load() != 6 {
		t.Fatalf(
			"peak=%d active=%d completed=%d skipped=%d puts=%d",
			peak, active, completed, skipped, puts.Load(),
		)
	}
}

// TestMapLifecycle exercises real ORAS requests, selection, stable tags and failed activation.
func TestMapLifecycle(t *testing.T) {
	t.Chdir(t.TempDir())

	ctx := t.Context()
	fixture := &repositoryFixture{data: make(map[string][]byte), gets: make(map[string]int)}
	server := httptest.NewServer(fixture)

	defer server.Close()

	name := strings.TrimPrefix(server.URL, "http://") + "/example/maps"

	repo, err := registry.New(name, "", true)
	if err != nil {
		t.Fatal(err)
	}

	layout := registry.Store("layout")

	pub := Builder{Local: layout, Repo: repo, Workers: 2, HTTP: server.Client()}

	var events []mapstore.ProgressEvent

	opts := mapstore.Options{
		Registry:   name,
		CacheDir:   "cache",
		PlainHTTP:  true,
		OnProgress: func(e mapstore.ProgressEvent) { events = append(events, e) },
	}

	c, err := mapstore.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	write := func(key, body string) {
		path := filepath.Join("maps", "testmap", key)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for i, path := range []string{"top.png", "sat.png"} {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		img.Set(0, 0, color.RGBA{R: []uint8{0, 255}[i], A: 255})

		var buf bytes.Buffer

		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write("zones.geojson", `{"type":"FeatureCollection","features":[],"rev":1}`)

	w := &config.Map{
		Name: "testmap",
		Layers: map[string]*config.Layer{
			"topographic": {Source: "top.png", TileSize: 16, Zoom: 1},
			"satellite":   {Source: "sat.png", TileSize: 16, Zoom: 2},
			"locations":   {Inline: map[string]any{"type": "FeatureCollection", "features": []any{}}},
			"zones":       {Source: "maps/testmap/zones.geojson", Format: "geojson"},
		},
	}
	meta := &mapstore.Metadata{
		Name: w.Name,
		ID:   221100,
		Size: 12800,
		Zoom: 2,
		LayerInfo: map[string]mapstore.LayerInfo{
			"topographic": {Name: "Terrain", Zoom: 1},
			"satellite":   {Name: "Imagery", Zoom: 2},
		},
	}

	var published string

	push := func() string {
		rep, err := pub.Build(ctx, w, meta)
		if err != nil {
			t.Fatal(err)
		}

		remote, err := pub.lookup(ctx, w.Name)
		if err != nil {
			t.Fatal(err)
		}

		if (remote == nil && published != "") || (remote != nil && remote.target.Digest.String() != published) {
			t.Fatal("build changed the registry tag before push")
		}

		hash, err := pub.Push(ctx, w.Name)
		if err != nil || hash != rep.Digest {
			t.Fatalf("push: digest %q, want %q, error %v", hash, rep.Digest, err)
		}

		published = hash

		return hash
	}
	hash := push()

	fixture.mu.Lock()

	for tag, body := range map[string]string{
		"0":     `{"schemaVersion":2,"manifests":[]}`,
		"full":  `{"schemaVersion":2,"layers":[]}`,
		"slim":  `{"schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json"}}`,
		"other": `{"schemaVersion":2,"artifactType":"application/example"}`,
	} {
		fixture.data[tag] = []byte(body)
		fixture.data[digest.FromString(body).String()] = []byte(body)
	}

	fixture.mu.Unlock()

	names, err := c.List(ctx)
	if err != nil || !slices.Equal(names, []string{"testmap"}) {
		t.Fatalf("catalog: %v, %v", names, err)
	}

	if _, err := c.Pull(ctx, "slim", mapstore.Auto); !errors.Is(err, registry.ErrNotMap) {
		t.Fatalf("explicit image pull: %v", err)
	}

	fixture.mu.Lock()

	broken := []byte(`{"schemaVersion":2,"artifactType":"application/vnd.dzmap.map.v1"}`)
	fixture.data["other"] = broken
	fixture.data[digest.FromBytes(broken).String()] = broken
	fixture.mu.Unlock()

	names, err = c.List(ctx)
	if err == nil || !strings.Contains(err.Error(), "other") || !slices.Equal(names, []string{"testmap"}) {
		t.Fatalf("broken map in mixed catalog: %v, %v", names, err)
	}

	localState, remoteState, err := pub.Check(ctx, w, *meta)
	if err != nil ||
		localState.State != "current" ||
		remoteState.State != "current" ||
		remoteState.Digest != hash {
		t.Fatalf("check published: %+v %+v %v", localState, remoteState, err)
	}

	fixture.mu.Lock()
	clear(fixture.gets)
	fixture.mu.Unlock()

	summary, err := c.Inspect(ctx, w.Name)
	if err != nil ||
		summary.Digest != hash ||
		summary.SteamID != "221100" ||
		summary.SteamURL != "https://store.steampowered.com/app/221100/" ||
		summary.Description != "DayZ map testmap · 12800 × 12800 m · 163.84 km² · Steam Store ID 221100" ||
		summary.SideMeters != 12800 ||
		summary.AreaKM2 != 163.84 ||
		summary.Size == 0 ||
		len(summary.Layers) != 4 {
		t.Fatalf("unexpected registry summary: %+v, %v", summary, err)
	}

	fixture.mu.Lock()

	for key := range fixture.gets {
		if key != hash && key != w.Name {
			t.Errorf("Inspect downloaded blob %s", key)
		}
	}

	fixture.mu.Unlock()

	cold := registry.Store("cold")

	reuse := pub
	reuse.Local = cold
	pulled, err := reuse.Build(ctx, w, meta)

	if err != nil ||
		len(pulled.Pull) != 4 ||
		pulled.Digest != hash ||
		len(pulled.Build) != 0 {
		t.Fatalf("registry cache: %+v %v", pulled, err)
	}

	// Count client downloads independently of the cold build above.
	fixture.mu.Lock()
	clear(fixture.gets)
	fixture.mu.Unlock()

	local, err := mapstore.New(mapstore.Options{Layout: "layout", CacheDir: "localcache"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := local.Pull(ctx, w.Name, mapstore.Both); err != nil {
		t.Fatal(err)
	}

	world, err := mapstore.Open("localcache", w.Name)
	if err != nil {
		t.Fatal(err)
	}

	mirror := &repositoryFixture{data: make(map[string][]byte), gets: make(map[string]int)}
	target := httptest.NewServer(mirror)

	defer target.Close()

	mirrorRepo, err := registry.New(
		strings.TrimPrefix(target.URL, "http://")+"/example/maps", "", true,
	)
	if err != nil {
		t.Fatal(err)
	}

	copyBuilder := Builder{Repo: mirrorRepo, Local: "localcache"}
	if got, err := copyBuilder.Push(ctx, world.Name); err != nil || got != hash {
		t.Fatalf("republished map digest = %q, want %q: %v", got, hash, err)
	}

	// A pull must be usable as a build cache without extracting or rewriting a layer.
	localBuild := Builder{Local: "localcache", Workers: 1}
	reused, err := localBuild.Build(ctx, w, meta)

	if err != nil || len(reused.Reuse) != 4 || len(reused.Build) != 0 || reused.Digest != hash {
		t.Fatalf("build after pull: %+v, %v", reused, err)
	}

	stamp := time.Unix(42, 0)

	if err := os.Chtimes("top.png", stamp, stamp); err != nil {
		t.Fatal(err)
	}

	if push() != hash {
		t.Fatal("file timestamps changed the manifest digest")
	}

	check := func(filter string) *mapstore.Plan {
		p, err := c.Check(ctx, "testmap", filter)
		if err != nil {
			t.Fatal(err)
		}

		return p
	}
	p := check("topographic")

	info := p.Metadata()
	if len(info.LayerInfo) != 1 || info.LayerInfo["topographic"].Name != "Terrain" || info.Zoom != 1 {
		t.Fatal("wrong credit or zoom for the selected raster")
	}

	delete(info.LayerInfo, "topographic")

	if len(p.Metadata().LayerInfo) != 1 {
		t.Fatal("mutable layer information escaped from the plan")
	}

	if p.Digest() != hash || p.Metadata().Revision == "" {
		t.Fatal("unexpected preview metadata")
	}

	if n, size := p.DownloadSize(); n != 3 || size == 0 {
		t.Fatalf("unexpected selection: %d layers, %d bytes", n, size)
	}

	if _, err := os.Stat("cache"); !os.IsNotExist(err) {
		t.Fatal("preview created storage")
	}

	if _, err := p.Apply(ctx); err != nil {
		t.Fatal(err)
	}

	installed, err := mapstore.Installed("cache")
	if err != nil {
		t.Fatal(err)
	}

	partial := Builder{Local: "cache", Repo: mirrorRepo}
	localState, remoteState, err = partial.Check(ctx, w, *meta)

	if err != nil ||
		localState.State != "partial" ||
		remoteState.State != "current" ||
		localState.Digest != hash {
		t.Fatalf("check selected: %+v %+v %v", localState, remoteState, err)
	}

	if _, err := partial.Push(ctx, w.Name); err == nil {
		t.Fatal("published partial map")
	}

	old := installed["testmap"]
	if old.Path(mapstore.Satellite) != "" || len(events) == 0 ||
		events[0].State != "queued" || events[len(events)-1].State != "completed" {
		t.Fatal("unexpected selection or progress")
	}

	if !check("topographic").Current() {
		t.Fatal("unchanged manifest requires download")
	}

	idx := old.Path(mapstore.Topographic)
	if err := os.Rename(idx, idx+".missing"); err != nil {
		t.Fatal(err)
	}

	repair := check("topographic")
	if n, _ := repair.DownloadSize(); old.Ready() || n != 1 {
		t.Fatal("missing blob did not invalidate just its raster layer")
	}

	if repaired, err := repair.Apply(ctx); err != nil || !repaired.Ready() {
		t.Fatalf("restore incomplete installation: %v", err)
	}

	both := check("both")
	if n, _ := both.DownloadSize(); n != 1 {
		t.Fatal("expected only the satellite archive")
	}

	pinned, err := mapstore.New(mapstore.Options{Layout: "layout", CacheDir: "pinned"})
	if err != nil {
		t.Fatal(err)
	}

	before, err := pinned.Check(ctx, w.Name, mapstore.Topographic)
	if err != nil {
		t.Fatal(err)
	}

	write("zones.geojson", `{"type":"FeatureCollection","features":[],"rev":2}`)

	localState, remoteState, err = pub.Check(ctx, w, *meta)
	if err != nil ||
		!slices.Equal(localState.Changes, []string{"zones.geojson"}) ||
		!slices.Equal(remoteState.Changes, localState.Changes) {
		t.Fatalf("check changed source: %+v %+v %v", localState, remoteState, err)
	}

	if push() == hash {
		t.Fatal("updated GeoJSON did not change digest")
	}

	localUpdate, err := pinned.Check(ctx, w.Name, mapstore.Topographic)
	if err != nil || localUpdate.Digest() == before.Digest() {
		t.Fatalf("local client missed the replaced OCI index: %v", err)
	}

	previous, err := before.Apply(ctx)
	if err != nil || previous.Digest != hash {
		t.Fatalf("checked plan followed the new tag: %v", err)
	}

	update := check("topographic")
	if n, size := update.DownloadSize(); n != 1 || size == 0 {
		t.Fatal("wrong delta")
	}

	remote, err := pub.lookup(ctx, w.Name)
	if err != nil {
		t.Fatal(err)
	}

	key := remote.layers[len(remote.layers)-1].Digest.String()

	fixture.mu.Lock()

	good := fixture.data[key]
	fixture.data[key] = bytes.Clone(good)
	fixture.data[key][0] ^= 1
	fixture.mu.Unlock()

	if _, err := update.Apply(ctx); err == nil {
		t.Fatal("accepted content with wrong digest")
	}

	installed, err = mapstore.Installed("cache")
	if err != nil || installed["testmap"].Digest != hash || !old.Ready() {
		t.Fatal("failed download replaced active map")
	}

	fixture.mu.Lock()

	fixture.data[key] = good
	fixture.mu.Unlock()

	if _, err := update.Apply(ctx); err != nil {
		t.Fatal(err)
	}

	second, err := mapstore.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	count := len(events)
	cached, err := second.Pull(ctx, "testmap", "")

	if err != nil || cached.Path(mapstore.Satellite) != "" || len(events) != count {
		t.Fatalf("reuse shared cache: %v", err)
	}

	tile, err := cached.OpenTile(mapstore.Topographic, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	data, err := io.ReadAll(tile)
	if err := tile.Close(); err != nil {
		t.Fatal(err)
	}

	if err != nil || len(data) < 12 || string(data[8:12]) != "WEBP" {
		t.Fatalf("unexpected tile: %s %v", data, err)
	}

	zones, err := cached.OpenGeoJSON("zones.geojson")
	if err != nil {
		t.Fatal(err)
	}

	if err := zones.Close(); err != nil {
		t.Fatal(err)
	}

	fixture.mu.Lock()
	defer fixture.mu.Unlock()

	if fixture.gets["sha256:"+old.Layers["topographic"]] != 2 {
		t.Fatal("expected one initial raster download and one repair")
	}

	if fixture.gets[remote.layers[1].Digest.String()] != 0 {
		t.Fatal("unselected satellite layer downloaded")
	}
}

// TestManifestAnnotations covers optional fields and IDs beyond JavaScript integer precision.
func TestManifestAnnotations(t *testing.T) {
	meta := &description{}
	meta.Name = "testmap"
	a := manifestAnnotations(meta)

	if a[v1.AnnotationDescription] != "DayZ map testmap" ||
		a[v1.AnnotationURL] != "" ||
		a[registry.SteamID] != "" ||
		a[registry.SideMeters] != "" ||
		a[registry.AreaKM2] != "" {
		t.Fatalf("unexpected metadata: %v", a)
	}

	meta.ID = 9007199254740993
	meta.Size = 16384
	a = manifestAnnotations(meta)

	if a[registry.SteamID] != "9007199254740993" ||
		a[v1.AnnotationURL] != "https://steamcommunity.com/sharedfiles/filedetails/?id=9007199254740993" ||
		a[registry.SideMeters] != "16384" ||
		a[registry.AreaKM2] != "268.435456" {
		t.Fatalf("unexpected Workshop metadata: %v", a)
	}
}

// TestInvalidArchives rejects links, traversal, duplicates and invalid XYZ coordinates.
func TestInvalidArchives(t *testing.T) {
	for _, name := range []string{"../outside", "1/2/0.webp", "0/0/0.webp", "link"} {
		var buf bytes.Buffer

		var plain bytes.Buffer

		tw := tar.NewWriter(&plain)

		for _, entry := range []string{"0/0/0.webp", name} {
			header := tar.Header{Name: entry, Size: 1, Typeflag: tar.TypeReg}
			if entry == "link" {
				header = tar.Header{Name: "1/0/1.webp", Typeflag: tar.TypeSymlink, Linkname: "../outside"}
			}

			if err := tw.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}

			if header.Size != 0 {
				if _, err := tw.Write([]byte("x")); err != nil {
					t.Fatal(err)
				}
			}
		}

		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}

		if err := registry.Compress(
			&buf,
			func(w io.Writer) error { _, err := io.Copy(w, &plain); return err },
		); err != nil {
			t.Fatal(err)
		}

		if _, err := registry.UnpackTiles(io.Discard, &buf); err == nil {
			t.Errorf("accepted entry %q", name)
		}
	}
}
