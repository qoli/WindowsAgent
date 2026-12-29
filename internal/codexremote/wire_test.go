package codexremote

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
func serverPacket(t *testing.T, packet []byte) []byte {
	t.Helper()
	if len(packet) > frameLimit {
		t.Fatal("overlong packet")
	}
	var p envelope
	if err := decode(packet, &p); err != nil {
		t.Fatal(err)
	}
	if p.Skip == nil || *p.Skip {
		t.Fatal("not in history")
	}
	p.Type = strings.Replace(p.Type, "client_", "server_", 1)
	return mustJSON(p)
}

func TestRelayUTF8FragmentsAndOrdering(t *testing.T) {
	s := newStream("client", "desktop")
	now := time.Now()
	for i, length := range []int{22, packetTarget / 3, 78000} {
		raw := mustJSON(map[string]any{"id": i, "text": strings.Repeat("圖", length)})
		packets, err := s.packets(raw)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 && len(packets) == 1 {
			t.Fatal("expected chunks")
		}
		for n := len(packets) - 1; n >= 0; n-- {
			p := serverPacket(t, packets[n])
			for repeat := 0; repeat < 2; repeat++ {
				got, err := s.receive(p, now)
				if err != nil {
					t.Fatal(err)
				}
				if n == 0 && repeat == 0 {
					if !bytes.Equal(got, raw) {
						t.Fatal("incorrect reconstruction")
					}
				} else if got != nil {
					t.Fatal("duplicate or partial message")
				}
			}
		}
		if len(s.partial) > 0 || s.buffered != 0 || s.last != uint64(i+1) {
			t.Fatal("sequence or memory leak")
		}
	}
	if _, err := s.packets(make([]byte, requestLimit)); err != Code("rpc_request_too_large") {
		t.Fatal(err)
	}
}

func TestRelayWrongPeerGapStaleAndConflicts(t *testing.T) {
	s := newStream("client", "desktop")
	now := time.Now()
	p := envelope{address: s.peer, Type: "server_message", Message: json.RawMessage(`{"id":3}`)}
	read := func(packet envelope, want Code) {
		t.Helper()
		got, err := s.receive(mustJSON(packet), now)
		if want == "" && (got != nil || err != nil) {
			t.Fatalf("expected ignored frame, got %s %v", got, err)
		}
		if want != "" && err != want {
			t.Fatalf("want %s got %v", want, err)
		}
	}
	a := p
	a.Env = "other"
	read(a, "remote_host_mismatch")
	a = p
	a.Stream = NewID()
	read(a, "")
	if got, err := s.receive(mustJSON(p), now); got == nil || err != nil {
		t.Fatal(err)
	}
	p.Sequence = 2
	read(p, "remote_sequence_gap")
	p.Sequence = 1
	p.Message = nil
	p.Type = "server_message_chunk"
	n := 0
	p.Part = &n
	p.Size, p.Count, p.Data = 10, 2, base64.StdEncoding.EncodeToString([]byte("abc"))
	read(p, "")
	a = p
	a.Data = base64.StdEncoding.EncodeToString([]byte("xyz"))
	read(a, "remote_fragment_conflict")
	a = p
	a.Part = nil
	read(a, "invalid_remote_fragment")
	a = p
	a.Count = 1
	read(a, "invalid_remote_fragment")
	a = p
	a.Size = messageLimit + 1
	read(a, "invalid_remote_fragment")
	now = now.Add(16 * time.Second)
	read(p, "remote_fragment_timeout")
	if _, err := newStream("c", "d").receive([]byte(`{"type":"ack","type":"pong"}`), now); err == nil {
		t.Fatal("duplicate key")
	}
}
