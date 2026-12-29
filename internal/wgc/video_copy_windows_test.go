//go:build windows && amd64

package wgc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// Compare the same SDR and HDR shader using D3D11 staging and simultaneous
// native + non-aligned scaled COPY readbacks, without touching the desktop.
func TestD3DVideoCopy(t *testing.T) {
	withSyntheticTexture(t, func(ctx context.Context, src syntheticTexture) (err error) {
		frame := src.frame
		q, err := newVideoCopyQueue(src.adapter, frame.device, frame.context3D)
		if errors.Is(err, errCopyUnsupported) {
			t.Skip(err)
		}
		if err != nil {
			return err
		}
		p := videoPipeline{copies: q, immediate: frame.context3D, ctx: ctx}
		defer func() { err = errors.Join(err, p.close()) }()
		w, h := frame.width, frame.height
		// Alternate top and bottom halves so stale pixels cannot pass.
		patterns := [][]capture.PixelRegion{
			{{Width: w, Height: h}},
			{{Top: h / 2, Width: w, Height: h / 2}, {Width: w, Height: h / 2}},
		}
		for i := range p.surfaces {
			s := &p.surfaces[i]
			if err := s.in.open(frame, w, h); err != nil {
				return err
			}
			if err := s.scaled.openVideo(frame, 733, 71, q); err != nil {
				return err
			}
			if err := s.native.openVideo(frame, w, h, q); err != nil {
				return err
			}
		}
		var want [2][2][]byte
		in := &p.surfaces[0].in
		for j, target := range []*shaderOutput{&p.surfaces[0].scaled, &p.surfaces[0].native} {
			var staging shaderOutput
			defer staging.close()
			if err := staging.openVideo(frame, target.width, target.height, nil); err != nil {
				return err
			}
			for i, pattern := range patterns {
				in.copy(frame, src.texture, pattern)
				staging.dispatch(frame, in, src.shader)
				want[i][j], err = staging.video(frame, &videocapture.Source{})
				if err != nil {
					return err
				}
			}
			if bytes.Equal(want[0][j], want[1][j]) {
				return errors.New("video test patterns are indistinguishable")
			}
		}
		for pass := range 4 {
			if err := ctx.Err(); err != nil {
				return err
			}
			received := 0
			p.consume = func(_ context.Context, tick videocapture.Tick, sample videocapture.Sample) error {
				out := sample.Frame
				ref := want[(tick.Index+pass)%2]
				if out == nil || tick.Index != received || out.NativeError != "" ||
					(tick.Live && !bytes.Equal(ref[1], out.NativePixels)) ||
					(tick.NeedsVideo() && !bytes.Equal(ref[0], out.Pixels)) ||
					(!tick.Live && out.NativePixels != nil) || (!tick.NeedsVideo() && out.Pixels != nil) {
					return fmt.Errorf("COPY and staging disagree on pass %d slot %d: %v", pass, tick.Index, sample.Err)
				}
				received++
				return nil
			}
			for i := range p.surfaces {
				s := &p.surfaces[i]
				tick := videocapture.Tick{Index: i, Live: i != 1, History: i != 2}
				out := &videocapture.Frame{Source: &videocapture.Source{Width: w, Height: h}}
				s.outputs = selectVideoOutputs(tick, w, h, out)
				s.in.copy(frame, src.texture, patterns[(i+pass)%2])
				if s.outputs.scaled {
					s.scaled.dispatch(frame, &s.in, src.shader)
				}
				if s.outputs.native {
					s.native.dispatch(frame, &s.in, src.shader)
				}
				if err := s.submit(frame.context3D, q); err != nil {
					return err
				}
				s.busy = true
				p.pending = append(p.pending, videoRead{tick: tick, sample: videocapture.Sample{Frame: out}, surface: s, started: time.Now()})
			}
			runtime.GC()
			if err := p.drain(); err != nil {
				return err
			}
			if received != len(p.surfaces) {
				return fmt.Errorf("only %d surfaces returned", received)
			}
		}
		return nil
	})
}

func TestD3D12VideoLayouts(t *testing.T) {
	if unsafe.Sizeof(resourceDesc12{}) != 56 || unsafe.Offsetof(resourceDesc12{}.Width) != 16 ||
		unsafe.Sizeof(placedFootprint12{}) != 32 || unsafe.Offsetof(placedFootprint12{}.RowPitch) != 24 ||
		unsafe.Sizeof(textureLocation12{}) != 48 || unsafe.Offsetof(textureLocation12{}.Footprint) != 16 {
		t.Fatal("D3D12 texture ABI does not match d3d12.h on Windows amd64")
	}
}

func TestVideoCopyFences(t *testing.T) {
	// The context's Signal slot is above 127. Exercise the real COM call
	// path, including owner-thread polling and one batch for two outputs.
	var ctxTable [148]uintptr
	var queueTable [16]uintptr
	var fenceTable [9]uintptr
	var deviceTable [38]uintptr
	var calls []string
	var observed, driverValue, executed uintptr
	var failSignal bool
	ctxTable[context11Signal] = syscall.NewCallback(func(_, _, value uintptr) uintptr {
		observed = value
		calls = append(calls, "shader")
		return 0
	})
	ctxTable[111] = syscall.NewCallback(func(_ uintptr) uintptr { calls = append(calls, "flush"); return 0 })
	queueTable[queue12Wait] = syscall.NewCallback(func(_, _, value uintptr) uintptr {
		if value != observed {
			return 0x80004005
		}
		calls = append(calls, "wait")
		return 0
	})
	queueTable[queue12ExecuteCommandLists] = syscall.NewCallback(func(_, count, _ uintptr) uintptr {
		executed = count
		calls = append(calls, "copy")
		return 0
	})
	queueTable[queue12Signal] = syscall.NewCallback(func(_, _, value uintptr) uintptr {
		if value != observed || failSignal {
			return 0x80004005
		}
		calls = append(calls, "done")
		return 0
	})
	fenceTable[fence12GetCompletedValue] = syscall.NewCallback(func(_ uintptr) uintptr { return driverValue })
	deviceTable[device12GetDeviceRemovedReason] = syscall.NewCallback(func(_ uintptr) uintptr { return 0x887a0005 })
	ctx, queue, fence, device := &ctxTable, &queueTable, &fenceTable, &deviceTable
	q := &videoCopyQueue{context11: unsafe.Pointer(&ctx), queue: unsafe.Pointer(&queue), done: unsafe.Pointer(&fence), device: unsafe.Pointer(&device)}
	raw := []byte{1, 2, 3, 4}
	scaled := &videoCopyTarget{queue: q, mapped: unsafe.Pointer(&raw[0]), pitch: 256, span: 4}
	native := &videoCopyTarget{queue: q}
	unreadable := func() {
		t.Helper()
		if err := scaled.read(func([]byte, int) { t.Fatal("read before fence") }); err == nil {
			t.Fatal("required read error")
		}
	}
	unreadable()
	if n, err := q.submit(nil, nil); n != 0 || err != nil || len(calls) != 0 {
		t.Fatal("empty batch issued GPU commands")
	}
	value, err := q.submit(scaled, native)
	if err != nil || value != 1 || observed != 1 || executed != 2 || scaled.serial != 1 || native.serial != 1 {
		t.Fatalf("batch=%d serials=%d/%d count=%d err=%v", value, scaled.serial, native.serial, executed, err)
	}
	if len(calls) != 5 || calls[0] != "shader" || calls[1] != "flush" || calls[2] != "wait" || calls[3] != "copy" || calls[4] != "done" {
		t.Fatal(calls)
	}
	if ok, err := q.complete(value); ok || err != nil {
		t.Fatalf("premature completion: %t %v", ok, err)
	}
	unreadable()
	if _, err := q.submit(nil, native); err == nil || len(calls) != 5 {
		t.Fatal("in-flight command list reused")
	}
	if err := q.waitIdle(0); !errors.Is(err, errCopyDrainTimeout) {
		t.Fatal("incomplete fence did not time out")
	}
	driverValue = 1
	if err := q.waitIdle(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := scaled.read(func(data []byte, pitch int) {
		if len(data) != 4 || data[2] != 3 || pitch != 256 {
			t.Fatal("bad mapping")
		}
	}); err != nil {
		t.Fatal(err)
	}
	value, err = q.submit(nil, native)
	if err != nil || value != 2 || observed != 2 || executed != 1 || scaled.serial != 1 || native.serial != 2 {
		t.Fatalf("native batch=%d count=%d err=%v", value, executed, err)
	}
	driverValue = 2
	if err := q.waitIdle(0); err != nil {
		t.Fatal(err)
	}
	failSignal = true
	if _, err := q.submit(scaled, nil); err == nil || !q.unmarked || scaled.serial != 3 || q.submitted != 3 {
		t.Fatal("lost an executed batch when Signal failed")
	}
	unreadable()
	if _, err := q.submit(nil, native); err == nil {
		t.Fatal("resumed submission after a failed Signal")
	}
	if !errors.Is(q.waitIdle(0), errCopyDrainTimeout) {
		t.Fatal("released a batch without a retirement marker")
	}
	failSignal = false
	n := len(calls)
	if !errors.Is(q.waitIdle(0), errCopyDrainTimeout) || len(calls) != n+1 || calls[n] != "done" {
		t.Fatal("shutdown must issue only the missing retirement marker")
	}
	driverValue = math.MaxUint64
	if err := q.waitIdle(0); err == nil || errors.Is(err, errCopyDrainTimeout) {
		t.Fatal("device loss at shutdown was not reported")
	}
	if ok, err := q.complete(3); ok || err == nil || q.completed != 2 {
		t.Fatalf("device loss reported success: %t %v", ok, err)
	}
	runtime.KeepAlive(raw)
}

func TestVideoCopyPipelinePreservesGapsAndReservesEventSlot(t *testing.T) {
	q := &videoCopyQueue{completed: 1, submitted: 1}
	var seen []string
	p := videoPipeline{copies: q, consume: func(_ context.Context, _ videocapture.Tick, s videocapture.Sample) error {
		seen = append(seen, s.Stage)
		return nil
	}}
	for i := 0; i < 3; i++ {
		p.surfaces[i].busy = true
	}
	if p.available(videocapture.Tick{Index: 1, Live: true}) != nil || p.available(videocapture.Tick{Live: true}) != &p.surfaces[3] {
		t.Fatal("event reservation lost")
	}
	tick := videocapture.Tick{Index: 1, Live: true}
	s := &p.surfaces[0]
	s.serial = 1
	f := &videocapture.Frame{NativeError: "native allocation failed", Source: &videocapture.Source{Width: 2560, Height: 1440}}
	p.ctx = context.Background()
	p.pending = append(p.pending, videoRead{surface: s, tick: tick, sample: videocapture.Sample{Frame: f}})
	if err := p.gap(tick, "wgc_frame", errors.New("source stalled")); err != nil {
		t.Fatal(err)
	}
	if more, err := p.pump(); more || err != nil || s.busy || len(seen) != 2 || seen[0] != "" || seen[1] != "wgc_frame" {
		t.Fatalf("order=%v err=%v", seen, err)
	}
}

func TestVideoCopyPipelineAbortRetainsOnlyOutstandingTargets(t *testing.T) {
	// Simulate a consumer that stops while a later copy is still running.
	// The two-second GPU drain must be bounded even with a stuck fence.
	var fenceTable [9]uintptr
	var releases int
	done := uintptr(1)
	fenceTable[fence12GetCompletedValue] = syscall.NewCallback(func(_ uintptr) uintptr { return done })
	fenceTable[2] = syscall.NewCallback(func(_ uintptr) uintptr { releases++; return 0 })
	obj := &fenceTable
	mock := unsafe.Pointer(&obj)
	q := &videoCopyQueue{done: mock, signal11: mock, submitted: 2}
	stop := errors.New("consumer stopped")
	var calls int
	p := &videoPipeline{copies: q, consume: func(context.Context, videocapture.Tick, videocapture.Sample) error {
		calls++
		return stop
	}}
	for i := range 2 {
		s := &p.surfaces[i]
		s.serial, s.busy = uint64(i+1), true
		s.scaled.target = &videoCopyTarget{queue: q, texture: mock, serial: s.serial}
		f := &videocapture.Frame{Source: &videocapture.Source{}}
		p.pending = append(p.pending, videoRead{surface: s, sample: videocapture.Sample{Frame: f}, started: time.Now()})
	}
	outstanding := p.surfaces[1].scaled.target
	if _, err := p.pump(); !errors.Is(err, stop) {
		t.Fatalf("lost consumer error: %v", err)
	}
	var video videoRuntime
	if err := video.finish(p, stop); !errors.Is(err, stop) || !errors.Is(err, errCopyDrainTimeout) || calls != 1 {
		t.Fatalf("shutdown error=%v deliveries=%d", err, calls)
	}
	if len(q.retained) != 1 || q.retained[0] != outstanding || q.signal11 != nil || releases != 2 {
		t.Fatalf("retained=%d releases=%d", len(q.retained), releases)
	}
	if video.retiring != q || !errors.Is(video.start(), errCopyDrainTimeout) || video.mtaCookie != 0 {
		t.Fatal("new run admitted while the previous queue was still busy")
	}
	done = 2
	if err := video.retirePrevious(); err != nil {
		t.Fatal(err)
	}
	if releases != 4 || outstanding.texture != nil || q.retained != nil || video.retiring != nil {
		t.Fatal("retirement did not release each reference exactly once")
	}
}

func TestVideoCopyDeviceLossEndsTheRun(t *testing.T) {
	lost := errors.New("removed device")
	var video videoRuntime
	p := &videoPipeline{copies: &videoCopyQueue{lost: lost, submitted: 1}}
	if err := video.finish(p, nil); !errors.Is(err, lost) || video.retiring != nil || p.copies.submitted != 0 {
		t.Fatalf("device removal at shutdown: %v", err)
	}
	p.copies = &videoCopyQueue{lost: lost, submitted: 2}
	reported := capture.Failure("capture_readback_failed", "failed to check readback", lost)
	if err := video.finish(p, reported); err != reported {
		t.Fatalf("device loss reported twice: %v", err)
	}
}
