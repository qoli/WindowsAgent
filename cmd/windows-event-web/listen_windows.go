//go:build windows && amd64

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"golang.org/x/sys/windows"

	"github.com/qoli/WindowsAgent/internal/actionprojection"
)

// An adapter can acquire its configured IP after interactive logon. Keep the
// loopback diagnostic listener alive and retry only that exact bind. A port
// conflict, permissions error or any other failure remains terminal.
func listenWeb(ctx context.Context, address string, consumer *actionprojection.Consumer, logger *slog.Logger, listen func(string, string) (net.Listener, error), delay time.Duration) (net.Listener, error) {
	var count uint64
	var first, last, reported time.Time
	summary := func(outcome string) {
		logger.Warn("event_web_address_summary", "listen", address, "occurrences", count, "first_at", first, "last_at", last, "outcome", outcome)
	}
	outcome := "stopped"
	defer func() {
		if count != 0 {
			summary(outcome)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// A wildcard with "tcp" can also accept IPv6 on a dual-stack host.
		listener, err := listen("tcp4", address)
		if err == nil {
			consumer.SetAddressUnavailable(false)
			outcome = "listening"
			return listener, nil
		}
		if !errors.Is(err, windows.WSAEADDRNOTAVAIL) {
			outcome = "failed"
			return nil, err
		}
		count++
		last = time.Now().UTC()
		if count == 1 {
			consumer.SetAddressUnavailable(true)
			first, reported = last, last
			logger.Warn("event_web_address_unavailable", "listen", address, "error", err, "retry_in_ms", delay.Milliseconds())
		} else if last.Sub(reported) >= time.Minute {
			summary("waiting")
			reported = last
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
