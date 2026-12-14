package bootstrap

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

const Lifetime = 10 * time.Minute

type Ticket struct {
	Address string `json:"address"`
	Pin     string `json:"pin"`
	Expires int64  `json:"expires"`
}

func (t Ticket) Validate(now time.Time) error {
	addr, err := netip.ParseAddrPort(t.Address)
	if err != nil || !addr.Addr().Is4() || !addr.Addr().IsPrivate() || addr.Port() < 1024 || !ruleinventory.ValidHash(t.Pin) {
		return errors.New("expected a private IPv4 setup endpoint and certificate SHA-256")
	}
	if t.Expires <= now.Unix() || t.Expires > now.Add(Lifetime+time.Minute).Unix() {
		return errors.New("invalid or expired pairing window")
	}
	return nil
}

type Session struct {
	Ticket   Ticket
	listener net.Listener
	cert     tls.Certificate
}

func Open(ip netip.Addr) (*Session, error) {
	if !ip.Is4() || !ip.IsPrivate() {
		return nil, errors.New("choose one private LAN IPv4 address")
	}
	return listen(ip, Lifetime)
}

func listen(ip netip.Addr, duration time.Duration) (*Session, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(duration), IPAddresses: []net.IP{ip.AsSlice()}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	ln, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		return nil, err
	}
	if err = ln.SetDeadline(tmpl.NotAfter); err != nil {
		ln.Close()
		return nil, err
	}
	return &Session{Ticket: Ticket{Address: ln.Addr().String(), Pin: ruleinventory.Hash(der), Expires: tmpl.NotAfter.Unix()}, listener: ln, cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}}, nil
}

func (s *Session) Close() { s.listener.Close() }

type Receipt struct {
	State   string `json:"state"`
	Digest  string `json:"digest"`
	Version string `json:"version"`
}

type Approval func(context.Context, Offer) (string, error)
type Apply func(context.Context, string, Offer) error

// Serve accepts at most one connection. A rejected offer consumes the session.
// accepted withdraws the advertisement as soon as the socket is claimed.
func (s *Session) Serve(ctx context.Context, root string, accepted func(), approve Approval, apply Apply) error {
	defer s.Close()
	stop := context.AfterFunc(ctx, s.Close)
	defer stop()
	conn, err := s.listener.Accept()
	if err != nil {
		return fmt.Errorf("setup session closed or expired: %w", err)
	}
	s.Close()
	defer conn.Close()
	if accepted != nil {
		accepted()
	}
	secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS13, SessionTicketsDisabled: true})
	defer secure.Close()
	return serve(ctx, secure, time.Unix(s.Ticket.Expires, 0), root, approve, apply)
}

func serve(ctx context.Context, conn *tls.Conn, expiry time.Time, root string, approve Approval, apply Apply) error {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetDeadline(minTime(expiry, time.Now().Add(15*time.Second))); err != nil {
		return err
	}
	raw, err := readFrame(conn)
	if err != nil {
		return err
	}
	offer, err := parseOffer(raw)
	if err != nil {
		return err
	}
	code, err := pairCode(conn, raw)
	if err != nil {
		return err
	}
	receipt := Receipt{State: "denied", Digest: offer.Digest(), Version: offer.Catalog.Version}
	if err = conn.SetDeadline(expiry); err != nil {
		return err
	}
	approvalCtx, cancel := context.WithDeadline(ctx, minTime(expiry, time.Now().Add(3*time.Minute)))
	defer cancel()
	supplied, err := approve(approvalCtx, offer)
	if err != nil || approvalCtx.Err() != nil || code != supplied {
		_ = sendFrame(conn, receipt)
		return errors.New("local approval denied, expired or incorrect")
	}
	cancel()
	if err = ruleinventory.Directory(root); err != nil {
		return err
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return err
	}
	stage := filepath.Join(root, hex.EncodeToString(id))
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	receipt.State = "approved"
	if err = sendFrame(conn, receipt); err != nil {
		return err
	}
	if err = receive(conn, stage, offer); err != nil {
		receipt.State = "rejected"
		_ = sendFrame(conn, receipt)
		return err
	}
	if ctx.Err() != nil || !time.Now().Before(expiry) {
		return errors.New("pairing window closed before setup")
	}
	// The listener is gone. Once committed, only the trusted local installer
	// decides completion or rollback, including when the client disappears.
	if err = conn.SetDeadline(time.Now().Add(15 * time.Minute)); err != nil {
		return err
	}
	installCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 14*time.Minute)
	defer finish()
	err = apply(installCtx, stage, offer)
	receipt.State = "installed"
	if err != nil {
		receipt.State = "failed"
	}
	return errors.Join(err, sendFrame(conn, receipt))
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func pairCode(c *tls.Conn, raw []byte) (string, error) {
	state := c.ConnectionState()
	digest := sha256.Sum256(raw)
	proof, err := state.ExportKeyingMaterial("EXPORTER-WindowsAgent-setup", digest[:], 6)
	return hex.EncodeToString(proof), err
}

func sendFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxOffer {
		return errors.New("oversized setup message")
	}
	if err = binary.Write(w, binary.BigEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if n == 0 || n > maxOffer {
		return nil, errors.New("invalid setup frame length")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func Submit(ctx context.Context, t Ticket, dir, operation string, enableSFTP bool, show func(string)) (Receipt, error) {
	if err := t.Validate(time.Now()); err != nil {
		return Receipt{}, err
	}
	c, err := Verify(dir)
	if err != nil {
		return Receipt{}, err
	}
	offer := Offer{Protocol: Protocol, Operation: operation, EnableSFTP: enableSFTP, Catalog: c}
	if err = offer.Validate(); err != nil {
		return Receipt{}, err
	}
	return submit(ctx, t, dir, offer, show)
}

func submit(ctx context.Context, t Ticket, dir string, o Offer, show func(string)) (Receipt, error) {
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: &tls.Config{
		MinVersion: tls.VersionTLS13,
		// One ephemeral certificate, authenticated by its exact out-of-band pin.
		// There is no CA or hostname for this one-shot LAN connection.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) != 1 || ruleinventory.Hash(cs.PeerCertificates[0].Raw) != t.Pin {
				return errors.New("setup certificate pin mismatch")
			}
			cert := cs.PeerCertificates[0]
			if time.Now().After(cert.NotAfter) || time.Now().Before(cert.NotBefore) {
				return errors.New("expired setup certificate")
			}
			host, _, err := net.SplitHostPort(t.Address)
			if err != nil {
				return err
			}
			return cert.VerifyHostname(host)
		},
	}}
	rawConn, err := d.DialContext(ctx, "tcp4", t.Address)
	if err != nil {
		return Receipt{}, err
	}
	conn := rawConn.(*tls.Conn)
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err = conn.SetDeadline(time.Unix(t.Expires, 0)); err != nil {
		return Receipt{}, err
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return Receipt{}, err
	}
	code, err := pairCode(conn, raw)
	if err != nil {
		return Receipt{}, err
	}
	if err = sendFrame(conn, o); err != nil {
		return Receipt{}, err
	}
	show(code)
	read := func(want string) (Receipt, error) {
		var receipt Receipt
		data, err := readFrame(conn)
		if err != nil {
			return receipt, err
		}
		if err = rulefs.DecodeJSON(data, &receipt); err != nil {
			return Receipt{}, err
		}
		if receipt.Digest != o.Digest() || receipt.Version != o.Catalog.Version {
			return Receipt{}, errors.New("setup receipt identity mismatch")
		}
		if receipt.State != want {
			return Receipt{}, errors.New("PC did not confirm " + want)
		}
		return receipt, nil
	}
	if _, err = read("approved"); err != nil {
		return Receipt{}, err
	}
	for _, a := range o.Catalog.Artifacts {
		f, err := os.Open(filepath.Join(dir, a.Name))
		if err != nil {
			return Receipt{}, err
		}
		_, err = io.CopyN(conn, f, a.Bytes)
		if err = errors.Join(err, f.Close()); err != nil {
			return Receipt{}, err
		}
	}
	digest := sha256.Sum256(raw)
	if _, err = conn.Write(digest[:]); err == nil {
		err = conn.CloseWrite()
	}
	if err == nil {
		err = conn.SetDeadline(time.Now().Add(15 * time.Minute))
	}
	var receipt Receipt
	if err == nil {
		receipt, err = read("installed")
	}
	if err != nil {
		return Receipt{}, fmt.Errorf("installation unconfirmed for %s, inspect the PC before resubmitting: %w", o.Digest(), err)
	}
	return receipt, nil
}
