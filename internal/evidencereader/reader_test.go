package evidencereader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type handler func(*http.Request) (*http.Response, error)

func (h handler) RoundTrip(req *http.Request) (*http.Response, error) { return h(req) }

func TestLeaseRejectsForeignIdentityOrLocation(t *testing.T) {
	id := "evp_" + strings.Repeat("1", 32)
	path := "/v1/evidence/runs/evr_test/readers/" + id
	body := fmt.Sprintf(`{"protocol":"windows-evidence-pull-v1","runId":"evr_test","readerId":%q,"fps":15,"endsAt":"2026-12-22T00:00:00Z","idleSeconds":30,"encoding":%q,"frame":%q}`, id, evidencepull.Encoding, path+"/frame")
	for _, bad := range []string{
		strings.Replace(body, "evr_test", "evr_other", 1),
		strings.Replace(body, `"fps":15`, `"fps":16`, 1),
		strings.Replace(body, id, "../../other", 1),
		strings.Replace(body, path, "https://example.invalid", 1),
		strings.Replace(body, "{", `{"fps":15,`, 1),
		strings.Replace(body, evidencepull.Encoding, "legacy", 1),
	} {
		r := Reader{origin: "https://127.0.0.1", transport: handler(func(req *http.Request) (*http.Response, error) {
			if req.Method != "POST" || req.Header.Get("Authorization") != "" {
				t.Fatal("unexpected outbound request")
			}
			return &http.Response{StatusCode: 201, Header: http.Header{"Location": {path}}, Body: io.NopCloser(strings.NewReader(bad))}, nil
		})}
		if err := r.open(context.Background(), "evr_test", 15); !errors.Is(err, ErrProtocol) {
			t.Fatalf("lease accepted: %v", err)
		}
	}
}

func TestBarrierIsMonotonicAndCancellationCannotWeakenIt(t *testing.T) {
	step := 0
	r := Reader{origin: "https://127.0.0.1", path: "/reader", transport: handler(func(req *http.Request) (*http.Response, error) {
		step++
		q := req.URL.Query()
		if step < 3 && (q.Get("fresh") != "1" || q.Has("after100ns")) {
			t.Fatal("unconfirmed receipt barrier discarded")
		}
		if step == 1 {
			return nil, context.Canceled
		}
		if step == 3 && q.Get("after100ns") != "500" {
			t.Fatal("applied threshold discarded")
		}
		header := http.Header{}
		header.Set("X-Evidence-After100ns", []string{"", "", "500", "0", "450", "0500"}[step])
		if step == 5 {
			header.Add("X-Evidence-After100ns", "500")
		}
		return &http.Response{StatusCode: 204, Header: header, Body: http.NoBody}, nil
	})}
	for i, want := range []error{ErrTransport, nil, ErrProtocol, ErrProtocol, ErrProtocol} {
		h, err := r.Next(context.Background(), Options{Fresh: i == 0 || i == 3, MaxAgeMS: 500})
		if !errors.Is(err, want) || (err == nil && h.After != 500) {
			t.Fatalf("step %d lost barrier %+v %v", i, h, err)
		}
	}
}

func TestNoRedirectOrPrivateDetail(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		code   string
	}{
		{302, "", ErrProtocol.Error()},
		{409, `{"error":{"code":"EVIDENCE_FRAME_STALE","message":"private detail"}}`, "EVIDENCE_FRAME_STALE"},
		{404, `{"error":{"code":"private detail"}}`, ErrProtocol.Error()},
	} {
		n := 0
		r := Reader{origin: "https://127.0.0.1", path: "/reader", transport: handler(func(req *http.Request) (*http.Response, error) {
			n++
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://example.invalid"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		_, err := r.Next(context.Background(), Options{MaxAgeMS: 500})
		if n != 1 || err == nil || err.Error() != tc.code {
			t.Fatalf("unexpected rejection %v", err)
		}
	}
}

func TestBindings(t *testing.T) {
	var a evidencepull.Header
	a.ForegroundExecutable = "First.exe"
	a.ForegroundPath = `C:\First.exe`
	a.Source = &videocapture.Source{PID: 1, Epoch: 1, RuleStatus: "unmatched", Monitor: "primary"}
	if !validBinding(evidencepull.Header{}, a) {
		t.Fatal("rejected valid initial binding")
	}
	b := a
	s := *a.Source
	b.Source = &s
	s.RuleStatus = "matched"
	s.RuleID = "First.exe"
	s.Generation = strings.Repeat("a", 64)
	if validBinding(a, b) {
		t.Fatal("rule changed inside epoch")
	}
	s.Epoch++
	if !validBinding(a, b) {
		t.Fatal("explicit Rule rebind rejected")
	}
	s.Generation = "short"
	if validBinding(a, b) {
		t.Fatal("bad generation")
	}
	s.Generation = strings.Repeat("a", 64)
	s.RuleError = "unknown"
	if validBinding(a, b) {
		t.Fatal("unresolved identity")
	}
	s.RuleError = ""
	s.PID = 0
	if validBinding(a, b) {
		t.Fatal("no PID")
	}
}

func TestInvalidProfileAndRequest(t *testing.T) {
	dir := t.TempDir()
	for _, s := range []string{`{}`, `{"dial":"127.0.0.1:1","dial":"127.0.0.1:2"}`, strings.Repeat("a", 17000)} {
		f := filepath.Join(dir, "invalid")
		if err := os.WriteFile(f, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadProfile(f); !errors.Is(err, ErrProfile) {
			t.Fatalf("accepted invalid profile: %v", err)
		}
	}
	for _, o := range []Options{{}, {WaitMS: -1, MaxAgeMS: 500}, {WaitMS: 5001, MaxAgeMS: 1}, {MaxAgeMS: 5001}} {
		if o.Valid() {
			t.Fatal("unbounded read")
		}
	}
	for _, s := range []string{"", "evr_../admin", "evr_test?wrong", "evr_test/", "other"} {
		if validLeaseRequest(s, 1) {
			t.Fatal("foreign run or path")
		}
	}
}

func TestFeedRetainsOnlyValidatedFailureID(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		ids  []string
		want string
	}{
		{[]string{id}, id}, {nil, ""}, {[]string{"private detail"}, ""}, {[]string{id, id}, ""},
	} {
		r := Reader{origin: "https://127.0.0.1", path: "/reader", transport: handler(func(*http.Request) (*http.Response, error) {
			h := http.Header{}
			for _, v := range tc.ids {
				h.Add("X-Evidence-Diagnostic-Id", v)
			}
			return &http.Response{StatusCode: 500, Header: h, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"EVIDENCE_STREAM_FAILED","message":"private detail"}}`))}, nil
		})}
		f, err := r.StartFeed(context.Background(), Options{MaxAgeMS: 500, WaitMS: 200}, func(context.Context, evidencepull.Header) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		<-f.done
		if err := f.Stop(); err == nil || err.Error() != "EVIDENCE_STREAM_FAILED" || f.Stats().DiagnosticID != tc.want {
			t.Fatal(err, f.Stats())
		}
	}
}
