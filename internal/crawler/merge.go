// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package crawler

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/woozymasta/dzmap/internal/config"

	"github.com/rs/zerolog/log"
	"go.yaml.in/yaml/v3"
)

// discover only visits the configured catalogs, once per site.
// The provider identifier is local to the config and need not match the discovery adapter.
func discover(client *http.Client, cfg *config.Config, progress Progress) (map[string]catalog, error) {
	loaded := make(map[string]catalog)
	feeds := make(map[string]catalog)

	for _, id := range slices.Sorted(maps.Keys(cfg.Providers)) {
		site := cfg.Providers[id].Catalog
		if site == "" {
			continue
		}

		if loaded[site] == nil {
			progress(site, 0, 0)

			var err error

			switch site {
			case "xam":
				loaded[site], err = xamCatalog(client, progress, calibrationMaps(cfg))

			case "izurvive":
				loaded[site], err = izCatalog(client, progress)

			default:
				return nil, fmt.Errorf("unknown discovery catalog %q", site)
			}

			if err != nil {
				return nil, err
			}
		}

		feeds[id] = loaded[site]
	}

	return feeds, nil
}

// merge refreshes existing entries first.
// Even a disabled name or alias reserves its place
// so that discovery cannot add it back as a new map.
func merge(
	client *http.Client,
	worlds *yaml.Node,
	cfg *config.Config,
	feeds map[string]catalog,
	out *bytes.Buffer,
) (added, updated int) {
	available := make(map[string]string)

	for _, id := range slices.Sorted(maps.Keys(feeds)) {
		for name := range feeds[id] {
			if available[name] == "" || id == cfg.Defaults.Provider {
				available[name] = id
			}
		}
	}

	for i, node := range worlds.Content {
		w := &cfg.Maps[i]
		delete(available, canonical(w.Name))

		for _, alias := range w.Aliases {
			delete(available, canonical(alias))
		}

		if w.Disabled() || w.Pinned || node.Kind != yaml.MappingNode {
			log.Debug().
				Str("map", w.Name).
				Bool("disabled", w.Disabled()).
				Bool("pinned", w.Pinned).
				Msg("Skipping protected map")

			continue
		}

		layers := field(node, "layers")
		changed := refresh(layers, w, feeds, out)

		if calibrateLayers(client, cfg, w, layers, feeds, changed, out) || changed {
			updated++
		}
	}

	for _, name := range slices.Sorted(maps.Keys(available)) {
		id := available[name]
		world := feeds[id][name]
		node := newMap(cfg, name, id, world)

		if node == nil {
			continue
		}

		worlds.Content = append(worlds.Content, node)

		fmt.Fprintf(out, "+ %s (%s, %d m)\n", name, id, world.size)

		added++
	}

	return added, updated
}

// refresh changes only versioned layers with a known provider.
// Explicit files, disabled layers and environment-dependent settings remain under user control.
func refresh(layers *yaml.Node, w *config.Map, feeds map[string]catalog, out *bytes.Buffer) bool {
	if layers == nil || layers.Kind != yaml.MappingNode || layers.Anchor != "" {
		return false
	}

	changed := false

	for i := 0; i < len(layers.Content); i += 2 {
		key, node := layers.Content[i].Value, layers.Content[i+1]
		l := w.Layers[key]

		if l == nil || l.Pinned || l.Version == "" || protected(node) {
			log.Trace().
				Str("map", w.Name).
				Str("layer", key).
				Msg("Skipping unmanaged or protected layer")

			continue
		}

		next, ok := catalogEntry(feeds[l.Provider], w).layers[key]
		if !ok {
			log.Trace().
				Str("map", w.Name).
				Str("layer", key).
				Str("provider", l.Provider).
				Msg("Layer absent from provider catalog")

			continue
		}

		current := release{key: l.Key, version: l.Version}
		if next.ext != "" {
			current.ext = l.Ext
			current.tms = strings.Contains(l.Source, "{tms_y}")
		}

		log.Trace().
			Str("map", w.Name).
			Str("layer", key).
			Str("provider", l.Provider).
			Str("available", next.version).
			Bool("changed", current != next).
			Msg("Compared source release")

		if current == next {
			continue
		}

		applyRelease(node, current, next)
		fmt.Fprintf(
			out, "~ %s.%s (%s) -> %s [%s]\n",
			w.Name, key, l.Provider, next.version, next.key,
		)

		changed = true
	}

	return changed
}

// protected avoids overwriting aliases, anchors and literal environment references.
func protected(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode ||
		node.Anchor != "" ||
		strings.Contains(node.Value, "$") {
		return true
	}

	return slices.ContainsFunc(node.Content, protected)
}

// applyRelease preserves the scalar shorthand when only the version changes.
func applyRelease(node *yaml.Node, old, next release) {
	if node.Kind == yaml.ScalarNode {
		if old.key == next.key && old.ext == next.ext && old.tms == next.tms {
			node.Tag = "!!str"
			node.Style = yaml.DoubleQuotedStyle
			node.Value = next.version

			return
		}

		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
		node.Value = ""
		node.Style = 0
	}

	if old.key != next.key {
		set(node, "key", next.key)
	}

	if old.ext != next.ext {
		set(node, "ext", next.ext)
	}

	if old.tms != next.tms {
		set(node, "tms", strconv.FormatBool(next.tms))
	}

	set(node, "version", next.version)
}

// newMap promotes shared raster settings to the map and writes the exceptions alongside their versions,
// including differently cased location identifiers.
func newMap(cfg *config.Config, name, id string, world entry) *yaml.Node {
	p := cfg.Providers[id]
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	set(node, "name", name)

	if world.size > 0 {
		set(node, "size", strconv.Itoa(world.size))
	}

	if cfg.Defaults.Provider != id {
		set(node, "provider", id)
	}

	base := world.layers["topographic"]
	if base.key == "" {
		base = world.layers["satellite"]
	}

	if base.key != name {
		set(node, "key", base.key)
	}

	if base.ext != p.Ext {
		set(node, "ext", base.ext)
	}

	if base.tms != p.TMS {
		set(node, "tms", strconv.FormatBool(base.tms))
	}

	layers := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	node.Content = append(node.Content, textNode("layers"), layers)

	for _, key := range []string{
		"topographic", "satellite", "locations", "markers", "loot", "tiers",
	} {
		next, ok := world.layers[key]
		if !ok || p.Templates[key] == "" {
			continue
		}

		old := base

		if key != "topographic" && key != "satellite" {
			if len(layers.Content) == 0 {
				return nil
			}

			old.ext = ""
			old.tms = false
		}

		value := textNode("")
		applyRelease(value, old, next)

		layers.Content = append(layers.Content, textNode(key), value)
	}

	if len(layers.Content) == 0 {
		return nil
	}

	return node
}

// field locates a direct mapping value without following aliases into shared data.
func field(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}

	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}

	return nil
}

// textNode creates a YAML string without implicit numeric conversion.
func textNode(s string) *yaml.Node {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: s,
	}
}

// set updates a scalar in place, keeping its comments.
func set(node *yaml.Node, key, value string) {
	dst := field(node, key)
	if dst == nil {
		dst = textNode("")
		node.Content = append(node.Content, textNode(key), dst)
	}

	dst.Value = value

	switch key {
	case "size":
		dst.Tag = "!!int"

	case "tms":
		dst.Tag = "!!bool"

	case "version":
		dst.Tag = "!!str"
		dst.Style = yaml.DoubleQuotedStyle

	default:
		dst.Tag = "!!str"
	}
}
