package gamepad

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"golang.org/x/sys/windows"
)

func endpoint() (string, string, uint32, error) {
	var session uint32
	if e := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); e != nil {
		return "", "", 0, e
	}
	if session == 0 {
		return "", "", 0, errors.New("interactive session required")
	}
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return "", "", 0, e
	}
	sid := user.User.Sid.String()
	return fmt.Sprintf(`\\.\pipe\WindowsAgent.Gamepad.v1.%s.%d`, sid, session), "D:P(A;;GA;;;" + sid + ")", session, nil
}

func listenPrivate(session uint32, acl string) (net.Listener, error) {
	name := fmt.Sprintf(`\\.\pipe\WindowsAgent.Gamepad.Private.v1.%d`, session)
	return winio.ListenPipe(name, privatePipeConfig(acl))
}

func privatePipeConfig(acl string) *winio.PipeConfig {
	// Allow a reader to miss a few polls while painting. Keep the write
	// deadline independent so a stalled reader cannot block release.
	return &winio.PipeConfig{SecurityDescriptor: acl, InputBufferSize: 12, OutputBufferSize: 8 * 12}
}

// Serve owns one explicitly selected backend per login. No network listener.
func Serve(parent context.Context, dll, hash string, ttl time.Duration, private bool) error {
	if private && (dll != "" || hash != "") {
		return errors.New("--private forbids --dll and --sha256")
	}
	if ttl < time.Second || ttl > 8*time.Hour {
		return errors.New("ttl must be 1s..8h")
	}
	name, acl, session, e := endpoint()
	if e != nil {
		return e
	}
	l, e := winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: acl, InputBufferSize: 4096, OutputBufferSize: 4096})
	if e != nil {
		return e
	}
	defer l.Close()
	var device *target
	var stream net.Listener
	if private {
		stream, e = listenPrivate(session, acl)
	} else {
		device, e = attach(dll, hash)
	}
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(parent, ttl)
	defer cancel()
	calls := make(chan call)
	done := make(chan struct{})
	var clients sync.WaitGroup
	var acceptErr error
	clients.Add(1)
	go func() {
		defer clients.Done()
		slots := make(chan struct{}, 16)
		for {
			c, e := l.Accept()
			if e != nil {
				if ctx.Err() == nil {
					acceptErr = e
					cancel()
				}
				return
			}
			select {
			case slots <- struct{}{}:
				clients.Add(1)
				go func() {
					defer clients.Done()
					defer func() { <-slots }()
					handle(c, calls, done)
				}()
			default:
				c.Close()
			}
		}
	}()
	if private {
		e = servePrivateStream(ctx, stream, foreground.Snapshot, calls)
	} else {
		e = run(ctx, device, int(device.slot), foreground.Snapshot, calls)
	}
	close(done)
	cancel()
	l.Close()
	clients.Wait()
	return errors.Join(e, acceptErr)
}

func handle(c net.Conn, calls chan<- call, done <-chan struct{}) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	c.SetReadDeadline(time.Now().Add(time.Second))
	data, e := bufio.NewReaderSize(c, 4096).ReadSlice('\n')
	var q Request
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if e != nil || strictjson.Validate(data) != nil || decoder.Decode(&q) != nil {
		json.NewEncoder(c).Encode(Result{Version: Version, Code: "INVALID_REQUEST"})
		return
	}
	ch := make(chan Result, 1)
	select {
	case calls <- call{q, ch}:
		json.NewEncoder(c).Encode(<-ch)
	case <-done:
	case <-time.After(100 * time.Millisecond):
		json.NewEncoder(c).Encode(Result{Version: Version, Code: "BUSY"})
	}
}

// Invoke takes a fresh identity snapshot before connecting to the owner.
// The owner independently checks it throughout a press.
func Invoke(ctx context.Context, q Request, pid uint32) (Result, error) {
	if q.Op == "press" {
		f, e := foreground.Snapshot()
		if e != nil {
			return Result{}, e
		}
		if pid == 0 || pid != f.ProcessID {
			return Result{Version: Version, Code: "FOREGROUND_MISMATCH"}, nil
		}
		q.Expected = foreground.IdentityOf(f)
	}
	if e := q.Validate(); e != nil {
		return Result{}, e
	}
	name, _, _, e := endpoint()
	if e != nil {
		return Result{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, e := winio.DialPipeContext(ctx, name)
	if e != nil {
		return Result{}, e
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	if e = json.NewEncoder(c).Encode(q); e != nil {
		return Result{}, e
	}
	var r Result
	data, e := bufio.NewReaderSize(c, 4096).ReadSlice('\n')
	if e != nil {
		return Result{}, e
	}
	if e = json.Unmarshal(data, &r); e != nil {
		return Result{}, e
	}
	if r.Version != Version {
		return Result{}, errors.New("wrong gamepad protocol")
	}
	return r, nil
}
