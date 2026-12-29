package intent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/rulefs"
)

type conversation interface {
	Plan(context.Context) (string, error)
	Submit(context.Context, string, string, string) (string, error)
	Turns(context.Context) ([]codexremote.Turn, error)
	Items(context.Context, string) ([]codexremote.Item, error)
	Close()
}

type remoteStatus struct {
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
	Batch   string `json:"batch,omitempty"`
	Turn    string `json:"turnId,omitempty"`
	Steered bool   `json:"steered,omitempty"`
	Stage   string `json:"stage,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Paused  bool   `json:"paused"`
}

type work struct {
	index  Index
	states map[string]string
}

// The message thread publishes immutable queue snapshots. Blocking file,
// OAuth and WSS operations have one owner, separate from capture and the UI.
// Both directions coalesce obsolete snapshots, never individual key presses.
type forwarder struct {
	store     *Store
	pcDir     string
	binding   codexremote.Binding
	connect   func(context.Context) (conversation, error)
	client    conversation
	pending   atomic.Pointer[work]
	paused    atomic.Bool
	status    atomic.Pointer[remoteStatus]
	answer    atomic.Pointer[Answer]
	wake      chan struct{}
	idleSince time.Time
	current   receipt
}

func newForwarder(s *Store, b codexremote.Binding, connect func(context.Context) (conversation, error)) (*forwarder, error) {
	if _, err := rulefs.EnsureDir(s.dir, "receipts"); err != nil {
		return nil, err
	}
	if _, err := rulefs.EnsureDir(s.dir, "watch"); err != nil {
		return nil, err
	}
	if err := s.pruneDeliveryFiles(); err != nil {
		return nil, err
	}
	s.binding = b.ID()
	f := &forwarder{store: s, pcDir: s.dir, binding: b, connect: connect, wake: make(chan struct{}, 1)}
	f.report("idle", receipt{}, nil)
	return f, nil
}

func (f *forwarder) offer(q *queue) {
	f.pending.Store(&work{q.index, q.snapshot.States})
	f.signal()
}
func (f *forwarder) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *forwarder) policy(b Batch) (Profile, error) {
	ps, id, err := Policy(f.store.dir)
	if err != nil {
		return Profile{}, err
	}
	p, ok := ps.bound(b.Route, b.Rule.ID)
	if !ok || id != f.binding.Policy || b.Binding != f.binding.ID() {
		return Profile{}, codexremote.Code("remote_binding_changed")
	}
	return p, nil
}

func (f *forwarder) report(state string, r receipt, err error) {
	if r.Batch != "" {
		f.current = r
	}
	v := remoteStatus{State: state, Batch: f.current.Batch, Turn: f.current.Turn, Stage: f.current.Stage, Steered: f.current.Expected != "", Paused: f.paused.Load()}
	v.Reason = f.current.Reason
	if err != nil {
		v.Error = codexremote.ErrorCode(err)
	}
	f.status.Store(&v)
}

func (f *forwarder) disconnect() {
	if f.client != nil {
		f.client.Close()
		f.client = nil
	}
}

func (f *forwarder) run(ctx context.Context) {
	defer f.disconnect()
	backoff := time.Second
	for ctx.Err() == nil {
		delay, err := f.step(ctx)
		if err != nil {
			state := "blocked"
			if f.current.State == dispatching {
				state = "uncertain"
			}
			f.report(state, receipt{}, err)
			if err != codexremote.Code("unconfirmed_delivery") {
				f.disconnect()
			}
			delay = backoff
			backoff = min(30*time.Second, backoff*2)
		} else {
			backoff = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-f.wake:
		}
		timer.Stop()
	}
}

func (f *forwarder) step(ctx context.Context) (time.Duration, error) {
	jobs := f.pending.Load()
	if jobs == nil {
		return time.Second, nil
	}
	var uncertain, next, active *Batch
	for i := range jobs.index.Batches {
		b := &jobs.index.Batches[i]
		if b.State != "ready" {
			continue
		}
		switch jobs.states[b.ID] {
		case dispatching:
			if uncertain != nil {
				return 0, codexremote.Code("multiple_unconfirmed_deliveries")
			}
			uncertain = b
		case waiting:
			if next == nil && !f.paused.Load() {
				next = b
			}
		case answering:
			if active != nil {
				// A newer acknowledged turn takes display priority. This
				// closes only local observation, never a Desktop turn.
				if ok, err := f.store.has(active.ID, answering); err != nil {
					return 0, err
				} else if ok {
					r, err := f.load(*active)
					if err != nil {
						return 0, err
					}
					if err = f.finish(r, "superseded"); err != nil {
						return 0, err
					}
				}
			}
			active = b
		}
	}
	job := uncertain
	if job == nil {
		job = next
	}
	if job == nil {
		job = active
	}
	if job == nil {
		if f.idleSince.IsZero() {
			f.idleSince = time.Now()
		}
		if time.Since(f.idleSince) > 30*time.Second {
			f.disconnect()
		}
		f.report("idle", receipt{}, nil)
		return 5 * time.Second, nil
	}
	f.idleSince = time.Time{}
	b := *job
	state := jobs.states[b.ID]
	if exists, err := f.store.has(b.ID, state); err != nil || !exists {
		return 300 * time.Millisecond, err
	}
	f.current = receipt{Batch: b.ID, State: state}
	p, err := f.policy(b)
	if err != nil {
		return 0, err
	}
	var r receipt
	var refs []Frame
	if state != waiting {
		r, err = f.load(b)
		if err != nil {
			return 0, err
		}
		f.current = r
		if r.State == finished {
			return time.Second, f.store.move(b.ID, state, finished)
		}
		if r.State == answering {
			if r.Turn == "" || r.Sent <= 0 {
				return 0, codexremote.Code("invalid_delivery_receipt")
			}
			// A crash between the durable acknowledgement and marker
			// rename needs no network access and never repeats the send.
			if state == dispatching {
				return time.Second, f.acknowledge(b, p, r, r.Turn)
			}
			refs, err = f.watch(&r)
			if err != nil {
				return 0, err
			}
			if time.Now().UnixMilli() > max(r.Sent+150000, r.Until+30000) {
				return time.Second, f.publish(b, r, interrupted("timeout", p))
			}
			if r != f.current {
				if err = f.store.save(r); err != nil {
					return 0, err
				}
				f.current = r
			}
		} else if state != dispatching || r.State != dispatching || r.Turn != "" {
			return 0, codexremote.Code("invalid_delivery_receipt")
		}
	}
	if f.client == nil {
		f.report("connecting", receipt{}, nil)
		f.client, err = f.connect(ctx)
		if err != nil {
			return 0, err
		}
	}
	switch state {
	case dispatching:
		return time.Second, f.reconcile(ctx, b, p, r)
	case waiting:
		return time.Second, f.submit(ctx, b, p)
	default:
		f.report(answering, r, nil)
		return 700 * time.Millisecond, f.poll(ctx, b, p, r, refs)
	}
}

func (f *forwarder) poll(ctx context.Context, b Batch, p Profile, r receipt, refs []Frame) error {
	previous := r
	turns, err := f.client.Turns(ctx)
	if err != nil {
		return err
	}
	for _, t := range turns {
		if t.ID != r.Turn {
			continue
		}
		if t.Status == "failed" || t.Status == "cancelled" || (t.Status == "interrupted" && t.CompletedAt != nil) {
			return f.publish(b, r, interrupted("interrupted", p))
		}
		items, err := f.client.Items(ctx, r.Turn)
		if err != nil {
			return err
		}
		u, err := r.extract(items, t.Status == "completed", b, p, refs)
		if err != nil {
			return err
		}
		if u.stage != "" {
			return f.publish(b, r, u)
		}
		if r != previous {
			return f.store.save(r)
		}
		break
	}
	return nil
}

func (f *forwarder) finish(r receipt, reason string) error {
	r.State, r.Reason = finished, reason
	if err := f.store.save(r); err != nil {
		return err
	}
	if err := f.store.move(r.Batch, answering, finished); err != nil {
		return codexremote.Code("queue_finish_failed")
	}
	f.report(finished, r, nil)
	return nil
}

func (f *forwarder) publish(b Batch, r receipt, u update) error {
	if !u.layout.Valid() {
		return codexremote.Code("invalid_osd_scene")
	}
	raw, _ := json.Marshal([]any{u.stage, u.layout, u.reference, r.Until})
	stamp := hash(raw)
	if stamp == r.LastUpdate {
		if r != f.current {
			return f.store.save(r)
		}
		return nil
	}
	if r.Sequence >= 8192 {
		return f.finish(r, "update_limit")
	}
	r.Stage, r.Sequence, r.LastUpdate = u.stage, r.Sequence+1, stamp
	if u.stage == "final" || u.stage == "interrupted" {
		if err := f.finish(r, u.reason); err != nil {
			return err
		}
	} else {
		if err := f.store.save(r); err != nil {
			return err
		}
		f.report(answering, r, nil)
	}
	a := &Answer{Version: Version, Stage: u.stage, Sequence: r.Sequence, Route: b.Route, Batch: b.ID, Image: b.Frames[len(b.Frames)-1].ID,
		Reference: u.reference, Summary: u.layout.Summary, Position: u.layout.Position, Tags: u.layout.Tags, At: time.Now().UnixMilli()}
	if r.Until > a.At && u.stage != "final" && u.stage != "interrupted" {
		a.Until = r.Until
	}
	f.answer.Store(a)
	return nil
}

// Optional scoped follow-up from the Desktop's one-shot observation helper.
// The time window cannot be extended by a later update. No file here can
// select a destination, supply an answer or submit another question.
func (f *forwarder) watch(r *receipt) ([]Frame, error) {
	if !r.VisualLog {
		return nil, nil
	}
	var w struct {
		Batch  string  `json:"batch"`
		From   int64   `json:"fromMs"`
		Until  int64   `json:"untilMs"`
		Frames []Frame `json:"frames"`
	}
	err := rulefs.ReadJSON(filepath.Join(f.store.dir, "watch", r.Batch+".json"), 8192, &w)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	now := time.Now().UnixMilli()
	if err != nil || w.Batch != r.Batch || w.From < r.Sent-5000 || w.From > r.Sent+150000 || w.From > now+5000 ||
		w.Until <= w.From || w.Until > w.From+3600000 || len(w.Frames) > 3 ||
		(r.Until != 0 && (r.From != w.From || r.Until != w.Until)) {
		return nil, codexremote.Code("invalid_observation_window")
	}
	seen := make(map[string]bool)
	for _, ref := range w.Frames {
		if !ref.validReference(w.From, now) || seen[ref.ID] || ref.Observed >= w.Until {
			return nil, codexremote.Code("invalid_observation_reference")
		}
		seen[ref.ID] = true
	}
	r.From, r.Until = w.From, w.Until
	return w.Frames, nil
}
