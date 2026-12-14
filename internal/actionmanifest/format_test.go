package actionmanifest

import (
	"encoding/json"
	"testing"
)

func TestStrictVersion(t *testing.T) {
	for _, bad := range []string{"null", "0", "2", "1.0", `"1"`} {
		var v Version
		if json.Unmarshal([]byte(bad), &v) == nil {
			t.Error(bad)
		}
	}
	for _, bad := range []string{`{"runtimePackageVersion":1,"taskDocument":null}`, `{"runtimePackageVersion":1,"TaskDocument":""}`, `{"RuntimePackageVersion":1}`} {
		if RuntimeV1.Check([]byte(bad), nil) == nil {
			t.Error(bad)
		}
	}
	if RuntimeV1.Check([]byte(`{"runtimePackageVersion":1}`), []string{"TASK.md"}) == nil {
		t.Fatal("accepted task in runtime files")
	}
}
