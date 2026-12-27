package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventclient"
	"github.com/qoli/WindowsAgent/internal/eventstream"
)

const (
	snapshotAction  = "poe2/snapshot"
	snapshotRule    = "PathOfExileSteam.exe"
	snapshotRuntime = "windows-streaming-action-v1"
	snapshotPoll    = 200 * time.Millisecond
	snapshotTimeout = 100 * time.Millisecond
	snapshotLease   = 2 * time.Second
)

var (
	actionID         = regexp.MustCompile(`^act_[0-9a-f]{32}$`)
	pinnedGeneration = regexp.MustCompile(`^[0-9a-f]{64}$`)
	errIndex         = errors.New("action index unavailable")
	errInvocation    = errors.New("action status unavailable")
)

// Read only the pending index, not the global event stream. The journal
// commits action.started before any input. A pending ID alone is insufficient:
// a crashed Agent can leave it pending until the next journal recovery.
type snapshotReader struct {
	tokenFile string
	http      *http.Client
	mu        sync.Mutex
	index     *eventclient.Client
}

func newSnapshotReader(localAppData string) *snapshotReader {
	r := &snapshotReader{http: &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableCompression: true, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if filepath.IsAbs(localAppData) {
		r.tokenFile = filepath.Join(localAppData, "gameGuide", "windows-capture-agent", "event-api.token")
	}
	return r
}

func (r *snapshotReader) eventIndex() (*eventclient.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.index == nil {
		client, err := eventclient.New("http://127.0.0.1:8788", r.tokenFile, r.http)
		if err != nil {
			return nil, errIndex
		}
		r.index = client
	}
	return r.index, nil
}

type actionStatus struct {
	InvocationID, ActionID, RuleID, Runtime, State string
	RuleVersion                                    struct{ Generation string }
	Execution                                      struct{ Completion, Lifecycle string }
}

func (r *snapshotReader) status(ctx context.Context, id string) (actionStatus, error) {
	var s actionStatus
	if !actionID.MatchString(id) {
		return s, errInvocation
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8787/v1/action-invocations/"+id, nil)
	if err != nil {
		return s, errInvocation
	}
	res, err := r.http.Do(req)
	if err != nil {
		return s, errInvocation
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return s, errInvocation
	}
	// A terminal response can include the final snapshot. Never retain,
	// interpret, or log that output. Normal RUNNING replies are very small.
	const limit = eventstream.MaxEventBytes + 8192
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, &s) != nil || s.InvocationID != id || s.ActionID == "" {
		return actionStatus{}, errInvocation
	}
	return s, nil
}

type scanEvidence struct {
	running string
	// If the last item races the terminal commit, classify only that
	// in-flight copy. Never re-arm the gate on a terminal observation.
	ending string
}

func (r *snapshotReader) probe(ctx context.Context) (scanEvidence, error) {
	var evidence scanEvidence
	idx, err := r.eventIndex()
	if err != nil {
		return evidence, err
	}
	var unavailable error
	cursor := ""
	for {
		ids, err := idx.PendingActions(ctx, cursor)
		if err != nil {
			r.mu.Lock()
			if r.index == idx {
				r.index = nil
			}
			r.mu.Unlock()
			return evidence, errIndex
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return evidence, errInvocation
			}
			s, err := r.status(ctx, id)
			if err != nil {
				unavailable = err
				continue
			}
			if s.ActionID != snapshotAction || s.RuleID != snapshotRule || s.Runtime != snapshotRuntime {
				continue
			}
			if !pinnedGeneration.MatchString(s.RuleVersion.Generation) || s.Execution.Completion != "stream" || s.Execution.Lifecycle != "linear" {
				unavailable = errInvocation
				continue
			}
			switch s.State {
			case "RUNNING", "CANCELLING":
				evidence.running = id
				return evidence, nil
			case "COMPLETED", "FAILED", "CANCELLED":
				evidence.ending = id
			default:
				unavailable = errInvocation
			}
		}
		if len(ids) < eventstream.DefaultReplayLimit {
			return evidence, unavailable
		}
		cursor = ids[len(ids)-1]
	}
}

// Only the window thread mutates this state. Async probes can finish behind
// a newer foreground check. Tickets keep stale answers from undoing it.
type scanGate struct {
	issued, applied uint64
	id              string
	lastEnding      string
	expires         time.Time
	degraded        bool
}

type scanPoll struct {
	ticket  uint64
	checked time.Time
	scanEvidence
	err error
}

func (g *scanGate) issue() uint64 {
	g.issued++
	return g.issued
}

func (r *snapshotReader) check(parent context.Context, ticket uint64) scanPoll {
	ctx, cancel := context.WithTimeout(parent, snapshotTimeout)
	defer cancel()
	evidence, err := r.probe(ctx)
	if ctx.Err() != nil {
		return scanPoll{ticket: ticket, err: errInvocation}
	}
	return scanPoll{ticket: ticket, checked: time.Now(), scanEvidence: evidence, err: err}
}

func (g *scanGate) update(now time.Time, p scanPoll) string {
	if p.ticket <= g.applied {
		return ""
	}
	g.applied = p.ticket
	// Age evidence from the check, including time spent queued behind a
	// stalled message loop or a suspended machine.
	until := p.checked.Add(snapshotLease)
	g.degraded = p.err != nil || !now.Before(until)
	if !g.degraded {
		g.id = p.running
		g.expires = until
	} else if p.ending == g.id || !now.Before(g.expires) {
		g.id = ""
	}
	// A terminal read racing a pending index entry can explain one final
	// notification. A stale index must never swallow later manual copies.
	if p.ending != "" && p.ending != g.lastEnding && now.Before(until) {
		g.lastEnding = p.ending
		return p.ending
	}
	return ""
}

// Capture provenance belongs to the sequence at notification time. A retry
// that opens the clipboard after the terminal event must stay copy-only.
func (g *scanGate) classify(observed, ending string) string {
	if observed != "" {
		return observed
	}
	if g.id != "" {
		return g.id
	}
	return ending
}
