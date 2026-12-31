package intent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"

	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/rulefs"
)

// A marker is the cancellation linearization point. A receipt is the
// write-ahead record for the single permitted network submission. Never
// reconstruct either from the state of a conversation alone.
type receipt struct {
	FramesHash string         `json:"framesHash,omitempty"`
	OSD        *DisplayPolicy `json:"osd,omitempty"`
	Batch      string         `json:"batch"`
	Binding    string         `json:"binding"`
	Route      string         `json:"route"`
	ThreadHash string         `json:"threadHash"`
	ClientID   string         `json:"clientId"`
	Digest     string         `json:"digest"`
	Expected   string         `json:"expectedTurnId,omitempty"`
	Turn       string         `json:"turnId,omitempty"`
	State      string         `json:"state"`
	Created    int64          `json:"createdMs"`
	Sent       int64          `json:"sentMs,omitempty"`
	VisualLog  bool           `json:"visualLog"`
	Sequence   uint32         `json:"sequence,omitempty"`
	Stage      string         `json:"stage,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	LastUpdate string         `json:"lastUpdate,omitempty"`
	Viewed     int            `json:"viewed,omitempty"`
	View       string         `json:"view,omitempty"`
	Anchor     string         `json:"anchor,omitempty"`
	From       int64          `json:"fromMs,omitempty"`
	Until      int64          `json:"untilMs,omitempty"`
}

func (s *Store) marker(id, state string) string { return filepath.Join(s.dir, "queue", id+"."+state) }
func (s *Store) record(id string) string        { return filepath.Join(s.dir, "receipts", id+".json") }
func (s *Store) has(id, state string) (bool, error) {
	info, err := os.Lstat(s.marker(id, state))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return false, codexremote.Code("invalid_queue_marker")
	}
	return true, nil
}

func (s *Store) pinned(id string) (bool, error) {
	// In-flight markers move only in this direction. Check the earlier
	// state first to avoid missing a concurrent acknowledgement.
	if ok, err := s.has(id, dispatching); ok || err != nil {
		return ok, err
	}
	return s.has(id, answering)
}

func (s *Store) move(id, from, to string) error {
	return sharingRetry(func() error { return os.Rename(s.marker(id, from), s.marker(id, to)) }, runtime.GOOS == "windows")
}

func (s *Store) save(r receipt) error {
	if !validID(r.Batch) || publishJSON(s.record(r.Batch), r) != nil {
		return codexremote.Code("receipt_write_failed")
	}
	return nil
}

func (f *forwarder) load(b Batch) (receipt, error) {
	var r receipt
	if rulefs.ReadJSON(f.store.record(b.ID), 8192, &r) != nil || r.Batch != b.ID || r.Binding != b.Binding ||
		r.Route != b.Route || r.ThreadHash != hash([]byte(f.binding.Thread)) || !codexremote.ValidUUID(r.ClientID) ||
		(r.FramesHash != "" && r.FramesHash != frameDigest(b)) || len(r.Digest) != 64 || r.Created <= 0 || r.Viewed < 0 || r.Viewed > len(b.Frames) ||
		(r.Expected != "" && !codexremote.ValidUUID(r.Expected)) || (r.Turn != "" && (!codexremote.ValidUUID(r.Turn) || (r.Expected != "" && r.Expected != r.Turn))) {
		return receipt{}, codexremote.Code("invalid_delivery_receipt")
	}
	return r, nil
}

// Re-check the disk index while retention is excluded. The UI may cancel
// until the waiting marker is claimed, including during host preflight.
func (f *forwarder) reserve(b Batch, r receipt) (bool, error) {
	s := f.store
	s.guard.Lock()
	defer s.guard.Unlock()
	if f.paused.Load() {
		return false, nil
	}
	if _, err := f.policy(b); err != nil {
		return false, err
	}
	var index Index
	if rulefs.ReadJSON(filepath.Join(s.dir, "index.json"), 256<<10, &index) != nil || index.validate() != nil {
		return false, codexremote.Code("invalid_intent_index")
	}
	if !sameBatch(index, b) {
		return false, nil
	}
	if _, err := os.Lstat(s.record(b.ID)); !errors.Is(err, os.ErrNotExist) {
		return false, codexremote.Code("existing_delivery_receipt")
	}
	if err := s.move(b.ID, waiting, dispatching); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, codexremote.Code("reservation_failed")
	}
	// A missing or damaged record after this point can never be sent again.
	if err := s.save(r); err != nil {
		return false, err
	}
	return true, nil
}

func sameBatch(i Index, b Batch) bool {
	for _, other := range i.Batches {
		if other.ID != b.ID {
			continue
		}
		return b.State == "ready" && reflect.DeepEqual(other, b)
	}
	return false
}

func (f *forwarder) submit(ctx context.Context, b Batch, p Profile) error {
	expected, err := f.client.Plan(ctx)
	if err != nil {
		return err
	}
	if err := verifyFrames(f.store.dir, b); err != nil {
		return err
	}
	text, err := prompt(f.pcDir, b, p, expected != "")
	if err != nil {
		return err
	}
	r := receipt{Batch: b.ID, Binding: b.Binding, Route: b.Route, ThreadHash: hash([]byte(f.binding.Thread)), ClientID: codexremote.NewID(), State: dispatching,
		FramesHash: frameDigest(b), OSD: &p.OSD, Digest: hash([]byte(text)), Expected: expected, Created: time.Now().UnixMilli(), VisualLog: p.VisualLog}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	ok, err := f.reserve(b, r)
	if err != nil || !ok {
		return err
	}
	f.report("dispatching", r, nil)
	turn, err := f.client.Submit(ctx, expected, r.ClientID, text)
	if err != nil {
		return err
	}
	return f.acknowledge(b, p, r, turn)
}

func (f *forwarder) acknowledge(b Batch, p Profile, r receipt, turn string) error {
	if !codexremote.ValidUUID(turn) || (r.Expected != "" && turn != r.Expected) {
		return codexremote.Code("steer_turn_changed")
	}
	if r.State == dispatching {
		r.Turn = turn
		r.State = answering
		r.Sent = time.Now().UnixMilli()
		if err := f.store.save(r); err != nil {
			return err
		}
	}
	if err := f.store.move(b.ID, dispatching, answering); err != nil {
		return codexremote.Code("acknowledgement_failed")
	}
	f.report(answering, r, nil)
	return f.publish(b, r, message("accepted", "已將畫面路徑送到對話，等候 Codex 讀圖。", p))
}

// Lost reply or interrupted process: read back the unique client ID and the
// exact text. clientUserMessageId is correlation, not server deduplication.
func (f *forwarder) reconcile(ctx context.Context, b Batch, p Profile, r receipt) error {
	if r.State != dispatching || r.Turn != "" {
		return codexremote.Code("invalid_delivery_receipt")
	}
	turns, err := f.client.Turns(ctx)
	if err != nil {
		return err
	}
	found := ""
	for _, turn := range turns {
		if r.Expected != "" && turn.ID != r.Expected {
			continue
		}
		items, err := f.client.Items(ctx, turn.ID)
		if err != nil {
			return err
		}
		for _, item := range items {
			match, err := r.match(item)
			if err != nil {
				return err
			}
			if !match {
				continue
			}
			if found != "" {
				return codexremote.Code("duplicate_codex_submission")
			}
			found = turn.ID
		}
	}
	if found == "" {
		return codexremote.Code("unconfirmed_delivery")
	}
	return f.acknowledge(b, p, r, found)
}

// Called only from the local interactive management command with the
// exclusive instance lock. Retire a named batch without replay or recall.
func Retire(dir, id string) error {
	if !validID(id) {
		return codexremote.Code("invalid_batch")
	}
	s := Store{dir: dir}
	for _, state := range []string{dispatching, answering, waiting} {
		found, err := s.has(id, state)
		if err != nil {
			return err
		}
		if found {
			// The marker is authoritative even when a receipt was lost.
			return s.move(id, state, cancelled)
		}
	}
	return codexremote.Code("batch_not_active")
}

// A target change must never redirect outstanding work, including a press
// that sealed just as the old listener was shutting down.
func CanBind(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "index.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	q, err := newQueue(dir)
	if err != nil {
		return codexremote.Code("invalid_intent_queue")
	}
	for _, state := range q.snapshot.States {
		if state == dispatching || state == answering || state == waiting {
			return codexremote.Code("active_batches")
		}
	}
	return nil
}
