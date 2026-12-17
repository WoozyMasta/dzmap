// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/woozymasta/dzmap/internal/publisher"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
	oci "oras.land/oras-go/v2/registry"
)

// registryOptions selects one repository. Tags always identify maps.
type registryOptions struct {
	Repository string `long:"registry"      description:"Use an untagged OCI repository. Setting this enables registry lookups for builds" short:"r"`
	AuthConfig string `long:"registry-auth" description:"Read credentials from this file only" completion:"file"`
	PlainHTTP  bool   `long:"plain-http"    description:"Use anonymous HTTP instead of HTTPS for registry transfers" auto-env:"false"`
}

// cacheOptions selects the shared OCI map store.
type cacheOptions struct {
	CacheDir string `short:"d" long:"cache-dir" completion:"dir" default-mask:"OS user cache/dzmap" description:"Use this directory as the local OCI map store"`
}

// layerOptions restricts raster downloads.
type layerOptions struct {
	Layers string `short:"l" long:"layers" default:"auto" choices:"auto;both;topographic;satellite" description:"Auto installs both raster layers on first use and keeps the saved selection on updates"`
}

// mapArgs accepts canonical names without version suffixes.
type mapArgs struct {
	Names []string `positional-arg-name:"MAP" description:"Map names separated by spaces or commas, or vanilla for the official maps"`
}

// selection accepts names, with an empty selection meaning all available maps.
type selection struct {
	Args mapArgs `positional-args:"yes"`
}

// pushCommand publishes local maps.
type pushCommand selection

// pullCommand installs maps into the shared store.
type pullCommand selection

// listCommand compares local and published revisions.
type listCommand selection

// removeCommand requires explicit names even when the selection is empty.
type removeCommand selection

// pullTarget keeps each map tied to the repository selected by its argument.
type pullTarget struct {
	name       string // Canonical tag.
	repository string // Empty uses the saved origin or default registry.
}

// run publishes only selected maps and stops on an incomplete build.
func (cmd *pushCommand) run(opts *options) int {
	names, err := expandMaps(cmd.Args.Names)
	if err != nil {
		return usageError(err)
	}

	if len(names) == 0 {
		names, err = mapstore.InstalledNames(opts.Cache.CacheDir)
		if err != nil {
			return commandError(err)
		}
	}

	if len(names) == 0 {
		return usageError(errors.New("no local maps to publish"))
	}

	repo, err := registry.New(
		cmp.Or(opts.Registry.Repository, mapstore.DefaultRegistry),
		opts.Registry.AuthConfig,
		opts.Registry.PlainHTTP,
	)
	if err != nil {
		return commandError(err)
	}

	progress := opts.transferProgress()
	b := publisher.Builder{
		Local:      registry.Store(opts.Cache.CacheDir),
		Repo:       repo,
		OnProgress: progress.report,
	}

	ctx, stop := commandContext()
	defer stop()

	nameWidth := 0
	for _, name := range names {
		nameWidth = max(nameWidth, len(name))
	}

	for i, name := range names {
		progress.startMap("Publishing map", name, i+1, len(names))

		hash, err := b.Push(ctx, name)
		if err != nil {
			progress.stop()

			return commandError(fmt.Errorf("push %s: %w", name, err))
		}

		progress.success("%-*s  %s\n", nameWidth, name, hash)
	}

	progress.stop()

	return 0
}

// run installs named maps or discovers the complete source catalog.
func (cmd *pullCommand) run(opts *options) int {
	targets, err := pullTargets(cmd.Args.Names, opts)
	if err != nil {
		return usageError(err)
	}

	ctx, stop := commandContext()
	defer stop()

	progress := opts.transferProgress()
	clients := make(map[string]*mapstore.Client)

	for _, target := range targets {
		if clients[target.repository] != nil {
			continue
		}

		settings := opts.Registry
		settings.Repository = target.repository

		client, err := settings.client(opts.Cache, progress.report)
		if err != nil {
			return commandError(err)
		}

		clients[target.repository] = client
	}

	var catalogErr error

	if len(targets) == 0 {
		settings := opts.Registry
		settings.Repository = cmp.Or(settings.Repository, mapstore.DefaultRegistry)

		client, err := settings.client(opts.Cache, progress.report)
		if err != nil {
			return commandError(err)
		}

		var names []string

		names, catalogErr = remoteNames(ctx, client)

		clients[settings.Repository] = client
		for _, name := range names {
			targets = append(targets, pullTarget{name: name, repository: settings.Repository})
		}
	}

	transferErr := progress.transfer(ctx, clients, targets, opts.Selection.Layers)
	if err := errors.Join(catalogErr, transferErr); err != nil {
		return commandError(err)
	}

	return 0
}

// pullTargets validates all references and rejects conflicting origins before any I/O.
func pullTargets(args []string, opts *options) ([]pullTarget, error) {
	origins := make(map[string]string)

	for _, arg := range args {
		for part := range strings.SplitSeq(arg, ",") {
			name := strings.TrimSpace(part)
			repo := opts.Registry.Repository

			if strings.Contains(name, "/") {
				if opts.Offline {
					return nil, errors.New("registry references require online mode")
				}

				ref, err := oci.ParseReference(name)
				if err != nil || !mapstore.ValidName(ref.Reference) {
					return nil, errors.New("expected an OCI map tag like ghcr.io/example/maps:sakhal")
				}

				name = ref.Reference
				repo = ref.Registry + "/" + ref.Repository
			}

			names, err := expandMaps([]string{name})
			if err != nil {
				return nil, err
			}

			for _, key := range names {
				if old, exists := origins[key]; exists && old != repo {
					return nil, fmt.Errorf("conflicting sources for %s", key)
				}

				origins[key] = repo
			}
		}
	}

	var targets []pullTarget

	for _, name := range slices.Sorted(maps.Keys(origins)) {
		targets = append(targets, pullTarget{name: name, repository: origins[name]})
	}

	return targets, nil
}

// client defers Docker credential configuration until a remote operation is requested.
func (opts registryOptions) client(
	cache cacheOptions,
	progress func(mapstore.ProgressEvent),
) (*mapstore.Client, error) {
	settings := opts.settings(cache)
	settings.OnProgress = progress

	return mapstore.New(settings)
}

// settings keeps the viewer and command-line transfers on the same cache and source.
func (opts registryOptions) settings(cache cacheOptions) mapstore.Options {
	settings := mapstore.Options{
		CacheDir: cache.CacheDir,
		Datasets: "all",
	}

	log.Debug().
		Str("cache", cache.CacheDir).
		Bool("explicit_registry", opts.Repository != "").
		Bool("plain_http", opts.PlainHTTP).
		Msg("Configuring map store")

	settings.Registry = opts.Repository
	settings.AuthConfig = opts.AuthConfig
	settings.PlainHTTP = opts.PlainHTTP

	return settings
}

// expandMaps validates the entire selection before any transfer. A nil selection means all.
func expandMaps(args []string) ([]string, error) {
	var names []string

	for _, arg := range args {
		for part := range strings.SplitSeq(arg, ",") {
			name := strings.TrimSpace(part)
			if name == "vanilla" {
				names = append(names, "chernarusplus", "enoch", "sakhal", "nasdara")

				continue
			}

			if !mapstore.ValidName(name) {
				log.Debug().
					Str("argument", "MAP").
					Msg("Rejected positional map name before registry lookup. Use --registry for the repository")

				return nil, fmt.Errorf("invalid map name %q", name)
			}

			names = append(names, name)
		}
	}

	slices.Sort(names)

	return slices.Compact(names), nil
}

// remoteNames bounds catalog discovery separately from large blob transfers.
func remoteNames(ctx context.Context, client *mapstore.Client) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	log.Info().
		Msg("Listing available maps")

	names, err := client.List(ctx)
	if err == nil && len(names) == 0 {
		log.Info().
			Msg("No maps available")
	}

	return names, err
}

// transfer continues after individual failures and reports them together.
func (p *transferProgress) transfer(
	ctx context.Context,
	clients map[string]*mapstore.Client,
	targets []pullTarget,
	filter string,
) error {
	var failures []error

	nameWidth := 0
	for _, target := range targets {
		nameWidth = max(nameWidth, len(target.name))
	}

	for i, target := range targets {
		if ctx.Err() != nil {
			failures = append(failures, ctx.Err())

			break
		}

		name := target.name
		p.startMap("Checking map", name, i+1, len(targets))

		plan, err := checkMap(ctx, clients[target.repository], name, filter)
		if err != nil {
			failures = append(failures, fmt.Errorf("check %s: %w", name, err))

			continue
		}

		if _, err := plan.Apply(ctx); err != nil {
			failures = append(failures, fmt.Errorf("install %s: %w", name, err))

			continue
		}

		if plan.Current() {
			p.success("%-*s  up to date\n", nameWidth, name)

			continue
		}

		count, size := plan.DownloadSize()

		p.success(
			"%-*s  installed  %-16s  blobs=%-3d  %s\n",
			nameWidth, name, plan.Metadata().Revision, count, mapSize(size),
		)
	}

	p.stop()

	return errors.Join(failures...)
}

// checkMap retains a previously selected subset unless explicitly overridden.
func checkMap(ctx context.Context, client *mapstore.Client, name, filter string) (*mapstore.Plan, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)

	defer cancel()

	return client.Check(ctx, name, filter)
}
