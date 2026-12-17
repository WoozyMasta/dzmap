// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"github.com/woozymasta/dzmap/internal/registry"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog"
)

// mapObserver formats registry events for CLI commands and the management queue.
type mapObserver struct {
	log zerolog.Logger // Command logger.
}

// ListTags records the selected source.
func (o mapObserver) ListTags(repo, layout string) {
	o.log.Debug().
		Str("registry", repo).
		Str("layout", layout).
		Msg("Listing map tags")
}

// TagPage reports pagination before artifact filtering.
func (o mapObserver) TagPage(count int) {
	o.log.Trace().
		Int("tags", count).
		Msg("Received tag page")
}

// InspectTag identifies a candidate in concurrent catalog reads.
func (o mapObserver) InspectTag(name string) {
	o.log.Trace().
		Str("map", name).
		Msg("Inspecting map tag")
}

// FetchMetadata records the descriptor without logging its payload.
func (o mapObserver) FetchMetadata(desc *v1.Descriptor) {
	o.log.Trace().
		Str("media_type", desc.MediaType).
		Str("digest", desc.Digest.String()).
		Int64("bytes", desc.Size).
		Msg("Fetching OCI metadata")
}

// ResolveMap records the effective source and raster selection.
func (o mapObserver) ResolveMap(name, repo, layout, filter string, installed bool) {
	o.log.Debug().
		Str("map", name).
		Str("registry", repo).
		Str("layout", layout).
		Bool("installed", installed).
		Str("layers", filter).
		Msg("Resolving map tag")
}

// ResolvedMap identifies the pinned revision.
func (o mapObserver) ResolvedMap(name, digest, datasets string) {
	o.log.Debug().
		Str("map", name).
		Str("digest", digest).
		Str("datasets", datasets).
		Msg("Resolved map manifest")
}

// CompareMap distinguishes updates from repairs of the same revision.
func (o mapObserver) CompareMap(name, digest string, result registry.Comparison) {
	msg := "Compared installed map"
	if result.Current {
		msg = "Installed map matches manifest and selection"
	} else if result.Matches {
		msg = "Installed map is incomplete, checking blobs for repair"
	}

	o.log.Debug().
		Str("map", name).
		Str("installed_digest", digest).
		Bool("source_changed", result.SourceChanged).
		Bool("selection_changed", result.SelectionChanged).
		Msg(msg)
}

// ExcludeLayer reports layers omitted by the requested selection.
func (o mapObserver) ExcludeLayer(name, layer string) {
	o.log.Trace().
		Str("map", name).
		Str("layer", layer).
		Msg("Excluded layer by selection")
}

// CheckBlob records cache hits and shared payloads.
func (o mapObserver) CheckBlob(name, layer string, desc *v1.Descriptor, cached, duplicate bool) {
	o.log.Trace().
		Str("map", name).
		Str("layer", layer).
		Str("digest", desc.Digest.String()).
		Int64("bytes", desc.Size).
		Bool("cached", cached).
		Bool("already_planned", duplicate).
		Msg("Checked layer blob")
}

// PlanMap summarizes the remaining transfer.
func (o mapObserver) PlanMap(name string, layers, missing int, size int64) {
	o.log.Debug().
		Str("map", name).
		Int("selected_layers", layers).
		Int("missing_blobs", missing).
		Int64("download_bytes", size).
		Msg("Prepared installation plan")
}

// ActivateMap reports a successful index update.
func (o mapObserver) ActivateMap(name, digest string) {
	o.log.Debug().
		Str("map", name).
		Str("digest", digest).
		Msg("Activated map revision")
}
