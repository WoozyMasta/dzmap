// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore

import (
	"errors"
	"fmt"
	"os"
)

// ErrTileNotFound indicates that the layer or coordinate was not installed.
// It matches os.ErrNotExist and permits fallback to another raster layer.
var ErrTileNotFound = fmt.Errorf("tile unavailable: %w", os.ErrNotExist)

// ErrInvalidRecord means a cached map record cannot identify a valid installation.
// Pull from an explicit source to replace it after a successful download.
var ErrInvalidRecord = errors.New("invalid map record")

// ErrMapChanged prevents a stale selection from uninstalling a newer revision.
var ErrMapChanged = errors.New("installed map has changed")
