package inputaction

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type gestureDriver struct {
	recordingDriver
	failDown, failUp string
	cancel           context.CancelFunc
	units            []uint16
	failUnicodeUp    bool
}

func (d *gestureDriver) KeyDown(ctx context.Context, k windowsinput.KeyRequest) (windowsinput.Evidence, error) {
	if k.Key == d.failDown {
		return windowsinput.Evidence{}, errors.New("down")
	}
	e, err := d.recordingDriver.KeyDown(ctx, k)
	if d.cancel != nil {
		d.cancel()
	}
	return e, err
}

func (d *gestureDriver) KeyUp(ctx context.Context, k windowsinput.KeyRequest) (windowsinput.Evidence, error) {
	if ctx.Err() != nil {
		return windowsinput.Evidence{}, ctx.Err()
	}
	e, err := d.recordingDriver.KeyUp(ctx, k)
	if k.Key == d.failUp {
		return e, errors.New("up")
	}
	return e, err
}

func (d *gestureDriver) UnicodeUnit(u uint16, up bool) error {
	if up && d.failUnicodeUp {
		return errors.New("unicode up")
	}
	if up != (len(d.units)%2 == 1) {
		return errors.New("wrong direction")
	}
	d.units = append(d.units, u)
	return nil
}

func keyboardFixture(t *testing.T, d *gestureDriver) (*Controller, DirectPressRequest) {
	t.Helper()
	c, err := newFixtureController("", d, fixtureForeground)
	if err != nil {
		t.Fatal(err)
	}
	fg, _ := fixtureForeground()
	return c, DirectPressRequest{SchemaVersion: 1, ExpectedForeground: foregroundIdentity(fg), Operation: "chord", Keys: []string{"Key_Win", "Key_D"}, HoldMS: 1}
}

func TestKeyboardGestureRelease(t *testing.T) {
	for _, tc := range []struct {
		name, down, up, code string
		want                 []string
	}{
		{"shortcut", "", "", "", []string{"Key_D", "Key_Win"}},
		{"partial", "Key_D", "", "INPUT_INJECTION_FAILED", []string{"Key_Win"}},
		{"release", "", "Key_D", "INPUT_RELEASE_FAILED", []string{"Key_D", "Key_Win"}},
		{"both", "Key_D", "Key_Win", "INPUT_RELEASE_FAILED", []string{"Key_Win"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &gestureDriver{failDown: tc.down, failUp: tc.up}
			c, r := keyboardFixture(t, d)
			out, err := c.PressDirect(context.Background(), r)
			if tc.code == "" {
				if err != nil || len(out.Keys) != 2 || out.Keys[0].Key != "Key_Win" || out.Keys[1].Key != "Key_D" {
					t.Fatalf("%+v %v", out, err)
				}
			} else if tc.code == "INPUT_RELEASE_FAILED" {
				if windowsinput.FindReleaseFailure(err) == nil {
					t.Fatalf("release failure lost: %v", err)
				}
			} else {
				requireKeyboardError(t, err, tc.code)
			}
			var got []string
			for _, k := range d.ups {
				got = append(got, k.Key)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ups %v", got)
			}
		})
	}
}

func requireKeyboardError(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("want %s got %v", code, err)
	}
}

func TestHoldCancellationAndForegroundDrift(t *testing.T) {
	for _, mode := range []string{"cancel", "drift", "lease", "complete"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &gestureDriver{}
			c, r := keyboardFixture(t, d)
			r.Operation = "hold"
			r.Keys = []string{"Key_W"}
			r.HoldMS = 30000
			switch mode {
			case "cancel":
				d.cancel = cancel
			case "drift":
				c.foreground = func() (foreground.Info, error) {
					fg, _ := fixtureForeground()
					if len(d.downs) > 0 {
						fg.ProcessID++
					}
					return fg, nil
				}
			case "lease":
				c.activeLease = &keyLease{}
			case "complete":
				r.HoldMS = 1
			}
			_, err := c.PressDirect(ctx, r)
			switch mode {
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case "drift":
				requireKeyboardError(t, err, "INPUT_FOREGROUND_CHANGED")
			case "lease":
				requireKeyboardError(t, err, "INPUT_KEY_CONFLICT")
				if len(d.downs) > 0 {
					t.Fatal("injected")
				}
				return
			case "complete":
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(d.ups) != 1 || d.ups[0].Key != "Key_W" {
				t.Fatalf("ups %v", d.ups)
			}
		})
	}
}

func TestKeyboardUnicode(t *testing.T) {
	d := &gestureDriver{}
	c, r := keyboardFixture(t, d)
	r.Operation = "text"
	r.Keys = nil
	r.HoldMS = 0
	r.Text = "中😀"
	out, err := c.PressDirect(context.Background(), r)
	b, _ := json.Marshal(out)
	if err != nil || out.Characters != 2 || strings.Contains(string(b), r.Text) || !reflect.DeepEqual(d.units, []uint16{0x4e2d, 0x4e2d, 0xd83d, 0xd83d, 0xde00, 0xde00}) {
		t.Fatalf("%s %v %x", b, err, d.units)
	}
	d.units = nil
	c.foreground = func() (foreground.Info, error) {
		fg, _ := fixtureForeground()
		if len(d.units) > 0 {
			fg.ProcessID++
		}
		return fg, nil
	}
	_, err = c.PressDirect(context.Background(), r)
	requireKeyboardError(t, err, "INPUT_FOREGROUND_CHANGED")
	if len(d.units) != 2 {
		t.Fatal(d.units)
	}
	d.units = nil
	d.failUnicodeUp = true
	_, err = c.PressDirect(context.Background(), r)
	requireKeyboardError(t, err, "INPUT_RELEASE_FAILED")
}

func TestInvalidKeyboardOperations(t *testing.T) {
	for _, r := range []DirectPressRequest{
		{Operation: "chord", Keys: []string{"Key_Win", "Key_RightWin"}, HoldMS: 1},
		{Operation: "chord", Keys: []string{"Key_Win", "Key_D"}, HoldMS: 1001},
		{Operation: "hold", Keys: []string{"Key_W"}, HoldMS: 30001},
		{Operation: "text", Text: strings.Repeat("中", 257)},
		{Operation: "text", Text: "a\x00b"},
		{Operation: "text", Text: "a", Key: "Key_A"},
		{Operation: "down", Key: "Key_A"},
	} {
		if r.validateOperation() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

type failedMappingDriver struct{ gestureDriver }

func (d *failedMappingDriver) PrepareKey(key string) (windowsinput.KeyRequest, error) {
	if key == "Key_D" {
		return windowsinput.KeyRequest{}, errors.New("unmapped")
	}
	return d.recordingDriver.PrepareKey(key)
}

func TestChordPreparesEveryKeyBeforeInjection(t *testing.T) {
	d := &failedMappingDriver{}
	c, r := keyboardFixture(t, &d.gestureDriver)
	c.driver = d
	_, err := c.PressDirect(context.Background(), r)
	requireKeyboardError(t, err, "INPUT_INJECTION_FAILED")
	if len(d.downs) > 0 {
		t.Fatal("partial gesture despite mapping failure")
	}
}
