"""Normalize the two public property shapes and account for modifiers once."""

from collections import Counter
from decimal import Decimal as D
import re

from dps_rules import ELEMENTS, TYPES
from poe2_evidence import require

MOD_GROUPS = (
    "implicitMods",
    "explicitMods",
    "runeMods",
    "enchantMods",
    "desecratedMods",
    "craftedMods",
    "fracturedMods",
    "corruptedMods",
    "scourgeMods",
    "crucibleMods",
)
# A GGG value is [text, colour]. A projected market value is already text.
COLOURS = {4: "Fire", 5: "Cold", 6: "Lightning"}


def clean(text):
    require(isinstance(text, str) and len(text) <= 4096, "DPS_INVALID_TEXT")
    return " ".join(re.sub(r"\[(?:[^][|]+\|)?([^][|]+)\]", r"\1", text).split())


def props(item):
    rows = item.get("properties")
    require(isinstance(rows, list) and len(rows) <= 128, "DPS_PROPERTIES_REQUIRED")
    out = {}
    for row in rows:
        name = clean(row["name"])
        values = row["values"]
        require(isinstance(values, list) and len(values) <= 16, "DPS_INVALID_PROPERTY")
        for value in values:
            text = value[0] if isinstance(value, list) else value
            if name == "Elemental Damage":
                require(
                    isinstance(value, list)
                    and len(value) > 1
                    and type(value[1]) is int
                    and value[1] in COLOURS,
                    "DPS_AMBIGUOUS_ELEMENT",
                )
                key = COLOURS[value[1]] + " Damage"
            else:
                key = name
            if key not in (
                "Level",
                "Quality",
                "Attack Damage",
                "Attack Speed",
                "Critical Hit Chance",
                "Attacks per Second",
            ) and not key.endswith(" Damage"):
                continue
            require(key not in out, "DPS_DUPLICATE_PROPERTY")
            out[key] = clean(text)
    return out


def average(lo, hi):
    low, high = D(lo), D(hi)
    require(0 <= low <= high <= 10**9, "DPS_INVALID_RANGE")
    return (low + high) / 2


def weapon(item):
    require(
        isinstance(item, dict) and item.get("identified", True) is True,
        "DPS_WEAPON_REQUIRED",
    )
    values = props(item)
    aps = values.get("Attacks per Second", "")
    require(
        re.fullmatch(r"\d{1,3}(?:\.\d{1,6})?", aps) and 0 < D(aps) <= 100,
        "DPS_INVALID_APS",
    )
    rate = D(aps)
    flat = dict.fromkeys(TYPES, D(0))
    for label, value in values.items():
        if not label.endswith(" Damage") or label == "Attack Damage":
            continue
        kind = label.removesuffix(" Damage")
        match = re.fullmatch(r"(\d{1,10})\s*[-–]\s*(\d{1,10})", value)
        require(kind in TYPES and match, "DPS_INVALID_DAMAGE_PROPERTY")
        flat[kind] = average(*match.groups())
    require(any(flat.values()), "DPS_DAMAGE_REQUIRED")
    crit = values.get("Critical Hit Chance")
    if crit is not None:
        require(
            re.fullmatch(r"\d{1,3}(?:\.\d{1,6})?%", crit) and D(crit[:-1]) <= 100,
            "DPS_INVALID_CRIT",
        )
        crit = D(crit[:-1])
    return {
        "attacksPerSecond": rate,
        "criticalChancePercent": crit,
        "meanDamage": flat,
        "physicalDps": flat["Physical"] * rate,
        "elementalDps": sum(flat[t] for t in ELEMENTS) * rate,
        "chaosDps": flat["Chaos"] * rate,
        "totalDps": sum(flat.values()) * rate,
    }


def modifiers(item):
    for group in item:
        if group.endswith("Mods") and group not in MOD_GROUPS and item[group]:
            yield group, "unsupported modifier group"
    for group in MOD_GROUPS:
        rows = item.get(group, [])
        require(isinstance(rows, list) and len(rows) <= 128, "DPS_INVALID_MODIFIERS")
        for index, row in enumerate(rows):
            text = clean(row["description"] if isinstance(row, dict) else row)
            yield f"{group}[{index}]", text


# Only unconditional, bounded categories with no effect on this direct-hit model.
# Hit probability and enemy state come from the scenario. No stat stacking builds.
NON_HIT = re.compile(
    r"(?:\+?\d+(?:\.\d+)?%? (?:to (?:maximum (?:Life|Mana|Energy Shield)|"
    r"Armour|Evasion Rating|Stun Threshold|Accuracy Rating|Strength|Intelligence|Dexterity|"
    r"all Attributes|all Elemental Resistances|(?:Fire|Cold|Lightning|Chaos) Resistance)|"
    r"increased (?:Movement Speed|Projectile Speed|Area of Effect(?: for Attacks)?|"
    r"Freeze Buildup|chance to (?:Shock|Freeze|Ignite)|Rarity of Items found|"
    r"Cast Speed|Spell Damage|Evasion Rating|Armour|maximum Energy Shield|"
    r"Mana Recovery from Flasks)|Life Regeneration per second|chance to Pierce an Enemy|"
    r"of Damage taken Recouped as Mana|of Physical Damage from Hits taken as Damage of a Random Element|"
    r"reduced Attribute Requirements)|"
    r"\d+ to \d+ Physical Thorns damage|Has \d+ Charm Slots?|Gain \d+ Life per enemy killed|"
    r"Grants \d+ Life per Enemy Hit|Gain Arcane Surge when you use a Mana Flask)"
)
LOCAL = re.compile(
    r"(?:Adds \d+ to \d+ (?:Physical|Cold|Lightning|Fire|Chaos) [Dd]amage|"
    r"\d+% increased (?:Attack Speed|Physical Damage|Critical Hit Chance)|"
    r"\+\d+(?:\.\d+)?% to Critical Hit Chance)"
)
INC = {
    "Damage": "damage",
    "Attack Damage": "damage",
    "Projectile Damage": "projectile",
    "Area Damage": "area",
    "Damage with Bows": "damage",
    "Attack Damage with Bows": "damage",
    "Elemental Damage": "elemental",
    "Elemental Damage with Attacks": "elemental",
    "Attack Speed": "speed",
    "Skill Speed": "speed",
    "Attack Speed with Bows": "speed",
    "Critical Hit Chance": "crit",
    "Critical Hit Chance for Attacks": "crit",
    "Critical Damage Bonus": "critBonus",
    "Critical Damage Bonus for Attack Damage": "critBonus",
    **{t + " Damage": t for t in TYPES},
}


class Modifiers:
    def __init__(self, scenario):
        self.scenario = scenario
        self.inc = Counter()
        self.added = Counter()
        self.unsupported = []
        self.excluded = []

    def apply(self, text, source, *, weapon_local=False, rune=False):
        if weapon_local and LOCAL.fullmatch(text):
            return  # Already in the displayed ranges, APS or critical chance.
        if NON_HIT.fullmatch(text):
            return
        if rune and text.startswith("Bonded: "):
            self.excluded.append("bonded rune effects")
            return
        if re.fullmatch(
            r"Bow Attacks have \+\d+% Surpassing chance to fire an additional Projectile",
            text,
        ):
            self.excluded.append("additional projectiles")
            return
        if m := re.fullmatch(
            r"Adds (\d+) to (\d+) (Physical|Fire|Cold|Lightning|Chaos) [Dd]amage to Attacks",
            text,
        ):
            self.added[m[3]] += average(m[1], m[2])
            return
        if m := re.fullmatch(
            r"\+(\d+) to Level of all (?:(Projectile|Attack|Cold|Bow|Herald) )?Skills",
            text,
        ):
            self.inc["level:" + (m[2] or "all")] += int(m[1])
            return
        if m := re.fullmatch(r"Damage Penetrates (\d+)% Elemental Resistances", text):
            self.inc["penetration"] += int(m[1])
            return
        if m := re.fullmatch(r"(\d+)% increased (.+)", text):
            value, stat = int(m[1]), m[2]
            if stat in INC:
                self.inc[INC[stat]] += value
                return
            if stat == "Damage for each type of Elemental Ailment on Enemy":
                self.inc["damage"] += value * len(self.scenario["enemyAilments"])
                return
            if stat == "Damage while affected by a Herald":
                if self.scenario["activeBuffs"]:
                    self.inc["damage"] += value
                return
            if m := re.fullmatch(
                r"(Cold|Lightning|Fire) Damage while affected by (Herald of (?:Ice|Thunder|Ash))",
                stat,
            ):
                if m[2] in self.scenario["activeBuffs"]:
                    self.inc[m[1]] += value
                return
        if text == (
            "Projectiles deal 20% more Hit damage to targets in the first 3.5 metres "
            "of their movement, scaling down with distance travelled to reach 0% after 7 metres"
        ):
            self.inc["pointBlank"] = 20
            return
        self.unsupported.append(source)
