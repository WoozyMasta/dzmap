// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kolesa-team/go-webp/v2/encoder"
	"github.com/kolesa-team/go-webp/v2/webp"
	"github.com/woozymasta/png"
)

// TestRasterEncoding checks that every input, including WebP, uses Q75 M6.
func TestRasterEncoding(t *testing.T) {
	src := tileFixture(32)
	raw := losslessWebP(t, src)

	var pngData, jpegData bytes.Buffer

	if err := png.Encode(&pngData, src); err != nil {
		t.Fatal(err)
	}

	if err := jpeg.Encode(&jpegData, src, nil); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string // Incoming image format.
		data []byte // Deliberately served under a misleading extension.
	}{{"png", pngData.Bytes()}, {"jpeg", jpegData.Bytes()}, {"webp", raw}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(tc.data) }),
			)
			defer server.Close()

			r := Raster{Client: server.Client(), Workers: 1, Source: server.URL + "/{z}/{x}/{y}.png"}

			var out bytes.Buffer

			if err := r.Write(t.Context(), &out); err != nil {
				t.Fatal(err)
			}

			got := readTiles(t, &out)["0/0/0.webp"]

			decoded, _, err := image.Decode(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatal(err)
			}

			opts, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, 75)
			if err != nil {
				t.Fatal(err)
			}

			opts.Method = 6

			var want bytes.Buffer

			if err := webp.Encode(&want, decoded, opts); err != nil {
				t.Fatal(err)
			}

			if bytes.Equal(got, tc.data) || !bytes.Equal(got, want.Bytes()) {
				t.Fatal("unexpected encoding profile")
			}
		})
	}
}

// TestTileRetry recovers a transient upstream failure without discarding the layer.
func TestTileRetry(t *testing.T) {
	raw := losslessWebP(t, tileFixture(16))

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		_, _ = w.Write(raw)
	}))
	defer server.Close()

	r := Raster{Client: server.Client(), Workers: 1, Source: server.URL + "/{z}/{x}/{y}"}
	if err := r.Write(t.Context(), io.Discard); err != nil || calls.Load() != 2 {
		t.Fatalf("retry failed after %d requests: %v", calls.Load(), err)
	}
}

// TestRasterOrder exercises out-of-order workers, missing quadrants and truncated responses.
func TestRasterOrder(t *testing.T) {
	tile := losslessWebP(t, tileFixture(16))
	placeholder := losslessWebP(t, tileFixture(1))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/0/0":
			time.Sleep(3 * time.Millisecond)

		case "/1/0/1":
			http.NotFound(w, r)

			return

		case "/1/1/0":
			_, _ = w.Write(placeholder)

			return

		case "/bad/0/0/0":
			_, _ = w.Write(tile[:len(tile)/2])

			return

		case "/error/0/0/0":
			w.WriteHeader(http.StatusServiceUnavailable)

			return
		}

		_, _ = w.Write(tile)
	}))

	defer server.Close()

	run := func(workers int) []byte {
		r := Raster{Client: server.Client(), Workers: workers, Zoom: 2, Source: server.URL + "/{z}/{x}/{y}"}

		var out bytes.Buffer

		if err := r.Write(t.Context(), &out); err != nil {
			t.Fatal(err)
		}

		return out.Bytes()
	}
	a, b := run(1), run(4)

	if !bytes.Equal(a, b) {
		t.Fatal("worker scheduling changed layer content")
	}

	if got := len(readTiles(t, bytes.NewReader(b))); got != 11 {
		t.Fatalf("expected 11 tiles, got %d", got)
	}

	for _, prefix := range []string{"bad", "error"} {
		r := Raster{Client: server.Client(), Source: server.URL + "/" + prefix + "/{z}/{x}/{y}", Workers: 2}
		if err := r.Write(context.Background(), io.Discard); err == nil {
			t.Fatal("accepted incomplete layer")
		}
	}
}

// TestSingleImage checks a crop with a non-zero source origin.
func TestSingleImage(t *testing.T) {
	src := tileFixture(32)
	path := filepath.Join(t.TempDir(), "source.webp")

	if err := os.WriteFile(path, losslessWebP(t, src), 0o600); err != nil {
		t.Fatal(err)
	}

	r := Raster{Workers: 2, Source: path, TileSize: 32, Zoom: 1}

	var buf bytes.Buffer

	if err := r.Write(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}

	tiles := readTiles(t, &buf)
	if len(tiles) != 5 {
		t.Fatal("incomplete tile set")
	}

	img := checkWebPTile(t, tiles["1/1/1.webp"], src.Bounds())
	red, g, b, _ := img.At(2, 2).RGBA()

	if red < 0xc000 || g > 0x4000 || b > 0x4000 {
		t.Fatal("expected red quadrant")
	}
}

// readTiles decodes the uncompressed stream for assertions.
func readTiles(t *testing.T, src io.Reader) map[string][]byte {
	t.Helper()

	tiles := make(map[string][]byte)
	tr := tar.NewReader(src)

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return tiles
		}

		if err != nil {
			t.Fatal(err)
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}

		tiles[h.Name] = data
	}
}

// tileFixture marks the lower-right quadrant to distinguish cropped tiles from the source.
func tileFixture(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := size / 2; y < size; y++ {
		for x := size / 2; x < size; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}

	return img
}

// losslessWebP creates a source that would change under the builder's lossy encoding.
func losslessWebP(t *testing.T, img image.Image) []byte {
	t.Helper()

	options, err := encoder.NewLosslessEncoderOptions(encoder.PresetDefault, 1)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer

	if err := webp.Encode(&buf, img, options); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// checkWebPTile verifies the full bitstream and the output dimensions.
func checkWebPTile(t *testing.T, data []byte, bounds image.Rectangle) image.Image {
	t.Helper()

	img, err := webp.Decode(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	if img.Bounds() != bounds {
		t.Fatalf("tile bounds = %v, want %v", img.Bounds(), bounds)
	}

	return img
}
