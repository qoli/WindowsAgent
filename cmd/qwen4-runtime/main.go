// qwen4-runtime is a trusted local child of the Harness. Stdin/stdout are
// JSON lines. No network inference endpoint or input dispatcher is exposed.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "qwen4-runtime:", err)
		os.Exit(1)
	}
}

func run() error {
	c := qwen4.Config{ImageOnly: true}
	flag.StringVar(&c.ModelDir, "model", "", "absolute Qwen4 checkpoint directory")
	flag.StringVar(&c.VisionExecutable, "vision", "", "absolute qwen4-vision executable")
	flag.StringVar(&c.StrataProfile, "strata-profile", "", "absolute private Strata Metal profile")
	flag.IntVar(&c.Width, "width", 960, "vision width, multiple of 32")
	flag.IntVar(&c.Height, "height", 544, "vision height, multiple of 32")
	replay := flag.String("replay-root", "", "absolute offline image directory")
	pull := flag.String("pull-config", "", "absolute private Evidence reader profile")
	check := flag.Bool("check", false, "validate local metadata only, do not start workers")
	startup := flag.Duration("startup-timeout", 2*time.Minute, "worker startup deadline")
	flag.Parse()
	if flag.NArg() != 0 || *startup <= 0 || *startup > 10*time.Minute || (*replay == "") == (*pull == "") {
		return errors.New("select exactly one of --replay-root or --pull-config, no positional arguments, and a positive startup timeout up to 10m")
	}
	var src *qwen4.Source
	if *replay != "" {
		var err error
		src, err = qwen4.Replay(*replay)
		if err != nil {
			return err
		}
	} else {
		peer, err := evidencereader.LoadProfile(*pull)
		if err != nil {
			return err
		}
		src = qwen4.Live(peer)
	}
	p, err := qwen4.Inspect(c)
	if err != nil {
		return err
	}
	if *check {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"event": "checked", "protocol": qwen4.Protocol, "configuration": p.Identity()})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	loading, cancel := context.WithTimeout(ctx, *startup)
	n, err := p.Start(loading, os.Stderr)
	cancel()
	if err != nil {
		return err
	}
	return n.Serve(ctx, src, os.Stdin, os.Stdout)
}
