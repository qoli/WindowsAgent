package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/qoli/WindowsAgent/internal/rules"
)

type activeScript struct {
	ruleID string
	ref    rules.InvocationRef
}

func (s *Server) installed(ctx context.Context, view *rules.Store, id string) (rules.InstalledStatus, error) {
	record, err := view.Status(ctx, id)
	if err != nil {
		return record, err
	}
	record.ActiveInvocations = append(record.ActiveInvocations, s.actions.Active(id)...)
	if active := s.currentScript.Load(); active != nil && active.ruleID == id {
		record.ActiveInvocations = append(record.ActiveInvocations, active.ref)
	}
	return record, nil
}

func (s *Server) handleRuleList(w http.ResponseWriter, r *http.Request, requestID string) {
	view, err := s.rules.View()
	if err != nil {
		writeInvalidSelection(w, requestID)
		return
	}
	ids, err := view.RuleIDs()
	if err != nil {
		writeInvalidSelection(w, requestID)
		return
	}
	list := rules.InstallationList{Rules: make([]rules.InstalledStatus, 0, len(ids))}
	for _, id := range ids {
		item, err := s.installed(r.Context(), view, id)
		if err != nil {
			writeInvalidSelection(w, requestID)
			return
		}
		list.Rules = append(list.Rules, item)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleRuleStatus(w http.ResponseWriter, r *http.Request, requestID, id string) {
	item, err := s.installed(r.Context(), s.rules, id)
	if err != nil {
		writeCatalogError(w, requestID, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func writeInvalidSelection(w http.ResponseWriter, requestID string) {
	writeError(w, requestID, http.StatusInternalServerError, "rule_resolution_failed", "could not verify the selected Rule installation")
}

func writeCatalogError(w http.ResponseWriter, requestID string, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, requestID, http.StatusNotFound, "rule_not_found", "rule not found")
		return
	}
	writeInvalidSelection(w, requestID)
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request, requestID, id string) *rules.Store {
	view, err := s.rules.CatalogView(r.Context(), id)
	if err != nil {
		writeCatalogError(w, requestID, err)
		return nil
	}
	return view
}

// encoding/json accepts null pointers and case-insensitive field aliases.
// Neither may silently drop or replace a caller's precondition.
func validateExpectation(data []byte, expected *rules.Identity) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for k := range fields {
		if strings.EqualFold(k, "expectedRule") && k != "expectedRule" {
			return errors.New("expectedRule must use canonical spelling")
		}
	}
	raw, present := fields["expectedRule"]
	if !present {
		return nil
	}
	var keys map[string]json.RawMessage
	if expected == nil || json.Unmarshal(raw, &keys) != nil || len(keys) != 2 || keys["id"] == nil || keys["generation"] == nil {
		return errors.New("expectedRule must contain exactly id and generation")
	}
	return expected.Validate()
}

func writeGenerationConflict(w http.ResponseWriter, requestID string, err error) bool {
	var conflict *rules.GenerationConflict
	if !errors.As(err, &conflict) {
		return false
	}
	writeJSON(w, http.StatusConflict, ErrorEnvelope{Error: ErrorBody{
		Code: "rule_generation_conflict", Message: conflict.Error(), RequestID: requestID,
		Expected: &conflict.Expected, Actual: &conflict.Actual,
	}})
	return true
}
