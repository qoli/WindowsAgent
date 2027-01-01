package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// A newer image arrives after preflight but before the actual write.
// The same binding survives, so neither change can suppress the drag.
type dispatchFrames struct {
	*fakeLive
	latest *evidencereader.Sample
}

func (f *dispatchFrames) Refresh(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	guard, err := f.fakeLive.Refresh(ctx, after)
	if err != nil {
		return nil, err
	}
	p := f.frame(f.sample(guard.Sequence))
	p.Pixels = slices.Clone(f.pixels)
	// 100 pixels at the upper left, in bottom-up memory order.
	for y := 0; y < 10; y++ {
		i := (p.Height - 1 - y) * p.Width * 4
		clear(p.Pixels[i : i+40])
	}
	p.SHA256 = fmt.Sprintf("%x", sha256.Sum256(p.Pixels))
	f.latest = p
	return guard, nil
}

func (f *dispatchFrames) Snapshot() (*evidencereader.Sample, <-chan struct{}, error) {
	return f.latest, nil, nil
}

func TestObserveThroughReceiptAndNewFrame(t *testing.T) {
	e, m, h := liveEpisodeFixture(t, "ready", "DRAG middle | corner", "500,500", "0,0", "moved", "DONE")
	e.config.Scope = DesktopScope()
	m.guardChange = true // Only the center has changed on the guard.
	f := &dispatchFrames{fakeLive: m}
	e.stream, e.session.stream = f, f
	if err := e.run(context.Background()); err != nil || h.calls != 1 || m.barriers != 1 || e.result.Receipts != 1 || e.result.Decisions != 2 {
		t.Fatal(err, e.result)
	}
	data, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var row struct {
			Event string
			Data  struct {
				Stage   Stage
				Frame   FrameRef
				Changes screenChanges
				Call    Call
			}
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Event {
		case "inference.start":
			events = append(events, string(row.Data.Stage))
			if len(events) <= 4 && row.Data.Frame.Sequence != 1 || len(events) > 4 && row.Data.Frame.Sequence <= f.latest.Sequence {
				t.Fatal("wrong inference frame", row.Data)
			}
		case "guard", "input.sending":
			events = append(events, row.Event)
			c := row.Data.Changes
			if !c.DigestChanged || c.Global || !c.Tile || c.Target == nil || c.Destination == nil ||
				*c.Target != (row.Event == "guard") || *c.Destination != (row.Event == "input.sending") {
				t.Fatal("incorrect change report", line)
			}
		case "input.prepared":
			events = append(events, row.Event)
			c := row.Data.Call
			if c.Frame.Sequence != 1 || c.Guard.Sequence != 2 || c.Point != (Point{500, 250}) || c.To != (Point{}) {
				t.Fatal("changed input", c)
			}
		case "submission", "receipt":
			events = append(events, row.Event)
		}
	}
	want := []string{"observe", "decide", "locate", "locate", "guard", "input.prepared", "input.sending", "submission", "receipt", "observe", "decide"}
	if !slices.Equal(events, want) || m.prompts[4] != m.prompts[0] || !strings.Contains(m.prompts[5], acknowledged) ||
		!strings.Contains(m.prompts[5], `"observed":"ready"`) || strings.Contains(m.prompts[5], "500,500") {
		t.Fatal(events, m.prompts)
	}
}
