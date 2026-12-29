// Package intent owns the Windows F9 snapshot journal, forwarder and display.
package intent

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	Limit    = 90
	MaxImage = 32 << 20
	Version  = 1
)

type Profile struct {
	Version    int           `json:"version"`
	Enabled    bool          `json:"enabled"`
	Route      string        `json:"route"`
	Executable string        `json:"executable"`
	Path       string        `json:"path"`
	Prompt     string        `json:"prompt,omitempty"`
	OSD        DisplayPolicy `json:"osd,omitempty"`
	VisualLog  bool          `json:"visualLog,omitempty"`
}

// Profiles is the set of explicitly enrolled executable paths. Older
// installations contain only the primary entry at the top level.
type Profiles []Profile

func ReadProfiles(dir string) (Profiles, error) {
	var file struct {
		Profile
		Additional []Profile `json:"additional,omitempty"`
	}
	if err := rulefs.ReadJSON(filepath.Join(dir, "profile.json"), 128<<10, &file); err != nil {
		return nil, err
	}
	profiles := append(Profiles{file.Profile}, file.Additional...)
	for i, p := range profiles {
		id := foreground.Identity{ProcessID: 1, ExecutableName: p.Executable, ExecutablePath: p.Path}
		if p.Version != Version || !validID(p.Route) || !rules.ValidID(p.Executable) || id.Validate() != nil {
			return nil, errors.New("invalid intent profile")
		}
		for _, other := range profiles[:i] {
			if other.Route == p.Route || strings.EqualFold(p.Executable, other.Executable) || strings.EqualFold(p.Path, other.Path) {
				return nil, errors.New("ambiguous intent profiles")
			}
		}
	}
	return profiles, nil
}

func ReadProfile(dir string) (Profile, error) {
	profiles, err := ReadProfiles(dir)
	if err != nil {
		return Profile{}, err
	}
	return profiles[0], nil
}

func (ps Profiles) match(f foreground.Info) (Profile, bool) {
	for _, p := range ps {
		if p.Accepts(f) {
			return p, true
		}
	}
	return Profile{}, false
}

func (ps Profiles) bound(route, exe string) (Profile, bool) {
	for _, p := range ps {
		if p.Enabled && p.Route == route && p.Executable == exe {
			return p, true
		}
	}
	return Profile{}, false
}

func (ps Profiles) contains(p Profile) bool {
	actual, ok := ps.bound(p.Route, p.Executable)
	return ok && actual == p
}

func (p Profile) Accepts(f foreground.Info) bool {
	return p.Enabled && f.ProcessID != 0 && strings.EqualFold(p.Executable, f.ExecutableName) && strings.EqualFold(p.Path, f.ExecutablePath)
}

type Point struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

type Frame struct {
	ID       string `json:"id"`
	Pressed  int64  `json:"pressedMs"`
	Observed int64  `json:"observedMs"`
	Cursor   *Point `json:"cursor"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int    `json:"bytes"`
	SHA      string `json:"sha256"`
}

type Batch struct {
	Binding string         `json:"binding,omitempty"`
	ID      string         `json:"id"`
	Route   string         `json:"route"`
	Rule    rules.Identity `json:"rule"`
	PID     uint32         `json:"pid"`
	State   string         `json:"state"`
	Frames  []Frame        `json:"frames"`
}

type Index struct {
	Version  int     `json:"version"`
	Revision string  `json:"revision"`
	Batches  []Batch `json:"batches"`
}

func newID() string {
	var buf [16]byte
	rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

var validID = regexp.MustCompile("^[0-9a-f]{32}$").MatchString

func (i Index) validate() error {
	if i.Version != Version || !validID(i.Revision) || i.Batches == nil {
		return errors.New("invalid intent index")
	}
	ids := make(map[string]bool)
	count := 0
	for n, b := range i.Batches {
		if (b.Binding != "" && !validID(b.Binding)) || !validID(b.ID) || ids[b.ID] || !validID(b.Route) || b.PID == 0 || b.Rule.Validate() != nil || len(b.Frames) == 0 {
			return errors.New("invalid intent batch")
		}
		ids[b.ID] = true
		switch b.State {
		case "ready", "failed", "expired":
		case "open":
			if n != len(i.Batches)-1 {
				return errors.New("unsealed intent batch")
			}
		default:
			return errors.New("invalid intent state")
		}
		for _, f := range b.Frames {
			count++
			if count > Limit || !validID(f.ID) || ids[f.ID] || !ruleinventory.ValidHash(f.SHA) || f.Bytes <= 0 || f.Bytes > MaxImage || f.Width <= 0 || f.Height <= 0 || f.Pressed <= 0 || f.Observed < f.Pressed || f.Observed-f.Pressed > maxDelay.Milliseconds() {
				return errors.New("invalid intent frame")
			}
			ids[f.ID] = true
		}
	}
	return nil
}

// One writer. A flushed image precedes its index entry. A dropped image is
// removed only after the new index is visible. Never infer a batch from files.
type Store struct {
	// Reservation and retention must agree on the same immutable batch.
	// Never hold this lock over network I/O.
	guard   sync.Mutex
	binding string
	dir     string
	index   Index
}

func Open(dir string) (*Store, error) {
	if _, err := rulefs.EnsureDir(dir, "frames"); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	if err := rulefs.ReadJSON(filepath.Join(dir, "index.json"), 256<<10, &s.index); errors.Is(err, os.ErrNotExist) {
		s.index = Index{Version: Version, Batches: []Batch{}}
		entries, e := os.ReadDir(filepath.Join(dir, "frames"))
		if e != nil || len(entries) > 0 {
			return nil, errors.New("missing index for nonempty frame store")
		}
		if err = s.publish(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := s.index.validate(); err != nil {
		return nil, err
	}
	if b := s.last(); b != nil && b.State == "open" {
		// A crash cannot establish that the last burst was complete.
		b.State = "failed"
		if err := s.publish(); err != nil {
			return nil, err
		}
	}
	return s, s.prune()
}

func (s *Store) last() *Batch {
	if len(s.index.Batches) == 0 {
		return nil
	}
	return &s.index.Batches[len(s.index.Batches)-1]
}

func (s *Store) publish() error {
	s.index.Revision = newID()
	if err := s.index.validate(); err != nil {
		return err
	}
	return publishJSON(filepath.Join(s.dir, "index.json"), s.index)
}

func (s *Store) prune() error {
	keep := map[string]bool{}
	for _, b := range s.index.Batches {
		for _, f := range b.Frames {
			keep[f.ID+".jpg"] = true
		}
	}
	dir := filepath.Join(s.dir, "frames")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if keep[name] {
			delete(keep, name)
			continue
		}
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".jpg") || !validID(strings.TrimSuffix(name, ".jpg")) {
			continue
		}
		if err = sharingRetry(func() error { return os.Remove(filepath.Join(dir, name)) }, runtime.GOOS == "windows"); err != nil {
			return err
		}
	}
	if len(keep) != 0 {
		return errors.New("missing intent image")
	}
	return nil
}

func (s *Store) append(batch Batch, frame Frame, data []byte) error {
	if len(data) == 0 || len(data) > MaxImage {
		return errors.New("invalid image size")
	}
	frame.ID = newID()
	frame.Bytes = len(data)
	frame.SHA = fmt.Sprintf("%x", sha256.Sum256(data))
	file, err := os.OpenFile(filepath.Join(s.dir, "frames", frame.ID+".jpg"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}

	s.guard.Lock()
	defer s.guard.Unlock()
	if last := s.last(); last == nil || last.ID != batch.ID {
		batch.Binding = s.binding
		batch.State = "open"
		s.index.Batches = append(s.index.Batches, batch)
	}
	b := s.last()
	b.Frames = append(b.Frames, frame)
	total := 0
	for _, entry := range s.index.Batches {
		total += len(entry.Frames)
	}
	if total > Limit {
		// In-flight paths must remain readable. Expire the first unpinned
		// comparison instead, even when that is the new open burst.
		i := 0
		for ; i < len(s.index.Batches)-1; i++ {
			id := s.index.Batches[i].ID
			pinned, err := s.pinned(id)
			if err != nil {
				return err
			}
			if !pinned {
				break
			}
		}
		old := &s.index.Batches[i]
		old.Frames = old.Frames[1:]
		// Never deliver the tail of an evicted comparison as a new request.
		old.State = "expired"
		if len(old.Frames) == 0 {
			s.index.Batches = append(s.index.Batches[:i], s.index.Batches[i+1:]...)
		}
	}
	if err = s.publish(); err != nil {
		return err
	}
	if total > Limit {
		if s.binding != "" {
			if err = s.pruneDeliveryFiles(); err != nil {
				return err
			}
		}
		return s.prune()
	}
	return nil
}

// Windows SFTP briefly holds a non-delete-sharing handle. Repeat only a
// sharing violation on the same immutable metadata or retired JPEG. Never
// recapture, change providers or replay an uncertain conversation delivery.
func sharingRetry(write func() error, windows bool) error {
	for attempt := 1; ; attempt++ {
		err := write()
		if !windows || !errors.Is(err, syscall.Errno(32)) || attempt >= 8 {
			return err
		}
		log.Printf("sharing_violation attempt=%d", attempt)
		time.Sleep(time.Duration(attempt) * 5 * time.Millisecond)
	}
}
func publishJSON(name string, value any) error {
	return publishMetadata(name, runtime.GOOS == "windows", func() error { return rulefs.WriteJSON(name, value) })
}

// Windows can briefly deny FileRenameInfoEx on a writable, existing index
// during a burst. Only that failed pre-commit replacement is safe to repeat.
// An open, flush, permission or marker failure must keep its original meaning.
func publishMetadata(name string, windows bool, write func() error) error {
	err := sharingRetry(write, windows)
	if !windows || err == nil {
		return err
	}
	delays := []time.Duration{10 * time.Millisecond}
	if filepath.Base(name) == "index.json" {
		// The recorder owns the index outside the GUI thread. Native burst
		// tests also found longer denials around 600 ms. Keep the total
		// delay below the 750 ms observation budget and fail if still denied.
		delays = append(delays, 40*time.Millisecond, 160*time.Millisecond, 440*time.Millisecond)
	}
	for i, delay := range delays {
		if !deniedReplacement(err, name) {
			return err
		}
		time.Sleep(delay)
		err = write()
		log.Printf("intent_metadata_replace_denied index=%t attempt=%d delay_ms=%d recovered=%t", filepath.Base(name) == "index.json", i+1, delay.Milliseconds(), err == nil)
		if err == nil {
			break
		}
	}
	return err
}

func deniedReplacement(err error, name string) bool {
	var link *os.LinkError
	if !errors.As(err, &link) || !errors.Is(link.Err, syscall.Errno(5)) ||
		link.New != name || filepath.Dir(link.Old) != filepath.Dir(name) || !strings.HasPrefix(filepath.Base(link.Old), ".pending-") {
		return false
	}
	info, statErr := os.Lstat(name)
	return statErr == nil && info.Mode().IsRegular() && info.Mode().Perm()&0200 != 0
}

// Keep receipt and follow-up storage bounded by the same journal as the
// snapshots. Only remove artifacts in our own exact naming scheme.
func (s *Store) pruneDeliveryFiles() error {
	retained := make(map[string]bool)
	for _, b := range s.index.Batches {
		retained[b.ID] = true
	}
	for _, sub := range []string{"receipts", "watch"} {
		dir := filepath.Join(s.dir, sub)
		if err := ruleinventory.Directory(dir); err != nil {
			return err
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, file := range files {
			if !file.Type().IsRegular() {
				continue
			}
			name := file.Name()
			if sub == "watch" {
				name = strings.TrimSuffix(name, ".part")
			}
			id, ok := strings.CutSuffix(name, ".json")
			if sub == "watch" && !ok {
				var image string
				id, image, ok = strings.Cut(name, "-")
				ok = ok && strings.HasSuffix(image, ".jpg") && validID(strings.TrimSuffix(image, ".jpg"))
			}
			if !ok || !validID(id) || retained[id] {
				continue
			}
			if err = sharingRetry(func() error { return os.Remove(filepath.Join(dir, file.Name())) }, runtime.GOOS == "windows"); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
