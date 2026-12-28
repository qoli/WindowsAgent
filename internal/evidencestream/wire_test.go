package evidencestream

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func TestWireIntegrityAndTermination(t *testing.T) {
	at := time.Now().UTC()
	p := Packet{
		RunID: "alpha", Kind: "frame", ScheduledAt: at, ObservedAt: &at, Sequence: 42,
		Source:               &videocapture.Source{CaptureSlot: at, Epoch: 1, SystemRelativeTime: 99, Width: 1, Height: 1},
		ForegroundExecutable: "Game.exe", Width: 1, Height: 1,
		PixelFormat: videocapture.PixelFormatBGRX32BottomUp, Pixels: []byte{1, 2, 3, 255},
	}
	var stream bytes.Buffer
	encode := func(p Packet) []byte {
		t.Helper()
		var buf bytes.Buffer
		if err := WritePacket(&buf, p); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	frame := encode(p)
	stream.Write(frame)
	stream.Write(encode(Packet{RunID: p.RunID, Kind: "gap", ScheduledAt: at, Stage: "wgc_frame", Error: "timeout"}))
	stream.Write(encode(Packet{RunID: p.RunID, Kind: "end"}))
	for _, kind := range []string{"frame", "gap", "end"} {
		out, err := ReadPacket(&stream, p.RunID)
		if err != nil || out.Kind != kind || kind == "frame" && !bytes.Equal(out.Pixels, p.Pixels) {
			t.Fatal(kind, out.Kind, err)
		}
	}
	if _, err := ReadPacket(&stream, p.RunID); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("EOF accepted as end", err)
	}
	badPixel := bytes.Clone(frame)
	badPixel[len(badPixel)-1] ^= 1
	oversized := make([]byte, 4)
	binary.BigEndian.PutUint32(oversized, maxHeader+1)
	wrongRun, noSource, wrongSize := p, p, p
	wrongRun.RunID, noSource.Source, wrongSize.Width = "beta", nil, int(^uint(0)>>1)
	for _, bad := range [][]byte{badPixel, oversized, frame[:2], frame[:20], frame[:len(frame)-1],
		encode(wrongRun), encode(noSource), encode(wrongSize),
		encode(Packet{Kind: "end", RunID: p.RunID, Pixels: p.Pixels}),
		encode(Packet{Kind: "gap", RunID: p.RunID, ScheduledAt: at}),
	} {
		if out, err := ReadPacket(bytes.NewReader(bad), p.RunID); err == nil || len(out.Pixels) != 0 {
			t.Fatal("reader exposed an invalid observation")
		}
	}
}
