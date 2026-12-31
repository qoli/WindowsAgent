//go:build windows && amd64

package wgc

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// The WGC capture item and the immediate context never cross threads.
// Only the GPU overlaps work. Keep results ordered even when a later tick
// is a gap, and reserve the last surface for an event slot.
type videoPipeline struct {
	ctx               context.Context
	immediate, shader unsafe.Pointer
	copies            *videoCopyQueue
	consume           videocapture.Consumer
	sequence          uint64
	surfaces          [4]videoSurfaces
	pending           []videoRead
}

type videoRead struct {
	tick    videocapture.Tick
	sample  videocapture.Sample
	surface *videoSurfaces
	started time.Time
}

const readbackTimeout = 2 * time.Second

func (p *videoPipeline) close() error {
	// A consumer can fail while later copies are still in flight. Finish
	// their GPU work without calling the failed consumer again.
	q := p.copies
	var err error
	if q != nil {
		err = q.waitIdle(readbackTimeout)
	}
	retain := errors.Is(err, errCopyDrainTimeout)
	for i := range p.surfaces {
		s := &p.surfaces[i]
		if retain {
			// Retain only D3D12 resources on a hung queue. Never keep the
			// consumer, frame slices, WGC session or D3D11 context alive.
			for _, out := range []*shaderOutput{&s.native, &s.scaled} {
				if out.target != nil && out.target.serial > q.completed {
					q.retained = append(q.retained, out.target)
					out.target = nil
				}
			}
		}
		s.close()
	}
	if q != nil {
		if retain {
			q.closeD3D11()
		} else {
			q.close()
		}
	}
	return err
}

func (p *videoPipeline) available(tick videocapture.Tick) *videoSurfaces {
	limit := len(p.surfaces)
	if tick.Index != 0 && !tick.ExtraVideo {
		limit--
	}
	var available *videoSurfaces
	for i := range p.surfaces {
		s := &p.surfaces[i]
		if !s.busy {
			if tick.Index == 0 && !tick.Live {
				if i > 0 {
					s.close()
				} else {
					s.native.close()
				}
			}
			if i < limit && available == nil {
				available = s
			}
		}
	}
	return available
}

func (p *videoPipeline) gap(tick videocapture.Tick, stage string, err error) error {
	if p.ctx.Err() != nil {
		return nil
	}
	miss := videocapture.Sample{ScheduledAt: tick.At, Stage: stage, Err: err}
	if stage == "wgc_frame" {
		if info, e := foreground.Snapshot(); e == nil {
			miss.GapForeground = &foreground.Identity{ProcessID: info.ProcessID, ExecutableName: info.ExecutableName, ExecutablePath: info.ExecutablePath}
		}
	}
	p.pending = append(p.pending, videoRead{tick: tick, sample: miss})
	return nil
}

func (p *videoPipeline) submit(s *videoSurfaces, frame capturedFrame, tick videocapture.Tick, out *videocapture.Frame) error {
	started := time.Now()
	// Sample foreground near acquisition, never after a later GPU completion.
	out.ObservedAt = time.Now().UTC()
	if info, err := foreground.Snapshot(); err != nil {
		msg := err.Error()
		out.ForegroundError = msg[:min(len(msg), videocapture.MaxForegroundError)]
	} else {
		out.ObservedAt, out.ForegroundExecutable, out.ForegroundPath, out.Source.PID = info.ObservedAt, info.ExecutableName, info.ExecutablePath, info.ProcessID
	}
	dispatch := time.Now()
	if err := s.dispatch(frame, p.shader, tick, out, p.copies); err != nil {
		return p.gap(tick, "wgc_submit", err)
	}
	if err := s.submit(p.immediate, p.copies); err != nil {
		// A failed queue submission may already have enqueued work. It
		// cannot be turned into a recoverable gap with a reusable surface.
		return capture.Failure("capture_readback_failed", "failed to submit Evidence GPU readback", err)
	}
	out.Source.DispatchUs = time.Since(dispatch).Microseconds()
	p.sequence++
	out.Sequence = p.sequence
	s.busy = true
	p.pending = append(p.pending, videoRead{tick: tick, sample: videocapture.Sample{ScheduledAt: tick.At, Frame: out}, surface: s, started: started})
	return nil
}

func (p *videoPipeline) pump() (bool, error) {
	for len(p.pending) > 0 {
		job := p.pending[0]
		if s := job.surface; s != nil {
			ready, err := s.ready(p.immediate, p.copies)
			if err != nil {
				return false, capture.Failure("capture_readback_failed", "failed to check Evidence GPU readback", err)
			}
			if !ready {
				if time.Since(job.started) > readbackTimeout {
					return false, errors.New("WGC Evidence GPU readback exceeded two seconds")
				}
				return true, nil
			}
			if err = s.collect(p.immediate, job.sample.Frame); err != nil {
				job.sample = videocapture.Sample{ScheduledAt: job.tick.At, Stage: "wgc_readback", Err: err}
			} else {
				src := job.sample.Frame.Source
				src.ReadbackUs = time.Since(job.started).Microseconds() - src.ConvertUs
			}
			s.busy = false
		}
		p.pending[0] = videoRead{}
		p.pending = p.pending[1:]
		if err := p.consume(p.ctx, job.tick, job.sample); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (p *videoPipeline) drain() error {
	for {
		pending, err := p.pump()
		if err != nil || !pending {
			return err
		}
		time.Sleep(2 * time.Millisecond)
	}
}
