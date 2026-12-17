// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
)

// run always reports local state even if the registry is unreachable.
func (cmd *listCommand) run(opts *options) int {
	names, err := expandMaps(cmd.Args.Names)
	if err != nil {
		return usageError(err)
	}

	local, localErr := mapstore.Installed(opts.Cache.CacheDir)
	ctx, stop := commandContext()

	defer stop()

	const source = "registry"

	var available map[string]mapstore.Summary

	if !opts.Offline {
		available, err = opts.catalog(ctx, names)
		if err != nil {
			log.Warn().
				Err(err).
				Str("source", source).
				Msg("Incomplete catalog")
		}
	}

	detail := len(names) == 1
	if len(names) == 0 {
		names = append(slices.Collect(maps.Keys(local)), slices.Collect(maps.Keys(available))...)
		slices.Sort(names)

		names = slices.Compact(names)
	}

	out := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(out, "MAP\tSOURCE\tREVISION\tSIZE\tLAYERS")

	var (
		failures    []error
		localBytes  int64
		remoteBytes int64
		localCount  int
	)

	for _, name := range names {
		world := local[name]
		if world != nil {
			info := world.Summary()
			localBytes += info.Size
			localCount++

			printSummary(out, "local", &info, detail)
		}

		if info, ok := available[name]; ok {
			remoteBytes += info.Size
			printSummary(out, source, &info, detail)
		} else if world == nil {
			failures = append(failures, fmt.Errorf("map unavailable: %s", name))
		}
	}

	if !detail && localCount > 0 {
		_, _ = fmt.Fprintf(out, "Total (%d)\tlocal\t\t%s\t\n", localCount, mapSize(localBytes))
	}

	if !detail && len(available) > 0 {
		_, _ = fmt.Fprintf(out, "Total (%d)\t%s\t\t%s\t\n", len(available), source, mapSize(remoteBytes))
	}

	if err := errors.Join(localErr, errors.Join(failures...), out.Flush()); err != nil {
		return commandError(err)
	}

	return 0
}

// catalog reads only manifests, bounding both concurrency and total waiting time.
func (opts *options) catalog(ctx context.Context, names []string) (map[string]mapstore.Summary, error) {
	client, err := opts.Registry.client(opts.Cache, nil)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if len(names) == 0 {
		names, err = remoteNames(ctx, client)
		if err != nil {
			return nil, err
		}
	}

	result := make(map[string]mapstore.Summary)

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)

	const workers = 4

	for worker := range min(workers, len(names)) {
		wg.Go(func() {
			for i := worker; i < len(names) && ctx.Err() == nil; i += workers {
				info, readErr := client.Inspect(ctx, names[i])

				mu.Lock()

				if readErr != nil {
					if err == nil {
						err = fmt.Errorf("inspect %s: %w", names[i], readErr)
					}
				} else {
					result[names[i]] = info
				}

				mu.Unlock()
			}
		})
	}

	wg.Wait()

	return result, errors.Join(err, ctx.Err())
}

// layerSummary uses the same compact layer names for inventory and differences.
func layerSummary(keys []string) string {
	var layers []string

	for _, item := range []struct {
		key   string // Canonical layer name or map metadata.
		label string // Compact table label.
	}{
		{key: mapstore.Topographic, label: "topo"},
		{key: mapstore.Satellite, label: "sat"},
		{key: "metadata", label: "metadata"},
	} {
		if slices.Contains(keys, item.key) {
			layers = append(layers, item.label)
		}
	}

	if n := len(keys) - len(layers); n > 0 {
		layers = append(layers, fmt.Sprintf("geo:%d", n))
	}

	if len(layers) == 0 {
		return "-"
	}

	return strings.Join(layers, ",")
}

// mapSize formats compressed map and catalog sizes in binary units.
func mapSize(bytes int64) string {
	switch {
	case bytes <= 0:
		return "-"

	case bytes < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/1024)

	case bytes < 1<<30:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))

	default:
		return fmt.Sprintf("%.2f GiB", float64(bytes)/(1<<30))
	}
}

// printSummary expands per-layer sizes only for a single requested map.
func printSummary(out io.Writer, source string, info *mapstore.Summary, detail bool) {
	_, _ = fmt.Fprintf(
		out, "%s\t%s\t%s\t%s\t%s\n",
		info.Name, source, info.Revision, mapSize(info.Size), layerSummary(info.Layers),
	)
	if detail {
		_, _ = fmt.Fprintf(out, "  %s\n", info.Digest)
		for _, layer := range info.Layers {
			_, _ = fmt.Fprintf(out, "  %-26s %d bytes\n", layer, info.Sizes[layer])
		}
	}
}

// run resolves every revision before asking for a single explicit confirmation.
func (cmd *removeCommand) run(opts *options) int {
	names, err := expandMaps(cmd.Args.Names)
	if err != nil {
		return usageError(err)
	}

	if len(names) == 0 {
		return usageError(errors.New("specify at least one local map to remove"))
	}

	worlds := make([]*mapstore.Map, 0, len(names))
	for _, name := range names {
		world, err := mapstore.Open(opts.Cache.CacheDir, name)
		if err != nil {
			return commandError(err)
		}

		worlds = append(worlds, world)
	}

	fmt.Fprintf(
		os.Stderr, "Remove local maps %s? [y/N] ",
		strings.Join(names, ", "),
	)

	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return commandError(err)
	}

	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
	default:
		log.Info().Msg("Removal cancelled")

		return 0
	}

	ctx, stop := commandContext()
	defer stop()

	for _, world := range worlds {
		removed, err := world.Remove(ctx)
		if removed {
			log.Info().
				Str("map", world.Name).
				Msg("Removed local map")
		}

		if err != nil {
			return commandError(err)
		}
	}

	return 0
}
