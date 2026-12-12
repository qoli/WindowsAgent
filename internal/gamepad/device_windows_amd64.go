package gamepad

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var xinput = windows.NewLazySystemDLL("xinput1_4.dll").NewProc("XInputGetState")

type target struct {
	lib                 windows.Handle
	proc                map[string]*windows.Proc
	client, pad         uintptr
	attached, connected bool
	slot                uint32
}

func check(op string, rc uintptr) error {
	if uint32(rc) != 0x20000000 {
		return fmt.Errorf("ViGEm %s: 0x%08x", op, uint32(rc))
	}
	return nil
}

func attach(path, hash string) (*target, error) {
	if len(path) < 3 || !filepath.IsAbs(path) || path[1] != ':' || !strings.EqualFold(filepath.Base(path), "ViGEmClient.dll") {
		return nil, errors.New("absolute local ViGEmClient.dll path required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hash, hex.EncodeToString(sum[:])) {
		return nil, errors.New("ViGEmClient SHA-256 mismatch")
	}
	if err = xinput.Find(); err != nil {
		return nil, err
	}
	h, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	lib := &windows.DLL{Name: path, Handle: h}
	t := &target{lib: h, proc: make(map[string]*windows.Proc)}
	ready := false
	defer func() {
		if !ready {
			_ = t.close()
		}
	}()
	for _, name := range strings.Fields("alloc free connect disconnect target_x360_alloc target_free target_add target_remove target_x360_update target_x360_get_user_index") {
		p, e := lib.FindProc("vigem_" + name)
		if e != nil {
			return nil, e
		}
		t.proc[name] = p
	}
	t.client, _, _ = t.proc["alloc"].Call()
	if t.client == 0 {
		return nil, errors.New("vigem_alloc failed")
	}
	rc, _, _ := t.proc["connect"].Call(t.client)
	if err = check("connect", rc); err != nil {
		return nil, err
	}
	t.connected = true
	t.pad, _, _ = t.proc["target_x360_alloc"].Call()
	if t.pad == 0 {
		return nil, errors.New("Xbox target allocation failed")
	}
	rc, _, _ = t.proc["target_add"].Call(t.client, t.pad)
	if err = check("target_add", rc); err != nil {
		return nil, err
	}
	t.attached = true
	if err = t.write(Report{}); err != nil {
		return nil, err
	}
	// Resolve the target's own user index. Never guess from the first free slot.
	deadline := time.Now().Add(8 * time.Second)
	for {
		var slot uint32 = 4
		rc, _, _ = t.proc["target_x360_get_user_index"].Call(t.client, t.pad, uintptr(unsafe.Pointer(&slot)))
		err = check("get_user_index", rc)
		if err == nil {
			if slot >= 4 {
				return nil, errors.New("invalid XInput slot")
			}
			t.slot = slot
			var first Report
			if first, err = t.read(); err == nil {
				if err = initialize(t, first); err != nil {
					return nil, err
				}
				ready = true
				return t, nil
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("XInput enumeration: %w", err)
		}
		time.Sleep(80 * time.Millisecond)
	}
}

func (t *target) read() (Report, error) {
	var state struct {
		Packet uint32
		Pad    Report
	}
	rc, _, _ := xinput.Call(uintptr(t.slot), uintptr(unsafe.Pointer(&state)))
	if rc != 0 {
		return Report{}, fmt.Errorf("XInputGetState: %d", rc)
	}
	return state.Pad, nil
}

func (t *target) write(r Report) error {
	// Windows x64 passes a 12-byte aggregate by reference, aligned to 16.
	var storage [32]byte
	ptr := unsafe.Add(unsafe.Pointer(&storage[0]), (-uintptr(unsafe.Pointer(&storage[0])))&15)
	*(*Report)(ptr) = r
	rc, _, _ := t.proc["target_x360_update"].Call(t.client, t.pad, uintptr(ptr))
	return check("target_x360_update", rc)
}

func (t *target) close() error {
	var err error
	if t.attached {
		rc, _, _ := t.proc["target_remove"].Call(t.client, t.pad)
		err = check("target_remove", rc)
	}
	if t.pad != 0 {
		t.proc["target_free"].Call(t.pad)
	}
	if t.connected {
		t.proc["disconnect"].Call(t.client)
	}
	if t.client != 0 {
		t.proc["free"].Call(t.client)
	}
	return errors.Join(err, windows.FreeLibrary(t.lib))
}
