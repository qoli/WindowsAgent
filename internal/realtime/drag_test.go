package realtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDragPlaybackDuration(t *testing.T) {
	for _, tc := range []struct {
		name             string
		configured, want uint32
	}{
		{"default", 0, 332},
		{"custom", 1375, 1375},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _ := episodeFixture(t, "DRAG tile | slot", "300,500", "600,500", "MOVE cursor", "320,500", "DONE")
			e.config.Scope = DesktopScope()
			e.config.DragDurationMS = tc.configured
			if err := e.run(context.Background()); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(filepath.Join(e.log.root, "events.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			d := json.NewDecoder(f)
			var receipts []Call
			for d.More() {
				var row struct {
					Event string
					Data  json.RawMessage
				}
				if err := d.Decode(&row); err != nil {
					t.Fatal(err)
				}
				if row.Event == "receipt" {
					var r Receipt
					if err := json.Unmarshal(row.Data, &r); err != nil {
						t.Fatal(err)
					}
					receipts = append(receipts, r.Call)
				}
			}
			if len(receipts) != 2 || receipts[0].SpringDrag != (tc.configured == 0) || receipts[0].Op != Drag || receipts[0].DurationMS != tc.want ||
				receipts[1].Op != Move || receipts[1].DurationMS != 0 {
				t.Fatal(receipts)
			}
		})
	}
}

func TestDragEpisode(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		op             Operation
		want           int
	}{
		{"one gesture", "300,500", "600,500", Drag, 1},
		{"source outside", "0,0", "600,500", Drag, 0},
		{"destination outside", "300,500", "999,999", Drag, 0},
		{"same pixel", "300,500", "300,500", Drag, 1},
		{"click only", "300,500", "600,500", Click, 0},
		{"missing destination", "300,500", "unknown", Drag, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answers := []string{"DRAG tile | slot", tc.from, tc.to}
			e, _, h := episodeFixture(t, append(answers, "DONE")...)
			e.config.Scope.Operations = []Operation{tc.op}
			if err := e.config.Validate(); err != nil {
				t.Fatal(err)
			}
			if err := e.run(context.Background()); err != nil || h.calls != tc.want || h.preflight != tc.want || e.result.Receipts != tc.want || e.result.Inputs != tc.want {
				t.Fatal(err, h, e.result)
			}
		})
	}
}
func TestMalformedDrag(t *testing.T) {
	for _, text := range []string{"DRAG tile", "DRAG | slot", "DRAG tile | ", "DRAG tile | slot | next", "DRAG tile | slot\nCLICK other", "CLICK tile | slot"} {
		if _, err := parseDecision(text); err == nil {
			t.Fatal(text)
		}
	}
}

func TestStationaryDragDecision(t *testing.T) {
	e, _, h := episodeFixture(t, "DRAG tile | slot", "350,400", "350,400", "HANDOFF")
	e.config.Scope = DesktopScope()
	if err := e.run(context.Background()); err != nil || h.calls != 1 || e.result.Receipts != 1 || e.result.Vetoes != 0 {
		t.Fatal(err, h, e.result)
	}
}
