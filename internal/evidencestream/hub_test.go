package evidencestream

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func produce(h *Hub, tick videocapture.Tick, sequence uint64) {
	f := videocapture.Frame{Sequence: sequence, Width: 1, Height: 1, Source: &videocapture.Source{CaptureSlot: tick.At, Width: 2, Height: 1}, ScheduledAt: tick.At, ObservedAt: tick.At, Pixels: make([]byte, 4), NativePixels: make([]byte, 8)}
	h.Publish(tick, videocapture.Sample{ScheduledAt: tick.At, Frame: &f})
}

func TestIndependentDemandLatestOnlyAndHistory(t *testing.T) {
	h := New("run", 3)
	fast, err := h.Subscribe(15)
	if err != nil {
		t.Fatal(err)
	}
	slow, err := h.Subscribe(7)
	if err != nil {
		t.Fatal(err)
	}
	plan := videocapture.Schedule{RecordingFPS: 1, HistoryFPS: 5, LiveRates: h.LiveRates}
	at := time.Now().UTC().Truncate(time.Second)
	ticks, err := plan.Second(at)
	if err != nil || len(ticks) != 15 {
		t.Fatal(ticks, err)
	}
	for i, tick := range ticks {
		produce(h, tick, uint64(i+1))
		if p := <-fast.Packets(); p.Sequence != uint64(i+1) || p.Replaced != 0 || len(p.Pixels) != 8 {
			t.Fatal(p)
		}
	}
	select {
	case p := <-slow.Packets():
		if p.Sequence != 14 || p.Replaced != 6 {
			t.Fatal(p)
		}
	default:
		t.Fatal("slow reader did not receive latest")
	}
	hist, err := h.History()
	if err != nil || len(hist) != 3 || hist[0].Sequence != 7 || hist[2].Sequence != 13 || len(hist[2].Pixels) != 4 {
		t.Fatal(hist, err)
	}
	fast.Close()
	fast.Close()
	if h.Stats().LiveFPS != 7 {
		t.Fatal(h.Stats())
	}
	slow.Close()
	if h.Stats().LiveFPS != 0 || h.Stats().LiveReplacements != 6 {
		t.Fatal(h.Stats())
	}
	h.Close()
	if _, err = h.Subscribe(5); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err = h.History(); err != nil {
		t.Fatal(err)
	}
	h.Expire()
	if _, err = h.History(); !errors.Is(err, ErrNoHistory) {
		t.Fatal(err)
	}
}

func TestNativeFailureNeverSubstitutesScaledRecording(t *testing.T) {
	h := New("test", 2)
	sub, _ := h.Subscribe(1)
	defer sub.Close()
	tick := videocapture.Tick{FPS: 1, At: time.Now().UTC(), Live: true, History: true}
	h.Publish(tick, videocapture.Sample{Frame: &videocapture.Frame{Sequence: 1, NativeError: "target too large", Pixels: []byte{1}}})
	if p := <-sub.Packets(); p.Kind != "gap" || p.Stage != "native_readback" || p.Pixels != nil {
		t.Fatal(p)
	}
	h.Publish(tick, videocapture.Sample{Stage: "wgc_frame", Err: errors.New("no new image")})
	if p := <-sub.Packets(); p.Kind != "gap" || p.Stage != "wgc_frame" || p.Sequence != 0 {
		t.Fatal(p)
	}
	items, err := h.History()
	if err != nil || items[0].Kind != "frame" || items[1].Kind != "gap" || h.Stats().CaptureGaps != 1 || h.Stats().LiveGaps != 2 {
		t.Fatal(items, err, h.Stats())
	}
}

func TestCloseDuringPublish(t *testing.T) {
	h := New("test", 2)
	var subs []*Subscription
	for i := 0; i < MaxSubscribers; i++ {
		sub, err := h.Subscribe(1)
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, sub)
	}
	if _, err := h.Subscribe(1); err != ErrFull {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			produce(h, videocapture.Tick{At: time.Now().UTC(), FPS: 1, Live: true, History: true}, uint64(i+1))
		}
	}()
	for _, sub := range subs {
		wg.Add(1)
		go func() { defer wg.Done(); sub.Close() }()
	}
	h.Close()
	wg.Wait()
	if h.Stats().LiveFPS != 0 || h.Stats().LiveReaders != 0 {
		t.Fatal(h.Stats())
	}
}
