package imagefx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

func TestFilterCompilation(t *testing.T) {
	pass := Pass{Filter: "mask.fx", Backend: "d3d11", Parameters: map[string]int{"gain": 3}}
	src := []byte(`// scalar output, shared register and operator precedence
        int score(int3 c) { int x = max(c.r, red(0,0)); return x - 2 * p.gain; }`)
	p, err := compile(pass, src)
	if err != nil {
		t.Fatal(err)
	}
	expected := []Instruction{{"r", 0, 0}, {"max", 0, 0}, {"const", 2, 0}, {"const", 3, 0}, {"*", 2, 3}, {"-", 1, 4}}
	if !reflect.DeepEqual(p.Code, expected) || p.Output != [3]int{5, 5, 5} || p.SourceSHA256 != ruleinventory.Hash(src) {
		t.Fatalf("program: %+v", p)
	}
	rgb, err := compile(Pass{}, []byte(`int3 filter(int3 c) {
        int w = max(1,percentile(95) - percentile(2));
        return int3(red(-2,1), green(1,0), blue(0,-1) * 255 / w);
    }`))
	if err != nil || rgb.Code[rgb.Output[0]] != (Instruction{"r", -2, 1}) || rgb.Code[rgb.Output[1]] != (Instruction{"g", 1, 0}) || rgb.Code[rgb.Output[2]].Op != "/" {
		t.Fatal(err, rgb)
	}
}

func TestRejectInvalidSource(t *testing.T) {
	for _, expr := range []string{
		"p.missing", "c.w", "c.r/0", "1/c.b", "1/(c.r-1)", "2 / -1", "65535 * 65535",
		"-65535 * 65535", "true", "2.0", "1u", "0xff", "00", "65536", "-65536",
		"percentile(0)", "percentile(101)", "red(3,0)", "green(c.r,0)", "blue(-3,1)",
		"sample(0,0)", "c.r; return c.b", "min(1)", "2+", "", "c.r % 3", "c.r || c.g",
		strings.Repeat("(", 25) + "1" + strings.Repeat(")", 25), strings.Repeat("c.r+", 100) + "1",
	} {
		if _, err := compile(Pass{}, []byte("int score(int3 c){return "+expr+";}")); err == nil {
			t.Errorf("accepted %q", expr)
		}
	}
	for _, src := range []string{
		"", "int score(int3 c){int x=x;return x;}", "int score(int3 c){int a=1;int a=2;return a;}",
		"int score(int3 c){int red=1;return 0;}", "int score(int3 c){int x=1;x=2;return x;}",
		"int score(int3 c){while (1){}return 0;}", "int3 filter(int3 c){return int3(1,2);}",
		"#include <foo>\nint score(int3 c){return 0;}", "int score(int3 c){return 0;} extra",
		"int score(int3 c){return 0;}/*", "int score(int3 c){return 0;}" + strings.Repeat(" ", MaxSourceBytes),
	} {
		if _, err := compile(Pass{}, []byte(src)); err == nil {
			t.Errorf("accepted %.80s", src)
		}
	}
	if _, err := compile(Pass{Parameters: map[string]int{"typo": 10}}, []byte("int score(int3 c){return c.b;}")); err == nil {
		t.Fatal("unused parameter")
	}
}

func TestManifestAndFiles(t *testing.T) {
	const p = `{"filter":"alpha.fx","backend":"cpu"}`
	const q = `{"filter":"beta.fx","backend":"d3d11"}`
	raw := json.RawMessage(`{"detection":[` + p + "," + q + `],"recognition":[` + p + `]}`)
	cfg, err := Parse(raw, true)
	if err != nil || !reflect.DeepEqual(cfg.Files(), []string{"Filters/alpha.fx", "Filters/beta.fx"}) {
		t.Fatal(err, cfg)
	}
	if _, err = Parse(raw, false); err == nil {
		t.Fatal("single-line accepted detection")
	}
	if plan, err := Load("", nil, false); err != nil || plan != nil {
		t.Fatal("legacy manifest", err)
	}
	if _, err := Load("", raw, true); err == nil {
		t.Fatal("relative root")
	}
	for _, s := range []string{"null", "{}", "[]", `{"Detection":[` + p + `]}`, `{"detection":null}`, `{"detection":[]}`,
		`{"detection":[` + p + `],"detection":[` + p + `]}`, `{"recognition":[null]}`,
		`{"recognition":[` + strings.Repeat(p+",", 3) + p + "]}", `{"recognition":[{"filter":"x.fx"}]}`,
	} {
		if _, err := Parse([]byte(s), true); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, v := range []string{"../x.fx", "Filters/x.fx", "/x.fx", "X.fx", `a\b.fx`, "con.fx", "com1.fx", "a.fx:stream", "a.fx.exe", strings.Repeat("a", 64) + ".fx"} {
		b, _ := json.Marshal(Config{Recognition: []Pass{{Filter: v, Backend: "cpu"}}})
		if _, err := Parse(b, true); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	for _, tail := range []string{`"backend":"auto"`, `"backend":null`, `"backend":"cpu","source":"raw"`, `"backend":"cpu","parameters":null`,
		`"backend":"cpu","parameters":{"k":null}`, `"backend":"cpu","parameters":{"x":1.2}`, `"backend":"cpu","parameters":{"x":65536}`, `"backend":"cpu","parameters":{"-x":0}`} {
		if _, err := Parse([]byte(`{"recognition":[{"filter":"a.fx",`+tail+`}]}`), true); err == nil {
			t.Errorf("accepted %s", tail)
		}
	}
}

func TestFilterLinkRejected(t *testing.T) {
	tmp := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmp, "Filters"), 0700); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "source.fx")
	if err := os.WriteFile(external, []byte("int score(int3 c){return c.g;}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(tmp, "Filters", "mask.fx")); err != nil {
		t.Skip(err)
	}
	if _, err := Load(tmp, []byte(`{"recognition":[{"filter":"mask.fx","backend":"cpu"}]}`), false); err == nil {
		t.Fatal("followed filter link")
	}
}

func FuzzCompile(f *testing.F) {
	f.Add("int score(int3 c){return (c.g-30)*2;}")
	f.Add("int3 filter(int3 c){return int3(red(1,0),green(0,1),percentile(1));}")
	f.Fuzz(func(t *testing.T, s string) {
		if p, err := compile(Pass{}, []byte(s)); err == nil {
			if len(p.Code) > MaxInstructions {
				t.Fatal("budget")
			}
			for _, n := range p.Output {
				if n < 0 || n >= len(p.Code) {
					t.Fatal("invalid output")
				}
			}
		}
	})
}
