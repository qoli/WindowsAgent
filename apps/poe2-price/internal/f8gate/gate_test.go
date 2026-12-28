package f8gate

import "testing"

func TestPausedPermitsOnlyGestureDetection(t *testing.T) {
	for _, tc := range []struct{ scan, pause, press, lookup bool }{
		{false, false, true, true},
		{false, true, true, false},
		{true, false, false, false},
		{true, true, false, false},
	} {
		m := Current(tc.scan, tc.pause)
		if m.CanStartPress() != tc.press || (m == Ready) != tc.lookup {
			t.Errorf("unexpected gate %+v: %d", tc, m)
		}
	}
	for _, m := range []Mode{Unavailable, Mode(99)} {
		if m.CanStartPress() {
			t.Fatal("invalid relay reply admitted")
		}
	}
}
