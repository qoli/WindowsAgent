package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/bootstrap"
)

func TestSelectedPC(t *testing.T) {
	pin := strings.Repeat("a", 64)
	pc := bootstrap.Candidate{ID: pin[:12], Address: "192.168.100.80:45678", Expires: time.Now().Add(time.Minute).Unix()}
	other := pc
	other.Address = "192.168.100.81:45678"
	if _, err := selectTicket(pin, []bootstrap.Candidate{pc, other}); err == nil {
		t.Fatal("ambiguous")
	}
	other.ID = strings.Repeat("b", 12)
	if _, err := selectTicket(pin, []bootstrap.Candidate{other}); err == nil {
		t.Fatal("missing")
	}
	got, err := selectTicket(pin, []bootstrap.Candidate{other, pc})
	if err != nil || got.Address != pc.Address || got.Pin != pin || got.Expires != pc.Expires {
		t.Fatal(got, err)
	}
}

func TestCommandsRejectIncompleteSetup(t *testing.T) {
	for _, args := range [][]string{nil, {"download"}, {"install"}, {"install", "--dir", "x", "--pin", "abc"}, {"repair", "--dir", "x", "--pin", strings.Repeat("a", 64), "--endpoint", "127.0.0.1:1"}, {"discover", "--pin", "x"}, {"verify", "--dir", "x", "trailing"}} {
		if _, err := run(context.Background(), args); err == nil {
			t.Fatal(args)
		}
	}
}
