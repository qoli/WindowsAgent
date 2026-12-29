package evidence

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type blockingStream struct{}

func (s blockingStream) Run(ctx context.Context, plan videocapture.Schedule, lifecycle videocapture.Lifecycle, _ videocapture.Consumer) error {
	if plan.RecordingFPS != 1 {
		return errors.New("unexpected interval")
	}
	if err := lifecycle.Start(); err != nil {
		return err
	}
	defer lifecycle.Stop()
	<-ctx.Done()
	return nil
}

func newBlockingController(t *testing.T) (*RunController, *fakeLifecycle) {
	t.Helper()
	store, err := OpenStore(t.TempDir(), testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	lifecycle := &fakeLifecycle{}
	controller, err := NewRunController(context.Background(), Recorder{
		Config: testConfig(), Stream: blockingStream{},
		Lifecycle: lifecycle, Sink: store, FrameTap: &fakeTap{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return controller, lifecycle
}

func TestRunControllerDefaultsToFiniteTwentyMinuteRun(t *testing.T) {
	controller, lifecycle := newBlockingController(t)
	defer controller.Close()
	controller.newID = func() (string, error) { return "evr_test", nil }

	status, err := controller.Start(RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if status.State != RunStarting || status.RunID != "evr_test" || !status.Finite || status.DurationSeconds != 1200 || status.DefaultDurationSeconds != 1200 || status.MaxDurationSeconds != 3600 {
		t.Fatalf("unexpected start status: %+v", status)
	}
	if status.RequestedAt == nil || status.EndsAt == nil || status.EndsAt.Sub(*status.RequestedAt) != 20*time.Minute {
		t.Fatalf("unexpected finite deadline: %+v", status)
	}

	waitForRunState(t, controller, RunRecording, time.Second)
	active, err := controller.Start(RunRequest{})
	if !errors.Is(err, ErrRunActive) || active.RunID != "evr_test" {
		t.Fatalf("duplicate start status=%+v error=%v", active, err)
	}
	if lifecycle.started != 1 {
		t.Fatalf("lifecycle starts=%d", lifecycle.started)
	}
}

func TestRunControllerUsesExplicitDurationAndCompletesAtDeadline(t *testing.T) {
	controller, lifecycle := newBlockingController(t)
	defer controller.Close()
	duration := uint32(1)
	status, err := controller.Start(RunRequest{DurationSeconds: &duration})
	if err != nil {
		t.Fatal(err)
	}
	if status.DurationSeconds != 1 || status.RequestedAt == nil || status.EndsAt == nil || status.EndsAt.Sub(*status.RequestedAt) != time.Second {
		t.Fatalf("unexpected explicit duration: %+v", status)
	}
	completed := waitForRunState(t, controller, RunCompleted, 3*time.Second)
	if completed.CompletedAt == nil || lifecycle.started != 1 || lifecycle.stopped != 1 {
		t.Fatalf("completed=%+v lifecycle=%d/%d", completed, lifecycle.started, lifecycle.stopped)
	}
	if _, err := controller.Stop(status.RunID); !errors.Is(err, ErrRunEnded) || controller.Status().StopRequestedAt != nil {
		t.Fatalf("natural completion was reclassified: %v", err)
	}
	retained, err := controller.RunStatus(status.RunID)
	if err != nil || retained.State != RunCompleted {
		t.Fatalf("retained=%+v error=%v", retained, err)
	}
}

func TestRunControllerRejectsDurationsOutsideHardLimit(t *testing.T) {
	controller, _ := newBlockingController(t)
	defer controller.Close()
	for _, duration := range []uint32{0, 3601} {
		if _, err := controller.Start(RunRequest{DurationSeconds: &duration}); !errors.Is(err, ErrDurationInvalid) {
			t.Fatalf("duration=%d error=%v", duration, err)
		}
	}
	if status := controller.Status(); status.State != RunIdle || !status.Finite || status.MaxDurationSeconds != 3600 {
		t.Fatalf("idle status=%+v", status)
	}
}

func TestRunControllerAcceptsOneHourHardLimit(t *testing.T) {
	controller, _ := newBlockingController(t)
	defer controller.Close()
	duration := uint32(3600)
	status, err := controller.Start(RunRequest{DurationSeconds: &duration})
	if err != nil {
		t.Fatal(err)
	}
	if status.DurationSeconds != 3600 || status.RequestedAt == nil || status.EndsAt == nil || status.EndsAt.Sub(*status.RequestedAt) != time.Hour {
		t.Fatalf("unexpected one-hour duration: %+v", status)
	}
}

func waitForRunState(t *testing.T, controller *RunController, state string, timeout time.Duration) RunStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		status := controller.Status()
		if status.State == state {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state never became %q; latest=%+v", state, controller.Status())
	return RunStatus{}
}

func TestFiniteRunDrainsLastSampleWithoutAddingAnotherSlot(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Second)
	capture, cancel := context.WithDeadline(context.Background(), at.Add(time.Second))
	defer cancel()
	<-capture.Done()
	store, err := OpenStore(t.TempDir(), testConfig(), fakeEncoderFactory{})
	if err != nil {
		t.Fatal(err)
	}
	tap := &fakeTap{}
	r := Recorder{Config: testConfig(), Stream: fakeStream{samples: []videocapture.Sample{testFrame(at, 1), testFrame(at.Add(time.Second), 2)}}, Lifecycle: &fakeLifecycle{}, Sink: store, FrameTap: tap}
	if err := r.run(capture, context.Background()); err != nil {
		t.Fatal(err)
	}
	if tap.frames != 1 || !store.AvailableThrough().Equal(at.Add(time.Second)) {
		t.Fatalf("frames=%d end=%v", tap.frames, store.AvailableThrough())
	}
}

type drainStream struct {
	at      time.Time
	release chan struct{}
}

func (s drainStream) Run(ctx context.Context, _ videocapture.Schedule, l videocapture.Lifecycle, consume videocapture.Consumer) error {
	<-ctx.Done()
	if err := l.Start(); err != nil {
		return err
	}
	defer l.Stop()
	<-s.release
	if err := consume(ctx, videocapture.Tick{At: s.at, RecordAt: s.at, FPS: 1}, testFrame(s.at, 1)); err != nil {
		return err
	}
	return consume(ctx, videocapture.Tick{At: s.at.Add(2 * time.Second), RecordAt: s.at.Add(2 * time.Second), FPS: 1}, testFrame(s.at.Add(2*time.Second), 2))
}

func TestStopStartingPreservesLastSegment(t *testing.T) {
	c, l := newBlockingController(t)
	release := make(chan struct{})
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Second)
	c.recorder.Stream = drainStream{at: at, release: release}
	c.now = func() time.Time { return at.Add(time.Second) }
	defer c.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	start, err := c.Start(RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	stop, err := c.Stop(start.RunID)
	if err != nil || stop.State != RunStopping || stop.StopRequestedAt == nil || !start.EndsAt.Equal(*stop.EndsAt) {
		t.Fatal(stop, err)
	}
	if _, err := c.Start(RunRequest{}); !errors.Is(err, ErrRunActive) {
		t.Fatal(err)
	}
	close(release)
	end := waitForRunState(t, c, RunCompleted, time.Second)
	if end.Frames != 1 || end.CompletedAt == nil || l.stopped != 1 || c.recorder.FrameTap.(*fakeTap).frames != 1 {
		t.Fatal(end)
	}
	store := c.recorder.Sink.(*Store)
	if !store.AvailableThrough().Equal(at.Add(time.Second)) {
		t.Fatal(store.AvailableThrough())
	}
	archive, err := store.CreateArchive(context.Background(), at, at.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(archive.Path)
}

func TestStopOnlyNamedRecording(t *testing.T) {
	c, _ := newBlockingController(t)
	defer c.Close()
	first, _ := c.Start(RunRequest{})
	waitForRunState(t, c, RunRecording, time.Second)
	if _, err := c.Stop("different"); !errors.Is(err, ErrRunNotFound) {
		t.Fatal(err)
	}
	if c.Status().State != RunRecording {
		t.Fatal(c.Status())
	}
	requested, err := c.Stop(first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	waitForRunState(t, c, RunCompleted, time.Second)
	second, err := c.Start(RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitForRunState(t, c, RunRecording, time.Second)
	prior, err := c.Stop(first.RunID)
	if err != nil || prior.State != RunCompleted || !prior.StopRequestedAt.Equal(*requested.StopRequestedAt) || c.Status().RunID != second.RunID || c.Status().State != RunRecording {
		t.Fatal(prior, err, c.Status())
	}
}

type failedClose struct{ SampleSink }

func (s failedClose) Close(context.Context) error { return errors.New("finalization failed") }
func TestStopReportsFinalizationFailure(t *testing.T) {
	c, _ := newBlockingController(t)
	defer c.Close()
	c.recorder.Sink = failedClose{c.recorder.Sink}
	first, _ := c.Start(RunRequest{})
	waitForRunState(t, c, RunRecording, time.Second)
	if _, err := c.Stop(first.RunID); err != nil {
		t.Fatal(err)
	}
	end := waitForRunState(t, c, RunFailed, time.Second)
	if end.LastError != "finalization failed" || end.StopRequestedAt == nil {
		t.Fatal(end)
	}
}

func TestAcquisitionLifetimeIsPinnedToOneRun(t *testing.T) {
	controller, _ := newBlockingController(t)
	defer controller.Close()
	if _, err := controller.Acquisition("unknown"); !errors.Is(err, ErrRunNotFound) {
		t.Fatal(err)
	}
	start, err := controller.Start(RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitForRunState(t, controller, RunRecording, time.Second)
	live, err := controller.Acquisition(start.RunID)
	if err != nil || live.Err() != nil {
		t.Fatal(err)
	}
	if _, err := controller.Stop(start.RunID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-live.Done():
	default:
		t.Fatal("stopped run still live")
	}
	if _, err := controller.Acquisition(start.RunID); !errors.Is(err, ErrRunEnded) {
		t.Fatal(err)
	}
	waitForRunState(t, controller, RunCompleted, time.Second)
	next, err := controller.Start(RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitForRunState(t, controller, RunRecording, time.Second)
	if _, err := controller.Acquisition(start.RunID); !errors.Is(err, ErrRunEnded) {
		t.Fatal("previous run reattached")
	}
	if ctx, err := controller.Acquisition(next.RunID); err != nil || ctx.Err() != nil {
		t.Fatal("next run received stale lifetime")
	}
}
