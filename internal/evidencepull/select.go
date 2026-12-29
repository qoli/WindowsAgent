package evidencepull

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencestream"
)

const MaxWait = 5 * time.Second

var (
	ErrTimeout = errors.New("no eligible Evidence observation in the requested interval")
	ErrStale   = errors.New("Evidence frame aged out during encoding")
)

// Bounds are inclusive for age and exclusive for sequence and WGC time.
// Wait limits selection only. Encoding and delivery have separate budgets.
type Request struct {
	AfterSequence uint64
	After100ns    int64
	MaxAge        time.Duration
	Wait          time.Duration
	KnownSHA256   string
}

// Next consumes at most one eligible observation. The hub coalesces pending
// samples during inference, compression and network writes. A real source gap
// remains visible and never satisfies a caller's request for newer pixels.
func (e *Encoder) Next(ctx context.Context, sub *evidencestream.Subscription, readerID string, req Request, counter func() (int64, error)) (*Reply, error) {
	timer := time.NewTimer(req.Wait)
	defer timer.Stop()
	var discarded, replaced uint64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var p evidencestream.Packet
		var ok bool
		if req.Wait == 0 {
			select {
			case p, ok = <-sub.Packets():
			default:
				return nil, ErrTimeout
			}
		} else {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
				return nil, ErrTimeout
			case p, ok = <-sub.Packets():
			}
		}
		if !ok {
			return nil, evidencestream.ErrClosed
		}
		now, err := counter()
		if err != nil {
			return nil, err
		}
		replaced += p.Replaced
		if p.Kind == "frame" && p.Source != nil {
			stamp := p.Source.SystemRelativeTime
			if p.CaptureStarted100ns <= 0 || p.CaptureStarted100ns > now || stamp <= 0 {
				return nil, errors.New("invalid Evidence acquisition or compositor time")
			}
			if p.Sequence <= req.AfterSequence || p.CaptureStarted100ns <= req.After100ns || stamp <= req.After100ns {
				if req.Wait == 0 {
					return nil, ErrTimeout
				}
				discarded++
				continue
			}
			// A real WGC timestamp may lead QPC by a few milliseconds.
			// Leave the source stamp untouched and wait on the pull worker,
			// within the original selection budget. Never stall acquisition.
			if stamp > now {
				lead := stamp - now
				if lead > MaxWait.Nanoseconds()/100 {
					return nil, fmt.Errorf("Evidence compositor time leads the clock by %d ticks", lead)
				}
				if lead > req.Wait.Nanoseconds()/100 {
					return nil, ErrTimeout
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-sub.Done():
					return nil, evidencestream.ErrClosed
				case <-timer.C:
					return nil, ErrTimeout
				case <-time.After(time.Duration(lead) * 100 * time.Nanosecond):
				}
				now, err = counter()
				if err != nil {
					return nil, err
				}
				if stamp > now {
					return nil, errors.New("Evidence clock did not reach the compositor time")
				}
			}
			if now-stamp > req.MaxAge.Nanoseconds()/100 {
				if req.Wait == 0 {
					return nil, ErrTimeout
				}
				discarded++
				continue
			}
		}
		p.Replaced = replaced
		reply, err := e.encode(Header{Packet: p, ReaderID: readerID, After: req.After100ns, Selected: now, Discarded: discarded}, req.KnownSHA256)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			reply.Release()
			return nil, err
		}
		select {
		case <-sub.Done():
			reply.Release()
			return nil, evidencestream.ErrClosed
		default:
		}
		reply.Ready, err = counter()
		if err != nil {
			reply.Release()
			return nil, err
		}
		if p.Kind == "frame" && reply.Ready-p.Source.SystemRelativeTime > req.MaxAge.Nanoseconds()/100 {
			reply.Release()
			return nil, ErrStale
		}
		return reply, nil
	}
}
