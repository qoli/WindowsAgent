//go:build windows && amd64

package intent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/screenosd"
)

const overlayStyles = screenosd.Styles
const markLife = 12 * time.Second

type presentation struct {
	Stage           string `json:"stage,omitempty"`
	Sequence        uint32 `json:"sequence,omitempty"`
	Batch           string `json:"batch,omitempty"`
	Phase           string `json:"phase"`
	Marks           int    `json:"marks"`
	Requested       int    `json:"requested"`
	Boxes           int    `json:"boxes"`
	Arrows          int    `json:"arrows"`
	ReferenceLabels int    `json:"referenceLabels"`
	X               int    `json:"x,omitempty"`
	Y               int    `json:"y,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type overlay struct {
	answer                      Answer
	screen                      image.Point
	marks                       []bool
	note                        string
	card                        image.Rectangle
	painted                     bool
	until, markUntil, nextCheck time.Time
	targets                     *screenosd.Targets
	check                       chan inspection
}

type inspection struct {
	targets *screenosd.Targets
	marks   []bool
	reason  string
	hide    bool
}

func loadReference(dir string, f Frame, followup bool) (image.Image, error) {
	name := "frames/" + f.ID + ".jpg"
	if followup {
		name = "reference.jpg"
	}
	data, err := ruleinventory.Read(dir, name, MaxImage)
	if err != nil || len(data) != f.Bytes || fmt.Sprintf("%x", sha256.Sum256(data)) != f.SHA {
		return nil, errors.New("reference_changed")
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width != f.Width || size.Height != f.Height {
		return nil, errors.New("reference_size")
	}
	return jpeg.Decode(bytes.NewReader(data))
}

// Only a deliberate change to the binding invalidates a task. Do not look
// up a new Rule, window, PID or executable after the initial capture.
func (n *native) stillSelected(item Notice) bool {
	ps, err := ReadProfiles(n.dir)
	return err == nil && ps.contains(item.press.Profile)
}

// No HWND or GDI work on the WGC thread. An unsuccessful local check can
// only remove marks. It cannot add a mark after it has disappeared.
func (n *native) inspect(ctx context.Context, item Notice, a Answer, targets *screenosd.Targets) inspection {
	if !n.stillSelected(item) {
		return inspection{hide: true, reason: "context_changed"}
	}
	if len(a.Tags) == 0 {
		return inspection{}
	}
	if targets == nil {
		f := item.frame
		if a.Reference != nil {
			f = *a.Reference
		}
		original, err := loadReference(n.dir, f, a.Reference != nil)
		if a.Reference != nil {
			if e := sharingRetry(func() error { return os.Remove(filepath.Join(n.dir, "reference.jpg")) }, true); e != nil && !errors.Is(e, os.ErrNotExist) {
				log.Print("osd_reference_cleanup_failed")
			}
		}
		if err != nil {
			return inspection{reason: "reference_failed"}
		}
		targets = screenosd.PlanTargets(a.Tags, original)
		if targets == nil {
			return inspection{reason: "unsupported_viewport"}
		}
	}
	live, err := n.CaptureRegion(ctx, targets.Request())
	if err != nil {
		return inspection{reason: "region_unavailable"}
	}
	if !n.stillSelected(item) {
		return inspection{hide: true, reason: "context_changed"}
	}
	marks := targets.Match(live)
	if marks == nil {
		return inspection{reason: "region_mismatch"}
	}
	r := inspection{marks: marks, targets: targets}
	if slices.Contains(marks, false) {
		r.reason = "target_unverified"
	}
	return r
}

func (o *overlay) inspect(n *native, item Notice) {
	// A cancelled worker call retires that process. Let an accepted,
	// short observation finish and discard its result when the overlay
	// goes away. No further region reads are scheduled after dismissal.
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	out := make(chan inspection, 1)
	o.check = out
	targets, answer := o.targets, o.answer
	go func() {
		defer cancel()
		out <- n.inspect(ctx, item, answer, targets)
	}()
}

func (l *listener) setOSD(p presentation) {
	if p == l.status.OSD {
		return
	}
	l.status.OSD = p
	l.dirty = true
	log.Printf("osd batch=%s stage=%s seq=%d phase=%s marks=%d/%d boxes=%d arrows=%d referenceLabels=%d reason=%s", p.Batch, p.Stage, p.Sequence, p.Phase, p.Marks, p.Requested, p.Boxes, p.Arrows, p.ReferenceLabels, p.Reason)
}

func (l *listener) dismiss(reason string) {
	o := l.overlay
	if o == nil {
		return
	}
	l.overlay = nil
	l.refreshBanner()
	p := l.status.OSD
	p.Phase = "hidden"
	if p.Batch != o.answer.Batch || !o.painted {
		p.Phase = "suppressed"
	}
	p.Reason, p.Marks = reason, 0
	p.Boxes, p.Arrows, p.ReferenceLabels = 0, 0, 0
	l.setOSD(p)
}

func screenSize() image.Point  { return screenosd.ScreenSize() }
func excluded(h win.HWND) bool { return screenosd.Excluded(h) }
func (l *listener) drawSurface(screen image.Point) string {
	return screenosd.DrawSurface(l.window, screen, &l.drawn)
}
func (l *listener) paint(h win.HWND) {
	var layer *screenosd.Layer
	size := screenSize()
	o := l.overlay
	if o != nil {
		size = o.screen
		layer = &screenosd.Layer{Layout: o.answer.layout(), Marks: o.marks, Note: o.note, ListUnverified: true}
	}
	card, ok := screenosd.Paint(h, size, layer, "F9", l.banner)
	l.drawn = ok
	if o != nil {
		o.card = card
		o.painted = ok
	}
}

func (l *listener) render(reason string) {
	o := l.overlay
	if o.screen != screenSize() || !l.native.stillSelected(l.status.Last) {
		l.dismiss("context_changed")
		return
	}
	if reason := l.drawSurface(o.screen); reason != "" {
		l.dismiss(reason)
		return
	}
	p := presentation{Stage: o.answer.Stage, Sequence: o.answer.Sequence, Phase: "shown", Batch: o.answer.Batch, Requested: len(o.answer.Tags), Reason: reason, X: o.card.Min.X, Y: o.card.Min.Y}
	// Only count marks on a successfully painted, protected surface. A
	// reference caption is useful text, never a verified screen location.
	for i, on := range o.marks {
		switch {
		case !on:
			p.ReferenceLabels++
		case o.answer.Tags[i].Arrow:
			p.Arrows++
		default:
			p.Boxes++
		}
	}
	p.Marks = p.Boxes + p.Arrows
	l.setOSD(p)
}

func (l *listener) acceptAnswer(now time.Time) {
	name := filepath.Join(l.native.dir, "answer.json")
	var a Answer
	err := rulefs.ReadJSON(name, 8<<10, &a)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil && errors.Is(err, os.ErrPermission) {
		return
	}
	// The XML file is closed and hashed before publishing its receipt.
	if err == nil {
		var body []byte
		body, err = ruleinventory.Read(l.native.dir, "overlay.xml", osdxml.MaxBytes)
		if err == nil {
			err = a.attach(body)
		}
	}
	// The sender writes a separate partial file and renames only after close.
	if e := sharingRetry(func() error { return os.Remove(name) }, true); e != nil {
		log.Print("osd_consume_failed")
		return
	}
	_ = sharingRetry(func() error { return os.Remove(filepath.Join(l.native.dir, "overlay.xml")) }, true)
	n := l.status.Last
	if err != nil || !validID(a.Batch) || a.Batch != n.Batch || a.Route != n.press.Profile.Route || !a.newer(l.status.OSD.Batch, l.status.OSD.Stage, l.status.OSD.Sequence) {
		log.Print("osd_unmatched_or_duplicate")
		return
	}
	if !a.valid(n, n.press.Profile, now) {
		log.Print("osd_invalid_answer")
		return
	}
	l.present(a, n)
}

// Show a local confirmation as soon as the burst is sealed. A live reply
// replaces this card on the same non-activating window without blinking.
func (l *listener) saved(n Notice) {
	if n.State != "ready" || n.press.Serial != l.serial || !l.native.stillSelected(n) {
		return
	}
	a := Answer{Version: Version, Stage: "saved", Batch: n.Batch, Route: n.press.Profile.Route, Image: n.frame.ID, Position: []int{12, 82}, Summary: fmt.Sprintf("已擷取 %d 張畫面，等待 Mac 接收。", n.Count)}
	l.present(a, n)
}
func (l *listener) present(a Answer, n Notice) {
	p := presentation{Stage: a.Stage, Sequence: a.Sequence, Batch: a.Batch, Phase: "suppressed"}
	screen := screenSize()
	if n.press.Serial != l.serial || !l.native.stillSelected(n) || screen.X < 640 || screen.Y < 480 {
		p.Reason = "context_changed"
		l.dismiss(p.Reason)
		l.setOSD(p)
		return
	}
	note, _ := a.display()
	o := &overlay{answer: a, screen: screen, note: note}
	l.overlay = o
	l.setOSD(presentation{Stage: a.Stage, Sequence: a.Sequence, Batch: a.Batch, Phase: "checking", Requested: len(a.Tags)})
	o.inspect(l.native, n)
}

func (o *overlay) begin(now time.Time) {
	_, life := o.answer.display()
	o.until, o.markUntil = now.Add(life), now.Add(markLife)
	if expires := time.UnixMilli(o.answer.Until); expires.After(o.until) {
		o.until = expires.Add(3 * time.Second)
	}
}

func (l *listener) updateOverlay(now time.Time) {
	if !now.Before(l.nextAnswer) {
		l.nextAnswer = now.Add(200 * time.Millisecond)
		if l.overlay != nil {
			l.nextAnswer = now.Add(90 * time.Millisecond)
		}
		l.acceptAnswer(now)
	}
	o := l.overlay
	if o == nil {
		return
	}
	if !o.until.IsZero() {
		if o.answer.Until > 0 {
			next := time.UnixMilli(o.answer.Until).Sub(now)
			label := "追蹤結束"
			if next > 0 {
				secs := int((next + time.Second - 1) / time.Second)
				label = fmt.Sprintf("追蹤中  %d:%02d", secs/60, secs%60)
			}
			if o.note != label {
				o.note = label
				l.render(l.status.OSD.Reason)
				if l.overlay == nil {
					return
				}
			}
		}
		if !now.Before(o.until) {
			l.dismiss("expired")
			return
		}
		if l.status.OSD.Marks > 0 && !now.Before(o.markUntil) {
			o.targets, o.check, o.marks = nil, nil, nil
			l.render("marks_expired")
			return
		}
		if o.check == nil && !now.Before(o.nextCheck) {
			if l.status.OSD.Marks == 0 {
				if !l.native.stillSelected(l.status.Last) || !excluded(l.window) {
					l.dismiss("context_changed")
					return
				}
				o.nextCheck = now.Add(2 * time.Second)
			} else {
				o.inspect(l.native, l.status.Last)
			}
		}
	}
	select {
	case result := <-o.check:
		o.check = nil
		if result.hide {
			l.dismiss(result.reason)
			return
		}
		first := o.until.IsZero()
		if first {
			o.begin(now)
		} else {
			for i := range result.marks {
				result.marks[i] = result.marks[i] && o.marks[i]
			}
		}
		o.nextCheck = now.Add(1400 * time.Millisecond)
		if !first && slices.Equal(o.marks, result.marks) {
			return
		}
		o.marks = result.marks
		if slices.Contains(o.marks, true) {
			o.targets = result.targets
		} else {
			o.targets = nil
			if len(o.answer.Tags) > 0 {
				o.note = "標記已隱藏"
			}
		}
		l.render(result.reason)
	default:
	}
}
