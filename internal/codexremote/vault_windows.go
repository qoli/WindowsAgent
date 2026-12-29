//go:build windows && amd64

package codexremote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"golang.org/x/sys/windows"
)

type windowsVault struct{ path string }

// Open never launches a browser. Only a Harness authorization request can
// provide a notification channel for account login or device enrollment.
func Open(dir string) (*Controller, error) {
	return newController(windowsVault{filepath.Join(dir, "controller.dpapi")}, nil)
}

// DPAPI is scoped to the signed-in user (never LOCAL_MACHINE). Persist only
// its ciphertext, with the same atomic replacement as the snapshot journal.
func protect(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 128<<10 {
		return nil, Code("invalid_remote_profile")
	}
	src := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var dst windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, Code("remote_vault_unavailable")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	b := unsafe.Slice(dst.Data, int(dst.Size))
	defer clear(b)
	return append([]byte(nil), b...), nil
}
func (v windowsVault) read() (account, error) {
	var blob []byte
	if err := rulefs.ReadJSON(v.path, 192<<10, &blob); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return account{}, nil
		}
		return account{}, Code("remote_vault_unavailable")
	}
	b, err := protect(blob, false)
	if err != nil {
		return account{}, err
	}
	defer clear(b)
	var a account
	if rulefs.DecodeJSON(b, &a) != nil || a.Version != 3 {
		return account{}, Code("invalid_remote_profile")
	}
	return a, a.validate()
}
func (v windowsVault) write(a account) error {
	b, err := json.Marshal(a)
	if err != nil {
		return Code("invalid_remote_profile")
	}
	defer clear(b)
	blob, err := protect(b, true)
	if err != nil {
		return err
	}
	if rulefs.WriteJSON(v.path, blob) != nil {
		return Code("remote_vault_write_failed")
	}
	return nil
}

var (
	ncrypt       = windows.NewLazySystemDLL("ncrypt.dll")
	openProvider = ncrypt.NewProc("NCryptOpenStorageProvider")
	openKey      = ncrypt.NewProc("NCryptOpenKey")
	createKey    = ncrypt.NewProc("NCryptCreatePersistedKey")
	setProperty  = ncrypt.NewProc("NCryptSetProperty")
	getProperty  = ncrypt.NewProc("NCryptGetProperty")
	finalizeKey  = ncrypt.NewProc("NCryptFinalizeKey")
	exportKey    = ncrypt.NewProc("NCryptExportKey")
	signHash     = ncrypt.NewProc("NCryptSignHash")
	freeObject   = ncrypt.NewProc("NCryptFreeObject")
)

type cngKey struct {
	handle   uintptr
	spki     []byte
	verifier *ecdsa.PublicKey
}

func (windowsVault) key(id string, create bool) (signer, error) {
	if !ValidUUID(id) {
		return nil, Code("invalid_remote_key")
	}
	const failed = Code("remote_device_key_unavailable")
	var provider, handle uintptr
	if status, _, _ := openProvider.Call(uintptr(unsafe.Pointer(&provider)), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Microsoft Software Key Storage Provider"))), 0); status != 0 {
		return nil, failed
	}
	defer freeObject.Call(provider)
	name := windows.StringToUTF16Ptr("WindowsAgent.F9." + id)
	if create {
		// A new per-user ECDSA key, without overwrite, export or archive.
		if status, _, _ := createKey.Call(provider, uintptr(unsafe.Pointer(&handle)), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("ECDSA_P256"))), uintptr(unsafe.Pointer(name)), 0, 0); status != 0 {
			return nil, failed
		}
	} else {
		if status, _, _ := openKey.Call(provider, uintptr(unsafe.Pointer(&handle)), uintptr(unsafe.Pointer(name)), 0, 0); status != 0 {
			return nil, failed
		}
	}
	k := &cngKey{handle: handle}
	if err := k.initialize(create); err != nil {
		k.close()
		return nil, err
	}
	return k, nil
}

func (k *cngKey) initialize(create bool) error {
	const failed = Code("remote_key_policy_failed")
	props := map[string]uint32{"Export Policy": 0, "Key Usage": 2} // NCRYPT_ALLOW_SIGNING_FLAG
	if create {
		for prop, value := range props {
			if status, _, _ := setProperty.Call(k.handle, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(prop))), uintptr(unsafe.Pointer(&value)), 4, 0); status != 0 {
				return failed
			}
		}
		if status, _, _ := finalizeKey.Call(k.handle, 0); status != 0 {
			return failed
		}
	}
	var n uint32
	for prop, want := range props {
		var actual uint32
		if status, _, _ := getProperty.Call(k.handle, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(prop))), uintptr(unsafe.Pointer(&actual)), 4, uintptr(unsafe.Pointer(&n)), 0); status != 0 || n != 4 || actual != want {
			return failed
		}
	}
	// BCRYPT_ECCPUBLIC_BLOB is ECS1, cbKey, X and Y. Only the public
	// coordinates cross the provider boundary.
	var blob [72]byte
	if status, _, _ := exportKey.Call(k.handle, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("ECCPUBLICBLOB"))), 0, uintptr(unsafe.Pointer(&blob[0])), uintptr(len(blob)), uintptr(unsafe.Pointer(&n)), 0); status != 0 || n != 72 || string(blob[:4]) != "ECS1" || binary.LittleEndian.Uint32(blob[4:8]) != 32 {
		return Code("remote_public_key_invalid")
	}
	pk := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(blob[8:40]), Y: new(big.Int).SetBytes(blob[40:])}
	spki, err := x509.MarshalPKIXPublicKey(pk)
	if err != nil {
		return Code("remote_public_key_invalid")
	}
	k.spki, k.verifier = spki, pk
	return nil
}
func (k *cngKey) public() []byte { return k.spki }
func (k *cngKey) close()         { freeObject.Call(k.handle) }
func (k *cngKey) sign(hash [32]byte) ([]byte, error) {
	var raw [64]byte
	var n uint32
	if status, _, _ := signHash.Call(k.handle, 0, uintptr(unsafe.Pointer(&hash[0])), 32, uintptr(unsafe.Pointer(&raw[0])), 64, uintptr(unsafe.Pointer(&n)), 0); status != 0 || n != 64 {
		return nil, Code("remote_signing_failed")
	}
	der, err := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(raw[:32]), new(big.Int).SetBytes(raw[32:])})
	if err != nil || !ecdsa.VerifyASN1(k.verifier, hash[:], der) {
		return nil, Code("remote_signing_failed")
	}
	return der, nil
}
