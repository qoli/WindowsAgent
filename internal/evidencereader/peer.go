package evidencereader

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/qoli/WindowsAgent/internal/strictjson"
	"golang.org/x/net/http2"
)

var ErrProfile = errors.New("EVIDENCE_READER_PROFILE_INVALID")

// A Peer has exactly one TCP direction. In both directions Windows is
// the authenticated TLS server and the Harness is the TLS client.
type Peer struct {
	addr   string
	accept bool
	tls    *tls.Config
}

func LoadProfile(path string) (*Peer, error) {
	if !filepath.IsAbs(path) {
		return nil, ErrProfile
	}
	s, err := os.Stat(path)
	if err != nil || !s.Mode().IsRegular() || s.Size() < 1 || s.Size() > 16384 {
		return nil, ErrProfile
	}
	data, err := os.ReadFile(path)
	var cfg map[string]string
	if err != nil || len(data) > 16384 || strictjson.Validate(data) != nil || json.Unmarshal(data, &cfg) != nil || len(cfg) != 5 {
		return nil, ErrProfile
	}
	_, accept := cfg["accept"]
	address := cfg["dial"]
	if accept {
		address = cfg["accept"]
	}
	for _, k := range []string{"clientCertificateFile", "clientKeyFile", "serverCAFile"} {
		if !filepath.IsAbs(cfg[k]) {
			return nil, ErrProfile
		}
	}
	cert, err := tls.LoadX509KeyPair(cfg["clientCertificateFile"], cfg["clientKeyFile"])
	if err != nil {
		return nil, ErrProfile
	}
	pem, err := os.ReadFile(cfg["serverCAFile"])
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, ErrProfile
	}
	return NewPeer(address, accept, cfg["serverName"], roots, cert)
}

func NewPeer(address string, accept bool, serverName string, roots *x509.CertPool, cert tls.Certificate) (*Peer, error) {
	addr, err := netip.ParseAddrPort(address)
	ip := addr.Addr().Unmap()
	if err != nil || addr.Port() == 0 || ip.Zone() != "" || !(ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) ||
		serverName == "" || roots == nil || len(cert.Certificate) == 0 || cert.PrivateKey == nil {
		return nil, ErrProfile
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	now := time.Now()
	if err != nil || now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, ErrProfile
	}
	proto := "http/1.1"
	if accept {
		proto = "h2"
	}
	return &Peer{addr: addr.String(), accept: accept, tls: &tls.Config{
		MinVersion: tls.VersionTLS13, ServerName: serverName, RootCAs: roots, Certificates: []tls.Certificate{cert}, NextProtos: []string{proto},
	}}, nil
}

// Attach never starts a recording or initiates an owner-side connect.
// Listening reports when the owner may make its one explicit connect.
func (p *Peer) Attach(ctx context.Context, run string, fps int, listening func()) (*Reader, error) {
	if !validLeaseRequest(run, fps) {
		return nil, ErrRequest
	}
	r := &Reader{origin: "https://" + p.addr}
	if p.accept {
		conn, err := p.reverse(ctx, listening)
		if err != nil {
			return nil, err
		}
		r.transport = conn
		r.release = func() { _ = conn.Close() }
	} else {
		t := &http.Transport{TLSClientConfig: p.tls, DisableCompression: true, MaxConnsPerHost: 1, MaxResponseHeaderBytes: 16384, TLSHandshakeTimeout: 5 * time.Second}
		r.transport = t
		r.release = t.CloseIdleConnections
	}
	if err := r.open(ctx, run, fps); err != nil {
		if r.path != "" {
			release, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = r.Close(release)
		} else {
			r.release()
		}
		return nil, err
	}
	return r, nil
}

func (p *Peer) reverse(ctx context.Context, listening func()) (*http2.ClientConn, error) {
	l, err := new(net.ListenConfig).Listen(ctx, "tcp", p.addr)
	if err != nil {
		return nil, ErrTransport
	}
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	if listening != nil {
		listening()
	}
	raw, err := l.Accept()
	stop()
	_ = l.Close()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrTransport
	}
	setup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	t := tls.Client(raw, p.tls)
	if t.HandshakeContext(setup) != nil || t.ConnectionState().NegotiatedProtocol != "h2" {
		raw.Close()
		return nil, ErrTransport
	}
	transport := &http2.Transport{DisableCompression: true, MaxHeaderListSize: 16384}
	stop = context.AfterFunc(setup, func() { _ = raw.Close() })
	c, err := transport.NewClientConn(t)
	if !stop() || err != nil {
		raw.Close()
		return nil, ErrTransport
	}
	return c, nil
}
