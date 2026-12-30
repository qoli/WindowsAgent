package evidencehttp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// This opt-in test runs the actual model over reverse mTLS with the real
// Evidence server, native pixels, selection clocks and generation protocol.
// It has a synthetic source. It does not prove a live Windows task.
func TestNativeQwen4Evidence(t *testing.T) {
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" {
		t.Skip("requires an exclusive M2 Ultra inference window")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	native, identity := acceptanceNative(t, ctx, acceptancePlan(t))
	defer native.Close()
	s, c := newPullFixture(t)
	c.acquisition = ctx
	var qpc atomic.Int64
	qpc.Store(100000000)
	afterBarrier := make(chan func(), 1)
	s.counter = func() (int64, error) {
		now := qpc.Add(10000)
		select {
		case capture := <-afterBarrier:
			// Generate the proof only after the reader has requested a
			// new Windows barrier and its value has been sampled.
			capture()
		default:
		}
		return now, nil
	}
	peer := acceptancePeer(t, s)
	input, in := io.Pipe()
	out, output := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := native.Serve(ctx, qwen4.Live(peer), input, output)
		done <- err
		output.Close()
		input.Close()
	}()
	defer func() {
		in.Close()
		out.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	w, r := json.NewEncoder(in), json.NewDecoder(out)
	var ready struct {
		Protocol, Mode string
		Runtime        qwen4.Identity
	}
	if err := r.Decode(&ready); err != nil || ready.Protocol != qwen4.Protocol || ready.Mode != "evidence" || ready.Runtime != identity {
		t.Fatalf("wrong runtime: %v", err)
	}
	var id int64
	call := func(req qwen4.Request) qwen4.Result {
		t.Helper()
		id++
		req.ID = id
		if err := w.Encode(req); err != nil {
			t.Fatal(err)
		}
		var result qwen4.Result
		if req.Op == "attach" {
			if err := r.Decode(&result); err != nil || result.Event != "listening" {
				t.Fatalf("listen: %v %+v", err, result)
			}
			if w := local(s, "POST", "/v1/evidence/runs/evr_test/connect"); w.Code != 200 {
				t.Fatalf("connect: %d", w.Code)
			}
		}
		if err := r.Decode(&result); err != nil || result.Event != "result" || result.ID != id || result.Code != "" {
			t.Fatalf("%s: %v %+v", req.Op, err, result)
		}
		t.Logf("%s %.1f ms, observe %.1f, vision %.1f, response %+v", req.Op, result.ElapsedMS, result.ObserveMS, result.VisionMS, result.Answer)
		return result
	}
	call(qwen4.Request{Op: "attach", RunID: "evr_test", FPS: 15})
	publish := func(seq uint64, redTop bool) {
		stamp := qpc.Add(1)
		const w, h = 1280, 720
		pixels := make([]byte, w*h*4)
		for i := 0; i < w*h; i++ {
			// Deliberately asymmetric in both channel and row order.
			if (i >= w*h/2) == redTop {
				pixels[4*i+2] = 255
			} else {
				pixels[4*i] = 255
			}
			pixels[4*i+3] = 255
		}
		at := time.Now().UTC().Truncate(time.Second).Add(time.Duration(seq) * time.Second)
		source := &videocapture.Source{Width: w, Height: h, CaptureSlot: at, SystemRelativeTime: stamp, Epoch: 1, Monitor: "fixture", PID: 91, RuleStatus: "unmatched"}
		frame := &videocapture.Frame{Source: source, CaptureStarted100ns: stamp, ForegroundExecutable: "Test.exe", ForegroundPath: `C:\Test.exe`, Sequence: seq, ScheduledAt: at, ObservedAt: at, Width: w, Height: h, PixelFormat: videocapture.PixelFormatBGRX32BottomUp, NativePixels: pixels}
		c.hub.Publish(videocapture.Tick{At: at, FPS: 15, Live: true}, videocapture.Sample{Frame: frame, ScheduledAt: at})
	}
	for i := range 2 {
		seq := uint64(2*i + 1)
		publish(seq, true)
		frame := call(qwen4.Request{Op: "observe"}).Frame
		if frame.Evidence.Sequence != seq {
			t.Fatal("wrong observation")
		}
		for j, side := range []string{"top", "bottom"} {
			a := call(qwen4.Request{Op: "ask", Frame: frame.Handle, Prompt: "What color is the " + side + " half of the image? Reply with exactly RED or BLUE.", Limit: 12})
			if strings.TrimSpace(a.Answer.Text) != []string{"RED", "BLUE"}[j] || a.Answer.Reused != j*ready.Runtime.PrefixTokens || (j == 0) != (a.VisionMS > 0) {
				t.Fatal("vision orientation, language or prefix reuse failed")
			}
		}
		afterBarrier <- func() { publish(seq+1, i == 0) }
		proof := call(qwen4.Request{Op: "verify", Frame: frame.Handle, Condition: "The top half is red and the bottom half is blue."})
		if proof.Verdict != []string{"YES", "NO"}[i] || proof.Answer.Reused != 0 || proof.Frame.Evidence.After == 0 || proof.Frame.Evidence.Sequence != seq+1 || proof.VisionMS <= 0 {
			t.Fatal("proof isolation or independent judgment failed")
		}
	}
	call(qwen4.Request{Op: "detach"})
	call(qwen4.Request{Op: "close"})
	if c.hub.Stats().LiveReaders != 0 {
		t.Fatal("leaked demand")
	}
}

func acceptancePlan(t *testing.T) *qwen4.Plan {
	t.Helper()
	return acceptanceGrid(t, 960, 544)
}

func acceptanceGrid(t *testing.T, width, height int) *qwen4.Plan {
	t.Helper()
	plan, err := qwen4.Inspect(qwen4.Config{
		ModelDir: os.Getenv("QWEN4_TEST_MODEL"), VisionExecutable: os.Getenv("QWEN4_TEST_VISION"),
		StrataProfile: os.Getenv("QWEN4_TEST_PROFILE"), Width: width, Height: height,
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func acceptanceNative(t *testing.T, ctx context.Context, plan *qwen4.Plan) (*qwen4.Native, qwen4.Identity) {
	t.Helper()
	start := time.Now()
	native, err := plan.Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("model ready in %v", time.Since(start))
	return native, plan.Identity()
}

func acceptancePeer(t *testing.T, s *Server) *evidencereader.Peer {
	t.Helper()
	tmp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := tmp.Addr().String()
	tmp.Close()
	remote, client, _ := pullCredentials(t, "connect", addr)
	s.EnablePullConnect(remote)
	peer, err := evidencereader.NewPeer(addr, true, client.ServerName, client.RootCAs, client.Certificates[0])
	if err != nil {
		t.Fatal(err)
	}
	return peer
}
