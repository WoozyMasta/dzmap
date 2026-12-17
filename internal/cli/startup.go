// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/woozymasta/dzmap/internal/server"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
)

// loadMaps checks each selected map and falls back to a complete installation on failure.
func (cmd *serverCommand) loadMaps(ctx context.Context, opts *options) (*server.Context, error) {
	installed, err := mapstore.InstalledNames(opts.Cache.CacheDir)
	if err != nil {
		return nil, err
	}

	args := cmd.Args.Names
	if len(args) == 0 && cmd.Names != "" {
		args = []string{cmd.Names}
	}

	names := installed
	if len(args) > 0 {
		names, err = expandMaps(args)
		if err != nil {
			return nil, err
		}
	}

	if len(names) == 0 {
		if cmd.NoManage {
			log.Warn().Msg("No maps installed. Run dzmap pull chernarusplus and restart")
		}

		return server.NewInstalled(nil), nil
	}

	var client *mapstore.Client

	if !opts.Offline {
		client, err = opts.Registry.client(opts.Cache, opts.transferProgress().report)
		if err != nil {
			return nil, err
		}
	}

	worlds := make([]*mapstore.Map, 0, len(names))

	var failures []error

	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		log.Debug().
			Str("map", name).
			Int("current", i+1).
			Int("total", len(names)).
			Msg("Loading map")

		world, err := opts.prepare(ctx, client, name)
		if err != nil {
			log.Warn().
				Err(err).
				Str("map", name).
				Msg("Map unavailable")

			failures = append(failures, fmt.Errorf("%s: %w", name, err))

			continue
		}

		worlds = append(worlds, world)
	}

	if len(worlds) == 0 {
		if len(failures) > 0 {
			return nil, errors.Join(failures...)
		}

		return nil, errors.New("no maps available")
	}

	return server.NewInstalled(worlds), nil
}

// prepare opens a cached map only when offline or when synchronization fails.
func (opts *options) prepare(ctx context.Context, client *mapstore.Client, name string) (*mapstore.Map, error) {
	old, err := mapstore.Open(opts.Cache.CacheDir, name)
	if err == nil && old.Source.Built && old.Ready() {
		return old, nil
	}

	var syncErr error

	if client != nil {
		world, err := opts.syncMap(ctx, client, name)
		if err == nil {
			return world, nil
		}

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		syncErr = err
	}

	if err != nil {
		return nil, errors.Join(syncErr, err)
	}

	if !old.Ready() {
		return nil, errors.Join(syncErr, errors.New("incomplete map installation"))
	}

	if syncErr != nil {
		log.Warn().
			Err(syncErr).
			Str("map", name).
			Msg("Map sync failed, serving cached revision")
	}

	return old, nil
}

// syncMap installs the checked revision before exposing it to the viewer.
func (opts *options) syncMap(ctx context.Context, client *mapstore.Client, name string) (*mapstore.Map, error) {
	plan, err := checkMap(ctx, client, name, opts.Selection.Layers)
	if err != nil {
		return nil, err
	}

	if !plan.Current() {
		count, _ := plan.DownloadSize()

		log.Info().
			Str("map", name).
			Int("blobs", count).
			Str("revision", plan.Metadata().Revision).
			Msg("Installing map")
	}

	return plan.Apply(ctx)
}
