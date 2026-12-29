package evidencestream

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const ContentType = "application/vnd.windowsagent.evidence.v1"
const maxHeader = 256 << 10

type header struct {
	Packet
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
}

// WritePacket writes a big-endian JSON length, the UTF-8 header and the
// immutable pixels. The transport owns cancellation, flushing and deadlines.
func WritePacket(w io.Writer, p Packet) error {
	h := header{Packet: p, Bytes: len(p.Pixels)}
	if h.Bytes != 0 {
		sum := sha256.Sum256(p.Pixels)
		h.SHA256 = hex.EncodeToString(sum[:])
	}
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if len(data) > maxHeader {
		return errors.New("Evidence stream header too large")
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(data)))
	for _, part := range [][]byte{size[:], data, p.Pixels} {
		if len(part) > 0 {
			if n, err := w.Write(part); err != nil {
				return err
			} else if n != len(part) {
				return io.ErrShortWrite
			}
		}
	}
	return nil
}

// ReadPacket verifies the exact run, layout and digest before returning
// pixels. A consumer must stop at "end". EOF alone indicates truncation.
func ReadPacket(r io.Reader, runID string) (Packet, error) {
	read := func(b []byte) error {
		_, err := io.ReadFull(r, b)
		if errors.Is(err, io.EOF) {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	var prefix [4]byte
	if err := read(prefix[:]); err != nil {
		return Packet{}, err
	}
	n := binary.BigEndian.Uint32(prefix[:])
	if n == 0 || n > maxHeader {
		return Packet{}, errors.New("invalid Evidence stream header size")
	}
	data := make([]byte, n)
	if err := read(data); err != nil {
		return Packet{}, err
	}
	var h header
	if strictjson.Validate(data) != nil || json.Unmarshal(data, &h) != nil || runID == "" || h.RunID != runID {
		return Packet{}, errors.New("invalid Evidence stream header or run identity")
	}
	if err := h.Packet.ValidateLayout(h.Bytes); err != nil {
		return Packet{}, err
	}
	if h.Kind == "frame" {
		if len(h.SHA256) != sha256.Size*2 {
			return Packet{}, errors.New("invalid Evidence stream digest")
		}
		h.Pixels = make([]byte, h.Bytes)
		if err := read(h.Pixels); err != nil {
			return Packet{}, err
		}
		sum := sha256.Sum256(h.Pixels)
		if hex.EncodeToString(sum[:]) != h.SHA256 {
			return Packet{}, errors.New("Evidence stream pixel digest mismatch")
		}
	} else if h.SHA256 != "" {
		return Packet{}, errors.New("unexpected Evidence stream digest")
	}
	return h.Packet, nil
}

// ValidateLayout checks provenance and the uncompressed size before either
// transport allocates or encodes pixels. History can be smaller than Source.
func (p Packet) ValidateLayout(size int) error {
	if p.Kind != "end" && (p.ScheduledAt.IsZero() || p.ScheduledAt.Location() != time.UTC) {
		return errors.New("missing Evidence stream UTC slot")
	}
	switch p.Kind {
	case "gap", "end":
		if size != 0 || p.Sequence != 0 || p.Source != nil ||
			p.Kind == "gap" && (p.Stage == "" || p.Error == "") {
			return errors.New("invalid Evidence gap or end packet")
		}
	case "frame":
		if p.Width < 1 || p.Height < 1 || p.Width > videocapture.MaxNativePixels/p.Height ||
			size != p.Width*p.Height*4 || p.PixelFormat != videocapture.PixelFormatBGRX32BottomUp ||
			p.Sequence == 0 || p.ObservedAt == nil || p.ObservedAt.IsZero() ||
			p.Source == nil || p.Source.SystemRelativeTime <= 0 || !p.Source.CaptureSlot.Equal(p.ScheduledAt) ||
			p.Source.Epoch == 0 || !videocapture.ValidForeground(p.ForegroundExecutable, p.ForegroundError) {
			return errors.New("invalid Evidence stream frame layout or provenance")
		}
	default:
		return errors.New("unknown Evidence stream packet kind")
	}
	return nil
}
