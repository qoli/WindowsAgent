package qwen4

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

type strataVisionProfile struct {
	Exe, Model, MMProj string
	GPU                bool
	Max                int `json:"max_tokens"`
	Min                int `json:"min_tokens"`
}

func (v strataVisionProfile) command(tokens int) (command, error) {
	if !v.GPU || !exists(v.Exe, false) || !exists(v.Model, false) || !exists(v.MMProj, false) {
		return command{}, errors.New("Strata profile requires vision.exe, vision.model, vision.mmproj and vision.gpu=true (or explicitly enable customVision with --vision)")
	}
	if v.Min < 0 || tokens < v.Min || v.Max < 0 || v.Max > 0 && tokens > v.Max {
		return command{}, errors.New("visual grid outside Strata vision token limits")
	}
	return command{exe: v.Exe, args: []string{"--model", v.Model, "--mmproj", v.MMProj, "--gpu", "--max-tokens", strconv.Itoa(tokens)}}, nil
}

// Give the reader an exact grid so it cannot change the prompt's image
// token count based on the aspect ratio of the source. P6 is lossless.
func strataPixels(w, h int, b []byte, id Identity) []byte {
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := b[(h-y-1)*w*4:]
		dst := src.Pix[y*src.Stride:]
		for i := 0; i < w*4; i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = row[i+2], row[i+1], row[i], 255
		}
	}
	if w != id.Width || h != id.Height {
		dst := image.NewRGBA(image.Rect(0, 0, id.Width, id.Height))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	out := fmt.Appendf(make([]byte, 0, 40+id.Width*id.Height*3), "P6\n%d %d\n255\n", id.Width, id.Height)
	for i := 0; i < len(src.Pix); i += 4 {
		out = append(out, src.Pix[i:i+3]...)
	}
	return out
}

// ENC opens the input by name and writes SVE1 before its OK line. The
// private FIFO gives each input EOF. /dev/fd/1 keeps features off disk.
func (n *Native) strataRecord(w, h int, b, dst []byte) error {
	id := n.plan.identity
	in := strataPixels(w, h, b, id)
	worker := n.vision
	if _, err := fmt.Fprintf(worker.in, "ENC %s /dev/fd/1\n", n.pixelPath); err != nil {
		return err
	}
	// A reader can reject ENC before opening the FIFO. Stop the writer on
	// rejection or child death, including a forced cancellation during drain.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		err := writeFIFO(ctx, n.pixelPath, in)
		if err != nil && ctx.Err() == nil {
			// Unblock stdout if the reader is still waiting for pixels.
			worker.kill()
		}
		done <- err
	}()
	magic, err := worker.out.Peek(4)
	if err != nil || string(magic) != "SVE1" {
		cancel()
		<-done
		return errors.New("Strata vision did not return SVE1")
	}
	err = <-done
	cancel()
	if err != nil {
		return err
	}
	if err = readFeatures(worker.out, id, dst); err != nil {
		return err
	}
	line, err := worker.line()
	if err != nil {
		return err
	}
	prefix := fmt.Sprintf("OK %d %d %d ", id.ImageTokens, id.Width/32, id.Height/32)
	if !strings.HasPrefix(line, prefix) {
		return errors.New("invalid Strata vision acknowledgement")
	}
	for i := 20; i < len(dst); i += 4 {
		if binary.LittleEndian.Uint32(dst[i:])&0x7f800000 == 0x7f800000 {
			return errors.New("non-finite Strata vision feature")
		}
	}
	return nil
}
