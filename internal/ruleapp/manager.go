package ruleapp

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/rules"
)

type process interface {
	identity() identity
	exited() (bool, error)
	// Closing an owner only releases a query/synchronization handle. A managed
	// child also owns its private Job and requests shutdown of that Job's tree.
	close() error
}

type platform interface {
	owner(foreground.Info) (process, error)
	launch(binding, func() bool) (process, error)
	foreground() (foreground.Info, error)
}

var (
	errExternal = errors.New("external app")
	errStale    = errors.New("admission changed")
)

// A generation is empty only on confirmed absence. Transient selection
// errors cannot establish revocation, nor authorize a new launch.
type selection func(context.Context, string, string) (string, error)

func installed(store *rules.Store) selection {
	return func(ctx context.Context, id, known string) (string, error) {
		view, err := store.View()
		if err != nil {
			return "", err
		}
		a, err := view.Activation(id)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if known != "" && a.Generation == known {
			return known, nil
		}
		r, err := view.ResolveCapture(ctx, id)
		if err != nil {
			return "", err
		}
		if r.Status != rules.StatusMatched || r.ID != id || r.Generation != a.Generation {
			return "", rules.ErrInvalidSelection
		}
		return r.Generation, nil
	}
}

type slot struct {
	binding            binding
	digest, generation string
	owner, child       process
	paused             bool
}
type manager struct {
	root       string
	selectRule selection
	host       platform
	logger     *slog.Logger
	slots      map[string]*slot
	warnings   map[string]string
}

func newManager(root string, selectRule selection, host platform, logger *slog.Logger) *manager {
	return &manager{root: root, selectRule: selectRule, host: host, logger: logger, slots: map[string]*slot{}, warnings: map[string]string{}}
}

// One goroutine owns all slots. Samples are coalesced by the producer.
// Missing foreground information still advances exit and revocation checks.
func (m *manager) run(ctx context.Context, samples <-chan foreground.Info) {
	defer m.shutdown()
	for {
		select {
		case <-ctx.Done():
			return
		case f, ok := <-samples:
			if !ok || ctx.Err() != nil {
				return
			}
			m.step(ctx, f)
		}
	}
}

func (m *manager) warn(id, stage string) {
	if m.warnings[id] != stage {
		m.warnings[id] = stage
		m.logger.Warn("rule_app_unavailable", "app_id", id, "stage", stage)
	}
}
func (m *manager) event(s *slot, what, reason string) {
	o := s.owner.identity()
	args := []any{"app_id", s.binding.ID, "rule_id", s.binding.RuleID, "generation", s.generation, "owner_pid", o.PID, "owner_created", o.Created, "session", o.Session, "reason", reason}
	if s.child != nil {
		c := s.child.identity()
		args = append(args, "child_pid", c.PID, "child_created", c.Created)
	}
	m.logger.Info(what, args...)
}
func (m *manager) pause(s *slot, reason string) {
	s.paused = true
	m.event(s, "rule_app_suppressed", reason)
	if err := rulefs.WriteJSON(s.path(m.root), s.marker()); err != nil {
		m.warn(s.binding.ID, "persist_suppression")
	}
}
func (m *manager) release(s *slot, reason string) {
	if s.child != nil {
		m.event(s, "rule_app_stopping", reason)
		if err := s.child.close(); err != nil {
			m.warn(s.binding.ID, "child_cleanup")
		}
	}
	if err := s.owner.close(); err != nil {
		m.warn(s.binding.ID, "owner_cleanup")
	}
	delete(m.slots, s.binding.ID)
}
func (m *manager) shutdown() {
	for _, s := range m.slots {
		if s.child != nil {
			if gone, err := s.child.exited(); err == nil && gone {
				m.pause(s, "child_exit")
			}
		}
		m.release(s, "manager_shutdown")
	}
}

// Poll only held handles for ongoing lifetimes. In particular, the absence
// of an owner in the foreground is never interpreted as process exit.
func (m *manager) monitor(ctx context.Context, s *slot) {
	gone, err := s.owner.exited()
	if err != nil {
		m.warn(s.binding.ID, "owner_wait")
		return
	}
	if gone {
		m.release(s, "owner_exit")
		return
	}
	if s.child == nil {
		return
	}
	gone, err = s.child.exited()
	if err != nil {
		m.warn(s.binding.ID, "child_wait")
		return
	}
	if gone {
		m.pause(s, "child_exit")
		if err := s.child.close(); err != nil {
			m.warn(s.binding.ID, "child_cleanup")
		}
		s.child = nil
		return
	}
	gen, err := m.selectRule(ctx, s.binding.RuleID, s.generation)
	if err != nil {
		m.warn(s.binding.ID, "selection")
		return
	}
	if gen == "" {
		m.release(s, "rule_removed")
		return
	}
	if gen != s.generation {
		s.generation = gen
		m.event(s, "rule_app_revalidated", "generation_changed")
	}
	delete(m.warnings, s.binding.ID)
}

func (m *manager) step(ctx context.Context, f foreground.Info) {
	for _, s := range m.slots {
		m.monitor(ctx, s)
	}
	configured, err := loadConfig(m.root)
	if err != nil {
		m.warn("", "configuration")
		return
	}
	delete(m.warnings, "")
	for id, s := range m.slots {
		b, ok := configured[id]
		if !ok || s.digest != b.digest() {
			m.release(s, "binding_removed")
		}
	}
	if f.Validate() != nil || ctx.Err() != nil {
		return
	}
	for id, b := range configured {
		if m.slots[id] != nil || !b.matches(f.ExecutableName, f.ExecutablePath) {
			continue
		}
		m.admit(ctx, b, f)
	}
}

func (m *manager) admit(ctx context.Context, b binding, f foreground.Info) {
	gen, err := m.selectRule(ctx, b.RuleID, "")
	if err != nil {
		m.warn(b.ID, "selection")
		return
	}
	if gen == "" {
		m.warn(b.ID, "missing_rule")
		return
	}
	owner, err := m.host.owner(f)
	if err != nil {
		m.warn(b.ID, "owner_identity")
		return
	}
	s := &slot{binding: b, digest: b.digest(), generation: gen, owner: owner}
	m.slots[b.ID] = s
	blocked, err := s.suppressed(m.root)
	if err != nil {
		m.warn(b.ID, "read_suppression")
		m.release(s, "state_error")
		return
	}
	delete(m.warnings, b.ID)
	if blocked {
		s.paused = true
		m.event(s, "rule_app_suppressed", "restored")
		return
	}
	// Run this fence again with the verified child still suspended. Admission
	// is discarded if the observed owner, approval or Rule has changed.
	valid := func() bool {
		if ctx.Err() != nil {
			return false
		}
		c, e := loadConfig(m.root)
		if e != nil || c[b.ID].digest() != s.digest {
			return false
		}
		g, e := m.selectRule(ctx, b.RuleID, gen)
		if e != nil || g != gen {
			return false
		}
		now, e := m.host.foreground()
		if e != nil || !foreground.IdentityOf(f).Matches(now) {
			return false
		}
		ended, e := owner.exited()
		return e == nil && !ended && ctx.Err() == nil
	}
	if !valid() {
		m.release(s, "observation_changed")
		return
	}
	child, err := m.host.launch(b, valid)
	switch {
	case errors.Is(err, errStale):
		m.release(s, "observation_changed")
	case errors.Is(err, errExternal):
		m.pause(s, "external_instance")
	case err != nil:
		m.pause(s, "launch_failed")
		// Only the allowlisted stage is logged. Errors may contain private paths.
		var stage launchError
		if errors.As(err, &stage) {
			m.warn(b.ID, string(stage))
		} else {
			m.warn(b.ID, "launch")
		}
	default:
		s.child = child
		m.event(s, "rule_app_started", "foreground")
	}
}

type launchError string

func (e launchError) Error() string { return string(e) }
