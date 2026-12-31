// realtime-action runs one bounded, locally supervised Qwen4 episode.
// It attaches to a recording. It has no recorder credentials or start API.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"syscall"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/episodelive"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "realtime-action:", err)
		os.Exit(1)
	}
}

// The fixed document must round-trip with exactly the supplied fields.
// This rejects case aliases, nulls and missing rectangle edges.
func exactDocument(data []byte, c realtime.Config) bool {
	normalized, err := json.Marshal(c)
	if err != nil {
		return false
	}
	var supplied, want map[string]any
	if json.Unmarshal(data, &supplied) != nil || json.Unmarshal(normalized, &want) != nil {
		return false
	}
	// An explicitly empty operation list grants the same rights as omission.
	if scope, ok := supplied["scope"].(map[string]any); ok {
		if ops, ok := scope["operations"].([]any); ok && len(ops) == 0 {
			delete(scope, "operations")
		}
	}
	if _, present := supplied["scope"]; !present {
		supplied["scope"] = map[string]any{}
	}
	if _, present := supplied["limits"]; !present {
		supplied["limits"] = map[string]any{}
	}
	if limits, ok := supplied["limits"].(map[string]any); ok {
		for _, key := range []string{"actions", "seconds", "decisions", "maxAgeMs"} {
			if _, ok := limits[key]; !ok {
				limits[key] = float64(0)
			}
		}
	}
	return reflect.DeepEqual(supplied, want)
}

func load(path string, input bool) (realtime.Config, error) {
	var c realtime.Config
	if !filepath.IsAbs(path) {
		return c, realtime.ErrTask
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return c, realtime.ErrTask
	}
	f, err := os.Open(path)
	if err != nil {
		return c, realtime.ErrTask
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(data) > 64<<10 || !utf8.Valid(data) || strictjson.Validate(data) != nil {
		return c, realtime.ErrTask
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || !exactDocument(data, c) {
		return c, realtime.ErrTask
	}
	var fields struct {
		Scope  *realtime.Scope `json:"scope"`
		Limits struct {
			Actions *int `json:"actions"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return c, err
	}
	if input && fields.Scope == nil {
		c.Scope = realtime.DesktopScope()
	}
	if input && fields.Limits.Actions == nil {
		c.Limits.Actions = math.MaxInt
	}
	if (c.Limits.Actions > 0) != input {
		return c, errors.New("input settings conflict with --enable-input")
	}
	return c, c.Validate()
}

func run() (retErr error) {
	var cfg qwen4.Config
	flag.StringVar(&cfg.ModelDir, "model", "", "absolute Qwen4 checkpoint directory")
	flag.StringVar(&cfg.VisionExecutable, "vision", "", "absolute qwen4-vision executable")
	flag.StringVar(&cfg.StrataProfile, "strata-profile", "", "absolute private Strata Metal profile")
	flag.IntVar(&cfg.Width, "width", 960, "vision width in pixels, multiple of 32")
	flag.IntVar(&cfg.Height, "height", 544, "vision height in pixels, multiple of 32")
	file := flag.String("episode", "", "absolute path to the immutable episode JSON")
	input := flag.Bool("enable-input", false, "enable desktop input (an explicit scope narrows permitted operations)")
	dir := flag.String("out", "", "new private evidence directory outside the checkout")
	origin := flag.String("origin", "", "trusted WindowsAgent origin without trailing slash")
	profile := flag.String("pull-config", "", "absolute Evidence reader TLS profile")
	runID := flag.String("run-id", "", "existing Evidence run identifier")
	detail := flag.Bool("pointer-detail", false, "refine pointer targets and inspect receipt effects on magnified native regions")
	reuse := flag.Bool("reuse-identical", false, "reuse the last image prefix only for an identical verified observation in the same epoch")
	fps := flag.Int("fps", 15, "requested Evidence rate, 1 to 30")
	check := flag.Bool("check", false, "validate the task and local model metadata without connecting or starting workers")
	flag.Parse()
	if flag.NArg() != 0 {
		return realtime.ErrTask
	}
	c, err := load(*file, *input)
	if err != nil {
		return err
	}
	p, err := qwen4.Inspect(cfg)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	if *check {
		return out.Encode(map[string]any{"event": "checked", "protocol": realtime.Protocol, "runtime": p.Identity(), "input": *input, "pointerDetail": *detail, "reuseIdentical": *reuse})
	}
	if *runID == "" || (*input && *origin == "") || *fps < 1 || *fps > 30 {
		return realtime.ErrTask
	}
	peer, err := evidencereader.LoadProfile(*profile)
	if err != nil {
		return err
	}
	journal, err := realtime.NewJournal(*dir)
	if err != nil {
		return err
	}
	defer func() {
		if err := journal.Close(); err != nil {
			retErr = errors.Join(retErr, err)
		}
	}()
	if withdraw, discoveryErr := episodelive.Announce(*dir); discoveryErr != nil {
		fmt.Fprintln(os.Stderr, "Inspector discovery unavailable:", discoveryErr)
	} else {
		defer withdraw()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rt := realtime.Runtime{EpisodePath: *file, Plan: p, PointerDetail: *detail, ReuseIdentical: *reuse, Peer: peer, RunID: *runID, FPS: *fps, Origin: *origin, Stderr: os.Stderr, Listening: func() {
		if err := out.Encode(map[string]any{"event": "listening", "protocol": realtime.Protocol}); err != nil {
			cancel()
		}
	}}
	a, err := realtime.Run(ctx, c, rt, journal)
	if outputErr := out.Encode(map[string]any{"event": "result", "end": a.End, "accepted": a.Accepted, "decisions": a.Decisions, "inputs": a.Inputs, "receipts": a.Receipts, "elapsedMs": a.ElapsedMS, "tokenBudget": a.TokenBudget, "tokenBudgetByStage": a.ByStage}); outputErr != nil {
		return errors.Join(err, outputErr)
	}
	if err != nil {
		return err
	}
	if !a.Accepted {
		return errors.New("episode ended without an independently verified goal")
	}
	return nil
}
