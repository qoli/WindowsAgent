package eventstream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

// JSONL is authoritative. A single writer, serialized by Store.mu, also owns
// the uncommitted tail of a rebuildable index. A crash loses at most one
// batch of index updates; it cannot remove an acknowledged JSONL record.
const (
	indexFile    = "journal-v1.bolt"
	indexBatch   = 256
	actionStream = "action.runs"
)

var (
	records      = []byte("records")
	streams      = []byte("streams")
	correlations = []byte("correlations")
	segments     = []byte("segments")
	pending      = []byte("pending")
	completed    = []byte("completed")
)

type journalIndex struct {
	db    *bolt.DB
	tx    *bolt.Tx
	dirty int
}

func openIndex(root string) (*journalIndex, error) {
	db, err := bolt.Open(filepath.Join(root, indexFile), 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, fmt.Errorf("open exclusive journal index: %w", err)
	}
	idx := &journalIndex{db: db}
	idx.tx, err = db.Begin(true)
	if err == nil {
		for _, name := range [][]byte{records, streams, correlations, segments, pending, completed} {
			if _, err = idx.tx.CreateBucketIfNotExists(name); err != nil {
				break
			}
		}
	}
	if err != nil {
		return nil, errors.Join(err, idx.close())
	}
	return idx, nil
}
func (i *journalIndex) close() error {
	var err error
	if i.tx != nil {
		err = i.tx.Rollback()
		i.tx = nil
	}
	return errors.Join(err, i.db.Close())
}

func u64(value uint64) []byte           { return binary.BigEndian.AppendUint64(nil, value) }
func streamPrefix(stream string) []byte { return []byte(stream + "\x00") }

func (i *journalIndex) latest(stream, id string) (uint64, error) {
	raw := i.tx.Bucket(correlations).Get(append(streamPrefix(stream), id...))
	if raw == nil {
		return 0, nil
	}
	if len(raw) != 8 {
		return 0, errors.New("invalid journal correlation index")
	}
	return binary.BigEndian.Uint64(raw), nil
}

func (i *journalIndex) add(event Event, segment uint64, offset int64, line []byte) error {
	key := u64(event.Sequence)
	value := binary.BigEndian.AppendUint64(u64(segment), uint64(offset))
	value = binary.BigEndian.AppendUint32(value, uint32(len(line)))
	digest := sha256.Sum256(line)
	if err := i.tx.Bucket(records).Put(key, append(value, digest[:]...)); err != nil {
		return err
	}
	if err := i.tx.Bucket(streams).Put(append(streamPrefix(event.Stream), key...), nil); err != nil {
		return err
	}
	i.dirty++
	if event.CorrelationID == "" {
		return nil
	}
	if err := i.tx.Bucket(correlations).Put(append(streamPrefix(event.Stream), event.CorrelationID...), key); err != nil {
		return err
	}
	if event.Stream != actionStream {
		return nil
	}
	id := []byte(event.CorrelationID)
	active := i.tx.Bucket(pending)
	switch event.Type {
	case "action.started":
		return active.Put(id, key)
	case "action.completed", "action.cancelled", "action.failed":
		first := active.Get(id)
		if first != nil {
			if len(first) != 8 {
				return errors.New("invalid Action start index")
			}
			pair := append(bytes.Clone(first), key...)
			if err := i.tx.Bucket(completed).Put(id, pair); err != nil {
				return err
			}
			return active.Delete(id)
		}
	}
	return nil
}

// point references an exact, checksummed line of a particular segment.
type point struct {
	first  uint64
	offset int64
	length uint32
	digest [sha256.Size]byte
}

func (i *journalIndex) point(seq uint64) (point, error) {
	raw := i.tx.Bucket(records).Get(u64(seq))
	if len(raw) != 20+sha256.Size {
		return point{}, fmt.Errorf("journal index missing sequence %d", seq)
	}
	p := point{first: binary.BigEndian.Uint64(raw), offset: int64(binary.BigEndian.Uint64(raw[8:])), length: binary.BigEndian.Uint32(raw[16:])}
	if p.first == 0 || p.first > seq || p.offset < 0 || p.length == 0 || p.length > MaxEventBytes {
		return point{}, fmt.Errorf("invalid journal offset at sequence %d", seq)
	}
	copy(p.digest[:], raw[20:])
	return p, nil
}
func (p point) read(f *os.File) ([]byte, error) {
	line := make([]byte, int(p.length))
	if _, err := f.ReadAt(line, p.offset); err != nil {
		return nil, fmt.Errorf("read journal offset %d: %w", p.offset, err)
	}
	if sha256.Sum256(line) != p.digest {
		return nil, fmt.Errorf("journal checksum mismatch at offset %d", p.offset)
	}
	return line, nil
}

// One read-only handle per segment visited, closed before the next one.
func (s *Store) readLocked(ctx context.Context, seqs []uint64, stream string) ([]Event, error) {
	out := make([]Event, 0, len(seqs))
	var first uint64
	var f *os.File
	defer func() {
		if f != nil && f != s.file {
			f.Close()
		}
	}()
	for _, seq := range seqs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := s.index.point(seq)
		if err != nil {
			return nil, err
		}
		if first != p.first {
			if f != nil && f != s.file {
				f.Close()
			}
			first = p.first
			f = s.file
			if first != s.first {
				f, err = os.Open(s.segmentName(first))
				if err != nil {
					return nil, err
				}
			}
		}
		line, err := p.read(f)
		if err != nil {
			return nil, err
		}
		event, err := decodeJournalRecord(line, seq)
		if err != nil {
			return nil, fmt.Errorf("replay sequence %d: %w", seq, err)
		}
		if stream != "" && event.Stream != stream {
			return nil, fmt.Errorf("journal stream index mismatch at sequence %d", seq)
		}
		out = append(out, event)
	}
	return out, nil
}

func (i *journalIndex) streamPage(after, last uint64, stream string, limit int) ([]uint64, uint64, error) {
	prefix := streamPrefix(stream)
	c := i.tx.Bucket(streams).Cursor()
	seqs := make([]uint64, 0, limit)
	for k, _ := c.Seek(append(bytes.Clone(prefix), u64(after+1)...)); bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		if len(k) != len(prefix)+8 {
			return nil, 0, errors.New("malformed stream key")
		}
		if len(seqs) == limit {
			return seqs, seqs[len(seqs)-1], nil
		}
		seq := binary.BigEndian.Uint64(k[len(prefix):])
		if seq <= after || seq > last {
			return nil, 0, errors.New("invalid stream cursor")
		}
		seqs = append(seqs, seq)
	}
	return seqs, last, nil
}

// ActionEvents references only the start and the latest durable record.
// Terminal outputs stay in their original JSONL records.
type ActionEvents struct {
	Started Event `json:"started"`
	Last    Event `json:"last"`
}

func (s *Store) LookupAction(ctx context.Context, id string) (*ActionEvents, error) {
	if err := validateIdentifier("correlationId", id, true); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.available(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var start, last uint64
	k := []byte(id)
	if first := s.index.tx.Bucket(pending).Get(k); first != nil {
		if len(first) != 8 {
			return nil, errors.New("invalid Action start index")
		}
		start = binary.BigEndian.Uint64(first)
		var err error
		last, err = s.index.latest(actionStream, id)
		if err != nil {
			return nil, err
		}
	} else {
		raw := s.index.tx.Bucket(completed).Get(k)
		if raw == nil {
			return nil, nil
		}
		if len(raw) != 16 {
			return nil, errors.New("invalid Action history index")
		}
		start, last = binary.BigEndian.Uint64(raw), binary.BigEndian.Uint64(raw[8:])
	}
	if start == 0 || last < start || last > s.lastSequence {
		return nil, errors.New("invalid Action history bounds")
	}
	events, err := s.readLocked(ctx, []uint64{start, last}, actionStream)
	if err != nil {
		return nil, err
	}
	if events[0].Type != "action.started" || events[0].CorrelationID != id || events[1].CorrelationID != id {
		return nil, errors.New("Action correlation index mismatch")
	}
	return &ActionEvents{Started: events[0], Last: events[1]}, nil
}

func (s *Store) PendingActions(ctx context.Context, after string) ([]string, error) {
	if after != "" {
		if err := validateIdentifier("after", after, true); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.available(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := s.index.tx.Bucket(pending).Cursor()
	ids := make([]string, 0)
	for k, _ := c.Seek([]byte(after)); k != nil && len(ids) < DefaultReplayLimit; k, _ = c.Next() {
		if id := string(k); id > after {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
