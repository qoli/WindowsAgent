package gamepad

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const heartbeatPeriod = 25 * time.Millisecond

// The reader receives XINPUT_GAMEPAD only, without XINPUT_STATE.dwPacketNumber.
func frame(r Report) [12]byte {
	var b [12]byte
	binary.LittleEndian.PutUint16(b[:], r.Buttons)
	b[2], b[3] = r.LT, r.RT
	for i, axis := range [...]int16{r.LX, r.LY, r.RX, r.RY} {
		binary.LittleEndian.PutUint16(b[4+2*i:], uint16(axis))
	}
	return b
}

type accepted struct {
	conn net.Conn
	err  error
}

// Only the owner loop accesses conn and state. The acceptor never queues a
// report, so a disconnected reader cannot transfer a hold to a new reader.
type privatePad struct {
	listener net.Listener
	incoming chan accepted
	done     chan struct{}
	stopped  chan struct{}
	conn     net.Conn
	state    Report
}

func newPrivatePad(l net.Listener) *privatePad {
	p := &privatePad{listener: l, incoming: make(chan accepted), done: make(chan struct{}), stopped: make(chan struct{})}
	go func() {
		defer close(p.stopped)
		for {
			c, err := l.Accept()
			select {
			case p.incoming <- accepted{c, err}:
			case <-p.done:
				if c != nil {
					c.Close()
				}
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return p
}

func (p *privatePad) connect(in accepted) error {
	if in.err != nil {
		return fmt.Errorf("private pipe: %w", in.err)
	}
	if p.conn != nil {
		in.conn.Close()
		return nil
	}
	p.conn = in.conn
	// A failed first write drops just this reader. The listener stays available.
	_ = p.write(Report{})
	return nil
}

var errReaderLost = errors.New("private gamepad reader disconnected")

func (p *privatePad) write(r Report) error {
	if p.conn == nil {
		if r != (Report{}) {
			return errReaderLost
		}
		return nil
	}
	b := frame(r)
	// Never allow a stalled reader to block the release loop indefinitely.
	err := p.conn.SetWriteDeadline(time.Now().Add(10 * time.Millisecond))
	if err == nil {
		var n int
		n, err = p.conn.Write(b[:])
		if err == nil && n != len(b) {
			err = io.ErrShortWrite
		}
	}
	if err != nil {
		p.drop()
		return errors.Join(errReaderLost, err)
	}
	p.state = r
	return nil
}

func (p *privatePad) drop() {
	if p.conn != nil {
		p.conn.Close()
		p.conn = nil
	}
	p.state = Report{}
}
func (p *privatePad) read() (Report, error) { return p.state, nil }
func (p *privatePad) close() error {
	p.drop()
	close(p.done)
	err := p.listener.Close()
	<-p.stopped
	return err
}

// servePrivateStream is shared by the Windows pipe backend and the isolated
// acceptance test. No driver handles or system input APIs are involved.
func servePrivateStream(ctx context.Context, l net.Listener, snap snapshot, calls <-chan call) error {
	return run(ctx, newPrivatePad(l), -1, snap, calls)
}
