// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import "github.com/woozymasta/flags"

// examples binds help and documentation examples to the registered option fields.
func (cmd *commands) examples() map[string][]*flags.CommandExample {
	return map[string][]*flags.CommandExample{
		"": {
			flags.Example().
				Arg("help").
				Arg("serve"),
			flags.Example().
				Arg("serve"),
		},
		"serve": {
			flags.Example().
				Arg("chernarusplus").Arg("enoch"),
			flags.Example().
				Option(&cmd.Cache.CacheDir, "maps").
				Arg("sakhal"),
			flags.Example().
				Option(&cmd.Offline).
				Option(&cmd.Serve.Addr, "127.0.0.1"),
		},
		"build": {
			flags.Example().
				Arg("sakhal"),
			flags.Example().
				Option(&cmd.Build.Jobs, "4").
				Arg("vanilla"),
			flags.Example().
				Option(&cmd.Sources.Config, "maps.yaml").
				Option(&cmd.Cache.CacheDir, "out"),
		},
		"check": {
			flags.Example(),
			flags.Example().Arg("sakhal"),
			flags.Example().Option(&cmd.Offline).Arg("vanilla"),
		},
		"crawl": {
			flags.Example().
				Option(&cmd.Crawl.DryRun),
			flags.Example().
				Option(&cmd.Sources.Config, "maps.yaml"),
		},
		"push": {
			flags.Example().
				Option(&cmd.Registry.Repository, "registry.example.com/dayz/maps").
				Arg("sakhal"),
		},
		"pull": {
			flags.Example().
				Arg("vanilla"),
			flags.Example().Arg("ghcr.io/example/maps:sakhal"),
			flags.Example().
				Option(&cmd.Selection.Layers, "topographic").
				Arg("chernarusplus"),
		},
		"list": {
			flags.Example(),
			flags.Example().Option(&cmd.Offline).Arg("sakhal"),
		},
		"remove": {
			flags.Example().Arg("sakhal"),
		},
	}
}
