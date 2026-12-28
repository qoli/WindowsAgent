// Package clipboardcopy projects a fresh foreground copy into Rule-declared
// fields. There is no operation to read the existing clipboard.
package clipboardcopy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/controlgesture"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

const Gesture = "copy-fields"

type Driver interface {
	windowsinput.Driver
	controlgesture.Driver
}

type source interface {
	sequence() uint32
	read(seq, pid uint32) (string, error)
}

// Only a failed acquisition may be retried. No data was accessed or lock held.
type openError uint32

func (e openError) Error() string {
	return fmt.Sprintf("OpenClipboard failed (win32=%d)", uint32(e))
}

func (e openError) possibleContention() bool {
	// OpenClipboard may report access denied for an exclusive lock, including
	// when the holder has no HWND. Persistent denial remains a terminal error.
	return e == 5 || e == 170 // ERROR_ACCESS_DENIED, ERROR_BUSY
}

type Request struct {
	PID             uint32
	X, Y            int
	Mapped          bool
	Pattern         *regexp.Regexp
	Sections        *Projection
	CheckForeground func() error
}

func Compile(pattern string) (*regexp.Regexp, error) {
	if len(pattern) > 1024 || !strings.HasPrefix(pattern, `\A`) {
		return nil, errors.New("copy-fields requires an anchored fieldPattern within 1024 bytes")
	}
	re, err := regexp.Compile(pattern)
	if err != nil || re.NumSubexp() < 1 || re.NumSubexp() > 6 || re.MatchString("") {
		return nil, errors.New("invalid copy-fields pattern or capture count")
	}
	return re, nil
}

func Run(ctx context.Context, driver Driver, req Request) (map[string]any, error) {
	return run(ctx, driver, req, systemClipboard{}, wait)
}

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return ctx.Err()
	}
}

func run(ctx context.Context, driver Driver, req Request, clip source, sleep func(context.Context, time.Duration) error) (map[string]any, error) {
	if req.PID == 0 || req.Pattern == nil || req.CheckForeground == nil || req.X < 0 || req.Y < 0 {
		return nil, errors.New("incomplete copy request")
	}
	guard := controlgesture.Guard{Driver: driver, X: req.X, Y: req.Y, Mapped: req.Mapped, CheckForeground: req.CheckForeground}
	var before uint32
	err := guard.Hold(ctx, sleep, func() error {
		before = clip.sequence()
		_, err := driver.Press(ctx, windowsinput.PressRequest{Key: "Key_C", Hold: 35 * time.Millisecond})
		return err
	})
	if err != nil {
		return nil, err
	}
	// Share the existing poll budget. Once observed, never switch updates.
	const polls, maxOpens = 20, 5
	var pinned uint32
	opens := 0
	for poll := 1; poll <= polls; poll++ {
		if err := sleep(ctx, 15*time.Millisecond); err != nil {
			return nil, err
		}
		if err := guard.Check(ctx, false); err != nil {
			return nil, err
		}
		seq := clip.sequence()
		if pinned != 0 && seq != pinned {
			return nil, errors.New("clipboard update superseded before open")
		}
		if seq == before || seq == 0 {
			continue
		}
		pinned = seq
		opens++
		text, err := clip.read(seq, req.PID)
		if failure, ok := err.(openError); ok {
			if failure.possibleContention() && opens < maxOpens && poll < polls {
				continue
			}
			return nil, fmt.Errorf("%w attempts=%d poll=%d", failure, opens, poll)
		}
		if err != nil {
			return nil, err
		}
		if err := guard.Check(ctx, false); err != nil {
			return nil, err
		}
		if clip.sequence() != seq {
			return nil, errors.New("clipboard changed during copy")
		}
		match := req.Pattern.FindStringSubmatch(text)
		if match == nil || !strings.HasPrefix(text, match[0]) {
			return nil, errors.New("unexpected copied text format")
		}
		fields := make([]any, len(match)-1)
		for i, v := range match[1:] {
			if v == "" || utf8.RuneCountInString(v) > 128 || strings.ContainsAny(v, "\r\n\x00") {
				return nil, errors.New("invalid copied field")
			}
			fields[i] = v
		}
		result := map[string]any{"status": "FRESH", "fields": fields}
		if req.Sections != nil {
			if !strings.HasSuffix(match[0], "\n") {
				return nil, errors.New("copy header ends inside a line")
			}
			sections, digest, err := req.Sections.project(match[1:], text[len(match[0]):])
			if err != nil {
				return nil, err
			}
			result["sections"], result["fingerprint"] = sections, digest
		}
		return result, nil
	}
	return map[string]any{"status": "NO_UPDATE"}, nil
}
