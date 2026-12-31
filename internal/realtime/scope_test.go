package realtime

import (
	"errors"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

func fixtureConfig() Config {
	return Config{Task: fixtureTask, Scope: Scope{Foregrounds: []Target{{Executable: "Fixture.exe", PID: 77}, {Executable: "Other.exe"}}, Operations: []Operation{Click, Right}, Region: &Rect{200, 100, 800, 450}, Motion: &Rect{0, 0, 90, 90}}, Limits: Limits{Decisions: 8, Actions: 3, Repeat: 1, Seconds: 60, MaxAgeMS: 1700}}
}

func TestScopeRejectsAmbiguousGrants(t *testing.T) {
	c := fixtureConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !c.Scope.permit(Right, Point{200, 100}, 1000, 500) || c.Scope.permit(Click, Point{800, 300}, 1000, 500) || c.Scope.permit(Wait, Point{200, 100}, 1000, 500) {
		t.Fatal("bad half-open permission")
	}
	full := fixtureConfig()
	full.Scope.Region, full.Scope.Motion, full.Scope.FullScreen = nil, nil, true
	if err := full.Validate(); err != nil || !full.Scope.permit(Click, Point{0, 0}, 1000, 500) {
		t.Fatal("explicit whole-screen grant rejected", err)
	}
	full.Scope.FullScreen = false
	if full.Validate() != ErrScope || full.Scope.permit(Click, Point{0, 0}, 1000, 500) {
		t.Fatal("implicit whole-screen grant")
	}
	for i, mutate := range []func(*Config){
		func(c *Config) { c.Scope.FullScreen = true },
		func(c *Config) { c.Limits.Seconds = 0 }, func(c *Config) { c.Limits.Actions = -1 },
		func(c *Config) { c.Limits.Actions = 0 }, func(c *Config) { c.Scope.Operations = nil },
		func(c *Config) { c.Scope.Operations = []Operation{Done} }, func(c *Config) { c.Scope.Operations = []Operation{Click, Click} },
		func(c *Config) { c.Scope.Region = nil }, func(c *Config) { c.Scope.Motion.Left = -1 },
		func(c *Config) { c.Scope.Motion.Right = 220; c.Scope.Motion.Bottom = 130 },
		func(c *Config) { c.Scope.Foregrounds[0].Executable = "other.EXE" },
		func(c *Config) { c.Scope.Foregrounds[0].Generation = "latest" },
		func(c *Config) { c.Scope.Foregrounds[0].Path = `C:\Other.exe` },
		func(c *Config) { c.Scope.Foregrounds[0].Executable = "foo/one.exe" },
		func(c *Config) { c.Limits.Repeat = 0 }, func(c *Config) { c.Limits.Decisions = 0 }, func(c *Config) { c.Limits.MaxAgeMS = 0 },
	} {
		c := fixtureConfig()
		mutate(&c)
		if !errors.Is(c.Validate(), ErrScope) {
			t.Fatalf("unsafe config %d", i)
		}
	}
}

func TestBindingsObserveAuthorizedTransitionsWithoutRetargeting(t *testing.T) {
	c := fixtureConfig()
	b := bindings{scope: c.Scope}
	first := fixtureSample(1, 1, nil)
	next := fixtureSample(2, 2, nil)
	next.ForegroundExecutable, next.ForegroundPath = "Other.exe", `C:\Other.exe`
	next.Source.PID = 99
	next.Source.RuleStatus, next.Source.RuleID, next.Source.Generation = "matched", "Other.exe", strings.Repeat("a", 64)
	if b.observe(next.Header) != nil {
		t.Fatal("rejected authorized start")
	}
	if b.observe(first.Header) != nil || b.observe(next.Header) != nil {
		t.Fatal("authorized crossing rejected")
	}
	again := fixtureSample(3, 3, nil)
	if b.observe(again.Header) != nil {
		t.Fatal("cannot return to original application")
	}
	again.Source.PID = 12
	if b.observe(again.Header) != ErrBinding {
		t.Fatal("accepted new PID")
	}
	next.Source.Generation = strings.Repeat("b", 64)
	if b.observe(next.Header) != nil {
		t.Fatal("failed to rebind generation")
	}
	b.scope.Foregrounds[1].Generation = strings.Repeat("a", 64)
	if b.observe(next.Header) != ErrBinding {
		t.Fatal("ignored generation pin")
	}
	next.Source.Monitor = "another"
	if b.observe(next.Header) != ErrDisplay {
		t.Fatal("accepted new display")
	}
	first.ForegroundExecutable, first.ForegroundPath = "Unknown.exe", `C:\Unknown.exe`
	if b.observe(first.Header) != ErrNotAllowed {
		t.Fatal("accepted unknown application")
	}
}

func TestNativeDrift(t *testing.T) {
	binding := make(chan struct{})
	a, b := fixtureSample(1, 1, binding), fixtureSample(2, 1, binding)
	a.Pixels = make([]byte, 4*a.Width*a.Height)
	b.Pixels = make([]byte, len(a.Pixels))
	b.SHA256 = strings.Repeat("b", 64)
	motion := &Rect{0, 0, 90, 90}
	point := &Point{500, 250}
	paint := func(s *evidencereader.Sample, x, y, w, h int, d byte) {
		for j := y; j < y+h; j++ {
			for i := x; i < x+w; i++ {
				s.Pixels[4*((s.Height-1-j)*s.Width+i)] = d
			}
		}
	}
	paint(b, 15, 15, 3, 3, 61)
	if !sceneDiagnostics(a, b, nil).Tile || sceneDiagnostics(a, b, motion).Tile || targetChanged(a, b, *point) {
		t.Fatal("glyph spanning four tile corners or motion exemption")
	}
	paint(b, 200, 200, 1, 1, 1)
	if !sceneDiagnostics(a, b, motion).Tile {
		t.Fatal("exempted motion outside declared rectangle")
	}
	clear(b.Pixels)
	// At the screen edge the denominator must use the clipped 36x18 box.
	paint(b, 0, 0, 6, 4, 19)
	if targetChanged(a, b, Point{}) {
		t.Fatal("24 pixels below clipped threshold")
	}
	paint(b, 6, 0, 1, 1, 19)
	if !targetChanged(a, b, Point{}) {
		t.Fatal("25 pixels above clipped threshold")
	}
	clear(b.Pixels)
	paint(b, 483, 249, 20, 6, 19)
	if !targetChanged(a, b, *point) || sceneDiagnostics(a, b, nil).Global {
		t.Fatal("target-local threshold")
	}
	clear(b.Pixels)
	paint(b, 10, 10, 80, 80, 20)
	if !sceneDiagnostics(a, b, motion).Global || targetChanged(a, b, *point) {
		t.Fatal("global change exempted")
	}
	clear(b.Pixels)
	paint(b, 31, 31, 2, 4, 255)
	if sceneDiagnostics(a, b, nil).Tile {
		t.Fatal("sub-threshold glyph")
	}
	b.SHA256 = a.SHA256
	close(binding)
	if compareBinding(a, b) != ErrSuperseded {
		t.Fatal("revoked binding survived identical pixels")
	}
}

func TestGuardIdentitySurvivesDiagnosticOnlyDrift(t *testing.T) {
	binding := make(chan struct{})
	a := fixtureSample(5, 1, binding)
	a.Pixels = make([]byte, 4*a.Width*a.Height)
	for _, tc := range []struct {
		name   string
		mutate func(*evidencereader.Sample)
		want   error
	}{
		{"reader", func(b *evidencereader.Sample) { b.ReaderID += "x" }, ErrFrame},
		{"run", func(b *evidencereader.Sample) { b.RunID += "x" }, ErrFrame},
		{"epoch", func(b *evidencereader.Sample) { b.Source.Epoch++ }, ErrFrame},
		{"size", func(b *evidencereader.Sample) { b.Width-- }, ErrFrame},
		{"truncated", func(b *evidencereader.Sample) { b.Pixels = b.Pixels[:1] }, ErrFrame},
		{"older", func(b *evidencereader.Sample) { b.Sequence = 4 }, ErrFrame},
		{"replacement", func(b *evidencereader.Sample) { b.Invalid = make(chan struct{}) }, ErrSuperseded},
	} {
		b := fixtureSample(6, 1, binding)
		b.Pixels = a.Pixels
		tc.mutate(b)
		if err := compareBinding(a, b); err != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestRestartRebindsWithoutRetargetingProposal(t *testing.T) {
	for _, viaOther := range []bool{false, true} {
		c := fixtureConfig()
		c.Scope.Foregrounds[0].PID = 0
		b := bindings{scope: c.Scope}
		old := fixtureSample(1, 1, make(chan struct{}))
		if err := b.observe(old.Header); err != nil {
			t.Fatal(err)
		}
		if viaOther {
			other := fixtureSample(2, 2, nil)
			other.ForegroundExecutable, other.ForegroundPath, other.Source.PID = "Other.exe", `C:\Other.exe`, 99
			if err := b.observe(other.Header); err != nil {
				t.Fatal(err)
			}
		}
		fresh := fixtureSample(3, 3, make(chan struct{}))
		fresh.Source.PID = 123
		if err := b.observe(fresh.Header); err != nil {
			t.Fatalf("restart viaOther=%t: %v", viaOther, err)
		}
		if compareBinding(old, fresh) != ErrSuperseded {
			t.Fatal("old proposal survived restart")
		}
		fresh.ForegroundPath = `C:\Elsewhere\Fixture.exe`
		if b.observe(fresh.Header) != nil {
			t.Fatal("implicitly pinned path")
		}
	}
}

func TestExplicitPathStillBinds(t *testing.T) {
	c := fixtureConfig()
	c.Scope.Foregrounds[0].Path = "C:\\Pinned\\Fixture.exe"
	b := bindings{scope: c.Scope}
	if b.observe(fixtureSample(1, 1, nil).Header) != ErrBinding {
		t.Fatal("ignored explicit path")
	}
}

func TestFullScreenDisplayRebind(t *testing.T) {
	b := bindings{scope: fixtureConfig().Scope}
	b.scope.Region = nil
	b.scope.Motion = nil
	b.scope.FullScreen = true
	p := fixtureSample(1, 1, nil)
	if b.observe(p.Header) != nil {
		t.Fatal("initial")
	}
	p.Width += 100
	p.Source.HDR = !p.Source.HDR
	if b.observe(p.Header) != nil {
		t.Fatal("full screen coordinates should rebind")
	}
}

func TestCallerBudgets(t *testing.T) {
	c := fixtureConfig()
	c.Limits.Decisions = 100
	c.Limits.Actions = 35
	c.Limits.Seconds = 1200
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestLongGuideFitsNativePrompts(t *testing.T) {
	c := fixtureConfig()
	c.Task.Guide = "read\n" + strings.Repeat("字", 1500)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}
