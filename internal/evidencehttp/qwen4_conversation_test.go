package evidencehttp

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func panelPixels(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil || cfg.Width != 2560 || cfg.Height != 1440 {
		t.Fatal("expected the native 2560x1440 test panel")
	}
	if _, err = f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4*cfg.Width*cfg.Height)
	for y := range cfg.Height {
		for x := range cfg.Width {
			r, g, blue, a := img.At(x, y).RGBA()
			if a != 65535 {
				t.Fatal("expected opaque fixture")
			}
			i := ((cfg.Height-1-y)*cfg.Width + x) * 4
			b[i], b[i+1], b[i+2], b[i+3] = byte(blue>>8), byte(g>>8), byte(r>>8), 255
		}
	}
	return b
}

// These are archived test-panel images. Synthetic ticks and receipts
// advance on a fixed timeline. No Windows input client is involved.
func TestNativeQwen4Conversation(t *testing.T) {
	for _, scenario := range []string{"immediate", "delayed", "no-effect"} {
		t.Run(scenario, func(t *testing.T) { replayPanel(t, scenario) })
	}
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
		images = append(images, panelPixels(t, filepath.Join(root, name)))
	}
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
				source := &videocapture.Source{Width: 2560, Height: 1440, CaptureSlot: at, SystemRelativeTime: stamp, Epoch: 1, Monitor: "fixture", PID: 91, RuleStatus: "unmatched"}
				frame := &videocapture.Frame{Source: source, CaptureStarted100ns: stamp, ForegroundExecutable: "Test.exe", ForegroundPath: `C:\Test.exe`, Sequence: seq, ScheduledAt: at, ObservedAt: at, Width: 2560, Height: 1440, PixelFormat: videocapture.PixelFormatBGRX32BottomUp, NativePixels: images[index.Load()]}
				c.hub.Publish(videocapture.Tick{At: at, FPS: 15, Live: true}, videocapture.Sample{Frame: frame, ScheduledAt: at})
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-joined })
	return srv, c, &index, realtime.Task{Goal: "Reach green PASS in the isolated test panel.", Guide: string(guide), Condition: "The central rectangle is green and reads PASS."}
}

func replayPanel(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	srv, _, index, task := panelFixture(t, ctx)
	native, id := acceptanceNative(t, ctx)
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
	stream, err := native.OpenStream(ctx, r, evidencereader.Options{Fresh: true, WaitMS: 200, MaxAgeMS: 500}, func(_ context.Context, h evidencepull.Header) error {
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
	sess, err := realtime.NewSession(task, stream)
	if err != nil {
		t.Fatal(err)
	}
	var last uint64
	type step struct {
		word string
		op   realtime.Operation
		next int32
	}
	timeline := []step{{"START", realtime.Click, 1}, {"NEXT", realtime.Right, 2}, {"PASS", realtime.Done, 2}}
	if scenario == "delayed" {
		timeline = []step{{"START", realtime.Click, 0}, {"START", realtime.Wait, 1}, {"NEXT", realtime.Right, 1}, {"NEXT", realtime.Wait, 2}, {"PASS", realtime.Done, 2}}
	}
	if scenario == "no-effect" {
		timeline = []step{{"START", realtime.Click, 0}, {"START", realtime.Wait, 0}, {"START", realtime.Handoff, 0}}
	}
	for i, step := range timeline {
		want := step.op
		turn, err := sess.Next(ctx, func(_ context.Context, _ realtime.Stage, _ *evidencereader.Sample, _ realtime.Proposal) error {
			return nil
		})
		if err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
		t.Logf("seq %d reading %q proposed %s %q %v", turn.Frame.Sequence, turn.Reading, turn.Op, turn.Target, turn.Point)
		if turn.Op != want || turn.Reading != step.word || turn.Frame.Sequence <= last || turn.Sample.After <= 0 {
			t.Fatal("unexpected proposal or stale frame")
		}
		for j, b := range turn.Branches {
			if (j == 0 && b.Answer.Reused != 0) || (j > 0 && b.Answer.Reused != id.PrefixTokens) {
				t.Fatal("prefix crossed image boundary")
			}
		}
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
		if !want.Pointer() {
			v, err := sess.Verify(ctx, turn.ID)
			if err != nil || v.Verdict != "YES" || v.Frame.Evidence.Sequence <= last {
				t.Fatalf("proof %s %v", v.Verdict, err)
			}
			t.Logf("independent proof %s seq %d, feed %+v", v.Verdict, v.Frame.Evidence.Sequence, stream.Stats())
			break
		}
		if strings.TrimSpace(turn.Target) == "" || turn.Point.X < 640 || turn.Point.X >= 1920 || turn.Point.Y < 432 || turn.Point.Y >= 1008 {
			t.Fatal("outside fixture target")
		}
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
}
