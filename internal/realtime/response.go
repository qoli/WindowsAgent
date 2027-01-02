package realtime

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// Keep literal keyboard input private even if validation fails. A locator's
// nested "text" argument is a screen label, not a keyboard payload.
func redactDecision(text string) bool {
	var fields map[string]json.RawMessage
	b := []byte(text)
	if strictjson.Validate(b) != nil || json.Unmarshal(b, &fields) != nil {
		return literalTextCommand.MatchString(text) || strings.Contains(text, `\u`)
	}
	for key, raw := range fields {
		if strings.EqualFold(key, "text") {
			return true
		}
		if strings.EqualFold(key, "action") {
			var action string
			if json.Unmarshal(raw, &action) == nil && strings.EqualFold(strings.TrimSpace(action), "text") {
				return true
			}
		}
	}
	return false
}

// Record independently of the parsed Turn, including rejected requests.
// Never serialize engine internals or use this event for dispatch.
func (j *Journal) recordResponse(id string, stage Stage, index int, a *qwen4.Answer, ms float64, err error) error {
	data := map[string]any{"id": id, "index": index, "stage": stage, "truncated": errors.Is(err, qwen4.ErrLimit)}
	if ms > 0 {
		data["elapsedMs"] = ms
	}
	if err != nil {
		data["error"] = err.Error()
	}
	if a != nil {
		data["generatedTokens"], data["finish"] = a.Tokens, a.Finish
		text := a.Text
		if a.Finish == "length" || errors.Is(err, qwen4.ErrLimit) {
			data["truncated"] = true
			text = a.Partial
		}
		if stage.isDecision() && redactDecision(text) {
			data["responseRedacted"] = true
			data["redactionReason"] = "possible_literal_text"
		} else if text != "" {
			data["text"] = text
		}
	}
	return j.Record("inference.response", data)
}
