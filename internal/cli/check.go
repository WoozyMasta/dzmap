// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/publisher"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
)

// checkCommand compares the same selection as build without changing the store.
type checkCommand selection

// checkRow keeps catalog order independent of registry response times.
type checkRow struct {
	err    error                // Metadata lookup or local source error.
	name   string               // Configured tag.
	local  publisher.Comparison // Local OCI state.
	remote publisher.Comparison // Published OCI state.
}

// run bounds remote lookups across the entire catalog and preserves local results on failure.
func (cmd *checkCommand) run(opts *options) int {
	cfg, err := config.Load(opts.Sources.Config)
	if err != nil {
		return commandError(err)
	}

	worlds, err := buildSelection(cfg.Maps, cmd.Args.Names)
	if err != nil {
		return usageError(err)
	}

	if len(worlds) == 0 {
		log.Info().Msg("No enabled maps to check")

		return 0
	}

	b := publisher.Builder{Local: registry.Store(opts.Cache.CacheDir)}
	if !opts.Offline {
		b.Repo, err = registry.New(
			cmp.Or(opts.Registry.Repository, mapstore.DefaultRegistry),
			opts.Registry.AuthConfig,
			opts.Registry.PlainHTTP,
		)
		if err != nil {
			return commandError(err)
		}
	}

	log.Info().
		Str("config", opts.Sources.Config).
		Bool("offline", opts.Offline).
		Int("maps", len(worlds)).
		Msg("Checking map builds")

	ctx, stop := commandContext()
	defer stop()

	remoteCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	rows := make([]checkRow, len(worlds))

	const workers = 4

	var wg sync.WaitGroup

	for worker := range min(workers, len(rows)) {
		wg.Go(func() {
			for i := worker; i < len(rows) && ctx.Err() == nil; i += workers {
				w := &worlds[i]
				row := &rows[i]
				row.name = w.Name
				row.local, row.remote, row.err = b.Check(remoteCtx, w, buildMetadata(w))
			}
		})
	}

	wg.Wait()

	if err := ctx.Err(); err != nil {
		return commandError(err)
	}

	out := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(out, "MAP\tLOCAL\tREGISTRY\tACTION\tCHANGES")

	var firstErr error

	for i := range rows {
		row := &rows[i]
		row.print(out, len(rows) == 1 && len(cmd.Args.Names) > 0)

		if row.err != nil {
			log.Debug().
				Str("map", row.name).
				Err(row.err).
				Msg("Incomplete comparison")

			if firstErr == nil {
				firstErr = fmt.Errorf("check %s: %w", row.name, row.err)
			}
		}
	}

	if err := errors.Join(firstErr, out.Flush()); err != nil {
		return commandError(err)
	}

	return 0
}

// action treats the catalog as desired state. Hashes cannot establish chronological order.
func (r *checkRow) action() string {
	l, p := r.local, r.remote
	switch {
	case l.State == "unknown" || p.State == "unknown":
		return "-"

	case l.State == "current" || l.State == "partial":
		if p.State == "current" && l.Digest != p.Digest {
			return "review"
		}

		if l.State == "current" && (p.State == "missing" || p.State == "different") {
			return "push"
		}

		return "-"

	case p.State == "current":
		return "pull"

	default:
		return "build"
	}
}

// print summarizes raster and dataset changes and expands a single requested map.
func (r *checkRow) print(out io.Writer, detail bool) {
	action := r.action()

	var summary string

	switch {
	case action == "review":
		summary = "digest"

	case r.local.State == "missing" || action == "push" && r.remote.State == "missing":
		summary = "all"

	default:
		changes := slices.Concat(r.local.Changes, r.remote.Changes)
		slices.Sort(changes)

		summary = layerSummary(slices.Compact(changes))
	}

	_, _ = fmt.Fprintf(
		out, "%s\t%s\t%s\t%s\t%s\n",
		r.name, r.local.State, r.remote.State, action, summary,
	)

	if detail {
		printComparison(out, "local", r.local)
		printComparison(out, "registry", r.remote)
	}
}

// printComparison keeps full dataset names and digests out of the catalog table.
func printComparison(out io.Writer, label string, c publisher.Comparison) {
	if c.Digest == "" {
		return
	}

	_, _ = fmt.Fprintf(out, "  %s  %s  %s\n", label, c.Revision, c.Digest)
	if len(c.Changes) > 0 {
		_, _ = fmt.Fprintf(out, "    %s\n", strings.Join(c.Changes, ", "))
	}
}
