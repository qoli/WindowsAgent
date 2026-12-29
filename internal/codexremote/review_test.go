package codexremote

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
)

func TestReviewCommandRequiresLANAndExactThread(t *testing.T) {
	for _, args := range []string{"--bind-remote=" + authID, "--pair-remote=" + authID + ",", "--bind-remote=" + authID + ",arbitrary,pc,10.0.0.2",
		"--pair-remote=" + authID + "," + NewID() + ",pc,10.0.0.2", "--bind-remote=" + authID + ",pc,10.0.0.2"} {
		if _, err := parseAuthorization(t.TempDir(), args); err == nil {
			t.Fatal("invalid review accepted")
		}
	}
	thread := NewID()
	a, err := parseAuthorization(t.TempDir(), "--bind-remote="+authID+","+thread+",pc,10.0.0.2")
	requireOK(t, err)
	if a.thread != thread || a.lan == nil || a.action != "bind-remote" {
		t.Fatal("binding mismatch")
	}
}

func TestMobilePairAndBind(t *testing.T) {
	for _, mode := range []string{"new-device", "stale", "changed-policy"} {
		t.Run(mode, func(t *testing.T) {
			s, c, v := newFixture(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			requireOK(t, c.Setup(ctx))
			requireOK(t, c.Enroll(ctx))
			b := s.binding()
			reads := 0
			policy := func(string) (string, string, error) {
				reads++
				if mode == "changed-policy" && reads == 2 {
					return strings.Repeat("b", 64), "other", nil
				}
				return b.Policy, "review <script>alert(1)</script>", nil
			}
			for _, action := range []string{"pair-remote", "bind-remote"} {
				if mode == "changed-policy" && action == "pair-remote" {
					continue
				}
				dir := t.TempDir()
				a := &authorization{path: filepath.Join(dir, "auth-"+authID), action: action, id: authID, lan: &lanPage{host: "127.0.0.1", addr: netip.MustParseAddr("127.0.0.1")}}
				if action == "bind-remote" {
					a.thread = b.Thread
				}
				done := make(chan error, 1)
				go func() { done <- a.review(ctx, c, dir, policy) }()
				var n authNotice
				for rulefs.ReadJSON(a.path+".json", 8192, &n) != nil {
					select {
					case err := <-done:
						t.Fatal("review ended before notification", err)
					case <-time.After(5 * time.Millisecond):
					}
				}
				if n.Status != "review_required" || n.URL != "" || n.Action != action || len(n.ReviewID) != 22 {
					t.Fatal("invalid notice")
				}
				origin := "http://127.0.0.1:" + strconv.Itoa(n.PastePort)
				path := "/f9/" + n.ReviewID
				client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
				send := func(path string, form url.Values, expected int) string {
					t.Helper()
					method := "GET"
					if form != nil {
						method = "POST"
					}
					r, err := http.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
					requireOK(t, err)
					r.Header.Set("Origin", origin)
					r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					res, err := client.Do(r)
					requireOK(t, err)
					defer res.Body.Close()
					body, err := io.ReadAll(res.Body)
					requireOK(t, err)
					if res.StatusCode != expected || strings.Contains(string(body), "TEST-CODE") {
						t.Fatalf("unexpected review response %d", res.StatusCode)
					}
					return string(body)
				}
				send("/f9", nil, 404)
				body := send(path, nil, 200)
				if !strings.Contains(body, `action="`+path+`"`) || strings.Contains(body, "<script>") {
					t.Fatal("invalid form")
				}
				if action == "pair-remote" {
					if !strings.Contains(body, `name="pair"`) || strings.Contains(body, "Test Desktop") {
						t.Fatal("bad pairing form")
					}
					send(path, url.Values{"pair": {"bad"}}, 400)
					send(path, url.Values{"pair": {"TEST-CODE"}}, 200)
				} else {
					if !strings.Contains(body, b.Thread) || !strings.Contains(body, "Test Desktop") || !strings.Contains(body, "&lt;script&gt;") {
						t.Fatal("missing review details")
					}
					send(path, url.Values{"host": {b.Host}}, 400)
					send(path, url.Values{"host": {"wrong"}, "confirm": {"BIND"}}, 400)
					send(path, url.Values{"host": {b.Host}, "confirm": {"BIND"}}, 200)
				}
				err := <-done
				if mode == "stale" || mode == "changed-policy" {
					want := Code("remote_pair_unconfirmed")
					if mode == "changed-policy" {
						want = Code("remote_binding_changed")
					}
					if err != want || v.data.Binding != (Binding{}) {
						t.Fatal("unexpected binding on failure", err)
					}
					return
				}
				requireOK(t, err)
				if action == "pair-remote" && v.data.Binding != (Binding{}) {
					t.Fatal("pairing changed binding")
				}
			}
			if v.data.Binding != b || len(s.submissions) > 0 {
				t.Fatal("expected reviewed binding without a turn")
			}
		})
	}
}
