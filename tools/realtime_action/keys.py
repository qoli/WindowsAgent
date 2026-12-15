"""Supported W3C KeyboardEvent.key values (https://www.w3.org/TR/uievents-key/)."""

import string

from .runtime import Stop

KEY_STANDARD = "W3C KeyboardEvent.key"
KEY_DESCRIPTION = (
    f"press_key uses one case-sensitive {KEY_STANDARD} value from the enum. "
    'Use Meta for Windows, Control for Ctrl, and a literal space (" ") for Space. '
    "Examples include Alt, Shift, Escape and ArrowDown. Select a logical key "
    "without location or remapping. Letter case does not add Shift."
)

# This table defines the model vocabulary and the default WindowsAgent binding.
# Machine-specific physical key remapping belongs to the calling Harness.
_BINDINGS = {
    "Meta": "Key_Win",
    "Alt": "Key_LeftAlt",
    "Control": "Key_LeftControl",
    "Shift": "Key_LeftShift",
    " ": "Key_Space",
    "-": "Key_Minus",
    **{
        f"Arrow{direction}": f"Key_{direction}"
        for direction in ("Up", "Down", "Left", "Right")
    },
    **{
        key: f"Key_{key}"
        for key in (
            "Backspace",
            "Tab",
            "Enter",
            "Escape",
            "PageUp",
            "PageDown",
            "End",
            "Home",
            "Insert",
            "Delete",
        )
    },
    **{f"F{i}": f"Key_F{i}" for i in range(1, 25)},
    **{char: f"Key_{char.upper()}" for char in string.ascii_letters + string.digits},
}


def key_schema():
    return {"type": "string", "enum": list(_BINDINGS), "description": KEY_DESCRIPTION}


def literal_key(key):
    if not isinstance(key, str) or key not in _BINDINGS:
        raise Stop("INVALID_KEY")
    return _BINDINGS[key]
