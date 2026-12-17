// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package processor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// errRetriesExhausted marks only transient failures that have already been retried.
var errRetriesExhausted = errors.New("source retries exhausted")

// sourceCooldown prevents new tile requests while a provider is rate limiting a layer.
type sourceCooldown struct {
	until time.Time  // Earliest allowed request before per-worker jitter.
	mu    sync.Mutex // Protects until.
}

// OpenSource opens a standalone HTTP input with bounded retries.
func OpenSource(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	var cooldown sourceCooldown

	return cooldown.open(ctx, client, url)
}

// open retries the failed input without restarting the archive writer.
func (c *sourceCooldown) open(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	var delay time.Duration

	for attempt := 0; ; attempt++ {
		if err := c.wait(ctx, delay); err != nil {
			return nil, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}

		delay = 250 * time.Millisecond << (2 * attempt)

		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil || !temporary(err) {
				return nil, err
			}

			if attempt >= 2 {
				return nil, fmt.Errorf("%w: %w", errRetriesExhausted, err)
			}
		} else {
			if resp.StatusCode == http.StatusOK {
				return resp.Body, nil
			}

			_ = resp.Body.Close()

			if resp.StatusCode == http.StatusNotFound {
				return nil, fmt.Errorf("HTTP 404: %w", os.ErrNotExist)
			}

			if !retryStatus(resp.StatusCode) {
				return nil, fmt.Errorf("HTTP status %d", resp.StatusCode)
			}

			if attempt >= 2 {
				return nil, fmt.Errorf("%w: HTTP status %d", errRetriesExhausted, resp.StatusCode)
			}

			delay = max(delay, retryAfter(resp))
			if resp.StatusCode == http.StatusTooManyRequests {
				c.pause(delay)
			}
		}

		event := log.Ctx(ctx).Debug().
			Str("host", req.URL.Hostname()).
			Int("next_attempt", attempt+2).
			Int64("delay_ms", delay.Milliseconds())

		if resp != nil {
			event.Int("status", resp.StatusCode)
		}

		event.Msg("Retrying source request")
	}
}

// retryAfter accepts both delay seconds and an HTTP date.
func retryAfter(resp *http.Response) time.Duration {
	value := resp.Header.Get("Retry-After")
	if value == "" {
		return 0
	}

	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}

	if until, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(until))
	}

	return 0
}

// pause shares the longest active cooldown across the layer.
func (c *sourceCooldown) pause(delay time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if until := time.Now().Add(delay); until.After(c.until) {
		c.until = until
	}
}

// wait rechecks the deadline in case another worker received a longer Retry-After.
func (c *sourceCooldown) wait(ctx context.Context, delay time.Duration) error {
	until := time.Now().Add(delay)

	for {
		c.mu.Lock()

		if c.until.After(until) {
			until = c.until
		}

		c.mu.Unlock()

		delay = time.Until(until)
		if delay <= 0 {
			return ctx.Err()
		}

		jitter := rand.N(min(delay/4, 2*time.Second) + 1) //nolint:gosec // Retry scheduling only.

		select {
		case <-ctx.Done():
			return ctx.Err()

		case <-time.After(time.Until(until.Add(jitter))):
		}
	}
}

// temporary recognizes a timeout or interrupted response before any payload was consumed.
func temporary(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF)
}

// retryStatus limits automatic retries to transient failures on idempotent reads.
func retryStatus(status int) bool {
	switch status {
	case
		http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true

	default:
		return false
	}
}
