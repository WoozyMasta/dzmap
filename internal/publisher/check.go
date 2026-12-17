// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package publisher

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"
)

// Comparison describes one artifact relative to the resolved catalog.
type Comparison struct {
	State    string   // current, different, partial, missing, offline or unknown.
	Revision string   // Human-readable content revision.
	Digest   string   // Original manifest digest even for partial pulls.
	Changes  []string // Layer names and metadata differing from the catalog.
}

// Check reads control objects only. The input writers that fetch tiles and GeoJSON never run.
func (b *Builder) Check(ctx context.Context, w *config.Map, meta mapstore.Metadata) (Comparison, Comparison, error) {
	unknown := Comparison{State: "unknown"}
	expected := description{Metadata: meta}

	inputs, err := b.inputs(ctx, w, &expected)
	if err != nil {
		return unknown, unknown, err
	}

	// A registry timeout must not turn remaining local entries into unknowns.
	local, localErr := read(context.WithoutCancel(ctx), b.Local, w.Name)

	var (
		remote    *artifact
		remoteErr error
	)

	if b.Repo != nil {
		remote, remoteErr = b.lookup(ctx, w.Name)
	}

	installed := compareArtifact(local, &expected, inputs, b.Local)
	published := compareArtifact(remote, &expected, inputs, "")

	if localErr != nil {
		installed = unknown
		localErr = fmt.Errorf("local: %w", localErr)
	}

	if b.Repo == nil {
		published = Comparison{State: "offline"}
	} else if remoteErr != nil {
		published = unknown
		remoteErr = fmt.Errorf("registry: %w", remoteErr)
	}

	return installed, published, errors.Join(localErr, remoteErr)
}

// compareArtifact uses the same layer matching rules as a warm build.
// Empty optional datasets are valid outputs, not missing blobs.
func compareArtifact(a *artifact, want *description, inputs []input, store registry.Store) Comparison {
	if a == nil {
		return Comparison{State: "missing"}
	}

	var upstream string

	if store != "" {
		upstream = a.target.Annotations[registry.Upstream]
	}

	result := Comparison{
		State:    "current",
		Digest:   cmp.Or(upstream, a.target.Digest.String()),
		Revision: a.meta.Revision,
	}
	if upstream != "" {
		result.State = "partial"
	}

	changed := make(map[string]bool)
	got := &a.meta

	if got.Build != want.Build ||
		got.Size != want.Size ||
		got.Zoom != want.Zoom ||
		got.ID != want.ID ||
		!slices.Equal(got.Aliases, want.Aliases) ||
		!equalIndex(got.Index, want.Index) {
		changed["metadata"] = true
	}

	for i := range inputs {
		in := &inputs[i]
		if a.empty(in) {
			continue
		}

		if got.LayerInfo[in.key] != want.LayerInfo[in.key] {
			changed[in.key] = true
		}

		d := a.match(in)
		if d == nil && upstream != "" && got.Sources[in.key].Fingerprint == in.Fingerprint {
			// A filtered manifest retains the full build configuration.
			continue
		}

		if d == nil || store != "" && !store.Has(d) {
			changed[in.key] = true
		}
	}

	for key := range got.Sources {
		if _, ok := want.Sources[key]; !ok {
			changed[key] = true
		}
	}

	for i := range a.layers {
		key, _ := registry.LayerName(&a.layers[i])
		if _, ok := want.Sources[key]; !ok {
			changed[key] = true
		}
	}

	if len(changed) > 0 {
		result.State = "different"
		result.Changes = slices.Sorted(maps.Keys(changed))
	}

	return result
}

// equalIndex distinguishes an absent display order from an explicit zero.
func equalIndex(a, b *int) bool {
	return a == b || a != nil && b != nil && *a == *b
}
