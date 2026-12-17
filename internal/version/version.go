// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

// Package version holds optional linker overrides for Go build information.
package version

var (
	// Version is the release tag.
	Version = "dev"

	// Commit identifies the source revision.
	Commit string

	// BuildTime is the UTC build timestamp in RFC 3339 format.
	BuildTime string

	// URL points to the source repository.
	URL = "https://github.com/woozymasta/dzmap"
)
