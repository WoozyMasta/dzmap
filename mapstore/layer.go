// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
	"sync"

	"github.com/woozymasta/dzmap/internal/registry"
)

// rasters bounds memory across all maps.
// A single cold miss is decoded at a time to avoid expanding
// the same archive for every concurrent viewport request.
var rasters struct {
	sync.Mutex
	entries []*decodedRaster // Most recently used first.
}

// decodedRaster holds only the WebP payload and its XYZ offsets.
type decodedRaster struct {
	file  os.FileInfo              // Detect a replaced or repaired blob.
	index map[string]registry.Span // Byte ranges in data.
	path  string                   // Absolute content-addressed path.
	data  []byte                   // Reused only after eviction.
}

// memoryReader provides a seekable view for HTTP range requests.
type memoryReader struct {
	*bytes.Reader
}

// raster opens the original tar.zst on demand without writing a decoded copy to disk.
// The caller holds the cache lock until the requested tile has been copied.
func raster(path string) (*decodedRaster, error) {
	const budget = 128 << 20

	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	for i, r := range rasters.entries {
		if r.path == path && r.file.Size() == info.Size() && r.file.ModTime().Equal(info.ModTime()) {
			copy(rasters.entries[1:i+1], rasters.entries[:i])

			rasters.entries[0] = r

			return r, nil
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	// Reserve room for the decoded layer before reading. Reuse an evicted
	// backing array when possible instead of allocating tens of MiB per switch.
	const block = 8 << 20

	reserve := int(min((info.Size()/block+1)*block, budget))
	used := 0

	for _, entry := range rasters.entries {
		used += cap(entry.data)
	}

	var reuse []byte

	for used+reserve > budget {
		i := len(rasters.entries) - 1
		old := rasters.entries[i]
		rasters.entries[i] = nil
		rasters.entries = rasters.entries[:i]
		used -= cap(old.data)

		if cap(old.data) >= reserve && cap(old.data)+used <= budget {
			reuse = old.data[:0]
		}
	}

	buf := bytes.NewBuffer(reuse)
	buf.Grow(reserve)

	index, err := registry.UnpackTiles(buf, f)
	if err != nil {
		return nil, err
	}

	r := &decodedRaster{file: info, index: index, data: buf.Bytes(), path: path}
	if cap(r.data)+used <= budget {
		rasters.entries = append([]*decodedRaster{r}, rasters.entries...)
	}

	return r, nil
}

// Close releases the reference to the response data.
func (r *memoryReader) Close() error {
	r.Reader = nil

	return nil
}

// OpenTile opens one WebP by XYZ coordinate in an installed OCI layer.
func (s *Map) OpenTile(layer string, z, x, y int) (io.ReadSeekCloser, error) {
	if layer != Topographic && layer != Satellite ||
		z < 0 || z > 30 || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return nil, os.ErrInvalid
	}

	path := s.Path(layer)
	if path == "" {
		return nil, ErrTileNotFound
	}

	rasters.Lock()
	defer rasters.Unlock()

	data, err := raster(path)
	if err != nil {
		return nil, err
	}

	key := strconv.Itoa(z) + "/" + strconv.Itoa(x) + "/" + strconv.Itoa(y) + ".webp"
	span, ok := data.index[key]

	if !ok {
		return nil, ErrTileNotFound
	}

	tile := bytes.Clone(data.data[span.Offset : span.Offset+span.Size])

	return &memoryReader{bytes.NewReader(tile)}, nil
}

// OpenGeoJSON reads a bounded, validated dataset from the compressed OCI blob.
func (s *Map) OpenGeoJSON(name string) (io.ReadSeekCloser, error) {
	if !ValidGeoJSON(name) {
		return nil, os.ErrInvalid
	}

	path := s.Path(name)
	if path == "" {
		return nil, os.ErrNotExist
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	data, err := registry.ReadGeoJSON(file)
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}

	return &memoryReader{bytes.NewReader(data)}, nil
}
