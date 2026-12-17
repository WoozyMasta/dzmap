// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package cli dispatches dzmap commands and configures shared parser features.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/woozymasta/dzmap/internal/logger"
	"github.com/woozymasta/dzmap/internal/registry"
	"github.com/woozymasta/dzmap/internal/version"
	"github.com/woozymasta/dzmap/mapstore"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/woozymasta/flags"
)

// parserOptions shares built-in commands, environment defaults and strict parsing across tools.
const parserOptions = flags.HelpFlag |
	flags.VersionFlag |
	flags.HelpCommand |
	flags.VersionCommand |
	flags.CompletionCommand |
	flags.DocsCommand |
	flags.EnvProvisioning |
	flags.DotEnv |
	flags.DotEnvFlags |
	flags.StrictCommands |
	flags.StrictPositionalArgs |
	flags.ShowRepeatableInHelp |
	flags.AutoShowChoiceListInHelp |
	flags.DetectShellEnvStyle |
	flags.PrintErrors

// runner identifies application commands dispatched after the parser handles its built-ins.
type runner interface {
	run(*options) int
}

// commands declares the public subcommands in help order.
type commands struct { // betteralign:ignore
	options

	Serve  serverCommand `command:"serve"  description:"Serve local maps and install requested maps on demand"`
	List   listCommand   `command:"list"   description:"List local and published maps or inspect a specific map" alias:"ls"`
	Pull   pullCommand   `command:"pull"   description:"Install selected maps or all maps from the registry"`
	Remove removeCommand `command:"remove" description:"Remove named local maps after confirmation" alias:"rm"`
	Check  checkCommand  `command:"check"  description:"Compare configured maps with local and published builds without downloading layers"`
	Crawl  crawlCommand  `command:"crawl"  description:"Refresh map sources and calibrate matching coordinates"`
	Build  buildCommand  `command:"build"  description:"Build selected maps or all enabled maps into the local store"`
	Push   pushCommand   `command:"push"   description:"Publish selected maps or all complete local maps"`
}

// options registers shared settings once at the root of the command tree.
type options struct { // betteralign:ignore
	Offline   bool            `short:"o" long:"offline" description:"Block outbound network requests"`
	Sources   sourceOptions   `group:"Sources (build, check, crawl)"`
	Cache     cacheOptions    `group:"Local storage"`
	Registry  registryOptions `group:"Registry"`
	Selection layerOptions    `group:"Layer selection (pull, serve)"`
	Logger    logger.Options  `group:"Logging" namespace:"log" env-namespace:"LOG"`
}

// sourceOptions controls the catalog used by build, check and crawl.
type sourceOptions struct {
	Config string `short:"c" long:"config" completion:"file" default:"config.yaml" description:"Read map sources from a YAML or JSON file"`
}

// Run parses the command line and returns the selected command's exit status.
func Run(args []string) int {
	if len(args) == 0 {
		args = []string{"--help"}
	}

	var app commands

	parser, err := newParser(&app)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	if _, err := parser.ParseArgs(args); err != nil {
		flagErr, ok := errors.AsType[*flags.Error](err)
		if !ok {
			return 1
		}

		if flagErr.Type == flags.ErrHelp || flagErr.Type == flags.ErrVersion {
			return 0
		}

		return 2
	}

	// The parser executes its built-ins during ParseArgs.
	if parser.Active == nil {
		return 0
	}

	cmd, ok := parser.Active.Data().(runner)
	if !ok {
		return 0
	}

	// Previews must never create or truncate a log file.
	if app.Crawl.DryRun {
		app.Logger.Output = "stderr"
	}

	if err := logger.Setup(app.Logger); err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	if app.Offline && (cmd == &app.Crawl || cmd == &app.Push || cmd == &app.Pull) {
		return commandError(fmt.Errorf(
			"%s requires network access in this configuration",
			parser.Active.Name,
		))
	}

	if cmd != &app.Crawl {
		app.Cache.CacheDir, err = mapstore.CacheDir(app.Cache.CacheDir)
		if err != nil {
			return commandError(err)
		}

		log.Debug().
			Str("directory", app.Cache.CacheDir).
			Msg("Using local OCI store")
	}

	start := time.Now()

	log.Debug().
		Str("command", parser.Active.Name).
		Msg("Starting command")

	code := cmd.run(&app.options)

	log.Debug().
		Str("command", parser.Active.Name).
		Int("exit_code", code).
		Int64("duration_ms", time.Since(start).Milliseconds()).
		Msg("Command finished")

	return code
}

// commandContext lets long-running commands finish cleanup on interrupt or termination.
func commandContext() (context.Context, context.CancelFunc) {
	ctx := log.Logger.WithContext(context.Background())
	if zerolog.GlobalLevel() <= zerolog.DebugLevel {
		ctx = registry.WithObserver(ctx, mapObserver{log.Logger})
	}

	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// defaultEnvFile keeps local errors visible and skips unreadable service settings.
func defaultEnvFile(system string) string {
	if _, err := os.Stat(".env"); !errors.Is(err, os.ErrNotExist) {
		return ".env"
	}

	file, err := os.Open(system)
	if err != nil {
		return ".env"
	}

	_ = file.Close()

	return system
}

// newParser configures help, completion, documentation and release metadata.
func newParser(cmd *commands) (*flags.Parser, error) {
	parser := flags.NewParser(cmd, parserOptions)
	parser.Name = "dzmap"
	parser.NamespaceDelimiter = "-"
	parser.SetEnvPrefix("DZMAP")

	if runtime.GOOS != "windows" {
		parser.SetDotEnvFile(defaultEnvFile("/etc/dzmap/.env"))
	}

	parser.SetHelpFlagRenderStyle(flags.RenderStylePOSIX)
	parser.SetLongDescription("Build, install and serve DayZ maps with a browser viewer, WebP tiles and GeoJSON.")
	parser.SetVersion(version.Version)
	parser.SetVersionCommit(version.Commit)
	parser.SetVersionURL(version.URL)
	parser.SetVersionLicense("MIT")

	if built, err := time.Parse(time.RFC3339, version.BuildTime); err == nil {
		parser.SetVersionTime(built)
	}

	// A literal default would override each installed map's saved source.
	parser.FindOptionByLongName("registry").SetDefaultMask("saved source or " + mapstore.DefaultRegistry)

	if err := parser.EnsureBuiltinDotEnvOptions(); err != nil {
		return nil, fmt.Errorf("register environment options: %w", err)
	}

	if opt := parser.FindOptionByLongName("env-file"); opt != nil {
		opt.SetValueName("")
		opt.SetDescription("Load environment variables from this file")
	}

	if err := parser.EnsureBuiltinCommands(); err != nil {
		return nil, fmt.Errorf("register built-in commands: %w", err)
	}

	if err := parser.SetCommandExamples(cmd.examples()); err != nil {
		return nil, fmt.Errorf("configure CLI examples: %w", err)
	}

	return parser, nil
}

// interactive limits progress bars to terminals with informational text logs.
func (opts *options) interactive() bool {
	return opts.Logger.Format == logger.TextFormat &&
		opts.Logger.Output == "stderr" &&
		opts.Logger.Level == "info" &&
		flags.DetectFileTTY(os.Stderr)
}

// commandError reports an operational failure through the configured logger.
func commandError(err error) int {
	log.Error().
		Err(err).
		Msg("Command failed")

	return 1
}

// usageError reports a selection error before any transfers start.
func usageError(err error) int {
	fmt.Fprintln(os.Stderr, err)

	return 2
}
