// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// TestRun keeps informational and invalid invocations out of the application.
func TestRun(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_LOG_OUTPUT", "unused.log")

	for _, tc := range []struct {
		args []string // command line without the program name
		want int      // expected process status
	}{
		{args: nil, want: 0},
		{args: []string{"build", "--help"}, want: 0},
		{args: []string{"build", "--jobs=0"}, want: 2},
		{args: []string{"check", "--help"}, want: 0},
		{args: []string{"crawl", "--help"}, want: 0},
		{args: []string{"serve", "--port=0"}, want: 2},

		{args: []string{"--help"}, want: 0},
		{args: []string{"--version"}, want: 0},
		{args: []string{"help"}, want: 0},
		{args: []string{"version", "--short"}, want: 0},
		{args: []string{"--unknown"}, want: 2},
		{args: []string{"unexpected"}, want: 2},
		{args: []string{"--", "unexpected"}, want: 2},
	} {
		if got := Run(tc.args); got != tc.want {
			t.Errorf("Run(%q) = %d, want %d", tc.args, got, tc.want)
		}
	}

	if _, err := os.Stat("unused.log"); !os.IsNotExist(err) {
		t.Fatalf("unexpected log file for built-in or invalid command: %v", err)
	}
}

// TestCommandExamples requires examples for every dzmap command in help and CLI.md.
func TestCommandExamples(t *testing.T) {
	parser, err := newParser(&commands{})
	if err != nil {
		t.Fatal(err)
	}

	for _, cmd := range parser.Commands() {
		if _, ok := cmd.Data().(runner); !ok {
			continue
		}

		if len(cmd.Examples()) == 0 {
			t.Errorf("missing usage example for %s", cmd.Name)
		}
	}
}

// TestOptionDefaults checks the CLI contract without a catalog or installed maps.
func TestOptionDefaults(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, key := range []string{
		"DZMAP_LAYERS", "DZMAP_CONFIG", "DZMAP_REGISTRY", "DZMAP_JOBS",
	} {
		t.Setenv(key, "")

		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	app, err := parseCommand("build", nil)
	if err != nil {
		t.Fatal(err)
	}

	if app.Build.Jobs != 8 ||
		app.Sources.Config != "config.yaml" ||
		app.Selection.Layers != "auto" ||
		app.Registry.Repository != "" {
		t.Fatal("unexpected build or map source defaults")
	}
}

// TestSharedOptions accepts the same settings on either side of the command.
func TestSharedOptions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_CONFIG", "env.yaml")
	t.Setenv("DZMAP_LOG_LEVEL", "warn")

	shared := []string{
		"-c", "catalog.yaml",
		"-L", "debug",
		"-r", "example.com/maps",
		"-d", "cache",
		"-o",
	}
	for _, args := range [][]string{
		append(shared, "build", "sakhal"),
		slices.Concat([]string{"build"}, shared, []string{"sakhal"}),
	} {
		var app commands

		parser, err := newParser(&app)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := parser.ParseArgs(args); err != nil {
			t.Fatal(err)
		}

		if app.Sources.Config != "catalog.yaml" ||
			app.Logger.Level != "debug" ||
			app.Cache.CacheDir != "cache" || !app.Offline ||
			app.Registry.Repository != "example.com/maps" ||
			!slices.Equal(app.Build.Args.Names, []string{"sakhal"}) {
			t.Fatalf("unexpected settings for %q", args)
		}
	}
}

// TestCatalogScope checks paths only when the command reads the source catalog.
func TestCatalogScope(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_CONFIG", "missing.yaml")
	t.Setenv("DZMAP_LOG_OUTPUT", "stderr")
	t.Setenv("DZMAP_REGISTRY_AUTH", "missing-auth.json")

	if code := Run([]string{"ls", "--offline", "--cache-dir=cache"}); code != 0 {
		t.Fatalf("list with unused source paths exited with %d", code)
	}

	for _, path := range []string{".", "missing.yaml"} {
		if code := Run([]string{"--config", path, "build", "--force"}); code != 1 {
			t.Errorf("build with catalog %q exited with %d", path, code)
		}
	}
}

// TestPreviewLogging ensures that even a failed preview leaves log files untouched.
func TestPreviewLogging(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_LOG_OUTPUT", "preview.log")

	for _, args := range [][]string{
		{"--log-truncate", "crawl", "--dry-run", "--config=missing.yaml"},
	} {
		if code := Run(args); code != 1 {
			t.Fatalf("expected a missing input error for %q, got status %d", args, code)
		}

		if _, err := os.Stat("preview.log"); !os.IsNotExist(err) {
			t.Fatalf("unexpected log file after %q: %v", args, err)
		}
	}
}

// TestCrawlOptions keeps writes as the default and binds dry-run to the crawl command.
func TestCrawlOptions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DZMAP_DRY_RUN", "true")
	t.Setenv("DZMAP_CONFIG", "catalog.yaml")

	opts, err := parseCommand("crawl", nil)
	if err != nil {
		t.Fatal(err)
	}

	if opts.Crawl.DryRun || opts.Sources.Config != "catalog.yaml" {
		t.Fatalf("unexpected defaults: %+v", opts.Crawl)
	}

	opts, err = parseCommand("crawl", []string{"-n", "-c", "custom.json"})
	if err != nil {
		t.Fatal(err)
	}

	if !opts.Crawl.DryRun || opts.Sources.Config != "custom.json" {
		t.Fatalf("unexpected preview options: %+v", opts.Crawl)
	}
}

// TestExplicitActions prevents persistent settings from changing the scope of a command.
func TestExplicitActions(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, key := range []string{
		"ALL", "FORCE", "PLAIN_HTTP", "REMOTE", "DRY_RUN", "LOG_FILE_TRUNCATE",
	} {
		t.Setenv("DZMAP_"+key, "true")
	}

	for _, cmd := range []string{
		"build", "check", "push", "pull", "list", "remove", "crawl",
	} {
		c, err := parseCommand(cmd, nil)
		if err != nil {
			t.Fatal(err)
		}

		if c.Build.Force ||
			c.Logger.FileTruncate ||
			c.Crawl.DryRun ||
			c.Registry.PlainHTTP {
			t.Fatalf("environment enabled a one-shot flag for %s", cmd)
		}
	}

	if _, err := parseCommand("push", []string{"--dry-run"}); err == nil {
		t.Fatal("push accepted an unsupported preview")
	}

	for _, name := range []string{"ls", "rm"} {
		if _, err := parseCommand(name, []string{"sakhal"}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDefaultEnvFile checks that a local file takes precedence over service settings.
func TestDefaultEnvFile(t *testing.T) {
	t.Chdir(t.TempDir())

	const system = "system.env"

	if got := defaultEnvFile(system); got != ".env" {
		t.Fatalf("missing system file: got %q", got)
	}

	for _, path := range []string{system, ".env"} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		if got := defaultEnvFile(system); got != path {
			t.Fatalf("got %q, want %q", got, path)
		}
	}
}

// TestEnvFiles checks automatic keys and precedence without running an application.
func TestEnvFiles(t *testing.T) {
	t.Chdir(t.TempDir())

	for path, value := range map[string]string{".env": "3", "other.env": "4"} {
		if err := os.WriteFile(path, []byte("DZMAP_JOBS="+value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		args []string // CLI arguments for the shared parser.
		env  string   // Initial process value, empty when unset.
		want int      // Value selected by the parser.
	}{
		{want: 3},
		{args: []string{"--env-file", "other.env"}, want: 4},
		{args: []string{"--no-env"}, want: 8},
		{args: []string{"--no-env"}, env: "5", want: 5},
		{env: "5", want: 5},
		{args: []string{"--env-override"}, env: "5", want: 3},
		{args: []string{"--env-override", "--jobs=6"}, env: "5", want: 6},
	} {
		// The parser loads dotenv values into the process environment.
		t.Setenv("DZMAP_JOBS", tc.env)

		if tc.env == "" {
			if err := os.Unsetenv("DZMAP_JOBS"); err != nil {
				t.Fatal(err)
			}
		}

		cmd, err := parseCommand("build", tc.args)
		if err != nil {
			t.Fatal(err)
		}

		if cmd.Build.Jobs != tc.want {
			t.Errorf(
				"args %q, env %q: got %d, want %d",
				tc.args, tc.env, cmd.Build.Jobs, tc.want,
			)
		}
	}
}

// TestSourceTrace keeps signed request data out of diagnostics at every log level.
func TestSourceTrace(t *testing.T) {
	previous, level := log.Logger, zerolog.GlobalLevel()

	t.Cleanup(func() {
		log.Logger = previous

		zerolog.SetGlobalLevel(level)
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := sourceClient(false)
	defer client.CloseIdleConnections()

	var output bytes.Buffer

	log.Logger = zerolog.New(&output)

	for _, threshold := range []zerolog.Level{
		zerolog.InfoLevel, zerolog.DebugLevel, zerolog.TraceLevel,
	} {
		zerolog.SetGlobalLevel(threshold)
		output.Reset()

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			server.URL+"/private-path?key=test-query",
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer test-header")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if threshold != zerolog.TraceLevel {
			if output.Len() != 0 {
				t.Fatalf("unexpected request log at %s", threshold)
			}

			continue
		}

		line := output.String()
		if !strings.Contains(line, `"status":204`) ||
			!strings.Contains(line, `"level":"trace"`) {
			t.Fatal("missing HTTP trace fields")
		}

		for _, marker := range []string{"private-path", "test-query", "test-header"} {
			if strings.Contains(line, marker) {
				t.Fatal("request trace included private request data")
			}
		}
	}
}

// TestOfflineSource guards generated tile URLs at the transport boundary.
func TestOfflineSource(t *testing.T) {
	client := sourceClient(true)
	defer client.CloseIdleConnections()

	req, err := http.NewRequestWithContext(
		t.Context(), http.MethodGet, "https://example.invalid/map", http.NoBody,
	)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()

		t.Fatal("unexpected response in offline mode")
	}

	if !strings.Contains(err.Error(), "--offline") {
		t.Fatal(err)
	}
}

// parseCommand exercises the real command tree without running the selected tool.
func parseCommand(name string, args []string) (*commands, error) {
	var opts commands

	parser, err := newParser(&opts)
	if err != nil {
		return nil, err
	}

	_, err = parser.ParseArgs(append([]string{name}, args...))

	return &opts, err
}
