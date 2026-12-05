package observer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/observationapi"
	"github.com/qoli/WindowsAgent/internal/observationprotocol"
)

type residentRegionFixture struct {
	result capture.RegionResult
	err    error
}

func (f residentRegionFixture) CaptureRegion(context.Context, capture.RegionRequest) (capture.RegionResult, error) {
	return f.result, f.err
}

func TestResidentRegionPreservesResultAndCaptureFailure(t *testing.T) {
	ctx := context.Background()
	request := capture.RegionRequest{MaxPixels: 3}
	for _, fixture := range []residentRegionFixture{
		{result: capture.RegionResult{Pixels: []uint32{0x123456, 0, 0xfedcba}, ImageWidth: 3, ImageHeight: 1}},
		{err: capture.Failure("screen_pixel_limit_exceeded", "mapped region is over budget", nil)},
	} {
		var reply bytes.Buffer
		server, err := observationprotocol.NewConn(bytes.NewReader(nil), &reply, observationprotocol.DefaultMaxFrameBytes)
		if err != nil {
			t.Fatal(err)
		}
		if err := WriteResidentRegion(ctx, server, fixture, request); err != nil {
			t.Fatal(err)
		}
		conn, err := observationprotocol.NewConn(&reply, io.Discard, observationprotocol.DefaultMaxFrameBytes)
		if err != nil {
			t.Fatal(err)
		}
		result, err := (ResidentRegionClient{Conn: conn}).CaptureRegion(ctx, request)
		if fixture.err == nil {
			if err != nil || !reflect.DeepEqual(result, fixture.result) {
				t.Fatalf("got %+v, %v, want %+v", result, err, fixture.result)
			}
		} else {
			var failure *capture.Error
			if !errors.As(err, &failure) || failure.Code != "screen_pixel_limit_exceeded" {
				t.Fatalf("capture error was reclassified: %v", err)
			}
		}
	}
}

func TestResidentRegionRejectsBrokenProtocol(t *testing.T) {
	conn, err := observationprotocol.NewConn(bytes.NewReader(nil), io.Discard, observationprotocol.DefaultMaxFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	_, err = (ResidentRegionClient{Conn: conn}).CaptureRegion(context.Background(), capture.RegionRequest{MaxPixels: 3})
	var failure *observationapi.Error
	if !errors.As(err, &failure) || failure.Kind != "OBSERVER_PROTOCOL_INVALID" {
		t.Fatalf("expected terminal protocol error, got %v", err)
	}
}
