package realtime

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func (w *Windows) keyboard(ctx context.Context, h evidencepull.Header, c Call, accepted func(string) error) error {
	req := inputaction.DirectPressRequest{
		SchemaVersion:      inputaction.DirectSchemaVersion,
		Operation:          strings.ToLower(string(c.Op)),
		ExpectedForeground: identity(h),
		HoldMS:             c.HoldMS,
	}
	switch c.Op {
	case Press:
		req.Key = string(c.Keys)
	case Hold, Chord:
		req.Keys = c.Keys.names()
	case Text:
		req.Text = c.Text
	default:
		return ErrStatus
	}
	if req.Validate() != nil {
		return ErrStatus
	}
	timeout := 6*time.Second + time.Duration(req.HoldMS)*time.Millisecond
	return w.input(ctx, keyEndpoint, req, timeout, accepted, func(raw []byte) error {
		return decodeKeyboard(raw, req)
	})
}

func validScan(key, backend string, scan uint16, extended bool) bool {
	// Pause is the Windows driver's explicit virtual-key exception.
	if key == "Key_Pause" {
		return backend == "sendinput-vk-pause" && scan == 0 && !extended
	}
	// The actual mapping is Windows-layout dependent. Require an 8-bit
	// nonzero scan code and the extended bit on keys that mandate it.
	return backend == windowsinput.BackendSendInputScanCode && scan > 0 && scan <= 255 &&
		(!windowsinput.RequiresExtendedScanCode(key) || extended)
}

func decodeKeyboard(raw []byte, req inputaction.DirectPressRequest) error {
	var out inputaction.DirectPressResult
	if json.Unmarshal(raw, &out) != nil || out.SchemaVersion != req.SchemaVersion ||
		out.Operation != req.Operation || out.Foreground != req.ExpectedForeground ||
		out.HoldMS != int64(req.HoldMS) || out.Key != req.Key || len(out.Keys) != len(req.Keys) ||
		out.Characters != utf8.RuneCountInString(req.Text) {
		return ErrReceipt
	}
	if !exactReceipt(raw, out) {
		return ErrReceipt
	}
	if req.Operation == "press" {
		if !validScan(out.Key, out.Backend, out.ScanCode, out.Extended) {
			return ErrReceipt
		}
		return nil
	}
	if out.ScanCode != 0 || out.Extended {
		return ErrReceipt
	}
	backend := "sendinput-unicode"
	for i, key := range out.Keys {
		if key.Key != req.Keys[i] || !validScan(key.Key, key.Backend, key.ScanCode, key.Extended) {
			return ErrReceipt
		}
		if i == 0 {
			backend = key.Backend
		} else if backend != key.Backend {
			backend = "sendinput-mixed"
		}
	}
	if out.Backend != backend {
		return ErrReceipt
	}
	return nil
}
