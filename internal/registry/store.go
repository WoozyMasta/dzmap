// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// Upstream identifies the original manifest of a partial local selection.
const Upstream = "io.dzmap.upstream"

// Store is a writable OCI layout. Writers stage blobs before replacing the index.
type Store string

// Lock serializes index changes and protects in-flight blobs from removal.
// Keep lock files in place so competing processes always lock the same inode.
func (l Store) Lock(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(string(l), 0o750); err != nil {
		return nil, err
	}

	lock := flock.New(filepath.Join(string(l), ".index.lock"))
	if _, err := lock.TryLockContext(ctx, 50*time.Millisecond); err != nil {
		_ = lock.Close()

		return nil, err
	}

	return func() { _ = lock.Close() }, nil
}

// Snapshot initializes only layouts without an index. A malformed index is never replaced.
func (l Store) Snapshot() (*Layout, error) {
	layout, err := OpenLayout(string(l))
	if errors.Is(err, os.ErrNotExist) {
		return &Layout{Index: v1.Index{SchemaVersion: 2}}, nil
	}

	return layout, err
}

// BlobPath is used only with validated SHA-256 descriptors.
func (l Store) BlobPath(d *v1.Descriptor) string {
	return filepath.Join(string(l), v1.ImageBlobsDir, "sha256", d.Digest.Encoded())
}

// Has avoids rereading an entire layer to check for presence.
func (l Store) Has(d *v1.Descriptor) bool {
	info, err := os.Stat(l.BlobPath(d))

	return err == nil && info.Mode().IsRegular() && info.Size() == d.Size
}

// Put hashes bytes as they are produced.
// Staging within the blob directory avoids copying
// an entire layer just to give it its final digest.
func (l Store) Put(media string, expected *v1.Descriptor, write func(io.Writer) error) (v1.Descriptor, error) {
	var desc v1.Descriptor

	dir := filepath.Join(string(l), v1.ImageBlobsDir, "sha256")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return desc, err
	}

	f, err := os.CreateTemp(dir, ".ingest-*")
	if err != nil {
		return desc, err
	}

	defer func() { _ = os.Remove(f.Name()) }()

	h := digest.SHA256.Digester()
	writeErr := write(io.MultiWriter(f, h.Hash()))
	size, seekErr := f.Seek(0, io.SeekCurrent)

	if err := errors.Join(writeErr, seekErr, f.Close()); err != nil {
		return desc, err
	}

	desc = v1.Descriptor{MediaType: media, Size: size, Digest: h.Digest()}
	if expected != nil && (expected.Size != size || expected.Digest != desc.Digest) {
		return desc, errors.New("OCI blob verification failed")
	}

	if size <= 0 || size > MaxArchive {
		return desc, fmt.Errorf("invalid blob size %d", size)
	}

	if expected != nil && (media == GeoType || media == TileType) {
		if err := validateLayer(f.Name(), media); err != nil {
			return desc, err
		}
	}

	path := l.BlobPath(&desc)
	// Publish without replacing a blob that another builder may already be reading.
	// Fall back to rename for damaged blobs and filesystems without hard links.
	if err := os.Link(f.Name(), path); err == nil {
		return desc, nil
	}

	if l.Verified(&desc) {
		return desc, nil
	}

	err = replaceFile(f.Name(), path)
	if runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission) {
		if l.Verified(&desc) {
			return desc, nil
		}

		err = repairBlob(f.Name(), path)
	}

	return desc, err
}

// Save writes a verified manifest or configuration without rewriting existing content.
func (l Store) Save(d *v1.Descriptor, data []byte) error {
	if l.Verified(d) {
		return nil
	}

	_, err := l.Put(d.MediaType, d, func(w io.Writer) error {
		_, err := w.Write(data)

		return err
	})

	return err
}

// Tag atomically switches a local name after all blobs have been committed under Lock.
func (l Store) Tag(name string, desc v1.Descriptor) (bool, error) {
	layout, err := l.Snapshot()
	if err != nil {
		return false, err
	}

	header := filepath.Join(string(l), v1.ImageLayoutFile)
	if _, err := os.Stat(header); errors.Is(err, os.ErrNotExist) {
		if err := WriteJSON(header, v1.ImageLayout{Version: v1.ImageLayoutVersion}); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}

	if desc.Annotations == nil {
		desc.Annotations = make(map[string]string)
	}

	desc.Annotations[v1.AnnotationRefName] = name
	i := layout.Find(name)

	if i >= 0 {
		old := layout.Index.Manifests[i]
		desc.Annotations[v1.AnnotationCreated] = old.Annotations[v1.AnnotationCreated]

		if old.Digest == desc.Digest && maps.Equal(old.Annotations, desc.Annotations) {
			return false, nil
		}
	}

	desc.Annotations[v1.AnnotationCreated] = time.Now().UTC().Format(time.RFC3339)
	if i < 0 {
		layout.Index.Manifests = append(layout.Index.Manifests, desc)
	} else {
		layout.Index.Manifests[i] = desc
	}

	if err := WriteJSON(filepath.Join(string(l), v1.ImageIndexFile), &layout.Index); err != nil {
		return false, err
	}

	return true, nil
}

// WriteJSON leaves the previous index intact if the replacement cannot be written.
func WriteJSON(path string, value any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".index-*")
	if err != nil {
		return err
	}

	defer func() { _ = os.Remove(f.Name()) }()

	if err := errors.Join(json.NewEncoder(f).Encode(value), f.Close()); err != nil {
		return err
	}

	return replaceFile(f.Name(), path)
}

// repairBlob handles Windows allowing a damaged blob to move but denying replacement in place.
// Never use this two-step repair for a live index.
func repairBlob(src, dst string) error {
	backup := src + ".old"
	if err := os.Rename(dst, backup); err != nil {
		return err
	}

	if err := replaceFile(src, dst); err != nil {
		return errors.Join(err, replaceFile(backup, dst))
	}

	_ = os.Remove(backup)

	return nil
}

// replaceFile allows Windows readers to release a file without unlinking
// the previous blob or index if the replacement fails.
func replaceFile(src, dst string) error {
	const sharingViolation = syscall.Errno(32) // Windows ERROR_SHARING_VIOLATION.

	err := os.Rename(src, dst)
	if runtime.GOOS != "windows" || err == nil {
		return err
	}

	for delay := 10 * time.Millisecond; delay <= 320*time.Millisecond; delay *= 2 {
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, sharingViolation) {
			break
		}

		time.Sleep(delay)

		err = os.Rename(src, dst)
	}

	return err
}

// Verified checks the length and digest of an immutable layer.
func (l Store) Verified(d *v1.Descriptor) bool {
	return l.Has(d) && matchesDigest(l.BlobPath(d), d.Digest)
}

// validateLayer rejects malformed downloads before replacing a usable local tag.
func validateLayer(path, media string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}

	defer func() { _ = f.Close() }()

	if media == GeoType {
		_, err = ReadGeoJSON(f)
	} else {
		_, err = UnpackTiles(io.Discard, f)
	}

	return err
}

// matchesDigest verifies small control objects and competing writes of identical blobs.
func matchesDigest(path string, expected digest.Digest) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}

	defer func() { _ = f.Close() }()

	actual, err := digest.FromReader(f)

	return err == nil && actual == expected
}
