package companion

import (
	"context"
	"errors"
	"log"
	"net"
	"time"
)

// Resident serves successive Harness connections in the same Windows login.
// Each wake permits just one dial to the address fixed at startup. No bind,
// discovery broadcast, idle network traffic, account export or automatic replay.
func (s *Server) Resident(ctx context.Context, peer, ready string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return s.resident(ctx, peer, ready, func(pin string) (<-chan struct{}, error) {
		return watchSignals(ctx, pin, cancel)
	})
}

func (s *Server) resident(ctx context.Context, peer, ready string, watch func(string) (<-chan struct{}, error)) error {
	a, err := privateAddress(peer)
	if err != nil || a.Port() < 1024 || !a.Addr().Is4() {
		return errors.New("expected a fixed private IPv4 receiver with an unprivileged port")
	}
	cfg, pin, err := sessionTLS(a, 365*24*time.Hour)
	if err != nil {
		return err
	}
	wake, err := watch(pin)
	if err != nil {
		return err
	}
	cleanup, err := publish(ready, Object{"address": peer, "reverse": true, "resident": true, "certificateSha256": pin, "bundleSha256": s.Digest})
	if err != nil {
		return err
	}
	defer cleanup()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-wake:
			if !ok {
				return errors.New("resident signal source ended")
			}
		}
		conn, err := dialer.DialContext(ctx, "tcp4", peer)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Print("COMPANION_RECEIVER_UNAVAILABLE")
			continue
		}
		ln := &singleConn{Conn: conn, done: make(chan struct{})}
		if err := s.serve(ctx, ln, cfg, true); err != nil {
			return err
		}
	}
}
