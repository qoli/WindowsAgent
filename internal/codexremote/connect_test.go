package codexremote

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
)

var revisionPattern = regexp.MustCompile(`name="revision" value="([a-zA-Z0-9_-]{22})"`)
var openPattern = regexp.MustCompile(`href="([^"]+)" target="_blank" rel="noopener noreferrer"`)

func TestSingleSetupLink(t *testing.T) {
	for _, mode := range []string{"fresh", "paired", "login", "pc-browser"} {
		t.Run(mode, func(t *testing.T) {
			peer, c, v := newFixture(t, "new-device")
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if mode == "paired" || mode == "login" {
				requireOK(t, c.Setup(ctx))
			}
			if mode == "paired" {
				requireOK(t, c.Enroll(ctx))
				requireOK(t, c.Pair(ctx, "TEST-CODE"))
			}
			c.notify = nil
			b := peer.binding()
			dir := t.TempDir()
			a, err := parseAuthorization(dir, "--connect-remote="+authID+","+b.Thread+",pc,10.0.0.1")
			requireOK(t, err)
			a.lan = &lanPage{host: "127.0.0.1", addr: netip.MustParseAddr("127.0.0.1")}
			done := make(chan error, 1)
			go func() {
				done <- a.connect(ctx, c, dir, func(string) (string, string, error) { return b.Policy, "application <review>", nil })
			}()
			var notice authNotice
			for rulefs.ReadJSON(a.path+".json", 8192, &notice) != nil {
				select {
				case err := <-done:
					t.Fatal("ended before notice", err)
				case <-time.After(5 * time.Millisecond):
				}
			}
			if notice.URL != "" || notice.Status != "review_required" || notice.Action != "connect-remote" || len(notice.ReviewID) != 22 {
				t.Fatal("expected only the PC page")
			}
			origin := "http://127.0.0.1:" + strconv.Itoa(notice.PastePort)
			path := "/f9/" + notice.ReviewID
			client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			send := func(form url.Values, status int) string {
				t.Helper()
				method := http.MethodGet
				if form != nil {
					method = http.MethodPost
				}
				req, err := http.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
				requireOK(t, err)
				req.Header.Set("Origin", origin)
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				res, err := client.Do(req)
				requireOK(t, err)
				defer res.Body.Close()
				raw, err := io.ReadAll(res.Body)
				requireOK(t, err)
				if res.StatusCode != status || res.Header.Get("Cache-Control") != "no-store" ||
					(status == 303 && res.Header.Get("Location") != path) || strings.Contains(string(raw), "TEST-CODE") {
					t.Fatalf("unexpected response %d", res.StatusCode)
				}
				return string(raw)
			}
			page := func() string {
				t.Helper()
				for {
					if ctx.Err() != nil {
						t.Fatal("setup remained busy")
					}
					body := send(nil, 200)
					if !strings.Contains(body, `http-equiv="refresh"`) {
						return body
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			revision := func(body string) string {
				t.Helper()
				m := revisionPattern.FindStringSubmatch(body)
				if m == nil {
					t.Fatal("missing step revision")
				}
				return m[1]
			}
			var prior url.Values
			if mode != "paired" {
				for _, scope := range []string{accountScope, stepScope} {
					if mode == "login" && scope == accountScope {
						continue
					}
					body := page()
					rev := revision(body)
					m := openPattern.FindStringSubmatch(body)
					if m == nil {
						t.Fatal("authorization must open in a separate window")
					}
					link := html.UnescapeString(m[1])
					u, err := url.Parse(link)
					requireOK(t, err)
					if u.Query().Get("scope") != scope {
						t.Fatal("wrong scope or step order")
					}
					if prior != nil {
						send(prior, 303)
					}
					invalid := send(url.Values{"revision": {rev}, "response": {"other.invalid"}}, 400)
					if !strings.Contains(invalid, "網址不符") || strings.Contains(invalid, "other.invalid") {
						t.Fatal("bad response reflected")
					}
					if mode == "pc-browser" {
						requireOK(t, peer.openBrowser(link, nil))
						continue
					}
					value, err := peer.browserResponse(link)
					requireOK(t, err)
					prior = url.Values{"revision": {rev}, "response": {value}}
					send(prior, 303)
				}
				body := page()
				if !strings.Contains(body, `id="pair" name="pair" type="text"`) || strings.Contains(body, `input[type=text]{-webkit-text-security`) ||
					strings.Contains(body, `id="response"`) || strings.Contains(body, "/oauth/authorize?") {
					t.Fatal("pair code must remain visible and isolated")
				}
				prior = url.Values{"revision": {revision(body)}, "pair": {"TEST-CODE"}}
				send(prior, 303)
			}
			body := page()
			if !strings.Contains(body, b.Thread) || !strings.Contains(body, "application &lt;review&gt;") || !strings.Contains(body, "Test Desktop") {
				t.Fatal("expected the selected target")
			}
			if prior != nil {
				send(prior, 303)
			}
			send(url.Values{"revision": {revision(body)}, "host": {b.Host}, "confirm": {"BIND"}}, 303)
			if !strings.Contains(page(), "已連上目標對話") {
				t.Fatal("missing completion page")
			}
			requireOK(t, <-done)
			if v.data.Binding != b || len(peer.submissions) != 0 {
				t.Fatal("binding changed or sent a turn")
			}
			var last authNotice
			requireOK(t, rulefs.ReadJSON(a.path+".json", 8192, &last))
			if last != notice {
				t.Fatal("setup issued a second link")
			}
		})
	}
}

func TestSetupExpiredLinkNeedsExplicitRenewal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	p := &setupPage{path: "/f9/example"}
	prior := p.show(formView{Step: 2}, nil)
	done := make(chan string, 1)
	go func() { got, _ := p.ask(ctx, formView{Step: 2, Retry: "expired"}); done <- got }()
	for p.current.Load() == prior && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	post := func(id string) {
		w := httptest.NewRecorder()
		p.handle(w, url.Values{"revision": {id}, "next": {"continue"}})
		if w.Code != 303 || w.Header().Get("Location") != p.path {
			t.Fatal("bad redirect")
		}
	}
	post(prior.view.Revision)
	if p.current.Load().submitted.Load() {
		t.Fatal("old page restarted login")
	}
	post(p.current.Load().view.Revision)
	if <-done != "continue" {
		t.Fatal("explicit renewal not received")
	}
}
