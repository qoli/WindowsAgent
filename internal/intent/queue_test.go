package intent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rulefs"
)

func TestSelectedOnceForEachExecutable(t *testing.T) {
	dir := t.TempDir()
	a := fixture().Profile
	b := Profile{Version: Version, Enabled: true, Route: newID(), Executable: "Other.exe", Path: `C:\Game\Other.exe`}
	write := func(extra Profile) {
		check(t, rulefs.WriteJSON(filepath.Join(dir, "profile.json"), struct {
			Profile
			Additional []Profile `json:"additional"`
		}{a, []Profile{extra}}))
	}
	write(b)
	ps, err := ReadProfiles(dir)
	check(t, err)
	info := func(p Profile, pid uint32) foreground.Info {
		return foreground.Info{ProcessID: pid, ExecutableName: strings.ToLower(p.Executable), ExecutablePath: p.Path}
	}
	first, ok := ps.match(info(a, 11))
	if !ok || first != a {
		t.Fatal(first)
	}
	reply, n := fixtureAnswer()
	for _, pid := range []uint32{22, 33, 44} {
		current, ok := ps.match(info(b, pid))
		if !ok || current != b || !ps.contains(first) || !reply.valid(n, first, n.press.At) || reply.valid(n, current, n.press.At) {
			t.Fatal("a foreground change rebound an in-flight answer")
		}
	}
	w := newRecorder(t)
	key := fixture()
	check(t, w.add(key, sample(key), nil))
	key.Profile = b
	key.Identity = foreground.IdentityOf(info(b, 22))
	key.At = key.At.Add(100 * time.Millisecond)
	check(t, w.add(key, sample(key), nil))
	check(t, w.seal())
	q, err := newQueue(w.store.dir)
	check(t, err)
	totals, queued := q.summary(ps)
	if totals.Waiting != 2 || queued[0].Route != a.Route || queued[1].Route != b.Route {
		t.Fatal("mixed executable groups", queued)
	}
	last, ok := q.latest(ps, 9)
	if !ok || last.press.Profile != b || last.press.Serial != 9 {
		t.Fatal(last)
	}
	count, frames, err := q.cancel(ps, queued[1].ID)
	check(t, err)
	last, ok = q.latest(ps, 9)
	if !ok || last.press.Profile != a || count != 1 || frames != 1 {
		t.Fatal("expected original binding after cancelling B")
	}
	for _, collision := range []Profile{a, {Version: 1, Route: a.Route, Executable: b.Executable, Path: b.Path}, {Version: 1, Route: b.Route, Executable: a.Executable, Path: a.Path}} {
		write(collision)
		if _, err = ReadProfiles(dir); err == nil {
			t.Fatal("accepted ambiguous binding")
		}
	}
}

func TestHoldNeverCommitsAndDoesNotMerge(t *testing.T) {
	s, err := Open(t.TempDir())
	check(t, err)
	keys := make(chan Press, 3)
	first := fixture()
	first.At = first.At.Add(-3 * time.Second)
	keys <- first
	decision := make(chan bool, 1)
	held := first
	held.At = first.At.Add(25 * time.Millisecond)
	held.release = decision
	keys <- held
	next := first
	next.At = first.At.Add(940 * time.Millisecond)
	keys <- next
	close(keys)
	captured := make(chan bool, 1)
	done := make(chan error, 1)
	go func() {
		done <- Run(s, keys, func(p Press) (Observation, error) {
			if p.release != nil {
				captured <- true
			}
			return sample(p), nil
		}, func(Notice) {})
	}()
	select {
	case <-captured:
	case <-time.After(5 * time.Second):
		t.Fatal("capture did not start before the release")
	}
	decision <- false
	check(t, <-done)
	files, err := os.ReadDir(filepath.Join(s.dir, "frames"))
	check(t, err)
	if len(files) != 2 || len(s.index.Batches) != 2 {
		t.Fatal("hold leaked or merged a frame")
	}
	for _, b := range s.index.Batches {
		if b.State != "ready" || len(b.Frames) != 1 {
			t.Fatal(b)
		}
	}
}

func TestCancellationPersistsAndCannotRecallAcceptedTurns(t *testing.T) {
	w := newRecorder(t)
	p := fixture()
	ps := Profiles{p.Profile}
	for _, ms := range []int{0, 200, 1500, 1800, 3000, 4600} {
		key := p
		key.At = p.At.Add(time.Duration(ms) * time.Millisecond)
		check(t, w.add(key, sample(key), nil))
	}
	// Include the comparison still inside its one-second quiet interval.
	q, err := newQueue(w.store.dir)
	check(t, err)
	totals, entries := q.summary(ps)
	if totals.Waiting != 4 || totals.Frames != 6 {
		t.Fatal(totals)
	}
	for i, status := range []string{answering, dispatching} {
		id := entries[i].ID
		check(t, os.Rename(q.marker(id, waiting), q.marker(id, status)))
	}
	count, frames, err := q.cancel(ps, "")
	check(t, err)
	if count != 2 || frames != 2 {
		t.Fatal(count, frames)
	}
	check(t, w.seal())
	q, err = newQueue(w.store.dir)
	check(t, err)
	totals, _ = q.summary(ps)
	if totals.Answering != 1 || totals.Dispatching != 1 || totals.Waiting != 0 || totals.Cancelled != 2 || totals.Frames != 0 {
		t.Fatal(totals)
	}
	count, _, err = q.cancel(ps, "")
	check(t, err)
	if count != 0 {
		t.Fatal("repeat cancel counted a retired entry")
	}
}

func TestReservationCancellationRace(t *testing.T) {
	w := newRecorder(t)
	p := fixture()
	for i := 0; i < 12; i++ {
		p.At = p.At.Add(2 * time.Second)
		check(t, w.add(p, sample(p), nil))
	}
	check(t, w.seal())
	q, err := newQueue(w.store.dir)
	check(t, err)
	for _, b := range w.store.index.Batches {
		var sendErr error
		var count int
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); sendErr = os.Rename(q.marker(b.ID, waiting), q.marker(b.ID, dispatching)) }()
		go func() { defer wg.Done(); count, _, err = q.cancel(Profiles{p.Profile}, b.ID) }()
		wg.Wait()
		check(t, err)
		if (sendErr == nil) == (count == 1) {
			t.Fatal(fmt.Sprintf("expected a single winner, count=%d error=%v", count, sendErr))
		}
	}
}
