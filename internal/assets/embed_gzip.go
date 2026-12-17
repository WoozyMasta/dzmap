// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

//go:build precompressed

package assets

import "embed"

// files contains only the gzip files produced by make assets.
//
//go:embed favicon.ico.gz static/*.css.gz static/*.js.gz
var files embed.FS
