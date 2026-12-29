package evidencepull

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/qoli/WindowsAgent/internal/strictjson"
	"golang.org/x/net/http2"
	"golang.org/x/net/netutil"
)

// Remote is an optional, operator-owned read plane. One profile selects
// exactly one connection direction. No keys or addresses come from a Rule.
type Remote struct {
	outbound bool
	busy     atomic.Bool
	address  string
	tls      *tls.Config
}

func LoadRemote(path string) (*Remote, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("--pull-config requires an absolute path")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 16384 {
		return nil, errors.New("Evidence pull configuration must be a bounded regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read Evidence pull configuration: %w", err)
	}
	var fields map[string]string
	if len(data) > 16384 || strictjson.Validate(data) != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 4 {
		return nil, errors.New("invalid Evidence pull configuration")
	}
	target, outbound := fields["connect"]
	proto := "h2"
	if !outbound {
		target = fields["listen"]
		proto = "http/1.1"
	}
	addr, err := netip.ParseAddrPort(target)
	ip := addr.Addr().Unmap()
	if err != nil || addr.Port() == 0 || ip.Zone() != "" || !(ip.IsPrivate() || ip.IsLoopback() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) {
		return nil, errors.New("Evidence pull requires an explicit private or loopback IP and port")
	}
	for _, name := range []string{"serverCertificateFile", "serverKeyFile", "clientCAFile"} {
		if !filepath.IsAbs(fields[name]) {
			return nil, fmt.Errorf("%s requires an absolute path", name)
		}
	}
	cert, err := tls.LoadX509KeyPair(fields["serverCertificateFile"], fields["serverKeyFile"])
	if err != nil {
		return nil, fmt.Errorf("load Evidence pull server key pair: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	now := time.Now()
	if err != nil || now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) || len(leaf.DNSNames)+len(leaf.IPAddresses) == 0 {
		return nil, errors.New("Evidence pull server certificate requires a valid lifetime and subject alternative name")
	}
	pem, err := os.ReadFile(fields["clientCAFile"])
	clients := x509.NewCertPool()
	if err != nil || !clients.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid Evidence pull client CA file")
	}
	return &Remote{address: addr.String(), outbound: outbound, tls: &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients, NextProtos: []string{proto},
	}}, nil
}

func (p *Remote) Outbound() bool { return p.outbound }

func (p *Remote) Listen() (net.Listener, error) {
	if p.outbound {
		return nil, errors.New("outbound pull cannot listen")
	}
	listener, err := net.Listen("tcp", p.address)
	if err != nil {
		return nil, fmt.Errorf("listen for Evidence pull: %w", err)
	}
	return tls.NewListener(netutil.LimitListener(listener, 16), p.tls), nil
}

var ErrConnected = errors.New("Evidence pull connection already active")

type connectionKey struct{}

// ConnectionDone is non-nil only for a one-shot outbound connection.
// Ordinary HTTPS readers can use a new connection during their lease.
func ConnectionDone(ctx context.Context) <-chan struct{} {
	done, _ := ctx.Value(connectionKey{}).(<-chan struct{})
	return done
}

// Connect opens exactly one socket to the configured reader. Windows still
// serves the same authenticated, read-only HTTP requests. The caller owns the
// handshake, the acquisition lifetime owns the established connection.
func (p *Remote) Connect(ctx, acquisition context.Context, handler http.Handler) error {
	if !p.outbound {
		return errors.New("pull listener cannot dial")
	}
	if acquisition.Err() != nil {
		return errors.New("Evidence acquisition has ended")
	}
	if !p.busy.CompareAndSwap(false, true) {
		return ErrConnected
	}
	setup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(acquisition, cancel)
	defer stop()
	conn, err := new(net.Dialer).DialContext(setup, "tcp", p.address)
	if err != nil {
		p.busy.Store(false)
		return errors.New("Evidence pull connection failed")
	}
	secure := tls.Server(conn, p.tls)
	if err := secure.HandshakeContext(setup); err != nil || secure.ConnectionState().NegotiatedProtocol != "h2" || acquisition.Err() != nil || setup.Err() != nil {
		conn.Close()
		p.busy.Store(false)
		return errors.New("Evidence pull TLS negotiation failed or run ended")
	}
	go func() {
		defer p.busy.Store(false)
		defer conn.Close()
		done := make(chan struct{})
		defer close(done)
		lifetime := context.WithValue(acquisition, connectionKey{}, (<-chan struct{})(done))
		stop := context.AfterFunc(acquisition, func() { conn.Close() })
		defer stop()
		server := http2.Server{MaxConcurrentStreams: 8, IdleTimeout: 30 * time.Second, WriteByteTimeout: 5 * time.Second}
		server.ServeConn(secure, &http2.ServeConnOpts{Context: lifetime, Handler: handler, BaseConfig: &http.Server{MaxHeaderBytes: 16 << 10, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 12 * time.Second}})
	}()
	return nil
}
