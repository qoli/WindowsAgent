package companionlink

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/poe2profile"
)

// This is the loopback entry point for the Python integration tests. Only
// the test binary exposes the fixture. The real service runs separately.
func TestClientFixture(t *testing.T) {
	data := os.Getenv("WINDOWSAGENT_COMPANION_TEST_DATA")
	if data == "" {
		t.Skip("started by tools/companion tests")
	}
	s := httptest.NewServer(Attach(data, http.NotFoundHandler()))
	defer s.Close()
	fmt.Println(s.URL)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestIdentityOnlyChangesAtInstallation(t *testing.T) {
	data := t.TempDir()
	if err := Initialize(data); err != nil {
		t.Fatal(err)
	}
	before, err := PublicIdentity(data)
	if err != nil || len(before) != 64 {
		t.Fatal(err)
	}
	if err := Initialize(data); !errors.Is(err, os.ErrExist) {
		t.Fatal("renewed existing identity")
	}
	if err := os.Remove(filepath.Join(identity(data), "server.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIdentity(data); err == nil {
		t.Fatal("accepted missing key")
	}
	if after, err := PublicIdentity(data); err != nil || before != after {
		t.Fatal("rotated identity")
	}
}

func TestUpgradeBoundary(t *testing.T) {
	h := Attach(t.TempDir(), http.NotFoundHandler())
	for _, test := range []struct {
		peer, method, path string
		upgrade            bool
		status             int
	}{
		{"203.0.113.1:1234", "GET", upgradePath, true, 403},
		{"127.0.0.1:1234", "POST", upgradePath, true, 400},
		{"127.0.0.1:1234", "GET", upgradePath + "?port=9000", true, 400},
		{"127.0.0.1:1234", "GET", upgradePath, false, 400},
		{"127.0.0.1:1234", "GET", upgradePath, true, 503},
		{"127.0.0.1:1234", "GET", "/v1/skills", false, 404},
	} {
		req := httptest.NewRequest(test.method, test.path, nil)
		req.RemoteAddr = test.peer
		if test.upgrade {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", protocol)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != test.status {
			t.Errorf("%v: got %d", test, w.Code)
		}
	}
	if err := Serve(context.Background(), t.TempDir(), "0.0.0.0:8796", nil, ""); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatal(err)
	}
}

func TestPrivateCatalogAfterRestart(t *testing.T) {
	// Keep the socket path below the Unix sockaddr limit on macOS.
	data, err := os.MkdirTemp("", "comp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(data)
	if err := Initialize(data); err != nil {
		t.Fatal(err)
	}
	public, err := PublicIdentity(data)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := loadIdentity(data)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(pair.Leaf)
	s := httptest.NewServer(Attach(data, http.NotFoundHandler()))
	defer s.Close()
	addr := s.Listener.Addr().String()
	for i := 0; i < 2; i++ {
		skills, err := poe2profile.New()
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		health := ln.Addr().String()
		ln.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- Serve(ctx, data, health, skills, skills.Digest) }()
		hc := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
		for {
			select {
			case err := <-done:
				t.Fatalf("server: %v", err)
			default:
			}
			r, err := hc.Get("http://" + health + "/healthz")
			if err == nil {
				b, _ := io.ReadAll(r.Body)
				r.Body.Close()
				if r.StatusCode != 200 || string(b) != `{"status":"ok"}` {
					t.Fatalf("probe: %s", b)
				}
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err := probe(ctx, data, roots, "incorrect"); err == nil {
			t.Fatal("unreviewed digest accepted")
		}
		res, err := hc.Get("http://" + health + "/v1/skills")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatal("exposed Skill through health port")
		}
		for _, tc := range []struct {
			method, path string
			status       int
			want         string
		}{
			{"GET", "/v1/skills", 200, "poe2.skill-links"},
			{"POST", "/v1/account/status", 200, `"accessValid":false`},
			{"POST", "/v1/skills/poe2.profile/versions/1.0.0/operations/list-characters", 401, "ACCOUNT_AUTH_REQUIRED"},
		} {
			c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			c.SetDeadline(time.Now().Add(4 * time.Second))
			fmt.Fprintf(c, "GET /v1/companion HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", protocol)
			up, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				t.Fatal(err)
			}
			up.Body.Close()
			if up.StatusCode != 101 || up.Header.Get("Companion-Certificate-SHA256") != public {
				t.Fatal("wrong upgrade or identity", up.StatusCode)
			}
			tlsConn := tls.Client(c, &tls.Config{RootCAs: roots, ServerName: serverName, MinVersion: tls.VersionTLS13})
			if err = tlsConn.HandshakeContext(ctx); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(tlsConn, "%s %s HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}", tc.method, tc.path)
			resp, err := http.ReadResponse(bufio.NewReader(tlsConn), nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			c.Close()
			if err != nil || resp.StatusCode != tc.status || !strings.Contains(string(body), tc.want) {
				t.Fatalf("%s: http=%d err=%v", tc.path, resp.StatusCode, err)
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
