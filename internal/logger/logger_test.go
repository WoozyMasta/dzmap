// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025-2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package logger

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// TestParseLevelSupportsOff checks that off disables every log level.
func TestParseLevelSupportsOff(t *testing.T) {
	t.Parallel()

	level, err := parseLevel("off")
	if err != nil {
		t.Fatalf("parseLevel() error = %v", err)
	}

	if level != zerolog.Disabled {
		t.Fatalf("parseLevel() = %v, want off", level)
	}
}

// TestResolveTimestampFormat distinguishes omitted timestamps from epoch values.
func TestResolveTimestampFormat(t *testing.T) {
	t.Parallel()

	if format, enabled := resolveTimestampFormat("none"); format != "" || enabled {
		t.Fatalf("resolveTimestampFormat(none) = %q, %v", format, enabled)
	}

	if format, enabled := resolveTimestampFormat("unixms"); format != zerolog.TimeFormatUnixMs || !enabled {
		t.Fatalf("resolveTimestampFormat(unixms) = %q, %v", format, enabled)
	}
}

// TestOpenOutputCanTruncateFile checks explicit log replacement.
func TestOpenOutputCanTruncateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dzmap.log")
	if err := os.WriteFile(path, []byte("old content"), 0o600); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}

	writer, err := openOutput(path, true)
	if err != nil {
		t.Fatalf("openOutput() error = %v", err)
	}

	file, ok := writer.(*os.File)
	if !ok {
		t.Fatalf("openOutput() returned %T, want *os.File", writer)
	}

	defer func() { _ = file.Close() }()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}

	if len(data) != 0 {
		t.Fatalf("openOutput() did not truncate file: %q", data)
	}
}

// TestOpenOutputRejectsStdout reserves stdout for command results.
func TestOpenOutputRejectsStdout(t *testing.T) {
	t.Parallel()

	if _, err := openOutput("stdout", false); err == nil {
		t.Fatal("openOutput(stdout) accepted a log sink that can corrupt command output")
	}
}

// TestFormatConsoleErrorUnquotesEscapedWindowsPath keeps path separators readable.
func TestFormatConsoleErrorUnquotesEscapedWindowsPath(t *testing.T) {
	raw := `read map "maps\utes\locations.geojson":`

	if got := formatConsoleError(strconv.Quote(raw)); got != raw {
		t.Fatalf("formatConsoleError() = %q, want %q", got, raw)
	}
}

// TestFormatConsoleErrorEscapesControlCharacters keeps each event on one line.
func TestFormatConsoleErrorEscapesControlCharacters(t *testing.T) {
	if got := formatConsoleError(strconv.Quote("line one\nline two")); got != `line one\nline two` {
		t.Fatalf("formatConsoleError() = %q, want %q", got, `line one\nline two`)
	}
}

// TestSetupTextFormatsWindowsErrorsWithoutDoubleEscaping checks the console writer.
func TestSetupTextFormatsWindowsErrorsWithoutDoubleEscaping(t *testing.T) {
	preserveLogger(t)

	var output bytes.Buffer

	if err := SetupWithWriter(Options{
		Format:          TextFormat,
		Level:           Level("error"),
		TimestampFormat: TimestampFormat("none"),
	}, &output); err != nil {
		t.Fatalf("SetupWithWriter() error = %v", err)
	}

	raw := `read map "maps\utes\locations.geojson":`

	log.Error().
		Err(errors.New(raw)).
		Msg("operation failed")

	got := output.String()
	if !strings.Contains(got, raw) {
		t.Fatalf("text log = %q, want unescaped error %q", got, raw)
	}

	if strings.Contains(got, `\"`) || strings.Contains(got, `\\`) {
		t.Fatalf("text log still contains JSON escaping: %q", got)
	}
}

// TestTextUnixTimestamps verifies the event time reaches the console as a number.
func TestTextUnixTimestamps(t *testing.T) {
	preserveLogger(t)
	t.Setenv("NO_COLOR", "1")

	zerolog.TimestampFunc = func() time.Time { return time.UnixMilli(1700000000123) }

	for format, want := range map[TimestampFormat]string{
		"unix":   "1700000000",
		"unixms": "1700000000123",
	} {
		var output bytes.Buffer

		opts := Options{
			Format:          TextFormat,
			Level:           "info",
			TimestampFormat: format,
		}

		if err := SetupWithWriter(opts, &output); err != nil {
			t.Fatal(err)
		}

		log.Info().Msg("test")

		if !strings.HasPrefix(output.String(), want+" ") {
			t.Errorf("%s output = %q, want timestamp %s", format, output.String(), want)
		}
	}
}

// preserveLogger restores process-wide zerolog settings after a serial test.
func preserveLogger(t *testing.T) {
	t.Helper()

	previous, level := log.Logger, zerolog.GlobalLevel()
	format, now := zerolog.TimeFieldFormat, zerolog.TimestampFunc

	t.Cleanup(func() {
		log.Logger = previous
		zerolog.TimeFieldFormat = format
		zerolog.TimestampFunc = now

		zerolog.SetGlobalLevel(level)
	})
}
