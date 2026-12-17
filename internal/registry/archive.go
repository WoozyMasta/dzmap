// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"github.com/woozymasta/dzmap/internal/geo"

	"github.com/klauspost/compress/zstd"
)

const (
	// MaxTile is the largest WebP entry in a tile layer.
	MaxTile = 8 << 20
	// MaxTiles bounds the working set of the XYZ index.
	MaxTiles = 100000
)

// xyzPath limits archive entries to canonical XYZ tile names.
var xyzPath = regexp.MustCompile(`^(0|[1-9][0-9]?)/(0|[1-9][0-9]{0,9})/(0|[1-9][0-9]{0,9})\.webp$`)

// Span addresses a WebP in the contiguous payload of an installed layer.
type Span struct {
	Offset int64 `json:"offset"` // Starting byte within the decoded WebP stream.
	Size   int64 `json:"size"`   // Compressed WebP length.
}

// Compress writes one Zstandard frame without a second copy of the input.
func Compress(dst io.Writer, write func(io.Writer) error) error {
	enc, err := zstd.NewWriter(
		dst, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1),
	)
	if err != nil {
		return err
	}

	return errors.Join(write(enc), enc.Close())
}

// UnpackTiles streams the WebP payload to dst and returns its XYZ index.
func UnpackTiles(dst io.Writer, src io.Reader) (map[string]Span, error) {
	dec, err := decoder(src)
	if err != nil {
		return nil, err
	}
	defer dec.Close()

	return extract(dec, dst)
}

// ReadGeoJSON bounds decompressed size independently of the transport descriptor.
func ReadGeoJSON(src io.Reader) ([]byte, error) {
	dec, err := decoder(src)
	if err != nil {
		return nil, err
	}
	defer dec.Close()

	data, err := io.ReadAll(io.LimitReader(dec, MaxGeoJSON+1))
	if err != nil {
		return nil, err
	}

	if err := ValidateGeoJSON(data); err != nil {
		return nil, err
	}

	return data, nil
}

// ValidateGeoJSON rejects invalid features before publication or cache installation.
func ValidateGeoJSON(data []byte) error {
	if len(data) > MaxGeoJSON {
		return errors.New("GeoJSON exceeds size limit")
	}

	return geo.Check(data)
}

// decoder rejects oversized frame windows before reading the payload.
func decoder(src io.Reader) (*zstd.Decoder, error) {
	return zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20))
}

// extract never treats a remote entry name as a filesystem path.
func extract(src io.Reader, dst io.Writer) (map[string]Span, error) {
	limit := &io.LimitedReader{R: src, N: MaxArchive + MaxTiles*1024 + 2048}
	tr := tar.NewReader(limit)
	index := make(map[string]Span)

	var offset int64

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, err
		}

		if len(index) >= MaxTiles ||
			h.Typeflag != tar.TypeReg ||
			h.Size <= 0 ||
			h.Size > MaxTile ||
			offset+h.Size > MaxArchive ||
			!validTile(h.Name) ||
			index[h.Name].Size != 0 {
			return nil, fmt.Errorf("invalid tile entry %q", h.Name)
		}

		if _, err := io.CopyN(dst, tr, h.Size); err != nil {
			return nil, err
		}

		index[h.Name] = Span{Offset: offset, Size: h.Size}
		offset += h.Size
	}

	if index["0/0/0.webp"].Size == 0 {
		return nil, errors.New("missing root tile")
	}

	if n, err := io.Copy(io.Discard, limit); err != nil || n != 0 || limit.N == 0 {
		return nil, errors.New("invalid end of tile archive")
	}

	return index, nil
}

// validTile checks both coordinates against the zoom grid.
func validTile(name string) bool {
	match := xyzPath.FindStringSubmatch(name)
	if match == nil {
		return false
	}

	z, _ := strconv.Atoi(match[1])
	x, _ := strconv.ParseUint(match[2], 10, 64)
	y, _ := strconv.ParseUint(match[3], 10, 64)

	return z <= 30 && x < 1<<z && y < 1<<z
}
