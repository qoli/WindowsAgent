package companion

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResidentReusesPinAndStopsWhileIdle(t *testing.T) {
	receiver, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	secret := strings.Repeat("b", 64)
	server, err := New(Skill{Metadata: Metadata{ID: "example", Version: "1.0"}}, sha256.Sum256([]byte(secret)), nil)
	if err != nil {
		t.Fatal(err)
	}
	wake := make(chan struct{}, 1)
	pin := make(chan string, 1)
	done := make(chan error, 1)
	path := filepath.Join(t.TempDir(), "ready.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- server.resident(ctx, receiver.Addr().String(), path, func(fingerprint string) (<-chan struct{}, error) {
			pin <- fingerprint
			return wake, nil
		})
	}()
	var expected string
	select {
	case expected = <-pin:
	case <-time.After(3 * time.Second):
		t.Fatal("not ready")
	}
	for i := 0; i < 2; i++ {
		wake <- struct{}{}
		receiver.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
		conn, err := receiver.Accept()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		var meta Object
		if err != nil || json.Unmarshal(data, &meta) != nil || meta["certificateSha256"] != expected || meta["resident"] != true || strings.Contains(string(data), secret) {
			t.Fatal("invalid public metadata")
		}
		tc := tls.Client(conn, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}) // Check the exact leaf below.
		tc.SetDeadline(time.Now().Add(3 * time.Second))
		if err := tc.Handshake(); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(tc.ConnectionState().PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != expected {
			t.Fatal("TLS identity changed")
		}
		tr := &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return tc, nil }, DisableKeepAlives: true}
		req, _ := http.NewRequest("GET", "https://test.invalid/v1/skills", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		r, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		tc.Close()
		if r.StatusCode != 200 {
			t.Fatal(r.StatusCode)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stop blocked")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale readiness")
	}
}

func TestResidentRejectsUnsafeReceiver(t *testing.T) {
	for _, a := range []string{"0.0.0.0:3300", "192.0.2.1:8787", "127.0.0.1:80", "127.0.0.1:0"} {
		if err := new(Server).resident(context.Background(), a, "", nil); err == nil {
			t.Fatal(a)
		}
	}
}
