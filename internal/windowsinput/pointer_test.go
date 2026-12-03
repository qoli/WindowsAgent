package windowsinput

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPointerMoveSettlesBeforeOneClickAndPreservesFailure(t *testing.T) {
	started := time.Now()
	calls := 0
	want := errors.New("button injection failed")
	err := clickAfterPointerMove(context.Background(), nil, func() error {
		calls++
		if elapsed := time.Since(started); elapsed < pointerMoveSettleTime {
			t.Errorf("pressed before movement settled: %s", elapsed)
		}
		return want
	})
	if calls != 1 || !errors.Is(err, want) {
		t.Fatalf("clicks=%d error=%v", calls, err)
	}
}

func TestCancellingPointerMovePreventsButtonDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	err := clickAfterPointerMove(ctx, nil, func() error {
		calls++
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("clicks=%d error=%v", calls, err)
	}
}

func TestPointerMoveGuardFailurePreventsButtonDown(t *testing.T) {
	want := errors.New("foreground changed during movement")
	guardCalls, clicks := 0, 0
	err := clickAfterPointerMove(context.Background(), func() error {
		guardCalls++
		return want
	}, func() error {
		clicks++
		return nil
	})
	if !errors.Is(err, want) || guardCalls != 1 || clicks != 0 {
		t.Fatalf("guard calls=%d clicks=%d error=%v", guardCalls, clicks, err)
	}
}

func TestCancellingDuringPointerGuardPreventsButtonDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clicks := 0
	err := clickAfterPointerMove(ctx, func() error {
		cancel()
		return nil
	}, func() error {
		clicks++
		return nil
	})
	if !errors.Is(err, context.Canceled) || clicks != 0 {
		t.Fatalf("clicks=%d error=%v", clicks, err)
	}
}
