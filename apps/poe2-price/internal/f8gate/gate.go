// Package f8gate defines the overlay's synchronous reply to the F8 relay.
// The overlay owns the user's pause setting. The relay never caches it.
package f8gate

type Mode uintptr

const (
	Ready Mode = iota // Existing relay protocol: zero permits a lookup.
	Scanning
	Paused
	Unavailable
)

// Snapshot owns every gesture until its lifecycle ends. While paused the
// relay still has to time key-down to distinguish a hold from either tap.
func Current(scanning, paused bool) Mode {
	if scanning {
		return Scanning
	}
	if paused {
		return Paused
	}
	return Ready
}

func (m Mode) CanStartPress() bool { return m == Ready || m == Paused }
