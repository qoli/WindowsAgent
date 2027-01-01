// realtime-action-preview formats an offline stage prompt or checks a decision’s
// raw reply. It cannot attach to a recording or dispatch a proposal.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

func main() {
	stage := flag.String("stage", "decide", "render stability, observe, decide or locate")
	debug := flag.Bool("debug-done", false, "require a brief visible reason on the DONE line")
	reply := flag.Bool("reply", false, "parse a raw model reply from stdin instead of rendering a task JSON")
	locators := flag.String("locators", "", "comma-separated enabled locator names")
	flag.Parse()
	if err := previewWithTools(os.Stdin, os.Stdout, realtime.Stage(*stage), *debug, *reply, *locators); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(in io.Reader, out io.Writer, stage realtime.Stage, debug, reply bool) error {
	return previewWithTools(in, out, stage, debug, reply, "")
}
func previewWithTools(in io.Reader, out io.Writer, stage realtime.Stage, debug, reply bool, tools string) error {
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	if stage != realtime.Decide && (reply || debug) {
		return fmt.Errorf("--reply and --debug-done require --stage decide")
	}
	preview := realtime.DecisionPreview{Stage: stage, DebugDone: debug}
	if tools != "" {
		preview.Locators = strings.Split(tools, ",")
	}
	if reply {
		d, err := preview.Parse(string(data))
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(d)
	}
	var input struct {
		realtime.Task
		Reading string          `json:"reading"`
		Target  json.RawMessage `json:"target"`
	}
	if err = json.Unmarshal(data, &input); err != nil {
		return err
	}
	// As in the episode loader, explicit null and empty prompts are invalid.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for key, value := range map[string]string{
		"stabilityPrompt": input.StabilityPrompt, "observePrompt": input.ObservePrompt,
		"decidePrompt": input.DecidePrompt, "locatePrompt": input.LocatePrompt,
	} {
		if _, supplied := fields[key]; supplied && value == "" {
			return realtime.ErrTask
		}
	}
	preview.Reading = input.Reading
	if stage == realtime.Locate && len(input.Target) > 0 {
		if err = json.Unmarshal(input.Target, &preview.Target); err != nil {
			var endpoint realtime.Endpoint
			if err = json.Unmarshal(input.Target, &endpoint); err != nil {
				return err
			}
			preview.Target, preview.TargetTool = endpoint.Description, endpoint.Tool
		}
	}
	prompt, err := preview.Prompt(input.Task)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, prompt)
	return err
}
