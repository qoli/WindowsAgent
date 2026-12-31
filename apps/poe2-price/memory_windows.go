//go:build windows && amd64

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/itemtip"
)

type memoryReport struct {
	Source       string             `json:"source"`
	Status       string             `json:"status"`
	Milliseconds int64              `json:"elapsedMs"`
	Item         *memoryItem        `json:"item,omitempty"`
	Metrics      map[string]float64 `json:"metrics,omitempty"`
}

// Diagnostic mode is one foreground read with no relay, app mutex, UI,
// clipboard listener, market request, bridge, persistent logs or retry.
func reportTooltip(w io.Writer) error {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out := memoryReport{Source: "memory", Status: "UNAVAILABLE"}
	h, pid := game()
	if h == 0 {
		out.Status = "NO_GAME"
	} else {
		panel, err := itemtip.Read(ctx, uintptr(h), pid)
		switch {
		case errors.Is(err, itemtip.ErrChanged), errors.Is(err, itemtip.ErrFocus):
			out.Status = "CHANGED"
		case errors.Is(err, itemtip.ErrLayout):
			out.Status = "UNSUPPORTED_LAYOUT"
		case errors.Is(err, itemtip.ErrNoSelection):
			out.Status = "NO_SELECTION"
		case errors.Is(err, itemtip.ErrEmpty):
			out.Status = "EMPTY_CELL"
		case errors.Is(err, itemtip.ErrNoTip):
			out.Status = "NO_TOOLTIP"
		case errors.Is(err, itemtip.ErrAmbiguous):
			out.Status = "AMBIGUOUS"
		case err == nil:
			out.Status = "UNSUPPORTED"
			if m, err := projectPanel(panel); err == nil {
				if it, ok := m.parse(nil); ok {
					out.Status, out.Item, out.Metrics = "ITEM", &m, it.Metrics
				}
			}
		}
		if now, id := game(); now != h || id != pid || ctx.Err() != nil {
			out.Status, out.Item, out.Metrics = "CHANGED", nil, nil
		}
	}
	out.Milliseconds = time.Since(start).Milliseconds()
	return json.NewEncoder(w).Encode(out)
}
