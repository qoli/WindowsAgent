package companion

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"time"
)

func privateAddress(addr string) (netip.AddrPort, error) {
	a, err := netip.ParseAddrPort(addr)
	if err != nil || !(a.Addr().IsLoopback() || a.Addr().IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a.Addr())) {
		return a, errors.New("expected a loopback or private IP and port")
	}

	return a, nil
}

func sessionTLS(a netip.AddrPort, lifetime time.Duration) (*tls.Config, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(lifetime), IPAddresses: []net.IP{a.Addr().AsSlice()}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return nil, "", err
	}

	pin := sha256.Sum256(der)
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	return cfg, hex.EncodeToString(pin[:]), nil
}

func publish(ready string, metadata Object) (func(), error) {
	data, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	if ready == "" {
		_, err = os.Stdout.Write(append(data, '\n'))
		return func() {}, err
	}
	f, err := os.OpenFile(ready, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	cleanup := func() { os.Remove(ready) }
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

// Serve creates a single, temporary TLS identity.
func (s *Server) Serve(ctx context.Context, addr, ready string, reverse bool) error {
	a, err := privateAddress(addr)
	if err != nil {
		return err
	}
	cfg, pin, err := sessionTLS(a, 24*time.Hour)
	if err != nil {
		return err
	}
	var raw net.Listener
	if reverse {
		d := net.Dialer{Timeout: 12 * time.Second}
		conn, e := d.DialContext(ctx, "tcp", addr)
		if e != nil {
			return e
		}
		raw = &singleConn{Conn: conn, done: make(chan struct{})}
	} else {
		raw, err = net.Listen("tcp", addr)
	}
	if err != nil {
		return err
	}

	defer raw.Close()
	cleanup, err := publish(ready, Object{"address": raw.Addr().String(), "reverse": reverse, "certificateSha256": pin, "bundleSha256": s.Digest})
	if err != nil {
		return err
	}
	defer cleanup()
	return s.serve(ctx, raw, cfg, reverse)
}

func (s *Server) serve(ctx context.Context, raw net.Listener, cfg *tls.Config, reverse bool) error {
	ln := tls.NewListener(raw, cfg)
	srv := &http.Server{Handler: s, ReadTimeout: 8 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	if reverse {
		srv.IdleTimeout = 6 * time.Minute
	}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// singleConn serves one outbound TCP connection with the same server-side TLS
// and HTTP authorization. Disconnect ends the session without reconnecting.
type singleConn struct {
	net.Conn
	accepted bool
	done     chan struct{}
	once     sync.Once
}

func (s *singleConn) Addr() net.Addr { return s.LocalAddr() }
func (s *singleConn) Accept() (net.Conn, error) {
	if !s.accepted {
		s.accepted = true
		return s, nil
	}
	<-s.done
	return nil, net.ErrClosed
}
func (s *singleConn) Close() error {
	s.once.Do(func() { close(s.done); s.Conn.Close() })
	return nil
}
