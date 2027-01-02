package evidencehttp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/modelapi"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

// Exercise the actual HTTP payloads and loop on a synthetic panel. The
// server, source frames and pointer driver never access a real desktop.
func TestToolProfileEpisode(t *testing.T) {
	t.Run("normal", func(t *testing.T) { runToolProfileEpisode(t, false) })
	t.Run("disconnect", func(t *testing.T) { runToolProfileEpisode(t, true) })
}

func runToolProfileEpisode(t *testing.T, disconnect bool) {
	type spec struct {
		width, height, limit, images int
		effort                       string
	}
	specs := map[realtime.Stage]spec{
		realtime.Stability: {160, 90, 70, 4, "minimal"},
		realtime.Observe:   {320, 180, 760, 1, "low"},
		realtime.Decide:    {240, 135, 520, 1, "medium"},
		realtime.Locate:    {640, 360, 110, 1, "high"},
	}
	requests := []struct {
		tool   realtime.Stage
		answer string
	}{
		{realtime.Stability, "READY"}, {realtime.Observe, "Blue control"}, {realtime.Decide, "CLICK blue control"}, {realtime.Locate, "500,500"},
		{realtime.Stability, "READY"}, {realtime.Observe, "Green control"}, {realtime.Decide, "HANDOFF"},
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1) - 1)
		// Interrupt Decide once. The next request must be a new four-image
		// Stability window, never a second Decide on the old image.
		interrupt := disconnect && i == 2
		if disconnect && i > 2 {
			i -= 3
		}
		if i >= len(requests) {
			t.Error("unexpected extra call")
			w.WriteHeader(400)
			return
		}
		step := requests[i]
		want := specs[step.tool]
		var body struct {
			Model    string
			Limit    int    `json:"max_tokens"`
			Effort   string `json:"reasoning_effort"`
			Messages []struct {
				Content []struct {
					Type, Text string
					Image      struct{ URL string } `json:"image_url"`
				}
			}
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 1 || body.Model != string(step.tool) || body.Limit != want.limit || body.Effort != want.effort || r.Header.Get("Authorization") != "Bearer fixture-"+body.Model {
			t.Errorf("wrong profile at call %d, got %s limit %d", i, body.Model, body.Limit)
			w.WriteHeader(400)
			return
		}
		n := 0
		var text strings.Builder
		for _, part := range body.Messages[0].Content {
			if part.Type == "text" {
				text.WriteString(part.Text)
				continue
			}
			n++
			raw := strings.TrimPrefix(part.Image.URL, "data:image/png;base64,")
			im, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(raw)))
			if err != nil || im.Bounds().Dx() != want.width || im.Bounds().Dy() != want.height {
				t.Error("bad image dimensions", step.tool, err)
				w.WriteHeader(400)
				return
			}
			red, _, _, _ := im.At(0, 0).RGBA()
			if (red > 0) != (i >= 4) {
				t.Error("stale image following receipt", step.tool)
			}
		}
		if n != want.images || (i == 2 && !strings.Contains(text.String(), "Blue control")) || (i == 6 && !strings.Contains(text.String(), "Green control")) {
			t.Error("incorrect frame count or context", i, n)
		}
		if interrupt {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprintf(w, `{"model":%q,"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":%q}}],"usage":{"prompt_tokens":320,"completion_tokens":4}}`, body.Model, step.answer)
	}))
	defer server.Close()
	plans := map[realtime.Stage]realtime.InferencePlan{}
	for stage, s := range specs {
		key := "TEST_" + strings.ToUpper(string(stage))
		t.Setenv(key, "fixture-"+string(stage))
		p, err := modelapi.Inspect(modelapi.Config{API: modelapi.ChatCompletions, Endpoint: server.URL + "/chat/completions", APIKeyEnv: key, Model: string(stage), ReasoningEffort: s.effort, Width: s.width, Height: s.height, MaxOutputTokens: s.limit, ChatOptions: modelapi.ChatOptions{MaxTokensField: "max_tokens"}})
		if err != nil {
			t.Fatal(err)
		}
		plans[stage] = p
	}
	base := plans[realtime.Decide]
	delete(plans, realtime.Decide)
	plan, err := realtime.WithTools(base, plans)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	imgs := [][]byte{make([]byte, 2560*1440*4), make([]byte, 2560*1440*4)}
	for i := 2; i < len(imgs[1]); i += 4 {
		imgs[1][i] = 255
	}
	srv, c, index := replaySource(t, ctx, 2560, 1440, imgs)
	connected := make(chan int, 1)
	rt := realtime.Runtime{Plan: plan, Device: realtime.WindowsDevice{Peer: acceptancePeer(t, srv), Origin: panelHTTP(t, index, nil)}, RunID: "evr_test", FPS: 15, Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() }}
	dir := filepath.Join(t.TempDir(), "episode")
	j, err := realtime.NewJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := realtime.Config{Locators: []string{"locate-vlm"}, Task: realtime.Task{Goal: "Use the panel", Guide: "Which control is visible?\nSelect the fixture button.", Condition: "Test panel changed."}, Scope: realtime.Scope{Operations: []realtime.Operation{realtime.Click}, FullScreen: true}, Limits: realtime.Limits{Actions: 1, Decisions: 2}}
	a, err := realtime.Run(ctx, cfg, rt, j)
	if closeErr := j.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	wantCalls := int32(7)
	if disconnect {
		wantCalls += 3
	}
	if err != nil || a.End != "handoff" || a.Receipts != 1 || a.Inputs != 1 || a.Decisions != 2 || calls.Load() != wantCalls || c.hub.Stats().LiveReaders != 0 || <-connected != 200 {
		t.Fatal(err, a, calls.Load())
	}
	turns := replayTurns(t, dir)
	if disconnect {
		if len(turns) != 3 || a.Discarded != 1 || a.Waits != 0 || len(turns[0].Budgets) != 3 ||
			turns[0].Budgets[2].Failure != "MODEL_API_TRANSPORT" || turns[0].Op != "" ||
			len(turns[1].StabilityFrames) != 4 || turns[1].StabilityFrames[0].Sequence <= turns[0].Frame.Sequence {
			t.Fatal("missing transport discard or fresh turn", a)
		}
		turns = turns[1:]
	}
	if len(turns) != 2 || turns[0].Point != (realtime.Point{X: 1281, Y: 720}) || turns[1].Frame.Sequence <= turns[0].Frame.Sequence {
		t.Fatal("native coordinate mapping or receipt barrier", turns[0].Point)
	}
	for _, turn := range turns {
		for i, b := range turn.Budgets {
			if b.MaxTokens != specs[b.Stage].limit || turn.Branches[i].Frame != turn.Frame || turn.Branches[i].Answer.ResolvedModel != string(b.Stage) {
				t.Fatal("wrong recorded tool", b.Stage)
			}
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	var manifest struct {
		Tools map[realtime.Stage]struct {
			Model           string
			MaxOutputTokens int
		}
	}
	if err != nil || json.Unmarshal(raw, &manifest) != nil || len(manifest.Tools) != len(realtime.InferenceTools()) || strings.Contains(string(raw), server.URL) || strings.Contains(string(raw), "TEST_STABILITY") {
		t.Fatal("invalid manifest")
	}
	for k, s := range specs {
		if manifest.Tools[k].Model != string(k) || manifest.Tools[k].MaxOutputTokens != s.limit {
			t.Fatal("missing manifest profile", k)
		}
	}
}
