// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// sourceTransport keeps requests inside the test clock.
type sourceTransport func(*http.Request) *http.Response

// RoundTrip returns the scripted response without opening a socket.
func (f sourceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req), nil
}

// TestTileRateLimit verifies that a 429 retries only the affected tile.
func TestTileRateLimit(t *testing.T) {
	raw := losslessWebP(t, tileFixture(16))

	synctest.Test(t, func(t *testing.T) {
		var calls, limited atomic.Int32

		start := time.Now()
		client := &http.Client{Transport: sourceTransport(func(req *http.Request) *http.Response {
			calls.Add(1)

			if req.URL.Path == "/1/0/1" && limited.Add(1) == 1 {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Retry-After": {"30"}},
					Body:       http.NoBody,
				}
			}

			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw))}
		})}
		r := Raster{Client: client, Workers: 4, Source: "https://example.org/{z}/{x}/{y}", Zoom: 1}

		var out bytes.Buffer

		if err := r.Write(t.Context(), &out); err != nil {
			t.Fatal(err)
		}

		if calls.Load() != 6 || limited.Load() != 2 || len(readTiles(t, &out)) != 5 {
			t.Fatalf("unexpected requests: total=%d limited=%d", calls.Load(), limited.Load())
		}

		if elapsed := time.Since(start); elapsed < 30*time.Second || elapsed > 32*time.Second {
			t.Fatalf("unexpected retry delay: %s", elapsed)
		}
	})
}

// TestTileRepair keeps descendants of a failed tile but prunes ordinary 404s.
func TestTileRepair(t *testing.T) {
	raw := losslessWebP(t, tileFixture(16))

	synctest.Test(t, func(t *testing.T) {
		var attempts atomic.Int32

		client := &http.Client{Transport: sourceTransport(func(req *http.Request) *http.Response {
			switch req.URL.Path {
			case "/1/0/0":
				attempts.Add(1)

				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody}

			case "/1/1/1":
				return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}
			}

			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw))}
		})}
		r := Raster{
			Client:  client,
			Source:  "https://example.org/{z}/{x}/{y}",
			Zoom:    2,
			Workers: 4,
		}

		var out bytes.Buffer

		if err := r.Write(t.Context(), &out); err != nil {
			t.Fatal(err)
		}

		tiles := readTiles(t, &out)
		if attempts.Load() != 3 || len(r.Repaired) != 1 || r.Repaired[0] != "1/0/0:children" {
			t.Fatalf("unexpected repair: attempts=%d repaired=%v", attempts.Load(), r.Repaired)
		}

		if len(tiles) != 16 || tiles["2/0/0.webp"] == nil || tiles["1/1/1.webp"] != nil {
			t.Fatalf("unexpected tile traversal: %d entries", len(tiles))
		}

		img := checkWebPTile(t, tiles["1/0/0.webp"], image.Rect(0, 0, 16, 16))

		for _, x := range []int{6, 14} {
			for _, y := range []int{6, 14} {
				if _, _, _, alpha := img.At(x, y).RGBA(); alpha == 0 {
					t.Fatalf("child missing at %d,%d", x, y)
				}
			}
		}
	})
}

// TestParentRepair checks XYZ cropping and TMS addressing at the last zoom
// and when the next level has an incomplete set of children.
func TestParentRepair(t *testing.T) {
	raw := losslessWebP(t, tileFixture(16))

	synctest.Test(t, func(t *testing.T) {
		client := &http.Client{Transport: sourceTransport(func(req *http.Request) *http.Response {
			switch req.URL.Path {
			case "/1/1/0":
				return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}

			case "/0/0/0":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw))}
			}

			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}
		})}
		r := Raster{Client: client, Source: "https://example.org/{z}/{x}/{tms_y}", Workers: 1}

		for _, zoom := range []int{1, 2} {
			r.Zoom = zoom

			var out bytes.Buffer

			if err := r.Write(t.Context(), &out); err != nil {
				t.Fatal(err)
			}

			if len(r.Repaired) != 1 || r.Repaired[0] != "1/1/1:parent" {
				t.Fatalf("unexpected repairs: %v", r.Repaired)
			}

			img := checkWebPTile(
				t,
				readTiles(t, &out)["1/1/1.webp"],
				image.Rect(0, 0, 16, 16),
			)
			if red, _, _, alpha := img.At(1, 1).RGBA(); red < 60000 || alpha == 0 {
				t.Fatal("expected the red bottom-right quadrant")
			}
		}

		r.NoRepair = true
		if err := r.Write(t.Context(), io.Discard); !errors.Is(err, errRetriesExhausted) {
			t.Fatalf("strict build: %v", err)
		}
	})
}

// TestTilePermanentFailure never substitutes an authorization or decoding error.
func TestTilePermanentFailure(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusOK} {
		client := &http.Client{Transport: sourceTransport(func(_ *http.Request) *http.Response {
			return &http.Response{StatusCode: status, Body: http.NoBody}
		})}
		r := Raster{Client: client, Source: "https://example.org/{z}/{x}/{y}", Workers: 1}

		if err := r.Write(t.Context(), io.Discard); err == nil || len(r.Repaired) != 0 {
			t.Fatalf("accepted permanent failure for status %d", status)
		}
	}
}

// TestSourceCooldown checks that a second worker waits and cancellation interrupts it.
func TestSourceCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cooldown sourceCooldown

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		cooldown.pause(time.Minute)

		done := make(chan error, 1)

		go func() { done <- cooldown.wait(ctx, 0) }()

		synctest.Wait()
		cancel()

		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("worker bypassed cooldown: %v", err)
		}
	})
}

// TestPersistentRateLimit bounds the number of attempts and respects HTTP dates.
func TestPersistentRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		client := &http.Client{Transport: sourceTransport(func(_ *http.Request) *http.Response {
			calls++

			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {start.Add(time.Minute).UTC().Format(http.TimeFormat)}},
				Body:       http.NoBody,
			}
		})}

		body, err := OpenSource(t.Context(), client, "https://example.org/tile")
		if err == nil {
			_ = body.Close()

			t.Fatal("accepted rate-limited tile")
		}

		if !errors.Is(err, errRetriesExhausted) || calls != 3 ||
			time.Since(start) < 61*time.Second || time.Since(start) > 64*time.Second {
			t.Fatalf("unexpected retry schedule: %d requests in %s", calls, time.Since(start))
		}
	})
}
