package pixels

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"math"
)

// EncodePNG uses a fixed Sub filter for opaque screenshots, avoiding
// the per-row search over five filters. Preserve alpha on transparent SDR.
func EncodePNG(img *image.NRGBA) ([]byte, error) {
	var out bytes.Buffer
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w <= 0 || h <= 0 || w > math.MaxInt32 || h > math.MaxInt32 {
		return nil, ErrInvalidDimensions
	}
	if !img.Opaque() {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		err := enc.Encode(&out, img)
		return out.Bytes(), err
	}
	out.Grow(w * h * 2)
	out.WriteString("\x89PNG\r\n\x1a\n")
	var header [13]byte
	binary.BigEndian.PutUint32(header[:], uint32(w))
	binary.BigEndian.PutUint32(header[4:], uint32(h))
	header[8], header[9] = 8, 2
	chunk := func(kind string, write func() error) error {
		offset := out.Len()
		out.WriteString("\x00\x00\x00\x00")
		out.WriteString(kind)
		if err := write(); err != nil {
			return err
		}
		body := out.Bytes()[offset:]
		if len(body)-8 > math.MaxInt32 {
			return errors.New("PNG chunk too large")
		}
		binary.BigEndian.PutUint32(body, uint32(len(body)-8))
		out.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(body[4:])))
		return nil
	}
	if err := chunk("IHDR", func() error { _, err := out.Write(header[:]); return err }); err != nil {
		return nil, err
	}
	if err := chunk("IDAT", func() error {
		z, err := zlib.NewWriterLevel(&out, zlib.BestSpeed)
		if err != nil {
			return err
		}
		row := make([]byte, 1+3*w)
		row[0] = 1
		for y := 0; y < h; y++ {
			src := img.Pix[y*img.Stride:][:4*w]
			var r, g, b byte
			for i, j := 0, 1; i < len(src); i, j = i+4, j+3 {
				row[j], row[j+1], row[j+2] = src[i]-r, src[i+1]-g, src[i+2]-b
				r, g, b = src[i], src[i+1], src[i+2]
			}
			if _, err = z.Write(row); err != nil {
				return err
			}
		}
		return z.Close()
	}); err != nil {
		return nil, err
	}
	if err := chunk("IEND", func() error { return nil }); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
