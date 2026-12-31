package windowsinput

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestClickChordRequiresExactPhysicalAndLogicalModifiers(t *testing.T) {
	for _, c := range []ClickChord{
		{"LEFT", "SHIFT", []string{"Key_RightShift"}},
		{"RIGHT", "CTRL+SHIFT", []string{"Key_LeftWin", "Key_LeftShift"}},
		{"LEFT", "ALT+WIN+CTRL+SHIFT", []string{"Key_RightControl", "Key_RightAlt", "Key_RightWin", "Key_RightShift"}},
	} {
		if !c.Valid() {
			t.Fatalf("invalid valid chord %+v", c)
		}
	}
	for _, c := range []ClickChord{
		{}, {"MIDDLE", "CTRL", []string{"Key_LeftControl"}}, {"LEFT", "Ctrl", []string{"Key_LeftControl"}},
		{"LEFT", "CTRL+CTRL", []string{"Key_LeftControl", "Key_LeftWin"}},
		{"LEFT", "CTRL+SHIFT", []string{"Key_LeftControl", "Key_RightControl"}},
		{"RIGHT", "SHIFT", []string{"Key_W"}}, {"LEFT", "ALT", nil},
		{"LEFT", "SHIFT", []string{"Key_LeftShift", "Key_LeftControl"}}, {"RIGHT", "CTRL+", []string{"Key_LeftControl", "Key_LeftShift"}},
		{"LEFT", "CTRL SHIFT", []string{"Key_LeftControl"}}, {"LEFT", "WIN", []string{"Key_Win"}},
	} {
		if c.Valid() {
			t.Fatalf("accepted ambiguous chord %+v", c)
		}
	}
}

type clickDevice struct {
	fakePointer
	events []string
	held   modifierMask
	fail   string
	cancel context.CancelFunc
}

func (d *clickDevice) modifiers() modifierMask { return d.held }
func (d *clickDevice) PrepareKey(name string) (KeyRequest, error) {
	if d.fail == "prepare" && name == "Key_LeftShift" {
		return KeyRequest{}, errors.New("key unavailable")
	}
	return KeyRequest{Key: name, flags: 123}, nil
}
func (d *clickDevice) KeyDown(ctx context.Context, k KeyRequest) (Evidence, error) {
	if ctx.Err() != nil || k.flags != 123 {
		return Evidence{}, errors.New("unpinned key or cancellation")
	}
	if d.fail == "second" && k.Key == "Key_LeftShift" {
		return Evidence{}, errors.New("second failed")
	}
	d.events = append(d.events, "+"+k.Key)
	if k.Key == "Key_LeftWin" {
		d.held |= ctrlMask
		if d.fail == "mapping" {
			d.held = winMask
		}
		if d.fail == "drift" {
			d.state.X++
		}
		if d.fail == "cancel-key" {
			d.cancel()
		}
	} else {
		d.held |= shiftMask
	}
	return Evidence{Backend: BackendSendInputScanCode, Key: k.Key, ScanCode: 45, Extended: k.Key == "Key_LeftWin"}, nil
}
func (d *clickDevice) KeyUp(ctx context.Context, k KeyRequest) (Evidence, error) {
	if ctx.Err() != nil || k.flags != 123 {
		return Evidence{}, errors.New("unpinned release or cancellation")
	}
	d.events = append(d.events, "-"+k.Key)
	if k.Key == "Key_LeftWin" {
		d.held &^= ctrlMask | winMask
	} else {
		d.held &^= shiftMask
	}
	if d.fail == "stuck" {
		d.held |= shiftMask
	}
	if d.fail == "both-up" && k.Key == "Key_LeftShift" {
		return Evidence{}, errors.New("shift release failed")
	}
	return Evidence{}, nil
}
func (d *clickDevice) button(right, down bool) error {
	name := "LEFT"
	if right {
		name = "RIGHT"
	}
	if down {
		if d.fail == "button" {
			return errors.New("button failed")
		}
		d.events = append(d.events, "+"+name)
		if d.fail == "cancel" || d.fail == "both-up" {
			d.cancel()
		}
		if d.fail == "lost" {
			d.held = ctrlMask
		}
	} else {
		d.events = append(d.events, "-"+name)
		if d.fail == "both-up" {
			return errors.New("mouse release failed")
		}
	}
	return nil
}

func TestModifiedClickOrderingAndCompensation(t *testing.T) {
	const one = "+Key_LeftWin -Key_LeftWin"
	const two = "+Key_LeftWin +Key_LeftShift -Key_LeftShift -Key_LeftWin"
	const all = "+Key_LeftWin +Key_LeftShift +RIGHT -RIGHT -Key_LeftShift -Key_LeftWin"
	for _, tc := range []struct{ mode, events string }{
		{"ok", all}, {"left", strings.ReplaceAll(all, "RIGHT", "LEFT")}, {"busy", ""}, {"pressed", ""}, {"prepare", ""}, {"clipped", ""},
		{"cancel-key", one}, {"mapping", one}, {"second", one}, {"drift", one}, {"focus", two}, {"button", two},
		{"cancel", all}, {"stuck", all}, {"lost", all}, {"both-up", all},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &clickDevice{fail: tc.mode, cancel: cancel}
			if tc.mode == "busy" {
				d.held = ctrlMask
			}
			if tc.mode == "pressed" {
				d.state.LeftDown = true
			}
			if tc.mode == "clipped" {
				d.clipped = true
			}
			chord := ClickChord{"RIGHT", "CTRL+SHIFT", []string{"Key_LeftWin", "Key_LeftShift"}}
			if tc.mode == "left" {
				chord.Button = "LEFT"
			}
			focus := errors.New("foreground changed")
			g := PointerGesture{Operation: PointerModifiedClickOperation, Chord: &chord, X: 11, Y: 20, Duration: time.Millisecond, CheckForeground: func() error {
				if tc.mode == "focus" && d.held == ctrlMask|shiftMask {
					return focus
				}
				return nil
			}}
			result, err := runModifiedClick(ctx, d, 96, 128, g)
			if strings.Join(d.events, " ") != tc.events || len(d.moves) > 1 {
				t.Fatalf("events %v moves %v err %v", d.events, d.moves, err)
			}
			if tc.mode == "ok" || tc.mode == "left" {
				if err != nil || result.Observed == nil || result.Observed.X != 11 || result.HoldMS != 1 || !result.Modified.Matches(chord) || d.held != 0 {
					t.Fatalf("unverified result %+v %v", result, err)
				}
				return
			}
			if err == nil || result.Modified != nil {
				t.Fatal("error path reported success")
			}
			if slices.Contains([]string{"busy", "pressed", "prepare"}, tc.mode) && len(d.moves) > 0 {
				t.Fatal("moved before preflight")
			}
			if tc.mode == "focus" && !errors.Is(err, focus) {
				t.Fatal(err)
			}
			var release *ReleaseError
			if errors.As(err, &release) != (tc.mode == "both-up" || tc.mode == "stuck") {
				t.Fatal(err)
			}
			if tc.mode == "both-up" && (!strings.Contains(err.Error(), "mouse release failed") || !strings.Contains(err.Error(), "shift release failed") || !errors.Is(err, context.Canceled)) {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.mode, "cancel") && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}
