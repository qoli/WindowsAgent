package watchdog

import (
	"encoding/json"
	"errors"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// StopGuard consults an existing producer status only when its process is
// absent. Never treat an unreadable file as permission to launch.
type StopGuard struct {
	Directory string `json:"directory"`
	Field     string `json:"field"`
	Value     string `json:"value"`
}

var guardName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

func (g *StopGuard) valid() bool {
	return guardName.MatchString(g.Directory) && filepath.IsLocal(g.Directory) && guardName.MatchString(g.Field) && guardName.MatchString(g.Value)
}

func (g *StopGuard) stopped(exe string) (bool, error) {
	if g == nil {
		return false, nil
	}
	dir := filepath.Join(filepath.Dir(exe), g.Directory)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return false, errors.New("stop guard directory unavailable")
	}
	name := filepath.Join(dir, "status.json")
	info, err = os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false, errors.New("stop guard status unavailable")
	}
	f, err := os.Open(name)
	if err != nil {
		return false, err
	}
	defer f.Close()
	const limit = 8192
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return false, err
	}
	var fields map[string]json.RawMessage
	var state string
	if len(b) > limit || strictjson.Validate(b) != nil || json.Unmarshal(b, &fields) != nil || json.Unmarshal(fields[g.Field], &state) != nil || state == "" {
		return false, errors.New("invalid stop guard status")
	}
	return state == g.Value, nil
}
