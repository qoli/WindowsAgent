package realtime

import "github.com/qoli/WindowsAgent/internal/evidencereader"

// Frame identity is mandatory even when the pixels are identical. The
// reader revokes the shared binding on every foreground transition.
func compareBinding(a, b *evidencereader.Sample) error {
	if a.Invalid != b.Invalid {
		return ErrSuperseded
	}
	select {
	case <-a.Invalid:
		return ErrSuperseded
	default:
	}
	if a.Source == nil || b.Source == nil || a.Source.Epoch != b.Source.Epoch ||
		a.Width != b.Width || a.Height != b.Height || a.RunID != b.RunID ||
		a.ReaderID != b.ReaderID || b.Sequence < a.Sequence ||
		len(a.Pixels) != 4*a.Width*a.Height || len(b.Pixels) != len(a.Pixels) {
		return ErrFrame
	}
	return nil
}
