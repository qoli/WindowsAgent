package evidencepull

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/rand"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func sampleHeader(w, h int) Header {
	at := time.Date(2026, 12, 20, 1, 2, 3, 0, time.UTC)
	return Header{ReaderID: "evp_fixture", After: 50, Selected: 80, Ready: 99, Packet: evidencestream.Packet{
		RunID: "evr_fixture", Kind: "frame", Sequence: 7, ScheduledAt: at, ObservedAt: &at, CaptureStarted100ns: 60,
		Width: w, Height: h, PixelFormat: videocapture.PixelFormatBGRX32BottomUp,
		Source:               &videocapture.Source{Epoch: 3, Width: w, Height: h, CaptureSlot: at, SystemRelativeTime: 72, PID: 91, Monitor: "fixture", RuleStatus: "unmatched"},
		ForegroundExecutable: "Fixture.exe", ForegroundPath: `C:\Fixture.exe`, Pixels: make([]byte, 4*w*h),
	}}
}

func serialize(t *testing.T, r *Reply) []byte {
	t.Helper()
	pre, err := r.Prefix()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err = r.Write(&b, pre); err != nil {
		t.Fatal(err)
	}
	if b.Len() != len(pre)+r.Bytes {
		t.Fatal("length mismatch")
	}
	return b.Bytes()
}

func TestNativeLosslessAndUnchanged(t *testing.T) {
	enc, err := NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	for _, dims := range [][2]int{{1, 1}, {2, 3}, {547, 331}, {2560, 1440}} {
		h := sampleHeader(dims[0], dims[1])
		rand.New(rand.NewSource(17)).Read(h.Pixels)
		original := bytes.Clone(h.Pixels)
		full, err := enc.encode(h, "")
		if err != nil {
			t.Fatal(err)
		}
		b := serialize(t, full)
		got, err := Read(bytes.NewReader(b), h.RunID, h.ReaderID, nil)
		if err != nil || got.Encoding != Encoding || got.Source.Epoch != 3 || got.Sequence != 7 || !bytes.Equal(got.Pixels, original) || !bytes.Equal(h.Pixels, original) {
			t.Fatalf("%v round trip: %v", dims, err)
		}
		h.Sequence++
		h.Source.Epoch++
		h.Source.SystemRelativeTime++
		same, err := enc.encode(h, got.SHA256)
		if err != nil {
			t.Fatal(err)
		}
		b = serialize(t, same)
		next, err := Read(bytes.NewReader(b), h.RunID, h.ReaderID, got.Pixels)
		if err != nil || next.Encoding != Unchanged || next.Bytes != 0 || next.Source.Epoch != 4 || next.Sequence != 8 || next.Source.SystemRelativeTime != 73 || !bytes.Equal(next.Pixels, original) {
			t.Fatalf("unchanged lost fresh provenance: %v", err)
		}
		for _, known := range [][]byte{nil, make([]byte, len(got.Pixels))} {
			if _, err := Read(bytes.NewReader(b), h.RunID, h.ReaderID, known); err == nil {
				t.Fatal("accepted missing or incorrect pixels")
			}
		}
		h.Pixels[0] ^= 1
		changed, err := enc.encode(h, got.SHA256)
		if err != nil || changed.Encoding != Encoding || changed.Bytes == 0 {
			t.Fatal("one changed byte must force delivery")
		}
	}
}

func TestPullDecoderFailsClosed(t *testing.T) {
	h := sampleHeader(64, 5)
	enc, _ := NewEncoder()
	reply, _ := enc.encode(h, "")
	b := serialize(t, reply)
	start := int(binary.BigEndian.Uint32(b)) + 4
	rewrite := func(change func(*Header)) []byte {
		v := reply.Header
		src := *v.Source
		v.Source = &src
		change(&v)
		p, _ := json.Marshal(v)
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(p))), p...), b[start:]...)
	}
	broken := bytes.Clone(b)
	broken[len(broken)-1] ^= 1
	bad := [][]byte{nil, b[:3], b[:start-1], b[:len(b)-1], append(bytes.Clone(b), 0), broken,
		binary.BigEndian.AppendUint32(nil, maxHeader+1),
		rewrite(func(p *Header) { p.RunID = "other" }), rewrite(func(p *Header) { p.ReaderID = "other" }),
		rewrite(func(p *Header) { p.Width = int(^uint(0) >> 1) }), rewrite(func(p *Header) { p.Source.Width++ }),
		rewrite(func(p *Header) { p.Source = nil }), rewrite(func(p *Header) { p.Source.Epoch = 0 }),
		rewrite(func(p *Header) { p.After = p.Source.SystemRelativeTime }), rewrite(func(p *Header) { p.Ready = p.Selected - 1 }),
		rewrite(func(p *Header) { p.CaptureStarted100ns = p.After }), rewrite(func(p *Header) { p.CaptureStarted100ns = p.Selected + 1 }),
		rewrite(func(p *Header) { p.Bytes = -1 }), rewrite(func(p *Header) { p.Bytes += maxOverhead + len(h.Pixels) }),
		rewrite(func(p *Header) { p.SHA256 = digest([]byte{1}) }), rewrite(func(p *Header) { p.Encoding = "jpeg" }),
		rewrite(func(p *Header) { p.Width = 1; p.Source.Width = 1 }),
	}
	for i, test := range bad {
		if got, err := Read(bytes.NewReader(test), h.RunID, h.ReaderID, nil); err == nil || got.Pixels != nil {
			t.Fatalf("case %d leaked pixels", i)
		}
	}
	if err := reply.Write(shortWriter{}, []byte("prefix")); err != io.ErrShortWrite {
		t.Fatal(err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func BenchmarkPull1440p(b *testing.B) {
	enc, _ := NewEncoder()
	h := sampleHeader(2560, 1440)
	r := rand.New(rand.NewSource(92))
	for i := 0; i < len(h.Pixels); i += 4 {
		x, y := i/4%h.Width, i/4/h.Width
		for c := range 3 {
			h.Pixels[i+c] = byte(x/5 + y/7 + r.Intn(11) + c*50)
		}
		h.Pixels[i+3] = 255
	}
	for _, tc := range []struct{ name, known string }{{"full", ""}, {"same", digest(h.Pixels)}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			total := 0
			for i := 0; i < b.N; i++ {
				r, err := enc.encode(h, tc.known)
				if err != nil {
					b.Fatal(err)
				}
				pre, err := r.Prefix()
				if err != nil {
					b.Fatal(err)
				}
				if err := r.Write(io.Discard, pre); err != nil {
					b.Fatal(err)
				}
				total += r.Bytes + len(pre)
				r.Release()
			}
			b.ReportMetric(float64(total)/float64(b.N), "wire-B/op")
		})
	}
}
