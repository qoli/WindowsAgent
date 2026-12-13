package invocation

import (
	"context"
	"fmt"
	"strings"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

const (
	maxRecent      = 128
	maxRecentBytes = 8 << 20
)

// Keep active work separate from a bounded FIFO of confirmed receipts.
// Indexed history stays authoritative after eviction and process restart.
type recentRuns struct {
	byID  map[string]*run
	order []string
	bytes int
}

func (r *run) resultSize() int {
	return len(r.output) + len(r.errorText) + len(r.errorCode) + len(r.errorStage)
}

func (m *Manager) retire(r *run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runs, r.identity)
	// An uncertain commit is resolved by consulting the journal on demand.
	// It must never look like a completed operation in the receipt cache.
	if r.commitErr != nil {
		return
	}
	recent := &m.recent
	if recent.byID == nil {
		recent.byID = make(map[string]*run)
	}
	recent.byID[r.identity] = r
	recent.order = append(recent.order, r.identity)
	recent.bytes += r.resultSize()
	for recent.bytes > maxRecentBytes || len(recent.order) > maxRecent {
		oldest := recent.order[0]
		recent.order[0] = ""
		recent.order = recent.order[1:]
		recent.bytes -= recent.byID[oldest].resultSize()
		delete(recent.byID, oldest)
	}
}

func (m *Manager) lookup(id string) (*run, error) {
	if id == "" || strings.TrimSpace(id) != id {
		return nil, fmt.Errorf("canonical invocation ID is required")
	}
	m.mu.Lock()
	instance := m.runs[id]
	if instance == nil {
		instance = m.recent.byID[id]
	}
	m.mu.Unlock()
	if instance != nil {
		return instance, nil
	}
	if eventstream.ValidateStreamName(id) != nil {
		return nil, ErrInvocationNotFound
	}
	ctx, stop := context.WithTimeout(context.Background(), journalTimeout)
	defer stop()
	events, err := m.journal.LookupAction(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("%w for invocation %s: %w", ErrTerminalUnconfirmed, id, err)
	}
	r, err := m.restore(id, events)
	if err != nil {
		return nil, err
	}
	if !r.sealed {
		return nil, fmt.Errorf("%w for invocation %s", ErrTerminalUnconfirmed, id)
	}
	return r, nil
}

func (m *Manager) CheckCursor(ctx context.Context, after uint64) error {
	return m.journal.CheckCursor(ctx, after)
}
