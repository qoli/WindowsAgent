package actionrun

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type blockingFinite struct {
	*fakeExecutor
	started, cancelled, cleanup chan struct{}
}

func (b *blockingFinite) RunAction(ctx context.Context, _ scriptlaunch.Invocation) (actionlaunch.Result, error) {
	close(b.started)
	select {
	case <-ctx.Done():
		close(b.cancelled)
	case <-b.cleanup:
		return actionlaunch.Result{}, errors.New("cleanup before cancellation")
	}
	<-b.cleanup
	return actionlaunch.Result{}, ctx.Err()
}

func TestCloseCancelsAndDrainsFiniteAction(t *testing.T) {
	b := &blockingFinite{&fakeExecutor{}, make(chan struct{}), make(chan struct{}), make(chan struct{})}
	m, store := newTestManager(t, b.fakeExecutor)
	m.executor = b
	done := make(chan error, 1)
	go func() {
		_, err := m.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/finite", Inputs: map[string]any{}})
		done <- err
	}()
	select {
	case <-b.started:
	case <-time.After(2 * time.Second):
		close(b.cleanup)
		t.Fatal("finite action never started")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- m.Close() }()
	select {
	case <-stopped:
		close(b.cleanup)
		t.Fatal("Close returned while finite Action still owned its resources")
	case <-time.After(2 * time.Second):
		close(b.cleanup)
		t.Fatal("finite action was not cancelled")
	case <-b.cancelled:
	}
	select {
	case <-stopped:
		close(b.cleanup)
		t.Fatal("Close returned before finite cleanup")
	default:
	}
	close(b.cleanup)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if last, err := store.LastSequence(); err != nil || last != 0 {
		t.Fatalf("finite operation added callbacks: %d, %v", last, err)
	}
}
