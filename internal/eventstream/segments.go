package eventstream

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultSegmentEvents = 1024
	segmentBytes         = 16 << 20
)

type Options struct {
	// A segment rolls before the next append once either bound is reached.
	SegmentEvents uint64
	// ReplayWindow controls cursor eligibility only. Zero retains all
	// cursors. Neither setting deletes evidence or expires Action status.
	ReplayWindow uint64
}

type checkpoint struct {
	Last     uint64 `json:"last"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func Open(root string) (*Store, error) { return OpenWithOptions(root, Options{}) }

func OpenWithOptions(root string, opts Options) (*Store, error) {
	if root == "" || !filepath.IsAbs(root) {
		return nil, errors.New("event journal root must be an absolute path")
	}
	if opts.SegmentEvents == 0 {
		opts.SegmentEvents = DefaultSegmentEvents
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, fmt.Errorf("create event journal root: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve event journal root: %w", err)
	}
	idx, err := openIndex(canonical)
	if err != nil {
		return nil, err
	}
	s := &Store{root: canonical, index: idx, options: opts, notify: make(chan struct{}), now: time.Now, random: rand.Reader}
	if err = s.loadSegments(); err != nil {
		if s.file != nil {
			_ = s.file.Close()
		}
		return nil, errors.Join(fmt.Errorf("validate event journal: %w", err), idx.close())
	}
	return s, nil
}

// Keep the original file as the first segment so existing journals can
// be upgraded without rewriting or renaming a single committed record.
func (s *Store) segmentName(first uint64) string {
	if first == 1 {
		return filepath.Join(s.root, JournalFilename)
	}
	return filepath.Join(s.root, fmt.Sprintf("events-%020d.jsonl", first))
}

func (s *Store) loadSegments() error {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	starts := make([]uint64, 0)
	files := map[uint64]bool{}
	for _, entry := range entries {
		name := entry.Name()
		first := uint64(1)
		if name != JournalFilename {
			if !strings.HasPrefix(name, "events-") || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			first, err = strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, "events-"), ".jsonl"), 10, 64)
			if err != nil || first <= 1 || filepath.Base(s.segmentName(first)) != name {
				return fmt.Errorf("invalid event segment name %q", name)
			}
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("non-regular journal file %q", name)
		}
		starts = append(starts, first)
		files[first] = true
	}
	// Missing sealed files are corruption, not implicit cursor expiry.
	if err = s.index.tx.Bucket(segments).ForEach(func(k, _ []byte) error {
		if len(k) != 8 || !files[binary.BigEndian.Uint64(k)] {
			return errors.New("checkpointed journal segment missing")
		}
		return nil
	}); err != nil {
		return err
	}
	if len(starts) == 0 {
		return s.createSegment()
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i] < starts[j] })
	for pos, first := range starts {
		if first != s.lastSequence+1 {
			return fmt.Errorf("journal segment starts at %d, expected %d", first, s.lastSequence+1)
		}
		sealed := pos+1 < len(starts)
		s.first, s.size = first, 0
		flags := os.O_RDWR | os.O_APPEND
		if sealed {
			flags = os.O_RDONLY
		}
		s.file, err = os.OpenFile(s.segmentName(first), flags, 0600)
		if err != nil {
			return err
		}
		if err = s.loadSegment(); err != nil {
			return fmt.Errorf("segment %d: %w", first, err)
		}
		if sealed {
			if s.size == 0 {
				return errors.New("empty intermediate journal segment")
			}
			if err = s.checkpoint(); err != nil {
				return err
			}
			if err = s.file.Close(); err != nil {
				return err
			}
			s.file = nil
		}
	}
	return nil
}

func (s *Store) loadSegment() error {
	info, err := s.file.Stat()
	if err != nil {
		return err
	}
	if raw := s.index.tx.Bucket(segments).Get(u64(s.first)); raw != nil {
		var cp checkpoint
		if err := decodeStrict(raw, &cp); err != nil {
			return err
		}
		if cp.Last < s.first || cp.Size <= 0 || cp.Size > info.Size() {
			return errors.New("invalid or truncated journal checkpoint")
		}
		// A timestamp change at the same size requires checking every indexed record.
		// For growth, verify the last indexed record before reading the new tail.
		if cp.Size == info.Size() && cp.Modified != info.ModTime().UnixNano() {
			for seq := s.first; seq <= cp.Last; seq++ {
				p, err := s.index.point(seq)
				if err != nil {
					return err
				}
				if _, err = p.read(s.file); err != nil {
					return err
				}
			}
		}
		if cp.Size < info.Size() {
			p, err := s.index.point(cp.Last)
			if err != nil {
				return err
			}
			if p.first != s.first || p.offset+int64(p.length) != cp.Size {
				return errors.New("checkpoint boundary differs from record index")
			}
			if _, err = p.read(s.file); err != nil {
				return err
			}
		}
		s.lastSequence, s.size = cp.Last, cp.Size
	}
	if s.size == info.Size() {
		return nil
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(s.file, s.size, info.Size()-s.size), MaxEventBytes)
	for s.size < info.Size() {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("event record %d is not newline terminated", s.lastSequence+1)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("event record exceeds %d bytes", MaxEventBytes)
		}
		if err != nil {
			return err
		}
		event, err := decodeJournalRecord(line, s.lastSequence+1)
		if err != nil {
			return fmt.Errorf("event record %d: %w", s.lastSequence+1, err)
		}
		if err := s.indexRecord(event, line); err != nil {
			return err
		}
		s.replayed++
	}
	return nil
}

func (s *Store) indexRecord(event Event, line []byte) error {
	if err := s.index.add(event, s.first, s.size, line); err != nil {
		return err
	}
	s.lastSequence = event.Sequence
	s.size += int64(len(line))
	if s.index.dirty >= indexBatch {
		return s.checkpoint()
	}
	return nil
}

func (s *Store) checkpoint() error {
	if s.index.dirty == 0 {
		return nil
	}
	info, err := s.file.Stat()
	if err != nil {
		return err
	}
	if info.Size() < s.size {
		return errors.New("journal shorter than pending checkpoint")
	}
	data, err := json.Marshal(checkpoint{Last: s.lastSequence, Size: s.size, Modified: info.ModTime().UnixNano()})
	if err != nil {
		return err
	}
	if err := s.index.tx.Bucket(segments).Put(u64(s.first), data); err != nil {
		return err
	}
	tx := s.index.tx
	s.index.tx = nil
	if err := tx.Commit(); err != nil {
		return err
	}
	s.index.dirty = 0
	s.index.tx, err = s.index.db.Begin(true)
	return err
}

func (s *Store) createSegment() error {
	s.first, s.size = s.lastSequence+1, 0
	f, err := os.OpenFile(s.segmentName(s.first), os.O_CREATE|os.O_EXCL|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	s.file = f
	return nil
}

func (s *Store) rotate() error {
	if err := s.checkpoint(); err != nil {
		return err
	}
	if err := s.file.Close(); err != nil {
		return err
	}
	s.file = nil
	return s.createSegment()
}
