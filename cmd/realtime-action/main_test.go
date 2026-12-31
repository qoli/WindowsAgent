package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

func TestKeyboardPanelCasesRequirePrivateBinding(t *testing.T) {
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
			save := func() {
				t.Helper()
				b, err := json.Marshal(doc)
				if err != nil || os.WriteFile(path, b, 0600) != nil {
					t.Fatal("write fixture", err)
				}
			}
			input := name != "release"
			save()
			if _, err := load(path, input); err == nil {
				t.Fatal("unbound case passed validation")
			}
			scope["foregrounds"] = []any{map[string]any{"executable": "Fixture.exe", "pid": 91, "path": `C:\Fixture.exe`}}
			save()
			c, err := load(path, input)
			modified := strings.HasPrefix(name, "mod-")
			if err != nil || c.Limits.Actions >= c.Limits.Decisions || (c.Scope.Keyboard != nil) != (input && !modified) {
				t.Fatal("invalid bound case", err)
			}
			if modified && (c.Limits.Actions != 1 || len(c.Scope.Operations) != 1 || len(c.Scope.ModifiedClicks) != 1 || c.Scope.Region == nil) {
				t.Fatal("modified click cases require exactly one scoped combination")
			}
		})
	}
}

const watchEpisode = `{
 "task":{"goal":"Inspect one panel","guide":"Read the word.\nNo input. HANDOFF if unknown.","condition":"The word is present"},
 "scope":{"foregrounds":[{"executable":"Panel.exe","pid":7}]},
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
	live := with(with(watchEpisode, `"actions":0`, `"actions":1`), `"foregrounds":`, `"operations":["CLICK"],"region":{"left":0,"top":0,"right":400,"bottom":300},"foregrounds":`)
	mod := with(live, `"CLICK"]`, `"MODCLICK"],"modifiedClicks":[{"button":"LEFT","keys":["Key_LeftControl"]}]`)
	keys := with(with(watchEpisode, `"actions":0`, `"actions":1`), `"foregrounds":`, `"operations":["PRESS","CHORD","HOLD","TEXT"],"keyboard":{"keys":["Key_W"],"chords":[["Key_LeftControl","Key_A"]],"holds":[{"keys":["Key_W"],"maxMs":300}],"maxTextChars":8},"foregrounds":`)
	for _, tc := range []struct {
		name, src    string
		input, valid bool
	}{
		{"read-only", watchEpisode, false, true},
		{"no operations", with(watchEpisode, `"foregrounds"`, `"operations":[],"foregrounds"`), false, true},
		{"live", live, true, true},
		{"modifier click", mod, true, true},
		{"modifier click missing switch", mod, false, false},
		{"missing combination", with(live, "CLICK", "MODCLICK"), true, false},
		{"implicit combination", with(mod, "MODCLICK", "CLICK"), true, false},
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
		{"unknown field", with(live, "pid", "process"), true, false},
		{"duplicate", with(live, `"pid":7`, `"pid":8,"pid":7`), true, false},
		{"ambiguous", with(live, `"pid":7`, `"pid":8,"PID":7`), true, false},
		{"misspelled", with(live, `"task"`, `"TASK"`), true, false},
		{"partial rectangle", with(live, `"left":0,`, ""), true, false},
		{"null coordinate", with(live, `"left":0`, `"left":null`), true, false},
		{"null grant", with(live, `"pid":7`, `"pid":null`), true, false},
		{"empty PID", with(live, `"pid":7`, `"pid":0`), true, false},
		{"out of range", with(live, `"pid":7`, `"pid":4294967296`), true, false},
		{"excess deadline", with(live, `"seconds":12`, `"seconds":9999999999999`), true, false},
		{"missing limit", with(watchEpisode, `"actions":0,`, ""), false, false},
		{"trailing value", watchEpisode + "{}", false, false},
		{"invalid UTF8", with(watchEpisode, "Inspect", "\xff"), false, false},
		{"oversized document", watchEpisode + strings.Repeat(" ", 65536), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.src), 0600); err != nil {
				t.Fatal(err)
			}
			c, err := load(path, tc.input)
			if (err == nil) != tc.valid {
				t.Fatalf("load = %v, want valid=%v", err, tc.valid)
			}
			if err == nil && (c.Scope.Foregrounds[0].PID != 7 || (len(c.Scope.Operations) > 0) != tc.input) {
				t.Fatal("grants changed during load")
			}
		})
	}
}
