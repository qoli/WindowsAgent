package qwen4

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const maxRequest = 64 << 10

var fields = map[string]string{
	"attach":  "runId fps timeoutMs",
	"detach":  "timeoutMs",
	"observe": "file fresh waitMs maxAgeMs timeoutMs",
	"ask":     "frame prompt limit timeoutMs",
	"verify":  "frame condition file waitMs maxAgeMs timeoutMs",
	"drop":    "frame",
	"cancel":  "target",
	"close":   "",
}

func parseRequest(b []byte) (Request, error) {
	var q Request
	if !utf8.Valid(b) || strictjson.Validate(b) != nil || json.Unmarshal(b, &q) != nil || q.ID < 1 || q.ID > 1<<53-1 {
		return Request{}, ErrRequest
	}
	list, ok := fields[q.Op]
	if !ok || q.TimeoutMS < 0 || q.TimeoutMS > 120000 {
		return q, ErrRequest
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return q, ErrRequest
	}
	allowed := " id op " + list + " "
	for k, v := range raw {
		if k == "" || strings.Contains(k, " ") || !strings.Contains(allowed, " "+k+" ") || bytes.Equal(v, []byte("null")) {
			return q, ErrRequest
		}
	}
	if q.Op == "cancel" && (q.Target < 1 || q.Target >= q.ID) || (q.Op == "ask" || q.Op == "verify" || q.Op == "drop") && q.Frame == "" {
		return q, ErrRequest
	}
	if q.Op == "ask" && (q.Limit < 1 || q.Limit > maxIPCOutputTokens || strings.TrimSpace(q.Prompt) == "" || len(q.Prompt) > maxPromptBytes) {
		return q, ErrPrompt
	}
	if q.Op == "verify" && (strings.TrimSpace(q.Condition) == "" || len(q.Condition) > maxPromptBytes-256) {
		return q, ErrPrompt
	}
	if q.TimeoutMS == 0 {
		q.TimeoutMS = 30000
	}
	return q, nil
}

type input struct {
	q   Request
	err error
}

func scan(in io.Reader, out chan<- input, done <-chan struct{}) {
	defer close(out)
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 4096), maxRequest)
	for s.Scan() {
		q, err := parseRequest(s.Bytes())
		select {
		case out <- input{q, err}:
		case <-done:
			return
		}
	}
	if s.Err() != nil {
		select {
		case out <- input{err: io.ErrUnexpectedEOF}:
		case <-done:
		}
	}
}

type operation struct {
	req    Request
	ctx    context.Context
	cancel context.CancelFunc
	reason error
}

func begin(ctx context.Context, q Request) *operation {
	life, cancel := context.WithTimeout(ctx, time.Duration(q.TimeoutMS)*time.Millisecond)
	return &operation{req: q, ctx: life, cancel: cancel}
}

func (a *operation) stop(reason error) {
	if a.reason == nil {
		a.reason = reason
	}
	a.cancel()
}

func (a *operation) replaceable() bool { return a.req.Op == "observe" || a.req.Op == "ask" }

// Serve owns both workers and the lease until EOF, close or a terminal
// failure. There is never an inference queue. Only the newest pending
// observation may wait while the previous operation is draining.
func (n *Native) Serve(ctx context.Context, src *Source, in io.Reader, out io.Writer) error {
	if !n.claimed.CompareAndSwap(false, true) {
		return ErrBusy
	}
	defer n.Close()
	s, err := newSession(src, n)
	if err != nil {
		return err
	}
	return s.serve(ctx, n.plan.identity, in, out)
}

func (s *session) serve(ctx context.Context, id Identity, in io.Reader, out io.Writer) (retErr error) {
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.source.close(end); retErr == nil {
			retErr = err
		}
	}()
	w := json.NewEncoder(out)
	if err := w.Encode(struct {
		Event    string   `json:"event"`
		Protocol string   `json:"protocol"`
		Mode     string   `json:"mode"`
		Runtime  Identity `json:"runtime"`
	}{"ready", Protocol, s.source.mode(), id}); err != nil {
		return err
	}
	scanDone := make(chan struct{})
	defer close(scanDone)
	commands := make(chan input)
	go scan(in, commands, scanDone)
	finished := make(chan Result, 1)
	listening := make(chan int64, 1)
	var active, pending *operation
	var last, closeID int64
	defer func() {
		if pending != nil {
			pending.cancel()
		}
		if active != nil {
			active.cancel()
			<-finished
		}
	}()
	start := func(a *operation) {
		active = a
		go func() { finished <- s.run(a.ctx, a.req, func() { listening <- a.req.ID }) }()
	}
	reply := func(r Result) error { return w.Encode(r) }
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-listening:
			if active != nil && active.req.ID == event && active.ctx.Err() == nil {
				if err := reply(Result{Event: "listening", ID: event}); err != nil {
					return err
				}
			}
		case result := <-finished:
			a := active
			active = nil
			reason := a.reason
			if reason == nil {
				reason = a.ctx.Err()
			}
			a.cancel()
			if reason != nil && !result.Fatal {
				s.invalidate()
				if a.req.Op == "attach" && s.source.reader != nil {
					end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					_ = s.source.close(end)
					cancel()
				}
				result = failure(a.req.ID, reason)
			}
			if err := reply(result); err != nil {
				return err
			}
			if result.Fatal {
				if pending != nil {
					_ = reply(failure(pending.req.ID, ErrCancelled))
				}
				if closeID != 0 {
					_ = reply(failure(closeID, ErrCancelled))
				}
				return errors.New(result.Code)
			}
			if closeID != 0 {
				return s.finish(ctx, w, closeID)
			}
			if pending != nil {
				next := pending
				pending = nil
				start(next)
			}
		case msg, ok := <-commands:
			if !ok {
				return nil
			}
			if msg.err == io.ErrUnexpectedEOF {
				return ErrRequest
			}
			q := msg.q
			if msg.err != nil || q.ID <= last {
				err := msg.err
				if err == nil {
					err = ErrRequest
				}
				if err := reply(failure(q.ID, err)); err != nil {
					return err
				}
				continue
			}
			last = q.ID
			switch q.Op {
			case "close":
				if pending != nil {
					pending.cancel()
					if err := reply(failure(pending.req.ID, ErrCancelled)); err != nil {
						return err
					}
					pending = nil
				}
				if active == nil {
					return s.finish(ctx, w, q.ID)
				}
				closeID = q.ID
				commands = nil
				active.stop(ErrCancelled)
			case "cancel":
				var err error
				switch {
				case pending != nil && pending.req.ID == q.Target:
					pending.cancel()
					if err := reply(failure(q.Target, ErrCancelled)); err != nil {
						return err
					}
					pending = nil
				case active != nil && active.req.ID == q.Target && active.reason == nil:
					active.stop(ErrCancelled)
				default:
					err = ErrInactive
				}
				if err := reply(failure(q.ID, err)); err != nil {
					return err
				}
			default:
				if active == nil {
					start(begin(ctx, q))
				} else if q.Op == "observe" && active.replaceable() {
					active.stop(ErrReplaced)
					if pending != nil {
						pending.cancel()
						if err := reply(failure(pending.req.ID, ErrReplaced)); err != nil {
							return err
						}
					}
					pending = begin(ctx, q)
				} else if err := reply(failure(q.ID, ErrBusy)); err != nil {
					return err
				}
			}
		}
	}
}

func (s *session) finish(ctx context.Context, w *json.Encoder, id int64) error {
	end, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := s.source.close(end)
	if err != nil {
		_ = w.Encode(failure(id, ErrSource))
		return err
	}
	return w.Encode(failure(id, nil))
}
