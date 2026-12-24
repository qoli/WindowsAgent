// Package actionprojection owns the shared event subscription and readiness
// contract of the two local Action projections.
package actionprojection

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

type Source interface {
	Health(context.Context) error
	LastSequence(context.Context) (uint64, error)
	Replay(context.Context, uint64, int) ([]eventstream.Event, uint64, uint64, error)
	ReplayStream(context.Context, uint64, int, string) ([]eventstream.Event, uint64, uint64, error)
	PendingActions(context.Context, string) ([]string, error)
	LookupAction(context.Context, string) (*eventstream.ActionEvents, error)
	Subscribe(context.Context, uint64, func(), func(eventstream.Event) error) error
}

type Consumer struct {
	source     Source
	apply      func(eventstream.Event) error
	connection func(bool, uint64)
	logger     *slog.Logger
	name       string

	mu                 sync.Mutex
	connected          bool
	cursor             uint64
	rejected           uint64
	addressUnavailable bool
	lastPaint          time.Time
}

func New(source Source, apply func(eventstream.Event) error, connection func(bool, uint64), logger *slog.Logger, name string) *Consumer {
	return &Consumer{source: source, apply: apply, connection: connection, logger: logger, name: name}
}

// Reconstruct and Follow have a single writer. A rejected record is a
// deterministic projection failure. Preserve the last accepted cursor and
// stay available for diagnosis instead of replaying or skipping that record.
func (c *Consumer) Reconstruct(ctx context.Context, minimum uint64) error {
	if err := c.source.Health(ctx); err != nil {
		return fmt.Errorf("require event service: %w", err)
	}
	after, tail, pending, err := c.startupWindow(ctx, minimum)
	if err != nil {
		return fmt.Errorf("read projection window: %w", err)
	}
	if after > minimum {
		if err := c.restoreSequences(ctx, minimum, after, tail, pending); err != nil {
			return fmt.Errorf("restore Action Sequence context: %w", err)
		}
		if c.Rejected() {
			return nil
		}
	}
	c.setCursor(after)
	for _, event := range tail {
		if err := c.accept(event); err != nil {
			return nil
		}
	}
	return nil
}

func (c *Consumer) accept(event eventstream.Event) error {
	if err := c.apply(event); err != nil {
		c.mu.Lock()
		c.rejected = event.Sequence
		c.connected = false
		c.mu.Unlock()
		c.logger.Error(c.name+"_event_rejected", "sequence", event.Sequence, "after_cursor", c.cursor, "error", err)
		return err
	}
	c.setCursor(event.Sequence)
	return nil
}

func (c *Consumer) setCursor(cursor uint64) {
	c.mu.Lock()
	c.cursor = cursor
	c.mu.Unlock()
}

func (c *Consumer) setConnection(connected bool) {
	c.mu.Lock()
	c.connected = connected
	cursor := c.cursor
	c.mu.Unlock()
	if c.connection != nil {
		c.connection(connected, cursor)
	}
}

func (c *Consumer) Rejected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rejected != 0
}

// Follow calls notify for newly applied live events only, never during replay.
func (c *Consumer) Follow(ctx context.Context, delay time.Duration, notify func(eventstream.Event)) {
	retries := 0
	for ctx.Err() == nil && !c.Rejected() {
		err := c.source.Subscribe(ctx, c.cursor, func() {
			c.setConnection(true)
			if retries > 0 {
				c.logger.Info(c.name+"_stream_reconnected", "after_cursor", c.cursor, "retry_count", retries)
			}
		}, func(event eventstream.Event) error {
			if err := c.accept(event); err != nil {
				return err
			}
			retries = 0
			if notify != nil {
				notify(event)
			}
			return nil
		})
		c.setConnection(false)
		if ctx.Err() != nil || c.Rejected() {
			return
		}
		retries++
		if retries == 1 || retries%30 == 0 {
			c.logger.Warn(c.name+"_stream_disconnected", "error", err, "after_cursor", c.cursor, "retry_count", retries, "retry_in_ms", delay.Milliseconds())
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
