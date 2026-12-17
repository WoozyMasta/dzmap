// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"errors"
	"fmt"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/internal/publisher"
	"github.com/woozymasta/dzmap/internal/registry"

	"github.com/rs/zerolog/log"
)

// buildCommand creates local artifacts and can reuse published layers.
type buildCommand struct { // betteralign:ignore
	Jobs     int  `long:"jobs" description:"Process this many tiles in parallel (1-256)" short:"j" base:"10" default:"8" validate-min:"1" validate-max:"256"`
	NoRepair bool `long:"no-repair" description:"Disable automatic tile repair after two retries and reject cached repairs" auto-env:"false"`
	Force    bool `long:"force" description:"Rebuild from source, ignoring local and registry caches" short:"f" auto-env:"false"`

	Args mapArgs `positional-args:"yes"`
}

// run builds one map at a time. Only the push command modifies the registry.
func (cmd *buildCommand) run(opts *options) int {
	remote := !opts.Offline && opts.Registry.Repository != "" && !cmd.Force

	log.Debug().
		Str("config", opts.Sources.Config).
		Str("directory", opts.Cache.CacheDir).
		Int("workers", cmd.Jobs).
		Bool("force", cmd.Force).
		Bool("remote_cache", remote).
		Msg("Configuring build")

	cfg, err := config.Load(opts.Sources.Config)
	if err != nil {
		return commandError(err)
	}

	worlds, err := buildSelection(cfg.Maps, cmd.Args.Names)
	if err != nil {
		return usageError(err)
	}

	if len(worlds) == 0 {
		if len(cfg.Maps) > 0 && len(cmd.Args.Names) == 0 {
			log.Info().Msg("No enabled maps to build")

			return 0
		}

		return usageError(errors.New("no maps selected"))
	}

	b := publisher.Builder{
		Local:      registry.Store(opts.Cache.CacheDir),
		HTTP:       sourceClient(opts.Offline),
		Workers:    cmd.Jobs,
		NoRepair:   cmd.NoRepair,
		Force:      cmd.Force,
		OnProgress: opts.transferProgress().report,
	}
	defer b.HTTP.CloseIdleConnections()

	if remote {
		b.Repo, err = registry.New(
			opts.Registry.Repository, opts.Registry.AuthConfig, opts.Registry.PlainHTTP,
		)
		if err != nil {
			return commandError(err)
		}
	}

	progress := countProgress{interactive: opts.interactive()}

	var group, label string

	b.OnTiles = func(name, layer string, zoom, done, total int) {
		if done == 0 {
			group = name + "/" + layer
			label = fmt.Sprintf("%s z%d", group, zoom)
		}

		progress.report(group, label, done, total)
	}

	ctx, stop := commandContext()
	defer stop()

	var cached, built, pulled int

	for i := range worlds {
		if err := ctx.Err(); err != nil {
			return commandError(err)
		}

		w := &worlds[i]

		mapStep("Preparing map build", w.Name, i+1, len(worlds))

		meta := buildMetadata(w)

		report, err := b.Build(ctx, w, &meta)

		progress.stop()

		for layer, tiles := range report.Repaired {
			log.Warn().
				Str("map", meta.Name).
				Str("layer", layer).
				Strs("tiles", tiles).
				Msg("Using repaired tiles")
		}

		if err != nil {
			return commandError(fmt.Errorf("build %s: %w", meta.Name, err))
		}

		built += len(report.Build)
		pulled += len(report.Pull)

		if len(report.Build)+len(report.Pull) == 0 && !report.Changed {
			cached++

			continue
		}

		log.Info().
			Str("map", meta.Name).
			Strs("built", report.Build).
			Strs("pulled", report.Pull).
			Int("reused", len(report.Reuse)).
			Str("digest", report.Digest).
			Msg("Map ready")
	}

	log.Info().
		Int("maps", len(worlds)).
		Int("cached_maps", cached).
		Int("built_layers", built).
		Int("pulled_layers", pulled).
		Msg("Build complete")

	return 0
}
