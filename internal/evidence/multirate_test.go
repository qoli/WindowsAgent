package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func timedFrame(at time.Time, sequence uint64) videocapture.Sample {
	sample := testFrame(at, sequence)
	sample.Frame.Source = &videocapture.Source{
		CaptureSlot: at, SystemRelativeTime: int64(sequence), Epoch: 1,
		StartedAt: at, ReadyAt: at.Add(20 * time.Millisecond), Width: 1920, Height: 1080,
	}
	return sample
}

func TestMixedRatesKeepPartialSegmentAndGapTimestamps(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	var formats []int
	factory := EncoderFactoryFunc(func(path string, f VideoFormat) (SegmentEncoder, error) {
		formats = append(formats, f.FramesPerSecond)
		return &fakeEncoder{path: path}, nil
	})
	store, err := OpenStore(root, testConfig(), factory)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC)
	if _, err := store.Append(ctx, testFrame(start, 1)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	base := start.Add(2 * time.Second)
	const rate = 7
	for i := range 9 {
		at := base.Add(videocapture.Offset(i, rate))
		sample := videocapture.Sample{ScheduledAt: at, Stage: "wgc_frame", Err: errors.New("no frame")}
		if i == 1 || i == 2 || i == 8 {
			sample = timedFrame(at, uint64(i+1))
		}
		sample.RecordingFPS, sample.RunID = rate, "evr_high"
		if i == 1 {
			for _, bad := range []videocapture.Sample{
				{RecordingFPS: rate, RunID: "different", ScheduledAt: at, Stage: "test", Err: errors.New("gap")},
				{RecordingFPS: rate + 1, RunID: "evr_high", ScheduledAt: at, Stage: "test", Err: errors.New("gap")},
				{RecordingFPS: rate, RunID: "evr_high", ScheduledAt: at.Add(time.Nanosecond), Stage: "test", Err: errors.New("gap")},
			} {
				if _, err := store.Append(ctx, bad); err == nil {
					t.Fatal("accepted a discontinuous recording")
				}
			}
		}
		rec, err := store.Append(ctx, sample)
		if err != nil {
			t.Fatal(err)
		}
		if (rec.EventAt != nil) != (i == 1 || i == 8) || rec.EventAt != nil && !rec.EventAt.Equal(at.Truncate(time.Second)) {
			t.Fatalf("slot %d: event=%v", i, rec.EventAt)
		}
	}
	end := base.Add(videocapture.Offset(9, rate))
	if err := store.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(formats, []int{1, rate}) {
		t.Fatal("recording rates", formats)
	}
	reopened, err := OpenStore(root, testConfig(), factory)
	if err != nil || !reopened.AvailableThrough().Equal(end) {
		t.Fatal("failed to recover fractional end", err)
	}
	archive, err := reopened.CreateArchive(ctx, start, end)
	if err != nil {
		t.Fatal(err)
	}
	m := archive.Manifest
	if m.SchemaVersion != 4 || len(m.Segments) != 2 || m.Segments[0].SchemaVersion != 3 || m.FrameCount != 4 || m.GapCount != 6 || m.MissingCount != 1 || !m.MissingSlots[0].Equal(start.Add(time.Second)) {
		t.Fatalf("invalid mixed manifest: %+v", m)
	}
	seg := m.Segments[1]
	if seg.SchemaVersion != 4 || seg.RunID != "evr_high" || seg.FramesPerSecond != rate || !seg.End.Equal(end) {
		t.Fatalf("invalid high rate timeline: %+v", seg)
	}
	data, err := os.ReadFile(filepath.Join(reopened.segmentDirectory(base), seg.Video.File))
	if err != nil || string(data) != "fake-mp4:[1 2 8]" || seg.Video.FirstFrameAt == nil || !seg.Video.FirstFrameAt.Equal(seg.Records[1].ScheduledAt) {
		t.Fatalf("encoder collapsed gaps: %q %v", data, err)
	}
	decoder := &fakeVideoDecoder{emitFrames: true}
	_, err = reopened.CreateContactSheet(ctx, ContactSheetSpec{From: base, Columns: 2, Rows: 1, IntervalSeconds: 1}, decoder)
	if err != nil || decoder.calls != 0 {
		t.Fatal("fractional events must not substitute for missing whole-second slots", err)
	}
	name := segmentBase(base, end) + ".json"
	for _, corrupt := range []func([]Record){
		func(r []Record) { r[1].EventAt = nil },
		func(r []Record) { r[2].EventAt = &base },
		func(r []Record) { r[4].ScheduledAt = r[4].ScheduledAt.Add(-time.Nanosecond) },
		func(r []Record) { r[8].Sequence = r[2].Sequence },
		func(r []Record) { r[8].Source = nil },
		func(r []Record) { r[8].Source = r[2].Source },
	} {
		copy := seg
		copy.Records = append([]Record(nil), seg.Records...)
		corrupt(copy.Records)
		if validateSegment(copy, name) == nil {
			t.Fatal("corrupt recording accepted")
		}
	}
}

type syntheticStream func(context.Context, videocapture.Schedule, videocapture.Consumer) error

func (s syntheticStream) Run(ctx context.Context, plan videocapture.Schedule, life videocapture.Lifecycle, fn videocapture.Consumer) error {
	if err := life.Start(); err != nil {
		return err
	}
	defer life.Stop()
	return s(ctx, plan, fn)
}

type collectingTap struct {
	frames []videocapture.Frame
}

func (tap *collectingTap) Publish(_ context.Context, frame videocapture.Frame) error {
	tap.frames = append(tap.frames, frame)
	return nil
}

func TestEventTapUsesOnlyFirstAcceptedFrameEachSecond(t *testing.T) {
	store, err := OpenStore(t.TempDir(), testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	tap := &collectingTap{}
	stream := syntheticStream(func(ctx context.Context, plan videocapture.Schedule, fn videocapture.Consumer) error {
		for second := range 3 {
			ticks, err := plan.Second(start.Add(time.Duration(second) * time.Second))
			if err != nil {
				return err
			}
			for _, tick := range ticks {
				sample := videocapture.Sample{ScheduledAt: tick.At, Stage: "wgc_frame", Err: errors.New("missing")}
				if second == 1 || second == 0 && tick.Index == 1 {
					sample = timedFrame(tick.At, uint64(second*2+tick.Index+1))
				}
				if err := fn(ctx, tick, sample); err != nil {
					return err
				}
			}
		}
		return nil
	})
	c, err := NewRunController(context.Background(), Recorder{Config: testConfig(), Stream: stream, Lifecycle: &fakeLifecycle{}, Sink: store, FrameTap: tap})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rate := uint32(2)
	if _, err := c.Start(RunRequest{RecordingFPS: &rate}); err != nil {
		t.Fatal(err)
	}
	status := waitForRunState(t, c, RunCompleted, 3*time.Second)
	if status.EventSyncHz != 1 || status.Frames != 3 || status.Gaps != 3 || status.EventFrames != 2 || status.EventGaps != 1 || len(tap.frames) != 2 {
		t.Fatal(status, len(tap.frames))
	}
	f := tap.frames[0]
	if f.Sequence != 2 || !f.ScheduledAt.Equal(start) || !f.ObservedAt.Equal(start.Add(510*time.Millisecond)) || tap.frames[1].Sequence != 3 {
		t.Fatal("tap lost original observation identity")
	}
}

type gatedSink struct {
	SampleSink
	first, release chan struct{}
}

func (g *gatedSink) Append(ctx context.Context, sample videocapture.Sample) (Record, error) {
	if g.first != nil {
		close(g.first)
		g.first = nil
		select {
		case <-g.release:
		case <-ctx.Done():
			return Record{}, ctx.Err()
		}
	}
	return g.SampleSink.Append(ctx, sample)
}

func TestOverrunDrainsAllSlotsWithoutDelayingLiveOrHistory(t *testing.T) {
	store, err := OpenStore(t.TempDir(), testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	first, release := make(chan struct{}), make(chan struct{})
	sink := &gatedSink{SampleSink: store, first: first, release: release}
	hub := evidencestream.New("test", 3)
	const fps = 15
	live, err := hub.Subscribe(fps)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	at := time.Now().UTC().Truncate(time.Second)
	tap := &collectingTap{}
	source := syntheticStream(func(ctx context.Context, plan videocapture.Schedule, fn videocapture.Consumer) error {
		defer close(release)
		prototype := testFrame(at, 1).Frame
		for second := range 3 {
			ticks, err := plan.Second(at.Add(time.Duration(second) * time.Second))
			if err != nil {
				return err
			}
			for _, tick := range ticks {
				frame := *prototype
				frame.Sequence = uint64(second*fps + tick.Index + 1)
				frame.ScheduledAt, frame.ObservedAt = tick.At, tick.At
				frame.Source = &videocapture.Source{Width: 1, Height: 1, PID: 8, CaptureSlot: tick.At, SystemRelativeTime: int64(frame.Sequence), StartedAt: tick.At}
				frame.NativePixels = []byte{0, 1, 2, 255}
				if err := fn(ctx, tick, videocapture.Sample{Frame: &frame, ScheduledAt: tick.At}); err != nil {
					return err
				}
				if frame.Sequence == 1 {
					select {
					case <-first:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
		}
		select {
		case p := <-live.Packets():
			if p.Sequence != 45 || p.Replaced != 44 || p.Kind != "frame" || len(p.Pixels) != 4 {
				return errors.New("slow writer delayed live stream")
			}
		default:
			return errors.New("live stream empty")
		}
		history, err := hub.History()
		if err != nil || len(history) != 3 || history[2].Sequence != 41 {
			return fmt.Errorf("history stalled: count=%d error=%v", len(history), err)
		}
		if len(tap.frames) != 0 {
			return errors.New("tap published an unaccepted frame")
		}
		return nil
	})
	cfg := testConfig()
	cfg.Recording.FramesPerSecond = fps
	r := Recorder{Config: cfg, Stream: source, Lifecycle: &fakeLifecycle{}, Sink: sink, FrameTap: tap, hub: hub, historyFPS: 3, runID: "test"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	archive, err := store.CreateArchive(ctx, at, at.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(tap.frames) != 3 || archive.Manifest.FrameCount != 9 || archive.Manifest.GapCount != 36 || archive.Manifest.MissingCount != 0 {
		t.Fatal("unexpected recording coverage", len(tap.frames), archive.Manifest.FrameCount, archive.Manifest.GapCount)
	}
	for _, segment := range archive.Manifest.Segments {
		for _, rec := range segment.Records {
			if rec.Kind == "gap" && rec.Gap.Stage != "recording_overrun" {
				t.Fatal("unexpected overload cause", rec)
			}
		}
	}
}

func TestRateBoundsAndSubscriptionLifetime(t *testing.T) {
	c, _ := newBlockingController(t)
	defer c.Close()
	zero, one, ten, eleven, thirty, high := uint32(0), uint32(1), uint32(10), uint32(11), uint32(30), uint32(31)
	for _, req := range []RunRequest{
		{RecordingFPS: &zero}, {RecordingFPS: &high}, {HistoryFPS: &one}, {HistorySeconds: &one},
		{HistoryFPS: &zero, HistorySeconds: &one}, {HistoryFPS: &high, HistorySeconds: &one},
		{HistoryFPS: &one, HistorySeconds: &eleven}, {HistoryFPS: &one, HistorySeconds: &zero},
		{HistoryFPS: &thirty, HistorySeconds: &ten},
	} {
		want := ErrHistoryInvalid
		if req.RecordingFPS != nil {
			want = ErrRateInvalid
		}
		if _, err := c.Start(req); !errors.Is(err, want) {
			t.Fatal(req, err)
		}
	}
	run, err := c.Start(RunRequest{HistoryFPS: &thirty, HistorySeconds: &one})
	if err != nil {
		t.Fatal(err)
	}
	waitForRunState(t, c, RunRecording, time.Second)
	sub, err := c.Subscribe(run.RunID, 15)
	if err != nil {
		t.Fatal(err)
	}
	status, err := c.Stop(run.RunID)
	if err != nil || status.LiveReaders != 1 || status.LiveFPS != 15 || status.RecordingFPS != 1 || status.HistoryFPS != 30 || status.EventSyncHz != 1 {
		t.Fatal(status, err)
	}
	waitForRunState(t, c, RunCompleted, time.Second)
	if _, ok := <-sub.Packets(); ok {
		t.Fatal("stop handed out a frame")
	}
	if _, err := c.Subscribe(run.RunID, 1); !errors.Is(err, ErrRunEnded) {
		t.Fatal(err)
	}
	c.Close()
	if _, err := c.Start(RunRequest{}); err == nil {
		t.Fatal("closed controller started another capture")
	}
}

func TestObservationEpochIncludesIntermediateWindowAndRuleChanges(t *testing.T) {
	var id observationIdentity
	generation := "a"
	for i, pid := range []uint32{3, 3, 4, 3, 3, 3, 3} {
		if i == 4 {
			generation = "b"
		}
		frame := &videocapture.Frame{Source: &videocapture.Source{PID: pid}, ForegroundExecutable: "game.exe", ForegroundPath: "bin/game.exe"}
		id.bind(frame, func(string) (RuleBinding, error) {
			if i == 5 {
				return RuleBinding{}, errors.New("cannot resolve")
			}
			return RuleBinding{"matched", "game", generation}, nil
		})
		if want := []uint64{1, 1, 2, 3, 4, 5, 6}[i]; frame.Source.Epoch != want || (frame.Source.RuleError != "") != (i == 5) {
			t.Fatal(i, frame.Source)
		}
	}
}

type faultyEncoder struct {
	writeErr, closeErr error
	closed             int
}

func (e *faultyEncoder) WriteFrame(context.Context, uint64, []byte) error { return e.writeErr }
func (e *faultyEncoder) Finalize(context.Context) error {
	e.closed++
	return e.closeErr
}

func TestFailedEncoderReleasesRunWithoutPublishingPartial(t *testing.T) {
	for _, phase := range []string{"write", "finalize"} {
		t.Run(phase, func(t *testing.T) {
			at := time.Now().UTC().Truncate(2 * time.Second)
			ctx := context.Background()
			failure := errors.New("injected encoder failure")
			fault := &faultyEncoder{}
			if phase == "write" {
				fault.writeErr = failure
			} else {
				fault.closeErr = failure
			}
			attempt := 0
			store, err := OpenStore(t.TempDir(), testConfig(), EncoderFactoryFunc(func(path string, format VideoFormat) (SegmentEncoder, error) {
				attempt++
				if attempt == 1 {
					return fault, nil
				}
				return fakeEncoderFactory{}.Open(path, format)
			}))
			if err != nil {
				t.Fatal(err)
			}
			tap := &fakeTap{}
			recorder := Recorder{Config: testConfig(), Lifecycle: &fakeLifecycle{}, FrameTap: tap, Sink: store,
				Stream: fakeStream{[]videocapture.Sample{testFrame(at, 1), testFrame(at.Add(time.Second), 2)}}}
			if err := recorder.Run(ctx); !errors.Is(err, failure) || fault.closed != 1 || !store.AvailableThrough().IsZero() {
				t.Fatalf("failed segment was published or retried: %v closes=%d through=%v", err, fault.closed, store.AvailableThrough())
			}
			if phase == "write" && tap.frames != 0 {
				t.Fatal("unaccepted frame reached event tap")
			}
			recorder.Stream = fakeStream{[]videocapture.Sample{testFrame(at.Add(2*time.Second), 1)}}
			if err := recorder.Run(ctx); err != nil {
				t.Fatal(err)
			}
			archive, err := store.CreateArchive(ctx, at, at.Add(3*time.Second))
			if err != nil || attempt != 2 || len(archive.Manifest.Segments) != 1 || archive.Manifest.FrameCount != 1 || archive.Manifest.MissingCount != 2 {
				t.Fatal("subsequent recording contaminated by failed segment", err, attempt, archive.Manifest)
			}
		})
	}
}

func TestFastSourceMissDoesNotShortenRecordingWindow(t *testing.T) {
	store, err := OpenStore(t.TempDir(), testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	tap := &collectingTap{}
	stream := syntheticStream(func(ctx context.Context, plan videocapture.Schedule, consume videocapture.Consumer) error {
		for sec := range 4 {
			ticks, err := plan.Second(start.Add(time.Duration(sec) * time.Second))
			if err != nil {
				return err
			}
			for _, tick := range ticks {
				if sec == 3 && tick.Index != 0 {
					return nil // stop with the last recording slot still open
				}
				tick.ExtraVideo = plan.RecordingPending(tick.At)
				want := tick.Index > 0 && (sec == 1 || sec == 0 && tick.Index <= 2)
				if tick.ExtraVideo != want {
					return fmt.Errorf("unexpected projection at %v", tick.At)
				}
				s := videocapture.Sample{ScheduledAt: tick.At, Stage: "wgc_frame", Err: errors.New("no new image")}
				if sec == 0 && tick.Index == 2 || sec == 2 && tick.Index == 0 {
					s = timedFrame(tick.At, uint64(sec*30+tick.Index+1))
				}
				if err := consume(ctx, tick, s); err != nil {
					return err
				}
			}
		}
		return nil
	})
	c, err := NewRunController(context.Background(), Recorder{Config: testConfig(), Stream: stream, Lifecycle: &fakeLifecycle{}, Sink: store, FrameTap: tap})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fps, seconds := uint32(30), uint32(4)
	run, err := c.Start(RunRequest{HistoryFPS: &fps, HistorySeconds: &seconds})
	if err != nil {
		t.Fatal(err)
	}
	st := waitForRunState(t, c, RunCompleted, 2*time.Second)
	if st.CaptureFrames != 2 || st.CaptureGaps != 89 || st.Frames != 2 || st.Gaps != 2 || st.DelayedFrames != 1 ||
		st.EventFrames != 2 || st.EventGaps != 2 || len(tap.frames) != 2 {
		t.Fatal("physical, recording or event counts disagree", st)
	}
	f := tap.frames[0]
	if !f.ScheduledAt.Equal(start) || f.Sequence != 3 || f.Source.FirstMiss == nil || !f.Source.FirstMiss.At.Equal(start) ||
		!f.Source.CaptureSlot.Equal(start.Add(videocapture.Offset(2, 30))) || !tap.frames[1].ScheduledAt.Equal(start.Add(2*time.Second)) {
		t.Fatal("lost original timestamps or crossed recording slot")
	}
	hist, err := c.History(run.RunID)
	if err != nil || len(hist) != 91 || hist[0].Kind != "gap" || hist[2].Source.FirstMiss != nil {
		t.Fatal("physical history was rewritten by recording projection", err)
	}
	archive, err := store.CreateArchive(context.Background(), start, start.Add(4*time.Second))
	if err != nil || archive.Manifest.GapCount != 2 || archive.Manifest.Segments[0].Records[0].Source.FirstMiss.Stage != "wgc_frame" {
		t.Fatal("missing first capture failure or terminal gap in archive", err)
	}
}

func TestLegacyArchiveWithLeadingGapUsesFirstRealFrameAsMediaOrigin(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := OpenStore(root, testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Second)
	if _, err = store.Append(ctx, videocaptureGap(start)); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Append(ctx, testFrame(start.Add(time.Second), 1)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.segmentDirectory(start), segmentBase(start, end)+".json")
	legacy, err := store.readManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Video.FirstFrameAt = nil
	legacy.Records[1].EventAt = nil
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(root, testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	decoder := &fakeVideoDecoder{emitFrames: true}
	_, err = reopened.CreateContactSheet(ctx, ContactSheetSpec{From: start, Columns: 2, Rows: 1, IntervalSeconds: 1}, decoder)
	if err != nil || !reflect.DeepEqual(decoder.offsets, []time.Duration{0}) {
		t.Fatal("legacy media offset", decoder.offsets, err)
	}
}

func TestMissingPixelsPreserveOnlyObservedForeground(t *testing.T) {
	for _, mode := range []string{"same", "other", "missing", "rule-change", "rule-error", "other-gap"} {
		t.Run(mode, func(t *testing.T) {
			var id observationIdentity
			frame := videocapture.Frame{ForegroundExecutable: "App.exe", ForegroundPath: `C:\App.exe`, Source: &videocapture.Source{PID: 7}}
			resolve := func(string) (RuleBinding, error) { return RuleBinding{"matched", "app", "one"}, nil }
			id.bind(&frame, resolve)
			gap := videocapture.Sample{Stage: "wgc_frame", GapForeground: &foreground.Identity{ProcessID: 7, ExecutableName: "App.exe", ExecutablePath: `C:\App.exe`}}
			during := resolve
			switch mode {
			case "other":
				gap.GapForeground.ProcessID = 8
			case "missing":
				gap.GapForeground = nil
			case "rule-change":
				during = func(string) (RuleBinding, error) { return RuleBinding{"matched", "app", "two"}, nil }
			case "rule-error":
				during = func(string) (RuleBinding, error) { return RuleBinding{}, errors.New("missing") }
			case "other-gap":
				gap.Stage = "wgc_submit"
			}
			id.gap(gap, during)
			id.bind(&frame, resolve)
			if (frame.Source.Epoch == 1) != (mode == "same") {
				t.Fatalf("epoch %d", frame.Source.Epoch)
			}
		})
	}
}
