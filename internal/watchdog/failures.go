package watchdog

import (
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// The first occurrence retains the complete probe evidence. Repeats are
// counted per target and cause, independently of restart policy and budget.
type failureSeries struct {
	kind, cause           string
	first, last, reported time.Time
	count                 uint64
}

func (s *failureSeries) record(logger *slog.Logger, id, kind, cause string, at time.Time) bool {
	if s.count == 0 || s.kind != kind || s.cause != cause {
		s.finish(logger, id)
		*s = failureSeries{kind: kind, cause: cause, first: at, last: at, reported: at, count: 1}
		return true
	}
	s.count++
	s.last = at
	if at.Sub(s.reported) >= time.Minute {
		s.summarize(logger, id, false)
		s.reported = at
	}
	return false
}

func (s *failureSeries) summarize(logger *slog.Logger, id string, final bool) {
	logger.Warn("watchdog_failure_summary", "target_id", id, "kind", s.kind, "cause", s.cause,
		"occurrences", s.count, "first_at", s.first, "last_at", s.last, "final", final)
}

func (s *failureSeries) finish(logger *slog.Logger, id string) {
	if s.count > 1 {
		s.summarize(logger, id, true)
	}
	*s = failureSeries{}
}

func failureCause(o Observation) string {
	var b strings.Builder
	b.WriteString(o.Detail)
	for i := 0; i < len(o.Data); i++ {
		key := fmt.Sprintf("probe%d", i)
		data, _ := o.Data[key].(map[string]any)
		for _, name := range []string{"error", "statusCode", "status", "reason", "processCount"} {
			if value, ok := data[name]; ok {
				fmt.Fprintf(&b, " %s.%s=%v", key, name, value)
			}
		}
	}
	return b.String()
}
