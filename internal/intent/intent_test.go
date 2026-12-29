package intent

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fixture() Press {
	cfg := Profile{Version: 1, Enabled: true, Route: strings.Repeat("b", 32), Executable: "Game.exe", Path: `C:\Game\Game.exe`}
	return Press{At: time.Now(), Profile: cfg, Identity: foreground.Identity{ProcessID: 42, ExecutableName: cfg.Executable, ExecutablePath: cfg.Path}, Epoch: 1, Window: 1}
}
func sample(p Press) Observation {
	return Observation{Rule: rules.Identity{ID: p.Profile.Executable, Generation: strings.Repeat("a", 64)}, Frame: Frame{Pressed: p.At.UnixMilli(), Observed: p.At.Add(25 * time.Millisecond).UnixMilli(), Width: 2, Height: 3}, Data: []byte("sample")}
}
func TestProfile(t *testing.T) {
	d := t.TempDir()
	name := filepath.Join(d, "profile.json")
	p := fixture().Profile
	check(t, rulefs.WriteJSON(name, p))
	actual, err := ReadProfile(d)
	check(t, err)
	info := foreground.Info{ProcessID: 1, ExecutableName: "game.exe", ExecutablePath: `C:\Game\GAME.exe`}
	if !actual.Accepts(info) {
		t.Fatal("case mismatch")
	}
	info.ExecutablePath = `C:\Other\game.exe`
	if actual.Accepts(info) {
		t.Fatal("wrong installation")
	}
	for _, body := range []string{`{}`, `{"version":1,"version":1}`, `{"threadId":"blocked"}`, `{"enabled":true,"route":"../bad","executable":"Game.exe"}`} {
		check(t, os.WriteFile(name, []byte(body), 0600))
		if _, err = ReadProfile(d); err == nil {
			t.Fatal("invalid profile accepted")
		}
	}
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	s, err := Open(t.TempDir())
	check(t, err)
	return &recorder{store: s, notify: func(Notice) {}}
}

func TestBurstBoundariesAndErrors(t *testing.T) {
	p := fixture()
	w := newRecorder(t)
	for _, delta := range []int{0, 400, 900, 1900} {
		key := p
		key.At = key.At.Add(time.Duration(delta) * time.Millisecond)
		check(t, w.add(key, sample(key), nil))
	}
	if b := w.store.index.Batches; len(b) != 2 || b[0].State != "ready" || len(b[0].Frames) != 3 || b[1].State != "open" {
		t.Fatal(b)
	}
	p.At = p.At.Add(2100 * time.Millisecond)
	check(t, w.add(p, Observation{}, errors.New("lost capture")))
	p.At = p.At.Add(20 * time.Millisecond)
	check(t, w.add(p, sample(p), nil))
	p.Epoch++
	check(t, w.add(p, sample(p), nil))
	o := sample(p)
	o.Rule.Generation = strings.Repeat("c", 64)
	check(t, w.add(p, o, nil))
	p.Profile.Route = newID()
	check(t, w.add(p, o, nil))
	check(t, w.seal())
	b := w.store.index.Batches
	if len(b) != 5 || b[1].State != "failed" || len(b[1].Frames) != 2 || b[2].State != "ready" || b[3].Rule == b[2].Rule || b[4].Route == b[3].Route {
		t.Fatal(b)
	}
}

func TestRetentionCountsPressesAndRecovers(t *testing.T) {
	p := fixture()
	w := newRecorder(t)
	for i := 0; i < 91; i++ {
		if i > 1 {
			p.At = p.At.Add(Quiet)
		}
		check(t, w.add(p, sample(p), nil))
	}
	s, err := Open(w.store.dir)
	check(t, err)
	if len(s.index.Batches) != 90 || s.index.Batches[0].State != "expired" || s.last().State != "failed" {
		t.Fatal("partial burst or interrupted request was publishable")
	}
	dir := filepath.Join(s.dir, "frames")
	files, err := os.ReadDir(dir)
	check(t, err)
	if len(files) != 90 {
		t.Fatal(len(files))
	}
	orphan := filepath.Join(dir, newID()+".jpg")
	check(t, os.WriteFile(orphan, []byte("orphan"), 0600))
	_, err = Open(s.dir)
	check(t, err)
	if _, err = os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	check(t, os.Remove(filepath.Join(dir, files[0].Name())))
	if _, err = Open(s.dir); err == nil {
		t.Fatal("accepted missing frame")
	}
}

func TestOversizedBurstNeverSent(t *testing.T) {
	w := newRecorder(t)
	p := fixture()
	for i := 0; i < Limit+2; i++ {
		check(t, w.add(p, sample(p), nil))
	}
	check(t, w.seal())
	if w.store.last().State != "expired" || len(w.store.last().Frames) != Limit {
		t.Fatal("sent a truncated burst")
	}
}

func TestRunWaitsFromLastPress(t *testing.T) {
	w := newRecorder(t)
	keys := make(chan Press, 2)
	reports := make(chan Notice, 8)
	done := make(chan error, 1)
	go func() {
		done <- Run(w.store, keys, func(p Press) (Observation, error) { return sample(p), nil }, func(n Notice) { reports <- n })
	}()
	if (<-reports).State != "idle" {
		t.Fatal("not idle")
	}
	p := fixture()
	keys <- p
	if (<-reports).State != "collecting" {
		t.Fatal("not collecting")
	}
	p.At = time.Now()
	keys <- p
	if n := <-reports; n.Count != 2 || n.State != "collecting" {
		t.Fatal(n)
	}
	select {
	case n := <-reports:
		if n.State != "ready" || time.Since(p.At) < Quiet {
			t.Fatal(n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing delivery")
	}
	close(keys)
	check(t, <-done)
}

type fakeSource struct {
	r      *rules.Store
	result capture.Result
	focus  bool
	change bool
}

func (f *fakeSource) Current(Press) bool               { return f.focus }
func (f *fakeSource) Selection() (*rules.Store, error) { return f.r.View() }
func (f *fakeSource) Capture(_ context.Context, req capture.Request) (capture.Result, error) {
	if req.Profile != capture.ProfileNativeJPEG || !req.IncludeCursor {
		return capture.Result{}, errors.New("bad request")
	}
	if f.change {
		f.focus = false
	}
	return f.result, nil
}

func TestObserveInstalledSelection(t *testing.T) {
	p := fixture()
	root := t.TempDir()
	stage := t.TempDir()
	desc := rules.Descriptor{SchemaVersion: 7, Description: "Sample game", RuntimeProfiles: map[string]rules.RuntimeProfileDeclaration{}, Actions: map[string]rules.ActionDeclaration{}, EphemeralActionSequence: &rules.EphemeralActionSequenceDeclaration{AllowedActions: []string{}}, Registrations: map[string]rules.RegistrationDeclaration{}}
	check(t, rulefs.WriteJSON(filepath.Join(stage, "rule.json"), desc))
	tree, err := ruleinventory.Scan(context.Background(), stage, false, nil)
	check(t, err)
	gen := ruleinventory.Digest(tree.Entries)
	idx := rules.EmptyIndex()
	idx.Rules[p.Profile.Executable] = rules.Activation{Generation: gen, DeploymentID: newID(), Source: rules.Source{GitRevision: strings.Repeat("a", 40)}, InstalledAt: time.Now().UTC()}
	version := filepath.Join(root, p.Profile.Executable, "versions", gen)
	check(t, os.MkdirAll(version, 0700))
	check(t, rulefs.WriteJSON(filepath.Join(version, "rule.json"), desc))
	check(t, rulefs.WriteJSON(filepath.Join(root, rules.ActiveFile), idx))
	r, err := rules.OpenInstalled(root)
	check(t, err)
	var buf bytes.Buffer
	check(t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3)), nil))
	p.At = time.Now()
	result := capture.Result{Foreground: foreground.Info{ObservedAt: p.At, ExecutableName: p.Profile.Executable, ExecutablePath: p.Profile.Path, ProcessID: p.Identity.ProcessID}, Profile: capture.ProfileNativeJPEG, Format: "jpeg", ContentType: "image/jpeg", FileExtension: ".jpg", Quality: 90, ChromaSubsampling: "444", Width: 2, Height: 3, Monitor: capture.Monitor{Width: 2, Height: 3}, IncludeCursor: true, Content: buf.Bytes()}
	f := &fakeSource{r: r, result: result, focus: true}
	o, err := Observe(p, f)
	check(t, err)
	if o.Rule.Generation != gen {
		t.Fatal("lost Rule identity")
	}
	for _, mutate := range []func(*capture.Result){
		func(r *capture.Result) { r.Foreground.ProcessID++ }, func(r *capture.Result) { r.Foreground.ObservedAt = p.At.Add(751 * time.Millisecond) }, func(r *capture.Result) { r.Width = 7 }, func(r *capture.Result) { r.Content = nil }, func(r *capture.Result) { r.IncludeCursor = false },
	} {
		f.result = result
		mutate(&f.result)
		if _, err = Observe(p, f); err == nil {
			t.Fatal("accepted faulty capture")
		}
	}
	f.result = result
	f.change = true
	if got, err := Observe(p, f); err != nil || got.Rule != o.Rule || f.focus {
		t.Fatalf("lost a verified frame when focus changed after acquisition: %v", err)
	}
	if _, err = Observe(p, f); err == nil || err.Error() != "stale_press" {
		t.Fatalf("accepted an old key after focus changed: %v", err)
	}
	f.focus = true
	f.change = false
	check(t, os.WriteFile(filepath.Join(version, "drift"), []byte{1}, 0600))
	if _, err = Observe(p, f); err == nil {
		t.Fatal("accepted corrupted installation")
	}
}

func TestShareViolationIsBoundedAndSpecific(t *testing.T) {
	for _, test := range []struct {
		windows  bool
		failure  error
		limit    int
		attempts int
	}{
		{true, syscall.Errno(32), 2, 3}, {true, syscall.Errno(32), 20, 8}, {true, os.ErrPermission, 2, 1}, {false, syscall.Errno(32), 2, 1},
	} {
		calls := 0
		e := sharingRetry(func() error {
			calls++
			if calls <= test.limit {
				return test.failure
			}
			return nil
		}, test.windows)
		if calls != test.attempts || (e != nil) != (calls <= test.limit) {
			t.Fatal(calls, e)
		}
	}
}

func TestMetadataReplaceDenialIsNarrowAndBounded(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "index.json")
	check(t, os.WriteFile(name, []byte("original"), 0600))
	link := &os.LinkError{Op: "replace Rule metadata", Old: filepath.Join(dir, ".pending-test"), New: name, Err: syscall.Errno(5)}
	for _, v := range []struct {
		first     error
		windows   bool
		permanent bool
		want      int
	}{
		{link, true, false, 2}, {link, true, true, 5}, {link, false, false, 1},
		{syscall.Errno(5), true, false, 1},
		{&os.PathError{Op: "open", Path: name, Err: syscall.Errno(5)}, true, false, 1},
		{&os.LinkError{Old: name + ".waiting", New: name, Err: syscall.Errno(5)}, true, false, 1},
		{&os.LinkError{Old: link.Old, New: name + ".other", Err: syscall.Errno(5)}, true, false, 1},
	} {
		calls := 0
		err := publishMetadata(name, v.windows, func() error {
			calls++
			if calls == 1 || v.permanent {
				return v.first
			}
			return nil
		})
		if calls != v.want || (err != nil) != (v.want == 1 || v.permanent) {
			t.Fatal(calls, err)
		}
	}
	check(t, os.Chmod(name, 0400))
	defer os.Chmod(name, 0600)
	calls := 0
	err := publishMetadata(name, true, func() error { calls++; return link })
	if err != link || calls != 1 {
		t.Fatal("retried a read-only destination")
	}
}
