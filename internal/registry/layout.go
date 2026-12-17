// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/errdef"
)

// Layout resolves tags from one index snapshot.
// Reading a tag never traverses the manifests of unrelated maps.
type Layout struct {
	content.ReadOnlyStorage
	Index v1.Index // Original index, including annotations and untagged descriptors.
}

// OpenLayout reads only the OCI header and index.
// A missing index is reported separately so a publisher can initialize a new layout.
func OpenLayout(dir string) (*Layout, error) {
	data, err := os.ReadFile(filepath.Join(dir, v1.ImageIndexFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	header, headerErr := os.ReadFile(filepath.Join(dir, v1.ImageLayoutFile))
	if errors.Is(err, os.ErrNotExist) && errors.Is(headerErr, os.ErrNotExist) {
		return nil, err
	}

	var layout v1.ImageLayout

	if headerErr != nil ||
		json.Unmarshal(header, &layout) != nil ||
		layout.Version != v1.ImageLayoutVersion {
		return nil, errors.New("invalid OCI layout header")
	}

	if err != nil {
		return nil, err
	}

	l := &Layout{ReadOnlyStorage: oci.NewStorageFromFS(os.DirFS(dir))}
	if err := json.Unmarshal(data, &l.Index); err != nil {
		return nil, err
	}

	if l.Index.SchemaVersion != 2 || l.Index.Manifests == nil {
		return nil, errors.New("invalid OCI index")
	}

	return l, nil
}

// Find returns the index of a named descriptor or -1.
func (l *Layout) Find(name string) int {
	return slices.IndexFunc(l.Index.Manifests, func(d v1.Descriptor) bool {
		return d.Annotations[v1.AnnotationRefName] == name
	})
}

// Resolve looks up a map tag without reading the referenced blob.
func (l *Layout) Resolve(ctx context.Context, name string) (v1.Descriptor, error) {
	if err := ctx.Err(); err != nil {
		return v1.Descriptor{}, err
	}

	i := l.Find(name)
	if i < 0 {
		return v1.Descriptor{}, fmt.Errorf("%s: %w", name, errdef.ErrNotFound)
	}

	return l.Index.Manifests[i], nil
}

// Tags returns named descriptors in lexical order.
func (l *Layout) Tags(ctx context.Context, last string, fn func([]string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	var tags []string

	for i := range l.Index.Manifests {
		if tag := l.Index.Manifests[i].Annotations[v1.AnnotationRefName]; tag > last {
			tags = append(tags, tag)
		}
	}

	slices.Sort(tags)

	return fn(slices.Compact(tags))
}
