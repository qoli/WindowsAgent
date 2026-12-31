//go:build windows && amd64

package main

import (
	"context"
	"encoding/json"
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

// One bounded foreground read, shared by F8 and the diagnostic.
func currentTooltip(parent context.Context, h uintptr, pid uint32) (memoryItem, string) {
	if h == 0 || pid == 0 {
		return memoryItem{}, "NO_GAME"
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	panel, err := itemtip.Read(ctx, h, pid)
	if ctx.Err() != nil {
		return memoryItem{}, panelStatus(ctx.Err())
	}
	if err != nil {
		return memoryItem{}, panelStatus(err)
	}
	m, err := projectPanel(panel)
	if now, id := game(); uintptr(now) != h || id != pid {
		return memoryItem{}, "CHANGED"
	}
	return m, panelStatus(err)
}

// Diagnostic mode is one foreground read with no relay, app mutex, UI,
// clipboard listener, market request, bridge, persistent logs or retry.
func reportTooltip(w io.Writer) error {
	start := time.Now()
	h, pid := game()
	m, status := currentTooltip(context.Background(), uintptr(h), pid)
	out := memoryReport{Source: memorySource, Status: status}
	if status == "ITEM" {
		if it, ok := m.parse(nil); ok {
			out.Item, out.Metrics = &m, it.Metrics
		} else {
			out.Status = "UNSUPPORTED"
		}
	}
	out.Milliseconds = time.Since(start).Milliseconds()
	return json.NewEncoder(w).Encode(out)
}
