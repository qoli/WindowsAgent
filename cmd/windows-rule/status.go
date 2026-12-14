package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/rules"
)

type comparison struct {
	RuleID    string                 `json:"ruleId"`
	State     string                 `json:"state"`
	Local     *report                `json:"local,omitempty"`
	Installed *rules.InstalledStatus `json:"installed,omitempty"`
}

// Status and list are GET-only. In particular, a matching digest requires
// neither Windows Execution nor an SFTP batch to establish a no-op.
func inspect(id string) (map[string]rules.InstalledStatus, error) {
	origin, err := command(nil, "bash", "-c", `set -eu; source .agents/skills/use-windows-pc/scripts/resolve-pc.sh; printf %s "$WINDOWS_AGENT_HTTP_ORIGIN"`)
	if err != nil {
		return nil, err
	}
	return inspectAt(string(origin), id)
}

func inspectAt(origin, id string) (map[string]rules.InstalledStatus, error) {
	path := "/v1/rules"
	if id != "" {
		if !rules.ValidID(id) {
			return nil, errors.New("invalid status Rule ID")
		}
		path += "/" + url.PathEscape(id) + "/status"
	}
	client := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(origin + path)
	if err != nil {
		return nil, fmt.Errorf("read Rule status: %w", err)
	}
	defer res.Body.Close()
	const limit = 16 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, errors.New("Rule status exceeds size limit")
	}
	remote := map[string]rules.InstalledStatus{}
	if res.StatusCode == http.StatusNotFound && id != "" {
		var failure struct {
			Error struct {
				Code      string `json:"code"`
				Message   string `json:"message"`
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		if rulefs.DecodeJSON(raw, &failure) == nil && failure.Error.Code == "rule_not_found" {
			return remote, nil
		}
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Rule status unavailable (HTTP %d), check the installed host version", res.StatusCode)
	}
	var list rules.InstallationList
	if id != "" {
		var item rules.InstalledStatus
		if err = rulefs.DecodeJSON(raw, &item); err != nil {
			return nil, err
		}
		list.Rules = []rules.InstalledStatus{item}
	} else if err = rulefs.DecodeJSON(raw, &list); err != nil {
		return nil, err
	}
	if list.Rules == nil {
		return nil, errors.New("missing installed Rule list")
	}
	idx := rules.EmptyIndex()
	for _, item := range list.Rules {
		if (id != "" && item.RuleID != id) || item.SchemaVersion != rules.SchemaVersion || item.PublicActionCount < 0 ||
			item.PublicActionCount > item.ActionCount || item.ActiveInvocations == nil || remote[item.RuleID].RuleID != "" {
			return nil, errors.New("invalid installed Rule status")
		}
		for _, ref := range item.ActiveInvocations {
			if ref.InvocationID == "" || (rules.Identity{ID: item.RuleID, Generation: ref.Generation}).Validate() != nil {
				return nil, errors.New("invalid invocation reference")
			}
		}
		remote[item.RuleID] = item
		idx.Rules[item.RuleID] = item.Activation
	}
	return remote, idx.Validate()
}

func compareWorkspaces(o options, remote map[string]rules.InstalledStatus) (any, error) {
	entries, err := os.ReadDir(o.root)
	if err != nil {
		return nil, err
	}
	local := map[string]bool{}
	names := map[string]bool{}
	if o.id != "" {
		names[o.id] = true
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if o.id != "" && entry.Name() != o.id {
			if strings.EqualFold(o.id, entry.Name()) {
				return nil, fmt.Errorf("use canonical workspace name %q", entry.Name())
			}
			continue
		}
		local[entry.Name()] = true
		names[entry.Name()] = true
	}
	for id := range remote {
		names[id] = true
	}
	ids := make([]string, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rows := make([]comparison, 0, len(ids))
	for _, id := range ids {
		row := comparison{RuleID: id, State: "absent"}
		if local[id] {
			selected := o
			selected.id = id
			_, r, err := build(selected)
			if err != nil {
				return nil, fmt.Errorf("workspace %q: %w", id, err)
			}
			row.Local = &r
			row.State = "local_only"
		}
		if installed, ok := remote[id]; ok {
			row.Installed = &installed
			switch {
			case row.Local == nil:
				row.State = "remote_only"
			case row.Local.Generation == installed.Generation:
				row.State = "matched"
			default:
				row.State = "different"
			}
		}
		if o.id != "" {
			return row, nil
		}
		rows = append(rows, row)
	}
	return rows, nil
}
