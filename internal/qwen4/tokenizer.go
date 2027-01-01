// Package qwen4 runs image-conditioned inference with native or external
// engines. The caller interprets replies, authorizes input and assesses success.
package qwen4

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxPromptBytes     = 8192
	maxIPCOutputTokens = 256 // Standalone JSON API.
	// RemainingContext lets the native worker use the entire available window.
	RemainingContext = -1
	contextReserve   = 8
	endText          = 248044
	startMessage     = 248045
	endMessage       = 248046
	startVision      = 248053
	endVision        = 248054
	imagePad         = 248056
	startThink       = 248068
	endThink         = 248069
	// The ordinary byte ranks are shared by the vision checkpoint and
	// the language pack. Never silently run a different tokenizer.
	ranksDigest = "8dde380a6405e935f5de16a99eb61c824f3f814dd1ed298784c72babb7a03cdd"
	pattern     = `(?i:'s|'t|'re|'ve|'m|'ll|'d)|[^\r\n\p{L}\p{N}]?[\p{L}\p{M}]+|\p{N}| ?[^\s\p{L}\p{M}\p{N}]+[\r\n]*|\s*[\r\n]+|\s+(?!\S)|\s+`
)

// RE2 has no negative lookahead. Match whitespace runs last, then return
// their final space to the next token if it precedes a non-space.
var pretoken = regexp.MustCompile(`^(?:(?i:'s|'t|'re|'ve|'m|'ll|'d)|[^\r\n\p{L}\p{N}]?[\p{L}\p{M}]+|\p{N}| ?[^\x09-\x0d\x{85}\p{Z}\p{L}\p{M}\p{N}]+[\r\n]*|[\x09-\x0d\x{85}\p{Z}]*[\r\n]+|([\x09-\x0d\x{85}\p{Z}]+))`)

type tokenizer struct {
	ranks          map[string]int
	bytes          []string
	special        []string
	prefix, suffix []int
	reasoning      bool
}

func loadTokenizer(data []byte, special []string, patches int, effort string) (*tokenizer, error) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if fmt.Sprintf("%x", sha256.Sum256(data)) != ranksDigest {
		return nil, errors.New("unsupported Qwen4 vocabulary")
	}
	t := &tokenizer{ranks: make(map[string]int, endText), bytes: make([]string, 0, endText), special: special}
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		token, id, ok := strings.Cut(s.Text(), " ")
		b, err := base64.StdEncoding.DecodeString(token)
		if !ok || err != nil || len(b) == 0 || strconv.Itoa(len(t.bytes)) != id {
			return nil, errors.New("bad Qwen4 rank")
		}
		t.ranks[string(b)] = len(t.bytes)
		t.bytes = append(t.bytes, string(b))
	}
	if s.Err() != nil || len(t.ranks) != endText {
		return nil, errors.New("incomplete Qwen4 ranks")
	}
	t.reasoning = effort == "low"
	t.prefix = t.encode([]int{startMessage}, "system\nReasoning effort is set to "+effort+".")
	t.prefix = t.encode(append(t.prefix, endMessage), "\n")
	t.prefix = t.encode(append(t.prefix, startMessage), "user\n")
	t.prefix = append(t.prefix, startVision)
	for range patches {
		t.prefix = append(t.prefix, imagePad)
	}
	t.prefix = append(t.prefix, endVision)
	t.suffix = t.encode([]int{endMessage}, "\n")
	t.suffix = t.encode(append(t.suffix, startMessage), "assistant\n")
	t.suffix = append(t.suffix, startThink)
	if !t.reasoning {
		t.suffix = append(t.suffix, endThink)
	}
	return t, nil
}

func (t *tokenizer) validatePrompt(text string, limit int) error {
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\x00") || (limit < 1 && limit != RemainingContext) {
		return errors.New("invalid prompt or output budget")
	}
	if strings.Contains(text, "<|") || strings.Contains(text, "|>") {
		return errors.New("special token in prompt")
	}
	for _, tag := range t.special {
		if strings.Contains(text, tag) {
			return errors.New("special token in prompt")
		}
	}
	return nil
}

func (t *tokenizer) prompt(text string, limit int) ([]int, error) {
	if err := t.validatePrompt(text, limit); err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(t.prefix)+len(text)+1+len(t.suffix))
	ids = t.encode(append(ids, t.prefix...), "\n"+text)
	return append(ids, t.suffix...), nil
}

// DecisionPrompt separates the append-only text from this frame's evidence.
// The caller supplies the boundary, never a delimiter parsed from model text.
type DecisionPrompt struct {
	System     string
	Prefix     string
	Current    string
	AfterImage string
}

func (p DecisionPrompt) String() string {
	if p.System != "" {
		return "[System]\n" + p.System + "\n\n[User]\n" + p.Prefix + p.Current + "\n[Image]" + p.AfterImage
	}
	return p.Prefix + p.Current + p.AfterImage
}

func (t *tokenizer) decision(p DecisionPrompt, limit int) ([]int, int, error) {
	if !strings.HasSuffix(p.Prefix, "\n") || strings.TrimSpace(p.Prefix) == "" || strings.TrimSpace(p.Current) == "" {
		return nil, 0, ErrPrompt
	}
	if err := t.validatePrompt(p.String(), limit); err != nil {
		return nil, 0, err
	}
	start := slices.Index(t.prefix, startVision)
	if start < 0 {
		return nil, 0, ErrPrompt
	}
	ids := make([]int, 0, len(t.prefix)+len(p.Prefix)+len(p.Current)+len(t.suffix)+2)
	header := t.prefix[:start]
	if p.System != "" {
		i := slices.Index(header, endMessage)
		if i < 0 {
			return nil, 0, ErrPrompt
		}
		ids = append(ids, header[:i]...)
		ids = t.encode(ids, "\n"+p.System)
		header = header[i:]
	}
	ids = t.encode(append(ids, header...), "\n"+p.Prefix)
	pin := len(ids)
	ids = t.encode(ids, p.Current+"\n")
	ids = append(ids, t.prefix[start:]...)
	ids = t.encode(ids, p.AfterImage)
	return append(ids, t.suffix...), pin, nil
}

func (t *tokenizer) encode(dst []int, text string) []int {
	for len(text) > 0 {
		m := pretoken.FindStringSubmatchIndex(text)
		n := m[1]
		if m[2] >= 0 && n < len(text) {
			_, size := utf8.DecodeLastRuneInString(text[:n])
			if n > size {
				n -= size
			}
		}
		dst = t.merge(dst, text[:n])
		text = text[n:]
	}
	return dst
}

// Byte pair encoding. Adjacent pair
// ranks change only at the two edges of a merge. Resolve ties left first.
func (t *tokenizer) merge(dst []int, piece string) []int {
	if id, ok := t.ranks[piece]; ok {
		return append(dst, id)
	}
	const absent = endText
	type part struct{ pos, rank int }
	parts := make([]part, len(piece)+1)
	rank := func(i int) int {
		if i+2 >= len(parts) {
			return absent
		}
		id, ok := t.ranks[piece[parts[i].pos:parts[i+2].pos]]
		if !ok {
			return absent
		}
		return id
	}
	for i := len(parts) - 1; i >= 0; i-- {
		parts[i].pos = i
		parts[i].rank = rank(i)
	}
	for {
		best, at := absent, -1
		for i := 0; i+2 < len(parts); i++ {
			if parts[i].rank < best {
				best, at = parts[i].rank, i
			}
		}
		if at < 0 {
			break
		}
		parts = append(parts[:at+1], parts[at+2:]...)
		parts[at].rank = rank(at)
		if at > 0 {
			parts[at-1].rank = rank(at - 1)
		}
	}
	for i := 0; i+1 < len(parts); i++ {
		dst = append(dst, t.ranks[piece[parts[i].pos:parts[i+1].pos]])
	}
	return dst
}

func (t *tokenizer) decode(ids []int) (string, error) {
	var b strings.Builder
	for i, id := range ids {
		if i == len(ids)-1 && (id == endMessage || id == endText) {
			break
		}
		if id < 0 || id >= len(t.bytes) {
			return "", errors.New("unexpected Qwen4 control or output token")
		}
		b.WriteString(t.bytes[id])
	}
	if !utf8.ValidString(b.String()) {
		return "", errors.New("invalid Qwen4 output encoding")
	}
	return b.String(), nil
}
