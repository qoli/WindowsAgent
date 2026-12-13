package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeStartupSegment(t *testing.T, root, folder string, at time.Time) string {
	t.Helper()
	end := at.Add(time.Second)
	m := SegmentManifest{SchemaVersion: SchemaVersion, Start: at, End: end, CommittedAt: end, Codec: "h264", Container: "mp4", Width: 1920, Height: 1080, FramesPerSecond: 1, GapCount: 1,
		Records: []Record{{SchemaVersion: SchemaVersion, Kind: "gap", ScheduledAt: at, Gap: &GapEvidence{Stage: "test", Error: "missing"}}}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "segments", folder)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, at.Format("20060102T150405Z")+"-"+end.Format("20060102T150405Z")+".json")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStartupVerifiesAllManifestsBeforeAvailability(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		writeStartupSegment(t, root, "z", at.Add(time.Duration(i)*time.Second))
	}
	last := writeStartupSegment(t, root, "a", at.Add(time.Hour))
	var stats OpenStats
	store, err := OpenStoreWithStats(root, testConfig(), fakeEncoderFactory{}, &stats)
	if err != nil || stats.Segments != 41 || stats.Workers < 1 || stats.Workers > startupScanLimit || !store.AvailableThrough().Equal(at.Add(time.Hour+time.Second)) {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
	if err = os.WriteFile(last, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.listSegments(context.Background(), at, at.Add(time.Second)); err == nil {
		t.Fatal("accepted corruption outside requested range")
	}
	if broken, err := OpenStore(root, testConfig(), fakeEncoderFactory{}); err == nil || broken != nil || !strings.Contains(err.Error(), filepath.Base(last)) {
		t.Fatalf("corrupt: %v", err)
	}
	writeStartupSegment(t, root, "a", at.Add(time.Hour))
	writeStartupSegment(t, root, "duplicate", at)
	if _, err := OpenStore(root, testConfig(), fakeEncoderFactory{}); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlap: %v", err)
	}
}

func TestStartupScanIsDeterministicOnConcurrentCorruption(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root, testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json", "b.json", "c.json", "d.json", "e.json"} {
		if err = os.WriteFile(filepath.Join(root, "segments", name), []byte("bad"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		_, err = store.scanCommitted(context.Background(), &OpenStats{})
		if err == nil || !strings.Contains(err.Error(), "a.json") {
			t.Fatalf("inconsistent scan error: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = store.scanCommitted(ctx, &OpenStats{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
