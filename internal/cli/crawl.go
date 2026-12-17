// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/woozymasta/dzmap/internal/crawler"

	"github.com/rs/zerolog/log"
)

// sourceTimeout bounds each upstream request independently.
const sourceTimeout = 30 * time.Second

// crawlCommand refreshes source metadata without touching the map cache.
type crawlCommand struct {
	DryRun bool `short:"n" long:"dry-run" auto-env:"false" description:"Preview catalog changes without writing files"`
}

// sourceTransport supplies Xam's map origin only for its static map assets.
type sourceTransport struct {
	*http.Transport
	offline bool // Block requests even when a layer URL is generated dynamically.
}

// run reports source changes and writes the catalog only outside preview mode.
func (cmd *crawlCommand) run(opts *options) int {
	log.Debug().
		Str("config", opts.Sources.Config).
		Bool("dry_run", cmd.DryRun).
		Str("timeout", sourceTimeout.String()).
		Msg("Loading source catalog")

	client := sourceClient(opts.Offline)
	defer client.CloseIdleConnections()

	progress := countProgress{interactive: opts.interactive()}
	report := func(site string, done, total int) {
		if total == 0 {
			log.Info().
				Str("site", site).
				Msg("Reading map catalog")

			return
		}

		progress.report(site, site+" map pages", done, total)

		if done == total {
			log.Info().
				Str("site", site).
				Int("maps", total).
				Msg("Catalog checked")
		}
	}

	err := crawler.Update(client, opts.Sources.Config, cmd.DryRun, os.Stdout, report)

	progress.stop()

	if err != nil {
		return commandError(fmt.Errorf("update map sources: %w", err))
	}

	return 0
}

// RoundTrip leaves requests to other map hosts unchanged.
func (t sourceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.offline {
		return nil, errors.New("source download blocked by --offline")
	}

	if req.URL.Hostname() == "static.xam.nu" {
		req = req.Clone(req.Context())
		req.Header.Set("Origin", "https://dayz.xam.nu")
		req.Header.Set("Referer", "https://dayz.xam.nu/")
	}

	event := log.Trace()
	if !event.Enabled() {
		return t.Transport.RoundTrip(req)
	}

	start := time.Now()
	resp, err := t.Transport.RoundTrip(req)

	// Signed URLs and credentials must never be part of a trace.
	event.
		Str("host", req.URL.Hostname()).
		Int64("duration_ms", time.Since(start).Milliseconds())

	if resp != nil {
		event.Int("status", resp.StatusCode)
	}

	event.
		Str("method", req.Method).
		Bool("failed", err != nil).
		Msg("Source request")

	return resp, err
}

// sourceClient shares the download connection pool settings with the crawler.
func sourceClient(offline bool) *http.Client {
	return &http.Client{
		Transport: sourceTransport{
			offline: offline,
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 100,
			},
		},
		Timeout: sourceTimeout,
	}
}
