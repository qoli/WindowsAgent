package mfvideo

import "testing"

func TestFormatAndExactSampleDurations(t *testing.T) {
	for fps := 0; fps <= 31; fps++ {
		f := Format{Width: 1920, Height: 1080, FramesPerSecond: fps, Bitrate: 4_000_000}
		if fps == 0 || fps == 31 {
			if f.Validate() == nil {
				t.Fatalf("accepted %d FPS", fps)
			}
			continue
		}
		if err := f.Validate(); err != nil {
			t.Fatal(err)
		}
		var end int64
		for i := 1; i <= 60*fps; i++ {
			start, d := f.sampleTime(uint64(i))
			if start != end || d <= 0 {
				t.Fatalf("%d fps sample %d: %d %d after %d", fps, i, start, d, end)
			}
			end = start + d
			if i%fps == 0 && end != int64(i/fps)*hundredNanosecondsPerSecond {
				t.Fatal("timestamp drift", fps, i, end)
			}
		}
	}
}
