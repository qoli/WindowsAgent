package inputaction

import (
	"github.com/qoli/WindowsAgent/internal/clipboardcopy"
	"testing"
)

func TestCopySectionManifest(t *testing.T) {
	manifest := Manifest{
		SchemaVersion: 1, Version: 1, Title: "Projection", InputSchema: "input.json", OutputSchema: "output.json",
		TaskDocument: "TASK.md", Files: []string{"input.json", "output.json", "TASK.md"},
		Selector: Selector{InputField: "modifier"}, BindingSource: BindingSource{Type: BindingSourceLiteral},
		Bindings: map[string]Binding{"CTRL": {Key: "Key_C"}},
		Gesture:  Gesture{Type: clipboardcopy.Gesture, FieldPattern: "\\ALabel: (value)\\r?\\n", LinePattern: "\\AValue: ([0-9]+)\\z", SectionDelimiter: "--"},
	}
	if err := validateManifest(manifest); err != nil {
		t.Fatal(err)
	}
	for label, edit := range map[string]func(*Manifest){
		"missing pattern":   func(p *Manifest) { p.Gesture.LinePattern = "" },
		"missing delimiter": func(p *Manifest) { p.Gesture.SectionDelimiter = "" },
		"invalid header":    func(p *Manifest) { p.Gesture.FieldPattern = "(test)" },
		"invalid line":      func(p *Manifest) { p.Gesture.LinePattern = "\\A(.*)\\z" },
		"substitution":      func(p *Manifest) { p.Selector.InputField = "pattern" },
		"press":             func(p *Manifest) { p.Gesture.Type = "press"; p.Gesture.FieldPattern = ""; p.Gesture.HoldMS = 40 },
		"leased":            func(p *Manifest) { p.Gesture.LeaseMS = 500 },
		"other key":         func(p *Manifest) { p.Bindings = map[string]Binding{"CTRL": {Key: "Key_S"}} },
	} {
		t.Run(label, func(t *testing.T) {
			bad := manifest
			edit(&bad)
			if validateManifest(bad) == nil {
				t.Fatal("accepted unsafe gesture")
			}
		})
	}
}
