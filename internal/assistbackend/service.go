package assistbackend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/assistgui"
	"github.com/qoli/WindowsAgent/internal/assistlifecycle"
	"github.com/qoli/WindowsAgent/internal/assisttailscale"
	"github.com/qoli/WindowsAgent/internal/bootstrap"
)

type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

func Execute(ctx context.Context, request Request, emitter *Emitter) error {
	dataDir, err := dataDirectory()
	if err != nil {
		return fail("ENVIRONMENT_INVALID", err)
	}
	progress := func(phase, message string) error {
		return emitter.Emit(Event{Type: "progress", Phase: phase, Message: message})
	}
	switch request.Command {
	case CommandInspect:
		if err := progress("inspect", "Reading installed WindowsAgent state"); err != nil {
			return err
		}
		snapshot, err := inspect(ctx, dataDir, progress)
		if err != nil {
			return fail("INSPECTION_FAILED", err)
		}
		if err := emitter.Emit(Event{Type: "snapshot", Snapshot: &snapshot}); err != nil {
			return err
		}
		return emitter.Emit(successEvent("Inspection completed", false))
	case CommandStart:
		if err := progress("start", "Starting WindowsAgent through Watchdog"); err != nil {
			return err
		}
		if _, err := assistlifecycle.Start(ctx, dataDir); err != nil {
			return fail("WINDOWS_AGENT_START_FAILED", err)
		}
	case CommandStop:
		if err := progress("stop", "Stopping Watchdog and verified WindowsAgent processes"); err != nil {
			return err
		}
		if _, err := assistlifecycle.Stop(ctx, dataDir); err != nil {
			return fail("WINDOWS_AGENT_STOP_FAILED", err)
		}
	case CommandStartTailscale:
		secret := []byte(request.Settings.TailscaleAuthKey)
		request.Settings.TailscaleAuthKey = ""
		if err := progress("start-tailscale", "Starting TailscaleAdapter"); err != nil {
			zero(secret)
			return err
		}
		if _, err := assisttailscale.Start(ctx, dataDir, secret); err != nil {
			return fail("TAILSCALE_START_FAILED", err)
		}
	case CommandStopTailscale:
		if err := progress("stop-tailscale", "Logging out and stopping TailscaleAdapter"); err != nil {
			return err
		}
		if _, err := assisttailscale.Stop(ctx, dataDir); err != nil {
			return fail("TAILSCALE_STOP_FAILED", err)
		}
	default:
		return fail("REQUEST_INVALID", fmt.Errorf("unsupported command %q", request.Command))
	}
	snapshot, err := inspect(ctx, dataDir, progress)
	if err != nil {
		return fail("POSTCONDITION_FAILED", err)
	}
	if err := emitter.Emit(Event{Type: "snapshot", Snapshot: &snapshot}); err != nil {
		return err
	}
	return emitter.Emit(successEvent("Command completed", false))
}

func EmitError(emitter *Emitter, err error) error {
	code := "INTERNAL_ERROR"
	var coded *codedError
	if errors.As(err, &coded) {
		code = coded.code
	}
	return emitter.Emit(Event{Type: "error", Code: code, Message: err.Error()})
}

func EmitRequestError(emitter *Emitter, err error) error {
	return emitter.Emit(Event{Type: "error", Code: "REQUEST_INVALID", Message: err.Error()})
}

func fail(code string, err error) error { return &codedError{code: code, err: err} }

func dataDirectory() (string, error) {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		return "", errors.New("LOCALAPPDATA is required")
	}
	return filepath.Clean(filepath.Join(localAppData, "gameGuide", "windows-capture-agent")), nil
}

func inspect(ctx context.Context, dataDir string, progress func(string, string) error) (Snapshot, error) {
	agent, err := (assistgui.Inspector{DataDir: dataDir, AgentURL: "http://127.0.0.1:8787/healthz", Port: "8787"}).Snapshot(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	agent.Tailscale = assisttailscale.Inspect(ctx, dataDir)
	lifecycle, err := assistlifecycle.Inspect(ctx, dataDir)
	if err != nil {
		lifecycle = assistlifecycle.Facts{Installed: agent.Installed, WatchdogProgress: "UNAVAILABLE"}
	}
	if lifecycle.Installed && lifecycle.WatchdogProgress != "" {
		if err := progress("inspect", "Watchdog progress: "+lifecycle.WatchdogProgress); err != nil {
			return Snapshot{}, err
		}
	}
	version := agent.InstalledVersion
	if agent.AgentHealthy && agent.AgentVersion != "" {
		version = agent.AgentVersion
	}
	if version == "" {
		version = lifecycle.Version
	}
	var versionPointer *string
	if agent.Installed && version != "" {
		versionPointer = &version
	}
	result := Snapshot{
		Installed:    agent.Installed,
		Version:      versionPointer,
		Capture:      CaptureSnapshot{Running: agent.AgentHealthy},
		Watchdog:     WatchdogSnapshot{Progress: lifecycle.WatchdogProgress, Installed: lifecycle.WatchdogInstalled, Running: lifecycle.WatchdogRunning, StartAtSignIn: lifecycle.WatchdogStartAtLogon},
		LANEndpoints: []string{},
		Tailscale:    tailscaleSnapshot(agent.Tailscale),
	}
	interfaces, err := bootstrap.Interfaces()
	if err != nil {
		return Snapshot{}, err
	}
	result.PairingHosts = []string{}
	for _, lan := range interfaces {
		result.PairingHosts = append(result.PairingHosts, lan.IP.String())
	}
	for _, endpoint := range agent.LANEndpoints {
		result.LANEndpoints = append(result.LANEndpoints, endpoint.URL)
	}
	return result, nil
}

func zero(value []byte) {
	for index := range value {
		value[index] = 0
	}
}

func successEvent(message string, closeGUI bool) Event {
	success := true
	return Event{Type: "result", Success: &success, Message: message, CloseGUI: closeGUI}
}

func tailscaleSnapshot(status assistgui.TailscaleSnapshot) TailscaleSnapshot {
	state := "error"
	switch status.State {
	case assistgui.TailscaleDisabled:
		state = "disabled"
	case assistgui.TailscaleStarting:
		state = "starting"
	case assistgui.TailscaleOnline:
		state = "online"
	case assistgui.TailscaleStopping:
		state = "stopping"
	case assistgui.TailscaleFailed:
		state = "error"
	}
	return TailscaleSnapshot{Status: state, IPv4: optionalString(status.IPv4), IPv6: optionalString(status.IPv6)}
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
