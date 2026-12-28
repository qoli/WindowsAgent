package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPoE2GemFooterOCR(t *testing.T) {
	pkg := loadPoE2Stream(t, "gem-window")
	line := func(s string) snapshotObject { return textBox(99, 12, 90, s) }
	weak := line("0/500")
	weak["recognitionConfidence"] = .89
	weakBox := line("0/500")
	weakBox["detectionConfidence"] = .69
	for _, tc := range []struct {
		name  string
		boxes []snapshotObject
		want  string
	}{
		{"empty", []snapshotObject{line("0/500")}, "0"},
		{"full", []snapshotObject{line("500 / 500")}, "500"},
		{"padded", []snapshotObject{line(" 191 / 500 ")}, "191"},
		{"wide", []snapshotObject{line("２０３　／　５００")}, "203"},
		{"mixed", []snapshotObject{line("２2４ / 500")}, "224"},
		{"absent", []snapshotObject{}, "null"},
		{"weak", []snapshotObject{weak}, "null"},
		{"weak-box", []snapshotObject{weakBox}, "null"},
		{"noise-only", []snapshotObject{line("X"), line("2")}, "null"},
		{"isolated-digit", []snapshotObject{line("2"), line("225/500")}, "225"},
		{"elsewhere", []snapshotObject{textBox(8, 12, 90, "0/500")}, "null"},
		{"split", []snapshotObject{line("19"), line("/500")}, "null"},
		{"duplicate", []snapshotObject{line("19/500"), line("19/500")}, "null"},
		{"conflict", []snapshotObject{line("19/500"), line("20/500")}, "null"},
		{"partial-conflict", []snapshotObject{line("19/500"), line("20/50")}, "null"},
		{"truncated", []snapshotObject{line("19/50")}, "null"},
		{"no-capacity", []snapshotObject{line("0/0")}, "null"},
		{"oversized", []snapshotObject{line("501/900")}, "null"},
		{"too-many", []snapshotObject{line("501/500")}, "null"},
		{"confusable", []snapshotObject{line("1O/500")}, "null"},
		{"leading-zero", []snapshotObject{line("019/500")}, "null"},
		{"separate-numbers", []snapshotObject{line("1 9/500")}, "null"},
		{"other-digits", []snapshotObject{line("١٢/500")}, "null"},
		{"provider", []snapshotObject{line("191/500")}, "SNAPSHOT_OCR_SOURCE"},
		{"pid", []snapshotObject{line("191/500")}, "SNAPSHOT_OCR_FOREGROUND"},
		{"wrong-size", []snapshotObject{line("191/500")}, "SNAPSHOT_OCR_BOUNDS"},
		{"stale", []snapshotObject{line("191/500")}, "SNAPSHOT_STALE_FRAME"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui := &snapshotUI{fault: tc.name}
			calls := 0
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				calls++
				if id != "poe2/gem-count" || len(in) != 0 || calls != 1 {
					return nil, fmt.Errorf("unexpected child %s %v", id, in)
				}
				raw, err := ui.Call(ctx, id, in)
				if err != nil {
					return nil, err
				}
				var data snapshotObject
				if err := json.Unmarshal(raw, &data); err != nil {
					return nil, err
				}
				data["regions"] = tc.boxes
				if tc.name == "wrong-size" {
					data["evidence"].(snapshotObject)["image"] = snapshotObject{"width": 225, "height": 48}
				}
				return json.Marshal(data)
			})
			in := snapshotObject{"expectedProcessId": 7, "mode": "COUNT", "after": "1970-01-01T00:00:00Z"}
			if tc.name == "pid" {
				in["expectedProcessId"] = 8
			}
			if tc.name == "stale" {
				in["after"] = "1970-01-01T00:16:41Z"
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, caller, &fixtureReporter{})
			if calls != 1 {
				t.Fatalf("OCR calls = %d, error = %v", calls, err)
			}
			if strings.HasPrefix(tc.want, "SNAPSHOT_") {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("want %s, got %s, %v", tc.want, out, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct{ Count json.RawMessage }
			if err := json.Unmarshal(out, &result); err != nil || string(result.Count) != tc.want {
				t.Fatalf("want count %s, got %s, %v", tc.want, out, err)
			}
		})
	}
}
