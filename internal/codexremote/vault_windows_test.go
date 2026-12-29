//go:build windows && amd64

package codexremote

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Exercise the production per-user provider with only a fresh random test key.
// Never open an installed controller or touch a Desktop account.
func TestNativeControllerVault(t *testing.T) {
	v := windowsVault{filepath.Join(t.TempDir(), "controller.dpapi")}
	id := NewID()
	k, err := v.key(id, true)
	requireOK(t, err)
	defer func() {
		if status, _, _ := windows.NewLazySystemDLL("ncrypt.dll").NewProc("NCryptDeleteKey").Call(k.(*cngKey).handle, 0); status != 0 {
			k.close()
			t.Errorf("delete own test key: 0x%x", status)
		}
	}()
	pub, err := x509.ParsePKIXPublicKey(k.public())
	requireOK(t, err)
	reopened, err := v.key(id, false)
	requireOK(t, err)
	defer reopened.close()
	sum := sha256.Sum256([]byte("WindowsAgent F9 native fixture"))
	der, err := reopened.sign(sum)
	requireOK(t, err)
	if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), sum[:], der) {
		t.Fatal("signature mismatch")
	}
	a := account{Version: 3, State: "login", Workspace: "test", User: "fixture", KeyID: id, Identity: device{key: k, keyID: id}.identity(), Refresh: randomToken(48)}
	requireOK(t, v.write(a))
	data, err := os.ReadFile(v.path)
	requireOK(t, err)
	if bytes.Contains(data, []byte(a.Refresh)) || bytes.Contains(data, []byte(id)) {
		t.Fatal("unprotected state")
	}
	got, err := v.read()
	requireOK(t, err)
	if got != a {
		t.Fatal("mismatched account")
	}
	if _, err := protect([]byte("invalid"), false); err == nil {
		t.Fatal("accepted malformed blob")
	}
}

// Repeat the entire synthetic relay exchange with real per-user Windows
// storage, including reopening the encrypted profile in a new controller.
func TestWindowsVaultWithLoopbackDesktop(t *testing.T) {
	ctx := context.Background()
	s, c, _ := newFixture(t, "ok")
	v := windowsVault{filepath.Join(t.TempDir(), "controller.dpapi")}
	c.vault = v
	requireOK(t, c.Setup(ctx))
	keyID := c.state.KeyID
	t.Cleanup(func() {
		k, err := v.key(keyID, false)
		requireOK(t, err)
		if status, _, _ := ncrypt.NewProc("NCryptDeleteKey").Call(k.(*cngKey).handle, 0); status != 0 {
			k.close()
			t.Errorf("delete own test key: 0x%x", status)
		}
	})
	requireOK(t, c.Enroll(ctx))
	requireOK(t, c.Pair(ctx, "TEST-CODE"))
	requireOK(t, c.Bind(ctx, s.binding()))
	c.Close()
	reopened, err := newController(v, nil)
	requireOK(t, err)
	defer reopened.Close()
	reopened.issuer, reopened.origin, reopened.http = c.issuer, c.origin, c.http
	if reopened.Binding() != s.binding() || reopened.state.KeyID != keyID {
		t.Fatal("lost device binding on restart")
	}
	client, err := reopened.Connect(ctx)
	requireOK(t, err)
	defer client.Close()
	for _, expected := range []string{"", s.turn} {
		turn, err := client.Plan(ctx)
		requireOK(t, err)
		if turn != expected {
			t.Fatal("unexpected active turn")
		}
		messageID := NewID()
		text := "[F9 native] 測試\nC:\\Screens\\fixture.jpg"
		tid, err := client.Submit(ctx, turn, messageID, text)
		requireOK(t, err)
		items, err := client.Items(ctx, tid)
		requireOK(t, err)
		if tid != s.turn || len(items) != 2 || items[0].ClientID != messageID || items[0].Text != text {
			t.Fatal("native controller delivery mismatch")
		}
	}
}
