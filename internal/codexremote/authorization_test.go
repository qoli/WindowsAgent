package codexremote

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
)

const authID = "abcde0123456789aabcde0123456789a"

func TestRejectInvalidAuthorizationCommand(t *testing.T) {
	for _, command := range []string{"--setup-remote", "--enroll-remote=abc", "--pair-remote=" + authID, "--setup-remote=../" + authID, "--setup-remote=" + authID + ".1455,1457"} {
		if _, err := parseAuthorization(t.TempDir(), command); err == nil {
			t.Fatal("invalid command accepted")
		}
	}
}

func TestWindowsAuthorizationPaths(t *testing.T) {
	for _, mode := range []string{"local", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			s, c, v := newFixture(t, "")
			c.notify = nil
			if err := c.Setup(context.Background()); err != Code("remote_harness_required") {
				t.Fatal("implicit login")
			}
			a, err := parseAuthorization(t.TempDir(), "--setup-remote="+authID)
			requireOK(t, err)
			c.callbacks = []string{"127.0.0.1:0"}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- a.run(ctx, c) }()
			var n authNotice
			for {
				if rulefs.ReadJSON(a.path+".json", 8192, &n) == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("login ended before notice: %v", err)
				case <-time.After(time.Millisecond * 10):
				}
			}
			switch mode {
			case "local":
				requireOK(t, s.openBrowser(n.URL, nil))
			case "timeout":
				cancel()
			}
			err = <-done
			if mode == "local" {
				requireOK(t, err)
				if v.data.State != "login" {
					t.Fatal("missing login")
				}
			} else if err == nil || v.data != (account{}) {
				t.Fatal("unexpected login")
			}
			if c.notify != nil {
				t.Fatal("live exchange after completion")
			}
		})
	}
}

func TestAuthorizationReportsTerminalErrorWithoutLink(t *testing.T) {
	dir := t.TempDir()
	err := RunAuthorization(context.Background(), dir, "--enroll-remote="+authID, func(string) (*Controller, error) { return newController(&testVault{}, nil) }, nil)
	if err != Code("remote_login_required_or_already_enrolled") {
		t.Fatal(err)
	}
	var n authNotice
	requireOK(t, rulefs.ReadJSON(filepath.Join(dir, "F9", "auth-"+authID+".json"), 8192, &n))
	if n.Status != "failed" || n.State != "profile_missing" || n.Error != ErrorCode(err) || n.URL != "" {
		t.Fatal("non-terminal notice")
	}
}

func TestHarnessCheckIsBoundToPolicyAndThread(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, c, _ := newFixture(t, "")
	requireOK(t, c.Setup(ctx))
	requireOK(t, c.Enroll(ctx))
	b := s.binding()
	requireOK(t, c.Bind(ctx, b))
	for _, target := range []string{"", b.Thread + ",pc,10.0.0.1", "../tmp"} {
		if _, err := parseAuthorization(t.TempDir(), "--check-remote="+authID+","+target); err == nil {
			t.Fatal("invalid check target accepted")
		}
	}
	for _, test := range []struct {
		id, digest string
		want       error
	}{
		{NewID(), b.Policy, Code("remote_binding_required")},
		{b.Thread, "changed", Code("remote_binding_changed")},
		{b.Thread, b.Policy, nil},
	} {
		dir := t.TempDir()
		err := RunAuthorization(ctx, dir, "--check-remote="+authID+","+test.id,
			func(string) (*Controller, error) { return c, nil },
			func(string) (string, string, error) { return test.digest, "", nil })
		if err != test.want {
			t.Fatalf("got %v, want %v", err, test.want)
		}
		var notice authNotice
		requireOK(t, rulefs.ReadJSON(filepath.Join(dir, "F9", "auth-"+authID+".json"), 8192, &notice))
		if notice.URL != "" || notice.ReviewID != "" || notice.PastePort != 0 ||
			(notice.Status == "completed") != (test.want == nil) || notice.State != "enrolled" ||
			c.Binding() != b || len(s.submissions) != 0 {
			t.Fatal("check must only report status and leave the target untouched")
		}
	}
}
