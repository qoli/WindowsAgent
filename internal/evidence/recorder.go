package evidence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type SampleSink interface {
	Append(context.Context, videocapture.Sample) (Record, error)
	Close(context.Context) error
}

type FramePublisher interface {
	Publish(context.Context, videocapture.Frame) error
}

type Recorder struct {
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
	streamErr := r.Stream.Run(ctx, time.Second, r.Lifecycle, func(sampleContext context.Context, sample videocapture.Sample) error {
		if commitContext != nil {
			if end, ok := ctx.Deadline(); ok && !sample.ScheduledAt.Before(end) {
				return nil
			}
			if stop, ok := context.Cause(ctx).(*earlyStop); ok && !sample.ScheduledAt.Before(stop.at) {
				return nil
			}
			sampleContext = commitContext
		}
		record, err := r.Sink.Append(sampleContext, sample)
		if err != nil {
			return fmt.Errorf("commit evidence video sample: %w", err)
		}
		if r.OnCommitted != nil {
			r.OnCommitted(record)
		}
		if sample.Frame != nil && record.Kind == "frame" {
			if err := r.FrameTap.Publish(sampleContext, *sample.Frame); err != nil && r.OnTapFailed != nil {
				r.OnTapFailed(err)
			}
		}
		return nil
	})
	// WGC can return bare cancellation before it enters its startup thread.
	// Never mask a wrapped source failure, append failure or finalization error.
	if _, ok := context.Cause(ctx).(*earlyStop); ok && streamErr == context.Canceled {
		streamErr = nil
	}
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
