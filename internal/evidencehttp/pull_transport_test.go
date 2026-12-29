package evidencehttp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"golang.org/x/net/http2"
)

// All test certificates are ephemeral. Only the fixture client CA is trusted
// by the recorder. The remote reader never receives its control token.
func pullCredentials(t *testing.T, direction, address string) (*evidencepull.Remote, *tls.Config, *tls.Config) {
	t.Helper()
	dir := t.TempDir()
	save := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	serial := int64(0)
	makeCert := func(name string, usage x509.ExtKeyUsage, ca *x509.Certificate, signer ed25519.PrivateKey) (*x509.Certificate, ed25519.PrivateKey, tls.Certificate) {
		serial++
		pub, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tmpl := &x509.Certificate{Subject: pkix.Name{CommonName: name}, SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
		if usage == x509.ExtKeyUsageServerAuth {
			tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		if usage == x509.ExtKeyUsageAny {
			tmpl.IsCA = true
			tmpl.BasicConstraintsValid = true
			tmpl.KeyUsage |= x509.KeyUsageCertSign
		}
		if ca == nil {
			ca = tmpl
			signer = private
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, pub, signer)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return cert, private, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private, Leaf: cert}
	}
	public := func(c *x509.Certificate) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	server, key, _ := makeCert("Evidence", x509.ExtKeyUsageServerAuth, nil, nil)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	ca, signer, _ := makeCert("Reader CA", x509.ExtKeyUsageAny, nil, nil)
	profile := map[string]string{
		direction:               address,
		"serverCertificateFile": save("server.pem", public(server)),
		"serverKeyFile":         save("key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"clientCAFile":          save("client-ca.pem", public(ca)),
	}
	b, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := evidencepull.LoadRemote(save("pull.json", b))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", ":2345", "0.0.0.0:2345", "[::]:2345", "[::ffff:0.0.0.0]:2345", "localhost:2345", "127.0.0.1:0", "203.0.113.10:2345", "[2001:db8::1]:2345"} {
		profile[direction] = bad
		invalid, err := json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := evidencepull.LoadRemote(save("bad.json", invalid)); err == nil {
			t.Errorf("invalid binding %q", bad)
		}
	}
	profile[direction] = address
	for k, v := range map[string]string{"serverCertificateFile": "relative.pem", "serverKeyFile": profile["clientCAFile"], "clientCAFile": profile["serverKeyFile"], "unexpected": "extra"} {
		saveOld := profile[k]
		profile[k] = v
		invalid, err := json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := evidencepull.LoadRemote(save("bad.json", invalid)); err == nil {
			t.Errorf("accepted invalid %s", k)
		}
		if saveOld == "" {
			delete(profile, k)
		} else {
			profile[k] = saveOld
		}
	}
	roots := x509.NewCertPool()
	roots.AddCert(server)
	client := func(name string) *tls.Config {
		_, _, leaf := makeCert(name, x509.ExtKeyUsageClientAuth, ca, signer)
		return &tls.Config{MinVersion: tls.VersionTLS13, ServerName: "127.0.0.1", RootCAs: roots, Certificates: []tls.Certificate{leaf}}
	}
	return remote, client("reader-1"), client("reader-2")
}

func roundTrip(t *testing.T, client *http.Client, method, url string, expected int) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != expected || res.TLS == nil || res.TLS.Version != tls.VersionTLS13 {
		res.Body.Close()
		t.Fatalf("%s %s: %s", method, req.URL.Path, res.Status)
	}
	return res
}

func checkRemotePull(t *testing.T, client *http.Client, base string, c *fakeRunControl) string {
	t.Helper()
	for _, p := range []string{"/healthz", "/v1/evidence/status", "/v1/evidence/runs", "/v1/evidence/runs/evr_test", "/v1/evidence/runs/evr_test/history", "/v1/evidence/runs/evr_test/stream?fps=5", "/v1/evidence/range"} {
		res := roundTrip(t, client, "GET", base+p, 404)
		res.Body.Close()
	}
	for _, p := range []string{"/v1/evidence/runs", "/v1/evidence/runs/evr_test/stop", "/v1/evidence/runs/evr_test/connect", "/v1/evidence/contact-sheet"} {
		res := roundTrip(t, client, "POST", base+p, 404)
		res.Body.Close()
	}
	res := roundTrip(t, client, "GET", base+"/v1/evidence/runs/evr_test/barrier", 200)
	res.Body.Close()
	res = roundTrip(t, client, "POST", base+pullRoot+"?fps=15", 201)
	var reader struct{ ReaderID, Protocol string }
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&reader); err != nil || reader.Protocol != "windows-evidence-pull-v1" {
		t.Fatal("remote handshake", err)
	}
	if res.Header.Get("Location") != pullRoot+"/"+reader.ReaderID {
		t.Fatal("reader URL")
	}
	publishNative(c, 77, 99999999, 4)
	path := base + res.Header.Get("Location")
	res = roundTrip(t, client, "GET", path+"/frame?afterSequence=76&waitMs=0", 200)
	defer res.Body.Close()
	frame, err := evidencepull.Read(res.Body, "evr_test", reader.ReaderID, nil)
	if err != nil || frame.Sequence != 77 || frame.Source.Epoch != 4 {
		t.Fatal("native pull", err)
	}
	return path
}

func TestRemotePullRequiresClientIdentity(t *testing.T) {
	s, c := newPullFixture(t)
	// The loopback bearer must never authorize use of the remote mux.
	req := httptest.NewRequest("POST", pullRoot+"?fps=15", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	s.PullHandler().ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatal("remote reader authorized without mTLS")
	}
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := socket.Addr().String()
	socket.Close()
	config, first, other := pullCredentials(t, "listen", addr)
	l, err := config.Listen()
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: s.PullHandler(), ErrorLog: log.New(io.Discard, "", 0)}
	defer server.Close()
	go server.Serve(l)
	base := "https://" + addr
	clientFor := func(cfg *tls.Config) *http.Client {
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 4 * time.Second}
		t.Cleanup(client.CloseIdleConnections)
		return client
	}
	noCert := first.Clone()
	noCert.Certificates = nil
	if res, err := clientFor(noCert).Get(base + "/v1/evidence/runs/evr_test/barrier"); err == nil {
		res.Body.Close()
		t.Fatal("accepted missing client authentication")
	}
	good := clientFor(first)
	path := checkRemotePull(t, good, base, c)
	for _, tc := range []struct{ method, suffix string }{{"GET", "/frame?waitMs=0"}, {"DELETE", ""}} {
		roundTrip(t, clientFor(other), tc.method, path+tc.suffix, 404).Body.Close()
		if w := local(s, tc.method, strings.TrimPrefix(path, base)+tc.suffix); w.Code != 404 {
			t.Fatal("loopback stole TLS lease")
		}
	}
	roundTrip(t, good, "DELETE", path, 204).Body.Close()
	if c.hub.Stats().LiveReaders != 0 {
		t.Fatal("remote detach leaked reader")
	}
}

func TestOneOutboundConnectionBoundToRun(t *testing.T) {
	s, c := newPullFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.acquisition = ctx
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	remote, cfg, _ := pullCredentials(t, "connect", ln.Addr().String())
	if _, err := remote.Listen(); err == nil {
		t.Fatal("outbound profile opened listener")
	}
	s.EnablePullConnect(remote)
	url := "/v1/evidence/runs/evr_test/connect"
	if w := local(s, "POST", url+"?address=other"); w.Code != 400 {
		t.Fatal("peer override accepted")
	}
	if w := local(s, "POST", "/v1/evidence/runs/missing/connect"); w.Code != 404 {
		t.Fatal("connected to unknown run")
	}
	connect := func() *http2.ClientConn {
		done := make(chan int, 1)
		go func() { done <- local(s, "POST", url).Code }()
		ln.SetDeadline(time.Now().Add(4 * time.Second))
		raw, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { raw.Close() })
		cfg.NextProtos = []string{"h2"}
		secure := tls.Client(raw, cfg)
		secure.SetDeadline(time.Now().Add(5 * time.Second))
		if err = secure.Handshake(); err != nil {
			t.Fatal(err)
		}
		conn, err := new(http2.Transport).NewClientConn(secure)
		if err != nil {
			t.Fatal(err)
		}
		if code := <-done; code != 200 {
			t.Fatalf("connect status %d", code)
		}
		return conn
	}
	conn := connect()
	if w := local(s, "POST", url); w.Code != 409 {
		t.Fatal("duplicate outbound connection")
	}
	client := &http.Client{Transport: conn, Timeout: 4 * time.Second}
	base := "https://127.0.0.1"
	alias := c.runs["evr_test"]
	alias.RunID = "other"
	c.runs["other"] = alias
	roundTrip(t, client, "GET", base+"/v1/evidence/runs/other/barrier", 404).Body.Close()
	checkRemotePull(t, client, base, c)
	conn.Close()
	waitPullCondition(t, func() bool { return c.hub.Stats().LiveReaders == 0 })
	conn = connect()
	client = &http.Client{Transport: conn, Timeout: 4 * time.Second}
	roundTrip(t, client, "POST", base+pullRoot+"?fps=5", 201).Body.Close()
	cancel()
	waitPullCondition(t, func() bool { return c.hub.Stats().LiveReaders == 0 && conn.State().Closed })
	if res, err := client.Get(base + "/v1/evidence/runs/evr_test/barrier"); err == nil {
		res.Body.Close()
		t.Fatal("stopped run still connected")
	}
}
