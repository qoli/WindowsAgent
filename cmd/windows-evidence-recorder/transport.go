package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

type endpoint struct {
	server   *http.Server
	listener net.Listener
}

// An explicitly configured listener is required for this generation. A bind
// or Serve failure must never leave a healthy-looking partial service.
func serve(ctx context.Context, endpoints []endpoint) error {
	results := make(chan error, len(endpoints))
	for _, ep := range endpoints {
		ep.server.BaseContext = func(net.Listener) context.Context { return ctx }
		defer ep.server.Close()
		go func() { results <- ep.server.Serve(ep.listener) }()
	}
	select {
	case err := <-results:
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, ep := range endpoints {
			if err := ep.server.Shutdown(deadline); err != nil {
				return err
			}
		}
		for range endpoints {
			if err := <-results; !errors.Is(err, http.ErrServerClosed) {
				return err
			}
		}
		return nil
	}
}
