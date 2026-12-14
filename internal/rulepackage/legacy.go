package rulepackage

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// ProjectLegacy is used only during the coordinated v6 upgrade. Re-use
// installed Action files after proving that the only descriptor changes
// are the schema bump and removal of the old Skill publication field.
func ProjectLegacy(dir string, descriptor []byte, m Manifest) (map[string][]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	old, err := ruleinventory.Read(dir, rules.RuleFilename, 64<<10)
	if err != nil {
		return nil, err
	}
	parse := func(b []byte) (map[string]any, error) {
		if err := strictjson.Validate(b); err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var obj map[string]any
		err := dec.Decode(&obj)
		return obj, err
	}
	previous, err := parse(old)
	if err != nil {
		return nil, err
	}
	next, err := parse(descriptor)
	if err != nil {
		return nil, err
	}
	if previous["schemaVersion"] != json.Number("6") || next["schemaVersion"] != json.Number("7") {
		return nil, errors.New("expected a v6 to v7 migration")
	}
	previous["schemaVersion"] = json.Number("7")
	delete(previous, "skills")
	if !reflect.DeepEqual(previous, next) {
		return nil, errors.New("installed Rule descriptor differs from the migration source")
	}
	files, err := projectDescriptor(dir, m.RuleID, true, descriptor)
	if err != nil {
		return nil, err
	}
	inventory, err := ruleinventory.FromFiles(files)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(inventory, m.Files) {
		return nil, errors.New("installed runtime dependencies differ from the migration source")
	}
	return files, nil
}
