package codexremote

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
)

func TestLANAuthorizationTarget(t *testing.T) {
	const start = "--setup-remote=" + authID + ","
	for _, target := range []string{"", "pc", "pc,", "0.0.0.0,0.0.0.0", "pc,127.0.0.1",
		"pc,::", "pc,192.0.2.5", "pc,::ffff:10.0.0.1", "pc,10.0.0.1:80", "pc,10.0.0.1,2",
		"user@pc,10.0.0.1", "pc/f9,10.0.0.1", "10.0.0.2,10.0.0.3", "pc,fd00::2%zone"} {
		if _, err := parseAuthorization(t.TempDir(), start+target); err != Code("invalid_remote_lan_address") {
			t.Fatalf("expected rejection for %q", target)
		}
	}
	for _, target := range []string{"test-pc,10.0.0.1", "test-pc.lan,100.64.1.1", "fd00::2,fd00::2", "192.168.1.2,192.168.1.2"} {
		a, err := parseAuthorization(t.TempDir(), start+target)
		requireOK(t, err)
		if a.lan == nil || a.id != authID || a.action != "setup-remote" || a.lan.port != 0 {
			t.Fatal("wrong authorization mode")
		}
	}
}

func TestLANOnlyAcceptsCurrentBrowserResponse(t *testing.T) {
	cb := &callback{host: "127.0.0.1:1457", issuer: oauthIssuer, state: "current", scope: stepScope,
		expires: time.Now().Add(time.Minute), result: make(chan string, 1)}
	p := &lanPage{host: "pc", port: 51510}
	handle := p.handler(cb)
	const host = "pc:51510"
	const prefix = "http://127.0.0.1:1457/auth/callback?"
	const valid = prefix + "code=fixture-code&state=current&iss=https%3A%2F%2Fauth.openai.com&scope=" + stepScope
	request := func(value string) *http.Request {
		form := url.Values{"response": {value}}
		r := httptest.NewRequest(http.MethodPost, "/f9", strings.NewReader(form.Encode()))
		r.Host, r.RemoteAddr = host, "192.168.1.4:3210"
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return r
	}
	check := func(r *http.Request, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		handle.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(body, cb.state) ||
			strings.Contains(body, "fixture-code") || w.Header().Get("Location") != "" {
			t.Fatalf("expected %d, got %d or leaked data", status, w.Code)
		}
	}
	for _, value := range []string{"fixture-code", "https://invalid.example/" + valid, valid + "#fragment",
		strings.Replace(valid, ":1457", ":1455", 1), strings.Replace(valid, "127.0.0.1", "localhost", 1),
		strings.Replace(valid, "current", "other", 1), strings.Replace(valid, "auth.openai.com", "example.org", 1),
		strings.Replace(valid, stepScope, "openid", 1), valid + "&state=current", valid + "&code=x", valid + "&error=x",
		valid + "&access_token=invalid", prefix + "code=x&state=%", strings.Repeat("z", 104<<10)} {
		check(request(value), 400)
	}
	for _, tc := range []struct {
		change func(*http.Request)
		status int
	}{
		{func(r *http.Request) { r.Host = "other:51510" }, 404},
		{func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1234" }, 404},
		{func(r *http.Request) { r.RequestURI = "/f9?code=fixture-code" }, 404},
		{func(r *http.Request) { r.Method = "PUT" }, 405},
		{func(r *http.Request) { r.Header.Del("Origin") }, 403},
		{func(r *http.Request) { r.Header.Set("Origin", "http://other:51510") }, 403},
		{func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		{func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("response=a&response=b")) }, 400},
	} {
		r := request(valid)
		tc.change(r)
		check(r, tc.status)
	}
	if cb.used.Load() || len(cb.result) != 0 {
		t.Fatal("invalid submission consumed the attempt")
	}
	check(request("  "+valid+"\n"), 200)
	if <-cb.result != "fixture-code" {
		t.Fatal("wrong code")
	}
	check(request(valid), 410)
	cb = &callback{host: cb.host, issuer: cb.issuer, state: cb.state, scope: cb.scope, result: make(chan string, 1), expires: time.Now().Add(-time.Minute)}
	handle = p.handler(cb)
	check(request(valid), 410)
	if cb.used.Load() {
		t.Fatal("accepted after expiry")
	}
}

func TestLoopbackAndLANShareSingleUse(t *testing.T) {
	cb := &callback{host: "127.0.0.1:1455", state: "test", issuer: oauthIssuer, scope: accountScope,
		expires: time.Now().Add(time.Minute), result: make(chan string, 1)}
	p := &lanPage{host: "pc", port: 51510}
	handle := p.handler(cb)
	const path = "/auth/callback?state=test&code=sample"
	var wg sync.WaitGroup
	results := make(chan int, 24)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			if i%2 == 0 {
				r := httptest.NewRequest("GET", path, nil)
				r.Host = cb.host
				cb.ServeHTTP(w, r)
			} else {
				form := url.Values{"response": {"http://" + cb.host + path}}
				r := httptest.NewRequest("POST", "/f9", strings.NewReader(form.Encode()))
				r.Host, r.RemoteAddr = "pc:51510", "10.0.0.3:42300"
				r.Header.Set("Origin", "http://"+r.Host)
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				handle.ServeHTTP(w, r)
			}
			results <- w.Code
		}()
	}
	select {
	case <-cb.result:
	case <-time.After(time.Second):
		t.Fatal("no callback received")
	}
	wg.Wait()
	close(results)
	success := 0
	for status := range results {
		switch status {
		case 200:
			success++
		case 409, 410:
		default:
			t.Fatalf("unexpected HTTP response %d", status)
		}
	}
	if success != 1 || len(cb.result) != 0 {
		t.Fatal("multiple accepted callbacks")
	}
}

func TestLANLoginAndEnrollment(t *testing.T) {
	s, c, v := newFixture(t, "ok")
	dir := t.TempDir()
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	for _, step := range []struct{ action, label, want string }{
		{"setup-remote", "完成 Windows 帳號登入", "login"},
		{"enroll-remote", "完成 Remote 裝置授權", "enrolled"},
	} {
		t.Run(step.action, func(t *testing.T) {
			// The production command parser rejects loopback as a LAN interface.
			// Inject a local test interface only for this synthetic browser.
			a, err := parseAuthorization(dir, "--"+step.action+"="+authID)
			requireOK(t, err)
			a.lan = &lanPage{host: "127.0.0.1", addr: netip.MustParseAddr("127.0.0.1")}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- a.run(ctx, c) }()
			var n authNotice
			for {
				if rulefs.ReadJSON(a.path+".json", 8192, &n) == nil && n.Action == step.action && n.PastePort > 0 {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("ended before notification: %v", err)
				case <-time.After(5 * time.Millisecond):
				}
			}
			host := net.JoinHostPort("127.0.0.1", strconv.Itoa(n.PastePort))
			page := "http://" + host + "/f9"
			r, err := client.Get(page)
			requireOK(t, err)
			body, err := io.ReadAll(r.Body)
			r.Body.Close()
			requireOK(t, err)
			if r.StatusCode != 200 || !strings.Contains(string(body), step.label) ||
				!strings.Contains(string(body), `method="post"`) || strings.Contains(string(body), n.URL) ||
				r.Header.Get("Content-Security-Policy") == "" || r.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("wrong form or unsafe page")
			}
			response, err := s.browserResponse(n.URL)
			requireOK(t, err)
			form := url.Values{"response": {response}}
			post, err := http.NewRequest(http.MethodPost, page, strings.NewReader(form.Encode()))
			requireOK(t, err)
			post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			post.Header.Set("Origin", "http://"+host)
			result, err := client.Do(post)
			requireOK(t, err)
			result.Body.Close()
			if result.StatusCode != 200 {
				t.Fatalf("unexpected status %d", result.StatusCode)
			}
			requireOK(t, <-done)
			if v.data.State != step.want || c.notify != nil || c.lan != nil {
				t.Fatal("wrong state after browser return")
			}
			if conn, err := net.DialTimeout("tcp", host, time.Second); err == nil {
				conn.Close()
				t.Fatal("LAN listener remained open")
			}
		})
	}
}

func TestLANClosesBothListenersOnAbort(t *testing.T) {
	for _, cause := range []string{"notify", "cancel"} {
		t.Run(cause, func(t *testing.T) {
			_, c, v := newFixture(t, "ok")
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			const local = "127.0.0.1"
			c.lan = &lanPage{host: local, addr: netip.MustParseAddr(local)}
			var direct, page string
			c.notify = func(link string, cb *callback) error {
				u, err := url.Parse(link)
				requireOK(t, err)
				redirect, err := url.Parse(u.Query().Get("redirect_uri"))
				requireOK(t, err)
				direct = redirect.Host
				page = net.JoinHostPort(local, strconv.Itoa(c.lan.port))
				deadline, _ := ctx.Deadline()
				if c.lan.port == 0 || !cb.expires.Equal(deadline) {
					t.Fatal("wrong page lifetime")
				}
				if cause == "notify" {
					return io.ErrClosedPipe
				}
				cancel()
				return nil
			}
			want := Code("remote_notification_failed")
			if cause == "cancel" {
				want = Code("remote_authorization_timeout")
			}
			if err := c.Setup(ctx); err != want || v.data != (account{}) || direct == "" || page == "" {
				t.Fatal("unexpected state after abort", err)
			}
			for _, addr := range []string{direct, page} {
				ln, err := net.Listen("tcp4", addr)
				requireOK(t, err)
				ln.Close()
			}
		})
	}
}
