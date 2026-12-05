package observationjob

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/observationapi"
	"github.com/qoli/WindowsAgent/internal/observationprotocol"
	"github.com/qoli/WindowsAgent/internal/observer"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type regionCaptureFunc func(context.Context, capture.RegionRequest) (capture.RegionResult, error)

func (f regionCaptureFunc) CaptureRegion(ctx context.Context, request capture.RegionRequest) (capture.RegionResult, error) {
	return f(ctx, request)
}

func TestResidentCaptureUsesPendingCallAndPermission(t *testing.T) {
	call := observationapi.Call{
		Namespace: observationapi.NamespaceScreen,
		Operation: "readRegion",
		Arguments: json.RawMessage(`{"x":5,"y":7,"w":4,"h":2,"sampling":"reference"}`),
	}
	signal := observationprotocol.Message{Method: observer.ResidentRegionMethod, ID: observer.ResidentRegionID}
	permission := scriptpackage.ScreenPermissions{
		Operations: []string{"readRegion"}, MaxCalls: 1, MaxPixels: 10, CaptureMode: scriptpackage.ScreenCaptureResidentWGC,
	}
	for _, tt := range []struct {
		name       string
		namespace  string
		arguments  json.RawMessage
		permission *scriptpackage.ScreenPermissions
		signal     observationprotocol.Message
		callsUsed  uint32
		accepted   bool
	}{
		{"authorized", call.Namespace, call.Arguments, &permission, signal, 0, true},
		{"missing permission", call.Namespace, call.Arguments, nil, signal, 0, false},
		{"different namespace", "file", call.Arguments, &permission, signal, 0, false},
		{"over budget", call.Namespace, json.RawMessage(`{"x":5,"y":7,"w":4,"h":3,"sampling":"reference"}`), &permission, signal, 0, false},
		{"injected arguments", call.Namespace, call.Arguments, &permission, observationprotocol.Message{
			ID: observer.ResidentRegionID, Method: observer.ResidentRegionMethod, Params: call.Arguments,
		}, 0, false},
		{"exhausted", call.Namespace, call.Arguments, &permission, signal, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			captures := 0
			capturer := regionCaptureFunc(func(_ context.Context, request capture.RegionRequest) (capture.RegionResult, error) {
				captures++
				want := capture.RegionRequest{
					Region:   capture.ReferenceRegion{X: 5, Y: 7, Width: 4, Height: 2},
					Sampling: capture.SamplingReference, MaxPixels: 10,
				}
				if request != want {
					t.Fatalf("got request %+v, want %+v", request, want)
				}
				return capture.RegionResult{Pixels: make([]uint32, 8)}, nil
			})
			conn, err := observationprotocol.NewConn(bytes.NewReader(nil), io.Discard, observationprotocol.DefaultMaxFrameBytes)
			if err != nil {
				t.Fatal(err)
			}
			pending := call
			pending.Namespace, pending.Arguments = tt.namespace, tt.arguments
			err = captureResidentRegion(context.Background(), conn, pending, tt.signal, tt.permission, capturer, tt.callsUsed)
			if tt.accepted {
				if err != nil || captures != 1 {
					t.Fatalf("expected one capture, got %d and %v", captures, err)
				}
			} else if err == nil || captures != 0 {
				t.Fatalf("expected rejection before capture, got %d and %v", captures, err)
			}
		})
	}
}
