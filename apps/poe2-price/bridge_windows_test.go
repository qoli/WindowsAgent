package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestBridgeWaitsForBusyReply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "offer-test.json")
	const body = `{"cache":{"hit":false}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Verify the OS actually denies access to this file first.
	if _, err := boundedRead(path, 4096); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		windows.CloseHandle(h)
		t.Fatal("missing sharing violation", err)
	}
	released := make(chan error, 1)
	time.AfterFunc(20*time.Millisecond, func() { released <- windows.CloseHandle(h) })
	data, err := readReply(context.Background(), path, "test", 4096)
	if closeErr := <-released; err != nil || closeErr != nil || string(data) != body {
		t.Fatal("lost locked reply", err, closeErr)
	}
	if err := os.WriteFile(path, make([]byte, 4097), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readReply(context.Background(), path, "test", 4096); err == nil {
		t.Fatal("oversized reply accepted after lock")
	}
}

// Use the same open mode as the SFTP reader. Drop the handle after the first
// failed attempt so the test does not depend on scheduler timing.
func TestBridgeWaitsForReader(t *testing.T) {
	for _, phase := range []string{"publish", "retire"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			path, tmp := filepath.Join(dir, "query.json"), filepath.Join(dir, "query.tmp")
			for file, data := range map[string]string{path: "prior", tmp: "next"} {
				if err := os.WriteFile(file, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			reader, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			attempts := 0
			err = queryFileOp(context.Background(), phase, "test", func() error {
				attempts++
				if attempts == 1 {
					defer reader.Close()
				}
				if phase == "publish" {
					return os.Rename(tmp, path)
				}
				return os.Remove(path)
			})
			if err != nil || attempts != 2 {
				t.Fatalf("attempts=%d error=%v", attempts, err)
			}
			b, err := os.ReadFile(path)
			if phase == "publish" && (err != nil || string(b) != "next") || phase == "retire" && !os.IsNotExist(err) {
				t.Fatal("wrong file state")
			}
		})
	}
}

func TestBridgeRetryStopsAtCancellationOrPermanentError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cause  error
		cancel bool
		want   int
	}{
		{"cancel", syscall.Errno(32), true, 1},
		{"unavailable", syscall.Errno(32), false, 8},
		{"invalid", os.ErrInvalid, false, 1},
		{"published", nil, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			calls := 0
			err := queryFileOp(ctx, "publish", "test", func() error {
				calls++
				if tc.cancel {
					stop()
				}
				return tc.cause
			})
			expect := tc.cause
			if tc.cancel {
				expect = context.Canceled
			}
			if calls != tc.want || !errors.Is(err, expect) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

// A slow SFTP transfer may still be reading the previous round after
// Windows has consumed its answer. Only the file operation may be retried.
func TestBridgeReaderAcrossRounds(t *testing.T) {
	for _, phase := range []string{"publish", "retire"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			query, next := filepath.Join(dir, "query.json"), filepath.Join(dir, "query.tmp")
			if err := os.WriteFile(query, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(next, []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			reader, err := os.Open(query)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			start := time.Now()
			calls, successes := 0, 0
			err = queryFileOp(context.Background(), phase, "slow", func() error {
				calls++
				if time.Since(start) >= 215*time.Millisecond {
					reader.Close()
				}
				var err error
				if phase == "publish" {
					err = os.Rename(next, query)
				} else {
					err = os.Remove(query)
				}
				if err == nil {
					successes++
				}
				return err
			})
			if err != nil || successes != 1 || calls < 2 || calls > 8 {
				t.Fatalf("calls=%d succeeded=%d err=%v", calls, successes, err)
			}
			body, err := os.ReadFile(query)
			if phase == "publish" && (err != nil || string(body) != "new") || phase == "retire" && !os.IsNotExist(err) {
				t.Fatal("unexpected query contents")
			}
		})
	}
}
