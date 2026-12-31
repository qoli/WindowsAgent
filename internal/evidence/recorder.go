package evidence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type SampleSink interface {
	Append(context.Context, videocapture.Sample) (Record, error)
	Close(context.Context) error
}

type FramePublisher interface {
	Publish(context.Context, videocapture.Frame) error
}

type RuleBinding struct {
	Status, ID, Generation string
}

type Recorder struct {
	ResolveRule func(string) (RuleBinding, error)
	hub         *evidencestream.Hub
	runID       string
	historyFPS  int
	Config      Config
	Stream      videocapture.Stream
	Lifecycle   videocapture.Lifecycle
	Sink        SampleSink
	FrameTap    FramePublisher
	OnCommitted func(Record)
	OnTapFailed func(error)
}

func (r Recorder) Validate() error {
	if r.Stream == nil || r.Lifecycle == nil || r.Sink == nil || r.FrameTap == nil {
		return errors.New("evidence video recorder dependencies are required")
	}
	if err := r.Config.Validate(); err != nil {
		return err
	}
	return nil
}

func (r Recorder) Run(ctx context.Context) error {
	return r.run(ctx, nil)
}

func (r Recorder) run(ctx, commitContext context.Context) error {
	if ctx == nil {
		return errors.New("evidence video recorder context is required")
	}
	if err := r.Validate(); err != nil {
		return err
	}
	fps := int(r.Config.Recording.FramesPerSecond)
	plan := videocapture.Schedule{RecordingFPS: fps, HistoryFPS: r.historyFPS}
	if r.hub != nil {
		plan.LiveRates = r.hub.LiveRates
	}
	acquire, stop := context.WithCancel(ctx)
	defer stop()
	if commitContext == nil {
		commitContext = ctx
	}
	// Reserve the last two of eight jobs for whole-second events. Preserve
	// overload as a contiguous range of gaps without retaining any more pixels.
	queue := make(chan writeJob, 8)
	done := make(chan struct{})
	var writeErr error
	go func() {
		defer close(done)
		writeErr = r.writeLoop(commitContext, queue, fps)
		if writeErr != nil {
			stop()
		}
	}()
	var pending writeJob
	enqueue := func(slot time.Time, sample videocapture.Sample) {
		sample.RunID, sample.RecordingFPS, sample.ScheduledAt = r.runID, fps, slot
		if sample.Frame != nil {
			frame := *sample.Frame
			frame.ScheduledAt = slot
			frame.NativePixels = nil
			sample.Frame = &frame
		}
		limit := cap(queue)
		if slot.Nanosecond() != 0 {
			limit -= 2
		}
		// Only this goroutine enqueues. The writer can only free more slots.
		if len(queue) < limit {
			pending.sample = sample
			queue <- pending
			pending = writeJob{}
		} else {
			if pending.missed == 0 {
				pending.first = slot
			}
			pending.missed++
		}
	}
	window := recordingWindow{enqueue: enqueue}
	plan.RecordingPending = window.pending
	var identity observationIdentity
	streamErr := r.Stream.Run(acquire, plan, r.Lifecycle, func(_ context.Context, tick videocapture.Tick, sample videocapture.Sample) error {
		if end, ok := ctx.Deadline(); ok && !sample.ScheduledAt.Before(end) {
			return nil
		}
		if cause, ok := context.Cause(ctx).(*earlyStop); ok && !sample.ScheduledAt.Before(cause.at) {
			return nil
		}
		if err := sample.ValidateCapture(tick); err != nil {
			return err
		}
		if sample.Frame != nil && sample.Frame.Source != nil {
			// Only the pixel allocations are shared with the producer. Keep
			// provenance immutable after it enters the fan-out below.
			frame, source := *sample.Frame, *sample.Frame.Source
			frame.Source, sample.Frame = &source, &frame
			before := time.Now()
			identity.bind(sample.Frame, r.ResolveRule)
			sample.Frame.Source.RuleUs = time.Since(before).Microseconds()
			sample.Frame.Source.ReadyAt = time.Now().UTC()
		} else {
			identity.gap(sample, r.ResolveRule)
		}
		if r.hub != nil {
			r.hub.Publish(tick, sample)
		}
		return window.accept(tick, sample)
	})
	window.flush()
	if r.hub != nil {
		r.hub.Close()
	}
	if pending.missed > 0 {
		select {
		case queue <- pending:
		case <-done:
		}
	}
	close(queue)
	<-done
	// WGC can return bare cancellation before it enters its startup thread.
	// Never mask a wrapped source failure, append failure or finalization error.
	if _, ok := context.Cause(ctx).(*earlyStop); ok && streamErr == context.Canceled {
		streamErr = nil
	}
	if writeErr != nil {
		if streamErr == context.Canceled {
			streamErr = nil
		}
		streamErr = errors.Join(streamErr, writeErr)
	}
	return r.finalize(streamErr)
}

func (r Recorder) finalize(streamErr error) error {
	closeContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	closeErr := r.Sink.Close(closeContext)
	if streamErr != nil {
		if closeErr != nil {
			return fmt.Errorf("record evidence video: %v; finalize segment: %w", streamErr, closeErr)
		}
		return streamErr
	}
	return closeErr
}

// A fast subscriber must not shorten the recording deadline to a single
// fast tick. Hold only the first failure, never pixels from another slot.
type recordingWindow struct {
	enqueue    func(time.Time, videocapture.Sample)
	start, end time.Time
	gap        videocapture.Sample
}

func (w *recordingWindow) pending(at time.Time) bool {
	return !w.start.IsZero() && !at.Before(w.start) && at.Before(w.end)
}

func (w *recordingWindow) flush() {
	if !w.start.IsZero() {
		w.enqueue(w.start, w.gap)
		w.start, w.gap = time.Time{}, videocapture.Sample{}
	}
}

func (w *recordingWindow) accept(t videocapture.Tick, s videocapture.Sample) error {
	if !t.RecordAt.IsZero() {
		w.flush()
		if s.Frame == nil && t.End.Before(t.RecordEnd) {
			w.start, w.end, w.gap = t.RecordAt, t.RecordEnd, s
		} else {
			w.enqueue(t.RecordAt, s)
		}
		return nil
	}
	if !w.pending(t.At) {
		return nil
	}
	// Already submitted native-only GPU jobs may still be in flight.
	if f := s.Frame; f != nil && len(f.Pixels) != 0 && f.Source != nil {
		if err := f.Validate(); err != nil {
			return err
		}
		frame, source := *f, *f.Source
		source.FirstMiss = &videocapture.CaptureMiss{At: w.gap.ScheduledAt, Stage: w.gap.Stage, Error: boundedError(w.gap.Err)}
		frame.Source, s.Frame = &source, &frame
		w.enqueue(w.start, s)
		w.start, w.gap = time.Time{}, videocapture.Sample{}
	} else if !t.End.Before(w.end) {
		w.flush()
	}
	return nil
}

type writeJob struct {
	first  time.Time
	missed int
	sample videocapture.Sample
}

func (r Recorder) writeLoop(ctx context.Context, queue <-chan writeJob, fps int) error {
	for job := range queue {
		if job.missed != 0 {
			base := job.first.Truncate(time.Second)
			index := (job.first.Nanosecond()*fps + int(time.Second) - 1) / int(time.Second)
			for i := 0; i < job.missed; i++ {
				at := base.Add(videocapture.Offset(index+i, fps))
				err := r.commit(ctx, videocapture.Sample{RunID: r.runID, RecordingFPS: fps, ScheduledAt: at, Stage: "recording_overrun", Err: errors.New("bounded recording queue full")})
				if err != nil {
					return err
				}
			}
		}
		if !job.sample.ScheduledAt.IsZero() {
			if err := r.commit(ctx, job.sample); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r Recorder) commit(ctx context.Context, sample videocapture.Sample) error {
	record, err := r.Sink.Append(ctx, sample)
	if err != nil {
		return fmt.Errorf("commit evidence video sample: %w", err)
	}
	if r.OnCommitted != nil {
		r.OnCommitted(record)
	}
	if record.EventAt != nil && sample.Frame != nil && record.Kind == "frame" {
		event := *sample.Frame
		event.ScheduledAt = *record.EventAt
		if err := r.FrameTap.Publish(ctx, event); err != nil && r.OnTapFailed != nil {
			r.OnTapFailed(err)
		}
	}
	return nil
}

type observationKey struct {
	pid       uint32
	exe, path string
	rule      RuleBinding
}
type observationIdentity struct {
	last  observationKey
	epoch uint64
}

// Bind every source observation, including those a slow reader will miss.
// Rule selection here is metadata only. Input still needs a fresh validated
// foreground and installed Rule check at dispatch.
func (i *observationIdentity) bind(f *videocapture.Frame, resolve func(string) (RuleBinding, error)) {
	src := f.Source
	key := observationKey{pid: src.PID, exe: f.ForegroundExecutable, path: f.ForegroundPath}
	if resolve != nil && f.ForegroundError == "" {
		binding, err := resolve(key.exe)
		if err != nil {
			msg := err.Error()
			src.RuleError = msg[:min(len(msg), 2048)]
		} else {
			key.rule = binding
			src.RuleStatus, src.RuleID, src.Generation = binding.Status, binding.ID, binding.Generation
		}
	}
	if key != i.last || i.epoch == 0 || src.RuleError != "" || f.ForegroundError != "" {
		i.epoch++
	}
	src.Epoch = i.epoch
	i.last = key
}

// A missed compositor frame and a lost foreground binding are independent.
// A different process or Rule, even for one missed slot, breaks continuity.
func (i *observationIdentity) gap(s videocapture.Sample, resolve func(string) (RuleBinding, error)) {
	fg := s.GapForeground
	if s.Stage != "wgc_frame" || fg == nil || fg.Validate() != nil {
		i.last = observationKey{}
		return
	}
	f := videocapture.Frame{ForegroundExecutable: fg.ExecutableName, ForegroundPath: fg.ExecutablePath, Source: &videocapture.Source{PID: fg.ProcessID}}
	i.bind(&f, resolve)
}
