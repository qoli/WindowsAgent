// Package windowsinput defines game-neutral Windows input injection.
package windowsinput

import (
	"context"
	"fmt"
	"time"
)

const BackendSendInputScanCode = "sendinput-scancode"
const BackendSendInputPointer = "sendinput-pointer"

type PressRequest struct {
	Key  string
	Hold time.Duration
}

type KeyRequest struct {
	Key string
	// Pinned for a gesture so layout switches cannot change the release scan code.
	prepared Evidence
	flags    uint32
}

type Evidence struct {
	Backend  string
	Key      string
	ScanCode uint16
	Extended bool
	HoldMS   int64
}

// ReleaseError reports that a key-down was sent but the compensating key-up
// failed. Callers must treat this as a safety failure even when cancellation
// triggered the release attempt.
type ReleaseError struct {
	Cause error
}

func (e *ReleaseError) Error() string {
	if e == nil || e.Cause == nil {
		return "release input key"
	}
	return fmt.Sprintf("release input key: %v", e.Cause)
}

func (e *ReleaseError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

type PointerClickRequest struct {
	ReferenceX int
	ReferenceY int
	Hold       time.Duration
	// BeforeButtonDown revalidates caller-owned state after movement settles.
	BeforeButtonDown func() error
}

type CurrentPointerClickRequest struct {
	Hold time.Duration
	// BeforeButtonDown revalidates a prepositioned gesture immediately before input.
	BeforeButtonDown func() error
}

// ScreenPointerClickRequest uses native pixels of the primary monitor.
type ScreenPointerClickRequest struct {
	X, Y int
	Hold time.Duration
	// BeforeButtonDown revalidates caller-owned state after movement settles.
	BeforeButtonDown func() error
}

type PointerEvidence struct {
	Modified *ModifierEvidence `json:"-"`
	// BeforeMove preserves the existing preflight sample for a button-free
	// move. It is internal evidence, separate from the commanded endpoint.
	BeforeMove *PointerState `json:"-"`
	// FirstReadback is present only when a second native sample was needed.
	FirstReadback  *PointerState `json:"-"`
	Observed       *PointerState
	Backend        string
	ReferenceX     int
	ReferenceY     int
	ScreenX        int
	ScreenY        int
	ScreenWidth    int
	ScreenHeight   int
	ViewportX      int
	ViewportY      int
	ViewportWidth  int
	ViewportHeight int
	HoldMS         int64
}

type Driver interface {
	PrepareKey(string) (KeyRequest, error)
	UnicodeUnit(unit uint16, up bool) error
	Press(context.Context, PressRequest) (Evidence, error)
	KeyDown(context.Context, KeyRequest) (Evidence, error)
	KeyUp(context.Context, KeyRequest) (Evidence, error)
}
