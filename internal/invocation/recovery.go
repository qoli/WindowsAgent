package invocation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

type interruptedRun struct {
	instance *run
	started  eventstream.Event
	last     eventstream.Event
}

func (m *Manager) recoverInterrupted(ctx context.Context) error {
	pending := map[string]interruptedRun{}
	restartTerminated := map[string]*run{}
	var cursor uint64
	for {
		events, next, last, err := m.journal.ReplayStream(ctx, cursor, eventstream.MaxReplayLimit, StreamName)
		if err != nil {
			return err
		}
		for _, event := range events {
			if event.Stream != StreamName || event.CorrelationID == "" {
				continue
			}
			switch event.Type {
			case "action.started":
				var payload struct {
					RuleVersion   *rules.Version `json:"ruleVersion"`
					Lifecycle     string         `json:"lifecycle"`
					Interruptible bool           `json:"interruptible"`
					ExpiresAt     time.Time      `json:"expiresAt"`
				}
				if err := json.Unmarshal(event.Payload, &payload); err != nil {
					return fmt.Errorf("decode start event %s: %w", event.EventID, err)
				}
				action := rules.Action{
					Version: payload.RuleVersion, ID: event.Source.ModuleID, Runtime: event.Source.Runtime,
					Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: payload.Lifecycle, Interruptible: payload.Interruptible},
				}
				if !m.hostOwned(event.Source.ModuleID) {
					action.RuleID = event.Foreground.ExecutableName
				}
				instance := &run{
					manager: m, action: action, identity: event.CorrelationID, state: StateFailed,
					ctx: context.Background(), cancel: func() {},
					foreground:            foreground.Info{ExecutableName: event.Foreground.ExecutableName},
					foregroundUnavailable: event.Foreground.Available != nil && !*event.Foreground.Available,
					afterCursor:           event.Sequence - 1, lastEventID: event.EventID, lastSequence: event.Sequence,
					expiresAt: payload.ExpiresAt,
				}
				pending[event.CorrelationID] = interruptedRun{instance: instance, started: event, last: event}
			case "action.completed", "action.failed", "action.cancelled":
				if event.Type == "action.failed" {
					var payload struct {
						Error     string `json:"error"`
						ErrorCode string `json:"errorCode"`
					}
					if err := json.Unmarshal(event.Payload, &payload); err != nil {
						return fmt.Errorf("decode terminal event %s: %w", event.EventID, err)
					}
					if payload.ErrorCode == "ABORTED_BY_AGENT_RESTART" {
						if recovered, ok := pending[event.CorrelationID]; ok {
							recovered.instance.errorCode = payload.ErrorCode
							recovered.instance.errorText = payload.Error
							recovered.instance.lastEventID = event.EventID
							recovered.instance.lastSequence = event.Sequence
							restartTerminated[event.CorrelationID] = recovered.instance
						}
					}
				}
				delete(pending, event.CorrelationID)
			default:
				if recovered, ok := pending[event.CorrelationID]; ok {
					recovered.last = event
					recovered.instance.lastSequence = event.Sequence
					recovered.instance.lastEventID = event.EventID
					pending[event.CorrelationID] = recovered
				}
			}
		}
		cursor = next
		if cursor >= last {
			break
		}
		if len(events) == 0 {
			return fmt.Errorf("event replay made no progress at cursor %d of %d", cursor, last)
		}
	}
	for identity, instance := range restartTerminated {
		m.runs[identity] = instance
	}
	for identity, recovered := range pending {
		errorText := "streaming Action was interrupted because the Windows Agent process exited"
		recovered.instance.errorCode = "ABORTED_BY_AGENT_RESTART"
		recovered.instance.errorText = errorText
		terminal, err := recovered.instance.appendEvent(ctx, "action.failed", map[string]any{
			"state": StateFailed, "error": errorText, "errorCode": "ABORTED_BY_AGENT_RESTART",
			"previousEventId": recovered.last.EventID,
		})
		if err != nil {
			return fmt.Errorf("terminalize interrupted invocation %s: %w", identity, err)
		}
		recovered.instance.lastEventID = terminal.EventID
		m.runs[identity] = recovered.instance
		m.logger.Warn("streaming_action_interrupted_by_restart",
			"invocation_id", identity,
			"action_id", recovered.instance.action.ID,
			"started_at", recovered.started.ObservedAt,
			"last_event_id", recovered.last.EventID,
		)
	}
	return nil
}
