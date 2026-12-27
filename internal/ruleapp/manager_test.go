package ruleapp

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func example() binding {
	return binding{ID: "tool", RuleID: "Game.exe", Owner: "C:\\Example\\Game.exe", Directory: "Tool", Image: asset{"Tool.exe", strings.Repeat("1", 64)}, Helpers: []asset{{"Child.exe", strings.Repeat("2", 64)}}, Args: []string{"--with-feature"}}
}

func TestLocalBindings(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, configName)
	if c, e := loadConfig(dir); e != nil || len(c) != 0 {
		t.Fatal(c, e)
	}
	set := func(bs ...binding) {
		if err := rulefs.WriteJSON(name, config{1, bs}); err != nil {
			t.Fatal(err)
		}
	}
	b := example()
	set(b)
	c, e := loadConfig(dir)
	if e != nil || c["tool"].digest() != b.digest() {
		t.Fatal(c, e)
	}
	for _, mutate := range []func(*binding){
		func(b *binding) { b.Owner = "C:\\Fake.exe" },
		func(b *binding) { b.Owner = "\\\\host\\share\\Game.exe" },
		func(b *binding) { b.Owner = "C:\\..\\Game.exe" },
		func(b *binding) { b.Directory = "a/b" },
		func(b *binding) { b.Directory = ".." },
		func(b *binding) { b.ID = "../outside" },
		func(b *binding) { b.Image.Name = "../bad.exe" },
		func(b *binding) { b.Image.Name = "Tool.bat" },
		func(b *binding) { b.Image.Name = "stream:bad.exe" },
		func(b *binding) { b.Helpers[0].SHA256 = "" },
		func(b *binding) { b.Helpers[0].Name = "tool.exe" },
		func(b *binding) { b.Args = []string{"--key extra"} },
		func(b *binding) { b.Args = []string{"--path=c:"} },
		func(b *binding) { b.Args = nil },
	} {
		bad := example()
		mutate(&bad)
		set(bad)
		if _, err := loadConfig(dir); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	set(b, b)
	if _, err := loadConfig(dir); err == nil {
		t.Fatal("duplicate accepted")
	}
	for _, raw := range []string{"{}", "null", `{"schemaVersion":1,"apps":[],"command":"run"}`, `{"schemaVersion":1,"apps":[],"apps":[]}`, strings.Repeat(" ", 65536) + "{}"} {
		if err := os.WriteFile(name, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(dir); err == nil {
			t.Fatal("invalid record accepted")
		}
	}
}

type simulatedProcess struct {
	id      identity
	gone    bool
	closed  int
	waitErr error
}

func (p *simulatedProcess) identity() identity    { return p.id }
func (p *simulatedProcess) exited() (bool, error) { return p.gone, p.waitErr }
func (p *simulatedProcess) close() error          { p.closed++; return nil }

type scenario struct {
	root                        string
	f                           foreground.Info
	ownerProcess, childProcess  *simulatedProcess
	attempts, starts            int
	generation                  string
	ruleErr, ownerErr, startErr error
	interrupt                   func()
	logs                        bytes.Buffer
}

func (s *scenario) foreground() (foreground.Info, error)     { return s.f, nil }
func (s *scenario) owner(f foreground.Info) (process, error) { return s.ownerProcess, s.ownerErr }
func (s *scenario) launch(b binding, valid func() bool) (process, error) {
	s.attempts++
	if s.interrupt != nil {
		s.interrupt()
	}
	if !valid() {
		return nil, errStale
	}
	if s.startErr != nil {
		return nil, s.startErr
	}
	s.starts++
	s.childProcess = &simulatedProcess{id: identity{uint32(100 + s.starts), 20, 1}}
	return s.childProcess, nil
}
func (s *scenario) manager() *manager {
	return newManager(s.root, func(context.Context, string, string) (string, error) { return s.generation, s.ruleErr }, s, slog.New(slog.NewTextHandler(&s.logs, nil)))
}
func fixture(t *testing.T) *scenario {
	t.Helper()
	b := example()
	s := &scenario{root: t.TempDir(), ownerProcess: &simulatedProcess{id: identity{5, 10, 1}}, generation: "a", f: foreground.Info{ObservedAt: time.Now(), ProcessID: 5, ExecutableName: "game.exe", ExecutablePath: "c:\\Example\\game.exe"}}
	if err := rulefs.WriteJSON(filepath.Join(s.root, configName), config{1, []binding{b}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBoundLifetime(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	m := s.manager()
	defer m.shutdown()
	f := s.f
	f.ExecutablePath = "D:\\other\\game.exe"
	m.step(ctx, f)
	if s.attempts != 0 {
		t.Fatal("wrong image admitted")
	}
	m.step(ctx, s.f)
	c := s.childProcess
	if c == nil {
		t.Fatal(s.logs.String())
	}
	for i := 0; i < 50; i++ {
		m.step(ctx, foreground.Info{})
		m.step(ctx, s.f)
	}
	s.generation = "b"
	m.step(ctx, s.f)
	if s.starts != 1 || m.slots["tool"].generation != "b" {
		t.Fatal(s.logs.String())
	}
	s.ruleErr = rules.ErrInvalidSelection
	m.step(ctx, s.f)
	s.ownerProcess.waitErr = errors.New("wait")
	m.step(ctx, s.f)
	if c.closed != 0 {
		t.Fatal("observation error caused termination")
	}
	s.ownerProcess.waitErr = nil
	s.ruleErr = nil
	f = s.f
	f.ProcessID = 7
	m.step(ctx, f)
	if s.starts != 1 {
		t.Fatal("a second owner took over")
	}
	s.ownerProcess.gone = true
	m.step(ctx, foreground.Info{})
	if c.closed != 1 || s.ownerProcess.closed != 1 || len(m.slots) != 0 {
		t.Fatal("owner exit cleanup")
	}
	s.ownerProcess = &simulatedProcess{id: identity{5, 12, 1}}
	m.step(ctx, s.f)
	if s.starts != 2 {
		t.Fatal("PID reuse did not start a new lifetime")
	}
	s.generation = ""
	m.step(ctx, s.f)
	if s.childProcess.closed != 1 || s.starts != 2 {
		t.Fatal("revocation ignored")
	}
}

func TestSuppressionSurvivesRestart(t *testing.T) {
	for _, kind := range []string{"manual", "external", "launch-failed"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s := fixture(t)
			m := s.manager()
			switch kind {
			case "external":
				s.startErr = errExternal
			case "launch-failed":
				s.startErr = errors.New("sensitive-path")
			}
			m.step(ctx, s.f)
			if s.childProcess != nil {
				s.childProcess.gone = true
			}
			m.step(ctx, s.f)
			m.shutdown()
			s.startErr = nil
			m = s.manager()
			defer m.shutdown()
			m.step(ctx, s.f)
			m.step(ctx, foreground.Info{})
			m.step(ctx, s.f)
			if s.attempts != 1 || !m.slots["tool"].paused || strings.Contains(s.logs.String(), "sensitive-path") {
				t.Fatal(s.logs.String())
			}
			s.ownerProcess.gone = true
			m.step(ctx, foreground.Info{})
			s.ownerProcess = &simulatedProcess{id: identity{5, 13, 1}}
			m.step(ctx, s.f)
			if s.attempts != 2 || m.slots["tool"].child == nil {
				t.Fatal("leaked suppression", s.logs.String())
			}
		})
	}
}

func TestLaunchFence(t *testing.T) {
	for _, kind := range []string{"focus", "config", "rule", "exit", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := fixture(t)
			m := s.manager()
			defer m.shutdown()
			s.interrupt = func() {
				switch kind {
				case "focus":
					s.f.ProcessID++
				case "config":
					if e := os.Remove(filepath.Join(s.root, configName)); e != nil {
						t.Fatal(e)
					}
				case "rule":
					s.generation = "b"
				case "exit":
					s.ownerProcess.gone = true
				case "cancel":
					cancel()
				}
			}
			m.step(ctx, s.f)
			if s.starts != 0 || s.attempts != 1 || s.ownerProcess.closed != 1 || len(m.slots) > 0 {
				t.Fatal(s.logs.String())
			}
		})
	}
}

func TestRemovalAndManagerShutdown(t *testing.T) {
	s := fixture(t)
	m := s.manager()
	ctx := context.Background()
	m.step(ctx, s.f)
	m.shutdown()
	if s.childProcess.closed != 1 {
		t.Fatal("agent exit leaked child")
	}
	m = s.manager()
	defer m.shutdown()
	m.step(ctx, s.f)
	if s.starts != 2 {
		t.Fatal("manager shutdown recorded as quit")
	}
	if err := os.Remove(filepath.Join(s.root, configName)); err != nil {
		t.Fatal(err)
	}
	m.step(ctx, foreground.Info{})
	if s.childProcess.closed != 1 || len(m.slots) > 0 {
		t.Fatal("binding removal ignored")
	}
}

func TestInstalledSelection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	data := []byte(`{"schemaVersion":7,"description":"A.","runtimeProfiles":{},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`)
	entries, e := ruleinventory.FromFiles(map[string][]byte{"rule.json": data})
	if e != nil {
		t.Fatal(e)
	}
	gen := ruleinventory.Digest(entries)
	dest := filepath.Join(dir, "Game.exe", "versions", gen)
	if e := os.MkdirAll(dest, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dest, "rule.json")
	if e := os.WriteFile(file, data, 0600); e != nil {
		t.Fatal(e)
	}
	index := rules.EmptyIndex()
	index.Rules["Game.exe"] = rules.Activation{Generation: gen, DeploymentID: strings.Repeat("1", 32), InstalledAt: time.Now(), Source: rules.Source{GitRevision: strings.Repeat("2", 40)}}
	if e := rulefs.WriteJSON(filepath.Join(dir, rules.ActiveFile), index); e != nil {
		t.Fatal(e)
	}
	store, e := rules.OpenInstalled(dir)
	if e != nil {
		t.Fatal(e)
	}
	selectRule := installed(store)
	if g, e := selectRule(ctx, "Game.exe", ""); e != nil || g != gen {
		t.Fatal(g, e)
	}
	if g, e := selectRule(ctx, "Absent.exe", ""); e != nil || g != "" {
		t.Fatal(g, e)
	}
	if e := os.WriteFile(file, append(data, ' '), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := selectRule(ctx, "Game.exe", ""); e == nil {
		t.Fatal("altered Rule passed admission")
	}
	if e := os.Remove(filepath.Join(dir, rules.ActiveFile)); e != nil {
		t.Fatal(e)
	}
	if _, e := selectRule(ctx, "Game.exe", gen); e == nil {
		t.Fatal("missing index treated as revocation")
	}
}
