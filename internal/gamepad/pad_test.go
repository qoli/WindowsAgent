package gamepad

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/foreground"
)

var app = foreground.Identity{ProcessID: 17, ExecutableName: "test.exe", ExecutablePath: `C:\Test\test.exe`}

type fakePad struct {
	writes                             []Report
	state                              Report
	broken, failRelease, stale, closed bool
}

func (p *fakePad) write(v Report) error {
	p.writes = append(p.writes, v)
	if p.failRelease && v == (Report{}) {
		return errors.New("no release")
	}
	if !p.stale {
		p.state = v
	}
	if p.broken && v != (Report{}) {
		return errors.New("injection failed")
	}
	return nil
}
func (p *fakePad) read() (Report, error) { return p.state, nil }
func (p *fakePad) close() error          { p.closed = true; return nil }

func TestReport(t *testing.T) {
	if unsafe.Sizeof(Report{}) != 12 || unsafe.Offsetof(Report{}.LX) != 4 || unsafe.Offsetof(Report{}.RY) != 10 {
		t.Fatal("XUSB layout")
	}
	for name, want := range map[string]uint16{"DPAD_RIGHT": 8, "DPAD_DOWN": 2, "VIEW,Y": 0x8020, "back": 0x20, "A,B,x,y": 0xf000, "LB,RB,LS,RS": 0x03c0, "START": 16, "MENU": 16, "": 0} {
		v, e := Buttons(name)
		if e != nil || v != want {
			t.Fatal(name, v, e)
		}
	}
	for _, n := range []string{"A,A", "BACK,VIEW", "GUIDE", "A,", "???", ",X"} {
		if _, e := Buttons(n); e == nil {
			t.Fatal(n)
		}
	}
	for _, r := range []Request{
		{Op: "press", MS: 29, Expected: app, Report: Report{Buttons: 1}},
		{Op: "press", MS: 2001, Expected: app, Report: Report{LX: 1}},
		{Op: "press", MS: 100, Expected: app},
		{Op: "press", MS: 100, Report: Report{Buttons: 8}},
		{Op: "press", MS: 100, Expected: app, Report: Report{Buttons: 3}},
		{Op: "press", MS: 100, Expected: app, Report: Report{Buttons: 12}},
		{Op: "press", MS: 100, Expected: app, Report: Report{Buttons: 0x400}},
		{Op: "stop", MS: 1}, {Op: "status", Expected: app}, {Op: "unknown"},
	} {
		if r.Validate() == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
}

func TestInitialize(t *testing.T) {
	for _, tt := range []struct {
		first  Report
		writes []Report
		ok     bool
	}{
		{Report{}, []Report{{}}, true},
		{Report{LX: -3356, LY: -1869, RX: -3255, RY: -848}, []Report{{LX: 1}, {}}, true},
		{Report{Buttons: 8}, nil, false},
	} {
		p := &fakePad{state: tt.first}
		if err := initialize(p, tt.first); (err == nil) != tt.ok || !reflect.DeepEqual(p.writes, tt.writes) {
			t.Fatal(err, p.writes)
		}
	}
}

type fixture struct {
	*testing.T
	p      *fakePad
	drift  atomic.Bool
	calls  chan call
	cancel context.CancelFunc
	done   chan error
}

func start(t *testing.T, p *fakePad) *fixture {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fixture{T: t, p: p, calls: make(chan call), cancel: cancel, done: make(chan error, 1)}
	t.Cleanup(cancel)
	snap := func() (foreground.Info, error) {
		info := foreground.Info{ProcessID: app.ProcessID, ExecutableName: app.ExecutableName, ExecutablePath: app.ExecutablePath}
		if f.drift.Load() {
			info.ExecutablePath = `C:\Other\test.exe`
		}
		return info, nil
	}
	go func() { f.done <- run(ctx, p, 2, snap, f.calls) }()
	return f
}
func (f *fixture) send(q Request) <-chan Result {
	f.Helper()
	c := call{q, make(chan Result, 1)}
	select {
	case f.calls <- c:
	case <-time.After(time.Second):
		f.Fatal("server did not accept command")
	}
	return c.reply
}
func (f *fixture) wait(ch <-chan Result) Result {
	f.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(1500 * time.Millisecond):
		f.Fatal("missing reply")
	}
	return Result{}
}
func (f *fixture) finished(success bool) {
	f.Helper()
	select {
	case e := <-f.done:
		if (e == nil) != success || !f.p.closed {
			f.Fatal("unexpected shutdown", e)
		}
	case <-time.After(time.Second):
		f.Fatal("missing shutdown")
	}
}
func press(ms int) Request {
	return Request{Op: "press", MS: ms, Expected: app, Report: Report{Buttons: 0x8020, LX: 32767, LY: -32768, RX: -32, RY: 10, LT: 255, RT: 10}}
}

func TestObservedHoldAndRelease(t *testing.T) {
	f := start(t, &fakePad{})
	q := press(45)
	before := time.Now()
	r := f.wait(f.send(q))
	if time.Since(before) < 45*time.Millisecond || !r.OK || !r.Neutral || r.Observed == nil || *r.Observed != q.Report || r.Slot != 2 || r.Player != 3 {
		t.Fatal(r)
	}
	if r = f.wait(f.send(Request{Op: "stop"})); !r.OK || !r.Detached || !r.Neutral {
		t.Fatal(r)
	}
	f.finished(true)
	if !reflect.DeepEqual(f.p.writes, []Report{q.Report, {}, {}}) {
		t.Fatal(f.p.writes)
	}
}

func TestInterruptedHold(t *testing.T) {
	for _, op := range []string{"drift", "cancel", "stop", "neutral"} {
		t.Run(op, func(t *testing.T) {
			f := start(t, &fakePad{})
			q := press(2000)
			ch := f.send(q)
			if r := f.wait(f.send(Request{Op: "status"})); !r.OK || r.Neutral || r.Observed == nil || *r.Observed != q.Report {
				t.Fatal(r)
			}
			if r := f.wait(f.send(q)); r.Code != "BUSY" {
				t.Fatal(r)
			}
			want := "CANCELLED"
			switch op {
			case "drift":
				f.drift.Store(true)
				want = "FOREGROUND_LOST"
			case "cancel":
				f.cancel()
			default:
				if r := f.wait(f.send(Request{Op: op})); !r.OK || !r.Neutral {
					t.Fatal(r)
				}
			}
			if r := f.wait(ch); r.OK || !r.Neutral || r.Code != want {
				t.Fatal(r)
			}
			f.cancel()
			f.finished(true)
			if f.p.state != (Report{}) {
				t.Fatal(f.p.state)
			}
		})
	}
}

func TestPreflight(t *testing.T) {
	f := start(t, &fakePad{})
	f.drift.Store(true)
	if r := f.wait(f.send(press(40))); r.Code != "FOREGROUND_MISMATCH" {
		t.Fatal(r)
	}
	if r := f.wait(f.send(press(-1))); r.Code != "INVALID_REQUEST" {
		t.Fatal(r)
	}
	f.cancel()
	f.finished(true)
	if !reflect.DeepEqual(f.p.writes, []Report{{}}) {
		t.Fatal(f.p.writes)
	}
}
func TestDeviceErrorsDetach(t *testing.T) {
	for _, p := range []*fakePad{{broken: true}, {stale: true}, {failRelease: true}} {
		f := start(t, p)
		r := f.wait(f.send(press(50)))
		if r.OK || r.Neutral == p.failRelease || p.failRelease && r.Code != "RELEASE_FAILED" || !p.failRelease && r.Code != "PRESS_FAILED" {
			t.Fatal(r)
		}
		f.finished(false)
		if p.writes[len(p.writes)-1] != (Report{}) {
			t.Fatal(p.writes)
		}
	}
}
