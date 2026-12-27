package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventhttp"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/rules"
)

// Use the real durable store, manager, index HTTP handler, and event client.
// Both loopback targets terminate in memory; this test cannot reach a PC.
type scanJournal struct{ *eventstream.Store }

func (j scanJournal) JournalID() string { return j.Root() }
func (j scanJournal) Stream(context.Context, uint64, func(eventstream.Event) error) error {
	return errors.New("unexpected global subscription")
}

type scanTransport func(*http.Request) (*http.Response, error)

func (fn scanTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func testReader(t *testing.T) (*snapshotReader, string) {
	t.Helper()
	r := newSnapshotReader(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(r.tokenFile), 0700); err != nil {
		t.Fatal(err)
	}
	token, err := requestID()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.tokenFile, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	return r, token
}

func lifecycleFixture(t *testing.T) (*snapshotReader, *invocation.Manager) {
	t.Helper()
	r, token := testReader(t)
	store, err := eventstream.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	manager, err := invocation.New(scanJournal{store}, slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	srv, err := eventhttp.New(store, token)
	if err != nil {
		t.Fatal(err)
	}
	r.http.Transport = scanTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Scheme != "http" {
			return nil, errors.New("unexpected operation")
		}
		w := httptest.NewRecorder()
		switch req.URL.Host {
		case "127.0.0.1:8788":
			if !strings.HasPrefix(req.URL.RequestURI(), "/v1/events/actions?pendingAfter=") {
				t.Errorf("unexpected index URL: %s", req.URL.Path)
			}
			srv.Handler().ServeHTTP(w, req)
		case "127.0.0.1:8787":
			if req.Header.Get("Authorization") != "" {
				t.Error("journal authorization crossed origins")
			}
			id := strings.TrimPrefix(req.URL.Path, "/v1/action-invocations/")
			if !actionID.MatchString(id) {
				t.Errorf("unexpected invocation path %s", req.URL.Path)
			}
			v, err := manager.Get(id)
			if err != nil {
				w.WriteHeader(503)
			} else {
				_ = json.NewEncoder(w).Encode(v)
			}
		default:
			t.Errorf("unknown host %s", req.URL.Host)
		}
		return w.Result(), nil
	})
	return r, manager
}

func startFixture(t *testing.T, m *invocation.Manager, action, terminal string) (string, func()) {
	t.Helper()
	spec := invocation.Spec{Action: rules.Action{ID: action, RuleID: snapshotRule, Runtime: snapshotRuntime, Version: &rules.Version{Generation: strings.Repeat("b", 64)}, Execution: rules.ActionExecution{Completion: "stream", Lifecycle: "linear", Interruptible: true}}, Foreground: foreground.Info{ExecutableName: snapshotRule}}
	finish := make(chan struct{})
	done := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-finish:
		default:
			close(finish)
		}
	})
	v, err := m.Start(spec, func(ctx context.Context, _ invocation.Reporter) (json.RawMessage, error) {
		<-finish
		defer close(done)
		if terminal == "FAILED" {
			return nil, errors.New("fixture failure")
		}
		return json.RawMessage(`{"result":"COMPLETE"}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return v.InvocationID, func() {
		close(finish)
		<-done
		until := time.Now().Add(2 * time.Second)
		for time.Now().Before(until) {
			got, err := m.Get(v.InvocationID)
			if err != nil {
				t.Fatal(err)
			}
			if got.State == terminal {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("terminal %s not received", terminal)
	}
}

func TestSnapshotRealLifecycle(t *testing.T) {
	for _, terminal := range []string{"COMPLETED", "FAILED", "CANCELLED"} {
		t.Run(terminal, func(t *testing.T) {
			r, m := lifecycleFixture(t)
			var gate scanGate
			verify := func(want string) {
				t.Helper()
				p := r.check(context.Background(), gate.issue())
				if p.err != nil {
					t.Fatal(p.err)
				}
				gate.update(time.Now(), p)
				if gate.id != want {
					t.Fatalf("unexpected quiet state %q, want %q", gate.id, want)
				}
			}
			verify("")
			_, finishOther := startFixture(t, m, "poe2/snapshot-copy", "COMPLETED")
			verify("")
			id, finish := startFixture(t, m, snapshotAction, terminal)
			verify(id)
			// Startup in the middle of a running scan.
			p := r.check(context.Background(), 1)
			if p.running != id {
				t.Fatal("pending scan not rediscovered")
			}
			if terminal == "CANCELLED" {
				got, err := m.Stop(id)
				if err != nil || got.State != "CANCELLING" {
					t.Fatal(got.State, err)
				}
				verify(id)
			}
			observed := gate.id
			finish()
			verify("")
			if gate.classify(observed, "") != id {
				t.Fatal("late clipboard retry promoted to a manual check")
			}
			if gate.classify("", "") != "" {
				t.Fatal("new manual copy blocked")
			}
			finishOther()
			verify("")
		})
	}
}

func TestSnapshotConcurrentActions(t *testing.T) {
	r, m := lifecycleFixture(t)
	a, endA := startFixture(t, m, snapshotAction, "COMPLETED")
	b, endB := startFixture(t, m, snapshotAction, "COMPLETED")
	q := r.check(context.Background(), 1)
	if q.err != nil || q.running != a && q.running != b {
		t.Fatal(q)
	}
	endA()
	if p := r.check(context.Background(), 2); p.running != b {
		t.Fatal(p)
	}
	endB()
	if p := r.check(context.Background(), 3); p.running != "" || p.err != nil {
		t.Fatal(p)
	}
}

func TestSnapshotLeaseAndOrdering(t *testing.T) {
	var g scanGate
	now := time.Now()
	id := "act_" + strings.Repeat("2", 32)
	start := func(n uint64) scanPoll {
		return scanPoll{ticket: n, checked: now, scanEvidence: scanEvidence{running: id}}
	}
	g.update(now, start(1))
	// A long scan remains eligible as long as the invocation is confirmed.
	for i := 2; i <= 1250; i++ {
		now = now.Add(time.Second)
		g.update(now, start(uint64(i)))
	}
	g.update(now, scanPoll{ticket: 1249})
	g.update(now.Add(snapshotLease-time.Millisecond), scanPoll{ticket: 1251, err: errInvocation})
	if g.id != id || !g.degraded {
		t.Fatal("temporary outage unmuted a scan")
	}
	g.update(now.Add(snapshotLease), scanPoll{ticket: 1252, err: errIndex})
	if g.id != "" {
		t.Fatal("stuck after disconnect")
	}
	g.update(now.Add(3*time.Second), start(1250))
	if g.id != "" {
		t.Fatal("late active reply resurrected the scan")
	}
	now = now.Add(4 * time.Second)
	g.update(now, start(1253))
	if g.id != id || g.degraded {
		t.Fatal("reconnection failed")
	}
	now = now.Add(time.Second)
	end := scanPoll{ticket: 1254, checked: now, scanEvidence: scanEvidence{ending: id}}
	ending := g.update(now, end)
	if g.id != "" || g.classify("", ending) != id || g.classify("", "") != "" {
		t.Fatal("terminal handling")
	}
	end.ticket++
	if g.update(now, end) != "" {
		t.Fatal("stale terminal index kept suppressing new copies")
	}
	late := start(1256)
	late.checked = now
	g.update(now.Add(6*time.Second), late)
	if g.id != "" || !g.degraded {
		t.Fatal("suspended UI renewed an expired signal")
	}
}

func TestSnapshotRejectsUntrustedAndExpiredSignals(t *testing.T) {
	id := "act_" + strings.Repeat("a", 32)
	for _, tc := range []struct{ name, field, value string }{
		{"wrong run", "invocationId", "act_" + strings.Repeat("3", 32)},
		{"other action", "actionId", "poe2/stash-scan"}, {"similar action", "actionId", "poe2/snapshot-copy"},
		{"other rule", "ruleId", "Other.exe"}, {"wrong runtime", "runtime", "other"},
		{"invalid state", "state", "MAYBE"}, {"terminal completion", "state", "COMPLETED"},
		{"terminal failure", "state", "FAILED"}, {"terminal cancel", "state", "CANCELLED"},
		{"generation absent", "ruleVersion", ""}, {"invalid execution", "execution", ""},
		{"redirect", "redirect", ""}, {"unavailable", "status", ""}, {"timeout", "timeout", ""},
		{"invalid id", "id", "../etc"}, {"empty status", "missing", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := testReader(t)
			r.http.Transport = scanTransport(func(req *http.Request) (*http.Response, error) {
				w := httptest.NewRecorder()
				if req.URL.Port() == "8788" {
					switch tc.field {
					case "id":
						_ = json.NewEncoder(w).Encode([]string{tc.value})
					case "redirect":
						http.Redirect(w, req, "http://example.invalid", 307)
					case "timeout":
						<-req.Context().Done()
						return nil, req.Context().Err()
					default:
						_ = json.NewEncoder(w).Encode([]string{id})
					}
				} else {
					if req.URL.Host != "127.0.0.1:8787" || tc.field == "id" {
						t.Error("untrusted route reached")
					}
					if tc.field == "status" {
						w.WriteHeader(503)
						return w.Result(), nil
					}
					if tc.field == "missing" {
						return w.Result(), nil
					}
					out := map[string]any{"invocationId": id, "ruleId": snapshotRule, "runtime": snapshotRuntime, "actionId": snapshotAction, "state": "RUNNING", "ruleVersion": map[string]any{"generation": strings.Repeat("a", 64)}, "execution": map[string]any{"completion": "stream", "lifecycle": "linear"}}
					if tc.value == "" {
						delete(out, tc.field)
					} else {
						out[tc.field] = tc.value
					}
					_ = json.NewEncoder(w).Encode(out)
				}
				return w.Result(), nil
			})
			before := time.Now()
			p := r.check(context.Background(), 1)
			if p.running != "" {
				t.Fatal("false positive", p)
			}
			if strings.HasPrefix(tc.name, "terminal") && p.ending != id {
				t.Error("last in-flight item was lost")
			}
			if tc.field == "timeout" && (p.err == nil || time.Since(before) > time.Second) {
				t.Error("timeout not bounded")
			}
		})
	}
}

func TestSnapshotSeparateCopyQueue(t *testing.T) {
	dir := t.TempDir()
	e := Engine{Dir: dir, Config: Settings{League: "Test", LogItems: true, LogQuotes: true, PriceCache: true}}
	now := time.Now()
	id := "act_" + strings.Repeat("f", 32)
	if err := e.scanCopy("invalid", cash, now); err == nil {
		t.Fatal("missing scan ID accepted")
	}
	if err := e.scanCopy(id, "other clipboard text", now); err != nil {
		t.Fatal(err)
	}
	e.Config.LogItems = false
	if trace, price := e.recordCopy(cash, now, id); price || trace != (priceTrace{}) {
		t.Fatal("disabled archival turned into a lookup")
	}
	e.Config.LogItems = true
	if err := e.scanCopy(id, cash, now); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "scan-pending"))
	if err != nil || len(entries) != 1 {
		t.Fatal(err, len(entries))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "scan-pending", entries[0].Name()))
	var row map[string]string
	if err != nil || json.Unmarshal(raw, &row) != nil || len(row) != 7 || row["outcome"] != "copy_only" || row["raw"] != cash || row["source"] != snapshotAction || row["invocationId"] != id || row["league"] != "Test" || !recordID.MatchString(row["id"]) {
		t.Fatal(row, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("scan left a manual record or pricing request")
	}
	for i := 1; i < 1024; i++ {
		err = os.WriteFile(filepath.Join(dir, "scan-pending", fmt.Sprintf("fixture-%d", i)), nil, 0600)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = e.scanCopy(id, cash, now); err == nil {
		t.Fatal("unbounded scan queue")
	}
	if trace, price := e.recordCopy(cash, now, id); price || trace != (priceTrace{}) {
		t.Fatal("full outbox turned into a lookup")
	}
	if err = e.beginTrace("clipboard").copy(cash, now); err != nil {
		t.Fatal("manual queue was starved", err)
	}
}

// Exercise the actual monitor, admission, queue, cancellation and first
// subsequent price check. No Win32 calls, live clipboard or network required.
func TestSnapshotMonitorToManualLookup(t *testing.T) {
	reader, manager := lifecycleFixture(t)
	now := time.Now()
	var display Session
	gen, old := display.start(now, 1, 1, Item{})
	defer display.clear()
	warming, stop := context.WithCancel(context.Background())
	defer stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var transitions []string
	wake := make(chan struct{}, 1)
	s := scanMonitor{reader: reader, ctx: ctx, warming: stop, warmDone: warming.Done(),
		result: make(chan scanPoll, 1), wake: func() { wake <- struct{}{} },
		transition: func(id string) {
			transitions = append(transitions, id)
			if id != "" {
				display.clear()
			}
		},
	}
	flush := func() {
		t.Helper()
		select {
		case <-wake:
			s.consume()
		case <-time.After(time.Second):
			t.Fatal("observer did not complete")
		}
	}
	s.check()
	id, finish := startFixture(t, manager, snapshotAction, "COMPLETED")
	s.poll(display.Active)
	flush()
	if s.id != id || display.Active || display.Card != (Card{}) || old.Err() == nil || warming.Err() == nil {
		t.Fatal("old overlay or background work survived scan entry")
	}
	if display.finish(time.Now(), gen, Card{Title: "late"}) {
		t.Fatal("late response displayed")
	}

	e := Engine{Dir: t.TempDir(), Config: Settings{League: "Test", LogItems: true, LogQuotes: true, PriceCache: true, DirectOCR: true, TooltipOnTimeout: true, OfficialMarket: true}}
	archive := func(source string) {
		t.Helper()
		if trace, price := e.recordCopy(cash, time.Now(), source); price || trace != (priceTrace{}) {
			t.Fatal("scan started lookup")
		}
	}
	for range 24 {
		archive(s.copySource())
	}
	last := s.copySource()
	finish()
	s.poll(display.Active)
	flush()
	archive(s.classify(last, ""))
	if s.id != "" || len(transitions) != 2 || transitions[0] != id || transitions[1] != "" || display.Active || display.finish(time.Now(), gen, Card{Title: "after"}) {
		t.Fatal("bad terminal handling", transitions)
	}
	files, err := os.ReadDir(e.Dir)
	if err != nil || len(files) != 1 || files[0].Name() != "scan-pending" {
		t.Fatal("unexpected pricing IPC or manual events", files, err)
	}
	files, err = os.ReadDir(filepath.Join(e.Dir, "scan-pending"))
	if err != nil || len(files) != 25 {
		t.Fatal("copy count", len(files), err)
	}
	s.poll(false)
	if s.busy {
		t.Fatal("idle monitor kept polling after exit")
	}

	// The exact same text is eligible on a fresh manual copy.
	trace, price := e.recordCopy(cash, time.Now(), s.copySource())
	if !price || trace.source != "clipboard" || trace.check == "" {
		t.Fatal("first manual check suppressed")
	}
	it, ok := parseItem(cash)
	if !ok {
		t.Fatal("manual copy failed")
	}
	it.trace = trace
	var table exchangeTable
	if err := json.Unmarshal([]byte(`{"core":{"primary":"divine","rates":{"chaos":20,"exalted":400}},"items":[{"id":"chaos","name":"Chaos Orb"}],"lines":[{"id":"chaos","primaryValue":0.05}]}`), &table); err != nil {
		t.Fatal(err)
	}
	table.Fetched = time.Now()
	e.exchanges = map[string]*exchangeTable{"Currency": &table}
	e.Variants = []Variant{{Rarity: "currency", BaseTW: "混沌石", BaseEN: "Chaos Orb"}}
	newGen, manual := display.start(time.Now(), 1, 1, it)
	card := e.lookup(manual, it, func(Card) { t.Fatal("unexpected provider") })
	if !display.finish(time.Now(), newGen, card) || display.Card.Price != "≈ 0.3 D" {
		t.Fatal("manual result not displayed", display.Card)
	}
}

func TestSnapshotAdmissionAndDroppedNotification(t *testing.T) {
	r, m := lifecycleFixture(t)
	seen := make(chan struct{}, 1)
	var changes []string
	s := scanMonitor{reader: r, ctx: context.Background(), result: make(chan scanPoll, 1), wake: func() { seen <- struct{}{} }, transition: func(id string) { changes = append(changes, id) }}
	if s.copySource() != "" {
		t.Fatal("unrelated copy suppressed")
	}
	id, end := startFixture(t, m, snapshotAction, "FAILED")
	if s.copySource() != id {
		t.Fatal("first copy between timer ticks was missed")
	}
	end()
	s.poll(false)
	select {
	case <-seen: // Simulate a dropped WM_APP notification. Timer must recover.
	case <-time.After(time.Second):
		t.Fatal("missing worker result")
	}
	s.poll(false)
	if s.busy || s.id != "" || len(changes) != 2 || changes[1] != "" {
		t.Fatal("monitor stuck after dropped message")
	}
	// If the UI sleeps past the disconnect lease, the next timer must
	// release even when no new asynchronous result is available.
	s.observe(scanPoll{ticket: s.issue(), checked: time.Now(), scanEvidence: scanEvidence{running: id}})
	s.expires = time.Now().Add(-time.Second)
	s.busy = true
	s.poll(false)
	if s.id != "" || !s.degraded || s.copySource() != "" {
		t.Fatal("lost worker locked out manual lookup")
	}
}
