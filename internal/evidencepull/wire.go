// Package evidencepull implements the bounded, demand-driven native Evidence
// transport. No encoder runs on the WGC thread or between pull requests.
package evidencepull

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const (
	ContentType = "application/vnd.windowsagent.evidence-pull.v1"
	Encoding    = "zstd-sub-planes-v1"
	Unchanged   = "unchanged"
	maxHeader   = 256 << 10
	maxOverhead = 64 << 10
)

// Header always describes the current observation, even when the caller
// already holds the exact pixels. All counters use Windows QPC in 100 ns units.
type Header struct {
	evidencestream.Packet
	ReaderID  string `json:"readerId"`
	After     int64  `json:"after100ns"`
	Selected  int64  `json:"selected100ns"`
	Ready     int64  `json:"encoded100ns"`
	Discarded uint64 `json:"discarded,omitempty"`
	Encoding  string `json:"encoding,omitempty"`
	Bytes     int    `json:"bytes"`
	SHA256    string `json:"sha256,omitempty"`
}

func (h Header) validate() error {
	if h.ReaderID == "" || h.RunID == "" || h.After < 0 || h.Selected <= 0 || h.Ready < h.Selected {
		return errors.New("invalid Evidence pull identity or clock")
	}
	if h.Kind == "gap" {
		if h.Encoding != "" || h.SHA256 != "" || h.Width != 0 || h.Height != 0 || h.ObservedAt != nil || h.CaptureStarted100ns != 0 {
			return errors.New("unexpected Evidence gap pixels")
		}
		return h.Packet.ValidateLayout(h.Bytes)
	}
	if h.Kind != "frame" || h.Stage != "" || h.Error != "" || h.Width <= 0 || h.Height <= 0 || h.Width > videocapture.MaxNativePixels/h.Height {
		return errors.New("invalid Evidence pull frame")
	}
	raw := h.Width * h.Height * 4
	if err := h.Packet.ValidateLayout(raw); err != nil {
		return err
	}
	if h.Width != h.Source.Width || h.Height != h.Source.Height ||
		h.CaptureStarted100ns <= h.After || h.CaptureStarted100ns > h.Selected ||
		h.Source.SystemRelativeTime <= h.After || h.Source.SystemRelativeTime > h.Selected ||
		len(h.SHA256) != 2*sha256.Size {
		return errors.New("invalid native Evidence provenance")
	}
	if !(h.Encoding == Unchanged && h.Bytes == 0 || h.Encoding == Encoding && h.Bytes > 0 && h.Bytes <= raw+maxOverhead) {
		return errors.New("invalid Evidence pull payload")
	}
	return nil
}

type Encoder struct {
	compressor *zstd.Encoder
	spare      chan []byte
}

func NewEncoder() (*Encoder, error) {
	z, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest),
		zstd.WithEncoderConcurrency(4), zstd.WithAllLitEntropyCompression(true))
	if err != nil {
		return nil, err
	}
	return &Encoder{compressor: z, spare: make(chan []byte, 1)}, nil
}

// A reply owns only the compressed payload. Writing the planes separately
// avoids another full-size allocation and copy before the first byte.
type Reply struct {
	Header
	planes    [4][]byte
	workspace []byte
	owner     *Encoder
}

// Release after the last write, including failed writes. Keep at most one
// cleared workspace across all readers, never a cache of prior screenshots.
func (r *Reply) Release() {
	if r.owner == nil {
		return
	}
	clear(r.workspace)
	select {
	case r.owner.spare <- r.workspace:
	default:
	}
	r.workspace, r.owner, r.planes = nil, nil, [4][]byte{}
}

func digest(p []byte) string {
	sum := sha256.Sum256(p)
	return hex.EncodeToString(sum[:])
}

func (e *Encoder) encode(h Header, known string) (*Reply, error) {
	if err := h.Packet.ValidateLayout(len(h.Pixels)); err != nil {
		return nil, err
	}
	pixels := h.Pixels
	h.Pixels = nil
	out := &Reply{Header: h}
	if h.Kind == "gap" {
		return out, nil
	}
	if h.Kind != "frame" || h.Width != h.Source.Width || h.Height != h.Source.Height {
		return nil, errors.New("native Evidence pixels required")
	}
	if known != "" {
		out.SHA256 = digest(pixels)
		if out.SHA256 == known {
			out.Encoding = Unchanged
			return out, nil
		}
	}
	out.Encoding = Encoding
	n := h.Width * h.Height
	bound := e.compressor.MaxEncodedSize(n)
	size := 4 * (n + bound)
	out.owner = e
	select {
	case out.workspace = <-e.spare:
	default:
	}
	if cap(out.workspace) < size {
		out.workspace = make([]byte, size)
	} else {
		out.workspace = out.workspace[:size]
	}
	// Four self-contained Zstandard frames form one standard concatenated
	// stream. Byte subtraction wraps modulo 256 and restarts on each row.
	var wg sync.WaitGroup
	if known == "" {
		// An unconditional pull will need all four planes. Hash in parallel.
		wg.Add(1)
		go func() {
			defer wg.Done()
			out.SHA256 = digest(pixels)
		}()
	}
	for c := range out.planes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plane := out.workspace[c*n : (c+1)*n]
			for y := 0; y < n; y += h.Width {
				last := byte(0)
				for x := y; x < y+h.Width; x++ {
					v := pixels[x*4+c]
					plane[x] = v - last
					last = v
				}
			}
			start := 4*n + c*bound
			out.planes[c] = e.compressor.EncodeAll(plane, out.workspace[start:start:start+bound])
		}()
	}
	wg.Wait()
	for _, plane := range out.planes {
		out.Bytes += len(plane)
	}
	return out, nil
}

func (r *Reply) Prefix() ([]byte, error) {
	if err := r.Header.validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(r.Header)
	if err != nil {
		return nil, err
	}
	if len(data) > maxHeader {
		return nil, errors.New("Evidence pull header too large")
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...), nil
}

func (r *Reply) Write(w io.Writer, prefix []byte) error {
	write := func(b []byte) error {
		if len(b) == 0 {
			return nil
		}
		if n, err := w.Write(b); err != nil {
			return err
		} else if n != len(b) {
			return io.ErrShortWrite
		}
		return nil
	}
	if err := write(prefix); err != nil {
		return err
	}
	for _, p := range r.planes {
		if err := write(p); err != nil {
			return err
		}
	}
	return nil
}

// Read verifies exactly one finite HTTP response, including the SHA-256 of
// the reconstructed native BGRX bytes. For unchanged, the caller supplies
// its immutable bytes and the returned Header refers to that same slice.
func Read(r io.Reader, runID, readerID string, known []byte) (Header, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return Header{}, err
	}
	n := binary.BigEndian.Uint32(prefix[:])
	if n == 0 || n > maxHeader {
		return Header{}, errors.New("invalid Evidence pull header size")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return Header{}, err
	}
	var h Header
	if strictjson.Validate(data) != nil || json.Unmarshal(data, &h) != nil || h.RunID != runID || h.ReaderID != readerID {
		return Header{}, errors.New("invalid Evidence pull header or identity")
	}
	if err := h.validate(); err != nil {
		return Header{}, err
	}
	payload := make([]byte, h.Bytes)
	if _, err := io.ReadFull(r, payload); err != nil {
		return Header{}, err
	}
	if _, err := io.ReadFull(r, prefix[:1]); err != io.EOF {
		return Header{}, errors.New("unconfirmed end of Evidence pull body")
	}
	if h.Kind == "gap" {
		return h, nil
	}
	size := h.Width * h.Height * 4
	if h.Encoding == Unchanged {
		h.Pixels = known
	} else {
		z, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecodeAllCapLimit(true),
			zstd.WithDecoderMaxMemory(4*videocapture.MaxNativePixels))
		if err != nil {
			return Header{}, err
		}
		defer z.Close()
		planes, err := z.DecodeAll(payload, make([]byte, 0, size))
		if err != nil || len(planes) != size {
			return Header{}, errors.New("invalid Evidence pull compressed pixels")
		}
		h.Pixels = make([]byte, size)
		for c := 0; c < 4; c++ {
			plane := planes[c*size/4 : (c+1)*size/4]
			for y := 0; y < len(plane); y += h.Width {
				last := byte(0)
				for x := y; x < y+h.Width; x++ {
					last += plane[x]
					h.Pixels[4*x+c] = last
				}
			}
		}
	}
	if len(h.Pixels) != size || digest(h.Pixels) != h.SHA256 {
		return Header{}, errors.New("Evidence pull pixel digest mismatch")
	}
	return h, nil
}
