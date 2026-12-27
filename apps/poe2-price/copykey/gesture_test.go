package main

import (
	"slices"
	"testing"
	"time"
)

func TestControllerGestures(t *testing.T) {
	type step struct {
		ms    int
		event string
	}
	for _, tc := range []struct {
		name  string
		steps []step
		want  []gesture
	}{
		{"single", []step{{0, "press"}, {82, "up"}, {332, "up"}, {333, "up"}, {700, "up"}}, []gesture{copyItem}},
		{"Steam pulse", []step{{0, "press"}, {0, "up"}, {265, "up"}}, []gesture{copyItem}},
		{"two taps", []step{{0, "press"}, {40, "up"}, {155, "press"}, {185, "up"}, {500, "up"}}, []gesture{readTooltip}},
		{"both pulses between timer ticks", []step{{0, "press"}, {10, "press"}, {20, "up"}, {500, "up"}}, []gesture{readTooltip}},
		{"double boundary", []step{{0, "press"}, {40, "up"}, {290, "press"}, {400, "up"}}, []gesture{readTooltip}},
		{"two separate copies", []step{{0, "press"}, {40, "up"}, {291, "press"}, {335, "up"}, {600, "up"}}, []gesture{copyItem, copyItem}},
		{"hold fires before release", []step{{0, "press"}, {419, "down"}, {420, "down"}, {800, "down"}, {900, "up"}, {1200, "up"}}, []gesture{dismiss}},
		{"second hold cancels both taps", []step{{0, "press"}, {55, "up"}, {160, "press"}, {580, "down"}, {830, "up"}, {1200, "up"}}, []gesture{dismiss}},
		{"reset mid-hold", []step{{0, "press"}, {400, "reset"}, {450, "down"}, {500, "up"}}, nil},
		{"reset while waiting", []step{{0, "press"}, {25, "up"}, {180, "reset"}, {340, "up"}}, nil},
		{"tap after hold", []step{{0, "press"}, {430, "down"}, {515, "up"}, {640, "press"}, {675, "up"}, {1000, "up"}}, []gesture{dismiss, copyItem}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []gesture
			var p f8Press
			for _, s := range tc.steps {
				now := time.UnixMilli(int64(s.ms))
				var action gesture
				switch s.event {
				case "press":
					action = p.press(now)
				case "up", "down":
					action = p.sample(now, s.event == "down")
				case "reset":
					p = f8Press{}
				default:
					t.Fatal("unknown step")
				}
				if action != idle {
					got = append(got, action)
				}
			}
			if !slices.Equal(got, tc.want) || p.pending() {
				t.Fatalf("got %v pending=%t want %v", got, p.pending(), tc.want)
			}
		})
	}
}

func TestNeverSendsCopyBeforeDecision(t *testing.T) {
	start := time.Unix(1, 0)
	for duration := time.Millisecond; duration < holdThreshold; duration += time.Millisecond {
		var g f8Press
		if g.press(start) != idle || g.sample(start.Add(duration), true) != idle || g.sample(start.Add(duration), false) != idle {
			t.Fatal(duration)
		}
		if g.sample(start.Add(duration+doubleWindow), false) != idle {
			t.Fatal("early copy", duration)
		}
	}
}
