package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"
)

const startupScanLimit = 4

type OpenStats struct {
	ScanMS   int64 `json:"scanMs"`
	Segments int   `json:"segments"`
	Workers  int   `json:"workers"`
}

func (s *Store) walkManifests(ctx context.Context, visit func(string) error) error {
	return filepath.WalkDir(filepath.Join(s.root, "segments"), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("evidence manifest %s is not a regular file", entry.Name())
		}
		return visit(path)
	})
}

func (s *Store) readManifest(path string) (SegmentManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SegmentManifest{}, err
	}
	var segment SegmentManifest
	name := filepath.Base(path)
	if err = json.Unmarshal(data, &segment); err != nil {
		return SegmentManifest{}, fmt.Errorf("decode evidence video segment %s: %w", name, err)
	}
	if err = validateSegment(segment, name, s.config.TargetExecutable); err != nil {
		return SegmentManifest{}, err
	}
	return segment, nil
}

// Validate every committed manifest with the same decoder as an export. Keep
// only the validated interval for the overlap check, never the whole archive.
// Entries are dispatched in walk order. An error stops new work and the
// earliest failing entry wins, even if later reads finish first.
func (s *Store) scanCommitted(ctx context.Context, stats *OpenStats) (time.Time, error) {
	started := time.Now()
	defer func() { stats.ScanMS = time.Since(started).Milliseconds() }()
	type entry struct {
		path       string
		start, end time.Time
		err        error
	}
	var entries []entry
	if err := s.walkManifests(ctx, func(path string) error {
		entries = append(entries, entry{path: path})
		return nil
	}); err != nil {
		return time.Time{}, err
	}
	stats.Segments = len(entries)
	stats.Workers = min(startupScanLimit, runtime.GOMAXPROCS(0), len(entries))
	if len(entries) == 0 {
		return time.Time{}, ctx.Err()
	}
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan *entry)
	var wg sync.WaitGroup
	for i := 0; i < stats.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				segment, err := s.readManifest(job.path)
				if err != nil {
					job.err = err
					cancel()
					return
				}
				job.start, job.end = segment.Start, segment.End
			}
		}()
	}
dispatch:
	for i := range entries {
		select {
		case jobs <- &entries[i]:
		case <-stop.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	for _, e := range entries {
		if e.err != nil {
			return time.Time{}, e.err
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].start.Before(entries[j].start) })
	for i := 1; i < len(entries); i++ {
		if entries[i].start.Before(entries[i-1].end) {
			return time.Time{}, errors.New("committed evidence video segments overlap")
		}
	}
	return entries[len(entries)-1].end, nil
}
