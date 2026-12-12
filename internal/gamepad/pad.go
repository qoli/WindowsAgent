// Package gamepad owns one temporary, foreground-guarded gamepad.
package gamepad

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
)

const Version = "windows-gamepad-v1"

// Report is the 12-byte XUSB_REPORT / XINPUT_GAMEPAD layout.
type Report struct {
	Buttons uint16 `json:"buttons"`
	LT      uint8  `json:"lt"`
	RT      uint8  `json:"rt"`
	LX      int16  `json:"lx"`
	LY      int16  `json:"ly"`
	RX      int16  `json:"rx"`
	RY      int16  `json:"ry"`
}

var bits = map[string]uint16{
	"DPAD_UP": 1, "DPAD_DOWN": 2, "DPAD_LEFT": 4, "DPAD_RIGHT": 8,
	"START": 16, "MENU": 16, "VIEW": 32, "BACK": 32, "LS": 64, "RS": 128,
	"LB": 256, "RB": 512, "A": 4096, "B": 8192, "X": 16384, "Y": 32768,
}

func Buttons(names string) (uint16, error) {
	if names == "" {
		return 0, nil
	}
	var m uint16
	for _, n := range strings.Split(strings.ToUpper(names), ",") {
		b := bits[strings.TrimSpace(n)]
		if b == 0 || b&m != 0 {
			return 0, fmt.Errorf("unknown or duplicate button %q", n)
		}
		m |= b
	}
	return m, nil
}

type Request struct {
	Private  bool                `json:"private,omitempty"`
	Op       string              `json:"op"`
	Expected foreground.Identity `json:"expectedForeground"`
	MS       int                 `json:"ms"`
	Report   Report              `json:"report"`
}

func (r Request) Validate() error {
	switch r.Op {
	case "status", "neutral", "stop":
		if r != (Request{Op: r.Op, Private: r.Private}) {
			return errors.New("unexpected fields")
		}
	case "press":
		if err := r.Expected.Validate(); err != nil {
			return err
		}
		m := r.Report.Buttons
		if r.MS < 30 || r.MS > 2000 || r.Report == (Report{}) || m&0xc00 != 0 || m&3 == 3 || m&12 == 12 {
			return errors.New("invalid report or duration (30..2000 ms)")
		}
	default:
		return errors.New("unknown command")
	}
	return nil
}

type Result struct {
	Backend         string  `json:"backend"`
	ReaderConnected bool    `json:"readerConnected"`
	Published       *Report `json:"published,omitempty"`

	Version  string  `json:"version"`
	Slot     int     `json:"slot"`
	Player   int     `json:"player"`
	OK       bool    `json:"ok"`
	Code     string  `json:"code,omitempty"`
	Error    string  `json:"error,omitempty"`
	Observed *Report `json:"observed,omitempty"`
	Neutral  bool    `json:"neutral"`
	Detached bool    `json:"detached,omitempty"`
}

type device interface {
	write(Report) error
	read() (Report, error)
	close() error
}

type call struct {
	req   Request
	reply chan Result
}

type snapshot func() (foreground.Info, error)

func matches(s snapshot, id foreground.Identity) bool {
	f, err := s()
	return err == nil && id.Matches(f)
}

// Serialize device changes and release independently of control clients.
// A private frame is published to the pipe, never asserted to be consumed.
func run(ctx context.Context, d device, slot int, snap snapshot, calls <-chan call) (err error) {
	base := Result{Version: Version, Slot: slot, Player: slot + 1, Backend: "vigem"}
	private, _ := d.(*privatePad)
	var incoming <-chan accepted
	var heartbeat <-chan time.Time
	if private != nil {
		base.Backend = "private"
		incoming = private.incoming
		beat := time.NewTicker(heartbeatPeriod)
		defer beat.Stop()
		heartbeat = beat.C
	}
	result := func(v *Report) Result {
		r := base
		if private != nil {
			r.ReaderConnected = private.conn != nil
			r.Published = v
		} else {
			r.Observed = v
		}
		return r
	}
	var pending chan Result
	var held Request
	var until time.Time
	var timer *time.Ticker
	var tick <-chan time.Time
	var observed *Report
	var stop chan Result
	finish := func(code string) error {
		if timer != nil {
			timer.Stop()
			tick = nil
		}
		e := sendAndObserve(d, Report{})
		reply := result(observed)
		reply.Code = code
		observed = nil
		if errors.Is(e, errReaderLost) {
			code = "READER_LOST"
			reply.Code = code
			e = nil // the private device has already dropped the pipe and reset
		}
		reply.Neutral = e == nil
		reply.OK = e == nil && code == ""
		if e != nil {
			reply.Code = "RELEASE_FAILED"
			reply.Error = e.Error()
		}
		if pending != nil {
			pending <- reply
			pending = nil
		}
		return e
	}
	defer func() {
		release := finish("CANCELLED")
		detached := d.close()
		err = errors.Join(err, release, detached)
		if stop != nil {
			r := base
			r.Neutral = release == nil
			r.Detached = detached == nil
			r.OK = err == nil
			if err != nil {
				r.Code = "STOP_FAILED"
				r.Error = err.Error()
			}
			stop <- r
		}
	}()
	endHold := func() (string, bool) {
		if !matches(snap, held.Expected) {
			return "FOREGROUND_LOST", true
		}
		return "", !time.Now().Before(until)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case in := <-incoming:
			if e := private.connect(in); e != nil {
				return e
			}
		case <-heartbeat:
			if pending != nil {
				if code, end := endHold(); end {
					if e := finish(code); e != nil {
						return e
					}
					continue
				}
			}
			if private.conn != nil {
				if e := private.write(private.state); e != nil && pending != nil {
					if e = finish("READER_LOST"); e != nil {
						return e
					}
				}
			}
		case <-tick:
			if code, end := endHold(); end {
				if e := finish(code); e != nil {
					return e
				}
			}
		case c := <-calls:
			r := result(nil)
			q := c.req
			if e := q.Validate(); e != nil {
				r.Code = "INVALID_REQUEST"
				r.Error = e.Error()
				c.reply <- r
				continue
			}
			if q.Private && private == nil {
				r.Code = "BACKEND_MISMATCH"
				c.reply <- r
				continue
			}
			switch q.Op {
			case "stop":
				stop = c.reply
				return nil
			case "neutral":
				if e := finish("CANCELLED"); e != nil {
					r.Code = "RELEASE_FAILED"
					r.Error = e.Error()
					c.reply <- r
					return e
				}
				r = result(nil)
				r.OK = true
				r.Neutral = true
			case "status":
				v, e := d.read()
				if e != nil {
					r.Code = "READ_FAILED"
					r.Error = e.Error()
					c.reply <- r
					return e
				}
				r = result(&v)
				r.OK = true
				r.Neutral = v == (Report{})
			case "press":
				if pending != nil {
					r.Code = "BUSY"
					break
				}
				if ctx.Err() != nil || !matches(snap, q.Expected) {
					r.Code = "FOREGROUND_MISMATCH"
					break
				}
				if private != nil && private.conn == nil {
					r.Code = "NO_READER"
					r.Neutral = true
					break
				}
				held = q
				pending = c.reply
				until = time.Now().Add(time.Duration(q.MS) * time.Millisecond)
				if e := sendAndObserve(d, q.Report); e != nil {
					if errors.Is(e, errReaderLost) {
						if e = finish("READER_LOST"); e != nil {
							return e
						}
						continue
					}
					release := finish("PRESS_FAILED")
					return errors.Join(e, release)
				}
				observed = &q.Report
				timer = time.NewTicker(5 * time.Millisecond)
				tick = timer.C
				continue
			}
			c.reply <- r
		}
	}
}

func sendAndObserve(d device, want Report) error {
	if err := d.write(want); err != nil {
		return err
	}
	deadline := time.Now().Add(20 * time.Millisecond)
	for {
		got, err := d.read()
		if err != nil {
			return err
		}
		if got == want {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("XInput report mismatch")
		}
		time.Sleep(time.Millisecond)
	}
}

// ViGEmBus XusbPdo startup packet #4 contains non-zero sticks even when
// the cached report is zero. Only for that exact packet, change one axis
// by one raw count inside the dead zone, then explicitly verify all zeros.
func initialize(d device, first Report) error {
	switch first {
	case Report{}:
	case Report{LX: -3356, LY: -1869, RX: -3255, RY: -848}:
		if e := d.write(Report{LX: 1}); e != nil {
			return errors.Join(e, d.write(Report{}))
		}
	default:
		return fmt.Errorf("unexpected initial XInput report: %+v", first)
	}
	return sendAndObserve(d, Report{})
}
