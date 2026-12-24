package actionprojection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/qoli/WindowsAgent/internal/actionosd"
	"github.com/qoli/WindowsAgent/internal/actionrun"
	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/eventstream"
)

// Sample pending IDs between two watermarks. An invocation that finishes
// during enumeration has a terminal record in the tail. One that starts
// during enumeration must have its start in the tail, even on a busy feed.
func (c *Consumer) startupWindow(ctx context.Context, minimum uint64) (uint64, []eventstream.Event, []string, error) {
	const limit = eventstream.DefaultReplayLimit
	last, err := c.source.LastSequence(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	after, err := actionosd.StartupCursor(last, minimum, limit)
	if err != nil {
		return 0, nil, nil, err
	}
	var pending []string
	for after > minimum {
		anchor := last
		pending = nil
		for key := ""; ; {
			ids, err := c.source.PendingActions(ctx, key)
			if err != nil {
				return 0, nil, nil, err
			}
			pending = append(pending, ids...)
			if len(ids) < limit {
				break
			}
			key = ids[len(ids)-1]
		}
		last, err = c.source.LastSequence(ctx)
		if err != nil {
			return 0, nil, nil, err
		}
		if last < anchor {
			return 0, nil, nil, errors.New("event cursor regressed during startup")
		}
		after, err = actionosd.StartupCursor(last, minimum, limit)
		if err != nil {
			return 0, nil, nil, err
		}
		if after <= anchor {
			break
		}
		if err := ctx.Err(); err != nil {
			return 0, nil, nil, err
		}
	}

	// Pin the end; concurrent appends belong to Follow, exactly once.
	var tail []eventstream.Event
	for cursor := after; cursor < last; {
		page, next, end, err := c.source.Replay(ctx, cursor, int(last-cursor))
		if err != nil {
			return 0, nil, nil, err
		}
		if end < last || next <= cursor || next > last || next-cursor != uint64(len(page)) {
			return 0, nil, nil, errors.New("event replay returned inconsistent cursor")
		}
		for _, e := range page {
			cursor++
			if e.Sequence != cursor {
				return 0, nil, nil, errors.New("event replay returned non-contiguous history")
			}
		}
		tail = append(tail, page...)
	}
	return after, tail, pending, nil
}

// Only replay the prefix of parents cut by the window, including a quiet
// parent with no recent records. Unrelated history must not enter either
// projection. The ordinary reducer still validates every parent and child.
func (c *Consumer) restoreSequences(ctx context.Context, minimum, after uint64, tail []eventstream.Event, pending []string) error {
	need := make(map[string]uint64)
	for _, id := range pending {
		need[id] = 0
	}
	for _, e := range tail {
		if e.Stream == actionrun.StreamName && e.Source.ModuleID == actionsequence.ActionID && e.CorrelationID != "" {
			need[e.CorrelationID] = e.Sequence
		}
	}
	for _, e := range tail {
		if e.Stream == actionrun.StreamName && e.Type == "action.started" {
			delete(need, e.CorrelationID)
		}
	}
	starts := make(map[string]uint64)
	cursor := after
	for _, id := range slices.Sorted(maps.Keys(need)) {
		pair, err := c.source.LookupAction(ctx, id)
		if err != nil {
			return err
		}
		if pair == nil {
			// Do not synthesize missing ancestors. An orphan child will
			// block at its original sequence in the normal reducer.
			continue
		}
		start, last := pair.Started, pair.Last
		if start.CorrelationID != id || last.CorrelationID != id || start.Sequence == 0 ||
			start.Stream != actionrun.StreamName || last.Stream != actionrun.StreamName ||
			start.Type != "action.started" || last.Sequence < start.Sequence || last.Sequence < need[id] {
			return errors.New("inconsistent Action history index")
		}
		if start.Source.ModuleID != actionsequence.ActionID || start.Sequence <= minimum || start.Sequence > after {
			continue
		}
		starts[id] = start.Sequence
		cursor = min(cursor, start.Sequence-1)
	}
	if len(starts) == 0 {
		return nil
	}
	c.logger.Info(c.name+"_sequence_reconstruction", "parents", len(starts), "after_cursor", cursor, "through", after)
	c.setCursor(cursor)
	for cursor < after {
		page, next, end, err := c.source.ReplayStream(ctx, cursor, eventstream.DefaultReplayLimit, actionrun.StreamName)
		if err != nil {
			return err
		}
		if next <= cursor || next > end || end < after {
			return errors.New("invalid Action history cursor")
		}
		for _, e := range page {
			if e.Sequence <= cursor || e.Sequence > next || e.Stream != actionrun.StreamName {
				return errors.New("invalid Action history page")
			}
			cursor = e.Sequence
			if cursor > after {
				break
			}
			start, ok := starts[e.CorrelationID]
			if !ok || cursor < start {
				continue
			}
			if start != 0 {
				if cursor != start || e.Type != "action.started" || e.Source.ModuleID != actionsequence.ActionID {
					return fmt.Errorf("missing indexed Action Sequence start at %d", start)
				}
				starts[e.CorrelationID] = 0
			}
			if err := c.accept(e); err != nil {
				return nil
			}
		}
		cursor = next
	}
	for _, start := range starts {
		if start != 0 {
			return fmt.Errorf("missing indexed Action Sequence start at %d", start)
		}
	}
	return nil
}
