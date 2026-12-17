// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/woozymasta/dzmap/internal/server"

	"github.com/rs/zerolog/log"
)

// serverCommand selects the HTTP listener and the map catalog.
type serverCommand struct { // betteralign:ignore
	NoManage       bool   `long:"no-manage"       description:"Disable the map management page and API"`
	ManageUser     string `long:"manage-user"     description:"Protect map management with this username and --manage-password"`
	ManagePassword string `long:"manage-password" description:"Set the map management password for --manage-user" secret:"true"`
	Names          string `long:"maps"            description:"Use this comma-separated list when no map names are passed" default-mask:"all installed maps"`
	Addr           string `long:"addr"            description:"Listen on this hostname or IP address" short:"a" default:"0.0.0.0" validate-non-empty:"true"`
	Port           uint16 `long:"port"            description:"Listen on this HTTP port (1-65535)" short:"p" default:"8080" base:"10" validate-min:"1"`

	Args mapArgs `positional-args:"yes"`
}

// run starts the HTTP listener after loading the available maps.
func (cmd *serverCommand) run(opts *options) int {
	ctx, stop := commandContext()
	defer stop()

	access := server.Management{User: cmd.ManageUser, Password: cmd.ManagePassword, Offline: opts.Offline}
	if err := access.Validate(); err != nil {
		return usageError(err)
	}

	log.Debug().
		Bool("offline", opts.Offline).
		Bool("management", !cmd.NoManage).
		Bool("authentication", !cmd.NoManage && access.User != "").
		Msg("Loading server catalog")

	srvCtx, err := cmd.loadMaps(ctx, opts)
	if err != nil {
		log.Error().
			Err(err).
			Msg("Failed to load maps")

		return 1
	}

	var handler http.Handler

	if !cmd.NoManage {
		if access.User == "" {
			log.Warn().Msg("Map management is public. Anyone with access can install or remove maps")
		}

		settings := opts.Registry.settings(opts.Cache)

		handler, err = srvCtx.Managed(ctx, settings, opts.Selection.Layers, access)
		if err != nil {
			return commandError(err)
		}
	} else {
		handler = srvCtx.Handler()
	}

	srv := http.Server{
		Addr:              net.JoinHostPort(cmd.Addr, strconv.Itoa(int(cmd.Port))),
		Handler:           server.RequestLogger(handler),
		ReadHeaderTimeout: 5 * time.Second,
	}

	var lc net.ListenConfig

	listener, err := lc.Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		return commandError(err)
	}

	log.Info().
		Str("addr", srv.Addr).
		Str("directory", opts.Cache.CacheDir).
		Int("maps_loaded", len(srvCtx.Maps)).
		Msg("Web server started")

	if err := serve(ctx, &srv, listener); err != nil {
		return commandError(err)
	}

	return 0
}

// serve stops accepting connections before waiting for in-flight tile responses.
func serve(ctx context.Context, srv *http.Server, listener net.Listener) error {
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()

	select {
	case err := <-done:
		return err

	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()

			return err
		}

		return nil
	}
}
