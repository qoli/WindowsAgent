package qwen4

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync/atomic"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// EnginePlan is an immutable, launcher-selected inference profile.
type EnginePlan interface {
	Identity() Identity
	StartEngine(context.Context, io.Writer) (Engine, error)
}

// A tool group owns one Evidence feed. Each worker has its own visual cache.
// No worker can select another tool, acquire a fresh frame or dispatch input.
type toolGroup struct {
	claimed atomic.Bool
	slots   map[string]*toolSlot
	workers []*toolWorker
}

type toolSlot struct {
	plan   EnginePlan
	worker *toolWorker
}

type toolWorker struct {
	stderr io.Writer
	engine Engine
	key    uint64
}

// NewToolEngine receives a complete, preflighted tool table. Workers start
// on first use, so unused optional tools never start processes or load keys.
func NewToolEngine(plans map[string]EnginePlan, stderr io.Writer) Engine {
	g := &toolGroup{slots: make(map[string]*toolSlot)}
	// The launcher interns identical plans. Do not pool remote credentials
	// by the public identity hash, which deliberately excludes key sources.
	shared := make(map[EnginePlan]*toolWorker)
	natives := make(map[string]*toolWorker)
	for tool, plan := range plans {
		var w *toolWorker
		comparable := reflect.ValueOf(plan).Comparable()
		local, ok := plan.(*Plan)
		if ok && local.workerKey != "" {
			w = natives[local.workerKey]
		} else if comparable {
			w = shared[plan]
		}
		if w == nil {
			w = &toolWorker{stderr: stderr}
			g.workers = append(g.workers, w)
			if ok && local.workerKey != "" {
				natives[local.workerKey] = w
			} else if comparable {
				shared[plan] = w
			}
		}
		g.slots[tool] = &toolSlot{plan: plan, worker: w}
	}
	return g
}

func (g *toolGroup) OpenStream(ctx context.Context, r *evidencereader.Reader, opt StreamOptions, validate evidencereader.ValidateBinding) (*Stream, error) {
	if !g.claimed.CompareAndSwap(false, true) {
		return nil, ErrBusy
	}
	s, err := openStream(ctx, r, opt, validate, nil)
	if err != nil {
		return nil, err
	}
	s.tools = g
	return s, nil
}

func (g *toolGroup) Close() {
	for _, w := range g.workers {
		if w.engine != nil {
			w.engine.Close()
			w.engine = nil
		}
		w.key = 0
	}
}

// SelectTool is called by the sole turn owner before asking a question.
// It switches the encoder, never the active sample, handle or frame basis.
func (s *Stream) SelectTool(name string) error {
	if s.tools == nil {
		return ErrRequest
	}
	slot := s.tools.slots[name]
	if slot == nil {
		s.session.engine = nil
		return ErrRequest
	}
	s.session.engine = slot
	return nil
}

func (slot *toolSlot) ask(ctx context.Context, b branch) (Answer, error) {
	w := slot.worker
	if w.engine == nil {
		engine, err := slot.plan.StartEngine(ctx, w.stderr)
		if err != nil {
			return Answer{}, err
		}
		w.engine = engine
	}
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	worker, ok := w.engine.(backend)
	if !ok {
		return Answer{}, ErrRequest
	}
	if n, ok := worker.(*Native); ok {
		// Same model, tokenizer, grid and workers. Request-local sampling,
		// scores and timeout come from this tool's immutable plan.
		p, ok := slot.plan.(*Plan)
		if !ok {
			return Answer{}, ErrRequest
		}
		n.plan = p
	}
	w.key = 0
	a, err := worker.ask(ctx, b)
	if err == nil || errors.Is(err, ErrLimit) || errors.Is(err, ErrOutput) {
		w.key = b.key
	}
	return a, err
}
