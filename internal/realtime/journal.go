package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/episodelive"
	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/journalstore"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var ErrJournal = errors.New("REALTIME_EVIDENCE_STORAGE")

// The journal is private. Only the owner writes frames. Binding and
// invocation records can arrive from the producer and the tool worker.
type Journal struct {
	root     string
	meta     journalstore.Metadata
	start    time.Time
	mu       sync.Mutex
	events   *os.File
	sequence uint64
	saved    map[string]bool
	withdraw func()
}

// NewJournal publishes a directory link under an existing private parent.
// The caller can remove its workspace without removing the journal.
// Resolve parent symlinks before checking the checkout boundary.
func NewJournal(dir string) (*Journal, error) {
	return NewTaskJournal(dir, journalstore.Options{})
}

func NewTaskJournal(dir string, options journalstore.Options) (*Journal, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, ErrJournal
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return nil, ErrJournal
	}
	for p := parent; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); !os.IsNotExist(err) {
			return nil, ErrJournal
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	alias := filepath.Join(parent, filepath.Base(dir))
	if _, err = os.Lstat(alias); !os.IsNotExist(err) {
		return nil, ErrJournal
	}
	root, meta, err := journalstore.Allocate(alias, options)
	if err != nil {
		return nil, fmt.Errorf("%w: allocate journal: %w", ErrJournal, err)
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(root)
		}
	}()
	if err = os.Mkdir(filepath.Join(root, "pixels"), 0700); err != nil {
		return nil, ErrJournal
	}
	j := &Journal{root: root, meta: meta, start: time.Now(), saved: make(map[string]bool)}
	if err = j.document("journal.json", meta); err != nil {
		return nil, err
	}
	j.events, err = os.OpenFile(filepath.Join(root, "events.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, ErrJournal
	}
	if err = os.Symlink(root, alias); err != nil {
		j.events.Close()
		return nil, fmt.Errorf("%w: publish output link: %w", ErrJournal, err)
	}
	published = true
	withdraw, discoveryErr := episodelive.Announce(root)
	if discoveryErr != nil {
		fmt.Fprintln(os.Stderr, "Inspector discovery unavailable:", discoveryErr)
	}
	j.withdraw = withdraw
	return j, nil
}

func (j *Journal) Task() journalstore.Task { return j.meta.Task }

func (j *Journal) ID() string { return j.meta.ID }

func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.withdraw != nil {
		defer j.withdraw()
		j.withdraw = nil
	}
	syncErr := j.events.Sync()
	if err := j.events.Close(); err != nil || syncErr != nil {
		return ErrJournal
	}
	closed := time.Now().UTC()
	j.meta.Closed = &closed
	return j.document("journal.json", j.meta)
}

func (j *Journal) Record(event string, data any) error {
	return j.appendEvent(event, data, true)
}

// Progress is visible immediately and synced with the next durable event.
func (j *Journal) appendEvent(event string, data any, durable bool) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sequence++
	row := struct {
		Sequence  uint64    `json:"sequence"`
		At        time.Time `json:"at"`
		ElapsedMS float64   `json:"elapsedMs"`
		Event     string    `json:"event"`
		Data      any       `json:"data"`
	}{j.sequence, time.Now().UTC(), milliseconds(j.start), event, data}
	if err := json.NewEncoder(j.events).Encode(row); err != nil || durable && j.events.Sync() != nil {
		return ErrJournal
	}
	return nil
}

func milliseconds(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }

func (j *Journal) write(name string, value func(*os.File) error) error {
	f, err := os.CreateTemp(j.root, ".partial-")
	if err != nil {
		return ErrJournal
	}
	defer os.Remove(f.Name())
	err = value(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return ErrJournal
	}
	if err = os.Rename(f.Name(), filepath.Join(j.root, name)); err != nil {
		return ErrJournal
	}
	return nil
}

func (j *Journal) document(name string, data any) error {
	return j.write(name, func(f *os.File) error {
		encoder := json.NewEncoder(f)
		encoder.SetIndent("", "  ")
		return encoder.Encode(data)
	})
}

// Keep unmarked full-screen evidence. The file name identifies the original
// bottom-up BGRX payload, not the bytes of the PNG.
func (j *Journal) picture(h evidencepull.Header, proof bool) error {
	if !proof && j.saved[h.SHA256] {
		return nil
	}
	w, height := h.Width, h.Height
	if w < 1 || height < 1 || w > videocapture.MaxNativePixels/height || len(h.Pixels) != 4*w*height || fmt.Sprintf("%x", sha256.Sum256(h.Pixels)) != h.SHA256 {
		return ErrJournal
	}
	name := filepath.Join("pixels", h.SHA256+".png")
	if proof {
		name = "proof.png"
	}
	err := j.write(name, func(f *os.File) error {
		rgba := image.NewRGBA(image.Rect(0, 0, w, height))
		for y := range height {
			start := (height - 1 - y) * w * 4
			src := h.Pixels[start : start+4*w]
			dst := rgba.Pix[y*rgba.Stride:][:4*w]
			for x := 0; x < len(src); x += 4 {
				dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], 255
			}
		}
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		return enc.Encode(f, rgba)
	})
	if err == nil && !proof {
		j.saved[h.SHA256] = true
	}
	return err
}

func (j *Journal) checkStop() error {
	_, err := os.Lstat(filepath.Join(j.root, "STOP"))
	if err == nil {
		return context.Canceled
	}
	if !os.IsNotExist(err) {
		return ErrJournal
	}
	return nil
}

// STOP must also interrupt a blocked pull or native generation.
func (j *Journal) Watch(ctx context.Context) (context.Context, func()) {
	life, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(75 * time.Millisecond)
		defer ticker.Stop()
		for {
			if err := j.checkStop(); err != nil {
				cancel(err)
				return
			}
			select {
			case <-life.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return life, func() { cancel(nil); <-done }
}
