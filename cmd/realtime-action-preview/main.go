// realtime-action-preview formats one offline desktop decision or checks its
// raw reply. It cannot attach to a recording or dispatch a proposal.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

func main() {
	debug := flag.Bool("debug-done", false, "require a brief visible reason on the DONE line")
	reply := flag.Bool("reply", false, "parse a raw model reply from stdin instead of rendering a task JSON")
	flag.Parse()
	if err := run(os.Stdin, os.Stdout, *debug, *reply); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(in io.Reader, out io.Writer, debug, reply bool) error {
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	preview := realtime.DecisionPreview{DebugDone: debug}
	if reply {
		d, err := preview.Parse(string(data))
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(d)
	}
	var task realtime.Task
	if err = json.Unmarshal(data, &task); err != nil {
		return err
	}
	prompt, err := preview.Prompt(task)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, prompt)
	return err
}
