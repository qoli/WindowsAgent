package videocapture

import (
	"context"
	"errors"
	"time"
)

const MaxFPS = 30

func ValidFPS(fps int) bool { return fps >= 1 && fps <= MaxFPS }

// Offset uses a rational grid. Repeatedly adding time.Second/30 would move
// every UTC event slot off the whole second, including the very first one.
func Offset(index, fps int) time.Duration {
	return time.Duration(index) * time.Second / time.Duration(fps)
}

// Schedule is sampled once per UTC second. Readers can join or leave without
// restarting WGC, switching recording formats, or moving an event boundary.
type Schedule struct {
	RecordingFPS int
	HistoryFPS   int
	LiveRates    func() []int
	// Called on the owner thread after pumping earlier samples. A source
	// gap may leave the lower-rate recording interval open.
	RecordingPending func(time.Time) bool
}

type Tick struct {
	At, End             time.Time
	FPS, Index          int
	RecordAt, RecordEnd time.Time
	ExtraVideo          bool
	History, Live       bool
}

func (t Tick) NeedsVideo() bool { return !t.RecordAt.IsZero() || t.History || t.ExtraVideo }

// Project selects the first source tick at or after each nominal output slot.
// The difference is strictly less than one source interval, even for 7 of 15.
func (t Tick) Project(fps int) (time.Time, bool) {
	if fps <= 0 || fps > t.FPS {
		return time.Time{}, false
	}
	index := t.Index * fps / t.FPS
	if t.Index != 0 && index == (t.Index-1)*fps/t.FPS {
		return time.Time{}, false
	}
	return t.At.Truncate(time.Second).Add(Offset(index, fps)), true
}

func (s Schedule) Second(start time.Time) ([]Tick, error) {
	if !ValidFPS(s.RecordingFPS) || s.HistoryFPS < 0 || s.HistoryFPS > MaxFPS || start.IsZero() || start.Location() != time.UTC || start.Nanosecond() != 0 {
		return nil, errors.New("invalid Evidence capture schedule")
	}
	fps := max(s.RecordingFPS, s.HistoryFPS)
	var rates []int
	if s.LiveRates != nil {
		rates = s.LiveRates()
	}
	for _, rate := range rates {
		if !ValidFPS(rate) {
			return nil, errors.New("invalid Evidence live rate")
		}
		fps = max(fps, rate)
	}
	ticks := make([]Tick, fps)
	for i := range ticks {
		t := Tick{At: start.Add(Offset(i, fps)), End: start.Add(Offset(i+1, fps)), FPS: fps, Index: i}
		t.RecordAt, _ = t.Project(s.RecordingFPS)
		if !t.RecordAt.IsZero() {
			t.RecordEnd = start.Add(Offset(i*s.RecordingFPS/fps+1, s.RecordingFPS))
		}
		_, t.History = t.Project(s.HistoryFPS)
		for _, rate := range rates {
			if _, due := t.Project(rate); due {
				t.Live = true
				break
			}
		}
		ticks[i] = t
	}
	return ticks, nil
}

// Walk keeps all graphics work on the owner thread. Between submissions,
// pump collects completed readbacks without holding up the next capture.
func (s Schedule) Walk(ctx context.Context, submit func(context.Context, Tick) error, pump func() (bool, error)) error {
	start := time.Now().UTC().Truncate(time.Second).Add(time.Second)
	wait := func(at time.Time) error {
		for ctx.Err() == nil {
			pending, err := pump()
			if err != nil {
				return err
			}
			delay := time.Until(at)
			if delay <= 0 {
				return nil
			}
			if pending {
				delay = min(delay, 2*time.Millisecond)
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
		return nil
	}
	for ctx.Err() == nil {
		if err := wait(start); err != nil || ctx.Err() != nil {
			return err
		}
		ticks, err := s.Second(start)
		if err != nil {
			return err
		}
		for _, tick := range ticks {
			if err := wait(tick.At); err != nil || ctx.Err() != nil {
				return err
			}
			if s.RecordingPending != nil && s.RecordingPending(tick.At) {
				tick.ExtraVideo = true
			}
			slot, cancel := context.WithDeadline(ctx, tick.End)
			err = submit(slot, tick)
			cancel()
			if err != nil {
				return err
			}
		}
		start = start.Add(time.Second)
	}
	return nil
}
