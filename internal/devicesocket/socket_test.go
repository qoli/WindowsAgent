package devicesocket

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func pipe(t *testing.T) (*channel, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	b.SetDeadline(time.Now().Add(3 * time.Second))
	return &channel{a, bufio.NewReaderSize(a, maxLine)}, b
}

func TestPairedHandshake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket mode bits")
	}
	dir, err := os.MkdirTemp("", "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for _, kind := range []string{"valid", "bad protocol", "different device", "different reader", "different session", "input unavailable"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(dir, "s")
			l, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			d := Device{path}
			req := realtime.DeviceRequest{RunID: "run", FPS: 15, Input: true}
			if err = os.Chmod(path, 0666); err != nil {
				t.Fatal(err)
			}
			if _, err = d.Attach(context.Background(), req); !errors.Is(err, ErrSocket) {
				t.Fatalf("shared socket: %v", err)
			}
			if err = os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				for _, protocol := range []string{FrameProtocol, InputProtocol} {
					c, err := l.Accept()
					if err != nil {
						done <- err
						return
					}
					defer c.Close()
					var q helloRequest
					if err = json.NewDecoder(c).Decode(&q); err != nil || q.Protocol != protocol || q.Session != "run" {
						done <- errors.New("incorrect handshake")
						return
					}
					h := hello{Protocol: protocol, Session: "run", ReaderID: "id", Device: "test"}
					if protocol == FrameProtocol {
						if !q.Input || q.FPS != 15 {
							done <- errors.New("missing mode")
							return
						}
						h.Format = pixelFormat
					} else {
						if q.ReaderID != "id" {
							done <- errors.New("wrong reader")
							return
						}
						h.Operations = []realtime.Operation{realtime.Drag}
						switch kind {
						case "bad protocol":
							h.Protocol = "input-action-v1"
						case "different device":
							h.Device = "other"
						case "different reader":
							h.ReaderID = "other"
						case "different session":
							h.Session = "other"
						case "input unavailable":
							h.Operations = nil
						}
					}
					if err = json.NewEncoder(c).Encode(h); err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
			c, err := d.Attach(context.Background(), req)
			if kind == "valid" {
				if err != nil || c.Info.Actions != InputProtocol || c.Info.Frames != FrameProtocol {
					t.Fatal(err)
				}
				if err = c.Close(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else if c != nil || !errors.Is(err, ErrProtocol) {
				t.Fatalf("handshake: %+v %v", c, err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFrameValidation(t *testing.T) {
	for _, kind := range []string{"valid", "bad digest", "wrong cursor", "stale", "future", "oversize", "resize", "old epoch", "short body", "new epoch"} {
		t.Run(kind, func(t *testing.T) {
			ch, peer := pipe(t)
			s := &stream{channel: ch, run: "run", reader: "reader", last: frameHeader{Sequence: 1, Epoch: 2, Width: 1, Height: 1}}
			go func() {
				defer peer.Close()
				var q map[string]uint64
				if json.NewDecoder(peer).Decode(&q) != nil || q["next"] != 2 {
					return
				}
				body := []byte{1, 2, 3, 0}
				h := frameHeader{Sequence: 2, Epoch: 2, Width: 1, Height: 1, CapturedNS: time.Now().UnixNano(), Digest: fmt.Sprintf("%x", sha256.Sum256(body))}
				switch kind {
				case "bad digest":
					h.Digest = strings.Repeat("0", 64)
				case "wrong cursor":
					h.Sequence--
				case "stale":
					h.CapturedNS = 1
				case "future":
					h.CapturedNS += int64(time.Hour)
				case "oversize":
					h.Epoch++
					h.Width = videocapture.MaxNativePixels + 1
				case "resize":
					h.Height++
				case "old epoch":
					h.Epoch--
				case "short body":
					body = body[:3]
				case "new epoch":
					h.Epoch++
				}
				json.NewEncoder(peer).Encode(h)
				peer.Write(body)
			}()
			h, err := s.Next(context.Background(), evidencereader.Options{Fresh: true, MaxAgeMS: 5000})
			if kind == "valid" || kind == "new epoch" {
				if err != nil || h.Sequence != 2 || h.CaptureStarted100ns <= h.After || len(h.Pixels) != 4 || h.Source.Monitor != "reader" {
					t.Fatal(h, err)
				}
			} else if err == nil || s.last.Sequence != 1 || h.Pixels != nil {
				t.Fatalf("invalid frame published: %+v", h)
			}
		})
	}
}

func TestFrameCancellation(t *testing.T) {
	ch, peer := pipe(t)
	s := &stream{channel: ch}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { bufio.NewReader(peer).ReadString('\n'); cancel() }()
	start := time.Now()
	if _, err := s.Next(ctx, evidencereader.Options{}); err == nil || time.Since(start) > time.Second {
		t.Fatalf("cancel: %v", err)
	}
}

func TestInputReceipt(t *testing.T) {
	var h evidencepull.Header
	h.RunID, h.ReaderID, h.Sequence, h.Source = "run", "reader", 3, &videocapture.Source{Epoch: 1}
	h.Width, h.Height, h.SHA256 = 900, 400, "guard"
	ref := realtime.FrameRef{Run: "run", Reader: "reader", Sequence: 3, Epoch: 1, Digest: h.SHA256}
	for _, test := range []struct {
		name, end string
		ok        bool
	}{
		{"success", `{"id":1,"state":"COMPLETED"}`, true},
		{"duplicate", `{"id":1,"id":1,"state":"COMPLETED"}`, false},
		{"alias", `{"id":1,"state":"FAILED","STATE":"COMPLETED"}`, false},
		{"unrelated", `{"id":2,"state":"COMPLETED"}`, false},
		{"cancel", `{"id":1,"state":"CANCELLED"}`, false},
		{"failure", `{"id":1,"state":"FAILED","code":"DISPLAY"}`, false},
		{"missing", "", false},
		{"overlong", strings.Repeat(" ", maxLine) + `{"id":1,"state":"COMPLETED"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ch, peer := pipe(t)
			a := actions{channel: ch, ops: []realtime.Operation{realtime.Drag}, run: "run", reader: "reader"}
			go func() {
				defer peer.Close()
				var q command
				if json.NewDecoder(peer).Decode(&q) != nil || len(q.Approach) < 3 || len(q.Drag) != 20 || q.ID != 1 || q.From == nil || q.To == nil || *q.To != [2]int{800, 0} {
					return
				}
				fmt.Fprintln(peer, `{"id":1,"state":"ACCEPTED"}`)
				if test.end != "" {
					fmt.Fprintln(peer, test.end)
				}
			}()
			n := 0
			first := realtime.FrameRef{Run: "run", Reader: "reader", Epoch: 1, Sequence: 2, Digest: "first"}
			a.pending = &preflight{frame: first, op: realtime.Drag, width: 900, height: 400, cursor: [2]int{400, 200}}
			c := realtime.Call{ID: "call", Protocol: realtime.ToolProtocol, Frame: first, Guard: ref, Op: realtime.Drag, To: realtime.Point{X: 800}, DurationMS: 310, SpringDrag: true}
			receipt, err := a.Dispatch(context.Background(), h, c, func(realtime.Submission) error { n++; return nil })
			if test.name == "cancel" && !errors.Is(err, ErrCancelled) {
				t.Fatal(err)
			}
			if n != 1 || (err == nil) != test.ok || (receipt.State == "COMPLETED") != test.ok {
				t.Fatalf("%v %v %d", receipt, err, n)
			}
		})
	}
}
