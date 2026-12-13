//go:build windows && amd64

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionprojection"
	"golang.org/x/sys/windows"
)

func TestWebOnlyRetriesUnassignedAddress(t *testing.T) {
	for _, mode := range []string{"available", "conflict", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			consumer := &actionprojection.Consumer{}
			var logs bytes.Buffer
			calls := 0
			listen := func(network, address string) (net.Listener, error) {
				calls++
				if network != "tcp" || address != "127.0.0.1:0" {
					t.Fatal("changed endpoint")
				}
				if mode == "conflict" {
					return nil, windows.WSAEADDRINUSE
				}
				if mode == "cancel" {
					cancel()
				}
				if calls > 1 {
					s := consumer.State()
					if s.Status != "blocked" || s.Reason != "listen_address_unavailable" {
						t.Fatal(s)
					}
				}
				if calls < 4 {
					return nil, fmt.Errorf("bind: %w", windows.WSAEADDRNOTAVAIL)
				}
				return net.Listen(network, address)
			}
			l, err := listenWeb(ctx, "127.0.0.1:0", consumer, slog.New(slog.NewJSONHandler(&logs, nil)), listen, time.Millisecond)
			if l != nil {
				defer l.Close()
			}
			switch mode {
			case "available":
				if err != nil || l == nil || calls != 4 || consumer.State().Reason == "listen_address_unavailable" || strings.Count(logs.String(), "event_web_address_unavailable") != 1 || !strings.Contains(logs.String(), `"occurrences":3`) || !strings.Contains(logs.String(), `"outcome":"listening"`) {
					t.Fatal(calls, err, logs.String())
				}
			case "conflict":
				if !errors.Is(err, windows.WSAEADDRINUSE) || calls != 1 || l != nil {
					t.Fatal(calls, err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) || calls != 1 || l != nil {
					t.Fatal(calls, err)
				}
			}
		})
	}
}
