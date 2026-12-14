package rulefs

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestContinuousReadDuringReplace(t *testing.T) {
	type version struct {
		ID      int
		Inverse int
	}
	name := filepath.Join(t.TempDir(), "active.json")
	if err := WriteJSON(name, version{0, 100}); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var started, done sync.WaitGroup
	started.Add(4)
	done.Add(4)
	for range 4 {
		go func() {
			defer done.Done()
			started.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var v version
				if err := ReadJSON(name, 1024, &v); err != nil || v.ID+v.Inverse != 100 {
					t.Errorf("incomplete version %v: %v", v, err)
					return
				}
			}
		}()
	}
	started.Wait()
	for i := 1; i <= 100; i++ {
		if err := WriteJSON(name, version{i, 100 - i}); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	done.Wait()
}

func TestSharedReadersBlockCollection(t *testing.T) {
	dir := t.TempDir()
	var leases []*os.File
	for range 2 {
		f, err := Lock(dir, "generation", false, false)
		if err != nil {
			t.Fatal(err)
		}
		leases = append(leases, f)
	}
	for _, lease := range leases {
		if _, err := Lock(dir, "generation", true, false); !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
	}
	f, err := Lock(dir, "generation", true, false)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestExactRenameAcrossPathLengths(t *testing.T) {
	dir := t.TempDir()
	base := "測試"
	for i := 0; i < 72; i++ {
		base += "x"
		name := filepath.Join(dir, base+".json")
		if err := WriteJSON(name, i); err != nil {
			t.Fatal(err)
		}
		var got int
		if err := ReadJSON(name, 100, &got); err != nil || got != i {
			t.Fatalf("read name length %d: got %d, %v", i, got, err)
		}
	}
}
