package intent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"log"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	Quiet    = time.Second
	maxDelay = 750 * time.Millisecond
)

type Press struct {
	// Let WGC start on key-down. The message thread commits a short press
	// on release or discards the in-memory observation on a long hold.
	release  <-chan bool
	Serial   uint64
	At       time.Time
	Profile  Profile
	Identity foreground.Identity
	Window   uintptr
	Epoch    uint64
	Cursor   *Point
}

// Check focus before capture. WGC records the frame's own foreground before
// encoding the JPEG. Later focus changes must not invalidate that evidence.
type Source interface {
	Current(Press) bool
	Selection() (*rules.Store, error)
	Capture(context.Context, capture.Request) (capture.Result, error)
}

type Observation struct {
	Rule  rules.Identity
	Frame Frame
	Data  []byte
}

func Observe(p Press, source Source) (Observation, error) {
	if time.Since(p.At) > maxDelay || !source.Current(p) {
		return Observation{}, errors.New("stale_press")
	}
	view, err := source.Selection()
	if err != nil {
		return Observation{}, fmt.Errorf("rule_selection: %w", err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), p.At.Add(3*time.Second))
	defer cancel()
	r, err := source.Capture(ctx, capture.Request{Profile: capture.ProfileNativeJPEG, IncludeCursor: true})
	if err != nil {
		return Observation{}, fmt.Errorf("capture: %w", err)
	}
	if err = validateCapture(p, r); err != nil {
		return Observation{}, err
	}
	resolved, err := view.ResolveCapture(ctx, r.Foreground.ExecutableName)
	if err != nil {
		return Observation{}, fmt.Errorf("verify_rule: %w", err)
	}
	rule := rules.Identity{ID: resolved.ID, Generation: resolved.Generation}
	if resolved.Status != rules.StatusMatched || resolved.SchemaVersion != 7 || rule.ID != p.Profile.Executable || rule.Validate() != nil {
		return Observation{}, errors.New("rule_mismatch")
	}
	current, err := source.Selection()
	if err != nil {
		return Observation{}, err
	}
	now, err := current.Activation(rule.ID)
	if err != nil || now.Generation != rule.Generation {
		return Observation{}, errors.New("rule_changed")
	}
	return Observation{Rule: rule, Frame: Frame{Pressed: p.At.UnixMilli(), Observed: r.Foreground.ObservedAt.UnixMilli(), Cursor: p.Cursor, Width: r.Width, Height: r.Height}, Data: r.Content}, nil
}

func validateCapture(p Press, r capture.Result) error {
	if !p.Identity.Matches(r.Foreground) || !p.Profile.Accepts(r.Foreground) {
		return errors.New("foreground_mismatch")
	}
	if age := r.Foreground.ObservedAt.Sub(p.At); age < 0 || age > maxDelay {
		return errors.New("stale_frame")
	}
	if r.Profile != capture.ProfileNativeJPEG || !r.IncludeCursor || r.ValidateEncoding() != nil || len(r.Content) > MaxImage {
		return errors.New("capture_format")
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(r.Content))
	if err != nil || size.Width != r.Width || size.Height != r.Height || r.Width != r.Monitor.Width || r.Height != r.Monitor.Height {
		return errors.New("capture_dimensions")
	}
	return nil
}

type Notice struct {
	press    Press
	frame    Frame
	rule     rules.Identity
	State    string `json:"state"`
	Batch    string `json:"batch"`
	Count    int    `json:"count"`
	Revision string `json:"revision"`
}

type recorder struct {
	store    *Store
	notify   func(Notice)
	previous Press
	batch    Batch
	failed   bool
}

func (w *recorder) report(state string) {
	n := Notice{press: w.previous, rule: w.batch.Rule, State: state, Batch: w.batch.ID, Revision: w.store.index.Revision}
	if b := w.store.last(); b != nil && b.ID == w.batch.ID {
		n.Count = len(b.Frames)
		n.frame = b.Frames[len(b.Frames)-1]
	}
	w.notify(n)
}

func (w *recorder) seal() error {
	if w.batch.ID == "" {
		return nil
	}
	if b := w.store.last(); b != nil && b.ID == w.batch.ID {
		if b.State == "open" {
			b.State = "ready"
			if w.failed {
				b.State = "failed"
			}
			if err := w.store.publish(); err != nil {
				return err
			}
		}
		log.Printf("batch=%s state=%s frames=%d", b.ID, b.State, len(b.Frames))
		w.report(b.State)
	} else {
		w.report("failed")
	}
	w.batch = Batch{}
	w.failed = false
	return nil
}

func (w *recorder) add(p Press, o Observation, observationErr error) error {
	prev := w.previous
	if p.At.Sub(prev.At) >= Quiet || p.Epoch != prev.Epoch || p.Identity != prev.Identity || p.Profile != prev.Profile || p.Window != prev.Window ||
		(observationErr == nil && w.batch.Rule.ID != "" && w.batch.Rule != o.Rule) {
		if err := w.seal(); err != nil {
			return err
		}
	}
	w.previous = p
	if w.batch.ID == "" {
		w.batch = Batch{ID: newID(), Route: p.Profile.Route, PID: p.Identity.ProcessID}
	}
	if observationErr != nil {
		// A comparison with a missing image must not be silently delivered.
		w.failed = true
		log.Printf("batch=%s capture_failed=%v", w.batch.ID, observationErr)
		w.report("failed")
		return nil
	}
	w.batch.Rule = o.Rule
	if err := w.store.append(w.batch, o.Frame, o.Data); err != nil {
		return err
	}
	if last := w.store.last(); last == nil || last.ID != w.batch.ID {
		// All 90 retained frames are in flight. Never publish a partial
		// comparison if space becomes available inside the same burst.
		w.failed = true
		log.Printf("batch=%s retention_full", w.batch.ID)
		w.report("failed")
		return nil
	}
	log.Printf("batch=%s observed_ms=%d committed_ms=%d", w.batch.ID, o.Frame.Observed-o.Frame.Pressed, time.Since(p.At).Milliseconds())
	w.report("collecting")
	return nil
}

// Run serializes native capture and commit in key order. The timer starts at
// key-down, not when encoding finishes. Already queued keys win over expiry.
func Run(s *Store, keys <-chan Press, observe func(Press) (Observation, error), notify func(Notice)) error {
	w := recorder{store: s, notify: notify}
	w.report("idle")
	var timer *time.Timer
	var due <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var p Press
		var ok bool
		select {
		case p, ok = <-keys:
		case <-due:
			due = nil
			select {
			case p, ok = <-keys:
			default:
				if err := w.seal(); err != nil {
					return err
				}
				continue
			}
		}
		if !ok {
			// Stop during the quiet interval never publishes early.
			if w.batch.ID != "" && time.Since(w.previous.At) < Quiet {
				w.failed = true
			}
			return w.seal()
		}
		o, err := observe(p)
		if p.release != nil && !<-p.release {
			// A long press is not a frame. Close the prior comparison so a
			// later short press cannot append to a cancelled batch.
			if err = w.seal(); err != nil {
				return err
			}
			due = nil
			continue
		}
		if err = w.add(p, o, err); err != nil {
			return err
		}
		remaining := time.Until(p.At.Add(Quiet))
		if timer == nil {
			timer = time.NewTimer(remaining)
		} else {
			timer.Reset(remaining)
		}
		due = timer.C
	}
}
