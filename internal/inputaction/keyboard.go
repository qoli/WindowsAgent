package inputaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type KeyReceipt struct {
	Key      string `json:"key"`
	Backend  string `json:"backend"`
	ScanCode uint16 `json:"scanCode"`
	Extended bool   `json:"extended"`
}

func (r DirectPressRequest) validateOperation() error {
	switch r.Operation {
	case "", "press":
		if r.Keys != nil || r.Text != "" || r.HoldMS < 1 || r.HoldMS > 1000 {
			return errors.New("press requires only key and holdMs between 1 and 1000")
		}
		if _, err := windowsinput.VirtualKey(r.Key); err != nil {
			return fmt.Errorf("validate direct key: %w", err)
		}
	case "chord", "hold":
		minKeys, maxMS := 2, uint32(1000)
		if r.Operation == "hold" {
			minKeys, maxMS = 1, 30000
		}
		if r.Key != "" || r.Text != "" || len(r.Keys) < minKeys || len(r.Keys) > 8 || r.HoldMS < 1 || r.HoldMS > maxMS {
			return fmt.Errorf("%s requires only %d–8 keys and holdMs between 1 and %d", r.Operation, minKeys, maxMS)
		}
		seen := map[uint16]bool{}
		for _, key := range r.Keys {
			vk, err := windowsinput.VirtualKey(key)
			if err != nil {
				return err
			}
			if seen[vk] {
				return errors.New("duplicate virtual key in keyboard gesture")
			}
			seen[vk] = true
		}
	case "text":
		if r.Key != "" || r.Keys != nil || r.HoldMS != 0 || r.Text == "" || !utf8.ValidString(r.Text) || strings.ContainsRune(r.Text, 0) || utf8.RuneCountInString(r.Text) > 256 {
			return errors.New("text requires only 1–256 Unicode characters without NUL")
		}
	default:
		return errors.New("unsupported keyboard operation")
	}
	return nil
}

func (c *Controller) gestureLocked(ctx context.Context, r DirectPressRequest) (out DirectPressResult, err error) {
	if c.activeLease != nil {
		return out, directError("INPUT_KEY_CONFLICT", "preflighting-input", errors.New("keyboard gesture conflicts with active key lease"))
	}
	out.SchemaVersion = DirectSchemaVersion
	out.Operation = r.Operation
	out.HoldMS = int64(r.HoldMS)
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := c.foreground()
		if err != nil {
			return directError("INPUT_FOREGROUND_UNAVAILABLE", "revalidating-foreground", err)
		}
		if !matchesExpectedForeground(current, r.ExpectedForeground) {
			code := "INPUT_FOREGROUND_CHANGED"
			if out.Foreground.ProcessID == 0 {
				code = "INPUT_FOREGROUND_MISMATCH"
			}
			return directError(code, "revalidating-foreground", errors.New("keyboard foreground does not match expected process"))
		}
		out.Foreground = foregroundIdentity(current)
		return ctx.Err()
	}
	if err = check(); err != nil {
		return out, err
	}
	if r.Operation == "text" {
		out.Backend = "sendinput-unicode"
		out.Characters, err = c.typeText(r.Text, check)
		return out, err
	}
	prepared := make([]windowsinput.KeyRequest, len(r.Keys))
	for i, key := range r.Keys {
		prepared[i], err = c.driver.PrepareKey(key)
		if err != nil {
			return out, directError("INPUT_INJECTION_FAILED", "preflighting-input", err)
		}
	}
	// Never use the cancelled invocation context to compensate accepted downs.
	defer func() {
		for i := len(out.Keys) - 1; i >= 0; i-- {
			key := out.Keys[i].Key
			if _, upErr := c.driver.KeyUp(context.Background(), prepared[i]); upErr != nil {
				err = errors.Join(err, directError("INPUT_RELEASE_FAILED", "releasing-input", fmt.Errorf("release %s: %w", key, upErr)))
			}
		}
	}()
	for i, key := range r.Keys {
		if err = check(); err != nil {
			return out, err
		}
		e, downErr := c.driver.KeyDown(ctx, prepared[i])
		if downErr != nil {
			return out, directError("INPUT_INJECTION_FAILED", "injecting-input", fmt.Errorf("press %s: %w", key, downErr))
		}
		out.Keys = append(out.Keys, KeyReceipt{key, e.Backend, e.ScanCode, e.Extended})
		if out.Backend == "" {
			out.Backend = e.Backend
		} else if out.Backend != e.Backend {
			out.Backend = "sendinput-mixed"
		}
	}
	timer := time.NewTimer(time.Duration(r.HoldMS) * time.Millisecond)
	defer timer.Stop()
	// A completed shortcut such as Alt+Tab may legitimately switch foreground.
	var poll <-chan time.Time
	if r.Operation == "hold" {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		poll = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-timer.C:
			if r.Operation == "hold" {
				err = check()
			}
			return out, err
		case <-poll:
			if err = check(); err != nil {
				return out, err
			}
		}
	}
}

func (c *Controller) typeText(text string, check func() error) (int, error) {
	count := 0
	for _, ch := range text {
		if err := check(); err != nil {
			return count, fmt.Errorf("after %d characters: %w", count, err)
		}
		// Finish each scalar (including a surrogate pair) before observing cancellation.
		for _, unit := range utf16.Encode([]rune{ch}) {
			if err := c.driver.UnicodeUnit(unit, false); err != nil {
				return count, directError("INPUT_INJECTION_FAILED", "injecting-input", fmt.Errorf("Unicode down after %d characters: %w", count, err))
			}
			if err := c.driver.UnicodeUnit(unit, true); err != nil {
				return count, directError("INPUT_RELEASE_FAILED", "releasing-input", fmt.Errorf("Unicode up after %d characters: %w", count, err))
			}
		}
		count++
	}
	return count, nil
}
