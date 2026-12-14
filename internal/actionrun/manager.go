// Package actionrun adapts finite, streaming and host operations to the common invocation runtime.
package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	lifecycle "github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/streamaction"
	"github.com/qoli/WindowsAgent/internal/windowsautomation"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
)

const StreamName = lifecycle.StreamName
const EphemeralStarlarkActionID = "windows/ephemeral-starlark"
const EphemeralExecutionActionID = "windows/ephemeral-execution"
const DirectKeyInputActionID = "windows/direct-key-input"

const (
	StateRunning    = lifecycle.StateRunning
	StateCancelling = lifecycle.StateCancelling
	StateCompleted  = lifecycle.StateCompleted
	StateFailed     = lifecycle.StateFailed
	StateCancelled  = lifecycle.StateCancelled
)

var (
	ErrInvocationNotFound  = lifecycle.ErrInvocationNotFound
	ErrNotInterruptible    = lifecycle.ErrNotInterruptible
	ErrRuleSequenceActive  = lifecycle.ErrRuleSequenceActive
	ErrRuleActionActive    = lifecycle.ErrRuleActionActive
	ErrJournalOwned        = lifecycle.ErrJournalOwned
	ErrTerminalUnconfirmed = lifecycle.ErrTerminalUnconfirmed
)

type Journal = lifecycle.Journal
type Invocation = lifecycle.Invocation
type WatchTarget = lifecycle.WatchTarget
type StopTarget = lifecycle.StopTarget
type Executor interface {
	RunAction(context.Context, scriptlaunch.Invocation) (actionlaunch.Result, error)
	RunStreaming(context.Context, scriptlaunch.Invocation, streamaction.Reporter) (actionlaunch.Result, error)
	ValidateAction(scriptlaunch.Invocation) (rules.Action, error)
	ContractFor(scriptlaunch.Invocation) (actionlaunch.Contract, error)
	RunDirectKey(context.Context, inputaction.DirectPressRequest) (inputaction.DirectPressResult, error)
	RunDirectPointer(context.Context, pointeraction.DirectClickRequest) (pointeraction.DirectClickResult, error)
}

type AutomationExecutor interface {
	Run(context.Context, *windowsautomation.Package, map[string]any, windowsautomation.Reporter) (json.RawMessage, error)
}

type Manager struct {
	rules      *rules.Store
	executor   Executor
	automation AutomationExecutor
	execution  windowsexec.Executor
	lifecycle  *lifecycle.Manager
	reactions  reactionaction.Source
	foreground func() (foreground.Info, error)
	now        func() time.Time
	logger     *slog.Logger
}

func NewManager(ruleStore *rules.Store, executor Executor, automation AutomationExecutor, execution windowsexec.Executor, journal Journal, foregroundSnapshot func() (foreground.Info, error), logger *slog.Logger) (*Manager, error) {
	return NewManagerWithReactions(ruleStore, executor, automation, execution, journal, foregroundSnapshot, logger, nil)
}

func NewManagerWithReactions(ruleStore *rules.Store, executor Executor, automation AutomationExecutor, execution windowsexec.Executor, journal Journal, foregroundSnapshot func() (foreground.Info, error), logger *slog.Logger, reactions reactionaction.Source) (*Manager, error) {
	if ruleStore == nil || executor == nil || automation == nil || execution == nil || journal == nil || foregroundSnapshot == nil || logger == nil {
		return nil, errors.New("Rule store, Action executor, Starlark automation executor, Windows execution executor, event journal, foreground resolver, and logger are required")
	}

	life, err := lifecycle.New(journal, logger, isHostOwnedActionID)
	if err != nil {
		return nil, err
	}
	return &Manager{rules: ruleStore, executor: executor, automation: automation, execution: execution, lifecycle: life, foreground: foregroundSnapshot, reactions: reactions, now: time.Now, logger: logger}, nil
}

func isHostOwnedActionID(actionID string) bool {
	return actionID == EphemeralStarlarkActionID || actionID == EphemeralExecutionActionID || actionID == DirectKeyInputActionID || actionID == DirectPointerInputActionID
}

func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	return m.lifecycle.Close()
}

func (m *Manager) Active(ruleID string) []rules.InvocationRef { return m.lifecycle.Active(ruleID) }
func (m *Manager) Stop(id string) (Invocation, error)         { return m.lifecycle.Stop(id) }
func (m *Manager) Get(id string) (Invocation, error)          { return m.lifecycle.Get(id) }
func (m *Manager) CheckCursor(ctx context.Context, after uint64) error {
	return m.lifecycle.CheckCursor(ctx, after)
}
func (m *Manager) Stream(ctx context.Context, id string, after uint64, visit func(eventstream.Event) error) error {
	return m.lifecycle.Stream(ctx, id, after, visit)
}

// The caller owns its preflight reference. A successful start transfers a
// separate reference to the operation, including reaction target handoffs.
func (m *Manager) startPinned(snap *rules.Snapshot, spec lifecycle.Spec, op lifecycle.Operation) (Invocation, error) {
	if err := snap.Retain(); err != nil {
		return Invocation{}, err
	}
	v, err := m.lifecycle.Start(spec, func(ctx context.Context, r lifecycle.Reporter) (out json.RawMessage, err error) {
		defer func() { err = errors.Join(err, snap.Close()) }()
		return op(ctx, r)
	})
	if err != nil {
		return Invocation{}, errors.Join(err, snap.Close())
	}
	return v, nil
}

func (m *Manager) releaseSnapshot(snap *rules.Snapshot) {
	if err := snap.Close(); err != nil {
		m.logger.Error("rule_snapshot_cleanup_failed", "error", err)
	}
}
