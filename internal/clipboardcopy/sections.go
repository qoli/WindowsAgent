package clipboardcopy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Projection is an opt-in continuation of a matched, bounded header.
// The caller cannot supply patterns, delimiters, or a clipboard value.
type Projection struct {
	line      *regexp.Regexp
	delimiter string
}

func CompileSections(pattern, delimiter string) (*Projection, error) {
	if pattern == "" && delimiter == "" {
		return nil, nil
	}
	if len(delimiter) > 32 || strings.TrimSpace(delimiter) == "" ||
		strings.ContainsAny(delimiter, "\r\n\x00") || !strings.HasSuffix(pattern, `\z`) {
		return nil, errors.New("copy sections require a delimiter and a full line pattern")
	}
	re, err := Compile(pattern)
	if err != nil || re.NumSubexp() != 1 {
		return nil, errors.New("invalid copy section line pattern")
	}
	return &Projection{line: re, delimiter: delimiter}, nil
}

func (p *Projection) project(fields []string, rest string) ([]any, string, error) {
	if !utf8.ValidString(rest) || strings.ContainsRune(rest, '\x00') {
		return nil, "", errors.New("invalid copied section text")
	}
	body := strings.ReplaceAll(rest, "\r\n", "\n")
	// Within a field, NUL and newline are forbidden. Use NUL between
	// fields and LF between groups, preserving even empty groups.
	key := strings.Builder{}
	key.WriteString(strings.Join(fields, "\x00"))
	key.WriteByte('\n')
	sections := make([]any, 0, 4)
	group := []any{}
	lines := 0
	for _, line := range strings.Split(body, "\n") {
		// Blank layout lines have no field value. Explicit group boundaries
		// are significant even when there are no fields between them.
		if line == "" {
			continue
		}
		if line == p.delimiter {
			if len(sections) >= 15 {
				return nil, "", errors.New("too many copied sections")
			}
			sections = append(sections, group)
			group = []any{}
			key.WriteByte('\n')
			continue
		}
		m := p.line.FindStringSubmatch(line)
		if m == nil || m[0] != line || m[1] == "" || utf8.RuneCountInString(m[1]) > 128 ||
			strings.ContainsRune(line, '\r') {
			return nil, "", errors.New("invalid copied section field")
		}
		lines++
		if lines > 48 {
			return nil, "", errors.New("too many copied section fields")
		}
		if len(group) != 0 {
			key.WriteByte(0)
		}
		group = append(group, m[1])
		key.WriteString(m[1])
	}
	if len(sections) == 0 || key.Len() > 4096 {
		return nil, "", errors.New("missing or oversized copied sections")
	}
	digest := sha256.Sum256([]byte(key.String()))
	return append(sections, group), hex.EncodeToString(digest[:]), nil
}
