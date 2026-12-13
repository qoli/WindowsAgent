package companionlink

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"time"
)

// Serve terminates TLS inside the Companion process. The health listener
// exposes no Skill or account endpoint, and works without Capture or GGG.
func Serve(ctx context.Context, data, health string, handler http.Handler, catalogDigest string) error {
	if !filepath.IsAbs(data) {
		return errors.New("absolute data directory required")
	}
	addr, err := netip.ParseAddrPort(health)
	if err != nil || addr.Addr() != netip.MustParseAddr("127.0.0.1") {
		return errors.New("Companion health requires 127.0.0.1 and port")
	}
	pair, err := loadIdentity(data)
	if err != nil {
		return err
	}
	private, err := listenPrivate(data)
	if err != nil {
		return err
	}
	defer private.Close()
	ln, err := net.Listen("tcp4", health)
	if err != nil {
		return err
	}
	defer ln.Close()
	roots := x509.NewCertPool()
	roots.AddCert(pair.Leaf)
	check := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" || r.RequestURI != "/healthz" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := probe(r.Context(), data, roots, catalogDigest); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"status":"unavailable"}`)
			return
		}
		io.WriteString(w, `{"status":"ok"}`)
	})
	service := &http.Server{Handler: handler, ReadTimeout: 8 * time.Second, WriteTimeout: 35 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	service.SetKeepAlivesEnabled(false)
	monitor := &http.Server{Handler: check, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	results := make(chan error, 2)
	go func() {
		results <- service.Serve(tls.NewListener(private, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}))
	}()
	go func() { results <- monitor.Serve(ln) }()
	remaining := 2
	select {
	case <-ctx.Done():
	case err = <-results:
		remaining--
	}
	monitor.Close()
	service.Close()
	for ; remaining > 0; remaining-- {
		<-results
	}
	return err
}

// Exercise the same TLS listener and immutable catalog used by a real client.
// No foreground observation, login, upstream request or account state is used.
func probe(parent context.Context, data string, roots *x509.CertPool, want string) error {
	ctx, cancel := context.WithTimeout(parent, 1200*time.Millisecond)
	defer cancel()
	conn, err := dialPrivate(ctx, data)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	client := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: serverName, MinVersion: tls.VersionTLS13})
	if err = client.HandshakeContext(ctx); err != nil {
		return err
	}
	if _, err = io.WriteString(client, "GET /v1/skills HTTP/1.1\r\nHost: "+serverName+"\r\nConnection: close\r\n\r\n"); err != nil {
		return err
	}
	response, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK || digest(body) != want {
		return fmt.Errorf("Companion catalog unavailable (status %d)", response.StatusCode)
	}
	return nil
}
