"""Allowlisted GGG equipment data shared by Trade2 and the offline PoB adapter."""

from poe2_evidence import StateError, number, require

FLAGS = ("crafted", "fractured", "desecrated", "mutated", "forgemarked", "corrupted")
MODS = (
    "explicitMods",
    "implicitMods",
    "runeMods",
    "enchantMods",
    "utilityMods",
    "desecratedMods",
    "fracturedMods",
    "craftedMods",
    "corruptedMods",
    "mutatedMods",
)
JEWELS = ("Diamond", "Emerald", "Ruby", "Sapphire")


def entries(obj, key, error):
    values = obj.get(key, [])
    require(isinstance(values, list) and len(values) <= 64, error)
    return values


def properties(item, key, error, market):
    for entry in entries(item, key, error):
        require(
            isinstance(entry, dict)
            and isinstance(entry.get("name"), str)
            and "values" in entry,
            error,
        )
        values = []
        for pair in entries(entry, "values", error):
            if isinstance(pair, str) and not market:
                pair = [pair, 0]
            require(isinstance(pair, list) and pair and isinstance(pair[0], str), error)
            # Existing market consumers use flat property values. Grants are
            # new and ImportItem reads the complete text at values[1][1].
            if market and key != "grantedSkills":
                values.append(pair[0])
            else:
                colour = pair[1] if len(pair) > 1 else 0
                require(number(colour, 0), error)
                values.append([pair[0], colour])
        if key == "grantedSkills":
            require(entry["name"] and values and values[0][0], error)
        yield {"name": entry["name"], "values": values}


def modifier(mod, error):
    if isinstance(mod, str):
        mod = {"description": mod}
    require(isinstance(mod, dict) and isinstance(mod.get("description"), str), error)
    result = {
        k: mod[k]
        for k in ("description", "domain", "hash")
        if isinstance(mod.get(k), str)
    }
    flags = mod.get("flags", mod)
    require(isinstance(flags, dict), error)
    for key in FLAGS:
        if key in flags:
            require(type(flags[key]) is bool, error)
            result.setdefault("flags", {})[key] = flags[key]
    return result


def socket_data(item, error, market):
    sockets = []
    for socket in entries(item, "sockets", error):
        require(isinstance(socket, dict) and isinstance(socket.get("type"), str), error)
        entry = {"type": socket["type"]}
        if "group" in socket:
            require(number(socket["group"], 0), error)
            entry["group"] = socket["group"]
        sockets.append(entry)
    children = {}
    for child in entries(item, "socketedItems", error):
        require(isinstance(child, dict), error)
        # Trade2 also lists granted gems here. PoB treats every non-jewel
        # child as a rune. Grants belong exclusively to grantedSkills.
        if child.get("frameType") == 4 or child.get("frameTypeId") == "Gem":
            require(item.get("grantedSkills"), error)
            continue
        index, base = child.get("socket"), child.get("baseType")
        require(
            number(index, 0, len(sockets) - 1)
            and index not in children
            and isinstance(base, str)
            and base,
            error,
        )
        if sockets[index]["type"] == "jewel":
            require(base in JEWELS and not child.get("socketedItems"), error)
            entry = equipment_data(child, error, market)
        else:
            require(base not in JEWELS, error)
            entry = {"baseType": base}
        children[index] = dict(entry, socket=index)
    return sockets, [children[i] for i in sorted(children)]


def equipment_data(item, error, market=False):
    """Copy only game fields, including at every nested boundary."""
    require(isinstance(item, dict), error)
    # Never turn a new modifier section into an apparently complete swap.
    if (not market or item.get("frameType") in (0, 1, 2, 3, 9)) and any(
        k.endswith("Mods") and k not in MODS and v for k, v in item.items()
    ):
        raise StateError(error if market else "POB_UNSUPPORTED_MOD_SECTION")
    out = {}
    for name in ("name", "typeLine", "baseType", "rarity"):
        value = item.get(name)
        if value:
            require(
                isinstance(value, str)
                and len(value) <= 512
                and value == value.strip()
                and value.isprintable(),
                error,
            )
            out[name] = value
    require(out.get("typeLine"), error)
    for name in ("ilvl", "stackSize", "frameType"):
        if name in item:
            require(number(item[name], 0), error)
            out[name] = item[name]
    for name in (
        "identified",
        "corrupted",
        "desecrated",
        "duplicated",
        "mirrored",
        "sanctified",
        "doubleCorrupted",
        "fractured",
        "mutated",
    ):
        if name in item:
            require(type(item[name]) is bool, error)
            out[name] = item[name]
    for key in (
        "properties",
        "requirements",
        "supportGemRequirements",
        "grantedSkills",
    ):
        if key in item:
            out[key] = list(
                properties(
                    item, key, error if market else "POB_INVALID_PROPERTY", market
                )
            )
    if "flavourText" in item:
        out["flavourText"] = list(entries(item, "flavourText", error))
        require(all(isinstance(line, str) for line in out["flavourText"]), error)
    for key in MODS:
        if key in item:
            out[key] = [modifier(mod, error) for mod in entries(item, key, error)]
    if "sockets" in item or "socketedItems" in item:
        out["sockets"], out["socketedItems"] = socket_data(item, error, market)
    return out
