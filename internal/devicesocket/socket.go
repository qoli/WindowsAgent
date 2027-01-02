// Package devicesocket adapts the local frame-stream-v1 and input-action-v2
// protocols to the regular episode runner. The device is an independent
// process. It receives no profile, prompt, objective or model response.
package devicesocket

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const (
	FrameProtocol = "frame-stream-v1"
	InputProtocol = "input-action-v2"
	maxLine       = 16 << 10
)

var (
	ErrProtocol  = errors.New("DEVICE_INVALID_PROTOCOL")
	ErrCancelled = errors.New("DEVICE_INPUT_CANCELLED")
	ErrSocket    = errors.New("DEVICE_SOCKET_UNAVAILABLE")
	identifier   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)
)

type Device struct{ Path string }

type channel struct {
	net.Conn
	r *bufio.Reader
}

func (c *channel) send(v any) error {
	if err := json.NewEncoder(c).Encode(v); err != nil {
		return fmt.Errorf("%w: write: %w", ErrSocket, err)
	}
	return nil
}

func (c *channel) read(v any) error {
	b, err := c.r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return ErrProtocol
	}
	if err != nil {
		return fmt.Errorf("%w: read: %w", ErrSocket, err)
	}
	if !utf8.Valid(b) || strictjson.Validate(b) != nil || json.Unmarshal(b, v) != nil {
		return ErrProtocol
	}
	// Require exact field names. encoding/json alone would accept conflicting
	// case variants of a receipt state and discard unknown fields.
	canonical, err := json.Marshal(v)
	var got, want map[string]json.RawMessage
	if err != nil || json.Unmarshal(b, &got) != nil || json.Unmarshal(canonical, &want) != nil || len(got) != len(want) {
		return ErrProtocol
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			return ErrProtocol
		}
	}
	return nil
}

type hello struct {
	Protocol     string               `json:"protocol"`
	Session      string               `json:"session"`
	Device       string               `json:"device"`
	ReaderID     string               `json:"readerId"`
	Format       string               `json:"format,omitempty"`
	Operations   []realtime.Operation `json:"operations,omitempty"`
	PressKeys    []string             `json:"pressKeys,omitempty"`
	MaxTextChars int                  `json:"maxTextChars,omitempty"`
}

// Only connect to a user-selected socket in a private directory. There
// are no TCP listeners, URL redirects, subprocess launches or retries.
func (d Device) open(ctx context.Context, request helloRequest) (*channel, hello, error) {
	var reply hello
	peer, err := new(net.Dialer).DialContext(ctx, "unix", d.Path)
	if err != nil {
		return nil, reply, ErrSocket
	}
	c := &channel{peer, bufio.NewReaderSize(peer, maxLine)}
	stop := context.AfterFunc(ctx, func() { peer.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = c.SetDeadline(deadline); err == nil {
		err = c.send(request)
	}
	if err == nil {
		err = c.read(&reply)
	}
	if err == nil && (reply.Protocol != request.Protocol || reply.Session != request.Session ||
		!identifier.MatchString(reply.Device) || !identifier.MatchString(reply.ReaderID)) {
		err = ErrProtocol
	}
	if err != nil {
		c.Close()
		return nil, reply, err
	}
	return c, reply, nil
}

type helloRequest struct {
	Protocol string `json:"protocol"`
	Session  string `json:"session"`
	Input    bool   `json:"input,omitempty"`
	FPS      int    `json:"fps,omitempty"`
	ReaderID string `json:"readerId,omitempty"`
}

func (d Device) Attach(ctx context.Context, req realtime.DeviceRequest) (*realtime.Connection, error) {
	if !filepath.IsAbs(d.Path) || !identifier.MatchString(req.RunID) {
		return nil, ErrSocket
	}
	dir, err := os.Stat(filepath.Dir(d.Path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
		return nil, ErrSocket
	}
	st, err := os.Lstat(d.Path)
	if err != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm()&0077 != 0 {
		return nil, ErrSocket
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	fc, h, err := d.open(ctx, helloRequest{Protocol: FrameProtocol, Session: req.RunID, FPS: req.FPS, Input: req.Input})
	if err != nil {
		return nil, fmt.Errorf("frame handshake: %w", err)
	}
	if h.Format != pixelFormat || len(h.Operations) != 0 || h.PressKeys != nil || h.MaxTextChars != 0 {
		fc.Close()
		return nil, ErrProtocol
	}
	frames := &stream{channel: fc, run: req.RunID, reader: h.ReaderID}
	conn := &realtime.Connection{Frames: frames, ReaderID: h.ReaderID, Info: realtime.DeviceInfo{Name: h.Device, Frames: h.Protocol}}
	if req.Input {
		ic, reply, err := d.open(ctx, helloRequest{Protocol: InputProtocol, Session: req.RunID, ReaderID: h.ReaderID})
		if err != nil {
			fc.Close()
			return nil, fmt.Errorf("input handshake: %w", err)
		}
		if reply.ReaderID != h.ReaderID || reply.Device != h.Device || reply.Format != "" || len(reply.Operations) == 0 {
			fc.Close()
			ic.Close()
			return nil, ErrProtocol
		}
		conn.Info.Actions, conn.Info.Operations = reply.Protocol, reply.Operations
		if reply.PressKeys != nil || reply.MaxTextChars != 0 {
			conn.Info.Keyboard = &realtime.KeyboardScope{Keys: reply.PressKeys, MaxTextChars: reply.MaxTextChars}
		}
		conn.Input = &actions{channel: ic, run: req.RunID, reader: h.ReaderID, ops: reply.Operations, keyboard: conn.Info.Keyboard}
	}
	conn.Attachment = map[string]any{"readerId": h.ReaderID, "runId": req.RunID, "fps": req.FPS, "device": conn.Info}
	return conn, nil
}
