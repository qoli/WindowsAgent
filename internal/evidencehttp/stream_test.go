package evidencehttp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func readPacket(t *testing.T, in io.Reader, id string) evidencestream.Packet {
	t.Helper()
	var size uint32
	if err := binary.Read(in, binary.BigEndian, &size); err != nil || size == 0 || size > 256<<10 {
		t.Fatal("invalid packet boundary", size, err)
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(in, data); err != nil {
		t.Fatal(err)
	}
	var header struct {
		evidencestream.Packet
		Bytes  int    `json:"bytes"`
		SHA256 string `json:"sha256"`
	}
	if err := json.Unmarshal(data, &header); err != nil || header.RunID != id || header.Bytes < 0 || header.Bytes > 4*videocapture.MaxNativePixels {
		t.Fatal("invalid packet metadata", err)
	}
	if header.Kind == "frame" {
		if header.Bytes != header.Width*header.Height*4 || header.PixelFormat != videocapture.PixelFormatBGRX32BottomUp {
			t.Fatal("unexpected frame layout")
		}
		header.Pixels = make([]byte, header.Bytes)
		if _, err := io.ReadFull(in, header.Pixels); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(header.Pixels)
		if hex.EncodeToString(sum[:]) != header.SHA256 {
			t.Fatal("pixel digest mismatch")
		}
	} else if header.Bytes != 0 || header.Kind != "gap" && header.Kind != "end" {
		t.Fatal("invalid non-frame packet")
	}
	return header.Packet
}

func TestStreamHistoryAndRunIdentity(t *testing.T) {
	control := newFakeRunControl()
	server, err := New(openStore(t), fakeDecoder{}, testToken, time.Minute, control)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	request := func(path string) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/evidence/runs/evr_test/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != streamType {
			resp.Body.Close()
			t.Fatal(resp.Status)
		}
		return resp
	}
	live := request("stream?fps=10")
	defer live.Body.Close()
	at := time.Now().UTC().Truncate(time.Second)
	tick := videocapture.Tick{FPS: 10, At: at, Live: true, History: true}
	frame := &videocapture.Frame{Sequence: 5, Source: &videocapture.Source{Width: 2, Height: 1}, ObservedAt: at, Width: 1, Height: 1, Pixels: []byte{1, 2, 3, 4}, NativePixels: []byte{9, 8, 7, 6, 5, 4, 3, 2}, PixelFormat: videocapture.PixelFormatBGRX32BottomUp}
	control.hub.Publish(tick, videocapture.Sample{Frame: frame})
	p := readPacket(t, live.Body, "evr_test")
	if !bytes.Equal(p.Pixels, frame.NativePixels) || p.Sequence != 5 {
		t.Fatal("live lost native pixels")
	}
	control.hub.Close()
	if readPacket(t, live.Body, "evr_test").Kind != "end" {
		t.Fatal("missing end")
	}
	history := request("history")
	defer history.Body.Close()
	prev := readPacket(t, history.Body, "evr_test")
	if prev.Sequence != p.Sequence || !bytes.Equal(prev.Pixels, frame.Pixels) || readPacket(t, history.Body, "evr_test").Kind != "end" {
		t.Fatal("bounded history mismatch")
	}
}

func TestReadBoundariesAndBarrier(t *testing.T) {
	control := newFakeRunControl()
	end := time.Now().Add(time.Minute)
	control.runs["evr_test"] = evidence.RunStatus{RunID: "evr_test", State: evidence.RunRecording, EndsAt: &end}
	s, _ := New(openStore(t), fakeDecoder{}, testToken, time.Minute, control)
	s.counter = func() (int64, error) { return 1234, nil }
	for _, tc := range []struct {
		path   string
		auth   string
		status int
	}{
		{"evr_test/stream?fps=5", "", 401}, {"evr_test/history", testToken, 401}, {"evr_test/barrier", "", 401},
		{"missing/stream?fps=5", "Bearer " + testToken, 404}, {"missing/history", "Bearer " + testToken, 404},
		{"evr_test/stream", "Bearer " + testToken, 400}, {"evr_test/stream?fps=31", "Bearer " + testToken, 400},
		{"evr_test/stream?fps=2&fps=2", "Bearer " + testToken, 400}, {"evr_test/stream?fps=3&format=jpeg", "Bearer " + testToken, 400},
		{"evr_test/history", "Bearer " + testToken, 409}, {"evr_test/history?fps=1", "Bearer " + testToken, 400},
		{"evr_test/barrier", "Bearer " + testToken, 200},
	} {
		req := httptest.NewRequest("GET", "/v1/evidence/runs/"+tc.path, nil)
		req.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != tc.status || w.Code == 200 && !strings.Contains(w.Body.String(), `"after100ns":1234`) {
			t.Fatal(tc.path, w.Code, w.Body.String())
		}
	}
}

func TestRunRateWireOptions(t *testing.T) {
	c := newFakeRunControl()
	s, _ := New(openStore(t), fakeDecoder{}, testToken, time.Minute, c)
	for _, bad := range []string{"null", `{"recordingFps":null}`, `{"recordingFps":1.5}`, `{"recordingFps":1,"recordingFps":2}`, `{"recordingFPS":2}`, `{"historyFps":-1}`, `{"eventSyncHz":15}`, `{"historySeconds":"4"}`} {
		req := httptest.NewRequest("POST", "/v1/evidence/runs", strings.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+testToken)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != 400 {
			t.Fatal(bad, w.Code)
		}
	}
	req := httptest.NewRequest("POST", "/v1/evidence/runs", strings.NewReader(`{"recordingFps":8,"historyFps":15,"historySeconds":10}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != 202 || *c.request.RecordingFPS != 8 || *c.request.HistoryFPS != 15 || *c.request.HistorySeconds != 10 {
		t.Fatal(w.Code, c.request)
	}
}
