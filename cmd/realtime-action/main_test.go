package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

func TestKeyboardPanelCasesUseScreenScope(t *testing.T) {
	checkPanelCases(t, "cases.json", "mixed", "chord", "hold", "text", "cancel", "release")
	checkPanelCases(t, "modified-clicks.json", "mod-shift", "mod-ctrl", "mod-both")
}

func checkPanelCases(t *testing.T, filename string, names ...string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "keyboard", filename))
	if err != nil || strictjson.Validate(raw) != nil {
		t.Fatal("invalid panel cases", err)
	}
	var cases map[string]map[string]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			doc := cases[name]
			scope, ok := doc["scope"].(map[string]any)
			if !ok || scope["foregrounds"] != nil {
				t.Fatal("the fixture must not pre-authorize a process")
			}
			path := filepath.Join(t.TempDir(), "case.json")
			b, err := json.Marshal(doc)
			if err != nil || os.WriteFile(path, b, 0600) != nil {
				t.Fatal("write fixture", err)
			}
			input := name != "release"
			c, err := load(path, input)
			modified := strings.HasPrefix(name, "mod-")
			if err != nil || c.Limits.Actions >= c.Limits.Decisions || (c.Scope.Keyboard != nil) != (input && !modified) {
				t.Fatal("invalid screen case", err)
			}
			if modified && (c.Limits.Actions != 1 || len(c.Scope.Operations) != 1 || len(c.Scope.ModifiedClicks) != 1 || c.Scope.Region == nil) {
				t.Fatal("modified click cases require exactly one scoped combination")
			}
		})
	}
}

const watchEpisode = `{
 "task":{"goal":"Inspect one panel","guide":"Read the word.\nNo input. HANDOFF if unknown.","condition":"The word is present"},
 "scope":{},
 "limits":{"decisions":2,"actions":0,"repeat":1,"seconds":12,"maxAgeMs":1200}
}`

func TestPrivateEpisodeDocument(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if _, err := load("config.json", false); err == nil {
		t.Error("relative path accepted")
	}
	if _, err := load(dir, false); err == nil {
		t.Error("directory accepted")
	}
	with := func(src, key, value string) string { return strings.Replace(src, key, value, 1) }
	live := with(with(watchEpisode, `"actions":0`, `"actions":1`), `"scope":{}`, `"scope":{"operations":["CLICK"],"region":{"left":0,"top":0,"right":400,"bottom":300}}`)
	mod := with(live, `"CLICK"]`, `"CLICK"],"modifiedClicks":[{"button":"LEFT","keys":["Key_LeftControl"]}]`)
	keys := with(with(watchEpisode, `"actions":0`, `"actions":1`), `"scope":{}`, `"scope":{"operations":["PRESS","CHORD","HOLD","TEXT"],"keyboard":{"keys":["Key_W"],"chords":[["Key_LeftControl","Key_A"]],"holds":[{"keys":["Key_W"],"maxMs":300}],"maxTextChars":8}}`)
	for _, tc := range []struct {
		name, src    string
		input, valid bool
	}{
		{"independent observe", with(watchEpisode, `"guide":`, `"observePrompt":"Read both labels.\nInclude their positions.","guide":`), false, true},
		{"empty observe", with(watchEpisode, `"guide":`, `"observePrompt":"","guide":`), false, false},
		{"blank observe", with(watchEpisode, `"guide":`, `"observePrompt":" \n ","guide":`), false, false},
		{"null observe", with(watchEpisode, `"guide":`, `"observePrompt":null,"guide":`), false, false},
		{"invalid observe", with(watchEpisode, `"guide":`, `"observePrompt":"x\u0000","guide":`), false, false},
		{"optional decisions", with(watchEpisode, `"decisions":2,`, ""), false, true},
		{"optional seconds", with(watchEpisode, `"seconds":12,`, ""), false, true},
		{"optional age", with(watchEpisode, `,"maxAgeMs":1200`, ""), false, true},
		{"guide only", `{"task":{"goal":"Navigate","guide":"Open the menu","condition":"Menu visible"}}`, true, true},
		{"drag minimum", with(live, `"task":`, `"dragDurationMs":32,"task":`), true, true},
		{"drag maximum", with(live, `"task":`, `"dragDurationMs":2000,"task":`), true, true},
		{"drag zero", with(live, `"task":`, `"dragDurationMs":0,"task":`), true, false},
		{"drag too short", with(live, `"task":`, `"dragDurationMs":31,"task":`), true, false},
		{"drag too long", with(live, `"task":`, `"dragDurationMs":2001,"task":`), true, false},
		{"drag fractional", with(live, `"task":`, `"dragDurationMs":500.5,"task":`), true, false},
		{"guide only read", `{"task":{"goal":"Inspect","guide":"Read the menu","condition":"Menu visible"}}`, false, true},
		{"read-only", watchEpisode, false, true},
		{"no operations", with(watchEpisode, `"scope":{}`, `"scope":{"operations":[]}`), false, true},
		{"live", live, true, true},
		{"modifier click", mod, true, true},
		{"modifier click missing switch", mod, false, false},
		{"removed operation", with(mod, "CLICK", "MODCLICK"), true, false},
		{"wrong button", with(mod, "CLICK", "RIGHT"), true, false},
		{"invalid physical key", with(mod, "Key_LeftControl", "Key_1"), true, false},
		{"logical modifier rejected", with(mod, "Key_LeftControl", "CTRL"), true, false},
		{"no mapping field", with(mod, `"keys":`, `"modifiers":"CTRL","keys":`), true, false},
		{"duplicate button", with(mod, `"button":`, `"button":"RIGHT","button":`), true, false},
		{"alias button", with(mod, "button", "Button"), true, false},
		{"null keys", with(mod, `["Key_LeftControl"]`, "null"), true, false},
		{"keyboard only", keys, true, true},
		{"keyboard missing switch", keys, false, false},
		{"keyboard extra pointer region", with(keys, `"keyboard":`, `"fullScreen":true,"keyboard":`), true, false},
		{"implicit keyboard", with(keys, `"PRESS",`, ""), true, false},
		{"missing key", with(keys, `"keys":["Key_W"],`, ""), true, false},
		{"unbounded hold", with(keys, `,"maxMs":300`, ""), true, false},
		{"duplicate time", with(keys, `"maxMs":300`, `"maxMs":100,"maxMs":300`), true, false},
		{"extra text grant", with(keys, `,"TEXT"`, ""), true, false},
		{"invalid text length", with(keys, `"maxTextChars":8`, `"maxTextChars":null`), true, false},
		{"unknown option", with(keys, `"keyboard":{`, `"keyboard":{"allowAny":true,`), true, false},
		{"missing switch", live, false, false},
		{"implicit input", watchEpisode, true, false},
		{"missing grant", with(watchEpisode, `"actions":0`, `"actions":1`), true, false},
		{"obsolete process restriction", with(live, `"operations":`, `"foregrounds":[{"executable":"Panel.exe"}],"operations":`), true, false},
		{"duplicate", with(live, `"top":0`, `"top":8,"top":0`), true, false},
		{"ambiguous", with(live, `"top":0`, `"top":8,"TOP":0`), true, false},
		{"misspelled", with(live, `"task"`, `"TASK"`), true, false},
		{"partial rectangle", with(live, `"left":0,`, ""), true, false},
		{"null coordinate", with(live, `"left":0`, `"left":null`), true, false},
		{"excess deadline", with(live, `"seconds":12`, `"seconds":9999999999999`), true, false},
		{"no count", with(watchEpisode, `"actions":0,`, ""), false, true},
		{"no input quota", with(live, `"actions":1,`, ""), true, true},
		{"trailing value", watchEpisode + "{}", false, false},
		{"invalid UTF8", with(watchEpisode, "Inspect", "\xff"), false, false},
		{"whitespace does not consume model context", watchEpisode + strings.Repeat(" ", 65536), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.src), 0600); err != nil {
				t.Fatal(err)
			}
			c, err := load(path, tc.input)
			if (err == nil) != tc.valid {
				t.Fatalf("load = %v, want valid=%v", err, tc.valid)
			}
			if err == nil && ((len(c.Scope.Operations) > 0) != tc.input) {
				t.Fatal("grants changed during load")
			}
		})
	}
}

func TestGuideDoesNotGrantOrRestrictTools(t *testing.T) {
	path := filepath.Join(t.TempDir(), "episode.json")
	if err := os.WriteFile(path, []byte(`{"task":{"goal":"Move an item","guide":"Use DRAG once in the left panel.","condition":"Item moved."}}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := load(path, true)
	if err != nil || !c.Scope.Desktop || !c.Scope.FullScreen || c.Scope.Region != nil || c.Scope.Keyboard != nil || c.Scope.ModifiedClicks != nil || c.Limits.Decisions != 0 || c.Limits.Seconds != 0 || c.Limits.Actions != math.MaxInt {
		t.Fatal(c, err)
	}
	ro, err := load(path, false)
	if err != nil || len(ro.Scope.Operations) != 0 || ro.Limits.Actions != 0 {
		t.Fatal(ro, err)
	}
}

func TestStagePromptFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "episode.json")
	for _, key := range []string{"stabilityPrompt", "observePrompt", "decidePrompt", "locatePrompt"} {
		for _, value := range []string{`"first\n\nsecond"`, `""`, `" \n "`, `null`, `false`, `"x\u0000"`} {
			doc := strings.Replace(watchEpisode, `"guide":`, `"`+key+`":`+value+`,"guide":`, 1)
			if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := load(path, false)
			if (err == nil) != (value == `"first\n\nsecond"`) {
				t.Fatalf("%s=%s: %v", key, value, err)
			}
		}
	}
}

func TestEpisodeLocators(t *testing.T) {
	file := filepath.Join(t.TempDir(), "episode.json")
	for _, tc := range []struct {
		extra string
		want  string
	}{
		{"", "locate-text,locate-object"},
		{`,"locators":["locate-object"]`, "locate-object"},
		{`,"locators":["locate-vlm"]`, "locate-vlm"},
		{`,"locators":[]`, ""},
		{`,"locators":null`, ""},
		{`,"locators":["locate-text","locate-text"]`, ""},
		{`,"locators":["bad"]`, ""},
	} {
		data := `{"task":{"goal":"read","guide":"read the screen","condition":"read"}` + tc.extra + "}"
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := load(file, true)
		if (err != nil) != (tc.want == "") || err == nil && strings.Join(c.Locators.Effective(), ",") != tc.want {
			t.Fatal(tc, err, c)
		}
	}
}
