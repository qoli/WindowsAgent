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
		func(c *Config) { c.Limits.Decisions = 41 }, func(c *Config) { c.Limits.Seconds = 901 }, func(c *Config) { c.Limits.Actions = 21 },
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
	if b.observe(next.Header) != ErrNotAllowed {
		t.Fatal("wrong starting foreground")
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
	if b.observe(next.Header) != ErrBinding {
		t.Fatal("accepted generation change")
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
	if !changed(a, b, point, nil) || changed(a, b, point, motion) || !changed(a, b, &Point{20, 20}, motion) {
		t.Fatal("glyph spanning four tile corners or motion exemption")
	}
	paint(b, 200, 200, 1, 1, 1)
	if !changed(a, b, point, motion) {
		t.Fatal("exempted motion outside declared rectangle")
	}
	clear(b.Pixels)
	paint(b, 483, 249, 20, 6, 19)
	if !changed(a, b, point, nil) || changed(a, b, nil, nil) {
		t.Fatal("target-local threshold")
	}
	clear(b.Pixels)
	paint(b, 10, 10, 80, 80, 20)
	if !changed(a, b, point, motion) {
		t.Fatal("global change exempted")
	}
	clear(b.Pixels)
	paint(b, 31, 31, 2, 4, 255)
	if changed(a, b, nil, nil) {
		t.Fatal("sub-threshold glyph")
	}
	b.SHA256 = a.SHA256
	close(binding)
	if !changed(a, b, nil, nil) {
		t.Fatal("revoked binding survived identical pixels")
	}
}
