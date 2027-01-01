package qwen4

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// A worker always owns a new child. Neither discovery nor signaling of
// other processes is supported. Pipes contain at most one outstanding call.
type worker struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	done chan struct{}
}

func workerCommand(spec command, stderr io.Writer) *exec.Cmd {
	cmd := exec.Command(spec.exe, spec.args...)
	cmd.Dir = spec.dir
	for _, pair := range os.Environ() {
		k, _, _ := strings.Cut(pair, "=")
		if !strings.HasPrefix(k, "STRATA_") && !strings.HasPrefix(k, "MLX_") {
			cmd.Env = append(cmd.Env, pair)
		}
	}
	cmd.Env = append(cmd.Env, spec.env...)
	cmd.Stderr = stderr
	return cmd
}

// Only the vision worker exchanges multi-megabyte records on stdin/stdout.
// Give it an anonymous socket pair. No socket name or listener is created.
func launchVision(spec command, stderr io.Writer) (*worker, error) {
	parent, child, err := visionPair()
	if err != nil {
		return nil, err
	}
	defer child.Close()
	cmd := workerCommand(spec, stderr)
	cmd.Stdin, cmd.Stdout = child, child
	if err := cmd.Start(); err != nil {
		parent.Close()
		return nil, err
	}
	return &worker{cmd: cmd, in: parent, out: bufio.NewReaderSize(parent, 65536), done: make(chan struct{})}, nil
}

func launch(spec command, stderr io.Writer) (*worker, error) {
	cmd := workerCommand(spec, stderr)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	return &worker{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 65536), done: make(chan struct{})}, nil
}

func (w *worker) kill() {
	_ = w.cmd.Process.Kill()
}

// Wait is called only after the last reader is done with StdoutPipe.
func (w *worker) close() {
	if w == nil {
		return
	}
	_ = w.in.Close()
	go func() { _ = w.cmd.Wait(); close(w.done) }()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		w.kill()
		<-w.done
	}
}

func (w *worker) line() (string, error) {
	b, err := w.out.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(b[:len(b)-1]), "\r"), nil
}

func (w *worker) ready(ctx context.Context, check func() error) error {
	ch := make(chan error, 1)
	go func() { ch <- check() }()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		w.kill()
		<-ch
		return ctx.Err()
	}
}

// A cancelled operation loses its frame. Drain the terminal record before
// accepting another command. A worker that cannot get back in sync dies.
// When a language request owns a vision pass, one timeout must unblock
// both children before the single owner can join the exchange.
func (w *worker) exchange(ctx context.Context, call func() error, sent <-chan struct{}, linked *worker) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ch := make(chan error, 1)
	go func() { ch <- call() }()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-sent:
			sent = nil
			// Only language accepts STOP. The request has been written in full.
			if _, err := io.WriteString(w.in, "STOP\n"); err != nil {
				w.kill()
			}
		case err := <-ch:
			if err != nil {
				return err
			}
			return ctx.Err()
		case <-timer.C:
			w.kill()
			if linked != nil {
				linked.kill()
			}
			// Preserve which side was still blocked when the pair died.
			return errors.Join(errors.New("native worker failed to drain"), <-ch)
		}
	}
}

func checkLanguage(w *worker, id Identity) error {
	for range 512 {
		line, err := w.line()
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "READY":
			if len(fields) < 3 || fields[1] != strconv.Itoa(id.Context) || fields[2] != "stop" {
				return errors.New("unsupported Strata readiness")
			}
			found := false
			for _, field := range fields[3:] {
				if value, ok := strings.CutPrefix(field, "pp_layers="); ok {
					if found || id.PrefillLayers == 0 || value != strconv.Itoa(id.PrefillLayers) {
						return errors.New("unexpected Strata prefill group")
					}
					found = true
				}
			}
			if id.PrefillLayers != 0 && !found {
				return errors.New("Strata did not confirm interruptible prefill")
			}
			return nil
		case "ERR", "FAIL":
			return errors.New("Strata startup failed")
		}
	}
	return errors.New("missing Strata readiness")
}

type Native struct {
	claimed          atomic.Bool
	plan             *Plan
	vision, language *worker
	pipe             *featurePipe
	pixelPath        string
	features         []byte
	textPins         map[int][][32]byte
}

func (p *Plan) Start(ctx context.Context, stderr io.Writer) (*Native, error) {
	n := &Native{plan: p}
	err := n.start(ctx, stderr)
	if err != nil {
		n.Close()
		return nil, err
	}
	return n, nil
}

func (n *Native) start(ctx context.Context, stderr io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := n.plan
	id := p.identity
	var err error
	n.pipe, err = newFeaturePipe()
	if err != nil {
		return fmt.Errorf("create SVE1 pipe: %w", err)
	}
	if p.strataVision {
		n.pixelPath = n.pipe.dir + "/pixels"
		if err = makeFIFO(n.pixelPath); err != nil {
			return fmt.Errorf("create vision FIFO: %w", err)
		}
		n.vision, err = launch(p.vision, stderr)
	} else {
		n.vision, err = launchVision(p.vision, stderr)
	}
	if err != nil {
		return fmt.Errorf("start vision: %w", err)
	}
	err = n.vision.ready(ctx, func() error {
		line, err := n.vision.line()
		if err != nil {
			return err
		}
		if p.strataVision {
			if line != "READY 2048 own" {
				return errors.New("expected Strata own vision reader of width 2048")
			}
			return nil
		}
		if line != fmt.Sprintf("Q4V1 %d %d BF16 2048", id.Width, id.Height) {
			return errors.New("invalid Q4V1 readiness")
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("vision ready: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	diagnostics := newProviderLog(stderr)
	n.language, err = launch(p.language, diagnostics)
	if err != nil {
		return fmt.Errorf("start Strata: %w", err)
	}
	if err = n.language.ready(ctx, func() error { return checkLanguage(n.language, id) }); err != nil {
		return fmt.Errorf("Strata ready: %w", err)
	}
	if err := diagnostics.verify(ctx); err != nil {
		return err
	}
	n.features = make([]byte, 20+id.ImageTokens*2048*4)
	return ctx.Err()
}

func (n *Native) Close() {
	n.vision.close()
	n.language.close()
	n.vision, n.language = nil, nil
	clear(n.features)
	n.features = nil
	if n.pipe != nil {
		if n.pixelPath != "" {
			_ = os.Remove(n.pixelPath)
		}
		n.pipe.close()
		n.pipe = nil
	}
}
