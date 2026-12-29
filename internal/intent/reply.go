package intent

import (
	"path"
	"regexp"
	"strings"

	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/osdxml"
)

var (
	marker       = regexp.MustCompile(`(?s)<!--\s*F9OSD\s+(<overlay\b.*?</overlay>)\s*-->\s*$`)
	progress     = regexp.MustCompile(`^F9\s*[|｜]\s*`)
	conclusion   = regexp.MustCompile(`^F9完畢\s*[|｜]\s*`)
	unreadable   = regexp.MustCompile(`^F9讀圖失敗\s*[|｜]`)
	markdownLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

func taggedScene(text string, policy DisplayPolicy, geometry bool) (osdxml.Layout, bool) {
	if len(text) > 24000 || strings.Count(text, "F9OSD") != 1 {
		return osdxml.Layout{}, false
	}
	m := marker.FindStringSubmatch(text)
	if m == nil {
		return osdxml.Layout{}, false
	}
	layout, err := osdxml.Parse([]byte(m[1]))
	if err != nil || layout.Summary == "" {
		return osdxml.Layout{}, false
	}
	if !geometry {
		layout.Tags = nil
		layout.Position = policy.Position[:]
	} else {
		layout.Tags = layout.Tags[:min(len(layout.Tags), policy.MaxTags)]
	}
	return layout, true
}

func scene(text string, policy DisplayPolicy, geometry bool) (osdxml.Layout, bool) {
	if len(text) > 24000 {
		return osdxml.Layout{}, false
	}
	if geometry {
		if layout, ok := taggedScene(text, policy, true); ok {
			return layout, true
		}
	}
	// Never show truncated control data.
	visible, _, _ := strings.Cut(text, "<")
	visible, _, _ = strings.Cut(visible, "F9OSD")
	visible = progress.ReplaceAllString(conclusion.ReplaceAllString(visible, ""), "")
	visible = markdownLink.ReplaceAllString(visible, "$1")
	visible = strings.NewReplacer("**", "", "`", "").Replace(visible)
	visible = strings.Join(strings.Fields(strings.TrimLeft(visible, "# -*\n")), " ")
	if r := []rune(visible); len(r) > 110 {
		visible = string(r[:109]) + "…"
	}
	layout := osdxml.Layout{Summary: visible, Position: policy.Position[:]}
	return layout, layout.Valid()
}

type update struct {
	stage, reason string
	layout        osdxml.Layout
	reference     *Frame
}

func message(stage, summary string, p Profile) update {
	return update{stage: stage, layout: osdxml.Layout{Summary: summary, Position: p.OSD.Position[:]}}
}
func interrupted(reason string, p Profile) update {
	u := message("interrupted", "本次回答未完成，請查看原對話。", p)
	u.reason = reason
	return u
}

func (r receipt) match(i codexremote.Item) (bool, error) {
	if i.Type != "userMessage" || i.ClientID != r.ClientID {
		return false, nil
	}
	if hash([]byte(i.Text)) != r.Digest {
		return false, codexremote.Code("codex_input_changed")
	}
	return true, nil
}

// Work from the exact client message, not merely the enclosing turn. In a
// long turn only a proven overlap with the previous page permits continuation.
// The Desktop chooses its own directory. File names are random frame IDs.
func (r *receipt) extract(items []codexremote.Item, done bool, b Batch, p Profile, refs []Frame) (update, error) {
	start := -1
	for i, item := range items {
		match, err := r.match(item)
		if err != nil {
			return update{}, err
		}
		if match {
			if start >= 0 {
				return update{}, codexremote.Code("duplicate_codex_submission")
			}
			start = i + 1
		}
	}
	seen := r.Viewed
	view := r.View
	if start >= 0 {
		seen = 0
		view = ""
	} else if r.Anchor != "" {
		for i, item := range items {
			if item.ID == r.Anchor {
				// Revisit the last item: an in-progress agentMessage can grow
				// without changing its ID.
				start = i + 1
				if item.Type == "agentMessage" {
					start = i
				}
				break
			}
		}
	}
	if start < 0 {
		if done {
			return interrupted("input_unconfirmed", p), nil
		}
		return update{}, nil
	}
	var u update
	for _, i := range items[start:] {
		switch i.Type {
		case "userMessage", "boundary":
			return interrupted("redirected", p), nil
		case "imageView":
			name := path.Base(strings.ReplaceAll(i.Path, `\`, "/"))
			if seen < len(b.Frames) && name == b.Frames[seen].ID+".jpg" {
				seen++
			}
			view = ""
			if strings.HasSuffix(name, ".jpg") && validID(strings.TrimSuffix(name, ".jpg")) {
				view = name
			}
		case "agentMessage":
			text := strings.TrimSpace(i.Text)
			partial := i.Phase == "commentary"
			final := i.Phase == "final_answer" && done
			if text == "" || (!partial && !final) {
				continue
			}
			if unreadable.MatchString(text) {
				return update{stage: "interrupted", reason: "image_read_failed", layout: osdxml.Layout{Summary: "Codex 無法讀取本批畫面，請查看原對話。", Position: p.OSD.Position[:]}}, nil
			}
			if seen != len(b.Frames) {
				continue
			}
			complete := partial && conclusion.MatchString(text)
			if partial && !complete && !progress.MatchString(text) {
				continue
			}
			var ref *Frame
			for k := range refs {
				if view == refs[k].ID+".jpg" {
					ref = &refs[k]
				}
			}
			verified := view == b.Frames[len(b.Frames)-1].ID+".jpg" || ref != nil
			// A steered turn can include another task's private details in
			// its final text. Only the explicit valid F9 scene may leave it.
			var layout osdxml.Layout
			var ok bool
			if complete || (final && r.Expected != "") {
				layout, ok = taggedScene(text, p.OSD, verified)
			} else {
				layout, ok = scene(text, p.OSD, verified)
			}
			if !ok {
				continue
			}
			stage := "partial"
			if complete || final {
				stage = "final"
			} else if len(layout.Tags) > 0 || marker.MatchString(text) {
				stage = "live"
			}
			u = update{stage: stage, layout: layout, reference: ref}
			if stage == "final" {
				r.Viewed, r.View = seen, view
				return u, nil
			}
		}
	}
	newlyViewed := seen == len(b.Frames) && r.Viewed != seen
	r.Viewed, r.View = seen, view
	r.Anchor = ""
	if len(items) > 0 && len(items[len(items)-1].ID) <= 256 {
		r.Anchor = items[len(items)-1].ID
	}
	if done {
		return interrupted("no_answer", p), nil
	}
	if u.stage == "" && newlyViewed {
		return message("viewing", "Codex 已開啟畫面，正在判斷重點。", p), nil
	}
	return u, nil
}
