"""Apply the same base price to Normal and Magic gear. Only Normal can be chanced."""

from market import positive, require
from neversink import CHANCE_BASES, CHANCE_SOCKET, EXOTIC, HIGH_SOCKET

FLOOR = 12
HIGHLIGHT = 30
HIGHLIGHT_GROUP = f"ange{HIGHLIGHT}"
GOLD_BORDER = "255 202 82 255"
GOLD_FONT = 42
PRICE_GROUP = f"ange{FLOOR}"
PRICE_TABLE = f"Thresholds-{FLOOR}E.csv"
PRICED = ("Normal", "Magic")
SPECIAL = ("s79", "s82", "q79", "q82")


def price_kind(cell):
    if cell is None:
        return "native"
    require(
        positive(cell.get("ex")) and type(cell.get("n")) is int and cell["n"] > 0,
        "invalid market observation",
    )
    return "hide" if cell["ex"] < FLOOR else "base"


def protected(base, family, rarity):
    require(rarity in PRICED, "unexpected priced rarity")
    if rarity == "Normal" and base in CHANCE_BASES:
        return "chance"
    if base in EXOTIC:
        return "exotic"
    if family.startswith("s") and (
        base in HIGH_SOCKET or (rarity == "Normal" and base in CHANCE_SOCKET)
    ):
        return "exceptional"
    return None


def signal(base, family, cell, rarity):
    """The quote is for the ordinary version, extra sockets alone, or quality 21% alone."""
    if special := protected(base, family, rarity):
        return special
    return price_kind(cell)
