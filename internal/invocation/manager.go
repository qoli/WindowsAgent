// Package invocation owns admission, cancellation and durable lifecycle for
// host and Rule operations. It has no knowledge of individual executors.
package invocation

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const StreamName = "action.runs"

var (
	ErrInvocationNotFound = errors.New("Action invocation not found")
	ErrNotInterruptible   = errors.New("streaming Action does not declare interruptible capability")
	ErrRuleSequenceActive = errors.New("an ephemeral Action Sequence already owns this Rule")
	ErrRuleActionActive   = errors.New("the Rule already has an active Action invocation")
)

const (
	StateRunning    = "RUNNING"
	StateCancelling = "CANCELLING"
	StateCompleted  = "COMPLETED"
	StateFailed     = "FAILED"
	StateCancelled  = "CANCELLED"
)

var ErrJournalOwned = errors.New("another Action manager owns this event journal")

type Journal interface {
	JournalID() string
	Append(context.Context, eventstream.AppendRequest) (eventstream.Event, error)
	LookupAction(context.Context, string) (*eventstream.ActionEvents, error)
	PendingActions(context.Context, string) ([]string, error)
	CheckCursor(context.Context, uint64) error
	Stream(context.Context, uint64, func(eventstream.Event) error) error
}

type WatchTarget struct {
	URL         string `json:"url"`
	ContentType string `json:"contentType"`
	AfterCursor uint64 `json:"afterCursor"`
}

type StopTarget struct {
	Method string `json:"method"`
	URL    string `json:"url"`
}

type Invocation struct {
	Diagnostics  json.RawMessage       `json:"diagnostics,omitempty"`
	RuleVersion  *rules.Version        `json:"ruleVersion,omitempty"`
	InvocationID string                `json:"invocationId"`
	ActionID     string                `json:"actionId"`
	RuleID       string                `json:"ruleId,omitempty"`
	Runtime      string                `json:"runtime"`
	State        string                `json:"state"`
	Execution    rules.ActionExecution `json:"execution"`
	Output       json.RawMessage       `json:"output,omitempty"`
	Watch        *WatchTarget          `json:"watch,omitempty"`
	Stop         *StopTarget           `json:"stop,omitempty"`
	Error        string                `json:"error,omitempty"`
	ErrorCode    string                `json:"errorCode,omitempty"`
	ErrorStage   string                `json:"errorStage,omitempty"`
	ExpiresAt    *time.Time            `json:"expiresAt,omitempty"`
}

type Manager struct {
	journal      Journal
	logger       *slog.Logger
	now          func() time.Time
	hostOwned    func(string) bool
	lifetime     context.Context
	shutdown     context.CancelFunc
	mu           sync.Mutex
	runs         map[string]*run
	recent       recentRuns
	active       map[string]map[string]rules.InvocationRef
	exclusive    map[string]string
	releaseOwner func() error
	closeOnce    sync.Once
	closeErr     error
	wg           sync.WaitGroup
}

type run struct {
	diagnostics                      json.RawMessage
	manager                          *Manager
	action                           rules.Action
	identity                         string
	foreground                       foreground.Info
	foregroundUnavailable            bool
	ctx                              context.Context
	cancel                           context.CancelFunc
	mu                               sync.Mutex
	state                            string
	errorText, errorCode, errorStage string
	output                           json.RawMessage
	afterCursor                      uint64
	expiresAt                        time.Time
	handoff                          bool

	// commitMu orders stop, terminal publication and receipt reconciliation.
	commitMu     sync.Mutex
	commitErr    error
	eventMu      sync.Mutex
	sealed       bool
	lastEventID  string
	lastSequence uint64
}

func New(journal Journal, logger *slog.Logger, hostOwned func(string) bool) (*Manager, error) {
	if journal == nil || logger == nil || hostOwned == nil {
		return nil, errors.New("journal, logger and owner classifier are required")
	}
	key := sha256.Sum256([]byte(journal.JournalID()))
	release, err := acquireOwner(hex.EncodeToString(key[:]))
	if err != nil {
		return nil, fmt.Errorf("claim Action journal before recovery: %w", err)
	}
	life, stop := context.WithCancel(context.Background())
	m := &Manager{journal: journal, logger: logger, now: time.Now, hostOwned: hostOwned,
		lifetime: life, shutdown: stop, releaseOwner: release, runs: make(map[string]*run),
		active: make(map[string]map[string]rules.InvocationRef), exclusive: make(map[string]string)}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := m.recoverInterrupted(ctx); err != nil {
		stop()
		return nil, errors.Join(fmt.Errorf("recover interrupted Action invocations: %w", err), release())
	}
	return m, nil
}

// Admission and WaitGroup.Add are atomic with respect to shutdown. A
// sequence owns its Rule exclusively even while committing its start event.
func (m *Manager) admit(action rules.Action, id string, exclusive bool, instance *run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lifetime.Err() != nil {
		return errors.New("Action invocation manager is closed")
	}
	rule := action.RuleID
	key := strings.ToLower(rule)
	if owner := m.exclusive[key]; owner != "" {
		return fmt.Errorf("%w: Rule %s is owned by %s", ErrRuleSequenceActive, rule, owner)
	}
	if exclusive {
		if key == "" {
			return errors.New("exclusive invocation requires a Rule")
		}
		if len(m.active[key]) > 0 {
			return fmt.Errorf("%w: cannot start Action Sequence for Rule %s", ErrRuleActionActive, rule)
		}
		m.exclusive[key] = id
	}
	if key != "" {
		if m.active[key] == nil {
			m.active[key] = map[string]rules.InvocationRef{}
		}
		ref := rules.InvocationRef{InvocationID: id}
		if action.Version != nil {
			ref.Generation = action.Version.Generation
		}
		m.active[key][id] = ref
	}
	if instance != nil {
		m.runs[id] = instance
	}
	m.wg.Add(1)
	return nil
}

func (m *Manager) release(rule, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := strings.ToLower(rule)
	if m.exclusive[key] == id {
		delete(m.exclusive, key)
	}
	if key != "" {
		delete(m.active[key], id)
		if len(m.active[key]) == 0 {
			delete(m.active, key)
		}
	}
}

// Active returns only identity and generation, including finite invocations.
// Host-owned operations have no pinned Rule and are never exposed here.
func (m *Manager) Active(ruleID string) []rules.InvocationRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	refs := []rules.InvocationRef{}
	for _, ref := range m.active[strings.ToLower(ruleID)] {
		if ref.Generation != "" {
			refs = append(refs, ref)
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].InvocationID < refs[j].InvocationID })
	return refs
}

// Finite preserves caller cancellation, and joins shutdown without creating a
// journal entry or an addressable watch.
func (m *Manager) Finite(ctx context.Context, action rules.Action, execute func(context.Context) (json.RawMessage, error)) (Invocation, error) {
	id, err := NewID()
	if err != nil {
		return Invocation{}, err
	}
	if err = m.admit(action, id, false, nil); err != nil {
		return Invocation{}, err
	}
	defer m.wg.Done()
	defer m.release(action.RuleID, id)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.lifetime, cancel)
	defer stop()
	if err = m.lifetime.Err(); err != nil {
		return Invocation{}, err
	}
	if err = runCtx.Err(); err != nil {
		return Invocation{}, err
	}
	out, err := execute(runCtx)
	if err != nil {
		return Invocation{}, err
	}
	return Invocation{RuleVersion: action.Version, InvocationID: id, ActionID: action.ID, RuleID: action.RuleID, Runtime: action.Runtime,
		State: StateCompleted, Execution: action.Execution, Output: append(json.RawMessage(nil), out...)}, nil
}

type Spec struct {
	// Diagnostics belongs to the operation until it returns. It is journaled
	// separately from output even on cancellation or failure.
	Diagnostics           map[string]any
	Action                rules.Action
	Foreground            foreground.Info
	ForegroundUnavailable bool
	Cause                 string
	ExpiresAt             time.Time
	Exclusive             bool
	Metadata              map[string]any
	PanicCode, PanicStage string
	OversizedCode         string
	// A successful irreversible handoff cannot be undone by shutdown.
	KeepReceipt bool
}

func (m *Manager) Start(spec Spec, op Operation) (Invocation, error) {
	if op == nil || spec.Action.Execution.Completion != rules.CompletionStream {
		return Invocation{}, errors.New("streaming operation required")
	}
	id, err := NewID()
	if err != nil {
		return Invocation{}, err
	}
	ctx, cancel := context.WithCancel(m.lifetime)
	instance := &run{manager: m, action: spec.Action, identity: id, foreground: spec.Foreground, foregroundUnavailable: spec.ForegroundUnavailable,
		ctx: ctx, cancel: cancel, state: StateRunning, lastEventID: spec.Cause, expiresAt: spec.ExpiresAt}
	if err = m.admit(spec.Action, id, spec.Exclusive, instance); err != nil {
		cancel()
		return Invocation{}, err
	}
	payload := make(map[string]any, len(spec.Metadata)+5)
	for k, v := range spec.Metadata {
		payload[k] = v
	}
	payload["state"], payload["actionId"] = StateRunning, spec.Action.ID
	payload["lifecycle"], payload["interruptible"] = spec.Action.Execution.Lifecycle, spec.Action.Execution.Interruptible
	if spec.Action.RuleID != "" {
		payload["ruleId"] = spec.Action.RuleID
	}
	if spec.Action.Version != nil {
		payload["ruleVersion"] = spec.Action.Version
	}
	if !spec.ExpiresAt.IsZero() {
		payload["expiresAt"] = spec.ExpiresAt.UTC()
	}
	startCtx, stop := context.WithTimeout(context.Background(), journalTimeout)
	defer stop()
	started, err := instance.appendEvent(startCtx, "action.started", payload)
	if err != nil {
		cancel()
		m.mu.Lock()
		delete(m.runs, id)
		m.mu.Unlock()
		m.release(spec.Action.RuleID, id)
		m.wg.Done()
		return Invocation{}, fmt.Errorf("commit Action start event: %w", err)
	}
	instance.mu.Lock()
	instance.afterCursor = started.Sequence - 1
	response := instance.snapshotLocked()
	instance.mu.Unlock()
	go instance.execute(spec, op)
	return response, nil
}

func (m *Manager) Stop(identity string) (Invocation, error) {
	instance, err := m.lookup(identity)
	if err != nil {
		return Invocation{}, err
	}
	instance.commitMu.Lock()
	defer instance.commitMu.Unlock()
	if err := instance.checkCommit(); err != nil {
		return Invocation{}, err
	}
	if !instance.action.Execution.Interruptible {
		return Invocation{}, ErrNotInterruptible
	}
	instance.mu.Lock()
	switch instance.state {
	case StateRunning:
		if !instance.handoff {
			instance.state = StateCancelling
			instance.cancel()
		}
	case StateCancelling, StateCompleted, StateFailed, StateCancelled:
		// Repeated stop is idempotent for the exact invocation.
	default:
		instance.mu.Unlock()
		return Invocation{}, fmt.Errorf("streaming Action has invalid state %q", instance.state)
	}
	response := instance.snapshotLocked()
	instance.mu.Unlock()
	return response, nil
}

func (m *Manager) Get(identity string) (Invocation, error) {
	instance, err := m.lookup(identity)
	if err != nil {
		return Invocation{}, err
	}
	instance.commitMu.Lock()
	defer instance.commitMu.Unlock()
	if err := instance.checkCommit(); err != nil {
		return Invocation{}, err
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	return instance.snapshotLocked(), nil
}

func (m *Manager) Stream(ctx context.Context, identity string, after uint64, visit func(eventstream.Event) error) error {
	if _, err := m.lookup(identity); err != nil {
		return err
	}
	if visit == nil {
		return errors.New("event visitor is required")
	}
	return m.journal.Stream(ctx, after, func(event eventstream.Event) error {
		if event.CorrelationID != identity {
			return nil
		}
		return visit(event)
	})
}

func (m *Manager) Closing() <-chan struct{} { return m.lifetime.Done() }
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.shutdown()
		m.mu.Unlock()
		m.wg.Wait()
		m.closeErr = m.releaseOwner()
	})
	return m.closeErr
}

func (r *run) snapshotLocked() Invocation {
	response := Invocation{
		Diagnostics:  append(json.RawMessage(nil), r.diagnostics...),
		InvocationID: r.identity, ActionID: r.action.ID, RuleID: r.action.RuleID,
		Runtime: r.action.Runtime, State: r.state, Execution: r.action.Execution,
		Error: r.errorText, ErrorCode: r.errorCode, ErrorStage: r.errorStage,
	}
	if r.action.Version != nil {
		v := *r.action.Version
		response.RuleVersion = &v
	}
	if len(r.output) != 0 {
		response.Output = append(json.RawMessage(nil), r.output...)
	}
	if !r.expiresAt.IsZero() {
		expiresAt := r.expiresAt.UTC()
		response.ExpiresAt = &expiresAt
	}
	response.Watch = &WatchTarget{
		URL:         "/v1/action-invocations/" + r.identity + "/events?after=" + fmt.Sprint(r.afterCursor),
		ContentType: "application/x-ndjson",
		AfterCursor: r.afterCursor,
	}
	if r.action.Execution.Interruptible && !r.handoff && (r.state == StateRunning || r.state == StateCancelling) {
		response.Stop = &StopTarget{Method: "POST", URL: "/v1/action-invocations/" + r.identity + "/stop"}
	}
	return response
}

func NewID() (string, error) {
	var data [16]byte
	if _, err := io.ReadFull(rand.Reader, data[:]); err != nil {
		return "", err
	}
	return "act_" + hex.EncodeToString(data[:]), nil
}
