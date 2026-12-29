package intent

import (
	"time"

	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// The answer channel supports presentation data only. Coordinates are
// thousandths of the last frame, not OS input or monitor selection.
type Tag = osdxml.Tag

type Answer struct {
	Stage     string `json:"stage"`
	Sequence  uint32 `json:"sequence"`
	Version   int    `json:"version"`
	Batch     string `json:"batch"`
	Route     string `json:"route"`
	Image     string `json:"image"`
	At        int64  `json:"atMs"`
	Until     int64  `json:"watchUntilMs,omitempty"`
	Reference *Frame `json:"reference,omitempty"`
	Summary   string `json:"-"`
	Position  []int  `json:"-"`
	Tags      []Tag  `json:"-"`
}

// Each stage is a complete snapshot of what may be shown. A final reply
// closes its batch even if a delayed partial update has a higher sequence.
func (a Answer) newer(batch, stage string, seq uint32) bool {
	if a.Sequence == 0 || a.Sequence > 8192 {
		return false
	}
	switch a.Stage {
	case "accepted", "viewing", "partial", "interrupted":
		if len(a.Tags) > 0 {
			return false
		}
	case "live", "final":
	default:
		return false
	}
	if a.Batch != batch {
		return true
	}
	if stage == "final" || stage == "interrupted" || a.Sequence <= seq {
		return false
	}
	switch stage {
	case "partial", "live":
		return a.Stage == "live" || a.Stage == "partial" || a.Stage == "final" || a.Stage == "interrupted"
	case "viewing":
		return a.Stage != "accepted"
	}
	return true
}

func (a Answer) display() (string, time.Duration) {
	switch a.Stage {
	case "saved":
		return "已擷取", 5 * time.Second
	case "accepted":
		return "已送出", 30 * time.Second
	case "viewing":
		return "讀圖中", 30 * time.Second
	case "live":
		return "持續觀察", 35 * time.Second
	case "partial":
		return "回答中", 35 * time.Second
	case "interrupted":
		return "未完成", 7 * time.Second
	default:
		return "", 24 * time.Second
	}
}

func (a Answer) valid(n Notice, p Profile, now time.Time) bool {
	age := now.UnixMilli() - a.At
	if !a.newer("", "", 0) || !p.Enabled || a.Version != Version || a.Route != p.Route || n.State != "ready" || a.Batch != n.Batch || !validID(a.Batch) || !validID(a.Image) || a.Image != n.frame.ID ||
		age < -5000 || age > 15000 || n.frame.Pressed > now.UnixMilli() || a.Until > now.Add(3605*time.Second).UnixMilli() || a.Until < 0 {
		return false
	}
	if f := a.Reference; f != nil && !f.validReference(n.frame.Pressed, now.UnixMilli()) {
		return false
	}
	return a.Summary != "" && a.layout().Valid()
}

func (f Frame) validReference(from, now int64) bool {
	return validID(f.ID) && f.Width >= 640 && f.Height >= 480 && f.Width <= 16384 && f.Height <= 16384 &&
		f.Width*f.Height <= 40000000 && ruleinventory.ValidHash(f.SHA) && f.Bytes > 0 && f.Bytes <= MaxImage &&
		f.Observed >= from && f.Observed <= now+5000
}

func (a Answer) layout() osdxml.Layout {
	return osdxml.Layout{Summary: a.Summary, Position: a.Position, Tags: a.Tags}
}
