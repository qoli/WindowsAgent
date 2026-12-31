package f8gate

import "testing"

func TestPausedPermitsOnlyGestureDetection(t *testing.T) {
	for _, tc := range []struct{ scan, pause, press, lookup bool }{
		{false, false, true, true},
		{false, true, true, false},
		{true, false, false, false},
		{true, true, false, false},
	} {
		m := Current(tc.scan, tc.pause, false)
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

func TestMemoryRequiresAgreement(t *testing.T) {
	for _, memory := range []bool{false, true} {
		mode := Current(false, false, memory)
		if !mode.CanStartPress() || !mode.AllowsTap(memory) || mode.AllowsTap(!memory) || memory != (mode == MemoryReady) {
			t.Fatal("unexpected tap mode", mode)
		}
		for _, m := range []Mode{Current(true, false, memory), Current(true, true, memory), Current(false, true, memory), Unavailable, 99} {
			if m.AllowsTap(memory) || m.AllowsTap(!memory) {
				t.Fatal("tap permitted", m)
			}
		}
	}
}
