package evidencehttp

import (
	"bytes"
	"context"

	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

// Exercise the production episode loop with private archived stills. The
// fixture exposes only the read-only catalog and has no Windows connection.
func TestNativeReadOnlyStillPair(t *testing.T) {
	root := os.Getenv("QWEN4_STILL_DIR")
	if root == "" || os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" {
		t.Skip("requires private stills and native workers")
	}
	var task realtime.Task
	data, err := os.ReadFile(filepath.Join(root, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &task); err != nil {
		t.Fatal(err)
	}
	const w, h = 2560, 1440
	var images [][]byte
	for _, name := range []string{"first", "second"} {
		f, err := os.Open(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		images = append(images, opaquePixels(t, img, w, h))
	}
	if bytes.Equal(images[0], images[1]) {
		t.Fatal("stills must differ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	srv, _, index := replaySource(t, ctx, w, h, images)
	var once sync.Once
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/rules" {
			t.Error("unexpected request")
			http.Error(w, "unexpected", 400)
			return
		}
		// The first binding already has a frame. Replace it during inference.
		once.Do(func() { time.AfterFunc(200*time.Millisecond, func() { index.Store(1) }) })
		fmt.Fprint(w, `{"rules":[]}`)
	}))
	defer catalog.Close()
	dir := filepath.Join(t.TempDir(), "episode")
	j, err := realtime.NewJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	cfg := realtime.Config{
		Task:   task,
		Scope:  realtime.Scope{},
		Limits: realtime.Limits{Decisions: 1, Repeat: 1, Seconds: 120, MaxAgeMS: 5000},
	}
	connected := make(chan int, 1)
	rt := realtime.Runtime{
		Origin: catalog.URL, Plan: acceptancePlan(t), Peer: acceptancePeer(t, srv),
		RunID: "evr_test", FPS: 15, Stderr: os.Stderr,
		Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() },
	}
	a, err := realtime.Run(ctx, cfg, rt, j)
	t.Logf("read-only end=%s decisions=%d discarded=%d inputs=%d frames=%d accepted=%t", a.End, a.Decisions, a.Discarded, a.Inputs, a.Feed.Frames, a.Accepted)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-connected:
		if status != http.StatusOK {
			t.Fatalf("connect status %d", status)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if a.End != "model_done" || a.Accepted || a.Proof != nil || a.Decisions != 1 || a.Inputs != 0 || len(a.ByStage) != 3 || a.ByStage[realtime.Stability].Requests != 1 || a.ByStage[realtime.Observe].Requests != 1 || a.ByStage[realtime.Decide].Requests != 1 {
		t.Fatal("expected one observed decision")
	}
	turns := replayTurns(t, dir)
	if len(turns) != 1 || !stagedTurn(turns[0]) || turns[0].Op != realtime.Done {
		t.Fatal("missing completion")
	}
	if _, err = os.Stat(filepath.Join(dir, "pixels", turns[len(turns)-1].Frame.Digest+".png")); err != nil {
		t.Fatal(err)
	}
}
