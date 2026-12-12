package gamepad

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
)

func TestPrivateFrame(t *testing.T) {
	want := [12]byte{0x20, 0x80, 255, 10, 255, 127, 0, 128, 224, 255, 10, 0}
	if got := frame(press(70).Report); got != want {
		t.Fatalf("got %x want %x", got, want)
	}
}

type pipeListener struct {
	net.Listener
	next chan net.Conn
	done chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.next:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) Close() error { close(l.done); return nil }
func (l *pipeListener) dial() net.Conn {
	server, client := net.Pipe()
	l.next <- server
	return client
}

func TestPrivateStream(t *testing.T) {
	l := &pipeListener{next: make(chan net.Conn), done: make(chan struct{})}
	verifyStream(t, l, l.dial)
}

func verifyStream(t *testing.T, l net.Listener, dial func() net.Conn) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fixture{T: t, calls: make(chan call), done: make(chan error, 1)}
	snap := func() (foreground.Info, error) {
		if f.drift.Load() {
			return foreground.Info{}, nil
		}
		return foreground.Info{ProcessID: app.ProcessID, ExecutableName: app.ExecutableName, ExecutablePath: app.ExecutablePath}, nil
	}
	go func() { f.done <- servePrivateStream(ctx, l, snap, f.calls) }()
	check := func(cmd string) Result { return f.wait(f.send(Request{Op: cmd, Private: true})) }
	if s := check("status"); !s.OK || s.Backend != "private" || s.Slot != -1 || s.Player != 0 || s.ReaderConnected || !s.Neutral || s.Observed != nil {
		t.Fatal(s)
	}
	q := press(2000)
	q.Private = true
	if r := f.wait(f.send(q)); r.Code != "NO_READER" {
		t.Fatal(r)
	}
	connect := func() (net.Conn, <-chan [12]byte) {
		c := dial()
		t.Cleanup(func() { c.Close() })
		reports := make(chan [12]byte, 128)
		go func() {
			defer close(reports)
			for {
				var b [12]byte
				if _, e := io.ReadFull(c, b[:]); e != nil {
					return
				}
				select {
				case reports <- b:
				case <-ctx.Done():
					return
				}
			}
		}()
		return c, reports
	}
	next := func(frames <-chan [12]byte) [12]byte {
		t.Helper()
		select {
		case b, ok := <-frames:
			if !ok {
				t.Fatal("unexpected EOF")
			}
			return b
		case <-time.After(time.Second):
			t.Fatal("no frame")
		}
		return [12]byte{}
	}
	zero := [12]byte{}
	until := func(frames <-chan [12]byte, want [12]byte) {
		t.Helper()
		for i := 0; i < 20; i++ {
			if next(frames) == want {
				return
			}
		}
		t.Fatalf("no frame %x", want)
	}
	c, frames := connect()
	if next(frames) != zero || next(frames) != zero {
		t.Fatal("missing neutral greeting/heartbeat")
	}
	if s := check("status"); !s.ReaderConnected || s.Published == nil || *s.Published != (Report{}) {
		t.Fatal(s)
	}
	ch := f.send(q)
	until(frames, frame(q.Report))
	if s := check("status"); s.Neutral || *s.Published != q.Report || s.Observed != nil {
		t.Fatal(s)
	}
	if r := f.wait(f.send(q)); r.Code != "BUSY" {
		t.Fatal(r)
	}
	c.Close()
	if r := f.wait(ch); r.OK || r.Code != "READER_LOST" || !r.Neutral || r.ReaderConnected {
		t.Fatal(r)
	}
	_, frames = connect()
	if next(frames) != zero || next(frames) != zero {
		t.Fatal("replayed input")
	}
	ch = f.send(q)
	until(frames, frame(q.Report))
	f.drift.Store(true)
	if r := f.wait(ch); r.Code != "FOREGROUND_LOST" || !r.Neutral {
		t.Fatal(r)
	}
	until(frames, zero)
	f.drift.Store(false)
	q.MS = 80
	ch = f.send(q)
	until(frames, frame(q.Report))
	if r := f.wait(ch); !r.OK || !r.Neutral || r.Published == nil || *r.Published != q.Report {
		t.Fatal(r)
	}
	until(frames, zero)
	if s := check("stop"); !s.Detached || !s.Neutral || !s.OK {
		t.Fatal(s)
	}
	select {
	case err := <-f.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked")
	}
}

func TestPrivatePinRejectsViGEm(t *testing.T) {
	f := start(t, &fakePad{})
	q := press(60)
	q.Private = true
	for _, req := range []Request{q, {Op: "stop", Private: true}} {
		if r := f.wait(f.send(req)); r.Code != "BACKEND_MISMATCH" {
			t.Fatal(r)
		}
	}
	f.cancel()
	f.finished(true)
	if len(f.p.writes) != 1 || f.p.writes[0] != (Report{}) {
		t.Fatal(f.p.writes)
	}
}

func TestPrivateStalledReaderAndCompetingReader(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	p := &privatePad{conn: a, state: Report{Buttons: 2}}
	second, peer := net.Pipe()
	defer peer.Close()
	if err := p.connect(accepted{conn: second}); err != nil {
		t.Fatal(err)
	}
	if p.conn != a || p.state.Buttons != 2 {
		t.Fatal("second reader displaced active one")
	}
	if _, err := peer.Read(make([]byte, 12)); err != io.EOF {
		t.Fatal("expected competing reader rejection", err)
	}
	if err := p.write(p.state); err == nil || p.conn != nil || p.state != (Report{}) {
		t.Fatal("unresponsive reader did not reset", err)
	}
}
