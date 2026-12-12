package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
)

const journalTimeout = 5 * time.Second

var ErrTerminalUnconfirmed = errors.New("Action terminal commit could not be confirmed")

// eventMu serializes the invocation's causal chain. The journal compares the
// prior sequence under its write lock, including during restart recovery.
func (r *run) appendLocked(ctx context.Context, eventType string, payload any) (eventstream.Event, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return eventstream.Event{}, err
	}
	fg := eventstream.Foreground{ExecutableName: r.foreground.ExecutableName, Revision: 1}
	if r.foregroundUnavailable {
		available := false
		fg = eventstream.Foreground{Available: &available}
	}
	previous := r.lastSequence
	request := eventstream.AppendRequest{
		ExpectedPreviousSequence: &previous, SessionID: r.identity, Stream: StreamName, Type: eventType,
		ObservedAt: r.manager.now().UTC(), Source: eventstream.Source{ModuleID: r.action.ID, InstanceID: r.identity, Runtime: r.action.Runtime},
		Foreground: fg, CorrelationID: r.identity, CausationID: r.lastEventID, Payload: encoded,
	}
	event, err := r.manager.journal.Append(ctx, request)
	if err != nil {
		return eventstream.Event{}, err
	}
	r.lastSequence, r.lastEventID = event.Sequence, event.EventID
	return event, nil
}

// Only a terminal journal record can supply a terminal status. A dropped
// response must never cause another execution of the operation.
func (r *run) finish(kind string, payload map[string]any) {
	r.commitMu.Lock()
	defer r.commitMu.Unlock()
	r.eventMu.Lock()
	defer r.eventMu.Unlock()
	r.mu.Lock()
	r.sequence = nil
	r.automationPackage = nil
	r.automationInputs = nil
	r.executionRequest = nil
	r.directInputRequest = nil
	r.directPointerRequest = nil
	r.reaction = nil
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), journalTimeout)
	defer cancel()
	event, err := r.appendLocked(ctx, kind, payload)
	if errors.Is(err, eventstream.ErrEventTooLarge) {
		code := "ACTION_TERMINAL_EVENT_TOO_LARGE"
		if r.action.Runtime == windowsexec.RuntimeID && kind == "action.completed" {
			code = "EXEC_RESULT_TOO_LARGE"
		}
		const stage = "committing-terminal-event"
		kind = "action.failed"
		payload = map[string]any{
			"state": StateFailed, "error": fmt.Sprintf("%s at %s: %v", code, stage, err), "errorCode": code, "errorStage": stage,
		}
		event, err = r.appendLocked(ctx, kind, payload)
	}
	if err != nil {
		r.manager.logger.Warn("action_terminal_append_unconfirmed", "invocation_id", r.identity, "after", r.lastSequence, "error", err)
		event, err = r.readTerminal()
		// Only retry the journal write after a successful replay to the tail.
		// Both attempts compare the previous sequence, so a late first write
		// and a recovery writer cannot both win.
		if errors.Is(err, ErrTerminalUnconfirmed) {
			retryCtx, stop := context.WithTimeout(context.Background(), journalTimeout)
			defer stop()
			event, err = r.appendLocked(retryCtx, kind, payload)
			if err != nil {
				event, err = r.readTerminal()
			}
		}
	}
	r.publishTerminal(event, err)
}

func (r *run) readTerminal() (eventstream.Event, error) {
	ctx, cancel := context.WithTimeout(context.Background(), journalTimeout)
	defer cancel()
	cursor := r.lastSequence
	for {
		batch, next, last, err := r.manager.journal.ReplayStream(ctx, cursor, 64, StreamName)
		if err != nil {
			return eventstream.Event{}, err
		}
		for _, event := range batch {
			if event.Stream != StreamName || event.CorrelationID != r.identity || event.SessionID != r.identity {
				continue
			}
			// A progress event may also have lost its acknowledgement.
			switch event.Type {
			case "action.completed", "action.failed", "action.cancelled":
				return event, nil
			default:
				r.lastSequence, r.lastEventID = event.Sequence, event.EventID
			}
		}
		if next >= last || next <= cursor {
			return eventstream.Event{}, ErrTerminalUnconfirmed
		}
		cursor = next
	}
}

func (r *run) publishTerminal(event eventstream.Event, err error) {
	var result struct {
		State  string          `json:"state"`
		Output json.RawMessage `json:"output"`
		Error  string          `json:"error"`
		Code   string          `json:"errorCode"`
		Stage  string          `json:"errorStage"`
	}
	if err == nil {
		err = json.Unmarshal(event.Payload, &result)
		expected := map[string]string{"action.completed": StateCompleted, "action.failed": StateFailed, "action.cancelled": StateCancelled}
		if err == nil && (result.State == "" || expected[event.Type] != result.State || event.CorrelationID != r.identity || event.SessionID != r.identity || event.Stream != StreamName) {
			err = errors.New("terminal event type and state disagree")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.commitErr = err
	if err != nil {
		return
	}
	r.state, r.output = result.State, result.Output
	r.errorText, r.errorCode, r.errorStage = result.Error, result.Code, result.Stage
	r.lastSequence, r.lastEventID = event.Sequence, event.EventID
}

// A later status/stop query may confirm a previously unavailable receipt.
// Never manufacture a failure or a second terminal from an uncertain write.
func (r *run) checkCommit() error {
	if r.commitErr == nil {
		return nil
	}
	r.eventMu.Lock()
	defer r.eventMu.Unlock()
	event, err := r.readTerminal()
	r.publishTerminal(event, err)
	if r.commitErr != nil {
		return fmt.Errorf("%w for invocation %s", ErrTerminalUnconfirmed, r.identity)
	}
	return nil
}
