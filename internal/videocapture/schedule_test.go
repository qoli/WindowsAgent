package videocapture

import (
	"testing"
	"time"
)

func TestEveryRateProjectsExactUTCSlots(t *testing.T) {
	base := time.Date(2026, 12, 29, 23, 59, 59, 0, time.UTC)
	for source := 1; source <= MaxFPS; source++ {
		for rec := 1; rec <= source; rec++ {
			plan := Schedule{RecordingFPS: rec, HistoryFPS: source, LiveRates: func() []int { return []int{source} }}
			ticks, err := plan.Second(base)
			if err != nil || len(ticks) != source {
				t.Fatalf("%d/%d: %v", source, rec, err)
			}
			next := base
			count := 0
			for i, tick := range ticks {
				if !tick.At.Equal(next) || !tick.End.After(next) || !tick.History || !tick.Live {
					t.Fatal(tick)
				}
				next = tick.End
				if tick.RecordAt.IsZero() {
					continue
				}
				if !tick.RecordAt.Equal(base.Add(Offset(count, rec))) || tick.At.Before(tick.RecordAt) || tick.At.Sub(tick.RecordAt) > time.Second/time.Duration(source) || (i == 0) != (tick.RecordAt.Nanosecond() == 0) {
					t.Fatal(source, rec, i, tick)
				}
				count++
			}
			if count != rec || !next.Equal(base.Add(time.Second)) {
				t.Fatal(source, rec, next, count)
			}
		}
	}
}

func TestRateChangesRespectNewSecond(t *testing.T) {
	base := time.Now().UTC().Truncate(time.Second)
	rate := 15
	plan := Schedule{RecordingFPS: 3, HistoryFPS: 5, LiveRates: func() []int { return []int{rate} }}
	for i, want := range []int{15, 10, 5} {
		ticks, err := plan.Second(base.Add(time.Duration(i) * time.Second))
		if err != nil || len(ticks) != want || ticks[0].RecordAt != ticks[0].At {
			t.Fatalf("%d: %v %v", i, err, ticks)
		}
		rate -= 5
		if i == 1 {
			plan.LiveRates = nil
		}
	}
	for _, bad := range []Schedule{{}, {RecordingFPS: MaxFPS + 1}, {RecordingFPS: 1, HistoryFPS: -1}, {RecordingFPS: 1, LiveRates: func() []int { return []int{MaxFPS + 1} }}} {
		if _, err := bad.Second(base); err == nil {
			t.Fatal(bad)
		}
	}
}
