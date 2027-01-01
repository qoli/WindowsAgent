package realtime

import (
	"context"
	"strings"
	"testing"
)

func TestMoveExplicitGrant(t *testing.T) {
	for _, tc := range []struct {
		grant Operation
		point string
		calls int
	}{{Move, "300,500", 1}, {Click, "300,500", 0}, {Move, "0,0", 0}} {
		e, m, h := episodeFixture(t, "MOVE blank margin", tc.point, "DONE")
		e.config.Scope.Operations = []Operation{tc.grant}
		if err := e.config.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := e.run(context.Background()); err != nil || h.calls != tc.calls || e.result.Receipts != tc.calls || strings.Contains(m.prompts[0], movePolicy) != (tc.grant == Move) {
			t.Fatal(err, e.result, m.prompts)
		}
	}
}
