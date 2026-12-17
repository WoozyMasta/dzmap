// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package crawler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/woozymasta/dzmap/internal/config"

	"github.com/rs/zerolog/log"
	"go.yaml.in/yaml/v3"
)

// Progress reports catalog discovery (total zero), then completed map pages.
type Progress func(site string, done, total int)

// Update previews or commits a complete catalog refresh. It never writes tiles.
func Update(client *http.Client, path string, dryRun bool, out io.Writer, progress Progress) error {
	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	doc, worlds, err := readDocument(original)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	cfg, err := config.Parse(original)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	if progress == nil {
		progress = func(string, int, int) {}
	}

	feeds, err := discover(client, cfg, progress)
	if err != nil {
		return err
	}

	var report bytes.Buffer

	added, updated := merge(client, worlds, cfg, feeds, &report)

	log.Debug().
		Int("added", added).
		Int("updated", updated).
		Int("total", len(worlds.Content)).
		Bool("dry_run", dryRun).
		Msg("Compared map catalog")

	if added+updated == 0 {
		_, err = fmt.Fprintln(out, "Map sources are up to date.")

		return err
	}

	data, err := encodeDocument(doc, json.Valid(original))
	if err != nil {
		return err
	}

	if _, err := config.Parse(data); err != nil {
		return fmt.Errorf("validate updated configuration: %w", err)
	}

	if dryRun {
		fmt.Fprint(&report, "Dry run: ")
	} else if err := replaceFile(path, original, data); err != nil {
		return err
	}

	fmt.Fprintf(&report, "%d added, %d updated, %d total\n", added, updated, len(worlds.Content))

	_, err = report.WriteTo(out)

	return err
}

// readDocument keeps comments, anchors and literal environment references.
// Loading through the runtime config would expand variables and inject defaults.
func readDocument(data []byte) (*yaml.Node, *yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))

	var doc yaml.Node

	if err := dec.Decode(&doc); err != nil {
		return nil, nil, err
	}

	var extra yaml.Node

	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("expected a single configuration document")
	}

	var fields map[string]any

	if err := doc.Decode(&fields); err != nil {
		return nil, nil, err
	}

	worlds := field(doc.Content[0], "maps")
	if worlds == nil || worlds.Kind != yaml.SequenceNode {
		return nil, nil, errors.New("expected a maps array")
	}

	return &doc, worlds, nil
}

// encodeDocument retains the input format even when the file extension is ambiguous.
func encodeDocument(doc *yaml.Node, asJSON bool) ([]byte, error) {
	var buf bytes.Buffer

	if asJSON {
		var value any

		if err := doc.Decode(&value); err != nil {
			return nil, err
		}

		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")

		if err := enc.Encode(value); err != nil {
			return nil, err
		}
	} else {
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)

		if err := enc.Encode(doc); err != nil {
			return nil, err
		}

		if err := enc.Close(); err != nil {
			return nil, err
		}
	}

	return buf.Bytes(), nil
}

// replaceFile stages the complete result beside the original and checks for concurrent edits.
func replaceFile(path string, original, data []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular configuration file: %s", path)
	}

	file, err := os.CreateTemp(filepath.Dir(path), ".dzmap-*.tmp")
	if err != nil {
		return err
	}

	temp := file.Name()
	defer func() { _ = os.Remove(temp) }()

	if _, err := file.Write(data); err != nil {
		_ = file.Close()

		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	if err := os.Chmod(temp, info.Mode().Perm()); err != nil {
		return err
	}

	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	if !bytes.Equal(current, original) {
		return errors.New("configuration changed during crawl, refusing to overwrite it")
	}

	return os.Rename(temp, path)
}
