package realtime

import (
	"testing"

	"github.com/qoli/WindowsAgent/internal/locator"
)

func TestExtractDecisionObject(t *testing.T) {
	const target = `{"tool":"locate-object","object":"red card back","container":"bottom right","relation":"BOTTOM@1"}`
	const reply = `{"action":"click","target":` + target + `,"reason":"escaped \"}\" and { braces"}`
	for _, text := range []string{reply, "起點如下：\n```json\r\n" + reply + "\r\n```\n以上。", "選擇 " + reply + "。"} {
		for _, parse := range []func(string) (Decision, error){(DecisionPreview{}).Parse, func(s string) (Decision, error) { return parseJSONDecision(s, false, nil) }} {
			d, err := parse(text)
			if err != nil || d.Op != Click || d.Target != target || d.TargetTool != locator.Object || d.Reason != `escaped "}" and { braces` {
				t.Fatal(d, err)
			}
		}
	}
}

func TestRejectAmbiguousOrInvalidWrappedDecision(t *testing.T) {
	for _, s := range []string{
		`{"action":"wait"} or {"action":"done"}`,
		`[{"action":"wait"}]`,
		`{"action":"wait","action":"done"}`,
		`{"action":"click","target":{"tool":"locate-object","object":"card"}}`,
		`{"action":"click","target":{"tool":"locate-text","text":"OK"}}`,
		`{"action":"drag","target":{"action":"wait"}`,
		`{"action":"text","text":"\ud800"}`,
	} {
		if _, err := (DecisionPreview{}).Parse("```json\n" + s + "\n```"); err == nil {
			t.Fatal(s)
		}
	}
}
