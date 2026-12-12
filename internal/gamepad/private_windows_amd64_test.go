package gamepad

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestPrivateWindowsReadOnlyPipe(t *testing.T) {
	_, acl, session, err := endpoint()
	if err != nil {
		t.Fatal(err)
	}
	// Do not interfere with the live acceptance consumer.
	path := fmt.Sprintf(`\\.\pipe\WindowsAgent.Gamepad.Private.Test.%d.%d`, session, os.Getpid())
	l, err := winio.ListenPipe(path, privatePipeConfig(acl))
	if err != nil {
		t.Fatal(err)
	}
	verifyStream(t, l, func() net.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, e := winio.DialPipeAccess(ctx, path, windows.GENERIC_READ)
		if e != nil {
			t.Fatal(e)
		}
		return c
	})
}

// Hold off the first read long enough to accumulate four frames, as can
// happen when a consumer synchronously paints a window during attachment.
func TestPrivateWindowsSlowFirstPoll(t *testing.T) {
	_, acl, session, err := endpoint()
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf(`\\.\pipe\WindowsAgent.Gamepad.Private.SlowTest.%d.%d`, session, os.Getpid())
	cfg := privatePipeConfig(acl)
	if cfg.OutputBufferSize < 96 {
		t.Fatalf("output quota: %d", cfg.OutputBufferSize)
	}
	l, err := winio.ListenPipe(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := newPrivatePad(l)
	defer p.close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := winio.DialPipeAccess(ctx, path, windows.GENERIC_READ)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case in := <-p.incoming:
		if err = p.connect(in); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for i := 0; i < 3; i++ {
		time.Sleep(heartbeatPeriod)
		if err = p.write(Report{}); err != nil {
			t.Fatalf("dropped before first poll: %v", err)
		}
	}
	var buf [48]byte
	c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = io.ReadFull(c, buf[:]); err != nil || buf != ([48]byte{}) {
		t.Fatal(err, buf)
	}
}
