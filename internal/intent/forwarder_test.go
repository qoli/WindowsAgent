package intent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/rulefs"
)

const pcFolder = `C:\Users\測試 玩家\AppData\Local\WindowsIntent\F9`

type fakeDesktop struct {
	turn, expected, status string
	inputs                 []codexremote.Item
	transcript             []codexremote.Item
	lose                   bool
	onPlan                 func()
	onSubmit               func()
	closed                 atomic.Bool
}

func (d *fakeDesktop) Plan(context.Context) (string, error) {
	if d.onPlan != nil {
		d.onPlan()
	}
	return d.expected, nil
}
func (d *fakeDesktop) Submit(_ context.Context, expected, id, text string) (string, error) {
	if d.onSubmit != nil {
		d.onSubmit()
	}
	if expected != d.expected {
		return "", errors.New("wrong plan")
	}
	item := codexremote.Item{ID: newID(), Type: "userMessage", ClientID: id, Text: text}
	d.inputs = append(d.inputs, item)
	d.transcript = append(d.transcript, item)
	if d.lose {
		return "", codexremote.Code("remote_connection_lost")
	}
	return d.turn, nil
}
func (d *fakeDesktop) Turns(context.Context) ([]codexremote.Turn, error) {
	return []codexremote.Turn{{ID: d.turn, Status: d.status}}, nil
}
func (d *fakeDesktop) Items(_ context.Context, id string) ([]codexremote.Item, error) {
	if id != d.turn {
		return nil, errors.New("wrong turn")
	}
	return d.transcript, nil
}
func (d *fakeDesktop) Close() { d.closed.Store(true) }
func (d *fakeDesktop) view(id string) {
	d.transcript = append(d.transcript, codexremote.Item{Type: "imageView", Path: "/different/Desktop/folder/" + id + ".jpg", ID: newID()})
}
func (d *fakeDesktop) say(phase, text string) {
	d.transcript = append(d.transcript, codexremote.Item{Type: "agentMessage", Phase: phase, Text: text, ID: newID()})
}

type deliveryFixture struct {
	t *testing.T
	b codexremote.Binding
	p Press
	d *fakeDesktop
	s *Store
	q *queue
	f *forwarder
}

func newDeliveryFixture(t *testing.T) *deliveryFixture {
	t.Helper()
	p := fixture()
	p.At = p.At.Add(-10 * time.Second)
	p.Profile.Prompt = "分析畫面，不操作。"
	p.Profile.OSD = DisplayPolicy{Position: [2]int{12, 82}, MaxTags: 1}
	p.Profile.VisualLog = true
	dir := t.TempDir()
	check(t, rulefs.WriteJSON(filepath.Join(dir, "profile.json"), p.Profile))
	_, policy, err := Policy(dir)
	check(t, err)
	s, err := Open(dir)
	check(t, err)
	h := &deliveryFixture{t: t, b: codexremote.Binding{Host: newID(), Thread: codexremote.NewID(), Policy: policy}, p: p, s: s,
		d: &fakeDesktop{turn: codexremote.NewID(), status: "inProgress"}}
	h.restart()
	return h
}
func (h *deliveryFixture) restart() {
	h.t.Helper()
	f, err := newForwarder(h.s, h.b, func(context.Context) (conversation, error) { return h.d, nil })
	check(h.t, err)
	f.pcDir = pcFolder
	h.f = f
	h.q, err = newQueue(h.s.dir)
	check(h.t, err)
}
func (h *deliveryFixture) capture(n int) Batch {
	h.t.Helper()
	var buf bytes.Buffer
	check(h.t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3)), nil))
	w := recorder{store: h.s, notify: func(Notice) {}}
	for i := 0; i < n; i++ {
		o := sample(h.p)
		o.Data = buf.Bytes()
		o.Frame.Cursor = &Point{X: int32(10 + i), Y: 25}
		check(h.t, w.add(h.p, o, nil))
		h.p.At = h.p.At.Add(20 * time.Millisecond)
	}
	h.p.At = h.p.At.Add(Quiet)
	check(h.t, w.seal())
	check(h.t, h.q.refresh(true))
	return *h.s.last()
}
func (h *deliveryFixture) step() error {
	h.t.Helper()
	check(h.t, h.q.refresh(true))
	h.f.offer(h.q)
	_, err := h.f.step(context.Background())
	return err
}
func (h *deliveryFixture) take(stage string, b Batch) Answer {
	h.t.Helper()
	a := h.f.answer.Swap(nil)
	if a == nil || a.Stage != stage || a.Batch != b.ID {
		h.t.Fatalf("wanted %s, got %+v", stage, a)
	}
	n := Notice{State: "ready", Batch: b.ID, frame: b.Frames[len(b.Frames)-1]}
	if !a.valid(n, h.p.Profile, time.Now()) {
		h.t.Fatal("answer failed Windows presentation gate")
	}
	return *a
}

const fixtureXML = `<!--F9OSD <overlay x="12" y="82"><text>先看右上</text><arrow x1="210" y1="10" x2="440" y2="80">裝備</arrow><tag x1="50" y1="60" x2="90" y2="98">第二個</tag></overlay> -->`

func TestNativeForwarderTextPathsAndOSD(t *testing.T) {
	h := newDeliveryFixture(t)
	b := h.capture(2)
	h.d.onSubmit = func() {
		if ok, _ := h.s.has(b.ID, dispatching); !ok {
			t.Fatal("missing write-ahead marker")
		}
		r, err := h.f.load(b)
		check(t, err)
		if r.State != dispatching || r.Turn != "" {
			t.Fatal("missing write-ahead receipt")
		}
	}
	check(t, h.step())
	h.take("accepted", b)
	if len(h.d.inputs) != 1 {
		t.Fatal("missing input")
	}
	input := h.d.inputs[0].Text
	last := -1
	for _, f := range b.Frames {
		pos := strings.Index(input, pcFolder+`\frames\`+f.ID+".jpg")
		if pos <= last || !strings.Contains(input, f.SHA) {
			t.Fatal("unordered or incomplete PC paths")
		}
		last = pos
	}
	for _, bad := range []string{"base64", "/Users/", h.s.dir, "file://", "data:image", h.b.Thread, h.b.Host, "receiver.py", "本機圖片"} {
		if strings.Contains(input, bad) {
			t.Fatalf("unexpected prompt data %q", bad)
		}
	}
	for _, want := range []string{"[F9 " + b.ID + "] $use-windows-intent-f9", "OSD (12,82) maxTags=1 visualLog=true", h.p.Profile.Executable, h.p.Profile.Prompt, "(10, 25)", "(11, 25)", "2×3"} {
		if !strings.Contains(input, want) {
			t.Fatal("prompt missing", want)
		}
	}
	h.d.view(b.Frames[0].ID)
	h.d.say("commentary", "F9｜前一張圖")
	check(t, h.step())
	if h.f.answer.Load() != nil {
		t.Fatal("partial comparison answered")
	}
	h.d.view(b.Frames[1].ID)
	check(t, h.step())
	h.take("viewing", b)
	h.d.say("commentary", "F9｜看裝備 <!--F9OSD <over")
	check(t, h.step())
	if a := h.take("partial", b); a.Summary != "看裝備" {
		t.Fatal(a.Summary)
	}
	check(t, h.step())
	if h.f.answer.Load() != nil {
		t.Fatal("repeated partial")
	}
	h.d.say("commentary", "F9｜初步結論\n"+fixtureXML)
	check(t, h.step())
	if a := h.take("live", b); len(a.Tags) != 1 || !a.Tags[0].Arrow {
		t.Fatal("wrong tag limit")
	}
	h.d.status = "completed"
	h.d.say("final_answer", "最終結論\n"+fixtureXML)
	check(t, h.step())
	if a := h.take("final", b); a.Summary != "先看右上" || a.Sequence != 5 || a.Image != b.Frames[1].ID {
		t.Fatal("wrong final")
	}
	check(t, h.step())
	if ok, _ := h.s.has(b.ID, finished); !ok || len(h.d.inputs) != 1 {
		t.Fatal("not terminal")
	}
	check(t, CanBind(h.s.dir))
}

func TestF9TextUsesSkillAndReviewedPolicy(t *testing.T) {
	h := newDeliveryFixture(t)
	b := h.capture(1)
	f := &b.Frames[0]
	f.Cursor = nil
	p := h.p.Profile
	p.Prompt = "核對這件裝備。\n只看抗性。"
	p.OSD = DisplayPolicy{Position: [2]int{0, 1000}, MaxTags: 0}
	p.VisualLog = false
	for _, steer := range []bool{false, true} {
		msg, err := prompt(pcFolder, b, p, steer)
		check(t, err)
		header := fmt.Sprintf("[F9 %s] $use-windows-intent-f9 · %s · 1 張", b.ID, p.Executable)
		if steer {
			header += " · steer"
		}
		path := pcFolder + `\frames\` + f.ID + ".jpg"
		want := fmt.Sprintf("%s\nOSD (0,1000) maxTags=0 visualLog=false\n%s\n1. %d×%d 游標未知 %dms %dB SHA256 %s\n%s",
			header, p.Prompt, f.Width, f.Height, f.Pressed, f.Bytes, f.SHA, path)
		if msg != want {
			t.Errorf("unexpected F9 text (steer=%t): %q", steer, msg)
		}
	}
}

func TestSteeringSupersedesOlderAnswerInSameTurn(t *testing.T) {
	h := newDeliveryFixture(t)
	first := h.capture(1)
	check(t, h.step())
	h.take("accepted", first)
	h.d.view(first.Frames[0].ID)
	h.d.say("commentary", "F9｜舊答案")
	h.d.expected = h.d.turn
	next := h.capture(1)
	check(t, h.step())
	h.take("accepted", next)
	if len(h.d.inputs) != 2 || !strings.Contains(h.d.inputs[1].Text, " · steer\n") {
		t.Fatal("not steering")
	}
	h.d.view(next.Frames[0].ID)
	h.d.say("commentary", "F9完畢｜新結論\n"+fixtureXML)
	check(t, h.step())
	a := h.take("final", next)
	if len(a.Tags) != 1 {
		t.Fatal("missing anchor")
	}
	for _, b := range []Batch{first, next} {
		r, err := h.f.load(b)
		check(t, err)
		if r.Turn != h.d.turn || r.State != finished || (b.ID == first.ID && r.Reason != "superseded") {
			t.Fatal("wrong turn ownership")
		}
	}
}

func TestLostReplyNeverResendsAcrossRestart(t *testing.T) {
	for _, mode := range []string{"recovered", "missing", "altered", "duplicate", "wrong-turn", "missing-receipt"} {
		t.Run(mode, func(t *testing.T) {
			h := newDeliveryFixture(t)
			b := h.capture(1)
			h.d.expected = h.d.turn
			h.d.lose = true
			if err := h.step(); err != codexremote.Code("remote_connection_lost") {
				t.Fatal(err)
			}
			if CanBind(h.s.dir) == nil {
				t.Fatal("allowed retarget")
			}
			h.restart()
			h.d.lose = false
			switch mode {
			case "missing":
				h.d.transcript = nil
			case "altered":
				h.d.transcript[0].Text += " changed"
			case "duplicate":
				h.d.transcript = append(h.d.transcript, h.d.transcript...)
			case "wrong-turn":
				h.d.turn = codexremote.NewID()
			case "missing-receipt":
				check(t, os.Remove(h.s.record(b.ID)))
			}
			if mode == "recovered" {
				check(t, h.step())
				h.take("accepted", b)
			} else {
				h.capture(1)
				for i := 0; i < 3; i++ {
					if h.step() == nil {
						t.Fatal("unexpected acknowledgement or subsequent submission")
					}
				}
				check(t, Retire(h.s.dir, b.ID))
			}
			if len(h.d.inputs) != 1 {
				t.Fatal("resent unconfirmed input")
			}
		})
	}
}

func TestMixedTurnRequiresValidExplicitScene(t *testing.T) {
	for _, suffix := range []string{fixtureXML, fixtureXML + fixtureXML, "<!--F9OSD <overlay><run/></overlay> -->", ""} {
		h := newDeliveryFixture(t)
		h.d.expected = h.d.turn
		b := h.capture(1)
		check(t, h.step())
		h.take("accepted", b)
		h.d.view(b.Frames[0].ID)
		h.d.view(newID())
		h.d.say("final_answer", "unrelated private work\n"+suffix)
		h.d.status = "completed"
		check(t, h.step())
		stage := "interrupted"
		if suffix == fixtureXML {
			stage = "final"
		}
		a := h.take(stage, b)
		if strings.Contains(a.Summary, "private") || len(a.Tags) != 0 || (stage == "final" && a.Summary != "先看右上") {
			t.Fatal("mixed turn leaked unrelated text or stale geometry")
		}
	}
}

func TestDurableAckCompletesLocallyOnRestart(t *testing.T) {
	h := newDeliveryFixture(t)
	b := h.capture(1)
	check(t, h.step())
	h.take("accepted", b)
	// Model a power loss after flushing the acknowledgement but before
	// changing the marker. The second launch has no network connectivity.
	check(t, h.s.move(b.ID, answering, dispatching))
	h.restart()
	h.f.connect = func(context.Context) (conversation, error) {
		t.Fatal("attempted remote access before finishing local recovery")
		return nil, errors.New("offline")
	}
	check(t, h.step())
	if ok, err := h.s.has(b.ID, answering); !ok || err != nil || len(h.d.inputs) != 1 {
		t.Fatal("failed to resume tracking")
	}
}

func TestCancelledPausedChangedOrUnsealedNeverSubmit(t *testing.T) {
	for _, mode := range []string{"cancel", "pause", "policy", "changed-frame", "open", "old-binding", "wrong-path", "expired"} {
		t.Run(mode, func(t *testing.T) {
			h := newDeliveryFixture(t)
			b := h.capture(1)
			switch mode {
			case "cancel":
				h.d.onPlan = func() {
					n, _, err := h.q.cancel(Profiles{h.p.Profile}, b.ID)
					check(t, err)
					if n != 1 {
						t.Fatal("not cancellable before reservation")
					}
				}
			case "pause":
				h.d.onPlan = func() { h.f.paused.Store(true) }
			case "policy":
				h.d.onPlan = func() {
					p := h.p.Profile
					p.Prompt = "new instruction"
					check(t, rulefs.WriteJSON(filepath.Join(h.s.dir, "profile.json"), p))
				}
			case "changed-frame":
				h.d.onPlan = func() {
					check(t, os.WriteFile(filepath.Join(h.s.dir, "frames", b.Frames[0].ID+".jpg"), []byte("changed"), 0600))
				}
			case "open", "expired":
				h.s.last().State = mode
				check(t, h.s.publish())
			case "old-binding":
				h.f.binding.Thread = codexremote.NewID()
			case "wrong-path":
				h.f.pcDir = "/Users/Desktop"
			}
			err := h.step()
			if len(h.d.inputs) != 0 {
				t.Fatal("unauthorized write")
			}
			if mode != "pause" && mode != "cancel" && mode != "open" && mode != "expired" && err == nil {
				t.Fatal("expected explicit error")
			}
		})
	}
}

func TestForwarderShutdownAndPause(t *testing.T) {
	h := newDeliveryFixture(t)
	h.capture(1)
	h.f.paused.Store(true)
	h.f.offer(h.q)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { h.f.run(ctx); close(done) }()
	deadline := time.Now().Add(8 * time.Second)
	for !h.f.status.Load().Paused && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !h.f.status.Load().Paused || len(h.d.inputs) != 0 {
		t.Fatal("pause lost")
	}
	h.f.paused.Store(false)
	h.f.signal()
	for h.f.answer.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stuck worker")
	}
	if !h.d.closed.Load() || len(h.d.inputs) != 1 {
		t.Fatal("wrong shutdown")
	}
}

func TestPinnedBurstNeverPartiallyEvicted(t *testing.T) {
	h := newDeliveryFixture(t)
	first := h.capture(1)
	check(t, h.step())
	h.take("accepted", first)
	// Fill the rest of the store with one synthetic comparison. Pinned
	// images must still be present after pruning both frames and receipts.
	h.capture(Limit)
	if h.s.index.Batches[0].ID != first.ID || len(h.s.index.Batches) != 2 || h.s.last().State != "expired" {
		t.Fatal("evicted an active image, or exposed a shortened comparison")
	}
	check(t, verifyFrames(h.s.dir, first))
	r, err := h.f.load(first)
	check(t, err)
	if r.Turn != h.d.turn {
		t.Fatal("lost active receipt")
	}
}

func TestOnlyOurRetiredArtifactsArePruned(t *testing.T) {
	h := newDeliveryFixture(t)
	b := h.capture(1)
	old := newID()
	gone := []string{"receipts/" + old + ".json", "watch/" + old + ".json", "watch/" + old + "-" + newID() + ".jpg", "watch/" + old + ".json.part"}
	keep := []string{"watch/unrelated.jpg", "watch/" + old + "-not-a-frame.jpg", "watch/" + b.ID + ".json", "receipts/" + b.ID + ".json"}
	for _, name := range append(gone, keep...) {
		check(t, os.WriteFile(filepath.Join(h.s.dir, name), []byte("test"), 0600))
	}
	check(t, h.s.pruneDeliveryFiles())
	for _, name := range gone {
		if _, err := os.Lstat(filepath.Join(h.s.dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("retained", name)
		}
	}
	for _, name := range keep {
		if _, err := os.Lstat(filepath.Join(h.s.dir, name)); err != nil {
			t.Fatal("removed", name)
		}
	}
}

func TestReplyRequiresExactInputViewsAndPublicPhase(t *testing.T) {
	for _, mode := range []string{"no-image", "wrong-order", "private", "new-message", "unrelated", "read-error", "redirect", "different-view"} {
		t.Run(mode, func(t *testing.T) {
			h := newDeliveryFixture(t)
			if mode == "unrelated" {
				h.d.expected = h.d.turn
			}
			b := h.capture(2)
			check(t, h.step())
			h.take("accepted", b)
			if mode == "wrong-order" {
				h.d.view(b.Frames[1].ID)
				h.d.view(b.Frames[0].ID)
			} else if mode != "no-image" && mode != "read-error" {
				for _, f := range b.Frames {
					h.d.view(f.ID)
				}
			}
			phase, text := "final_answer", "測試\n"+fixtureXML
			switch mode {
			case "private":
				phase = "analysis"
			case "new-message":
				h.d.transcript = append(h.d.transcript, codexremote.Item{Type: "userMessage", Text: "something else"})
			case "redirect":
				h.d.transcript = append(h.d.transcript, codexremote.Item{Type: "boundary"})
			case "unrelated":
				text = "private work not meant for the overlay"
			case "read-error":
				text = "F9讀圖失敗｜sftp_timeout"
			case "different-view":
				h.d.view(newID())
			}
			h.d.say(phase, text)
			h.d.status = "completed"
			check(t, h.step())
			stage := "interrupted"
			if mode == "different-view" {
				stage = "final"
			}
			a := h.take(stage, b)
			if len(a.Tags) > 0 || strings.Contains(a.Summary, "private") || strings.Contains(a.Summary, "sftp_timeout") {
				t.Fatal("unrelated or unverified content")
			}
		})
	}
}

func TestMarkedReplyAfterReviewingCropNeedsFullFrameAgain(t *testing.T) {
	for _, reopen := range []bool{false, true} {
		h := newDeliveryFixture(t)
		b := h.capture(2)
		check(t, h.step())
		h.take("accepted", b)
		h.d.view(b.Frames[0].ID)
		h.d.view(b.Frames[1].ID)
		h.d.transcript = append(h.d.transcript, codexremote.Item{Type: "imageView", ID: newID(), Path: "/work/detail.png"})
		check(t, h.step())
		h.take("viewing", b)
		if reopen {
			h.d.view(b.Frames[1].ID)
		}
		h.d.say("commentary", "F9完畢｜結論\n"+fixtureXML)
		check(t, h.step())
		a := h.take("final", b)
		if a.Summary != "先看右上" || (len(a.Tags) > 0) != reopen {
			t.Fatalf("invalid marker after crop, reopened=%v", reopen)
		}
	}
}

func TestFollowupRequiresBoundedMatchingReference(t *testing.T) {
	h := newDeliveryFixture(t)
	b := h.capture(1)
	check(t, h.step())
	h.take("accepted", b)
	h.d.view(b.Frames[0].ID)
	now := time.Now().UnixMilli()
	ref := Frame{ID: newID(), Width: 1280, Height: 720, SHA: strings.Repeat("e", 64), Bytes: 500, Observed: now}
	manifest := map[string]any{"batch": b.ID, "fromMs": now, "untilMs": now + 60000, "frames": []Frame{ref}}
	name := filepath.Join(h.s.dir, "watch", b.ID+".json")
	check(t, rulefs.WriteJSON(name, manifest))
	h.d.view(ref.ID)
	h.d.say("commentary", "F9｜新畫面\n"+fixtureXML)
	check(t, h.step())
	a := h.take("live", b)
	if a.Reference == nil || a.Reference.ID != ref.ID || a.Until != now+60000 {
		t.Fatal("missing follow-up")
	}
	manifest["fromMs"] = now - 1
	check(t, rulefs.WriteJSON(name, manifest))
	if err := h.step(); err != codexremote.Code("invalid_observation_window") {
		t.Fatal(err)
	}
	manifest["fromMs"] = now
	manifest["frames"] = []Frame{ref, ref}
	check(t, rulefs.WriteJSON(name, manifest))
	if err := h.step(); err != codexremote.Code("invalid_observation_reference") {
		t.Fatal(err)
	}
	manifest["frames"] = []Frame{ref}
	manifest["untilMs"] = now + 120000
	check(t, rulefs.WriteJSON(name, manifest))
	if err := h.step(); err != codexremote.Code("invalid_observation_window") {
		t.Fatal(err)
	}
}

func TestPageContinuationRequiresAnOverlappingItem(t *testing.T) {
	h := newDeliveryFixture(t)
	b := h.capture(1)
	check(t, h.step())
	h.take("accepted", b)
	h.d.view(b.Frames[0].ID)
	check(t, h.step())
	h.take("viewing", b)
	h.d.transcript = h.d.transcript[1:]
	h.d.say("commentary", "F9｜新的進度")
	check(t, h.step())
	h.take("partial", b)
	h.d.transcript = nil
	h.d.say("final_answer", "不應出現 "+fixtureXML)
	h.d.status = "completed"
	check(t, h.step())
	h.take("interrupted", b)
}
