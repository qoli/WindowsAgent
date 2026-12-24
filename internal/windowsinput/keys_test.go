package windowsinput

import "testing"

func TestVirtualKeySupportsCanonicalKeyboardSet(t *testing.T) {
	for key, want := range map[string]uint16{
		"Key_A": 0x41, "Key_Z": 0x5A, "Key_0": 0x30, "Key_9": 0x39,
		"Key_F1": 0x70, "Key_F24": 0x87, "Key_Space": 0x20, "Key_Minus": 0xBD,
		"Key_RightControl": 0xA3, "Key_Win": 0x5C,
		"Key_Left": 0x25, "Key_Up": 0x26, "Key_Right": 0x27, "Key_Down": 0x28,
		"Key_LeftArrow": 0x25, "Key_UpArrow": 0x26, "Key_RightArrow": 0x27, "Key_DownArrow": 0x28,
	} {
		got, err := VirtualKey(key)
		if err != nil || got != want {
			t.Fatalf("VirtualKey(%q) = 0x%X, %v; want 0x%X", key, got, err, want)
		}
	}
}

func TestVirtualKeyRejectsNonCanonicalOrUnsupportedKeys(t *testing.T) {
	for _, key := range []string{"A", "Key_a", "Key_F0", "Key_F25", "Key_F01", "Key_Win+I", "Key_Numpad10", ""} {
		if _, err := VirtualKey(key); err == nil {
			t.Fatalf("VirtualKey(%q) unexpectedly succeeded", key)
		}
	}
}

func TestRequiresExtendedScanCode(t *testing.T) {
	for _, key := range []string{
		"Key_PageUp", "Key_PageDown", "Key_End", "Key_Home", "Key_Insert", "Key_Delete",
		"Key_Left", "Key_Up", "Key_Right", "Key_Down",
		"Key_LeftArrow", "Key_UpArrow", "Key_RightArrow", "Key_DownArrow",
		"Key_RightControl", "Key_RightAlt", "Key_Win",
	} {
		if !RequiresExtendedScanCode(key) {
			t.Fatalf("RequiresExtendedScanCode(%q)=false", key)
		}
	}
	for _, key := range []string{"Key_A", "Key_Space", "Key_LeftControl", "Key_LeftAlt", "Key_LeftShift", "Key_RightShift"} {
		if RequiresExtendedScanCode(key) {
			t.Fatalf("RequiresExtendedScanCode(%q)=true", key)
		}
	}
}

func TestExtendedKeyboardVocabulary(t *testing.T) {
	for key, want := range map[string]uint16{
		"Key_LeftWin": 0x5b, "Key_RightWin": 0x5c, "Key_PrintScreen": 0x2c, "Key_Pause": 0x13,
		"Key_Numpad0": 0x60, "Key_Numpad9": 0x69, "Key_NumpadDivide": 0x6f, "Key_NumpadEnter": 0xd,
		"Key_NumLock": 0x90, "Key_ScrollLock": 0x91, "Key_CapsLock": 0x14, "Key_Menu": 0x5d,
		"Key_Semicolon": 0xba, "Key_Backslash": 0xdc, "Key_Quote": 0xde, "Key_OEM102": 0xe2,
		"Key_VolumeMute": 0xad, "Key_MediaPlayPause": 0xb3, "Key_BrowserBack": 0xa6,
	} {
		if got, err := VirtualKey(key); err != nil || got != want {
			t.Errorf("%s = %#x %v", key, got, err)
		}
	}
	if !RequiresExtendedScanCode("Key_NumpadEnter") || RequiresExtendedScanCode("Key_Enter") {
		t.Fatal("keypad Enter must be extended")
	}
}
