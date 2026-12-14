package observationjob

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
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
				if !reflect.DeepEqual(request, want) {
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

func TestResidentBatchRequiresExplicitPermissionAndPreservesGeometry(t *testing.T) {
	args := json.RawMessage(`{"regions":[{"x":0,"y":8,"w":2,"h":1},{"x":3,"y":5,"w":1,"h":1}],"sampling":"native"}`)
	call := observationapi.Call{Namespace: observationapi.NamespaceScreen, Operation: "readRegions", Arguments: args}
	permission := &scriptpackage.ScreenPermissions{Operations: []string{"readRegion"}, MaxCalls: 1, MaxPixels: 3, CaptureMode: scriptpackage.ScreenCaptureResidentWGC}
	signal := observationprotocol.Message{Method: observer.ResidentRegionMethod, ID: observer.ResidentRegionID}
	var buf bytes.Buffer
	conn, err := observationprotocol.NewConn(bytes.NewReader(nil), &buf, observationprotocol.DefaultMaxFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	var got capture.RegionRequest
	expected := capture.RegionResult{Pixels: []uint32{3, 2, 1}, FrameWidth: 1920, FrameHeight: 1080, Viewport: capture.PixelRegion{Width: 1920, Height: 1080}, PhysicalRegions: []capture.PixelRegion{{Top: 8, Width: 2, Height: 1}, {Left: 3, Top: 5, Width: 1, Height: 1}}}
	calls := 0
	run := func() error {
		return captureResidentRegion(context.Background(), conn, call, signal, permission, regionCaptureFunc(func(_ context.Context, req capture.RegionRequest) (capture.RegionResult, error) {
			calls++
			got = req
			return expected, nil
		}), 0)
	}
	if run() == nil || calls != 0 {
		t.Fatal("single read permission authorized batch")
	}
	permission.Operations = []string{"readRegions"}
	if err = run(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(got.Regions) != 2 || got.Regions[0].Y != 8 || got.Regions[1].X != 3 || got.MaxPixels != 3 {
		t.Fatalf("request %+v calls %d", got, calls)
	}
	client, err := observationprotocol.NewConn(&buf, io.Discard, observationprotocol.DefaultMaxFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	read, err := (observer.ResidentRegionClient{Conn: client}).CaptureRegion(context.Background(), got)
	if err != nil || !reflect.DeepEqual(read, expected) {
		t.Fatalf("received %+v %v", read, err)
	}
}
