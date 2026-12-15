package ruledeploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testEngine(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "Rules")
	must(t, os.Mkdir(root, 0700))
	must(t, rulefs.WriteJSON(filepath.Join(root, rules.ActiveFile), rules.EmptyIndex()))
	e, err := Open(dir)
	must(t, err)
	e.ReadBack = func(id string, entry rules.Activation) error {
		store, err := rules.OpenInstalled(root)
		if err != nil {
			return err
		}
		v, err := store.View()
		if err != nil {
			return err
		}
		res, err := v.Resolve(id)
		if err != nil {
			return err
		}
		if entry.Generation == "" && res.Status == rules.StatusUnmatched {
			return nil
		}
		active, err := v.Activation(id)
		if err != nil {
			return err
		}
		if active.Generation != entry.Generation {
			return errors.New("stale read-back")
		}
		return nil
	}
	return e
}

func testCandidate(t *testing.T, id, revision, action string) rulepackage.Candidate {
	t.Helper()
	actions := "{}"
	files := map[string][]byte{}
	if action != "" {
		actions = fmt.Sprintf(`{%q:{"path":"Actions/probe","runtime":"windows-pointer-action-v1","execution":{"completion":"return"},"registrableAs":[]}}`, action)
		files["Actions/probe/manifest.json"] = []byte(fmt.Sprintf(`{"schemaVersion":1,"version":1,"title":%q,"runtimePackageVersion":1,"inputSchema":"input.schema.json","outputSchema":"output.schema.json"}`, revision))
		for _, side := range []string{"input", "output"} {
			files["Actions/probe/"+side+".schema.json"] = []byte(`{"type":"object"}`)
		}
	}
	files["rule.json"] = []byte(fmt.Sprintf(`{"schemaVersion":7,"description":%q,"runtimeProfiles":{},"actions":%s,"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`, revision, actions))
	entries, err := ruleinventory.FromFiles(files)
	must(t, err)
	m := rulepackage.Manifest{Version: 1, RuleID: id, Generation: ruleinventory.Digest(entries), Files: entries, Source: rules.Source{GitRevision: strings.Repeat("b", 40)}, SchemaVersion: 7}
	return rulepackage.Candidate{Manifest: m, Files: files}
}

func stage(t *testing.T, e *Engine, c rulepackage.Candidate) Plan {
	t.Helper()
	idx, err := rules.ReadIndex(e.root)
	must(t, err)
	id, err := ID()
	must(t, err)
	p := Plan{RuleID: c.Manifest.RuleID, DeploymentID: id, Base: Identity(idx.Rules[c.Manifest.RuleID]), ManifestSHA256: ManifestHash(c.Manifest)}
	dir, err := e.Stage(id)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(dir, "delta"), 0700))
	must(t, rulefs.WriteJSON(filepath.Join(dir, "manifest.json"), c.Manifest))
	var base *rulepackage.Manifest
	if p.Base.Generation != "" {
		m, err := e.inventory(p.Base.DeploymentID)
		must(t, err)
		base = &m
	}
	diff, err := rulepackage.Compare(base, c.Manifest)
	must(t, err)
	for _, name := range append(diff.Added, diff.Changed...) {
		path := filepath.Join(dir, "delta", filepath.FromSlash(name))
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, c.Files[name], 0600))
	}
	return p
}

func publish(t *testing.T, e *Engine, c rulepackage.Candidate) Receipt {
	t.Helper()
	r, err := e.Apply(stage(t, e, c))
	must(t, err)
	if !r.Validation || !r.LiveVerified || r.State != Verified || r.Restarted {
		t.Fatal(r)
	}
	return r
}

func TestDeltaCASRollbackAndLease(t *testing.T) {
	e := testEngine(t)
	const name = "Game.exe"
	old := testCandidate(t, name, "one", "game/probe")
	first := publish(t, e, old)
	store, err := rules.OpenInstalled(e.root)
	must(t, err)
	pin, err := store.Pin(context.Background(), name)
	must(t, err)
	stale := stage(t, e, testCandidate(t, name, "stale", "game/probe"))
	next := testCandidate(t, name, "two", "game/probe")
	p := stage(t, e, next)
	dir, _ := e.Stage(p.DeploymentID)
	delta, err := ruleinventory.Scan(context.Background(), filepath.Join(dir, "delta"), false, nil)
	must(t, err)
	if len(delta.Entries) != 2 {
		t.Fatal("unchanged schemas transferred", delta.Entries)
	}
	second, err := e.Apply(p)
	must(t, err)
	live, err := store.ResolveAction("game/probe")
	must(t, err)
	lazy, err := pin.Bind(live)
	must(t, err)
	b, err := os.ReadFile(filepath.Join(lazy.Root, "manifest.json"))
	must(t, err)
	if !strings.Contains(string(b), `"one"`) || lazy.Version.Generation != first.Generation {
		t.Fatal("substituted live package")
	}
	tx, _ := ID()
	rb := Plan{RuleID: name, DeploymentID: tx, Base: Identity(second.Entry()), ManifestSHA256: first.ManifestSHA256, RollbackOf: first.DeploymentID}
	restored, err := e.Apply(rb)
	must(t, err)
	if restored.Generation != first.Generation || restored.DeploymentID == first.DeploymentID {
		t.Fatal("rollback lost activation identity")
	}
	if _, err = e.Apply(stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepted stale ABA plan: %v", err)
	}
	for _, revision := range []string{"three", "four", "five"} {
		publish(t, e, testCandidate(t, name, revision, ""))
	}
	if _, err = store.ResolveAction("game/probe"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("revoked Action still live", err)
	}
	must(t, e.Collect(name, 2))
	_, err = rules.VersionDir(e.root, name, first.Generation)
	must(t, err)
	must(t, pin.Close())
	must(t, e.Collect(name, 2))
	if _, err = rules.VersionDir(e.root, name, first.Generation); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retained inactive generation", err)
	}
}

func TestInterruptedTransferAndRecovery(t *testing.T) {
	for _, point := range []string{"bad-delta", "before-index", "after-index", "before-live", "first-live"} {
		t.Run(point, func(t *testing.T) {
			e := testEngine(t)
			const id = "Game.exe"
			var first Receipt
			if point != "first-live" {
				first = publish(t, e, testCandidate(t, id, "base", ""))
			}
			c := testCandidate(t, id, "candidate", "")
			p := stage(t, e, c)
			if point == "bad-delta" {
				stageDir, _ := e.Stage(p.DeploymentID)
				must(t, os.Remove(filepath.Join(stageDir, "delta", "rule.json")))
			}
			if strings.HasSuffix(point, "live") {
				e.ReadBack = func(_ string, a rules.Activation) error {
					if a.Generation == c.Manifest.Generation {
						return errors.New("runtime rejected candidate")
					}
					return nil
				}
			}
			e.fault = func(h string) error {
				if h == point {
					return errors.New("interrupted")
				}
				return nil
			}
			r, err := e.Apply(p)
			if err == nil {
				t.Fatal("expected failure", r)
			}
			e.fault = nil
			if point == "before-index" || point == "after-index" {
				r, err = e.Reconcile(p.DeploymentID)
			}
			index, readErr := rules.ReadIndex(e.root)
			must(t, readErr)
			actual := index.Rules[id]
			if point == "after-index" {
				must(t, err)
				if r.State != Verified || actual.Generation != c.Manifest.Generation {
					t.Fatal(r)
				}
				again, err := e.Apply(p)
				must(t, err)
				if again.DeploymentID != r.DeploymentID {
					t.Fatal("lost response produced new deployment")
				}
			} else if actual.Generation != first.Generation || err == nil {
				t.Fatal("invalid recovery", actual, err)
			}
			if strings.HasSuffix(point, "live") && r.State != Recovered {
				t.Fatal("recovery not verified", r)
			}
			if point == "before-live" && actual.DeploymentID == first.DeploymentID {
				t.Fatal("recovery ABA")
			}
		})
	}
}

func TestConcurrentPublications(t *testing.T) {
	for _, mode := range []string{"same", "different", "collision"} {
		t.Run(mode, func(t *testing.T) {
			e := testEngine(t)
			other, key := "Other.exe", "other/probe"
			if mode == "same" {
				other = "Game.exe"
			}
			if mode == "collision" {
				key = "game/probe"
			}
			plans := []Plan{stage(t, e, testCandidate(t, "Game.exe", "one", "game/probe")), stage(t, e, testCandidate(t, other, "two", key))}
			var ready sync.WaitGroup
			ready.Add(2)
			e.fault = func(point string) error {
				if point == "ready" {
					ready.Done()
					ready.Wait()
				}
				return nil
			}
			results := make(chan error, 2)
			for _, p := range plans {
				go func() { _, err := e.Apply(p); results <- err }()
			}
			n := 0
			for range plans {
				err := <-results
				if err == nil {
					n++
				} else if mode == "same" && !errors.Is(err, ErrConflict) {
					t.Fatal(err)
				} else if mode == "collision" && !strings.Contains(err.Error(), "duplicate Action") {
					t.Fatal(err)
				}
			}
			idx, err := rules.ReadIndex(e.root)
			must(t, err)
			want := 1
			if mode == "different" {
				want = 2
			}
			if n != want || len(idx.Rules) != want {
				t.Fatal(n, idx)
			}
			must(t, CheckGlobal(e.root, idx))
		})
	}
}

func TestActiveReaderRejectsCorruption(t *testing.T) {
	e := testEngine(t)
	r := publish(t, e, testCandidate(t, "Game.exe", "one", ""))
	s, err := rules.OpenInstalled(e.root)
	must(t, err)
	d, err := s.Directory(r.RuleID)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(d, "unexpected"), []byte("tamper"), 0600))
	if _, err := s.Pin(context.Background(), r.RuleID); err == nil {
		t.Fatal("pinned corrupt generation")
	}
	if err = e.Verify(r.RuleID, Identity(r.Entry())); err == nil {
		t.Fatal("verified corrupt generation")
	}
	idx, err := rules.ReadIndex(e.root)
	must(t, err)
	idx.Rules["GAME.exe"] = r.Entry()
	raw, _ := json.Marshal(idx)
	must(t, os.WriteFile(filepath.Join(e.root, rules.ActiveFile), raw, 0600))
	if _, err := s.Resolve(r.RuleID); err == nil {
		t.Fatal("accepted colliding index")
	}
	must(t, os.Remove(filepath.Join(e.root, rules.ActiveFile)))
	if _, err := s.Resolve(r.RuleID); err == nil {
		t.Fatal("enumerated after index loss")
	}
}

func TestObservationSetupOnlyAddsBothConfigs(t *testing.T) {
	pair := []string{rulepackage.EvidenceConfig, rulepackage.VisualLogConfig}
	if !IsObservationSetup(rulepackage.Diff{Base: "installed", Added: pair}) {
		t.Fatal("expected first-time setup")
	}
	for _, d := range []rulepackage.Diff{{Added: pair}, {Base: "installed", Added: pair[:1]}, {Base: "installed", Added: pair, Changed: []string{"rule.json"}}, {Base: "installed", Added: pair, Removed: []string{"action"}}, {Base: "installed", Added: append(pair, "other")}} {
		if IsObservationSetup(d) {
			t.Fatalf("accepted %+v", d)
		}
	}
}
