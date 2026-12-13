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
