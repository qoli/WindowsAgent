package watchdog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"syscall"
	"time"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const maxHealthResponseBytes = 4 << 10

type ProcessInfo struct {
	PID       uint32
	SessionID uint32
}

type ProcessInspector interface {
	SessionID() (uint32, error)
	FindByExecutablePath(context.Context, string) ([]ProcessInfo, error)
}

type TargetObserver struct {
	httpClient       *http.Client
	processInspector ProcessInspector
	sessionID        uint32
}

func (o *TargetObserver) newCycle() Observer {
	next := *o
	if factory, ok := o.processInspector.(interface{ newProcessCycle() ProcessInspector }); ok {
		next.processInspector = factory.newProcessCycle()
	}
	return &next
}

func NewTargetObserver(httpClient *http.Client, processInspector ProcessInspector) (*TargetObserver, error) {
	if httpClient == nil || processInspector == nil {
		return nil, fmt.Errorf("watchdog HTTP client and process inspector are required")
	}
	session, err := processInspector.SessionID()
	if err != nil {
		return nil, fmt.Errorf("identify watchdog session: %w", err)
	}
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &TargetObserver{httpClient: &client, processInspector: processInspector, sessionID: session}, nil
}

func (o *TargetObserver) Observe(ctx context.Context, target Target) (Observation, error) {
	data := make(map[string]any, len(target.Probes))
	for index, probe := range target.Probes {
		started := time.Now()
		var observation Observation
		var err error
		switch probe.Type {
		case "process":
			observation, err = o.observeProcess(ctx, probe)
			if err == nil && !observation.Healthy && target.StopGuard != nil {
				observation.Stopped, err = target.StopGuard.stopped(probe.ExecutablePath)
				if observation.Stopped {
					observation.Detail = "process absent after reported stop"
				}
			}
		case "http-json":
			observation, err = o.observeHTTP(ctx, probe)
		default:
			return Observation{}, fmt.Errorf("target %s has unsupported probe type %q", target.ID, probe.Type)
		}
		if err != nil {
			return Observation{}, fmt.Errorf("target %s probe %d (%s): %w", target.ID, index, probe.Type, err)
		}
		observation.Data["durationMs"] = time.Since(started).Milliseconds()
		data[fmt.Sprintf("probe%d", index)] = observation.Data
		if !observation.Healthy {
			observation.Data = data
			return observation, nil
		}
	}
	return Observation{Healthy: true, Detail: "all configured probes are healthy", Data: data}, nil
}

func (o *TargetObserver) observeProcess(ctx context.Context, probe ProbeConfig) (Observation, error) {
	processes, err := o.processInspector.FindByExecutablePath(ctx, probe.ExecutablePath)
	if err != nil {
		return Observation{}, err
	}
	if len(processes) == 0 {
		return Observation{Healthy: false, Detail: "configured executable process is absent",
			Data: map[string]any{"executablePath": probe.ExecutablePath, "processCount": 0}}, nil
	}
	if len(processes) != 1 {
		return Observation{}, fmt.Errorf("configured executable has %d matching processes, identity is ambiguous", len(processes))
	}
	process := processes[0]
	if *probe.RequireInteractiveSession && (o.sessionID == 0 || process.SessionID != o.sessionID) {
		return Observation{}, fmt.Errorf("process %d in session %d does not match interactive watchdog session %d", process.PID, process.SessionID, o.sessionID)
	}
	return Observation{Healthy: true, Detail: "configured executable has one matching process",
		Data: map[string]any{"executablePath": probe.ExecutablePath, "pid": process.PID, "sessionId": process.SessionID}}, nil
}

func (o *TargetObserver) observeHTTP(ctx context.Context, probe ProbeConfig) (Observation, error) {
	requestContext, cancel := context.WithTimeout(ctx, time.Duration(probe.TimeoutMS)*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, probe.URL, nil)
	if err != nil {
		return Observation{}, fmt.Errorf("create health request: %w", err)
	}
	response, err := o.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return Observation{}, ctx.Err()
		}
		// Only an explicit refusal or a probe timeout establishes an
		// unavailable endpoint. Permission, transport and framing errors
		// are observations of unknown outcome and cannot justify a stop.
		const wsaConnectionRefused syscall.Errno = 10061
		refused := errors.Is(err, syscall.ECONNREFUSED) || (runtime.GOOS == "windows" && errors.Is(err, wsaConnectionRefused))
		var networkError net.Error
		if !refused && !(errors.As(err, &networkError) && networkError.Timeout()) {
			return Observation{}, fmt.Errorf("cannot observe health endpoint: %w", err)
		}
		return Observation{Healthy: false, Detail: "configured HTTP health request failed",
			Data: map[string]any{"url": probe.URL, "timeoutMs": probe.TimeoutMS, "error": err.Error()}}, nil
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		return Observation{}, fmt.Errorf("health endpoint returned HTTP %d, redirects are forbidden", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxHealthResponseBytes+1))
	if err != nil {
		return Observation{}, fmt.Errorf("read health response: %w", err)
	}
	if len(body) > maxHealthResponseBytes {
		return Observation{Healthy: false, Detail: "configured HTTP health response exceeds bound",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode}}, nil
	}
	if response.StatusCode == http.StatusServiceUnavailable && strictjson.Validate(body) == nil {
		var diagnostic struct {
			Status         string `json:"status"`
			Reason         string `json:"reason"`
			Cursor         uint64 `json:"cursor"`
			FailedSequence uint64 `json:"failedSequence"`
		}
		if json.Unmarshal(body, &diagnostic) == nil && identifierPattern.MatchString(diagnostic.Reason) && len(diagnostic.Reason) <= 80 {
			if diagnostic.Status == "blocked" || diagnostic.Status == "degraded" {
				return Observation{RepairRequired: diagnostic.Status == "blocked", Detail: "health check: " + diagnostic.Reason, Data: map[string]any{
					"url": probe.URL, "statusCode": response.StatusCode, "status": diagnostic.Status, "reason": diagnostic.Reason, "cursor": diagnostic.Cursor, "failedSequence": diagnostic.FailedSequence,
				}}, nil
			}
		}
	}
	if response.StatusCode != probe.ExpectedStatusCode {
		return Observation{Healthy: false, Detail: "configured HTTP health status code does not match",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode}}, nil
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := strictjson.Validate(body); err != nil {
		return Observation{Healthy: false, Detail: "configured HTTP health response is not strict JSON",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode, "error": err.Error()}}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&payload); err != nil {
		return Observation{Healthy: false, Detail: "configured HTTP health response does not contain the status contract",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode, "error": err.Error()}}, nil
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return Observation{Healthy: false, Detail: "configured HTTP health response contains multiple JSON values",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode}}, nil
	} else if err != io.EOF {
		return Observation{Healthy: false, Detail: "configured HTTP health response has invalid trailing data",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode, "error": err.Error()}}, nil
	}
	if payload.Status != probe.ExpectedJSONStatus {
		return Observation{Healthy: false, Detail: "configured HTTP health JSON status does not match",
			Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode, "status": payload.Status}}, nil
	}
	return Observation{Healthy: true, Detail: "configured HTTP health response matches",
		Data: map[string]any{"url": probe.URL, "statusCode": response.StatusCode, "status": payload.Status}}, nil
}
