package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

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
