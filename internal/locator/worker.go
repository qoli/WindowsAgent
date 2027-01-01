package locator

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// Workers are owned by a single episode. Only trusted launcher flags choose
// interpreters and artifacts. Frames leave the Harness process via stdin only.
type Workers struct {
	OCRPython, SAMPython, Bundle, Model, Root string
	Stderr                                    io.Writer
	children                                  map[string]*child
	seq                                       uint64
}

type child struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func (w *Workers) start(tool string) (*child, error) {
	if c := w.children[tool]; c != nil {
		return c, nil
	}
	python, path := w.OCRPython, w.Bundle
	if tool == Object {
		python, path = w.SAMPython, w.Model
	}
	if python == "" {
		python = "python3"
	}
	cmd := exec.Command(python, "-B", "-u", "-m", "tools.realtime_action.locator", tool, path)
	cmd.Dir = w.Root
	cmd.Stderr = w.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("LOCATE_WORKER_START: %w", err)
	}
	c := &child{cmd, in, bufio.NewReaderSize(out, 1<<20)}
	if w.children == nil {
		w.children = map[string]*child{}
	}
	w.children[tool] = c
	return c, nil
}

func (w *Workers) Close() error {
	var errs []error
	for k, c := range w.children {
		delete(w.children, k)
		c.in.Close()
		timer := time.AfterFunc(5*time.Second, func() { _ = c.cmd.Process.Kill() })
		err := c.cmd.Wait()
		timer.Stop()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s worker exited: %w", k, err))
		}
	}
	return errors.Join(errs...)
}

func (w *Workers) Detect(ctx context.Context, p *evidencereader.Sample, r Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if r.Tool == Text && r.ROI != nil && (!validROI(r.ROI) || p.Width < GridSize || p.Height < GridSize) {
		return Result{}, ErrRequest
	}
	if (r.Tool != Text && r.Tool != Object) || p.Width <= 0 || p.Height <= 0 || len(p.Pixels) != 4*p.Width*p.Height {
		return Result{}, ErrProtocol
	}
	if r.Tool == Object {
		r.ROI = nil
	}
	c, err := w.start(r.Tool)
	if err != nil {
		return Result{}, err
	}
	w.seq++
	stop := context.AfterFunc(ctx, func() { _ = c.cmd.Process.Kill() })
	defer stop()
	req := map[string]any{"seq": w.seq, "request": r, "width": p.Width, "height": p.Height, "sha": p.SHA256}
	if r.Tool == Text {
		req["viewport"] = r.Viewport(p.Width, p.Height)
	}
	if err = json.NewEncoder(c.in).Encode(req); err == nil {
		_, err = c.in.Write(p.Pixels)
	}
	var line []byte
	if err == nil {
		line, err = c.out.ReadSlice('\n')
	}
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil {
		return Result{}, fmt.Errorf("LOCATE_WORKER_IO: %w", err)
	}
	var reply struct {
		Seq uint64
		SHA string
		Result
	}
	if strictjson.Validate(line) != nil || json.Unmarshal(line, &reply) != nil || reply.Seq != w.seq || reply.SHA != p.SHA256 || reply.Model == "" || reply.Boxes == nil || len(reply.Viewports) == 0 || reply.Viewports[0] != r.Viewport(p.Width, p.Height) {
		return Result{}, ErrProtocol
	}
	if r.Container != "" && reply.Containers == nil {
		return Result{}, ErrProtocol
	}
	return reply.Result, nil
}
