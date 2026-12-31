// Package f8gate defines the overlay's synchronous reply to the F8 relay.
// The overlay owns the user's pause setting. The relay never caches it.
package f8gate

type Mode uintptr

const (
	Ready Mode = iota // Existing relay protocol: zero permits a lookup.
	Scanning
	Paused
	Unavailable
	MemoryReady // Distinct from zero so a legacy relay cannot start a copy.
)

// Snapshot owns every gesture until its lifecycle ends. While paused the
// relay still has to time key-down to distinguish a hold from either tap.
func Current(scanning, paused, memory bool) Mode {
	if scanning {
		return Scanning
	}
	if paused {
		return Paused
	}
	if memory {
		return MemoryReady
	}
	return Ready
}

func (m Mode) CanStartPress() bool { return m == Ready || m == MemoryReady || m == Paused }

// Both processes must agree at dispatch. A missing or mismatched setting
// during an upgrade must never turn a requested read into game input.
func (m Mode) AllowsTap(memory bool) bool {
	return m == Current(false, false, memory)
}
