//go:build windows && amd64

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionprojection"
	"github.com/qoli/WindowsAgent/internal/captureindicator"
	"github.com/qoli/WindowsAgent/internal/eventclient"
	"github.com/qoli/WindowsAgent/internal/eventweb"
	"github.com/qoli/WindowsAgent/internal/recordingindicator"
)

const streamRetryDelay = time.Second

type config struct {
	HealthListen       string
	Listen             string
	EventAPIURL        string
	EventTokenFile     string
	LogFile            string
	MinimumEventCursor uint64
}

type localIndicators struct{}

func (localIndicators) CaptureActive() (bool, error)   { return captureindicator.Active() }
func (localIndicators) RecordingActive() (bool, error) { return recordingindicator.Active() }

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "windows-event-web:", err)
		os.Exit(1)
	}
	logger, closeLog, err := newLogger(cfg.LogFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "windows-event-web:", err)
		os.Exit(1)
	}
	defer closeLog()
	if err := run(cfg, logger); err != nil {
		logger.Error("event_web_failed", "error", err)
		os.Exit(1)
	}
}

func run(cfg config, logger *slog.Logger) error {
	httpClient := &http.Client{Transport: &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}}
	source, err := eventclient.New(cfg.EventAPIURL, cfg.EventTokenFile, httpClient)
	if err != nil {
		return fmt.Errorf("initialize event client: %w", err)
	}
	projection := &eventweb.Projection{}
	startupContext, startupCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer startupCancel()
	consumer := actionprojection.New(source, projection.Apply, projection.SetConnection, logger, "event_web")
	if err := consumer.Reconstruct(startupContext, cfg.MinimumEventCursor); err != nil {
		return err
	}
	startupCancel()
	closeHealth, err := consumer.Listen(cfg.HealthListen)
	if err != nil {
		return fmt.Errorf("serve Web health: %w", err)
	}
	defer closeHealth()
	web, err := eventweb.New(source, projection, localIndicators{})
	if err != nil {
		return fmt.Errorf("initialize event Web interface: %w", err)
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Listen, err)
	}
	defer listener.Close()
	server := &http.Server{
		Handler:           web.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          log.New(&slogWriter{logger: logger}, "", 0),
	}

	runContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go consumer.Follow(runContext, streamRetryDelay, nil)
	serveError := make(chan error, 1)
	go func() { serveError <- server.Serve(listener) }()
	logger.Info("event_web_started", "listen", listener.Addr().String(), "event_api_url", cfg.EventAPIURL,
		"after_cursor", consumer.State().Cursor, "minimum_event_cursor", cfg.MinimumEventCursor)

	var terminal error
	serveCompleted := false
	select {
	case err := <-serveError:
		serveCompleted = true
		if !errors.Is(err, http.ErrServerClosed) {
			terminal = fmt.Errorf("serve event Web interface: %w", err)
		}
	case <-runContext.Done():
	}
	stop()
	shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownContext); err != nil && terminal == nil {
		terminal = fmt.Errorf("shutdown event Web interface: %w", err)
	}
	if !serveCompleted {
		select {
		case err := <-serveError:
			if err != nil && !errors.Is(err, http.ErrServerClosed) && terminal == nil {
				terminal = fmt.Errorf("serve event Web interface during shutdown: %w", err)
			}
		case <-time.After(10 * time.Second):
			if terminal == nil {
				terminal = errors.New("event Web interface did not stop before deadline")
			}
		}
	}
	if terminal != nil {
		return terminal
	}
	logger.Info("event_web_stopped")
	return nil
}

func parseConfig(arguments []string) (config, error) {
	flags := flag.NewFlagSet("windows-event-web", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var cfg config
	flags.StringVar(&cfg.HealthListen, "health-listen", "127.0.0.1:8795", "loopback projection health address")
	flags.StringVar(&cfg.Listen, "listen", "127.0.0.1:8790", "loopback Web HTTP listen address")
	flags.StringVar(&cfg.EventAPIURL, "event-api-url", "http://127.0.0.1:8788", "loopback windows-event-stream origin")
	flags.StringVar(&cfg.EventTokenFile, "event-token-file", "", "absolute event-stream bearer token file")
	flags.StringVar(&cfg.LogFile, "log-file", "", "absolute JSON log file")
	flags.Uint64Var(&cfg.MinimumEventCursor, "minimum-event-cursor", 0, "explicit lower bound for OSD reconstruction")
	if err := flags.Parse(arguments); err != nil {
		return config{}, fmt.Errorf("parse flags: %w", err)
	}
	if flags.NArg() != 0 {
		return config{}, fmt.Errorf("unexpected positional arguments: %s", strings.Join(flags.Args(), " "))
	}
	if err := eventweb.ValidateListenAddress(cfg.Listen); err != nil {
		return config{}, err
	}
	for label, name := range map[string]string{
		"--event-token-file": cfg.EventTokenFile, "--log-file": cfg.LogFile,
	} {
		if name == "" || !filepath.IsAbs(name) {
			return config{}, fmt.Errorf("%s must be an absolute path", label)
		}
	}
	return cfg, nil
}

func newLogger(name string) (*slog.Logger, func(), error) {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, nil, fmt.Errorf("create Web log directory: %w", err)
	}
	output, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open Web log: %w", err)
	}
	return slog.New(slog.NewJSONHandler(output, nil)), func() { _ = output.Close() }, nil
}

type slogWriter struct{ logger *slog.Logger }

func (w *slogWriter) Write(data []byte) (int, error) {
	w.logger.Error("http_server_error", "message", strings.TrimSpace(string(data)))
	return len(data), nil
}
