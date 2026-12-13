package invocation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

// Recovery visits only open correlations. The cursor is a stable ID even
// when our own conditional failure append removes an entry from the page.
func (m *Manager) recoverInterrupted(ctx context.Context) error {
	cursor := ""
	for {
		ids, err := m.journal.PendingActions(ctx, cursor)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if id <= cursor {
				return errors.New("pending Action page did not advance")
			}
			cursor = id
			events, err := m.journal.LookupAction(ctx, id)
			if err != nil {
				return err
			}
			r, err := m.restore(id, events)
			if err != nil {
				return fmt.Errorf("restore interrupted invocation %s: %w", id, err)
			}
			if r.sealed {
				continue
			}
			last := events.Last
			_, err = r.appendEvent(ctx, "action.failed", map[string]any{
				"state": StateFailed, "error": "streaming Action was interrupted because the Windows Agent process exited",
				"errorCode": "ABORTED_BY_AGENT_RESTART", "previousEventId": last.EventID,
			})
			if err != nil {
				// A lost reply or racing completion must not create a
				// second terminal. Accept only a confirmed receipt.
				receipt, replayErr := r.readTerminal()
				r.publishTerminal(receipt, replayErr)
				if r.commitErr != nil {
					return fmt.Errorf("terminalize interrupted invocation %s: %w", id, errors.Join(err, r.commitErr))
				}
			}
			m.logger.Warn("streaming_action_interrupted_by_restart", "invocation_id", id, "action_id", r.action.ID,
				"started_at", events.Started.ObservedAt, "last_event_id", last.EventID)
		}
		if len(ids) < eventstream.DefaultReplayLimit {
			return nil
		}
	}
}

func (m *Manager) restore(id string, evt *eventstream.ActionEvents) (*run, error) {
	if evt == nil {
		return nil, ErrInvocationNotFound
	}
	start, last := evt.Started, evt.Last
	if start.Type != "action.started" || start.Sequence == 0 || last.Sequence < start.Sequence ||
		start.Stream != StreamName || last.Stream != StreamName || start.SessionID != id || last.SessionID != id ||
		start.CorrelationID != id || last.CorrelationID != id || start.Source != last.Source {
		return nil, errors.New("invalid indexed Action lifecycle")
	}
	var payload struct {
		RuleID        string         `json:"ruleId"`
		RuleVersion   *rules.Version `json:"ruleVersion"`
		Lifecycle     string         `json:"lifecycle"`
		Interruptible bool           `json:"interruptible"`
		ExpiresAt     time.Time      `json:"expiresAt"`
	}
	if err := json.Unmarshal(start.Payload, &payload); err != nil {
		return nil, fmt.Errorf("decode start event %s: %w", start.EventID, err)
	}
	action := rules.Action{Version: payload.RuleVersion, ID: start.Source.ModuleID, Runtime: start.Source.Runtime,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: payload.Lifecycle, Interruptible: payload.Interruptible}}
	if !m.hostOwned(action.ID) {
		action.RuleID = start.Foreground.ExecutableName
		if payload.RuleID != "" {
			if !strings.EqualFold(action.RuleID, payload.RuleID) {
				return nil, errors.New("indexed Action ownership mismatch")
			}
			action.RuleID = payload.RuleID
		}
	}
	r := &run{manager: m, action: action, identity: id, ctx: context.Background(), cancel: func() {},
		foreground:            foreground.Info{ExecutableName: start.Foreground.ExecutableName},
		foregroundUnavailable: start.Foreground.Available != nil && !*start.Foreground.Available,
		afterCursor:           start.Sequence - 1, lastEventID: last.EventID, lastSequence: last.Sequence, expiresAt: payload.ExpiresAt}
	switch last.Type {
	case "action.completed", "action.failed", "action.cancelled":
		r.sealed = true
		r.publishTerminal(last, nil)
		if r.commitErr != nil {
			return nil, r.commitErr
		}
	}
	return r, nil
}
