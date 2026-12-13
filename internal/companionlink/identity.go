// Package companionlink connects the trusted LAN entry point to one local
// Companion. Only Companion terminates TLS or processes Skill requests.
package companionlink

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

const serverName = "companion.windowsagent.invalid"

func identity(data string) string { return filepath.Join(data, "companion", "identity") }

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Initialize creates a new installation identity exactly once. Missing,
// damaged and expired material must never silently rotate during startup.
func Initialize(data string) error {
	if !filepath.IsAbs(data) {
		return errors.New("absolute data directory required")
	}
	dir := identity(data)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	cert := &x509.Certificate{
		SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(10, 0, 0),
		DNSNames: []string{serverName}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	if err = os.WriteFile(filepath.Join(dir, "server.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "server.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		return err
	}
	ok = true
	return nil
}

// PublicIdentity is the only part read by the Agent.
func PublicIdentity(data string) (string, error) {
	b, err := os.ReadFile(filepath.Join(identity(data), "server.crt"))
	if err != nil {
		return "", err
	}
	block, rest := pem.Decode(b)
	if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 {
		return "", errors.New("invalid Companion public certificate")
	}
	if _, err = verifiedLeaf(block.Bytes); err != nil {
		return "", err
	}
	return digest(block.Bytes), nil
}

func verifiedLeaf(raw []byte) (*x509.Certificate, error) {
	leaf, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: serverName}); err != nil {
		return nil, fmt.Errorf("verify Companion certificate: %w", err)
	}
	return leaf, nil
}

func loadIdentity(data string) (tls.Certificate, error) {
	dir := identity(data)
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"))
	if err != nil {
		return tls.Certificate{}, err
	}
	cert.Leaf, err = verifiedLeaf(cert.Certificate[0])
	return cert, err
}
