package ruledeploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"time"

	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// CheckLive reads only the loopback Capture API. It never starts a capture,
// requests input, or treats successful transport as proof of a game goal.
func (e *Engine) CheckLive(id string, entry rules.Activation) error {
	client := http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e.checkAPI(&client, "http://127.0.0.1:8787", id, entry)
}

func (e *Engine) checkAPI(client *http.Client, origin, id string, entry rules.Activation) error {
	read := func(path string) (map[string]any, int, error) {
		res, err := client.Get(origin + path)
		if err != nil {
			return nil, 0, err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		if err != nil {
			return nil, 0, err
		}
		if err = strictjson.Validate(b); err != nil {
			return nil, res.StatusCode, err
		}
		var v map[string]any
		err = json.Unmarshal(b, &v)
		return v, res.StatusCode, err
	}
	health, code, err := read("/healthz")
	if err != nil {
		return err
	}
	if code != 200 || health["status"] != "ok" || health["service"] != "windows-capture-agent" {
		return errors.New("unexpected Capture health")
	}
	catalogs := map[string]string{"actions": "v3", "scripts": "v1", "registrations": "v3", "runtimes": "v4"}
	expected := map[string]any{}
	if entry.Generation != "" {
		view, err := rules.OpenInstalled(e.root)
		if err != nil {
			return err
		}
		view, err = view.View()
		if err != nil {
			return err
		}
		actual, err := view.Activation(id)
		if err != nil || Identity(actual) != Identity(entry) {
			return ErrConflict
		}
		actions, _, err := view.ReadActions(id)
		if err != nil {
			return err
		}
		profiles, _, err := view.ReadRuntimeProfiles(id)
		if err != nil {
			return err
		}
		regs, _, err := view.ReadRegistrations(id)
		if err != nil {
			return err
		}
		scripts, _, err := view.ReadScripts(id)
		if err != nil {
			return err
		}
		items := []map[string]any{}
		for _, s := range scripts {
			p, err := scriptpackage.Load(s.Root, s.ID)
			if err != nil {
				return err
			}
			items = append(items, map[string]any{"id": s.ID, "title": p.Manifest.Title, "runtime": s.Runtime, "version": p.Manifest.Version,
				"inputSchema": json.RawMessage(p.InputSchema), "outputSchema": json.RawMessage(p.OutputSchema),
				"launcher": map[string]string{"method": "POST", "url": "/v1/scripts/run", "authentication": "none"}})
		}
		expected = map[string]any{"actions": actions, "scripts": items, "registrations": regs, "runtimes": profiles}
	}
	for kind, api := range catalogs {
		result, status, err := read("/" + api + "/rules/" + url.PathEscape(id) + "/" + kind)
		if err != nil {
			return err
		}
		if entry.Generation == "" {
			obj, _ := result["error"].(map[string]any)
			if status != 404 || obj["code"] != "rule_not_found" {
				return fmt.Errorf("absence not confirmed for %s", kind)
			}
			continue
		}
		raw, err := json.Marshal(expected[kind])
		if err != nil {
			return err
		}
		var normalized any
		if err = json.Unmarshal(raw, &normalized); err != nil {
			return err
		}
		if status != 200 || result["ruleId"] != id || !reflect.DeepEqual(normalized, result[kind]) {
			return fmt.Errorf("live %s catalog does not match the selected Rule", kind)
		}
	}
	return nil
}
