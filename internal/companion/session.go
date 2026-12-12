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

// Serve creates a single, temporary TLS identity. Only the public fingerprint
// crosses the operator's trusted bootstrap channel.
func (s *Server) Serve(ctx context.Context, addr, ready string, reverse bool) error {
	a, err := netip.ParseAddrPort(addr)
	if err != nil || !(a.Addr().IsLoopback() || a.Addr().IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a.Addr())) {
		return errors.New("expected a loopback or private IP and port")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(24 * time.Hour), IPAddresses: []net.IP{a.Addr().AsSlice()}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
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
	ln := tls.NewListener(raw, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		return err
	}
	defer ln.Close()
	pin := sha256.Sum256(der)
	data, _ := json.Marshal(Object{"address": ln.Addr().String(), "reverse": reverse, "certificateSha256": hex.EncodeToString(pin[:]), "bundleSha256": s.Digest})
	if ready != "" {
		f, e := os.OpenFile(ready, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		defer os.Remove(ready)
		_, err = f.Write(data)
		if e = f.Close(); err == nil {
			err = e
		}
	} else {
		_, err = os.Stdout.Write(append(data, '\n'))
	}
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadTimeout: 8 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	if reverse {
		srv.IdleTimeout = 6 * time.Minute
	}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	err = srv.Serve(ln)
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
