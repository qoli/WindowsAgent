package qwen4

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeSamplingOptions(t *testing.T) {
	parse := func(doc string) (string, error) {
		var opts Sampling
		if err := json.Unmarshal([]byte(doc), &opts); err != nil {
			t.Fatal(err)
		}
		return opts.parameters()
	}
	for _, bad := range []string{
		`{"temperature":-1}`, `{"temperature":1e100}`, `{"topK":0}`, `{"topK":65}`,
		`{"topP":0}`, `{"topP":1.1}`, `{"minP":-0.1}`, `{"minP":2}`,
		`{"topLogprobs":21}`, `{"presencePenalty":0.1}`, `{"frequencyPenalty":0.1}`,
		`{"repetitionPenalty":0,"penaltyLastN":50}`, `{"penaltyLastN":4097}`,
		`{"logitBias":{"-1":1}}`, `{"logitBias":{"248320":1}}`, `{"logitBias":{"10":-101}}`,
	} {
		if _, err := parse(bad); err == nil {
			t.Error(bad)
		}
	}
	wire, err := parse(`{"temperature":0,"minP":0,"seed":0,"topLogprobs":0,"topK":64}`)
	if err != nil || wire != "temperature=0 top_p=0.95 top_k=64 min_p=0 penalty_present=0 penalty_repeat=1 logprobs=0" {
		t.Fatal(wire, err)
	}
	wire, err = parse(`{"seed":18446744073709551615}`)
	if err != nil || !strings.HasSuffix(wire, " seed=18446744073709551615") {
		t.Fatal(wire, err)
	}
}
