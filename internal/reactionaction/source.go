package reactionaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/visuallog"
)

type SourceIdentity struct {
	EvidenceRunID      string `json:"evidenceRunId"`
	VisualLogSessionID string `json:"visualLogSessionId"`
}

type Source interface {
	Open(context.Context, string) (Session, error)
}

type Session interface {
	Identity() SourceIdentity
	Next(context.Context, time.Time) (frametap.Slot, error)
	Check(context.Context) error
	Close() error
}

type LocalSource struct {
	dataDir     string
	rulesDir    string
	evidenceURL string
	visualURL   string
	client      *http.Client
}

func NewLocalSource(dataDir, rulesDir, evidenceOrigin, visualOrigin string) (*LocalSource, error) {
	if !filepath.IsAbs(dataDir) || !filepath.IsAbs(rulesDir) {
		return nil, errors.New("reaction data and Rules directories must be absolute")
	}
	evidenceURL, err := statusURL(evidenceOrigin, "/v1/evidence/status")
	if err != nil {
		return nil, fmt.Errorf("Evidence status URL: %w", err)
	}
	visualURL, err := statusURL(visualOrigin, "/v1/visual-log/status")
	if err != nil {
		return nil, fmt.Errorf("Visual Log status URL: %w", err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &LocalSource{dataDir: dataDir, rulesDir: rulesDir, evidenceURL: evidenceURL, visualURL: visualURL, client: client}, nil
}

func statusURL(origin, path string) (string, error) {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" ||
		parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") ||
		!net.ParseIP(parsed.Hostname()).IsLoopback() {
		return "", errors.New("an explicit loopback HTTP origin is required")
	}
	parsed.Path = path
	return parsed.String(), nil
}

func (s *LocalSource) Open(ctx context.Context, ruleID string) (Session, error) {
	if strings.ContainsAny(ruleID, `/\:`) || !strings.HasSuffix(strings.ToLower(ruleID), ".exe") {
		return nil, errors.New("reaction source requires a canonical foreground Rule ID")
	}
	store, err := rules.New(s.rulesDir)
	if err != nil {
		return nil, err
	}
	dir, ruleID, err := store.ObservationDirectory(ruleID)
	if err != nil {
		return nil, err
	}
	recording, err := evidence.LoadConfig(filepath.Join(dir, "Evidence", "config.json"))
	if err != nil {
		return nil, fmt.Errorf("load installed Evidence config: %w", err)
	}
	visual, err := visuallog.LoadConfig(filepath.Join(dir, "VisualLog", "config.json"))
	if err != nil {
		return nil, fmt.Errorf("load installed Visual Log config: %w", err)
	}
	if strings.ToLower(visual.TargetExecutable) != strings.ToLower(ruleID) || strings.ToLower(recording.TargetExecutable) != strings.ToLower(ruleID) ||
		visual.Evidence.FrameTapName != recording.FrameTap.Name {
		return nil, errors.New("Evidence and Visual Log must target the foreground Rule and the same frame tap")
	}
	visualToken, err := readStatusToken(filepath.Join(s.dataDir, "visual-log-control.token"))
	if err != nil {
		return nil, fmt.Errorf("read Visual Log status token: %w", err)
	}
	var visualStatus visuallog.Status
	if err := s.readStatus(ctx, s.visualURL, visualToken, &visualStatus); err != nil {
		return nil, fmt.Errorf("read Visual Log status: %w", err)
	}
	if visualStatus.State != visuallog.StateActive || visualStatus.SessionID == "" {
		return nil, fmt.Errorf("Visual Log must be active (state %q)", visualStatus.State)
	}
	evidenceToken, err := readStatusToken(filepath.Join(s.dataDir, "evidence.token"))
	if err != nil {
		return nil, fmt.Errorf("read Evidence status token: %w", err)
	}
	status, err := s.recordingStatus(ctx, evidenceToken)
	if err != nil {
		return nil, err
	}
	reader, err := frametap.OpenSlotReader(recording.FrameTap.Name)
	if err != nil {
		return nil, fmt.Errorf("open shared Evidence frame tap: %w", err)
	}
	slot, err := reader.LatestSlot(ctx, *status.StartedAt)
	if err == nil && (!slot.ObservedAt.After(*status.StartedAt) || strings.ToLower(slot.ForegroundExecutable) != strings.ToLower(ruleID)) {
		err = errors.New("frame tap slot does not belong to the active foreground Evidence run")
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("verify shared Evidence frame tap: %w", err), reader.Close())
	}
	return &localSession{
		source: s, token: evidenceToken, reader: reader,
		identity: SourceIdentity{EvidenceRunID: status.RunID, VisualLogSessionID: visualStatus.SessionID},
	}, nil
}

func (s *LocalSource) recordingStatus(ctx context.Context, token string) (evidence.RunStatus, error) {
	var status evidence.RunStatus
	if err := s.readStatus(ctx, s.evidenceURL, token, &status); err != nil {
		return status, fmt.Errorf("read Evidence status: %w", err)
	}
	if status.State != evidence.RunRecording || status.RunID == "" || status.StartedAt == nil ||
		status.EndsAt == nil || !time.Now().Before(*status.EndsAt) {
		return status, fmt.Errorf("Evidence must have an active recording (state %q)", status.State)
	}
	return status, nil
}

func (s *LocalSource) readStatus(ctx context.Context, endpoint, token string, output any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status returned HTTP %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(output); err != nil {
		return fmt.Errorf("decode status response: %w", err)
	}
	return nil
}

func readStatusToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimRight(string(data), "\r\n")
	if len(token) < 32 || strings.TrimSpace(token) != token {
		return "", errors.New("status token has an invalid format")
	}
	return token, nil
}

type localSession struct {
	source   *LocalSource
	token    string
	reader   frametap.SlotReader
	identity SourceIdentity
}

func (s *localSession) Identity() SourceIdentity { return s.identity }
func (s *localSession) Close() error             { return s.reader.Close() }

func (s *localSession) Check(ctx context.Context) error {
	status, err := s.source.recordingStatus(ctx, s.token)
	if err != nil {
		return err
	}
	if status.RunID != s.identity.EvidenceRunID {
		return errors.New("the bound Evidence recording was replaced")
	}
	return nil
}

func (s *localSession) Next(ctx context.Context, after time.Time) (frametap.Slot, error) {
	ticker := time.NewTicker(time.Second / 4)
	defer ticker.Stop()
	for {
		if err := s.Check(ctx); err != nil {
			return frametap.Slot{}, err
		}
		slot, err := s.reader.LatestSlot(ctx, after)
		if err == nil {
			return slot, nil
		}
		if !errors.Is(err, frametap.ErrNoNewFrame) && !errors.Is(err, frametap.ErrNoFrame) {
			return frametap.Slot{}, err
		}
		select {
		case <-ctx.Done():
			return frametap.Slot{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
