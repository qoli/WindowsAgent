// Package clipboardcopy projects a fresh foreground copy into Rule-declared
// fields. There is no operation to read the existing clipboard.
package clipboardcopy

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

const Gesture = "copy-fields"

type Driver interface {
	windowsinput.Driver
	CopyModifier(ctx context.Context, mapped, down bool) error
	CheckCopyState(ctx context.Context, x, y int, ctrl bool) error
}

type source interface {
	sequence() uint32
	read(seq, pid uint32) (string, error)
}

type Request struct {
	PID             uint32
	X, Y            int
	Mapped          bool
	Pattern         *regexp.Regexp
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
	check := func(ctrl bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := req.CheckForeground(); err != nil {
			return err
		}
		return driver.CheckCopyState(ctx, req.X, req.Y, ctrl)
	}
	if err := check(false); err != nil {
		return nil, err
	}
	var before uint32
	err := func() (err error) {
		if err = driver.CopyModifier(ctx, req.Mapped, true); err != nil {
			return err
		}
		defer func() {
			if release := driver.CopyModifier(context.WithoutCancel(ctx), req.Mapped, false); release != nil {
				err = errors.Join(err, &windowsinput.ReleaseError{Cause: release})
			}
		}()
		for range 3 {
			if err = sleep(ctx, 12*time.Millisecond); err != nil {
				return err
			}
			if err = check(true); err != nil {
				return err
			}
		}
		before = clip.sequence()
		_, err = driver.Press(ctx, windowsinput.PressRequest{Key: "Key_C", Hold: 35 * time.Millisecond})
		return err
	}()
	if err != nil {
		return nil, err
	}
	for range 20 {
		if err := sleep(ctx, 15*time.Millisecond); err != nil {
			return nil, err
		}
		if err := check(false); err != nil {
			return nil, err
		}
		seq := clip.sequence()
		if seq == before || seq == 0 {
			continue
		}
		text, err := clip.read(seq, req.PID)
		if err != nil {
			return nil, err
		}
		if err := check(false); err != nil {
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
		return map[string]any{"status": "FRESH", "fields": fields}, nil
	}
	return map[string]any{"status": "NO_UPDATE"}, nil
}
