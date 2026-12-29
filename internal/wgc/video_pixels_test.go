package wgc

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func TestVideoReadbackSpan(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		pitch         uint32
		total         uint64
		want          int
	}{
		{"native", 2560, 1440, 10240, 14745600, 14745600},
		{"maximum", 4096, 2160, 16384, 35389440, 35389440},
		{"partial last row", 65, 2, 512, 772, 772},
		{"full last row", 65, 2, 512, 1024, 772},
		{"one row", 1, 1, 256, 4, 4},
		{"invalid footprint", 1, 1, 256, math.MaxUint64, 0},
		{"row overflow", 65, 1, 256, 260, 0},
		{"unaligned pitch", 65, 2, 260, 520, 0},
		{"excess row padding", 65, 2, 768, 1028, 0},
		{"truncated", 65, 2, 512, 771, 0},
		{"oversized", 65, 2, 512, 1025, 0},
		{"zero", 0, 1, 256, 256, 0},
		{"negative", 1, -1, 256, 256, 0},
		{"over budget", 4096, 2161, 16384, 35405824, 0},
		{"integer overflow", math.MaxInt, math.MaxInt, 256, 256, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := videoReadbackSpan(tc.width, tc.height, tc.pitch, tc.total)
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatalf("span=%d error=%v, want %d", got, err, tc.want)
			}
		})
	}
}

func TestBottomUpVideoOwnsOnlyPackedPixels(t *testing.T) {
	raw := bytes.Repeat([]byte{0xee}, 512+8)
	want := make([]byte, 0, 24)
	for y := 2; y >= 0; y-- {
		pair := []byte{byte(y), 1, 2, 255, 4, 5, byte(y + 6), 255}
		copy(raw[y*256:], pair)
		want = append(want, pair...)
	}
	got := bottomUpVideo(raw, 2, 3, 256)
	clear(raw)
	if !bytes.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestVideoOutputSelection(t *testing.T) {
	live := videocapture.Tick{Live: true}
	archive := videocapture.Tick{RecordAt: time.Unix(1, 0)}
	both := archive
	both.Live = true
	for _, tc := range []struct {
		name        string
		tick        videocapture.Tick
		w, h        int
		preexisting string
		want        videoOutputs
		failed      bool
	}{
		{"native", live, 2560, 1440, "", videoOutputs{native: true}, false},
		{"shared", live, 1920, 1080, "", videoOutputs{scaled: true, shared: true}, false},
		{"archive", archive, 2560, 1440, "", videoOutputs{scaled: true}, false},
		{"history", videocapture.Tick{History: true}, 2560, 1440, "", videoOutputs{scaled: true}, false},
		{"late recording", videocapture.Tick{Live: true, ExtraVideo: true}, 2560, 1440, "", videoOutputs{scaled: true, native: true}, false},
		{"both", both, 2560, 1440, "", videoOutputs{scaled: true, native: true}, false},
		{"1080p recording and live", both, 1920, 1080, "", videoOutputs{scaled: true, shared: true}, false},
		{"native only over budget", live, 7680, 4320, "", videoOutputs{}, true},
		{"record despite budget", both, 7680, 4320, "", videoOutputs{scaled: true}, true},
		{"record despite clock", both, 2560, 1440, "clock error", videoOutputs{scaled: true}, true},
		{"no alias after clock error", both, 1920, 1080, "clock error", videoOutputs{scaled: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := &videocapture.Frame{NativeError: tc.preexisting}
			got := selectVideoOutputs(tc.tick, tc.w, tc.h, frame)
			if got != tc.want || (frame.NativeError != "") != tc.failed || (tc.preexisting != "" && frame.NativeError != tc.preexisting) {
				t.Fatalf("got %+v error %q, want %+v", got, frame.NativeError, tc.want)
			}
		})
	}
}
