package intent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"strings"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

type DisplayPolicy struct {
	Position [2]int `json:"preferredPosition"`
	MaxTags  int    `json:"maxTags"`
}

func (p *DisplayPolicy) UnmarshalJSON(raw []byte) error {
	var policy struct {
		Position []int `json:"preferredPosition"`
		MaxTags  *int  `json:"maxTags"`
	}
	if rulefs.DecodeJSON(raw, &policy) != nil || len(policy.Position) != 2 || policy.MaxTags == nil || *policy.MaxTags < 0 || *policy.MaxTags > 3 {
		return errors.New("invalid intent OSD policy")
	}
	for i, n := range policy.Position {
		if n < 0 || n > 1000 {
			return errors.New("invalid intent OSD coordinate")
		}
		p.Position[i] = n
	}
	p.MaxTags = *policy.MaxTags
	return nil
}

// The binding includes the entire reviewed policy, not just an executable
// name. A profile replacement cannot authorize sending old batches elsewhere.
func Policy(dir string) (Profiles, string, error) {
	ps, err := ReadProfiles(dir)
	if err != nil {
		return nil, "", codexremote.Code("invalid_intent_profile")
	}
	for _, p := range ps {
		if strings.TrimSpace(p.Prompt) == "" || utf8.RuneCountInString(p.Prompt) > 2000 || strings.ContainsRune(p.Prompt, 0) {
			return nil, "", codexremote.Code("invalid_intent_prompt")
		}
	}
	data, err := json.Marshal(ps)
	if err != nil {
		return nil, "", codexremote.Code("invalid_intent_profile")
	}
	return ps, hash(data), nil
}

func hash(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

func verifyFrames(dir string, b Batch) error {
	for _, f := range b.Frames {
		data, err := ruleinventory.Read(dir, "frames/"+f.ID+".jpg", MaxImage)
		if err != nil || len(data) != f.Bytes || hash(data) != f.SHA {
			return codexremote.Code("intent_frame_changed")
		}
		size, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || size.Width != f.Width || size.Height != f.Height {
			return codexremote.Code("intent_frame_size")
		}
	}
	return nil
}

// The only Remote input is this string. A path names the exact immutable
// snapshot, never the current display or a path relative to the Desktop host.
func prompt(dir string, b Batch, p Profile, steer bool) (string, error) {
	if b.State != "ready" || len(b.Frames) == 0 || p.Route != b.Route || p.Executable != b.Rule.ID || !p.Enabled || !validID(b.ID) || !validPCDir(dir) {
		return "", codexremote.Code("invalid_intent_input")
	}
	// Remote only wakes the Harness. The receipt binds the ordered frame
	// manifest, so paths, profile text and image metadata stay off the turn.
	for _, f := range b.Frames {
		if !validID(f.ID) || !ruleinventory.ValidHash(f.SHA) {
			return "", codexremote.Code("invalid_intent_input")
		}
	}
	text := fmt.Sprintf("[F9 %s] $use-windows-intent-f9", b.ID)
	if steer {
		text += " · steer"
	}
	return text, nil
}

func frameDigest(b Batch) string {
	frames, _ := json.Marshal(b.Frames)
	return hash(append([]byte(b.Rule.ID+"\x00"), frames...))
}

func validPCDir(dir string) bool {
	if len(dir) < 4 || dir[1:3] != `:\` || !strings.HasSuffix(dir, `\WindowsIntent\F9`) || !((dir[0] >= 'A' && dir[0] <= 'Z') || (dir[0] >= 'a' && dir[0] <= 'z')) {
		return false
	}
	for _, s := range strings.Split(dir[3:], `\`) {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/:*?\"<>|\n\r\x00") {
			return false
		}
	}
	return true
}
