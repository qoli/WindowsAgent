// Package evidencereader is the read-only Harness client for Evidence pull
// v1. A Reader owns one lease. Its calls must be serialized.
package evidencereader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var (
	ErrProtocol       = errors.New("EVIDENCE_PULL_PROTOCOL")
	ErrBinding        = errors.New("EVIDENCE_FOREGROUND_INVALID")
	ErrTransport      = errors.New("EVIDENCE_PULL_TRANSPORT")
	ErrRequest        = errors.New("EVIDENCE_PULL_INVALID")
	runPattern        = regexp.MustCompile(`^evr_[A-Za-z0-9_-]{1,64}$`)
	readerPattern     = regexp.MustCompile(`^evp_[a-f0-9]{32}$`)
	diagnosticPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
	codePattern       = regexp.MustCompile(`^EVIDENCE_[A-Z0-9_]{1,80}$`)
)

type Lease struct {
	Protocol    string    `json:"protocol"`
	RunID       string    `json:"runId"`
	ReaderID    string    `json:"readerId"`
	FPS         int       `json:"fps"`
	EndsAt      time.Time `json:"endsAt"`
	IdleSeconds int       `json:"idleSeconds"`
	Encoding    string    `json:"encoding"`
	Frame       string    `json:"frame"`
}

type Reader struct {
	lease        Lease
	origin, path string
	transport    http.RoundTripper
	release      func()
	previous     evidencepull.Header
	barrier      int64
	freshPending bool
}

func (r *Reader) Lease() Lease { return r.lease }

type ServerError struct {
	Status       int
	DiagnosticID string
	Code         string
}

func (e *ServerError) Error() string { return e.Code }

func rejection(resp *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	var msg struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err != nil || len(body) > 8192 || strictjson.Validate(body) != nil || json.Unmarshal(body, &msg) != nil || !codePattern.MatchString(msg.Error.Code) {
		return ErrProtocol
	}
	failure := &ServerError{Status: resp.StatusCode, Code: msg.Error.Code}
	if ids := resp.Header.Values("X-Evidence-Diagnostic-Id"); resp.StatusCode == 500 && failure.Code == "EVIDENCE_STREAM_FAILED" && len(ids) == 1 && diagnosticPattern.MatchString(ids[0]) {
		failure.DiagnosticID = ids[0]
	}
	return failure
}

func (r *Reader) request(ctx context.Context, method, path string) (*http.Response, error) {
	if r.transport == nil {
		return nil, ErrTransport
	}
	req, err := http.NewRequestWithContext(ctx, method, r.origin+path, nil)
	if err != nil {
		return nil, ErrRequest
	}
	// RoundTrip does not follow redirects. No bearer, owner action or
	// server-provided URL ever leaves this client.
	resp, err := r.transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrTransport
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, rejection(resp)
	}
	return resp, nil
}

func (r *Reader) open(ctx context.Context, run string, fps int) error {
	base := "/v1/evidence/runs/" + run + "/readers"
	resp, err := r.request(ctx, http.MethodPost, base+"?fps="+strconv.Itoa(fps))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	if err != nil || len(data) > 8192 || resp.StatusCode != 201 || strictjson.Validate(data) != nil {
		return ErrProtocol
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&r.lease) != nil {
		return ErrProtocol
	}
	l := r.lease
	if l.Protocol != "windows-evidence-pull-v1" || l.RunID != run || l.FPS != fps || !readerPattern.MatchString(l.ReaderID) || l.EndsAt.IsZero() || l.IdleSeconds <= 0 || l.Encoding != evidencepull.Encoding {
		return ErrProtocol
	}
	r.path = base + "/" + l.ReaderID
	if resp.Header.Get("Location") != r.path || l.Frame != r.path+"/frame" {
		return ErrProtocol
	}
	return nil
}

type Options struct {
	Fresh    bool `json:"fresh,omitempty"`
	WaitMS   int  `json:"waitMs"`
	MaxAgeMS int  `json:"maxAgeMs"`
}

func (o Options) Valid() bool {
	return o.WaitMS >= 0 && o.WaitMS <= int(evidencepull.MaxWait/time.Millisecond) && o.MaxAgeMS >= 1 && o.MaxAgeMS <= 5000
}

// Next returns one frame, gap, or empty selection. Only a real frame can
// satisfy a post-receipt barrier. A 204, a gap, or an interrupted response
// cannot cause the next call to default back to the pre-receipt timeline.
func (r *Reader) Next(ctx context.Context, o Options) (evidencepull.Header, error) {
	var h evidencepull.Header
	if r == nil || r.transport == nil || !o.Valid() {
		return h, ErrRequest
	}
	q := url.Values{"afterSequence": {strconv.FormatUint(r.previous.Sequence, 10)}, "waitMs": {strconv.Itoa(o.WaitMS)}, "maxAgeMs": {strconv.Itoa(o.MaxAgeMS)}}
	if r.previous.SHA256 != "" {
		q.Set("knownSha256", r.previous.SHA256)
	}
	if o.Fresh || r.freshPending {
		q.Set("fresh", "1")
		r.freshPending = true
	} else if r.barrier != 0 {
		q.Set("after100ns", strconv.FormatInt(r.barrier, 10))
	}
	resp, err := r.request(ctx, http.MethodGet, r.path+"/frame?"+q.Encode())
	if err != nil {
		return h, err
	}
	defer resp.Body.Close()
	raw := resp.Header.Get("X-Evidence-After100ns")
	after, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || strconv.FormatInt(after, 10) != raw || len(resp.Header.Values("X-Evidence-After100ns")) != 1 ||
		(r.freshPending && (after <= 0 || after < r.barrier || after < r.previous.Ready)) || (!r.freshPending && after != r.barrier) {
		return h, ErrProtocol
	}
	r.barrier, r.freshPending = after, false
	if resp.StatusCode == http.StatusNoContent {
		h.RunID, h.ReaderID, h.After, h.Kind = r.lease.RunID, r.lease.ReaderID, after, "empty"
		return h, nil
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != evidencepull.ContentType {
		return h, ErrProtocol
	}
	h, err = evidencepull.Read(resp.Body, r.lease.RunID, r.lease.ReaderID, r.previous.Pixels)
	if err != nil || h.After != after || h.Ready < r.previous.Ready {
		return evidencepull.Header{}, ErrProtocol
	}
	if h.Kind == "gap" {
		return h, nil
	}
	if h.Sequence <= r.previous.Sequence || h.Ready-h.Source.SystemRelativeTime > int64(o.MaxAgeMS)*10000 {
		return evidencepull.Header{}, ErrProtocol
	}
	if !validBinding(r.previous, h) {
		return evidencepull.Header{}, ErrBinding
	}
	r.previous = h
	// Keep the threshold as a lower bound for every subsequent frame.
	return h, nil
}

func validBinding(prev, h evidencepull.Header) bool {
	s := h.Source
	if s == nil || h.ForegroundError != "" || h.ForegroundExecutable == "" || h.ForegroundPath == "" || s.Monitor == "" || s.PID == 0 || s.Epoch == 0 || s.RuleError != "" {
		return false
	}
	if !(s.RuleStatus == "unmatched" && s.RuleID == "" && s.Generation == "" ||
		s.RuleStatus == "matched" && s.RuleID != "" && ruleinventory.ValidHash(s.Generation)) {
		return false
	}
	p := prev.Source
	if p == nil {
		return true
	}
	if s.Epoch < p.Epoch || h.CaptureStarted100ns < prev.CaptureStarted100ns || s.SystemRelativeTime < p.SystemRelativeTime {
		return false
	}
	return s.Epoch != p.Epoch || (s.PID == p.PID && h.ForegroundExecutable == prev.ForegroundExecutable && h.ForegroundPath == prev.ForegroundPath && s.RuleStatus == p.RuleStatus && s.RuleID == p.RuleID && s.Generation == p.Generation)
}

func (r *Reader) Close(ctx context.Context) error {
	if r.transport == nil {
		return nil
	}
	defer func() { r.release(); r.transport = nil; r.previous = evidencepull.Header{} }()
	resp, err := r.request(ctx, http.MethodDelete, r.path)
	if err != nil {
		return fmt.Errorf("release Evidence reader: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return ErrProtocol
	}
	return nil
}

func validLeaseRequest(run string, fps int) bool {
	return runPattern.MatchString(run) && videocapture.ValidFPS(fps)
}
