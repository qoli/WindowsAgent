// Package mfvideo writes strict H.264 MP4 video segments through Windows
// Media Foundation.
package mfvideo

import (
	"errors"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type Format struct {
	Width           int
	Height          int
	FramesPerSecond int
	Bitrate         uint32
}

func (f Format) Validate() error {
	if f.Width != 1920 || f.Height != 1080 || !videocapture.ValidFPS(f.FramesPerSecond) {
		return errors.New("Media Foundation evidence format must be 1920x1080 at 1–30 FPS")
	}
	if f.Bitrate < 1_000_000 || f.Bitrate > 20_000_000 {
		return errors.New("Media Foundation evidence bitrate must be between 1000000 and 20000000")
	}
	return nil
}

func (f Format) FrameBytes() int { return f.Width * f.Height * 4 }

const hundredNanosecondsPerSecond = 10_000_000

func (f Format) sampleTime(index uint64) (start, duration int64) {
	start = int64(index-1) * hundredNanosecondsPerSecond / int64(f.FramesPerSecond)
	end := int64(index) * hundredNanosecondsPerSecond / int64(f.FramesPerSecond)
	return start, end - start
}
