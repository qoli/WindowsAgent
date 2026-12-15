package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type reactionTestSource struct {
	session reactionaction.Session
	err     error
}

func (s reactionTestSource) Open(context.Context, string) (reactionaction.Session, error) {
	return s.session, s.err
}

type reactionTestSession struct{ slots chan frametap.Slot }

func (s *reactionTestSession) Identity() reactionaction.SourceIdentity {
	return reactionaction.SourceIdentity{EvidenceRunID: "evr_test", VisualLogSessionID: "visual_test"}
}

func (s *reactionTestSession) Next(ctx context.Context, _ time.Time) (frametap.Slot, error) {
	select {
	case slot := <-s.slots:
		return slot, nil
	case <-ctx.Done():
		return frametap.Slot{}, ctx.Err()
	}
}
func (s *reactionTestSession) Check(context.Context) error { return nil }
func (s *reactionTestSession) Close() error                { return nil }

type reactionTestExecutor struct {
	*fakeExecutor
	evaluations []map[string]any
	results     []string
}

func (e *reactionTestExecutor) RunAction(_ context.Context, invocation scriptlaunch.Invocation) (actionlaunch.Result, error) {
	index := len(e.evaluations)
	e.evaluations = append(e.evaluations, invocation.Inputs)
	if index >= len(e.results) {
		return actionlaunch.Result{}, errors.New("unexpected detector call")
	}
	return actionlaunch.Result{Output: json.RawMessage(e.results[index])}, nil
}

func testReactionRequest() reactionaction.Request {
	return reactionaction.Request{
		DurationSeconds: 30, Region: reactionaction.Region{X1: 0, Y1: 0, X2: 40, Y2: 30},
		Detector: "game/detect", OnMatch: reactionaction.Target{ActionID: "game/linear", Inputs: map[string]any{}},
	}
}

func TestReactionStartsOneCorrelatedStreamingAction(t *testing.T) {
	fake := &fakeExecutor{output: json.RawMessage(`{"done":true}`)}
	manager, store := newTestManager(t, fake)
	executor := &reactionTestExecutor{fakeExecutor: fake, results: []string{"false", "true"}}
	manager.executor = executor
	slots := make(chan frametap.Slot, 3)
	manager.reactions = reactionTestSource{session: &reactionTestSession{slots: slots}}
	request := testReactionRequest()
	reaction, err := manager.RegisterReaction(context.Background(), request)
	if err != nil || reaction.ExpiresAt == nil || reaction.Watch == nil || reaction.Stop == nil {
		t.Fatalf("registration = %+v, err = %v", reaction, err)
	}
	first := reaction.ExpiresAt.Add(-29 * time.Second).Truncate(time.Second).Add(time.Second)
	for index := 0; index < 3; index++ {
		when := first.Add(time.Duration(index) * time.Second)
		slots <- frametap.Slot{Sequence: uint64(index + 1), ScheduledAt: when, ObservedAt: when, ForegroundExecutable: "GAME.EXE"}
	}
	events := collectUntilTerminal(t, manager, reaction.InvocationID, reaction.Watch.AfterCursor)
	if got := eventTypes(events); !reflect.DeepEqual(got, []string{"action.started", "action.reaction.matched", "action.completed"}) {
		t.Fatalf("reaction events = %v", got)
	}
	var completed struct {
		Output struct {
			Outcome            string `json:"outcome"`
			TargetInvocationID string `json:"targetInvocationId"`
		} `json:"output"`
	}
	if err := json.Unmarshal(events[2].Payload, &completed); err != nil || completed.Output.Outcome != "started" || completed.Output.TargetInvocationID == "" {
		t.Fatalf("reaction result = %s, err = %v", events[2].Payload, err)
	}
	targetEvents := collectUntilTerminal(t, manager, completed.Output.TargetInvocationID, 0)
	if targetEvents[0].Type != "action.started" || targetEvents[0].CausationID != events[1].EventID {
		t.Fatalf("target start = %+v", targetEvents[0])
	}
	if !reflect.DeepEqual(executor.evaluations, []map[string]any{request.Region.Inputs(), request.Region.Inputs()}) {
		t.Fatalf("detector inputs = %+v", executor.evaluations)
	}
	journal, _, err := store.ReadStreamAfter(context.Background(), 0, StreamName, eventstream.DefaultReplayLimit)
	if err != nil || len(journal) != 5 {
		t.Fatalf("expected one target start and completion, journal types = %v, err = %v", eventTypes(journal), err)
	}
}

func TestReactionStopBeforeMatchDoesNotDispatch(t *testing.T) {
	manager, store := newTestManager(t, &fakeExecutor{})
	manager.reactions = reactionTestSource{session: &reactionTestSession{}}
	reaction, err := manager.RegisterReaction(context.Background(), testReactionRequest())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Stop(reaction.InvocationID); err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, reaction.InvocationID, reaction.Watch.AfterCursor)
	if got := eventTypes(events); !reflect.DeepEqual(got, []string{"action.started", "action.cancelled"}) {
		t.Fatalf("reaction events = %v", got)
	}
	if last, _ := store.LastSequence(); last != 2 {
		t.Fatalf("journal has %d events", last)
	}
}

func TestReactionExpiresWithoutEligibleSlot(t *testing.T) {
	manager, store := newTestManager(t, &fakeExecutor{})
	manager.now = func() time.Time { return time.Now().Add(-2 * time.Second) }
	manager.reactions = reactionTestSource{session: &reactionTestSession{}}
	request := testReactionRequest()
	request.DurationSeconds = 1
	reaction, err := manager.RegisterReaction(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, reaction.InvocationID, reaction.Watch.AfterCursor)
	if got := eventTypes(events); !reflect.DeepEqual(got, []string{"action.started", "action.completed"}) ||
		string(events[1].Payload) != `{"output":{"outcome":"expired"},"state":"COMPLETED"}` {
		t.Fatalf("reaction events = %+v", events)
	}
	if last, _ := store.LastSequence(); last != 2 {
		t.Fatalf("journal has %d events", last)
	}
}

func TestReactionRejectsDetectorsWithoutBooleanContract(t *testing.T) {
	manager, store := newTestManager(t, &fakeExecutor{})
	manager.reactions = reactionTestSource{err: errors.New("source must stay unopened")}
	request := testReactionRequest()
	request.Detector = "game/finite"
	_, err := manager.RegisterReaction(context.Background(), request)
	if err == nil || err.Error() != `preflight reaction detector: detector "game/finite" must declare a JSON boolean output schema` {
		t.Fatalf("registration error = %v", err)
	}
	if last, _ := store.LastSequence(); last != 0 {
		t.Fatalf("journal has %d events", last)
	}
}

func TestReactionRejectsUnrelatedOrUnavailableForeground(t *testing.T) {
	for _, name := range []string{"CrashReporter.exe", ""} {
		manager, store := newTestManager(t, &fakeExecutor{})
		slots := make(chan frametap.Slot, 1)
		manager.reactions = reactionTestSource{session: &reactionTestSession{slots: slots}}
		reaction, err := manager.RegisterReaction(context.Background(), testReactionRequest())
		if err != nil {
			t.Fatal(err)
		}
		when := reaction.ExpiresAt.Add(-25 * time.Second)
		slots <- frametap.Slot{Sequence: 1, ScheduledAt: when, ObservedAt: when, ForegroundExecutable: name}
		events := collectUntilTerminal(t, manager, reaction.InvocationID, reaction.Watch.AfterCursor)
		if len(events) != 2 || events[1].Type != "action.failed" || !strings.Contains(string(events[1].Payload), "REACTION_FOREGROUND_CHANGED") {
			t.Fatalf("events=%+v", events)
		}
		if last, _ := store.LastSequence(); last != 2 {
			t.Fatalf("journal has %d events", last)
		}
	}
}
