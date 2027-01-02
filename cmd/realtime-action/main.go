// realtime-action runs one bounded, locally supervised model episode.
// It attaches to an existing recording or an explicit local device.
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
	"slices"
	"syscall"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/devicesocket"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/journalstore"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/videocapture"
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
	if err != nil || !st.Mode().IsRegular() {
		return c, realtime.ErrTask
	}
	f, err := os.Open(path)
	if err != nil {
		return c, realtime.ErrTask
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil || !utf8.Valid(data) || strictjson.Validate(data) != nil {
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
	var cfg inferenceConfig
	ocrPython := flag.String("ocr-python", "", "override managed PP-OCR Python executable")
	dinoPython := flag.String("dino-python", "", "override managed PyTorch MPS Grounding DINO Tiny Python executable")
	dinoModel := flag.String("dino-model", "", "local Grounding DINO Tiny snapshot directory")
	samPython := flag.String("sam-python", "", "override managed MLX SAM 3 Python executable")
	bundle := flag.String("ppocr-bundle", "", "local PP-OCRv6 small directory")
	samModel := flag.String("sam-model", "", "local SAM 3 BF16 snapshot directory")
	root := flag.String("locator-root", "", "checkout root for Python modules (default current directory)")
	params := cfg.flags(flag.CommandLine)
	list := flag.Bool("list-config", false, "list all profile fields as JSON, filter with --api (no episode or credentials needed)")
	config := flag.String("config", "", "local inference JSON file (explicit flags override its fields)")
	file := flag.String("episode", "", "absolute path to the immutable episode JSON")
	input := flag.Bool("enable-input", false, "enable desktop input (an explicit scope narrows permitted operations)")
	var options journalstore.Options
	flag.Func("task-name", "short display name for a new task", func(value string) error {
		if value == "" {
			return journalstore.ErrTaskLink
		}
		options.Name = value
		return nil
	})
	flag.Func("parent-journal", "previous closed journal ID for a continuation", func(value string) error {
		if value == "" {
			return journalstore.ErrTaskLink
		}
		options.ParentJournalID = value
		return nil
	})
	dir := flag.String("out", "", "new link to the permanent private journal outside the checkout")
	socket := flag.String("device-socket", "", "absolute Unix socket of an independent local device (instead of Windows Evidence and input)")
	origin := flag.String("origin", "", "trusted WindowsAgent origin without trailing slash")
	profile := flag.String("pull-config", "", "absolute Evidence reader TLS profile")
	runID := flag.String("run-id", "", "existing Evidence run identifier")
	reuse := flag.Bool("reuse-identical", true, "share identical Stability encodes and reuse the last verified image in the same epoch (local Qwen4 only)")
	fps := flag.Int("fps", 15, "requested frame rate, 1 to 30")
	check := flag.Bool("check", false, "validate live inference profiles and optional episode offline")
	full := flag.Bool("check-all", false, "offline check including declared base, referenced profiles and file settings superseded by flags")
	flag.Parse()
	if flag.NArg() != 0 {
		return realtime.ErrTask
	}
	if *list {
		var api string
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "api" {
				api = cfg.API
			}
		})
		return listConfig(os.Stdout, params, api)
	}
	offline := *check || *full
	out := json.NewEncoder(os.Stdout)
	var resolved *resolution
	reject := func(err error) error {
		if offline {
			if e := out.Encode(map[string]any{"event": "rejected", "error": err.Error(), "configuration": resolved}); e != nil {
				return errors.Join(err, e)
			}
		}
		return err
	}
	if !videocapture.ValidFPS(*fps) {
		return reject(fmt.Errorf("fps must be between 1 and %d", videocapture.MaxFPS))
	}
	if *socket != "" && (!filepath.IsAbs(*socket) || *origin != "" || *profile != "" || *runID != "") {
		return reject(errors.New("--device-socket requires an absolute path and excludes --origin, --pull-config and --run-id"))
	}
	var c realtime.Config
	var err error
	if !offline || *file != "" {
		c, err = load(*file, *input)
		if err != nil {
			return reject(err)
		}
	}
	explicitReuse := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "reuse-identical" {
			explicitReuse = true
		}
	})
	resolved, err = resolveActive(flag.CommandLine, *config, params, explicitReuse && *reuse, *full, slices.Contains(c.Locators.Effective(), "locate-vlm"))
	if err != nil {
		return reject(err)
	}
	c.Locators, err = resolved.Mode.Locators(c.Locators)
	if err != nil {
		return reject(err)
	}
	p := resolved.plan
	if !explicitReuse {
		*reuse = resolved.localOnly()
	}
	if offline {
		checked := map[string]any{"event": "checked", "protocol": realtime.Protocol, "runtime": p.Identity(), "runtimeSource": resolved.Mode.DecisionStage(), "mode": resolved.Mode, "maxTokens": realtime.OutputLimit(p), "input": *input, "reuseIdentical": *reuse, "fps": *fps, "configuration": resolved, "episodeChecked": *file != ""}
		checked["locators"] = c.Locators
		if *socket != "" {
			checked["frameProtocol"] = devicesocket.FrameProtocol
			if *input {
				checked["inputProtocol"] = devicesocket.InputProtocol
			}
		}
		name, task, err := options.Resolve()
		if err != nil {
			return reject(err)
		}
		checked["taskName"], checked["journalTask"] = name, task
		if slices.Contains(c.Scope.Operations, realtime.Drag) {
			if c.DragDurationMS == 0 {
				checked["springDrag"] = true
			} else {
				checked["dragDurationMs"] = c.DragDurationMS
			}
		}
		if tools := realtime.ToolIdentities(p); tools != nil {
			checked["tools"] = tools
		}
		return out.Encode(checked)
	}
	for _, warning := range resolved.Warnings {
		fmt.Fprintln(os.Stderr, "realtime-action:", warning)
	}
	var device realtime.Device
	if *socket != "" {
		device = devicesocket.Device{Path: *socket}
	} else {
		if *runID == "" || (*input && *origin == "") {
			return realtime.ErrTask
		}
		peer, err := evidencereader.LoadProfile(*profile)
		if err != nil {
			return err
		}
		device = realtime.WindowsDevice{Peer: peer, Origin: *origin}
	}
	journal, err := realtime.NewTaskJournal(*dir, options)
	if err != nil {
		return err
	}
	defer func() {
		if err := journal.Close(); err != nil {
			retErr = errors.Join(retErr, err)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sessionID := *runID
	if *socket != "" {
		sessionID = journal.ID()
	}
	rt := realtime.Runtime{
		EpisodePath: *file, Plan: p, ReuseIdentical: *reuse, Device: device,
		RunID: sessionID, FPS: *fps, Stderr: os.Stderr,
		Listening: func() {
			if err := out.Encode(map[string]any{"event": "listening", "journalId": journal.ID(), "journalTask": journal.Task(), "protocol": realtime.Protocol}); err != nil {
				cancel()
			}
		},
	}
	rt.Locators.OCRPython, rt.Locators.SAMPython = *ocrPython, *samPython
	rt.Locators.Bundle, rt.Locators.Model, rt.Locators.Root = *bundle, *samModel, *root
	rt.Locators.DINOPython, rt.Locators.DINOModel = *dinoPython, *dinoModel
	rt.Locators.Stderr = os.Stderr
	a, err := realtime.Run(ctx, c, rt, journal)
	if outputErr := out.Encode(map[string]any{"event": "result", "journalId": journal.ID(), "journalTask": journal.Task(), "end": a.End, "accepted": a.Accepted, "decisions": a.Decisions, "inputs": a.Inputs, "receipts": a.Receipts, "elapsedMs": a.ElapsedMS, "tokenBudget": a.TokenBudget, "tokenBudgetByStage": a.ByStage}); outputErr != nil {
		return errors.Join(err, outputErr)
	}
	if err != nil {
		return err
	}
	if a.End != "model_done" && a.End != "handoff" {
		return errors.New("episode ended without DONE or HANDOFF")
	}
	return nil
}
