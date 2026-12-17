// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

//go:build !precompressed

package assets

import "embed"

// files embeds the uncompressed viewer assets.
//
//go:embed index.html manage.html favicon.ico static/*.css static/*.js
var files embed.FS
