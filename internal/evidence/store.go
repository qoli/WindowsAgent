package evidence

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// Schema 3 remains readable and is used for 1 FPS recordings. Schema 4
// records a continuous rational timeline, including explicit subsecond gaps.
const MultiRateSchemaVersion = 4

func segmentVersion(fps int) uint32 {
	if fps == 1 {
		return SchemaVersion
	}
	return MultiRateSchemaVersion
}

func segmentBase(start, end time.Time) string {
	const layout = "20060102T150405.999999999Z"
	return start.Format(layout) + "-" + end.Format(layout)
}

type Record struct {
	// Each UTC second projects at most one accepted frame. ScheduledAt
	// remains the exact recording slot, including any earlier gaps.
	EventAt              *time.Time           `json:"eventAt,omitempty"`
	Source               *videocapture.Source `json:"source,omitempty"`
	ForegroundError      string               `json:"foregroundError,omitempty"`
	SchemaVersion        uint32               `json:"schemaVersion"`
	Kind                 string               `json:"kind"`
	ScheduledAt          time.Time            `json:"scheduledAt"`
	ObservedAt           time.Time            `json:"observedAt,omitempty"`
	Sequence             uint64               `json:"sequence,omitempty"`
	ForegroundExecutable string               `json:"foregroundExecutable,omitempty"`
	Gap                  *GapEvidence         `json:"gap,omitempty"`
}

type GapEvidence struct {
	Stage string `json:"stage"`
	Error string `json:"error"`
}

type VideoFormat struct {
	Width           int
	Height          int
	FramesPerSecond int
	Bitrate         uint32
}

type SegmentEncoder interface {
	// Pixel buffers are immutable even after a canceled write.
	// Index one is the first real frame. Internal gaps advance the index.
	WriteFrame(context.Context, uint64, []byte) error
	Finalize(context.Context) error
}

type EncoderFactory interface {
	Open(string, VideoFormat) (SegmentEncoder, error)
}

type EncoderFactoryFunc func(string, VideoFormat) (SegmentEncoder, error)

func (f EncoderFactoryFunc) Open(path string, format VideoFormat) (SegmentEncoder, error) {
	return f(path, format)
}

type VideoArtifact struct {
	FirstFrameAt *time.Time `json:"firstFrameAt,omitempty"`
	File         string     `json:"file"`
	ContentType  string     `json:"contentType"`
	Bytes        int64      `json:"bytes"`
	SHA256       string     `json:"sha256"`
}

type SegmentManifest struct {
	RunID           string         `json:"runId,omitempty"`
	SchemaVersion   uint32         `json:"schemaVersion"`
	Start           time.Time      `json:"start"`
	End             time.Time      `json:"end"`
	CommittedAt     time.Time      `json:"committedAt"`
	Codec           string         `json:"codec"`
	Container       string         `json:"container"`
	Width           int            `json:"width"`
	Height          int            `json:"height"`
	FramesPerSecond int            `json:"framesPerSecond"`
	FrameCount      int            `json:"frameCount"`
	GapCount        int            `json:"gapCount"`
	Video           *VideoArtifact `json:"video,omitempty"`
	Records         []Record       `json:"records"`
}

type Manifest struct {
	SchemaVersion uint32            `json:"schemaVersion"`
	From          time.Time         `json:"from"`
	To            time.Time         `json:"to"`
	SnapshotAt    time.Time         `json:"snapshotAt"`
	FrameCount    int               `json:"frameCount"`
	GapCount      int               `json:"gapCount"`
	MissingCount  int               `json:"missingCount"`
	MissingSlots  []time.Time       `json:"missingSlots"`
	Segments      []SegmentManifest `json:"segments"`
}

type Archive struct {
	Path     string
	Filename string
	Manifest Manifest
}

type openSegment struct {
	firstFrame  int
	writeFailed bool
	order       sourceOrder
	eventSecond time.Time
	fps         int
	runID       string
	start       time.Time
	boundaryEnd time.Time
	last        time.Time
	records     []Record
	partialPath string
	encoder     SegmentEncoder
}

type sourceOrder struct {
	sequence uint64
	stamp    int64
}

// The recording clock and the compositor clock have different origins.
// Validate each on its own timeline, both before encoding and on reopen.
func (last sourceOrder) advance(seq uint64, src *videocapture.Source, start, end time.Time, fps int) (sourceOrder, error) {
	if src == nil && fps == 1 {
		// Earlier schema 3 recorders only persisted sequence and observedAt.
		return last, nil
	}
	if src == nil || seq <= last.sequence || src.SystemRelativeTime <= last.stamp ||
		src.CaptureSlot.Location() != time.UTC || src.CaptureSlot.Before(start) || !src.CaptureSlot.Before(end) ||
		src.StartedAt.IsZero() || src.ReadyAt.IsZero() || src.Width < 1 || src.Height < 1 || src.Epoch == 0 {
		return last, errors.New("recording frame must have an advancing source observation within its slot")
	}
	if miss := src.FirstMiss; miss != nil && (miss.At.Location() != time.UTC || miss.At.Before(start) ||
		!miss.At.Before(src.CaptureSlot) || miss.Stage == "" || miss.Error == "" || len(miss.Error) > 2048) {
		return last, errors.New("invalid first capture miss for recording slot")
	}
	return sourceOrder{seq, src.SystemRelativeTime}, nil
}

type Store struct {
	root       string
	config     Config
	factory    EncoderFactory
	mu         sync.Mutex
	contact    chan struct{}
	current    *openSegment
	lastSample time.Time
	available  time.Time
}

var ErrRangeNotCommitted = errors.New("evidence range includes uncommitted recording")

func OpenStore(root string, config Config, factory EncoderFactory) (*Store, error) {
	return OpenStoreWithStats(root, config, factory, &OpenStats{})
}

func OpenStoreWithStats(root string, config Config, factory EncoderFactory, stats *OpenStats) (*Store, error) {
	if stats == nil {
		return nil, errors.New("evidence startup metrics are required")
	}
	*stats = OpenStats{}
	if !filepath.IsAbs(root) {
		return nil, errors.New("evidence data root must be absolute")
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if factory == nil {
		return nil, errors.New("evidence segment encoder factory is required")
	}
	for _, dir := range []string{filepath.Join(root, "segments"), filepath.Join(root, "exports")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create evidence video directory: %w", err)
		}
	}
	store := &Store{root: root, config: config, factory: factory, contact: make(chan struct{}, 1)}
	available, err := store.scanCommitted(context.Background(), stats)
	if err != nil {
		return nil, fmt.Errorf("scan committed evidence segments: %w", err)
	}
	store.available = available
	return store, nil
}

func (s *Store) Append(ctx context.Context, sample videocapture.Sample) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	if err := sample.Validate(); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fps := sample.RecordingFPS
	if fps == 0 {
		fps = int(s.config.Recording.FramesPerSecond)
	}
	if !videocapture.ValidFPS(fps) {
		return Record{}, ErrRateInvalid
	}
	if sample.ScheduledAt.Before(s.available) || (!s.lastSample.IsZero() && !sample.ScheduledAt.After(s.lastSample)) {
		return Record{}, errors.New("evidence video samples must advance by UTC slot")
	}
	boundaryStart := alignedSegmentStart(sample.ScheduledAt, s.segmentDuration())
	if s.current == nil {
		if sample.ScheduledAt.Nanosecond() != 0 {
			return Record{}, errors.New("evidence segment must start on a UTC second")
		}
		s.current = &openSegment{start: sample.ScheduledAt, fps: fps, runID: sample.RunID, boundaryEnd: boundaryStart.Add(s.segmentDuration()), records: make([]Record, 0, int(s.config.Recording.SegmentSeconds)*fps)}
	}
	segment := s.current
	if segment.writeFailed {
		return Record{}, errors.New("evidence segment encoder has already failed")
	}
	if fps != segment.fps || sample.RunID != segment.runID || !sample.ScheduledAt.Equal(segment.next()) {
		return Record{}, errors.New("evidence segment requires one sample or explicit gap per recording slot of the same run and rate")
	}
	record := Record{SchemaVersion: segmentVersion(fps), ScheduledAt: sample.ScheduledAt}
	if sample.Frame == nil {
		record.Kind = "gap"
		record.Gap = &GapEvidence{Stage: sample.Stage, Error: boundedError(sample.Err)}
	} else {
		end := segment.start.Add(videocapture.Offset(len(segment.records)+1, fps))
		order, err := segment.order.advance(sample.Frame.Sequence, sample.Frame.Source, sample.ScheduledAt, end, fps)
		if err != nil {
			return Record{}, err
		}
		if s.current.encoder == nil {
			partial, err := s.newPartialPath(s.current.start)
			if err != nil {
				return Record{}, err
			}
			format := VideoFormat{Width: int(s.config.Recording.Width), Height: int(s.config.Recording.Height), FramesPerSecond: fps, Bitrate: s.config.Recording.Bitrate}
			encoder, err := s.factory.Open(partial, format)
			if err != nil {
				return Record{}, fmt.Errorf("open Media Foundation evidence segment: %w", err)
			}
			s.current.partialPath, s.current.encoder = partial, encoder
			segment.firstFrame = len(segment.records)
		}
		frameIndex := uint64(len(segment.records)-segment.firstFrame) + 1
		if err := s.current.encoder.WriteFrame(ctx, frameIndex, sample.Frame.Pixels); err != nil {
			segment.writeFailed = true
			return Record{}, fmt.Errorf("encode evidence video frame: %w", err)
		}
		segment.order = order
		record.Kind = "frame"
		if second := sample.ScheduledAt.Truncate(time.Second); !second.Equal(segment.eventSecond) {
			segment.eventSecond = second
			record.EventAt = timePointer(second)
		}
		record.Source = sample.Frame.Source
		record.ObservedAt = sample.Frame.ObservedAt
		record.Sequence = sample.Frame.Sequence
		record.ForegroundExecutable = sample.Frame.ForegroundExecutable
		record.ForegroundError = sample.Frame.ForegroundError
	}
	s.current.records = append(s.current.records, record)
	s.current.last = sample.ScheduledAt
	s.lastSample = sample.ScheduledAt
	if s.current.next().Equal(s.current.boundaryEnd) {
		if err := s.finalizeLocked(ctx, s.current.boundaryEnd); err != nil {
			return Record{}, err
		}
	}
	return record, nil
}

func (s *openSegment) next() time.Time {
	return s.start.Add(videocapture.Offset(len(s.records), s.fps))
}

func (s *Store) Close(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil
	}
	if s.current.writeFailed {
		// The last write may have partially reached Media Foundation. Release
		// its worker, but never publish this segment or reuse the encoder.
		encoder := s.current.encoder
		s.current = nil
		return encoder.Finalize(ctx)
	}
	if len(s.current.records) == 0 {
		s.current = nil
		return nil
	}
	return s.finalizeLocked(ctx, s.current.next())
}

func (s *Store) AvailableThrough() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

func (s *Store) finalizeLocked(ctx context.Context, end time.Time) error {
	segment := s.current
	// Finalization is one-shot. A subsequent run must never retry an
	// uncertain write, failed rename or failed durable commit.
	s.current = nil
	if segment == nil || segment.last.IsZero() || !segment.start.Before(end) {
		return errors.New("evidence segment cannot finalize without ordered samples")
	}
	manifest := SegmentManifest{SchemaVersion: segmentVersion(segment.fps), RunID: segment.runID, Start: segment.start, End: end, CommittedAt: time.Now().UTC(), Codec: s.config.Recording.Codec, Container: s.config.Recording.Container, Width: int(s.config.Recording.Width), Height: int(s.config.Recording.Height), FramesPerSecond: segment.fps, Records: append([]Record(nil), segment.records...)}
	for _, record := range manifest.Records {
		if record.Kind == "frame" {
			manifest.FrameCount++
		} else {
			manifest.GapCount++
		}
	}
	base := segmentBase(manifest.Start, manifest.End)
	dir := s.segmentDirectory(manifest.Start)
	if segment.encoder != nil {
		if err := segment.encoder.Finalize(ctx); err != nil {
			return fmt.Errorf("finalize Media Foundation evidence segment: %w", err)
		}
		if err := syncFile(segment.partialPath); err != nil {
			return err
		}
		finalVideo := filepath.Join(dir, base+".mp4")
		if err := os.Rename(segment.partialPath, finalVideo); err != nil {
			return fmt.Errorf("commit evidence video segment: %w", err)
		}
		bytes, digest, err := fileIntegrity(finalVideo)
		if err != nil {
			return err
		}
		manifest.Video = &VideoArtifact{File: filepath.Base(finalVideo), ContentType: "video/mp4", Bytes: bytes, SHA256: digest,
			FirstFrameAt: timePointer(segment.records[segment.firstFrame].ScheduledAt)}
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err = writeAtomic(filepath.Join(dir, base+".json"), data, 0o600); err != nil {
		return err
	}
	s.available = manifest.End
	return nil
}

func (s *Store) CreateArchive(ctx context.Context, from, to time.Time) (Archive, error) {
	from, to = from.UTC(), to.UTC()
	if from.IsZero() || to.IsZero() || !from.Before(to) {
		return Archive{}, errors.New("evidence range requires from before to")
	}
	if err := s.requireCommittedRange(from, to); err != nil {
		return Archive{}, err
	}
	segments, err := s.listSegments(ctx, from, to)
	if err != nil {
		return Archive{}, err
	}
	manifest := Manifest{SchemaVersion: SchemaVersion, From: from, To: to, SnapshotAt: time.Now().UTC(), MissingSlots: make([]time.Time, 0), Segments: segments}
	present := make(map[time.Time]bool)
	for _, segment := range segments {
		manifest.SchemaVersion = max(manifest.SchemaVersion, segment.SchemaVersion)
		for _, record := range segment.Records {
			if record.ScheduledAt.Before(from) || !record.ScheduledAt.Before(to) {
				continue
			}
			if record.ScheduledAt.Nanosecond() == 0 {
				present[record.ScheduledAt] = true
			}
			if record.Kind == "frame" {
				manifest.FrameCount++
			} else {
				manifest.GapCount++
			}
		}
	}
	for slot := firstWholeSecond(from); slot.Before(to); slot = slot.Add(time.Second) {
		if !present[slot] {
			manifest.MissingSlots = append(manifest.MissingSlots, slot)
		}
	}
	manifest.MissingCount = len(manifest.MissingSlots)
	file, err := os.CreateTemp(filepath.Join(s.root, "exports"), "evidence-video-*.zip")
	if err != nil {
		return Archive{}, err
	}
	path := file.Name()
	ok := false
	defer func() {
		if !ok {
			_ = file.Close()
			_ = os.Remove(path)
		}
	}()
	zw := zip.NewWriter(file)
	for index, segment := range manifest.Segments {
		if segment.Video == nil {
			continue
		}
		sourcePath := filepath.Join(s.segmentDirectory(segment.Start), segment.Video.File)
		if err := copyVerifiedVideo(zw, sourcePath, fmt.Sprintf("segments/%03d-%s", index+1, segment.Video.File), segment.Video); err != nil {
			return Archive{}, err
		}
	}
	manifestWriter, err := zw.Create("manifest.json")
	if err != nil {
		return Archive{}, err
	}
	encoder := json.NewEncoder(manifestWriter)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(manifest); err != nil {
		return Archive{}, err
	}
	if err = zw.Close(); err != nil {
		return Archive{}, err
	}
	if err = file.Sync(); err != nil {
		return Archive{}, err
	}
	if err = file.Close(); err != nil {
		return Archive{}, err
	}
	ok = true
	return Archive{Path: path, Filename: fmt.Sprintf("evidence-video-%s-%s.zip", from.Format("20060102T150405Z"), to.Format("20060102T150405Z")), Manifest: manifest}, nil
}

func (s *Store) requireCommittedRange(from, to time.Time) error {
	s.mu.Lock()
	if s.current != nil && to.After(s.available) && from.Before(s.current.next()) {
		available := s.available
		s.mu.Unlock()
		return fmt.Errorf("%w: availableThrough=%s", ErrRangeNotCommitted, available.Format(time.RFC3339))
	}
	s.mu.Unlock()
	return nil
}

func (s *Store) listSegments(ctx context.Context, from, to time.Time) ([]SegmentManifest, error) {
	segments := make([]SegmentManifest, 0)
	err := s.walkManifests(ctx, func(path string) error {
		segment, err := s.readManifest(path)
		if err != nil {
			return err
		}
		if from.IsZero() || (segment.Start.Before(to) && segment.End.After(from)) {
			segments = append(segments, segment)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(segments, func(i, j int) bool { return segments[i].Start.Before(segments[j].Start) })
	for index := 1; index < len(segments); index++ {
		if segments[index].Start.Before(segments[index-1].End) {
			return nil, errors.New("committed evidence video segments overlap")
		}
	}
	return segments, nil
}

func validateSegment(segment SegmentManifest, name string) error {
	if segment.SchemaVersion != segmentVersion(segment.FramesPerSecond) || segment.Start.IsZero() || segment.Start.Location() != time.UTC || segment.End.Location() != time.UTC || segment.Start.Nanosecond() != 0 || !segment.Start.Before(segment.End) || segment.CommittedAt.IsZero() || segment.Codec != "h264" || segment.Container != "mp4" || segment.Width != 1920 || segment.Height != 1080 || !videocapture.ValidFPS(segment.FramesPerSecond) {
		return fmt.Errorf("evidence video segment %s identity is invalid", name)
	}
	expected := segmentBase(segment.Start, segment.End) + ".json"
	if name != expected || len(segment.Records) != segment.FrameCount+segment.GapCount || len(segment.Records) > 60*segment.FramesPerSecond || segment.End.Sub(segment.Start) != videocapture.Offset(len(segment.Records), segment.FramesPerSecond) {
		return fmt.Errorf("evidence video segment %s counts or filename are invalid", name)
	}
	frames := 0
	var firstFrame time.Time
	var order sourceOrder
	var eventSecond time.Time
	for index, record := range segment.Records {
		expectedSlot := segment.Start.Add(videocapture.Offset(index, segment.FramesPerSecond))
		if record.SchemaVersion != segment.SchemaVersion || record.ScheduledAt.Location() != time.UTC || !record.ScheduledAt.Equal(expectedSlot) {
			return fmt.Errorf("evidence video segment %s contains an invalid record", name)
		}
		second := expectedSlot.Truncate(time.Second)
		eligible := record.Kind == "frame" && !second.Equal(eventSecond)
		if eligible {
			eventSecond = second
		}
		if (record.EventAt != nil && (!eligible || record.EventAt.Location() != time.UTC || !record.EventAt.Equal(second))) || (eligible && record.EventAt == nil && segment.SchemaVersion == MultiRateSchemaVersion) {
			return fmt.Errorf("evidence video segment %s has an invalid event projection", name)
		}
		switch record.Kind {
		case "frame":
			if firstFrame.IsZero() {
				firstFrame = expectedSlot
			}
			next := segment.Start.Add(videocapture.Offset(index+1, segment.FramesPerSecond))
			var err error
			order, err = order.advance(record.Sequence, record.Source, expectedSlot, next, segment.FramesPerSecond)
			if err != nil {
				return fmt.Errorf("evidence video segment %s: %w", name, err)
			}
			frames++
			if record.Gap != nil || record.ObservedAt.IsZero() || record.Sequence == 0 || !videocapture.ValidForeground(record.ForegroundExecutable, record.ForegroundError) {
				return fmt.Errorf("evidence video segment %s contains an invalid frame record", name)
			}
		case "gap":
			if record.Source != nil || record.Gap == nil || record.Gap.Stage == "" || record.Gap.Error == "" || !record.ObservedAt.IsZero() || record.Sequence != 0 || record.ForegroundExecutable != "" || record.ForegroundError != "" {
				return fmt.Errorf("evidence video segment %s contains an invalid gap record", name)
			}
		default:
			return fmt.Errorf("evidence video segment %s contains an invalid record kind", name)
		}
	}
	if frames != segment.FrameCount {
		return fmt.Errorf("evidence video segment %s frame and gap counts disagree", name)
	}
	if segment.FrameCount > 0 {
		expectedVideo := segmentBase(segment.Start, segment.End) + ".mp4"
		if segment.Video == nil || segment.Video.ContentType != "video/mp4" || segment.Video.Bytes < 1 || len(segment.Video.SHA256) != 64 || filepath.Base(segment.Video.File) != segment.Video.File || segment.Video.File != expectedVideo {
			return fmt.Errorf("evidence video segment %s video artifact is invalid", name)
		}
		origin := segment.Video.FirstFrameAt
		if origin == nil && segment.SchemaVersion == MultiRateSchemaVersion ||
			origin != nil && (origin.Location() != time.UTC || !origin.Equal(firstFrame)) {
			return fmt.Errorf("evidence video segment %s has an invalid media origin", name)
		}
	} else if segment.Video != nil {
		return fmt.Errorf("evidence video segment %s cannot contain video without frames", name)
	}
	return nil
}

func (s *Store) segmentDuration() time.Duration {
	return time.Duration(s.config.Recording.SegmentSeconds) * time.Second
}

func (s *Store) segmentDirectory(at time.Time) string {
	at = at.UTC()
	return filepath.Join(s.root, "segments", at.Format("2006"), at.Format("01"), at.Format("02"), at.Format("15"))
}

func (s *Store) newPartialPath(at time.Time) (string, error) {
	dir := s.segmentDirectory(at)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, at.Format("20060102T150405Z")+"-*.partial.mp4")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err = file.Close(); err != nil {
		return "", err
	}
	if err = os.Remove(path); err != nil {
		return "", err
	}
	return path, nil
}

func alignedSegmentStart(at time.Time, duration time.Duration) time.Time {
	seconds := int64(duration / time.Second)
	unix := at.UTC().Unix()
	return time.Unix(unix-unix%seconds, 0).UTC()
}

func boundedError(cause error) string {
	message := cause.Error()
	if len(message) > 2048 {
		return message[:2048]
	}
	return message
}

func firstWholeSecond(at time.Time) time.Time {
	whole := at.UTC().Truncate(time.Second)
	if whole.Before(at) {
		return whole.Add(time.Second)
	}
	return whole
}

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func fileIntegrity(path string) (int64, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	hash := sha256.New()
	count, err := io.Copy(hash, file)
	if err != nil {
		return 0, "", err
	}
	return count, hex.EncodeToString(hash.Sum(nil)), nil
}

func copyVerifiedVideo(zw *zip.Writer, sourcePath, archiveName string, artifact *VideoArtifact) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	destination, err := zw.CreateHeader(&zip.FileHeader{Name: archiveName, Method: zip.Store})
	if err != nil {
		return err
	}
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(destination, hash), source)
	if err != nil {
		return err
	}
	if count != artifact.Bytes || hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		return fmt.Errorf("evidence video integrity failed for %s", filepath.Base(sourcePath))
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("evidence artifact already exists: %s", filepath.Base(path))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(mode); err != nil {
		file.Close()
		return err
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
