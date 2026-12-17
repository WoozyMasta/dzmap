// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"fmt"

	"github.com/woozymasta/dzmap/internal/config"
	"github.com/woozymasta/dzmap/mapstore"
)

// buildSelection validates the full selection before starting any transfers.
func buildSelection(worlds []config.Map, args []string) ([]config.Map, error) {
	index := make(map[string]int, len(worlds))
	for i := range worlds {
		name := worlds[i].Name
		if _, ok := index[name]; ok || !mapstore.ValidName(name) {
			return nil, fmt.Errorf("invalid or duplicate map name %q", name)
		}

		index[name] = i
	}

	if len(args) == 0 {
		active := make([]config.Map, 0, len(worlds))
		for i := range worlds {
			if !worlds[i].Disabled() {
				active = append(active, worlds[i])
			}
		}

		return active, nil
	}

	names, err := expandMaps(args)
	if err != nil {
		return nil, err
	}

	selected := make([]config.Map, 0, len(names))
	for _, name := range names {
		if i, ok := index[name]; ok {
			if worlds[i].Disabled() {
				return nil, fmt.Errorf("map %q is disabled", name)
			}

			selected = append(selected, worlds[i])
		} else {
			return nil, fmt.Errorf("no configured sources for %q", name)
		}
	}

	return selected, nil
}

// buildMetadata keeps check and build on the same resolved catalog fields.
func buildMetadata(w *config.Map) mapstore.Metadata {
	return mapstore.Metadata{
		Name:      w.Name,
		Index:     w.Index,
		Aliases:   w.Aliases,
		Size:      w.Size,
		Zoom:      w.ZoomLimit,
		ID:        w.ID,
		LayerInfo: w.LayerInfo,
	}
}
