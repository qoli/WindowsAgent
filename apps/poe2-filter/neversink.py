"""The upstream DEFAULT filters are inputs, including their order, style and Continue rules."""

import hashlib
import re
from functools import lru_cache

from market import CAT, ROOT, require

REVISION = "1060872099223f442448b5769f0685e58861c1e3"
URL = "https://github.com/NeverSinkDev/NeverSink-Filter-for-PoE2/tree/" + REVISION
VERSION = "1.0.3b.2026.364.17"
# Public DEFAULT subscription bodies only. No service wrapper. LF and trailing spaces normalized.
HASHES = {
    4: "38a6df9d547dc067fbd9a6b81544c0a0e1758b2c3254dcc09743d7dbdffb6e42",
    5: "40e4c6ac4aa18ebbd34622926233b9e267f8768ec641d8057f63104c3cc5fd22",
}
BLOCK = re.compile(r"^(?:Show|Hide) [^\n]+(?:\n\t[^\n]+)*", re.M)
LABEL = re.compile(r"\$type->(\S+) \$tier->(\S+)")
START_PRICE = ("exotic->exceptional", "oversockt2s3")
CHANCING = ("chancing", "chancea")
CURRENCY = {
    "gold",
    "xenotiering",
    "sockets->general",
    "specialcurrency->wombgifts",
    "gems->uncut",
    "currency",
    "currency->emotions",
    "currency->catalysts",
    "currency->essence",
    "currency->omen",
    "fragments->generic",
    "miscmapitemsextra",
}


def input_name(number):
    return f"NeverSink-{number}-{VERSION}.txt"


def key(block):
    return LABEL.search(block.split("\n", 1)[0]).groups()


def actions(block):
    return [
        s
        for s in block.splitlines()[1:]
        if s.startswith(("\tSet", "\tMinimap", "\tPlay", "\tDisable"))
    ]


def predicates(block):
    return tuple(s for s in block.splitlines()[1:] if s not in actions(block) and s != "\tContinue")


def bases(block):
    return frozenset(
        re.findall(
            '"([^"]+)"', next(s for s in block.splitlines() if s.startswith("\tBaseType == "))
        )
    )


@lru_cache(maxsize=2)
def source(number):
    text = (ROOT / input_name(number)).read_text(encoding="utf8")
    require(hashlib.sha256(text.encode()).hexdigest() == HASHES[number], f"NS{number} pin changed")
    return text


@lru_cache(maxsize=2)
def blocks(number):
    rows = list(BLOCK.finditer(source(number)))
    out = {key(m[0]): m[0] for m in rows}
    require(len(out) == len(rows) == {4: 405, 5: 321}[number], "NeverSink blocks changed")
    return out


FOUR = blocks(4)
FIVE = blocks(5)
require([label for label in FOUR if label in FIVE] == list(FIVE), "NS inputs out of order")
require(
    all(predicates(FOUR[k]) == predicates(v) for k, v in FIVE.items()), "unmatched NS predicates"
)

# The chance belts have their own Normal-only, uncorrupted and unmirrored rule.
CHANCE_BASES = bases(FOUR[CHANCING])
require(CHANCE_BASES == {"Heavy Belt", "Utility Belt"}, "review chance rules")
EXOTIC = frozenset().union(
    *(
        bases(block)
        for (group, tier), block in FOUR.items()
        if group == "exoticbases" and "\tBaseType ==" in block
    )
)
HIGH_SOCKET = bases(FOUR["exotic->exceptional", "oversockt1s2"])
CHANCE_SOCKET = bases(FOUR["exotic->exceptional", "chancingoversocket2"])
require(
    HIGH_SOCKET == bases(FOUR["exotic->exceptional", "oversockt1s3"])
    and CHANCE_SOCKET == bases(FOUR["exotic->exceptional", "chancingoversocket3"]),
    "socket families",
)
ECONOMY = "endgame->normalcraft->economy"
BASE_STYLE = actions(FOUR[ECONOMY, "group1t2"])
# Pass through to stock red/yellow diamond styles whenever the original economy Show
# already covers the entire band. The mixed 75-79 band can use the same yellow style.
ECONOMY_LEVELS = {}
for (section, _), block in FOUR.items():
    if section == ECONOMY:
        level = int(re.search(r"\tItemLevel >= (\d+)", block)[1])
        for name in bases(block):
            ECONOMY_LEVELS[name] = min(level, ECONOMY_LEVELS.get(name, level))

SMALL_STYLE = actions(FOUR["currency", "supplieslow"])


def quoted(names):
    names = sorted(set(names))
    require(
        names and all(n and not any(c in n for c in '"\r\n') for n in names), "invalid filter names"
    )
    return " ".join(f'"{n}"' for n in names)


def at_least_81(block):
    """Intersect a NS4-only Show with ItemLevel >= 81. Don't widen an existing range."""
    upper = re.search(r"\tItemLevel <= (\d+)", block)
    if upper and int(upper[1]) < 81:
        return "# NS4.5 uses the NS5 rule here. " + block.splitlines()[0]
    lower = re.search(r"\tItemLevel >= (\d+)", block)
    if lower:
        return block.replace(lower[0], f"\tItemLevel >= {max(81, int(lower[1]))}")
    return block.replace("\n", "\n\tItemLevel >= 81\n", 1)


def adjust(block):
    group, tier = tag = key(block)
    if block.startswith("Hide"):
        if group in CURRENCY:
            # Explicit low tiers already have their own native, quiet label. The catch-alls
            # use NS's common-currency label instead of its transparent minimizer.
            if "!utility_minimize" in block:
                return "\n".join(
                    [
                        f"Show # NS4.5 $type->{group} $tier->{tier} !currency_supply4",
                        *predicates(block),
                        *SMALL_STYLE,
                    ]
                )
            return "Show" + block[4:]
        if tag == ("leveling->rare->remaining", "any"):
            # Even a new currency class must never fall into the broad Act rare catch-all.
            return block.replace(
                "\tRarity Rare", "\tRarity Rare\n\tClass == " + quoted(CAT["gear_classes"])
            )
        require(group in {"waystones", "hidelayer"}, "unreviewed Hide " + group)
        return block
    if tag not in FIVE and group in {
        "ut->rare",
        "ut->magic",
        "endgame->charms",
        "endgame->normalcraft->any",
        "endgame->jewellery",
        "rr->jewelleryeg",
        "rr->jewellery",
        "rr",
        "endgame->salvagable",
        "rare->salvagable",
    }:
        # Keep NS4's high-tier unidentified signals. Restrict its other extras by ilvl.
        if re.search(r"\tUnidentifiedItemTier >= [345]", block):
            return block
        if "\tRarity Normal Magic" in block:
            # A missing quote must not silently tighten ordinary white items.
            white = block.replace("\tRarity Normal Magic", "\tRarity Normal")
            white = white.replace("$tier->" + tier, "$tier->" + tier + "-white")
            magic = block.replace("\tRarity Normal Magic", "\tRarity Magic")
            return white + "\n\n" + at_least_81(magic)
        return at_least_81(block)
    if (
        group == "waystones"
        and tag not in FIVE
        and (
            tier == "waystone_rares_other"
            or (tier.startswith("waystone_t") and int(tier.removeprefix("waystone_t")) < 13)
        )
    ):
        # Keep map progression and special maps, trim plain lower tiers in late maps.
        return block.replace("\n", "\n\tAreaLevel < 78\n", 1)
    return block


def assemble(price_section, highlights=""):
    def patch(match):
        b = match[0]
        prefix = price_section + "\n\n" if key(b) == START_PRICE else ""
        if highlights and key(b) == ("exoticbases", "superexoticbases"):
            prefix = highlights + "\n\n"
        return prefix + adjust(b)

    return BLOCK.sub(patch, source(4))
