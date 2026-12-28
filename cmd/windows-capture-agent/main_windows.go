//go:build windows && amd64

package main

import (
	"context"
	"errors"
	"fmt"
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

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/actionrun"
	"github.com/qoli/WindowsAgent/internal/artifact"
	"github.com/qoli/WindowsAgent/internal/captureindicator"
	"github.com/qoli/WindowsAgent/internal/captureocr"
	"github.com/qoli/WindowsAgent/internal/config"
	"github.com/qoli/WindowsAgent/internal/eventclient"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/httpapi"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/keybinding/builtin"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/processinventory"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/ruleapp"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/wgcworker"
	"github.com/qoli/WindowsAgent/internal/windowsautomation"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "[FATAL]", err)
		os.Exit(1)
	}
}

func run() (runErr error) {
	var adapters builtin.Options
	cfg, err := config.Parse(os.Args[1:], os.Getenv("LOCALAPPDATA"), adapters.RegisterFlags)
	if err != nil {
		return err
	}
	bindings, err := adapters.Registry()
	if err != nil {
		return err
	}
	if _, err := configureRuntimeDiagnostics(cfg.RuntimeLogFile); err != nil {
		return fmt.Errorf("configure runtime diagnostics: %w", err)
	}
	logOutput := os.Stdout
	var logFile *os.File
	if cfg.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.LogFile), 0o700); err != nil {
			return fmt.Errorf("create log directory: %w", err)
		}
		logFile, err = os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return fmt.Errorf("open log file: %w", err)
		}
		defer logFile.Close()
		logOutput = logFile
	}
	logger := slog.New(slog.NewJSONHandler(logOutput, &slog.HandlerOptions{Level: cfg.LogLevel}))
	defer func() {
		if runErr != nil {
			logger.Error("capture_agent_failed", "error", runErr)
		}
	}()
	logger.Warn("unauthenticated_lan_listener",
		"listen", cfg.Listen,
		"warning", "any device that can reach this address can capture the desktop and execute full-trust Starlark or direct Windows operations in the Agent's Windows session",
	)

	store, err := artifact.New(filepath.Join(cfg.DataDir, "captures"), cfg.Retention)
	if err != nil {
		return fmt.Errorf("initialize artifact store: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	workerInitializationContext, workerInitializationCancel := context.WithTimeout(context.Background(), wgcworker.MaxInitializationDuration)
	defer workerInitializationCancel()
	captureIndicator, err := captureindicator.NewPublisher()
	var captureNotifier captureindicator.Notifier
	if err != nil {
		logger.Warn("capture_indicator_unavailable", "error", err)
		captureNotifier = captureindicator.Unavailable(err)
	} else {
		captureNotifier = captureIndicator
		defer func() {
			if err := captureIndicator.Close(); err != nil {
				logger.Error("capture_indicator_shutdown_failed", "error", err)
			}
		}()
	}
	capturer, err := wgcworker.New(
		workerInitializationContext,
		filepath.Join(filepath.Dir(executable), "windows-wgc-worker.exe"),
		cfg.CaptureTimeout,
		cfg.WGCTrace,
		captureNotifier,
		logger,
	)
	if err != nil {
		return fmt.Errorf("initialize persistent WGC worker adapter: %w", err)
	}
	defer func() {
		if err := capturer.Close(); err != nil {
			logger.Error("wgc_worker_shutdown_failed", "error", err)
		}
	}()
	ruleStore, err := rules.OpenInstalled(cfg.RulesDir)
	if err != nil {
		return fmt.Errorf("initialize rule store: %w", err)
	}
	observationExecutor, err := scriptlaunch.NewLocalExecutor(filepath.Dir(executable), cfg.RulesDir, logger, capturer)
	if err != nil {
		return fmt.Errorf("initialize local Script executor: %w", err)
	}
	ocrManager, err := ocrworker.NewManager(ruleStore, cfg.OCRRuntimeRoot, logger)
	if err != nil {
		return fmt.Errorf("initialize resident OCR runtime manager: %w", err)
	}
	defer func() {
		if err := ocrManager.Close(); err != nil {
			logger.Error("ocr_runtime_shutdown_failed", "error", err)
		}
	}()
	inputController, err := inputaction.NewController(bindings, windowsinput.WindowsDriver{}, foreground.Snapshot)
	if err != nil {
		return fmt.Errorf("initialize key Action controller: %w", err)
	}
	defer func() {
		if err := inputController.Close(); err != nil {
			logger.Error("input_controller_shutdown_failed", "error", err)
		}
	}()
	pointerController, err := pointeraction.NewControllerWithKeyboard(windowsinput.WindowsDriver{}, foreground.Snapshot, inputController)
	if err != nil {
		return fmt.Errorf("initialize pointer Action controller: %w", err)
	}
	actionExecutor, err := actionlaunch.New(ruleStore, observationExecutor, capturer, ocrManager, inputController, pointerController, foreground.Snapshot)
	if err != nil {
		return fmt.Errorf("initialize Action executor: %w", err)
	}
	automationExecutor, err := windowsautomation.NewInteractiveRunner(windowsautomation.OSProcessHost{}, windowsautomation.OSFileHost{}, inputController, pointerController)
	if err != nil {
		return fmt.Errorf("initialize Starlark automation executor: %w", err)
	}
	eventHTTPClient := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}}
	eventJournal, err := eventclient.New(cfg.EventAPIURL, cfg.EventTokenFile, eventHTTPClient)
	if err != nil {
		return fmt.Errorf("initialize event journal client: %w", err)
	}
	healthContext, healthCancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = eventJournal.Health(healthContext)
	healthCancel()
	if err != nil {
		return fmt.Errorf("require event journal service: %w", err)
	}
	reactionSource, err := reactionaction.NewLocalSource(cfg.DataDir, cfg.RulesDir, cfg.EvidenceAPIURL, cfg.VisualLogAPIURL)
	if err != nil {
		return fmt.Errorf("initialize Reaction Action source: %w", err)
	}
	// Claim the public endpoint before any recovery can mutate the journal.
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Listen, err)
	}
	defer listener.Close()

	actionManager, err := actionrun.NewManagerWithReactions(ruleStore, actionExecutor, automationExecutor, windowsexec.OSExecutor{}, eventJournal, foreground.Snapshot, logger, reactionSource)
	if err != nil {
		return fmt.Errorf("initialize Action invocation manager: %w", err)
	}
	defer actionManager.Close()
	captureOCR := captureocr.New(store, ruleStore, ocrManager, foreground.Snapshot)
	defer captureOCR.Close()
	api, err := httpapi.New(
		capturer,
		store,
		ruleStore,
		captureOCR,
		actionExecutor,
		actionManager,
		processinventory.NewOSCollector(),
		cfg.CaptureTimeout,
		version,
		cfg.Listen,
		logger,
	)
	if err != nil {
		return fmt.Errorf("initialize HTTP API: %w", err)
	}

	server := &http.Server{
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          log.New(&slogWriter{logger: logger}, "", 0),
	}
	logger.Info("capture_agent_started",
		"process_id", os.Getpid(),
		"version", version,
		"listen", listener.Addr().String(),
		"artifact_root", store.Root(),
		"retention", cfg.Retention,
		"capture_timeout", cfg.CaptureTimeout.String(),
		"rules_root", ruleStore.Root(),
		"script_api_auth", "none",
		"starlark_automation_api_auth", "none",
		"windows_execution_api_auth", "none",
		"process_inventory_api_auth", "none",
		"event_api_url", cfg.EventAPIURL,
		"runtime_stderr_log", cfg.RuntimeLogFile,
		"wgc_trace", cfg.WGCTrace,
	)

	signalContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	reconciled := make(chan struct{})
	go func() {
		defer close(reconciled)
		reconcileForeground(signalContext, cfg.DataDir, ruleStore, ocrManager, logger)
	}()
	defer func() {
		stop()
		<-reconciled
	}()
	serveError := make(chan error, 1)
	go func() {
		serveError <- server.Serve(listener)
	}()

	select {
	case err := <-serveError:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-signalContext.Done():
		logger.Info("capture_agent_stopping")
		shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownContext); err != nil {
			return fmt.Errorf("shutdown HTTP server: %w", err)
		}
		err := <-serveError
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP during shutdown: %w", err)
		}
		logger.Info("capture_agent_stopped")
		return nil
	}
}

// One sampler feeds independent consumers. Slow model startup and process
// shutdown must not block one another or queue obsolete focus transitions.
func reconcileForeground(ctx context.Context, root string, store *rules.Store, manager *ocrworker.Manager, logger *slog.Logger) {
	apps, ocr := make(chan foreground.Info, 1), make(chan foreground.Info, 1)
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		ruleapp.Run(ctx, root, store, logger, apps)
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		for info := range ocr {
			if ctx.Err() != nil {
				return
			}
			if info.ProcessID != 0 {
				if err := manager.Reconcile(ctx, info.ExecutableName); err != nil {
					logger.Error("ocr_runtime_reconcile_failed", "foreground", info.ExecutableName, "error", err)
				}
			}
		}
	}()
	defer func() {
		close(apps)
		close(ocr)
		<-done
		<-done
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := foreground.Snapshot()
		if err != nil {
			logger.Error("ocr_runtime_foreground_failed", "error", err)
			info = foreground.Info{}
		}
		for _, pending := range []chan foreground.Info{apps, ocr} {
			select {
			case <-pending:
			default:
			}
			pending <- info
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type slogWriter struct {
	logger *slog.Logger
}

func (w *slogWriter) Write(data []byte) (int, error) {
	w.logger.Error("http_server_error", "message", strings.TrimSpace(string(data)))
	return len(data), nil
}
