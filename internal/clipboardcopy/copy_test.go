package clipboardcopy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type device struct {
	windowsinput.Driver
	down, mapped                     bool
	presses, reads, checks, releases int
	seq                              uint32
	issue                            string
}

func (d *device) CheckControlState(_ context.Context, x, y int, ctrl bool) error {
	d.checks++
	if d.down != ctrl || x != 30 || y != 40 || d.issue == "mapping" && ctrl {
		return errors.New("key mismatch")
	}
	return nil
}
func (d *device) ControlModifier(ctx context.Context, mapped, down bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.down, d.mapped = down, mapped
	if !down {
		d.releases++
		if d.issue == "release" {
			return errors.New("release failed")
		}
	}
	return nil
}
func (d *device) Press(_ context.Context, r windowsinput.PressRequest) (windowsinput.Evidence, error) {
	d.presses++
	if !d.down || r.Key != "Key_C" || d.issue == "press" {
		return windowsinput.Evidence{}, errors.New("press failed")
	}
	if d.issue != "unchanged" {
		d.seq += 5
	}
	return windowsinput.Evidence{}, nil
}
func (d *device) sequence() uint32 { return d.seq }
func (d *device) read(seq, pid uint32) (string, error) {
	d.reads++
	if seq != d.seq || pid != 12 || d.issue == "owner" {
		return "", errors.New("owner mismatch")
	}
	if d.issue == "race" {
		d.seq++
	}
	if d.issue == "format" {
		return "unrelated private contents", nil
	}
	return "Label: sample\r\nprivate footer", nil
}
func TestBoundedCopy(t *testing.T) {
	re, err := Compile(`\ALabel: ([a-z]+)\r?\n`)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range []string{"fresh", "unchanged", "race", "owner", "cancel", "press", "release", "mapping", "format", "foreground"} {
		t.Run(issue, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dev := &device{issue: issue}
			req := Request{PID: 12, X: 30, Y: 40, Pattern: re, Mapped: true, CheckForeground: func() error {
				if issue == "foreground" && dev.down {
					return errors.New("foreground mismatch")
				}
				return nil
			}}
			result, err := run(ctx, dev, req, dev, func(ctx context.Context, _ time.Duration) error {
				if issue == "cancel" {
					cancel()
				}
				return ctx.Err()
			})
			if dev.down || !dev.mapped || dev.releases != 1 || dev.presses > 1 || dev.reads > 1 {
				t.Fatal(dev)
			}
			if strings.Contains(fmt.Sprint(result, err), "private") {
				t.Fatal("private text exposed")
			}
			switch issue {
			case "fresh":
				if _, ok := result["fields"].([]any); !ok {
					t.Fatal("fields must be a JSON array")
				}
				if err != nil || result["status"] != "FRESH" || fmt.Sprint(result["fields"]) != "[sample]" || dev.checks < 6 {
					t.Fatal(result, err)
				}
			case "unchanged":
				if err != nil || result["status"] != "NO_UPDATE" || dev.reads != 0 {
					t.Fatal(result, err)
				}
			default:
				if err == nil || result != nil {
					t.Fatal("expected terminal failure")
				}
				if (issue == "mapping" || issue == "cancel" || issue == "foreground") && dev.presses != 0 {
					t.Fatal("unexpected C")
				}
			}
		})
	}
	for _, s := range []string{"(.*)", `\A.*`, `\A(.*)`, `\A(a)(b)(c)(d)(e)(f)(g)`} {
		if _, err := Compile(s); err == nil {
			t.Fatal(s)
		}
	}
}

type contestedClipboard struct {
	*device
	attempts, failures int
	failure            error
}

func (c *contestedClipboard) read(seq, pid uint32) (string, error) {
	c.attempts++
	if c.attempts <= c.failures {
		return "", c.failure
	}
	return c.device.read(seq, pid)
}

func TestOpenContention(t *testing.T) {
	re, err := Compile(`\ALabel: ([a-z]+)\r?\n`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                      string
		failure                   error
		failures, attempts, polls int
		wantError                 string
	}{
		{"lock-cleared", openError(5), 4, 5, 5, ""},
		{"busy", openError(170), 1, 2, 2, ""},
		{"persistent", openError(5), 6, 5, 5, "win32=5) attempts=5"},
		{"late", openError(170), 1, 1, 20, "attempts=1 poll=20"},
		{"unrelated", openError(87), 1, 1, 1, "win32=87) attempts=1"},
		{"closed", errors.New("CloseClipboard failed"), 1, 1, 1, "CloseClipboard failed"},
		{"owner", openError(5), 1, 2, 2, "owner mismatch"},
		{"race", openError(5), 1, 2, 2, "changed during copy"},
		{"replaced", openError(5), 1, 1, 2, "superseded"},
		{"old", openError(5), 1, 1, 2, "superseded"},
		{"zero", openError(5), 1, 1, 2, "superseded"},
		{"cancel", openError(5), 1, 1, 2, "context canceled"},
		{"foreground", openError(5), 1, 1, 2, "foreground lost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &device{seq: 7, issue: tc.name}
			c := &contestedClipboard{device: d, failures: tc.failures, failure: tc.failure}
			req := Request{PID: 12, X: 30, Y: 40, Pattern: re, CheckForeground: func() error {
				if tc.name == "foreground" && c.attempts > 0 {
					return errors.New("foreground lost")
				}
				return nil
			}}
			polls := 0
			result, err := run(ctx, d, req, c, func(ctx context.Context, delay time.Duration) error {
				if d.presses == 0 {
					return nil
				}
				if delay != 15*time.Millisecond || d.down {
					t.Fatal(delay, d)
				}
				polls++
				if tc.name == "late" && polls < 20 {
					d.seq = 7
				} else if polls == 20 {
					d.seq = 12
				}
				if c.attempts > 0 {
					switch tc.name {
					case "replaced":
						d.seq++
					case "zero":
						d.seq = 0
					case "old":
						d.seq = 7
					case "cancel":
						cancel()
					}
				}
				return ctx.Err()
			})
			if d.presses != 1 || d.releases != 1 || d.down || d.reads > 1 || c.attempts != tc.attempts || polls != tc.polls {
				t.Fatalf("device=%+v attempts=%d polls=%d", d, c.attempts, polls)
			}
			if tc.wantError == "" {
				if err != nil || result["status"] != "FRESH" || fmt.Sprint(result["fields"]) != "[sample]" {
					t.Fatal(result, err)
				}
			} else if result != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatal(result, err)
			}
		})
	}
}
