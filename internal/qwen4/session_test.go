package qwen4

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func replayFixture(t *testing.T) *Source {
	t.Helper()
	root := t.TempDir()
	im := image.NewRGBA(image.Rect(0, 0, 1, 2))
	im.SetRGBA(0, 0, color.RGBA{1, 2, 3, 255})
	im.SetRGBA(0, 1, color.RGBA{4, 5, 6, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "frame.png"), b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	src, err := Replay(root)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestReplay(t *testing.T) {
	src := replayFixture(t)
	o, err := replay(src.root, "frame.png")
	if err != nil || !bytes.Equal(o.pixels, []byte{6, 5, 4, 255, 3, 2, 1, 255}) || o.Evidence != nil {
		t.Fatalf("bad offline layout: %v", err)
	}
	_ = os.Symlink("frame.png", filepath.Join(src.root, "link.png"))
	for _, s := range []string{"", "../frame.png", "/frame.png", "link.png", "./frame.png", "frame.png:alt", `..\frame.png`} {
		if _, err := replay(src.root, s); err == nil {
			t.Fatalf("allowed file %q", s)
		}
	}
}

type spyEngine struct {
	calls   []branch
	encodes int
	text    string
	fail    error
	started chan struct{}
	drain   chan struct{}
}

func (e *spyEngine) prepare(_ context.Context, w, h int, b []byte) error {
	if len(b) != w*h*4 || len(b) == 0 {
		return ErrVision
	}
	e.encodes++
	return nil
}

func (e *spyEngine) ask(ctx context.Context, b branch) (Answer, error) {
	if im := b.image; im != nil {
		if err := e.prepare(ctx, im.width, im.height, im.pixels); err != nil {
			return Answer{}, err
		}
	}
	e.calls = append(e.calls, b)
	if b.prompt == "wait" {
		close(e.started)
		<-ctx.Done()
		select {
		case <-e.drain:
		case <-time.After(2 * time.Second):
		}
		// Even a worker that emits a late success cannot publish it.
		return Answer{Text: "late"}, nil
	}
	return Answer{Text: e.text}, e.fail
}

type fixtureReader struct {
	items  []evidencepull.Header
	opts   []evidencereader.Options
	closed bool
}

func (r *fixtureReader) Next(_ context.Context, o evidencereader.Options) (evidencepull.Header, error) {
	r.opts = append(r.opts, o)
	h := r.items[0]
	r.items = r.items[1:]
	return h, nil
}
func (r *fixtureReader) Close(context.Context) error { r.closed = true; return nil }

func fixtureHeader(seq, epoch uint64) evidencepull.Header {
	var h evidencepull.Header
	h.RunID, h.ReaderID, h.Kind, h.Sequence = "evr_test", "evp_test", "frame", seq
	h.Width, h.Height, h.Pixels = 1, 1, []byte{1, 2, 3, 255}
	h.Source = &videocapture.Source{Epoch: epoch, Monitor: "one"}
	h.SHA256 = "same"
	h.After = 100
	return h
}

func TestFreshVerification(t *testing.T) {
	for _, epoch := range []uint64{1, 3} {
		first := fixtureHeader(1, 1)
		gap := evidencepull.Header{After: 100}
		gap.Kind = "gap"
		r := &fixtureReader{items: []evidencepull.Header{first, gap, fixtureHeader(2, epoch)}}
		e := &spyEngine{text: "YES"}
		s, err := newSession(&Source{reader: r}, e)
		if err != nil {
			t.Fatal(err)
		}
		run := func(q Request, want error) Result {
			t.Helper()
			got := s.run(context.Background(), q, nil)
			if got.Code != failure(q.ID, want).Code {
				t.Fatalf("%s: %+v", q.Op, got)
			}
			return got
		}
		o := run(Request{Op: "observe"}, nil)
		if e.encodes != 0 {
			t.Fatal("eager encode")
		}
		handle := o.Frame.Handle
		ask := Request{Op: "ask", Frame: handle, Prompt: "private history", Limit: 32}
		run(ask, nil)
		run(ask, nil)
		if e.encodes != 1 || e.calls[0].warm || !e.calls[1].warm || e.calls[0].key != e.calls[1].key {
			t.Fatal("bad sharing")
		}
		proof := Request{Op: "verify", Frame: handle, Condition: "A blue panel is visible."}
		run(proof, ErrGap)
		run(ask, ErrStale)
		if epoch == 1 {
			result := run(proof, nil)
			if result.Verdict != "YES" || result.Frame.Handle == handle || e.encodes != 2 {
				t.Fatal("not a fresh proof")
			}
			b := e.calls[2]
			if result.ProofPrompt != b.prompt {
				t.Fatal("proof prompt differs from model input")
			}
			if !b.independent || b.warm || b.key == e.calls[0].key || strings.Contains(b.prompt, ask.Prompt) || b.limit != maxIPCOutputTokens {
				t.Fatal("history leak")
			}
		} else {
			run(proof, ErrChanged)
			if e.encodes != 1 || len(e.calls) != 2 {
				t.Fatal("ran proof after epoch transition")
			}
		}
		if r.opts[0].Fresh || !r.opts[1].Fresh || r.opts[2].Fresh {
			t.Fatal("advanced proof barrier")
		}
		run(ask, ErrStale)
		run(proof, ErrStale)
		run(Request{Op: "detach"}, nil)
		if !r.closed {
			t.Fatal("lease leak")
		}
	}
}

func TestNewFrameInvalidatesEvenOnFailure(t *testing.T) {
	engine := &spyEngine{text: "unexpected prose"}
	s, _ := newSession(replayFixture(t), engine)
	run := func(q Request) Result { return s.run(context.Background(), q, nil) }
	observe := Request{Op: "observe", File: "frame.png"}
	first := run(observe).Frame
	second := run(observe).Frame
	if first.Handle == second.Handle || first.Digest != second.Digest {
		t.Fatal("bad frame handle identity")
	}
	if r := run(Request{Op: "ask", Frame: first.Handle}); r.Code != ErrStale.Error() {
		t.Fatal("old frame still usable")
	}
	if r := run(Request{Op: "verify", Frame: second.Handle, File: "frame.png", Condition: "A panel is visible."}); r.Code != ErrVerdict.Error() || r.Verdict != "" {
		t.Fatal("accepted prose")
	}
	third := run(observe).Frame
	if r := run(Request{Op: "observe", File: "missing.png"}); r.Code != ErrReplay.Error() {
		t.Fatal(r)
	}
	if r := run(Request{Op: "ask", Frame: third.Handle}); r.Code != ErrStale.Error() {
		t.Fatal("reused prior picture")
	}
}

func TestProtocolGrammar(t *testing.T) {
	for _, q := range []string{
		`{}`, `{"id":1,"id":2,"op":"observe"}`, `{"id":1,"op":"ask","frame":"x","limit":0,"prompt":"test"}`,
		`{"id":1,"op":"observe","Fresh":true}`, `{"id":1,"op":"verify","frame":"x","condition":"x","prompt":"prior"}`,
		`{"id":1,"op":"observe","waitMs":null}`, `{"id":1,"op":"click"}`, `{"id":1,"op":"cancel","target":2}`,
		`{"id":1,"op":"observe","timeoutMs":120001}`, `{"id":1,"op":"observe"}{}`, `{"id":1,"op":"ask","file":"a"}`,
	} {
		if _, err := parseRequest([]byte(q)); err == nil {
			t.Fatalf("accepted %s", q)
		}
	}
}

type client struct {
	t    *testing.T
	in   *json.Encoder
	out  *json.Decoder
	done chan error
}

func startClient(t *testing.T, e *spyEngine) *client {
	src := replayFixture(t)
	s, _ := newSession(src, e)
	input, in := io.Pipe()
	out, output := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	c := &client{t, json.NewEncoder(in), json.NewDecoder(out), make(chan error, 1)}
	go func() {
		c.done <- s.serve(ctx, Identity{}, input, output)
		output.Close()
		input.Close()
	}()
	t.Cleanup(func() { cancel(); in.Close(); out.Close() })
	var ready struct{ Protocol, Mode string }
	if err := c.out.Decode(&ready); err != nil || ready.Protocol != Protocol || ready.Mode != "replay" {
		t.Fatalf("bad ready: %v", err)
	}
	return c
}

func (c *client) send(req Request) {
	c.t.Helper()
	if err := c.in.Encode(req); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) receive(id int64, want error) Result {
	c.t.Helper()
	var r Result
	if err := c.out.Decode(&r); err != nil || r.ID != id || r.Code != failure(id, want).Code || r.Event != "result" {
		c.t.Fatalf("expected %d %v got %+v %v", id, want, r, err)
	}
	return r
}

func TestIPCConcurrentControl(t *testing.T) {
	for _, op := range []string{"cancel", "replace", "timeout", "close"} {
		t.Run(op, func(t *testing.T) {
			e := &spyEngine{started: make(chan struct{}), drain: make(chan struct{})}
			c := startClient(t, e)
			c.send(Request{ID: 1, Op: "observe", File: "frame.png"})
			h := c.receive(1, nil).Frame.Handle
			q := Request{ID: 2, Op: "ask", Frame: h, Prompt: "wait", Limit: 10}
			if op == "timeout" {
				q.TimeoutMS = 50
			}
			c.send(q)
			select {
			case <-e.started:
			case <-time.After(2 * time.Second):
				t.Fatal("worker did not start")
			}
			switch op {
			case "cancel":
				c.send(Request{ID: 3, Op: "cancel", Target: 2})
				c.receive(3, nil)
			case "replace":
				c.send(Request{ID: 3, Op: "observe", File: "frame.png"})
				c.send(Request{ID: 4, Op: "observe", File: "frame.png"})
				c.receive(3, ErrReplaced)
			case "close":
				c.send(Request{ID: 3, Op: "close"})
			}
			close(e.drain)
			want := ErrCancelled
			if op == "timeout" {
				want = ErrDeadline
			}
			if op == "replace" {
				want = ErrReplaced
			}
			if r := c.receive(2, want); r.Answer != nil {
				t.Fatal("late answer escaped")
			}
			if op == "replace" {
				if r := c.receive(4, nil); r.Frame.Handle == h {
					t.Fatal("handle reused")
				}
			}
			if op == "close" {
				c.receive(3, nil)
			} else {
				q.ID = 5
				c.send(q)
				c.receive(5, ErrStale)
				c.send(Request{ID: 6, Op: "close"})
				c.receive(6, nil)
			}
			if err := <-c.done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIPCFailClosed(t *testing.T) {
	e := &spyEngine{fail: errors.Join(ErrLanguage, errors.New("private diagnostic"))}
	c := startClient(t, e)
	c.send(Request{ID: 1, Op: "observe", File: "frame.png"})
	h := c.receive(1, nil).Frame.Handle
	c.send(Request{ID: 1, Op: "drop", Frame: h})
	c.receive(1, ErrRequest)
	c.send(Request{ID: 2, Op: "ask", Frame: h, Prompt: "test", Limit: 8})
	if r := c.receive(2, ErrLanguage); !r.Fatal || r.Answer != nil {
		t.Fatal("failure not terminal")
	}
	if err := <-c.done; err == nil {
		t.Fatal("worker silently replaced")
	}
}
