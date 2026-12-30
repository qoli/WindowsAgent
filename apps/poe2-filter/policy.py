"""Only regular, modifiable white crafting bases have an Exalted Orb threshold."""

from market import positive, require
from neversink import CHANCE_BASES, CHANCE_SOCKET, EXOTIC, HIGH_SOCKET

FLOOR = 26
SPECIAL = ("s79", "s82", "q79", "q82")


def price_kind(cell):
    if cell is None:
        return "native"
    require(
        positive(cell.get("ex")) and type(cell.get("n")) is int and cell["n"] > 0,
        "invalid market observation",
    )
    return "hide" if cell["ex"] < FLOOR else "base"


def protected(base, family):
    if base in CHANCE_BASES:
        return "chance"
    if base in EXOTIC:
        return "exotic"
    if family.startswith("s") and base in HIGH_SOCKET | CHANCE_SOCKET:
        return "exceptional"
    return None


def signal(base, family, cell):
    """The quote is for the ordinary version, extra sockets alone, or quality 21% alone."""
    if special := protected(base, family):
        return special
    return price_kind(cell)
