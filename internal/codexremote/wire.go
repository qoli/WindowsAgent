// Package codexremote connects one explicitly paired controller to one loaded
// Codex Desktop conversation. It does not expose arbitrary RPCs or approvals.
// See tools/windows_intent/NOTICE-remote.txt for v3 format attribution.
package codexremote

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const (
	packetTarget = 100 << 10
	frameLimit   = 150 << 10
	messageLimit = 64 << 20
	requestLimit = 256 << 10
	rpcTimeout   = 8 * time.Second
	clientName   = "WindowsAgent"
)

// Code never contains server text, URLs, credentials, paths or message bodies.
type Code string

func (c Code) Error() string { return string(c) }
func ErrorCode(err error) string {
	var c Code
	if errors.As(err, &c) {
		return string(c)
	}
	return "remote_internal_error"
}

var ValidUUID = regexp.MustCompile(`^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`).MatchString
var validHost = regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString

func NewID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic("random source unavailable")
	}
	id[6] = id[6]&15 | 0x40
	id[8] = id[8]&63 | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func identifier(v string, limit int) bool {
	return v != "" && len(v) <= limit && strings.TrimSpace(v) == v && strings.IndexFunc(v, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func decode(data []byte, value any) error {
	if !utf8.Valid(data) || strictjson.Validate(data) != nil || json.Unmarshal(data, value) != nil {
		return Code("invalid_remote_json")
	}
	return nil
}

type address struct {
	Client   string `json:"client_id"`
	Env      string `json:"env_id"`
	Stream   string `json:"stream_id"`
	Sequence uint64 `json:"seq_id"`
}

type envelope struct {
	address
	Type    string          `json:"type"`
	Skip    *bool           `json:"skip_history,omitempty"`
	Message json.RawMessage `json:"message,omitempty"`
	Part    *int            `json:"segment_id,omitempty"`
	Count   int             `json:"segment_count,omitempty"`
	Size    int             `json:"message_size_bytes,omitempty"`
	Data    string          `json:"message_chunk_base64,omitempty"`
}

type assembly struct {
	parts                 [][]byte
	size, received, bytes int
	expires               time.Time
}

// Only one writer sends requests. The reader owns all reassembly state.
type stream struct {
	peer      address
	out, last uint64
	started   bool
	partial   map[uint64]*assembly
	buffered  int
}

func newStream(client, env string) *stream {
	return &stream{peer: address{Client: client, Env: env, Stream: NewID()}, partial: map[uint64]*assembly{}}
}

func (s *stream) packets(msg []byte) ([][]byte, error) {
	if s.out == ^uint64(0) || len(msg) >= requestLimit {
		return nil, Code("rpc_request_too_large")
	}
	s.out++
	addr := s.peer
	addr.Sequence = s.out
	if msg == nil {
		raw, err := json.Marshal(envelope{address: addr, Type: "client_closed"})
		return [][]byte{raw}, err
	}
	p := envelope{address: addr, Type: "client_message", Skip: new(bool), Message: msg}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, Code("invalid_rpc_message")
	}
	if len(raw) <= packetTarget {
		return [][]byte{raw}, nil
	}
	p.Type, p.Message, p.Size = "client_message_chunk", nil, len(msg)
	p.Count = max(2, (len(msg)+packetTarget-1)/packetTarget)
	size := (len(msg) + p.Count - 1) / p.Count
	result := make([][]byte, 0, p.Count)
	for i := 0; i < p.Count; i++ {
		p.Part = &i
		p.Data = base64.StdEncoding.EncodeToString(msg[i*size : min(len(msg), (i+1)*size)])
		raw, err = json.Marshal(p)
		if err != nil || len(raw) > frameLimit {
			return nil, Code("remote_frame_too_large")
		}
		result = append(result, raw)
	}
	return result, nil
}

func (s *stream) fragment(p envelope, now time.Time) ([]byte, error) {
	if p.Count < 2 || p.Count > (messageLimit+packetTarget-1)/packetTarget || p.Part == nil || *p.Part < 0 || *p.Part >= p.Count || p.Size < p.Count || p.Size > messageLimit {
		return nil, Code("invalid_remote_fragment")
	}
	chunk, err := base64.StdEncoding.Strict().DecodeString(p.Data)
	if err != nil || len(chunk) == 0 || len(chunk) > p.Size || strings.ContainsAny(p.Data, "\r\n") {
		return nil, Code("invalid_remote_fragment")
	}
	a := s.partial[p.Sequence]
	if a == nil {
		if len(s.partial) >= 8 {
			return nil, Code("too_many_remote_assemblies")
		}
		a = &assembly{parts: make([][]byte, p.Count), size: p.Size, expires: now.Add(15 * time.Second)}
		s.partial[p.Sequence] = a
	}
	if len(a.parts) != p.Count || a.size != p.Size {
		return nil, Code("remote_fragment_conflict")
	}
	if old := a.parts[*p.Part]; old != nil {
		if !bytes.Equal(old, chunk) {
			return nil, Code("remote_fragment_conflict")
		}
		return nil, nil
	}
	if s.buffered+len(chunk) > messageLimit || a.bytes+len(chunk) > p.Size {
		return nil, Code("remote_buffer_limit")
	}
	a.parts[*p.Part] = chunk
	a.bytes += len(chunk)
	s.buffered += len(chunk)
	a.received++
	if a.received < p.Count {
		return nil, nil
	}
	if a.bytes != a.size {
		return nil, Code("remote_fragment_size_mismatch")
	}
	delete(s.partial, p.Sequence)
	s.buffered -= p.Size
	return bytes.Join(a.parts, nil), nil
}

func (s *stream) receive(raw []byte, now time.Time) ([]byte, error) {
	for _, a := range s.partial {
		if !now.Before(a.expires) {
			return nil, Code("remote_fragment_timeout")
		}
	}
	if len(raw) > frameLimit {
		return nil, Code("remote_frame_too_large")
	}
	var p envelope
	if err := decode(raw, &p); err != nil {
		return nil, err
	}
	switch p.Type {
	case "ack", "pong":
		return nil, nil
	case "server_message", "server_message_chunk":
	default:
		return nil, Code("unexpected_remote_event")
	}
	if p.Client != s.peer.Client || p.Env != s.peer.Env {
		return nil, Code("remote_host_mismatch")
	}
	if !identifier(p.Stream, 128) {
		return nil, Code("invalid_remote_stream")
	}
	if p.Stream != s.peer.Stream {
		return nil, nil
	}
	// Sequence zero is valid. Absence or null is not.
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields["seq_id"]) == 0 || bytes.Equal(fields["seq_id"], []byte("null")) {
		return nil, Code("invalid_remote_sequence")
	}
	if s.started && p.Sequence <= s.last {
		return nil, nil
	}
	msg := []byte(p.Message)
	if p.Type == "server_message_chunk" {
		var err error
		msg, err = s.fragment(p, now)
		if err != nil || msg == nil {
			return nil, err
		}
	} else if s.partial[p.Sequence] != nil {
		return nil, Code("remote_fragment_conflict")
	}
	if s.started && p.Sequence != s.last+1 {
		return nil, Code("remote_sequence_gap")
	}
	for n := range s.partial {
		if n < p.Sequence {
			return nil, Code("remote_sequence_gap")
		}
	}
	if len(msg) == 0 || msg[0] != '{' {
		return nil, Code("invalid_rpc_message")
	}
	s.started, s.last = true, p.Sequence
	return msg, nil
}
