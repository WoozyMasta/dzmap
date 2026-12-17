// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Command dzmap maintains map sources, builds the cache and serves the viewer.
package main

import (
	"os"

	"github.com/woozymasta/dzmap/internal/cli"
)

// main forwards the selected command's exit status.
func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
