// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package cli

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// TestListenerOptions validates addresses and ports before opening a listener.
func TestListenerOptions(t *testing.T) {
	t.Chdir(t.TempDir())

	t.Setenv("DZMAP_CONFIG", "builder-only.yaml")
	t.Setenv("DZMAP_ADDR", "::1")
	t.Setenv("DZMAP_PORT", "08080")
	t.Setenv("LISTEN_PORT", "invalid")

	optsRoot, err := parseCommand("serve", nil)
	if err != nil {
		t.Fatal(err)
	}

	opts := &optsRoot.Serve

	if opts.NoManage || opts.Addr != "::1" || opts.Port != 8080 {
		t.Fatalf("unexpected listener options: %+v", opts)
	}

	for _, arg := range []string{
		"--port=0", "--port=65536", "--port=-1", "--addr= ",
		"--header-timeout=1s", "--auto-update=false",
	} {
		if _, err := parseCommand("serve", []string{arg}); err == nil {
			t.Errorf("accepted %q", arg)
		}
	}

	t.Setenv("DZMAP_PORT", "65536")

	if _, err := parseCommand("serve", nil); err == nil {
		t.Fatal("accepted invalid port from the environment")
	}
}

// TestShutdown lets an active request finish after the listener stops accepting new work.
func TestShutdown(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	var lc net.ListenConfig

	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	closing := make(chan struct{})
	srv := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			stop()

			select {
			case <-closing:
				_, _ = io.WriteString(w, "tile")

			case <-r.Context().Done():
			}
		}),
	}
	srv.RegisterOnShutdown(func() { close(closing) })

	done := make(chan error, 1)
	go func() { done <- serve(ctx, srv, listener) }()

	req, err := http.NewRequestWithContext(
		t.Context(), http.MethodGet, "http://"+listener.Addr().String(), nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Timeout: 5 * time.Second}

	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(res.Body)
	if err != nil || string(body) != "tile" {
		t.Fatalf("interrupted response %q: %v", body, err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
