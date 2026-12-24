package windowsinput

import (
	"fmt"
	"strconv"
	"strings"
)

func VirtualKey(key string) (uint16, error) {
	if len(key) == len("Key_A") && strings.HasPrefix(key, "Key_") {
		letter := key[len(key)-1]
		if letter >= 'A' && letter <= 'Z' {
			return uint16(letter), nil
		}
		if letter >= '0' && letter <= '9' {
			return uint16(letter), nil
		}
	}
	if strings.HasPrefix(key, "Key_F") {
		number, err := strconv.Atoi(strings.TrimPrefix(key, "Key_F"))
		if err == nil && number >= 1 && number <= 24 && key == "Key_F"+strconv.Itoa(number) {
			return uint16(0x70 + number - 1), nil
		}
	}
	if len(key) == len("Key_Numpad0") && strings.HasPrefix(key, "Key_Numpad") && key[len(key)-1] >= '0' && key[len(key)-1] <= '9' {
		return 0x60 + uint16(key[len(key)-1]-'0'), nil
	}
	if virtualKey, ok := namedKeys[key]; ok {
		return virtualKey, nil
	}
	return 0, fmt.Errorf("unsupported Windows input key %q", key)
}

var namedKeys = map[string]uint16{
	"Key_CapsLock": 0x14, "Key_PrintScreen": 0x2C, "Key_Pause": 0x13,
	"Key_ScrollLock": 0x91, "Key_NumLock": 0x90,
	"Key_LeftWin": 0x5B, "Key_RightWin": 0x5C, "Key_Menu": 0x5D,
	"Key_NumpadMultiply": 0x6A, "Key_NumpadAdd": 0x6B, "Key_NumpadSubtract": 0x6D,
	"Key_NumpadDecimal": 0x6E, "Key_NumpadDivide": 0x6F, "Key_NumpadEnter": 0x0D,
	"Key_Semicolon": 0xBA, "Key_Equals": 0xBB, "Key_Comma": 0xBC, "Key_Period": 0xBE,
	"Key_Slash": 0xBF, "Key_Backquote": 0xC0, "Key_LeftBracket": 0xDB, "Key_Backslash": 0xDC,
	"Key_RightBracket": 0xDD, "Key_Quote": 0xDE, "Key_OEM102": 0xE2,
	"Key_VolumeMute": 0xAD, "Key_VolumeDown": 0xAE, "Key_VolumeUp": 0xAF,
	"Key_MediaNext": 0xB0, "Key_MediaPrevious": 0xB1, "Key_MediaStop": 0xB2, "Key_MediaPlayPause": 0xB3,
	"Key_BrowserBack": 0xA6, "Key_BrowserForward": 0xA7, "Key_BrowserRefresh": 0xA8,
	"Key_BrowserStop": 0xA9, "Key_BrowserSearch": 0xAA, "Key_BrowserFavorites": 0xAB, "Key_BrowserHome": 0xAC,
	"Key_Backspace":    0x08,
	"Key_Tab":          0x09,
	"Key_Enter":        0x0D,
	"Key_LeftShift":    0xA0,
	"Key_RightShift":   0xA1,
	"Key_LeftControl":  0xA2,
	"Key_RightControl": 0xA3,
	"Key_LeftAlt":      0xA4,
	"Key_RightAlt":     0xA5,
	"Key_Win":          0x5C, // VK_RWIN. Left Windows may be remapped to Ctrl.
	"Key_Escape":       0x1B,
	"Key_Space":        0x20,
	"Key_Minus":        0xBD,
	"Key_PageUp":       0x21,
	"Key_PageDown":     0x22,
	"Key_End":          0x23,
	"Key_Home":         0x24,
	"Key_Left":         0x25,
	"Key_LeftArrow":    0x25,
	"Key_Up":           0x26,
	"Key_UpArrow":      0x26,
	"Key_Right":        0x27,
	"Key_RightArrow":   0x27,
	"Key_Down":         0x28,
	"Key_DownArrow":    0x28,
	"Key_Insert":       0x2D,
	"Key_Delete":       0x2E,
}

func RequiresExtendedScanCode(key string) bool {
	switch key {
	case "Key_NumpadDivide", "Key_NumpadEnter", "Key_NumLock", "Key_PrintScreen", "Key_LeftWin", "Key_RightWin", "Key_Menu",
		"Key_PageUp", "Key_PageDown", "Key_End", "Key_Home",
		"Key_Left", "Key_LeftArrow", "Key_Up", "Key_UpArrow",
		"Key_Right", "Key_RightArrow", "Key_Down", "Key_DownArrow",
		"Key_Insert", "Key_Delete", "Key_RightControl", "Key_RightAlt", "Key_Win":
		return true
	default:
		return false
	}
}
