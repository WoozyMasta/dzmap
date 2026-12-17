// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/woozymasta/dzmap/internal/assets"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
)

// manager shares one catalog and FIFO across all browser sessions.
type manager struct {
	active   atomic.Pointer[Context] // Current complete HTTP snapshot.
	client   *mapstore.Client        // Scoped to the configured registry or local layout.
	received map[string]int64        // Last reported byte count per active layer.
	scanned  time.Time               // Last completed discovery.
	queue    []*entry                // First entry owns the active download.
	filter   string                  // Raster selection from the server flags.
	catalog  catalog                 // Snapshot returned to all viewers.
	mu       sync.Mutex              // Protects catalog rows and the queue.
	readers  sync.RWMutex            // Exclude removal during tile and dataset responses.
}

// catalog is fetched only when a viewer opens the dialog.
type catalog struct {
	Installed []mapstore.Summary `json:"installed"` // Includes maps absent from the source.
	Source    string             `json:"source"`    // Repository name or a local label.
	Maps      []*entry           `json:"maps"`      // Rows in tag order.
	Loading   bool               `json:"loading"`   // Layer metadata is still being fetched.
	Failed    bool               `json:"failed"`    // Catalog discovery failed.
}

// entry tracks the compressed bytes still required by one installation.
type entry struct {
	Status string `json:"status"` // Visible catalog or transfer state.

	mapstore.Summary

	Position int   `json:"position,omitempty"` // One-based waiting position.
	Bytes    int64 `json:"bytes,omitempty"`    // Received across all layers.
	Total    int64 `json:"total,omitempty"`    // Planned transfer size.
}

// Managed enables downloads only from the server-configured repository or layout.
// Jobs belong to the server lifetime and survive browser disconnects.
func (s *Context) Managed(
	ctx context.Context,
	opts mapstore.Options,
	filter string,
	access Management,
) (http.Handler, error) {
	if err := access.Validate(); err != nil {
		return nil, err
	}

	m := &manager{filter: filter}
	m.active.Store(s)

	if opts.Layout == "" && access.Offline {
		m.catalog.Source = "Offline"
	} else {
		if opts.Layout != "" {
			m.catalog.Source = "Local OCI layout"
		} else {
			opts.Registry = cmp.Or(opts.Registry, mapstore.DefaultRegistry)
			m.catalog.Source = opts.Registry
		}

		opts.OnProgress = m.progress

		client, err := mapstore.New(opts)
		if err != nil {
			return nil, err
		}

		m.client = client
	}

	admin := http.NewServeMux()
	admin.Handle("GET /manage/{$}", assets.Management())
	admin.HandleFunc("GET /manage/api/catalog", func(w http.ResponseWriter, r *http.Request) {
		m.list(ctx, w, r.URL.Query().Has("refresh"))
	})
	admin.HandleFunc("POST /manage/api/downloads/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(m.enqueue(ctx, r.PathValue("name")))
	})
	admin.HandleFunc("POST /manage/api/updates", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(m.enqueueUpdates(ctx))
	})
	admin.HandleFunc("DELETE /manage/api/maps/{name}", m.remove)

	protected := http.NewCrossOriginProtection().Handler(access.protect(admin))
	viewer := routes(m.active.Load, true)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manage" {
			http.Redirect(w, r, "/manage/", http.StatusTemporaryRedirect)

			return
		}

		if strings.HasPrefix(r.URL.Path, "/manage/") {
			protected.ServeHTTP(w, r)

			return
		}

		if strings.HasPrefix(r.URL.Path, "/maps/") {
			m.readers.RLock()
			defer m.readers.RUnlock()
		}

		viewer.ServeHTTP(w, r)
	}), nil
}

// list returns partial results during discovery and progress during downloads.
func (m *manager) list(ctx context.Context, w http.ResponseWriter, refresh bool) {
	m.mu.Lock()

	if m.client != nil && !m.catalog.Loading && len(m.queue) == 0 &&
		(refresh || time.Since(m.scanned) >= 5*time.Minute) {
		m.catalog.Loading = true
		m.catalog.Failed = false
		m.catalog.Maps = nil

		go m.discover(ctx)
	}

	snapshot := m.catalog
	active := m.active.Load()

	for i := range active.Maps {
		world := active.ByName[active.Maps[i].Name]
		snapshot.Installed = append(snapshot.Installed, world.Summary())
	}

	data, err := json.Marshal(snapshot)
	m.mu.Unlock()

	if err != nil {
		http.Error(w, "Catalog unavailable", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	_, _ = w.Write(data)
}

// discover limits concurrent manifest requests without blocking the download queue.
func (m *manager) discover(ctx context.Context) {
	defer func() {
		m.mu.Lock()

		m.catalog.Loading = false
		m.scanned = time.Now()
		m.mu.Unlock()
	}()

	timeout, cancel := context.WithTimeout(ctx, 30*time.Second)
	names, err := m.client.List(timeout)

	cancel()

	if err != nil {
		log.Error().Err(err).Msg("Failed to list map catalog")
		m.mu.Lock()

		m.catalog.Failed = true
		m.mu.Unlock()

		return
	}

	log.Debug().
		Int("maps", len(names)).
		Msg("Inspecting management catalog")

	rows := make([]*entry, len(names))
	for i, name := range names {
		rows[i] = &entry{Name: name, Status: "loading"}
	}

	m.mu.Lock()

	m.catalog.Maps = rows
	m.mu.Unlock()

	var wg sync.WaitGroup

	const workers = 4

	for worker := range min(workers, len(rows)) {
		wg.Go(func() {
			for i := worker; i < len(rows) && ctx.Err() == nil; i += workers {
				m.describe(ctx, rows[i], names[i])
			}
		})
	}

	wg.Wait()
}

// describe isolates broken tags and never fetches a tile blob.
func (m *manager) describe(ctx context.Context, row *entry, name string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	info, err := m.client.Inspect(ctx, name)
	if err != nil {
		log.Warn().Err(err).Str("map", name).Msg("Failed to inspect map")
		m.mu.Lock()

		row.Status = "unavailable"
		m.mu.Unlock()

		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	row.Summary = info
	row.Status = "available"

	if old := m.active.Load().ByName[name]; old != nil && old.Name == name {
		row.Status = "installed"
		if old.Digest != info.Digest {
			row.Status = "update"
		}
	}
}

// enqueue accepts only tags from this catalog and coalesces duplicate requests.
func (m *manager) enqueue(ctx context.Context, name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	i, ok := slices.BinarySearchFunc(m.catalog.Maps, name, func(row *entry, key string) int {
		return cmp.Compare(row.Name, key)
	})
	if !ok {
		return http.StatusNotFound
	}

	row := m.catalog.Maps[i]
	switch row.Status {
	case "queued", "downloading":
		return http.StatusAccepted

	case "available", "update", "failed":
	default:
		return http.StatusConflict
	}

	m.enqueueLocked(ctx, row)

	return http.StatusAccepted
}

// enqueueUpdates takes a single snapshot of all pending updates in catalog order.
func (m *manager) enqueueUpdates(ctx context.Context) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.catalog.Loading {
		return http.StatusConflict
	}

	for _, row := range m.catalog.Maps {
		if row.Status == "update" {
			m.enqueueLocked(ctx, row)
		}
	}

	return http.StatusAccepted
}

// enqueueLocked starts the worker only when adding the first job.
func (m *manager) enqueueLocked(ctx context.Context, row *entry) {
	row.Status = "queued"
	row.Position = len(m.queue)
	row.Bytes, row.Total = 0, 0
	m.queue = append(m.queue, row)

	log.Debug().
		Str("map", row.Name).
		Int("queue_length", len(m.queue)).
		Msg("Queued map installation")

	if len(m.queue) == 1 {
		go m.run(ctx)
	}
}

// run starts the next plan only after the preceding map has become visible.
func (m *manager) run(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for len(m.queue) > 0 && ctx.Err() == nil {
		row := m.queue[0]
		row.Status = "downloading"
		m.mu.Unlock()

		world, err := m.install(ctx, row)
		if err != nil {
			log.Error().Err(err).Str("map", row.Name).Msg("Map installation failed")
		} else {
			m.publish(world.Name, world)

			log.Debug().
				Str("map", world.Name).
				Str("digest", world.Digest).
				Msg("Map available in viewer")
		}

		m.mu.Lock()

		row.Status = "failed"
		if err == nil {
			row.Status = "installed"
			row.Revision = world.Revision
			row.Digest = world.Digest
		}

		m.queue = m.queue[1:]
		for i, next := range m.queue {
			next.Position = i
		}
	}
}

// install rechecks the local blob cache after earlier jobs may have populated it.
func (m *manager) install(ctx context.Context, row *entry) (*mapstore.Map, error) {
	plan, err := m.client.Check(ctx, row.Name, m.filter)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()

	_, row.Total = plan.DownloadSize()
	m.mu.Unlock()

	return plan.Apply(ctx)
}

// progress adds only new bytes from each concurrent layer.
func (m *manager) progress(event mapstore.ProgressEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.received == nil {
		m.received = make(map[string]int64)
	}

	m.queue[0].Bytes += event.Bytes - m.received[event.Layer]
	m.received[event.Layer] = event.Bytes

	if event.State == "completed" || event.State == "failed" {
		delete(m.received, event.Layer)
	}
}

// publish swaps the catalog and its alias lookup together. Existing readers finish on their snapshot.
func (m *manager) publish(target string, world *mapstore.Map) {
	old := m.active.Load()
	worlds := make([]*mapstore.Map, 0, len(old.Maps)+1)

	for i := range old.Maps {
		name := old.Maps[i].Name
		if name != target {
			worlds = append(worlds, old.ByName[name])
		}
	}

	if world != nil {
		worlds = append(worlds, world)
	}

	m.active.Store(NewInstalled(worlds))
}

// remove requires confirmation of the displayed digest. The queue stays idle
// until both the cache and the viewer have switched to the new snapshot.
func (m *manager) remove(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.queue) > 0 {
		http.Error(w, "Wait for downloads to finish", http.StatusConflict)

		return
	}

	name := r.PathValue("name")
	world := m.active.Load().ByName[name]

	if world == nil || name != world.Name {
		http.NotFound(w, r)

		return
	}

	if r.Header.Get("If-Match") != strconv.Quote(world.Digest) {
		http.Error(w, "Refresh the map list before removing this map", http.StatusPreconditionFailed)

		return
	}

	if !m.readers.TryLock() {
		http.Error(w, "Maps are in use. Try again shortly.", http.StatusConflict)

		return
	}

	defer m.readers.Unlock()

	ctx, cancel := context.WithTimeout(log.Logger.WithContext(r.Context()), 3*time.Second)
	defer cancel()

	removed, err := world.Remove(ctx)
	if !removed {
		log.Warn().Err(err).Str("map", name).Msg("Map removal failed")
		http.Error(w, "Cannot remove map. Check the server logs.", http.StatusConflict)

		return
	}

	m.publish(name, nil)

	log.Debug().
		Str("map", name).
		Msg("Removed map from viewer")

	for _, row := range m.catalog.Maps {
		if row.Name == name && row.Status != "unavailable" && row.Status != "loading" {
			row.Status = "available"
			row.Bytes, row.Total = 0, 0
		}
	}

	if err != nil {
		log.Warn().Err(err).Str("map", name).Msg("Map removed with incomplete blob cleanup")

		_, _ = w.Write([]byte("Map removed. Some unused files could not be deleted."))

		return
	}

	w.WriteHeader(http.StatusNoContent)
}
