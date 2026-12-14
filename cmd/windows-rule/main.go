// Command windows-rule operates on the selected local Rule workspace.
package main

import (
	"encoding/json"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/ruleworkspace"
	"os"
)

func main() {
	args := os.Args[1:]
	if len(args) == 3 && args[2] == "--json" {
		args = args[:2]
	}
	if len(args) != 2 || args[0] != "skills" {
		fmt.Fprintln(os.Stderr, "usage: windows-rule skills <exe> [--json]")
		os.Exit(2)
	}
	w, err := ruleworkspace.Open("Rules", args[1])
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(w)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
