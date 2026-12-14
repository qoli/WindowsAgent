// Package actionmanifest distinguishes source manifests from runtime projections.
package actionmanifest

import (
	"encoding/json"
	"errors"
	"strings"
)

// Version is absent on source manifests. A present version is never a
// request to relax source validation, even when explicitly set to zero.
type Version uint32

const RuntimeV1 Version = 1

func (v *Version) UnmarshalJSON(data []byte) error {
	if string(data) != "1" {
		return errors.New("unsupported runtimePackageVersion")
	}
	*v = RuntimeV1
	return nil
}

// Check rejects mixed formats, including a null or empty source-only field.
func (v Version) Check(data []byte, files []string) error {
	if v == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if v != RuntimeV1 || fields["runtimePackageVersion"] == nil {
		return errors.New("noncanonical runtime package version")
	}
	for field := range fields {
		if strings.EqualFold(field, "taskDocument") {
			return errors.New("runtime package contains taskDocument")
		}
	}
	for _, name := range files {
		if strings.EqualFold(name, "TASK.md") {
			return errors.New("runtime package contains TASK.md")
		}
	}
	return nil
}
