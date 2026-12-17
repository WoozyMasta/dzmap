// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// ProgressEvent reports a transfer lifecycle event for a single map layer.
type ProgressEvent struct {
	Map   string // Canonical map name.
	Layer string // File title from the layer descriptor.
	State string // queued, started, progress, completed, skipped or failed.
	Bytes int64  // Cumulative byte count for this blob.
	Total int64  // Expected compressed size.
}

// transferReader follows Inverz's coarse reporting model. One callback per MiB
// keeps terminal rendering and log output off the hot path for small reads.
type transferReader struct {
	reader  io.Reader           // Source passed through to the transport or decoder.
	report  func(ProgressEvent) // Observer selected by the caller.
	event   ProgressEvent       // Current cumulative count.
	pending int64               // Bytes since the last update.
	mu      sync.Mutex          // HTTP can finish a request while still reading its body.
}

// Read forwards data without keeping another copy of the transfer.
func (r *transferReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.report == nil {
		return n, err
	}

	r.event.Bytes += int64(n)
	r.pending += int64(n)

	if r.pending >= 1<<20 || r.pending > 0 && errors.Is(err, io.EOF) {
		r.event.State = "progress"
		r.report(r.event)

		r.pending = 0
	}

	return n, err
}

// TransferLayers queues each digest once, runs up to four transfers per map
// and serializes callbacks. Calling track starts byte accounting after preflight.
func TransferLayers(
	ctx context.Context,
	name string,
	layers []v1.Descriptor,
	report func(ProgressEvent),
	run func(context.Context, *v1.Descriptor, func(io.Reader) io.Reader) error,
) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var mu sync.Mutex

	emit := func(e ProgressEvent) {
		if report != nil {
			mu.Lock()
			defer mu.Unlock()

			report(e)
		}
	}

	jobs := make(chan *v1.Descriptor, len(layers))
	seen := make(map[string]bool)

	for i := range layers {
		d := &layers[i]
		if seen[d.Digest.String()] {
			continue
		}

		seen[d.Digest.String()] = true
		emit(ProgressEvent{
			Map:   name,
			Layer: d.Annotations[v1.AnnotationTitle],
			State: "queued",
			Total: d.Size,
		})

		jobs <- d
	}

	close(jobs)

	var wg sync.WaitGroup

	for range min(4, len(seen)) {
		wg.Go(func() {
			for d := range jobs {
				r := transferReader{
					report: emit,
					event: ProgressEvent{
						Map:   name,
						Layer: d.Annotations[v1.AnnotationTitle],
						Total: d.Size,
					},
				}

				err := ctx.Err()
				if err == nil {
					err = run(ctx, d, r.track)
				}

				r.mu.Lock()

				switch {
				case err != nil:
					cancel(fmt.Errorf("%s: %w", r.event.Layer, err))

					r.event.State = "failed"

				case r.reader == nil:
					r.event.State = "skipped"

				default:
					r.event.State = "completed"
				}

				emit(r.event)

				r.report = nil
				r.mu.Unlock()
			}
		})
	}

	wg.Wait()

	return context.Cause(ctx)
}

// track distinguishes a transfer from a cache hit.
func (r *transferReader) track(src io.Reader) io.Reader {
	r.reader = src
	r.event.State = "started"
	r.report(r.event)

	return r
}

// Download fetches compressed blobs and verifies each before it enters the store.
func (l Store) Download(
	ctx context.Context,
	repo Repository,
	name string,
	layers []v1.Descriptor,
	report func(ProgressEvent),
) error {
	download := func(
		ctx context.Context,
		d *v1.Descriptor,
		track func(io.Reader) io.Reader,
	) error {
		body, err := repo.Fetch(ctx, *d)
		if err != nil {
			return err
		}

		defer func() { _ = body.Close() }()

		src := track(body)
		_, err = l.Put(d.MediaType, d, func(out io.Writer) error {
			_, err := io.Copy(out, io.LimitReader(src, d.Size+1))

			return err
		})

		return err
	}

	return TransferLayers(ctx, name, layers, report, download)
}
