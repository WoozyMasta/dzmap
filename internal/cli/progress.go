// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog/log"
	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
	"github.com/woozymasta/flags"
)

// transferProgress shares one terminal display across all queued layers.
type transferProgress struct {
	progress *mpb.Progress           // Active batch on stderr.
	layers   map[string]*transferBar // Unfinished transfers for this map.
	overall  *mpb.Bar                // Completed maps, only for multi-map commands.
	header   *mpb.Bar                // Current map name above the layer list.
	title    atomic.Pointer[string]  // Map name read by the renderer.
	last     map[string]time.Time    // Log throttle per layer outside a terminal.
}

// transferBar tracks speed independently of other uploads and time in the queue.
type transferBar struct {
	last    time.Time   // Timestamp of the preceding byte sample.
	bar     *mpb.Bar    // Progress for one blob.
	started atomic.Bool // Distinguishes queued layers during rendering.
}

// countProgress tracks one sequence of map pages or tile coordinates at a time.
type countProgress struct {
	last        time.Time     // Last structured progress update.
	progress    *mpb.Progress // Terminal renderer for the current batch.
	bar         *mpb.Bar      // Completed items in the current batch.
	group       string        // Provider or map layer last reported in the log.
	interactive bool          // Render on stderr instead of logging periodic counts.
}

// transferProgress keeps terminal decoration out of files and structured logs.
func (opts *options) transferProgress() *transferProgress {
	p := &transferProgress{}
	if !opts.interactive() {
		p.last = make(map[string]time.Time)
	}

	return p
}

// startMap keeps a single display across the entire push or pull command.
func (p *transferProgress) startMap(message, name string, current, total int) {
	if p.last != nil {
		mapStep(message, name, current, total)

		return
	}

	p.title.Store(&name)

	if p.header != nil {
		return
	}

	p.init()

	if total > 1 {
		p.overall = p.progress.New(int64(total), transferStyle(),
			mpb.PrependDecorators(decor.Name("Maps ")),
			mpb.AppendDecorators(decor.CountersNoUnit(" %d/%d")),
			mpb.BarRemoveOnComplete(),
		)
	}

	p.header = p.progress.New(0, mpb.NopStyle(),
		mpb.PrependDecorators(decor.Any(func(decor.Statistics) string {
			return *p.title.Load()
		})),
		mpb.BarRemoveOnComplete(),
	)
}

// success prints results above the live bars without redirecting piped stdout.
func (p *transferProgress) success(format string, args ...any) {
	if p.overall != nil {
		p.overall.Increment()
	}

	if p.progress != nil && flags.DetectFileTTY(os.Stdout) {
		_, _ = fmt.Fprintf(p.progress, format, args...)

		return
	}

	fmt.Printf(format, args...)
}

// stop clears the map header and any incomplete counters before logging errors.
func (p *transferProgress) stop() {
	if p.progress == nil {
		return
	}

	if p.header != nil {
		p.header.Abort(true)
	}

	if p.overall != nil {
		p.overall.Abort(true)
	}

	p.progress.Wait()

	p.progress = nil
}

// logTransfer throttles each active stream separately.
func (p *transferProgress) logTransfer(e mapstore.ProgressEvent) {
	log.Trace().
		Str("map", e.Map).
		Str("layer", e.Layer).
		Str("state", e.State).
		Int64("bytes", e.Bytes).
		Int64("total", e.Total).
		Msg("Layer transfer")

	if e.State == "completed" || e.State == "failed" {
		delete(p.last, e.Layer)
	}

	if e.State == "started" ||
		(e.State == "progress" && time.Since(p.last[e.Layer]) >= 10*time.Second) {
		p.last[e.Layer] = time.Now()

		log.Info().
			Str("map", e.Map).
			Str("layer", e.Layer).
			Int64("bytes", e.Bytes).
			Int64("total", e.Total).
			Msg("Transferring layer")
	}
}

// report renders a terminal bar for each transferred layer.
func (p *transferProgress) report(e mapstore.ProgressEvent) {
	if p.last != nil {
		p.logTransfer(e)

		return
	}

	label := e.Layer
	if p.header == nil {
		label = e.Map + "/" + e.Layer
	}

	layer := p.layers[label]

	if layer == nil && (e.State == "queued" || e.State == "started") {
		layer = p.add(label, e.Total)
	}

	if layer == nil {
		return
	}

	switch e.State {
	case "started":
		layer.last = time.Now()
		layer.started.Store(true)

	case "progress":
		if e.Bytes < e.Total {
			layer.bar.EwmaSetCurrent(e.Bytes, time.Since(layer.last))

			layer.last = time.Now()
		}

	case "completed", "skipped", "failed":
		if e.State == "completed" {
			layer.bar.EwmaSetCurrent(e.Total, time.Since(layer.last))
		} else {
			layer.bar.Abort(true)
		}

		delete(p.layers, label)

		if len(p.layers) == 0 && p.header == nil {
			p.stop()
		}
	}
}

// transferStyle matches the tile and page counters.
func transferStyle() mpb.BarFillerBuilder {
	return mpb.BarStyle().
		Lbound("[").
		Filler("#").
		Tip("#").
		Padding("-").
		Rbound("]")
}

// init prepares the shared display on first use.
func (p *transferProgress) init() {
	width, _ := flags.DetectTerminalSize()
	if width < 40 {
		width = 80
	}

	p.progress = mpb.New(
		mpb.WithOutput(os.Stderr),
		mpb.WithWidth(min(width, 120)),
		mpb.WithRefreshRate(250*time.Millisecond),
	)
	p.layers = make(map[string]*transferBar)
}

// add registers a single layer with its own speed and completion state.
func (p *transferProgress) add(label string, total int64) *transferBar {
	if p.progress == nil {
		p.init()
	}

	layer := &transferBar{}
	layer.bar = p.progress.New(
		total,
		transferStyle(),
		mpb.PrependDecorators(decor.Any(func(decor.Statistics) string {
			if !layer.started.Load() {
				return label + " (queued)"
			}

			return label
		}, decor.WCSyncSpaceR)),
		mpb.AppendDecorators(
			decor.NewPercentage(" %.1f"),
			decor.EwmaSpeed(decor.SizeB1024(0), " %.1f ", 2.0),
		),
		mpb.BarRemoveOnComplete(),
	)
	p.layers[label] = layer

	return layer
}

// report receives ordered completions, so concurrent workers never race the terminal.
func (p *countProgress) report(group, label string, done, total int) {
	if !p.interactive {
		if p.group != group || time.Since(p.last) >= 10*time.Second {
			p.group = group
			p.last = time.Now()

			log.Info().
				Int("done", done).
				Int("total", total).
				Msg(label)
		}

		return
	}

	if done == 0 {
		width, _ := flags.DetectTerminalSize()
		if width < 40 {
			width = 80
		}

		p.progress = mpb.New(
			mpb.WithOutput(os.Stderr),
			mpb.WithWidth(min(width, 120)),
			mpb.WithRefreshRate(150*time.Millisecond),
		)
		p.bar = p.progress.New(
			int64(total),
			transferStyle(),
			mpb.PrependDecorators(decor.Name(label+" ")),
			mpb.AppendDecorators(
				decor.CountersNoUnit(" %d/%d"),
				decor.NewPercentage(" %.1f"),
			),
			mpb.BarRemoveOnComplete(),
		)

		return
	}

	p.bar.SetCurrent(int64(done))

	if done == total {
		p.progress.Wait()

		p.bar = nil
	}
}

// stop unblocks the renderer after a request or encoding failure.
func (p *countProgress) stop() {
	if p.bar != nil {
		p.bar.Abort(true)
		p.progress.Wait()

		p.bar = nil
	}
}

// mapStep identifies the current map before potentially slow metadata requests.
func mapStep(message, name string, current, total int) {
	log.Info().
		Str("map", name).
		Int("current", current).
		Int("total", total).
		Msg(message)
}
