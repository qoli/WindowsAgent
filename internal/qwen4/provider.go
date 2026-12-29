package qwen4

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"
)

const strataVersion = "0.1.89-metal"

// A READY line alone establishes the wire protocol, not the active device
// or drafter. Check the pinned engine's own startup diagnostics. Only flags
// are retained. The private stderr stream never enters a JSON response.
type providerLog struct {
	sink                  io.Writer
	line                  []byte
	version, metal, draft bool
	confirmed             chan struct{}
}

func newProviderLog(sink io.Writer) *providerLog {
	return &providerLog{sink: sink, confirmed: make(chan struct{})}
}

func (p *providerLog) Write(data []byte) (int, error) {
	if !p.confirmedAll() {
		for _, b := range data {
			if b == '\n' {
				switch {
				case bytes.Contains(p.line, []byte("session is up (engine "+strataVersion+")")):
					p.version = true
				case bytes.Contains(p.line, []byte("STRATA_KQP_METAL=1 active on Apple M2 Ultra")):
					p.metal = true
				case bytes.Contains(p.line, []byte("strata metal: MTP draft layer from ")):
					p.draft = true
				}
				p.line = p.line[:0]
				if p.confirmedAll() {
					p.line = nil
					close(p.confirmed)
					break
				}
			} else if len(p.line) < 4096 {
				p.line = append(p.line, b)
			}
		}
	}
	if p.sink == nil {
		return len(data), nil
	}
	return p.sink.Write(data)
}

func (p *providerLog) confirmedAll() bool { return p.version && p.metal && p.draft }

func (p *providerLog) verify(ctx context.Context) error {
	// stdout and stderr are read by separate goroutines. Allow the final
	// already-written diagnostic block to arrive after the READY line.
	select {
	case <-p.confirmed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return errors.New("Strata did not confirm the required engine, Metal device and MTP drafter")
	}
}
