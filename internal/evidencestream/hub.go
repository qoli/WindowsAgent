// Package evidencestream distributes immutable samples from one finite
// Evidence run. Readers never own capture, the 1 Hz event tap, or the MP4.
package evidencestream

import (
	"errors"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const (
	MaxSubscribers    = 4
	MaxHistorySeconds = 10
	MaxHistoryFrames  = 150
)

var (
	ErrFull      = errors.New("Evidence live reader limit reached")
	ErrClosed    = errors.New("Evidence acquisition has ended")
	ErrRate      = errors.New("live fps must be an integer between 1 and 30")
	ErrNoHistory = errors.New("no diagnostic history available for this run")
)

type Stats struct {
	CaptureFPS       int    `json:"captureFps"`
	LiveReaders      int    `json:"liveReaders"`
	LiveFPS          int    `json:"liveFps"`
	CaptureFrames    uint64 `json:"captureFrames"`
	CaptureGaps      uint64 `json:"captureGaps"`
	LiveReplacements uint64 `json:"liveReplacements"`
	LiveGaps         uint64 `json:"liveGaps"`
}

type Packet struct {
	Kind                 string               `json:"kind"`
	RunID                string               `json:"runId"`
	ScheduledAt          time.Time            `json:"scheduledAt"`
	ObservedAt           *time.Time           `json:"observedAt,omitempty"`
	CaptureStarted100ns  int64                `json:"captureStarted100ns,omitempty"`
	Sequence             uint64               `json:"sequence,omitempty"`
	Source               *videocapture.Source `json:"source,omitempty"`
	ForegroundExecutable string               `json:"foregroundExecutable,omitempty"`
	ForegroundPath       string               `json:"foregroundPath,omitempty"`
	ForegroundError      string               `json:"foregroundError,omitempty"`
	Width                int                  `json:"width,omitempty"`
	Height               int                  `json:"height,omitempty"`
	PixelFormat          string               `json:"pixelFormat,omitempty"`
	Stage                string               `json:"stage,omitempty"`
	Error                string               `json:"error,omitempty"`
	Replaced             uint64               `json:"replaced,omitempty"`
	Pixels               []byte               `json:"-"`
}

type Hub struct {
	mu          sync.Mutex
	runID       string
	closed      bool
	stats       Stats
	readers     map[*Subscription]bool
	history     []Packet
	next, count int
}

func New(runID string, historyFrames int) *Hub {
	return &Hub{runID: runID, readers: make(map[*Subscription]bool), history: make([]Packet, historyFrames)}
}

type Subscription struct {
	hub   *Hub
	fps   int
	queue chan Packet
	done  chan struct{}
}

func (s *Subscription) Packets() <-chan Packet { return s.queue }

// Done lets idle pull readers release their state when acquisition stops,
// without draining any pending pixels in the meantime.
func (s *Subscription) Done() <-chan struct{} { return s.done }

func (h *Hub) Subscribe(fps int) (*Subscription, error) {
	if !videocapture.ValidFPS(fps) {
		return nil, ErrRate
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	if len(h.readers) >= MaxSubscribers {
		return nil, ErrFull
	}
	s := &Subscription{hub: h, fps: fps, queue: make(chan Packet, 1), done: make(chan struct{})}
	h.readers[s] = true
	h.stats.LiveReaders++
	h.stats.LiveFPS = max(h.stats.LiveFPS, fps)
	return s, nil
}

func (s *Subscription) Close() {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readers[s] {
		delete(h.readers, s)
		close(s.done)
		close(s.queue)
		h.stats.LiveReaders--
		h.stats.LiveFPS = 0
		for other := range h.readers {
			h.stats.LiveFPS = max(h.stats.LiveFPS, other.fps)
		}
	}
}

func (h *Hub) Stats() Stats { h.mu.Lock(); defer h.mu.Unlock(); return h.stats }
func (h *Hub) LiveRates() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	rates := make([]int, 0, len(h.readers))
	for reader := range h.readers {
		rates = append(rates, reader.fps)
	}
	return rates
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for s := range h.readers {
		close(s.done)
		close(s.queue)
	}
	clear(h.readers)
	h.stats.LiveReaders = 0
	h.stats.LiveFPS = 0
	h.stats.CaptureFPS = 0
}

// Expire drops all references to diagnostic pixels. A snapshot already being
// returned to an authenticated reader remains valid until its write completes.
func (h *Hub) Expire() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.history = nil
	h.next, h.count = 0, 0
}

func (h *Hub) History() ([]Packet, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.count == 0 {
		return nil, ErrNoHistory
	}
	items := make([]Packet, h.count)
	for i := range items {
		items[i] = h.history[(h.next+len(h.history)-h.count+i)%len(h.history)]
	}
	return items, nil
}

// Publish never waits on a reader. Each subscription has exactly one pending
// packet. Replaced counts allow a client to distinguish latency from gaps.
func (h *Hub) Publish(t videocapture.Tick, s videocapture.Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.stats.CaptureFPS = t.FPS
	p := Packet{Kind: "gap", RunID: h.runID, ScheduledAt: t.At}
	f := s.Frame
	if f == nil {
		h.stats.CaptureGaps++
		p.Stage = s.Stage
		if s.Err != nil {
			msg := s.Err.Error()
			p.Error = msg[:min(len(msg), 2048)]
		}
	} else {
		h.stats.CaptureFrames++
		observed := f.ObservedAt
		p.Kind = "frame"
		p.Sequence, p.ObservedAt, p.Source = f.Sequence, &observed, f.Source
		p.ForegroundExecutable, p.ForegroundPath, p.ForegroundError = f.ForegroundExecutable, f.ForegroundPath, f.ForegroundError
		p.Width, p.Height, p.PixelFormat, p.Pixels = f.Width, f.Height, f.PixelFormat, f.Pixels
	}
	if t.History && len(h.history) > 0 {
		h.history[h.next] = p
		h.next = (h.next + 1) % len(h.history)
		h.count = min(h.count+1, len(h.history))
	}
	if !t.Live || len(h.readers) == 0 {
		return
	}
	if f != nil {
		if f.NativeError != "" || f.Source == nil || f.Source.Width <= 0 || f.Source.Height <= 0 || f.Source.Width > videocapture.MaxNativePixels/f.Source.Height || len(f.NativePixels) != f.Source.Width*f.Source.Height*4 {
			p = Packet{Kind: "gap", RunID: h.runID, ScheduledAt: t.At, Stage: "native_readback", Error: f.NativeError}
			if p.Error == "" {
				p.Error = "missing or invalid native pixels"
			}
		} else {
			p.CaptureStarted100ns = f.CaptureStarted100ns
			p.Width, p.Height, p.Pixels = f.Source.Width, f.Source.Height, f.NativePixels
		}
	}
	if p.Kind == "gap" {
		h.stats.LiveGaps++
	}
	for sub := range h.readers {
		if _, due := t.Project(sub.fps); !due {
			continue
		}
		packet := p
		select {
		case old := <-sub.queue:
			packet.Replaced = old.Replaced + 1
			h.stats.LiveReplacements++
		default:
		}
		sub.queue <- packet
	}
}
