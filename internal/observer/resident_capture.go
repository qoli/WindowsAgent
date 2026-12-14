package observer

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/observationapi"
	"github.com/qoli/WindowsAgent/internal/observationprotocol"
)

// The request only signals readiness to capture. The job broker derives the
// authorized coordinates and budget from the pending observer call.
const (
	ResidentRegionMethod = "observer/captureRegion"
	ResidentRegionID     = "resident-region"
)

type ResidentRegionClient struct {
	Conn *observationprotocol.Conn
}

type residentRegionResult struct {
	Region capture.RegionResult `json:"region"`
	Pixels []byte               `json:"pixels"`
}

func (c ResidentRegionClient) CaptureRegion(ctx context.Context, request capture.RegionRequest) (capture.RegionResult, error) {
	if err := ctx.Err(); err != nil {
		return capture.RegionResult{}, err
	}
	captureRequest := observationprotocol.Message{ID: ResidentRegionID, Method: ResidentRegionMethod}
	if err := c.Conn.Write(captureRequest); err != nil {
		return capture.RegionResult{}, residentProtocolError(request, err)
	}
	response, err := c.Conn.Read()
	if err != nil {
		return capture.RegionResult{}, residentProtocolError(request, err)
	}
	if response.ID != ResidentRegionID || response.Method != "" {
		return capture.RegionResult{}, residentProtocolError(request, errors.New("response does not match the pending resident capture"))
	}
	if response.Error != nil {
		var code string
		if err := json.Unmarshal(response.Error.Data, &code); err != nil {
			return capture.RegionResult{}, residentProtocolError(request, err)
		}
		return capture.RegionResult{}, capture.Failure(code, response.Error.Message, nil)
	}
	var result residentRegionResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		return capture.RegionResult{}, residentProtocolError(request, err)
	}
	if len(result.Region.Pixels) != 0 || len(result.Pixels)%4 != 0 || uint64(len(result.Pixels)/4) > request.MaxPixels {
		return capture.RegionResult{}, residentProtocolError(request, errors.New("resident capture pixels exceed the authorized shape"))
	}
	result.Region.Pixels = make([]uint32, len(result.Pixels)/4)
	for i := range result.Region.Pixels {
		result.Region.Pixels[i] = binary.LittleEndian.Uint32(result.Pixels[i*4:])
	}
	return result.Region, nil
}

func WriteResidentRegion(ctx context.Context, conn *observationprotocol.Conn, capturer capture.RegionCapturer, request capture.RegionRequest) error {
	response := observationprotocol.Message{ID: ResidentRegionID}
	region, err := capturer.CaptureRegion(ctx, request)
	if err != nil {
		var failure *capture.Error
		var code string
		if errors.As(err, &failure) {
			code = failure.Code
		}
		data, _ := json.Marshal(code)
		response.Error = &observationprotocol.ResponseError{Code: -32030, Message: err.Error(), Data: data}
		return conn.Write(response)
	}
	if uint64(len(region.Pixels)) > request.MaxPixels {
		return errors.New("resident capture returned more than the authorized pixel budget")
	}
	pixels := make([]byte, len(region.Pixels)*4)
	for i, value := range region.Pixels {
		binary.LittleEndian.PutUint32(pixels[i*4:], value)
	}
	region.Pixels = nil
	response.Result, err = json.Marshal(residentRegionResult{Region: region, Pixels: pixels})
	if err != nil {
		return fmt.Errorf("encode resident region: %w", err)
	}
	return conn.Write(response)
}

func residentProtocolError(request capture.RegionRequest, cause error) error {
	op := "readRegion"
	if request.Regions != nil {
		op = "readRegions"
	}
	return observationapi.NewError("OBSERVER_PROTOCOL_INVALID", "reading-resident-capture",
		observationapi.NamespaceScreen, op, cause)
}
