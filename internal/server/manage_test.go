// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/woozymasta/dzmap/internal/assets"
	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/publisher"
	"github.com/woozymasta/dzmap/internal/version"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/woozymasta/png"
)

// TestManaged exercises discovery, installation and live routing with an empty cache.
func TestManaged(t *testing.T) {
	t.Chdir(t.TempDir())

	var data bytes.Buffer

	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("source.png", data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	b := publisher.Builder{Local: "maps", Workers: 1}

	for _, name := range []string{"island", "world"} {
		w := config.Map{Name: name, Layers: map[string]*config.Layer{
			mapstore.Topographic: {Source: "source.png", TileSize: 16},
		}}

		meta := mapstore.Metadata{Name: name, Aliases: []string{name + "-alias"}}
		if _, err := b.Build(t.Context(), &w, &meta); err != nil {
			t.Fatal(err)
		}
	}

	state := NewInstalled(nil)
	handler := state.Handler()
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-DZMap-Manage", "true")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		return rec
	}

	if call("GET", "/manage/").Code != 404 ||
		call("GET", "/manage/api/catalog").Code != 404 ||
		call("POST", "/manage/api/downloads/world").Code == 202 {
		t.Fatal("management endpoints available on read-only handler")
	}

	opts := mapstore.Options{Layout: "maps", CacheDir: "cache"}

	managed, err := state.Managed(t.Context(), opts, "", Management{})
	if err != nil {
		t.Fatal(err)
	}

	handler = managed

	if call("GET", "/api/maps").Header().Get("X-DZMap-Manage") != "true" ||
		!bytes.Contains(call("GET", "/").Body.Bytes(), []byte("manage-maps")) {
		t.Fatal("empty viewer did not expose management")
	}

	page := call("GET", "/manage/")
	if page.Code != 200 || !bytes.Contains(page.Body.Bytes(), []byte("remove-map")) {
		t.Fatal("management page missing")
	}

	for _, path := range []string{"/favicon.ico", "/static/style.css", "/static/catalog.js"} {
		if !bytes.Contains(page.Body.Bytes(), []byte(path+"?v="+url.QueryEscape(version.Version))) {
			t.Fatalf("management page is missing a versioned reference to %s", path)
		}
	}

	const tile = "/maps/island-alias/topographic/0/0/0.webp"

	if !bytes.Equal(call("GET", tile).Body.Bytes(), assets.EmptyTile) {
		t.Fatal("missing initial placeholder")
	}

	wait := func(status string) catalog {
		t.Helper()

		var result catalog

		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			var snapshot catalog

			if err := json.Unmarshal(
				call("GET", "/manage/api/catalog").Body.Bytes(), &snapshot,
			); err != nil {
				t.Fatal(err)
			}

			if !snapshot.Loading && len(snapshot.Maps) == 2 &&
				snapshot.Maps[0].Status == status && snapshot.Maps[1].Status == status {
				return snapshot
			}

			result = snapshot

			time.Sleep(10 * time.Millisecond)
		}

		t.Fatalf("catalog did not reach %q: %+v", status, result)

		return result
	}

	info := wait("available").Maps[0]
	if info.Size == 0 ||
		info.Revision == "" ||
		!slices.Equal(info.Layers, []string{"topographic"}) {
		t.Fatalf("incomplete map summary: %+v", info)
	}

	if _, err := os.Stat("cache"); !os.IsNotExist(err) {
		t.Fatal("reading catalog modified the cache")
	}

	if call("POST", "/manage/api/downloads/unknown").Code != 404 {
		t.Fatal("accepted a name outside the catalog")
	}

	unmarked := httptest.NewRecorder()
	handler.ServeHTTP(unmarked, httptest.NewRequest(http.MethodPost, "/manage/api/downloads/island", nil))

	if unmarked.Code != http.StatusForbidden {
		t.Fatal("installation accepted without management header")
	}

	for _, name := range []string{"island", "world"} {
		if w := call("POST", "/manage/api/downloads/"+name); w.Code != http.StatusAccepted {
			t.Fatalf("enqueue %s: %d", name, w.Code)
		}
	}

	result := wait("installed")
	if len(result.Installed) != 2 ||
		result.Installed[0].Size != info.Size ||
		result.Installed[1].Size != info.Size {
		t.Fatalf("expected %d bytes per installed map, got %+v", info.Size, result.Installed)
	}

	if result.Maps[0].Bytes != info.Size || result.Maps[1].Total != 0 {
		t.Fatal("transfers did not account for the shared blob")
	}

	if w := call("GET", tile); w.Code != 200 ||
		bytes.Equal(w.Body.Bytes(), assets.EmptyTile) {
		t.Fatal("installed tile not served")
	}

	var maps []MapInfo

	if err := json.Unmarshal(
		call("GET", "/api/maps").Body.Bytes(), &maps,
	); err != nil || len(maps) != 2 {
		t.Fatal("viewer catalog did not update")
	}

	remove := func(name, digest string) int {
		req := httptest.NewRequest(http.MethodDelete, "/manage/api/maps/"+name, nil)
		req.Header.Set("X-DZMap-Manage", "true")
		req.Header.Set("If-Match", strconv.Quote(digest))

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		return rec.Code
	}

	if remove("island", "stale") != http.StatusPreconditionFailed ||
		remove("island-alias", info.Digest) != http.StatusNotFound {
		t.Fatal("accepted a stale removal or an alias")
	}

	shared, err := mapstore.Open(opts.CacheDir, "world")
	if err != nil {
		t.Fatal(err)
	}

	if remove("island", info.Digest) != http.StatusNoContent ||
		call("GET", tile).Code != 404 {
		t.Fatal("removed map still served")
	}

	if err := shared.Verify(); err != nil {
		t.Fatalf("shared blob lost: %v", err)
	}

	if remove("world", shared.Digest) != http.StatusNoContent ||
		!bytes.Equal(call("GET", tile).Body.Bytes(), assets.EmptyTile) {
		t.Fatal("last removal did not restore placeholder")
	}

	if _, err := os.Stat(shared.Path(mapstore.Topographic)); !os.IsNotExist(err) {
		t.Fatal("shared blob retained after last removal")
	}
}

// TestAccess verifies that only management routes require the configured pair.
func TestAccess(t *testing.T) {
	for _, a := range []Management{{User: "reader"}, {Password: t.Name()}, {User: "a:b", Password: t.Name()}} {
		if a.Validate() == nil {
			t.Fatal("invalid credentials accepted")
		}
	}

	access := Management{User: "demo", Password: t.Name(), Offline: true}

	handler, err := NewInstalled(nil).Managed(t.Context(), mapstore.Options{}, "", access)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		method string
		path   string
		code   int
	}{
		{"GET", "/api/maps", 200},
		{"GET", "/maps/world/topographic/0/0/0.webp", 200},
		{"GET", "/manage/", 401},
		{"GET", "/manage/api/catalog", 401},
		{"POST", "/manage/api/downloads/world", 401},
		{"DELETE", "/manage/api/maps/world", 401},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(test.method, test.path, nil))

		if rec.Code != test.code {
			t.Errorf("%s %s: %d", test.method, test.path, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/manage/api/catalog", nil)
	req.SetBasicAuth(access.User, access.Password)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("Offline")) {
		t.Fatal("authenticated offline management failed")
	}
}

// TestQueueUpdates keeps active jobs first and skips maps without updates.
func TestQueueUpdates(t *testing.T) {
	active := &entry{Name: "a", Status: "downloading"}
	first := &entry{Name: "b", Status: "update"}
	last := &entry{Name: "e", Status: "update"}
	m := manager{
		queue: []*entry{active},
		catalog: catalog{
			Loading: true,
			Maps: []*entry{
				active,
				first,
				{Name: "c", Status: "installed"},
				{Name: "d", Status: "available"},
				last,
			},
		},
	}

	if m.enqueueUpdates(t.Context()) != http.StatusConflict || len(m.queue) != 1 {
		t.Fatal("queued updates from an incomplete catalog")
	}

	m.catalog.Loading = false

	for range 2 {
		if m.enqueueUpdates(t.Context()) != http.StatusAccepted {
			t.Fatal("queue updates failed")
		}
	}

	if len(m.queue) != 3 || m.queue[0] != active || m.queue[1] != first || m.queue[2] != last {
		t.Fatal("unexpected update queue")
	}
}

// TestQueue verifies duplicate requests and cumulative progress across layers.
func TestQueue(t *testing.T) {
	first := &entry{Name: "island", Status: "downloading"}
	second := &entry{Name: "world", Status: "available"}
	m := manager{
		catalog: catalog{Maps: []*entry{first, second}},
		queue:   []*entry{first},
	}

	for range 2 {
		if m.enqueue(context.Background(), "world") != http.StatusAccepted {
			t.Fatal("enqueue failed")
		}
	}

	if len(m.queue) != 2 || second.Position != 1 {
		t.Fatal("duplicate download queued")
	}

	m.progress(mapstore.ProgressEvent{Layer: "topo", State: "progress", Bytes: 2})
	m.progress(mapstore.ProgressEvent{Layer: "sat", State: "started"})
	m.progress(mapstore.ProgressEvent{Layer: "sat", State: "progress", Bytes: 3})
	m.progress(mapstore.ProgressEvent{Layer: "topo", State: "completed", Bytes: 5})
	m.progress(mapstore.ProgressEvent{Layer: "sat", State: "completed", Bytes: 3})

	if first.Bytes != 8 {
		t.Fatalf("received %d bytes", first.Bytes)
	}
}
