//go:build windows && amd64

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencehttp"
	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/mfvideo"
	"github.com/qoli/WindowsAgent/internal/recordingindicator"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/wgc"
)

type options struct{ RuleID, config, dataDir, listen, tokenFile, startupReport, pullConfig string }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "[FATAL]", err)
		os.Exit(1)
	}
}
func run() (runErr error) {
	if len(os.Args) == 3 && os.Args[1] == "--check-pull-config" {
		_, err := evidencepull.LoadRemote(os.Args[2])
		return err
	}
	started := time.Now()
	opts, err := parseFlags(os.Args[1:])
	if err != nil {
		return err
	}
	report := newStartup(opts.startupReport, started)
	defer func() {
		if report.State == "starting" {
			report.advance("failed")
		}
	}()
	var pull *evidencepull.Remote
	if opts.pullConfig != "" {
		pull, err = evidencepull.LoadRemote(opts.pullConfig)
		if err != nil {
			return err
		}
	}
	installed, dir, owner, err := rules.OpenObservation(opts.config, opts.RuleID, "Evidence")
	if err != nil {
		return err
	}
	configName := filepath.Join(dir, "Evidence", "config.json")
	config, err := evidence.LoadConfig(configName)
	if err != nil {
		return err
	}
	if strings.ToLower(config.TargetExecutable) != strings.ToLower(owner) {
		return fmt.Errorf("Evidence configuration does not belong to Rule %q", owner)
	}
	token, err := readToken(opts.tokenFile)
	if err != nil {
		return err
	}
	encoderFactory := evidence.EncoderFactoryFunc(func(path string, format evidence.VideoFormat) (evidence.SegmentEncoder, error) {
		return mfvideo.NewEncoder(path, mfvideo.Format{Width: format.Width, Height: format.Height, FramesPerSecond: format.FramesPerSecond, Bitrate: format.Bitrate})
	})
	report.advance("openStore")
	store, err := evidence.OpenStoreWithStats(opts.dataDir, config, encoderFactory, &report.Store)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	report.advance("frameTap")
	tap, err := frametap.CreatePublisher(config.FrameTap.Name)
	if err != nil {
		return err
	}
	defer tap.Close()
	report.advance("wgc")
	capturer, err := wgc.New(logger)
	if err != nil {
		return err
	}
	// Registered before controller.Close so active recordings finish first.
	defer func() {
		if err := capturer.CloseVideo(); err != nil {
			runErr = errors.Join(runErr, err)
		}
	}()
	report.advance("controller")
	recordingIndicator := recordingindicator.NewPublisher()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	recorder := evidence.Recorder{Config: config, Stream: capturer, Lifecycle: recordingIndicator, Sink: store, FrameTap: tap}
	recorder.ResolveRule = func(exe string) (evidence.RuleBinding, error) {
		resolution, err := installed.Resolve(exe)
		if err != nil {
			return evidence.RuleBinding{}, err
		}
		return evidence.RuleBinding{Status: resolution.Status, ID: resolution.ID, Generation: resolution.Generation}, nil
	}
	controller, err := evidence.NewRunController(ctx, recorder)
	if err != nil {
		return err
	}
	defer controller.Close()
	api, err := evidencehttp.New(store, mfvideo.NewDecoder(), token, time.Duration(config.MaxRangeSeconds)*time.Second, controller)
	if err != nil {
		return err
	}
	report.advance("streamDiagnostics")
	streamLog, err := api.OpenStreamLog(opts.dataDir)
	if err != nil {
		return fmt.Errorf("open Evidence stream diagnostics: %w", err)
	}
	defer streamLog.Close()
	report.advance("listen")
	listener, err := net.Listen("tcp", opts.listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	server := &http.Server{Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 10 * time.Minute, IdleTimeout: 60 * time.Second}
	endpoints := []endpoint{{server: server, listener: listener}}
	if pull != nil && pull.Outbound() {
		api.EnablePullConnect(pull)
	} else if pull != nil {
		report.advance("pullListen")
		socket, err := pull.Listen()
		if err != nil {
			return err
		}
		defer socket.Close()
		remote := &http.Server{Handler: api.PullHandler(), MaxHeaderBytes: 16 << 10,
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
			WriteTimeout: 12 * time.Second, IdleTimeout: 30 * time.Second}
		endpoints = append(endpoints, endpoint{server: remote, listener: socket})
	}
	report.advance("listening")
	return serve(ctx, endpoints)
}
func parseFlags(args []string) (options, error) {
	flags := flag.NewFlagSet("windows-evidence-recorder", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var o options
	flags.StringVar(&o.RuleID, "rule-id", "", "Rule ID for an active index")
	flags.StringVar(&o.config, "config", "", "absolute evidence config")
	flags.StringVar(&o.dataDir, "data-dir", "", "absolute evidence data directory")
	flags.StringVar(&o.listen, "listen", "127.0.0.1:8792", "loopback evidence API listen address")
	flags.Func("pull-config", "absolute operator configuration for the optional mTLS pull transport", func(value string) error {
		if o.pullConfig != "" || !filepath.IsAbs(value) {
			return errors.New("expected one absolute configuration path")
		}
		o.pullConfig = value
		return nil
	})
	flags.StringVar(&o.tokenFile, "token-file", "", "absolute bearer token file")
	flags.StringVar(&o.startupReport, "startup-report", "", "absolute local startup timing report (default data directory)")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 0 {
		return options{}, errors.New("positional arguments are not accepted")
	}
	if o.startupReport == "" {
		o.startupReport = filepath.Join(o.dataDir, "startup.json")
	}
	for name, value := range map[string]string{"--startup-report": o.startupReport, "--config": o.config, "--data-dir": o.dataDir, "--token-file": o.tokenFile} {
		if !filepath.IsAbs(value) {
			return options{}, fmt.Errorf("%s must be an absolute path", name)
		}
	}
	if filepath.Base(o.startupReport) != "startup.json" {
		return options{}, errors.New("--startup-report requires a dedicated startup.json")
	}
	for _, input := range []string{o.config, o.tokenFile, o.pullConfig} {
		if strings.EqualFold(filepath.Clean(o.startupReport), filepath.Clean(input)) {
			return options{}, errors.New("--startup-report requires a dedicated startup.json")
		}
	}
	host, port, err := net.SplitHostPort(o.listen)
	if err != nil || port == "" || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return options{}, errors.New("--listen must use an explicit loopback IP and port")
	}
	return o, nil
}
func readToken(name string) (string, error) {
	info, err := os.Stat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() < 32 || info.Size() > 4096 {
		return "", errors.New("token file must be regular and between 32 and 4096 bytes")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if len(token) < 32 || strings.ContainsAny(token, "\r\n\t ") {
		return "", errors.New("token must contain at least 32 non-whitespace characters")
	}
	return token, nil
}
