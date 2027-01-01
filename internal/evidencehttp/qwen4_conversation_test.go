package evidencehttp

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func replayPixels(t *testing.T, path string, width, height int) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil || cfg.Width != width || cfg.Height != height {
		t.Fatalf("expected a %dx%d opaque PNG", width, height)
	}
	if _, err = f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return opaquePixels(t, img, width, height)
}

func opaquePixels(t *testing.T, img image.Image, width, height int) []byte {
	t.Helper()
	if img.Bounds() != image.Rect(0, 0, width, height) {
		t.Fatal("invalid fixture dimensions")
	}
	b := make([]byte, 4*width*height)
	for y := range height {
		for x := range width {
			r, g, blue, a := img.At(x, y).RGBA()
			if a != 65535 {
				t.Fatal("expected opaque fixture")
			}
			i := ((height-1-y)*width + x) * 4
			b[i], b[i+1], b[i+2], b[i+3] = byte(blue>>8), byte(g>>8), byte(r>>8), 255
		}
	}
	return b
}

// These are archived test-panel images. Synthetic ticks and receipts
// advance on a fixed timeline. No Windows input client is involved.
func TestNativeQwen4Conversation(t *testing.T) {
	for _, scenario := range []string{"immediate", "delayed", "no-effect", "reuse-delayed", "reuse-no-effect"} {
		t.Run(scenario, func(t *testing.T) { replayPanel(t, scenario) })
	}
}

// The recorded display shows 7 after the first request for 9. A completed
// input must not be substituted for what the model sees. This is a fixed
// offline timeline with simulated receipts, never a live calculator driver.
func TestNativeQwen4Recovery(t *testing.T) {
	root := os.Getenv("QWEN4_RECOVERY_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires private recovery replay and exclusive M2 Ultra")
	}
	const w, h = 768, 576
	guide, err := os.ReadFile(filepath.Join(root, "guide.txt"))
	if err != nil {
		t.Fatal(err)
	}
	timeline := []expectedTurn{
		{"0", realtime.Click, 1}, {"0", realtime.Wait, 2},
		{"7", realtime.Click, 3}, {"7", realtime.Wait, 4},
		{"0", realtime.Click, 5}, {"0", realtime.Wait, 6},
		{"9", realtime.Click, 7}, {"9", realtime.Wait, 8},
		{"97", realtime.Done, 9},
	}
	var images [][]byte
	for i := range timeline {
		name := fmt.Sprintf("read-%02d.png", i+1)
		images = append(images, replayPixels(t, filepath.Join(root, name), w, h))
	}
	images = append(images, replayPixels(t, filepath.Join(root, "proof.png"), w, h))
	b, err := os.ReadFile(filepath.Join(root, "targets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var boxes [][]int
	if json.Unmarshal(b, &boxes) != nil || len(boxes) != 4 {
		t.Fatal("expected four target rectangles")
	}
	var targets []image.Rectangle
	for _, box := range boxes {
		if len(box) != 4 || box[0] < 0 || box[0] >= box[2] || box[2] > w || box[1] < 0 || box[1] >= box[3] || box[3] > h {
			t.Fatal("invalid target rectangle")
		}
		targets = append(targets, image.Rect(box[0], box[1], box[2], box[3]))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	srv, _, index := replaySource(t, ctx, w, h, images)
	runConversation(t, ctx, srv, index, conversationReplay{
		task: realtime.Task{Goal: "Display 97 in Calculator.", Guide: string(guide), Condition: "The white Calculator number display shows exactly 97."},
		plan: acceptanceGrid(t, w, h), reuse: true, timeline: timeline, targets: targets,
	})
}

func panelFixture(t *testing.T, ctx context.Context) (*Server, *fakeRunControl, *atomic.Int32, realtime.Task) {
	t.Helper()
	root := os.Getenv("QWEN4_CONVERSATION_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires private test panel replay and exclusive M2 Ultra")
	}
	guide, err := os.ReadFile(filepath.Join(root, "guide.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var images [][]byte
	for _, name := range []string{"preflight-1.png", "preflight-2.png", "proof.png"} {
		images = append(images, replayPixels(t, filepath.Join(root, name), 2560, 1440))
	}
	srv, c, index := replaySource(t, ctx, 2560, 1440, images)
	return srv, c, index, realtime.Task{Goal: "Reach green PASS in the isolated test panel.", Guide: string(guide), Condition: "The central rectangle is green and reads PASS."}
}

func replaySource(t *testing.T, ctx context.Context, width, height int, images [][]byte) (*Server, *fakeRunControl, *atomic.Int32) {
	t.Helper()
	srv, c := newPullFixture(t)
	c.acquisition = ctx
	var clock atomic.Int64
	clock.Store(100000000)
	srv.counter = func() (int64, error) { return clock.Add(1), nil }
	var index atomic.Int32
	stop, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		ticker := time.NewTicker(time.Second / 15)
		defer ticker.Stop()
		for seq := uint64(1); ; seq++ {
			select {
			case <-stop:
				return
			case at := <-ticker.C:
				at = at.UTC()
				stamp := clock.Add(10000)
				source := &videocapture.Source{Width: width, Height: height, CaptureSlot: at, SystemRelativeTime: stamp, Epoch: 1, Monitor: "fixture", PID: 91, RuleStatus: "unmatched"}
				frame := &videocapture.Frame{Source: source, CaptureStarted100ns: stamp, ForegroundExecutable: "Test.exe", ForegroundPath: `C:\Test.exe`, Sequence: seq, ScheduledAt: at, ObservedAt: at, Width: width, Height: height, PixelFormat: videocapture.PixelFormatBGRX32BottomUp, NativePixels: images[index.Load()]}
				c.hub.Publish(videocapture.Tick{At: at, FPS: 15, Live: true}, videocapture.Sample{Frame: frame, ScheduledAt: at})
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-joined })
	return srv, c, &index
}

// The expected text, operations and locations are test assertions. They
// are never included in an observation, a model prompt or a receipt.
type expectedTurn struct {
	word string
	op   realtime.Operation
	next int32
}
type conversationReplay struct {
	task     realtime.Task
	plan     *qwen4.Plan
	reuse    bool
	timeline []expectedTurn
	targets  []image.Rectangle
}

func replayPanel(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	srv, _, index, task := panelFixture(t, ctx)
	scenario, reuse := strings.CutPrefix(scenario, "reuse-")
	timeline := []expectedTurn{{"START", realtime.Click, 1}, {"NEXT", realtime.Right, 2}, {"PASS", realtime.Done, 2}}
	if scenario == "delayed" {
		timeline = []expectedTurn{{"START", realtime.Click, 0}, {"START", realtime.Wait, 1}, {"NEXT", realtime.Right, 1}, {"NEXT", realtime.Wait, 2}, {"PASS", realtime.Done, 2}}
	}
	if scenario == "no-effect" {
		timeline = []expectedTurn{{"START", realtime.Click, 0}, {"START", realtime.Wait, 0}, {"START", realtime.Handoff, 0}}
	}
	panel := image.Rect(640, 432, 1920, 1008)
	targets := []image.Rectangle{panel, panel}
	if scenario == "no-effect" {
		targets = targets[:1]
	}
	runConversation(t, ctx, srv, index, conversationReplay{
		task: task, plan: acceptancePlan(t), reuse: reuse, timeline: timeline, targets: targets,
	})
}

func runConversation(t *testing.T, ctx context.Context, srv *Server, index *atomic.Int32, clip conversationReplay) {
	t.Helper()
	native, id := acceptanceNative(t, ctx, clip.plan)
	defer native.Close()
	peer := acceptancePeer(t, srv)
	connected := make(chan int, 1)
	r, err := peer.Attach(ctx, "evr_test", 15, func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := r.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	if <-connected != 200 {
		t.Fatal("connect failed")
	}
	opts := qwen4.StreamOptions{Pull: evidencereader.Options{Fresh: true, WaitMS: 200, MaxAgeMS: 500}, ReuseIdentical: clip.reuse}
	stream, err := native.OpenStream(ctx, r, opts, func(_ context.Context, h evidencepull.Header) error {
		if h.ForegroundExecutable != "Test.exe" {
			return evidencereader.ErrBinding
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	}()
	// Advertise the simulated pointer tools independently of the expected
	// transcript. An unscoped standalone session only offers WAIT/DONE/HANDOFF.
	sess, err := realtime.NewSessionWithScope(clip.task, stream, realtime.Scope{
		Operations: []realtime.Operation{realtime.Click, realtime.Right}, FullScreen: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.SetLocators([]string{"locate-vlm"}, nil); err != nil {
		t.Fatal(err)
	}
	var last uint64
	var prior realtime.FrameRef
	var decisionPin int
	click := 0
	for i, step := range clip.timeline {
		want := step.op
		turn, err := sess.Next(ctx, func(_ context.Context, _ realtime.Stage, _ *evidencereader.Sample, _ realtime.Proposal) error {
			return nil
		})
		if err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
		t.Logf("seq %d reading %q proposed %s %q %v", turn.Frame.Sequence, turn.Reading, turn.Op, turn.Target, turn.Point)
		if turn.Op != want || turn.Reading != step.word || !stagedTurn(turn) || turn.Frame.Sequence <= last || turn.Sample.After <= 0 {
			t.Fatal("unexpected proposal or stale frame")
		}
		identical := clip.reuse && prior.Digest == turn.Frame.Digest
		for j, b := range turn.Branches {
			wantTokens := 0
			if b.Stage == realtime.Locate || (b.Stage == realtime.Observe && identical) {
				wantTokens = id.PrefixTokens
			}
			if b.Stage == realtime.Decide {
				wantTokens = decisionPin
				if b.Answer.TextPin <= decisionPin || b.Answer.TextPin+id.ImageTokens >= b.Answer.Prompt {
					t.Fatal("invalid text checkpoint", b.Answer.Metrics)
				}
				decisionPin = b.Answer.TextPin
			} else if b.Answer.TextPin != 0 {
				t.Fatal("decision history outside Decide", b.Stage)
			}
			var source uint64
			if j == 0 && identical {
				source = prior.Sequence
			}
			if b.Stage == realtime.Stability && b.Answer.Prompt < 4*id.ImageTokens {
				t.Fatal("missing Stability images", b.Answer.Metrics)
			}
			if b.Answer.Reused != wantTokens || b.ReusedImage != source || (b.VisionMS > 0) != (j == 0) {
				t.Fatal("unexpected image or prefix reuse", b)
			}
			if j == 0 {
				t.Logf("first branch %.1fms reused %d from %d", b.ElapsedMS, b.Answer.Reused, b.ReusedImage)
			}
		}
		prior = turn.Frame
		last = turn.Frame.Sequence
		if want == realtime.Wait {
			index.Store(step.next)
			if err := sess.Wait(turn.ID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if want == realtime.Handoff {
			if err := sess.Handoff(turn.ID); err != nil {
				t.Fatal(err)
			}
			break
		}
		if want == realtime.Done {
			if err := sess.Done(turn.ID); err != nil {
				t.Fatal(err)
			}
			break
		}
		if click >= len(clip.targets) || strings.TrimSpace(turn.Target) == "" || !image.Pt(turn.Point.X, turn.Point.Y).In(clip.targets[click]) {
			t.Fatal("outside fixture target")
		}
		click++
		guard, err := stream.Latest(ctx, last)
		if err != nil {
			t.Fatal(err)
		}
		_, err = sess.Send(ctx, turn.ID, guard, func(ctx context.Context, call realtime.Call, accept func(realtime.Submission) error) (realtime.Receipt, error) {
			a := realtime.Submission{Call: call, Invocation: fmt.Sprintf("act_replay_%d", i)}
			if err := accept(a); err != nil {
				return realtime.Receipt{}, err
			}
			index.Store(step.next)
			return realtime.Receipt{Submission: a, State: "COMPLETED"}, nil
		}, func(realtime.Submission) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if _, err = sess.Receive(); err != nil {
			t.Fatal(err)
		}
		last = guard.Sequence
	}
	if click != len(clip.targets) || stream.Stats().Barriers != uint64(len(clip.timeline)-1) {
		t.Fatal("incomplete replay or missing freshness barrier")
	}
}
