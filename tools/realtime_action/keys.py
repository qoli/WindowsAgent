"""Translate a model-selected single key to the WindowsAgent literal format."""

import re

from .runtime import Stop


# Match internal/windowsinput/keys.go. These are transport spellings, independent
# of the goal, the active executable, and any application-specific bindings.
_NAMES = {
    name.lower(): name
    for name in (
        "Backspace Tab Enter LeftShift RightShift LeftControl RightControl "
        "LeftAlt RightAlt Escape Space Minus PageUp PageDown End Home "
        "Left Up Right Down Insert Delete"
    ).split()
}
_NAMES.update(
    {
        "esc": "Escape",
        "return": "Enter",
        "del": "Delete",
        "spacebar": "Space",
        "-": "Minus",
    }
)
for _direction in ("Left", "Up", "Right", "Down"):
    _NAMES["arrow" + _direction.lower()] = _direction
    _NAMES[_direction.lower() + "arrow"] = _direction


def literal_key(key):
    if not isinstance(key, str) or not key.isascii():
        raise Stop("INVALID_KEY")
    name = key.lower().removeprefix("key_")
    if re.fullmatch(r"[a-z0-9]|f(?:[1-9]|1[0-9]|2[0-4])", name):
        return "Key_" + name.upper()
    if name not in _NAMES:
        raise Stop("INVALID_KEY")
    return "Key_" + _NAMES[name]
