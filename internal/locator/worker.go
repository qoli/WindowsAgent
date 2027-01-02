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

const containerWorker = "grounding-dino-tiny"

// Workers are owned by a single episode. Only trusted launcher flags choose
// interpreters and artifacts. Frames leave the Harness process via stdin only.
type Workers struct {
	OCRPython, SAMPython, Bundle, Model, Root string
	DINOPython, DINOModel                     string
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
	switch tool {
	case containerWorker:
		python, path = w.DINOPython, w.DINOModel
	case Object:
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

func (w *Workers) retire(tool string) error {
	c := w.children[tool]
	delete(w.children, tool)
	c.in.Close()
	if c.cmd == nil {
		return nil
	}
	timer := time.AfterFunc(5*time.Second, func() { _ = c.cmd.Process.Kill() })
	defer timer.Stop()
	if err := c.cmd.Wait(); err != nil {
		return fmt.Errorf("%s worker exited: %w", tool, err)
	}
	return nil
}

func (w *Workers) Close() error {
	var errs []error
	for k := range w.children {
		errs = append(errs, w.retire(k))
	}
	return errors.Join(errs...)
}

func (w *Workers) Detect(ctx context.Context, p *evidencereader.Sample, r Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !r.hasRequiredScope() || r.Tool == Text && (p.Width < GridSize || p.Height < GridSize) {
		return Result{}, ErrRequest
	}
	if (r.Tool != Text && r.Tool != Object) || p.Width <= 0 || p.Height <= 0 || len(p.Pixels) != 4*p.Width*p.Height {
		return Result{}, ErrProtocol
	}
	if r.Tool == Text {
		return w.detectOne(ctx, p, r)
	}
	// Each backend sees the same full frame. Only Go interprets ROI and ordering.
	result, err := w.detectOne(ctx, p, Request{Tool: Object, Object: r.Object})
	if err != nil {
		return result, err
	}
	region, err := w.detectOne(ctx, p, Request{Tool: containerWorker, Container: r.Container})
	if err != nil {
		return Result{}, err
	}
	result.Containers, result.ContainerModel = region.Boxes, region.Model
	return result, nil
}

func (w *Workers) detectOne(ctx context.Context, p *evidencereader.Sample, r Request) (result Result, err error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	c, err := w.start(r.Tool)
	if err != nil {
		return Result{}, err
	}
	w.seq++
	stop := context.AfterFunc(ctx, func() { _ = c.cmd.Process.Kill() })
	defer func() {
		stop()
		if err != nil {
			// A failed exchange can leave an unread reply or a dead pipe.
			// Only a new request may start this tool again.
			if exit := w.retire(r.Tool); exit != nil {
				err = errors.Join(err, exit)
			}
		}
	}()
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
	if reply.Containers != nil || reply.ContainerModel != "" || (r.Tool != Text && reply.Miss != "") {
		return Result{}, ErrProtocol
	}
	return reply.Result, nil
}
