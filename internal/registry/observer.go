// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package registry

import (
	"context"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// Observer receives registry decisions for one command, including concurrent catalog reads.
type Observer interface {
	ListTags(repo, layout string)
	TagPage(count int)
	InspectTag(name string)
	FetchMetadata(desc *v1.Descriptor)
	ResolveMap(name, repo, layout, filter string, installed bool)
	ResolvedMap(name, digest, datasets string)
	CompareMap(name, digest string, result Comparison)
	ExcludeLayer(name, layer string)
	CheckBlob(name, layer string, desc *v1.Descriptor, cached, duplicate bool)
	PlanMap(name string, layers, missing int, size int64)
	ActivateMap(name, digest string)
}

// Comparison separates selection changes from repairs of an unchanged manifest.
type Comparison struct {
	SourceChanged    bool // Different repository or layout.
	SelectionChanged bool // Different raster or dataset selection.
	Matches          bool // Same source, selection and digest.
	Current          bool // Matching installation with all layers available.
}

// observerKey isolates the command's observer from other context values.
type observerKey struct{}

// WithObserver scopes registry diagnostics to the calling application.
func WithObserver(ctx context.Context, observer Observer) context.Context {
	return context.WithValue(ctx, observerKey{}, observer)
}

// ObserverFrom returns nil when no diagnostics were requested.
func ObserverFrom(ctx context.Context) Observer {
	observer, _ := ctx.Value(observerKey{}).(Observer)

	return observer
}
