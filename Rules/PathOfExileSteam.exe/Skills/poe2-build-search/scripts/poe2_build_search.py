"""Plan public Build searches and compare the Harness's supplied PoE2 evidence."""

import json
import re
import sys
from urllib.parse import unquote, urlsplit

from poe2_build_collection import location, read_collection, update
from poe2_build_sources import (
    CHECKS,
    PATCH,
    PLAYERS,
    SOURCES,
    identity,
    inspect_page,
    label,
    plan,
    source,
)
from poe2_evidence import StateError, fields, number, read_input, require, utc


def names(values):
    require(isinstance(values, list) and len(values) <= 120)
    return {label(v).casefold() for v in values}


def validate_attributes(data):
    for k in ("class", "ascendancy", "league", "skill", "author", "variant", "row"):
        if k in data:
            label(data[k])
    if "patch" in data:
        require(re.fullmatch(PATCH, label(data["patch"])), "INVALID_PATCH")
    if "stage" in data:
        require(data["stage"] in ("campaign", "endgame"))
    for k in ("minLevel", "maxLevel", "level"):
        if k in data:
            require(number(data[k], 1, 100))
    require(data.get("minLevel", 1) <= data.get("maxLevel", 100))
    for k in ("owned", "required", "items", "goals", "skills"):
        if k in data:
            names(data[k])
            require(len(data[k]) <= 60)
    for k in ("budget", "cost"):
        if k in data:
            money = data[k]
            fields(money, ["amount", "currency"])
            require(number(money["amount"], 0))
            label(money["currency"])


def validate_entry(entry, private=False):
    fields(
        entry,
        ["url", "title", "observedAt"],
        [
            "status",
            "variant",
            "patch",
            "stage",
            "minLevel",
            "maxLevel",
            "author",
            "league",
            "class",
            "ascendancy",
            "skill",
            "skills",
            "goals",
            "required",
            "items",
            "cost",
            "level",
            "row",
            "game",
        ],
    )
    label(entry["title"], 220)
    validate_attributes(entry)
    utc(entry["observedAt"])
    provider, _ = source(entry["url"])
    require(provider not in CHECKS, "CHECK_IS_NOT_BUILD")
    require(entry.get("status", "unknown") in ("withdrawn", "unknown", "maintained"))
    if provider == "pob":
        require(private and entry.get("game") == "poe2", "PRIVATE_REFERENCE_ONLY")
    else:
        require("game" not in entry)
    if provider == "top":
        label(entry.get("row"))
    else:
        require("row" not in entry)
    if provider in PLAYERS:
        require({"level", "league", "skill"} <= entry.keys(), "PLAYER_ROW_NEEDED")
        require("class" in entry or "ascendancy" in entry, "PLAYER_ROW_NEEDED")
        require(
            not {"minLevel", "maxLevel", "variant", "required", "status"} & entry.keys()
        )
    else:
        require("level" not in entry)
    if urlsplit(entry["url"]).query:
        require("variant" in entry, "VARIANT_LABEL_REQUIRED")
    return provider


def version(target, actual):
    if not target or not actual:
        return "unknown"
    if target == actual:
        return "same"
    if target.startswith(actual + ".") or actual.startswith(target + "."):
        return "series"
    return "different"


def verification(checks, query):
    require(isinstance(checks, list) and len(checks) <= 30)
    aliases = {"skill": {}, "item": {}}
    patches = []
    for check in checks:
        require(isinstance(check, dict))
        provider, _ = source(check.get("url"))
        require(provider in CHECKS, "INVALID_VERIFICATION_SOURCE")
        utc(check.get("observedAt"))
        if provider == "ggg":
            fields(check, ["url", "observedAt", "patch", "game"], ["affected"])
            require(check["game"] == "poe2", "POE2_PATCH_NEEDED")
            validate_attributes(check)
            names(check.get("affected", []))
            patches.append(version(query.get("patch"), check["patch"]))
        else:
            kind = "item" if "item" in check else "skill"
            fields(check, ["url", "observedAt", kind, "localized"], ["minLevel"])
            validate_attributes(check)
            key = label(check[kind]).casefold()
            slug = unquote(urlsplit(check["url"]).path.rstrip("/").split("/")[-1])
            require(key == slug.replace("_", " ").casefold(), "DB_NAME_MISMATCH")
            localized = label(check["localized"]).casefold()
            for term in (key, localized):
                require(aliases[kind].setdefault(term, key) == key, "AMBIGUOUS_DB_NAME")
    patch = next(
        (v for v in ("same", "series", "different") if v in patches), "unknown"
    )
    return {"targetPatch": patch, "sources": checks}, aliases


def character(profile):
    require(
        isinstance(profile, dict)
        and profile.get("id") == "poe2.player-state"
        and profile.get("version") == "2.0.0",
        "PROFILE_REQUIRED",
    )
    char = profile.get("character")
    meta = profile.get("profile")
    subject = profile.get("subject")
    require(isinstance(char, dict) and isinstance(meta, dict), "PROFILE_REQUIRED")
    require(
        isinstance(subject, dict)
        and subject.get("realm") == "poe2"
        and isinstance(subject.get("characterRef"), str)
        and bool(subject["characterRef"])
        and subject["characterRef"] == char.get("characterRef")
        and subject.get("league") == char.get("league"),
        "PROFILE_CONFLICT",
    )
    utc(meta.get("fetchedAt"))
    require(number(char.get("level"), 1, 100))
    result = {
        "level": char["level"],
        "class": label(char.get("class")),
        "league": label(char.get("league")),
        "fetchedAt": meta["fetchedAt"],
        "coverage": {},
    }
    for key, target, field in (
        ("skills", "skills", "typeLine"),
        ("equipment", "owned", "name"),
    ):
        section = profile.get(key)
        require(
            isinstance(section, dict)
            and section.get("coverage") in ("returned", "unknown")
        )
        result["coverage"][key] = section["coverage"]
        if section["coverage"] == "returned":
            values = section.get("items")
            require(
                isinstance(values, list)
                and all(isinstance(item, dict) for item in values)
            )
            result[target] = [label(item[field]) for item in values if item.get(field)]
    return result


def criteria(request):
    query = request["query"]
    fields(
        query,
        ["mode"],
        [
            "patch",
            "class",
            "ascendancy",
            "skill",
            "stage",
            "league",
            "level",
            "goals",
            "budget",
            "owned",
            "author",
        ],
    )
    validate_attributes(query)
    mode = query["mode"]
    require(mode in ("discover", "character", "similar"))
    require(("profile" in request) == (mode == "character"), "PROFILE_MODE_MISMATCH")
    require(("reference" in request) == (mode == "similar"), "REFERENCE_MODE_MISMATCH")
    context = {}
    if mode == "character":
        context = character(request["profile"])
        for k in ("level", "league"):
            require(k not in query or query[k] == context[k], "PROFILE_CONFLICT")
    elif mode == "similar":
        ref = request["reference"]
        validate_entry(ref, private=True)
        require("skill" in ref, "REFERENCE_SKILL_REQUIRED")
        context = {
            "referenceId": identity(ref),
            "skills": [ref["skill"], *ref.get("skills", [])],
            "items": ref.get("items", []) + ref.get("required", []),
        }
    return query, context


def compare(entry, provider, query, context, checks, aliases, saved_only):
    def skill_key(name):
        return aliases["skill"].get(name.casefold(), name.casefold())

    def item_keys(values):
        return {aliases["item"].get(x, x) for x in names(values)}

    player = provider in PLAYERS
    key = identity(entry)
    unknown, reasons, rejected = [], [], []
    if entry.get("status") == "withdrawn":
        rejected.append("withdrawn")
    if key == context.get("referenceId"):
        rejected.append("reference-itself")
    if saved_only:
        unknown.append("saved-only")
    patch = version(query.get("patch"), entry.get("patch"))
    if patch == "different":
        rejected.append("patch")
    elif patch == "unknown":
        unknown.append("patch")
    if checks["targetPatch"] not in ("same", "series"):
        unknown.append("official-patch")
    if not player and entry.get("status", "unknown") == "unknown":
        unknown.append("author-status")
    for k in ("stage", "class", "ascendancy", "skill", "league", "author"):
        wanted = query.get(k) or (context.get(k) if k == "league" else None)
        if not wanted or (player and k == "author"):
            continue
        if k not in entry:
            if k != "league" or player:
                unknown.append(k)
            continue
        normalize = skill_key if k == "skill" else str.casefold
        if normalize(wanted) == normalize(entry[k]):
            reasons.append(k)
        else:
            rejected.append(k)
    if "class" in context:
        allowed = {entry[k].casefold() for k in ("class", "ascendancy") if k in entry}
        if context["class"].casefold() in allowed:
            reasons.append("character-class")
        elif len(allowed) == 2:
            rejected.append("character-class")
        else:
            unknown.append("character-class")
    level = context.get("level", query.get("level"))
    distance = None
    if level is not None:
        if player:
            distance = abs(entry["level"] - level)
        elif not {"minLevel", "maxLevel"} & entry.keys():
            unknown.append("level-range")
        elif entry.get("minLevel", 1) <= level <= entry.get("maxLevel", 100):
            reasons.append("level-range")
        else:
            rejected.append("level-range")
    budget, cost = query.get("budget"), entry.get("cost")
    if budget:
        if not cost or budget["currency"].casefold() != cost["currency"].casefold():
            unknown.append("cost")
        elif cost["amount"] > budget["amount"]:
            rejected.append("over-budget")
        else:
            reasons.append("within-budget")
    main = skill_key(entry.get("skill", ""))
    if main and main not in aliases["skill"]:
        unknown.append("skill-name")
    skills = {skill_key(x) for x in context.get("skills", [])}
    shared = sorted(skills & ({main} | {skill_key(x) for x in entry.get("skills", [])}))
    owned = item_keys(query.get("owned", [])) | item_keys(context.get("owned", []))
    required = item_keys(entry.get("required", []))
    items = item_keys(entry.get("items", [])) | required
    like_items = sorted(items & item_keys(context.get("items", [])))
    affected = set()
    for check in checks["sources"]:
        if "affected" in check and version(query.get("patch"), check["patch"]) in (
            "same",
            "series",
        ):
            affected.update({skill_key(s) for s in check["affected"]} & {main})
            affected.update(item_keys(check["affected"]) & items)
        if level is not None and level < check.get("minLevel", 1):
            if check.get("skill", "").casefold() == main and main:
                rejected.append("skill-min-level")
            if check.get("item", "").casefold() in required:
                rejected.append("item-min-level")
    if affected:
        unknown.append("review-patch-change")
    if query["mode"] == "similar" and not (shared or like_items):
        rejected.append("no-shared-skill-or-item")
    goals = names(query.get("goals", []))
    hits = sorted(goals & names(entry.get("goals", [])))
    if goals - set(hits):
        unknown.append("goals")
    if required - owned:
        unknown.append("required-items-unconfirmed")
    details = {
        "id": key,
        "source": provider,
        "entry": entry,
        "patchMatch": patch,
        "patchChanges": sorted(affected),
        "matches": reasons,
        "unknown": unknown,
        "excludedBy": rejected,
        "sharedSkills": shared,
        "sharedItems": like_items,
        "observedOwned": sorted(items & owned),
        "requiredUnconfirmed": sorted(required - owned),
        "goalMatches": hits,
        "levelDistance": distance,
    }
    return details


def rank(row):
    # A deterministic ordering of evidence, never a confidence percentage.
    return (
        "saved-only" in row["unknown"],
        {"same": 0, "series": 1, "unknown": 2}[row["patchMatch"]],
        -len(row["matches"]),
        -len(row["goalMatches"]),
        len(row["requiredUnconfirmed"]),
        -len(row["observedOwned"]),
        -len(row["sharedSkills"]),
        -len(row["sharedItems"]),
        row["levelDistance"] or 0,
        len(row["unknown"]),
        row["id"],
    )


def search(request, query, context):
    checks, aliases = verification(request.get("checks", []), query)
    gaps = request.get("gaps", [])
    require(isinstance(gaps, list) and len(gaps) <= 30)
    for gap in gaps:
        fields(gap, ["source", "reason"])
        require(label(gap["source"]) in SOURCES)
        label(gap["reason"], 160)
    entries = request.get("entries", [])
    require(isinstance(entries, list) and len(entries) <= 150)
    require(type(request.get("includeSaved", False)) is bool)
    saved = (
        read_collection(location(), validate_entry)
        if request.get("includeSaved")
        else None
    )
    records = {}
    for entry in entries:
        provider = validate_entry(entry)
        key = identity(entry)
        if key in records:
            previous = records[key][0]
            require(
                {**previous, "url": entry["url"]} == entry
                or utc(previous["observedAt"]) != utc(entry["observedAt"]),
                "CONFLICTING_EVIDENCE",
            )
            if utc(previous["observedAt"]) >= utc(entry["observedAt"]):
                continue
        records[key] = (entry, provider, False)
    bookmarks = saved["bookmarks"] if saved else {}
    for key, row in bookmarks.items():
        if not row["archived"]:
            records.setdefault(
                key, (row["entry"], source(row["entry"]["url"])[0], True)
            )
    result = {
        "guides": [],
        "players": [],
        "excluded": [],
        "verification": checks,
        "gaps": gaps,
        "collectionRead": saved is not None,
        "scope": "supplied-evidence",
    }
    if "fetchedAt" in context:
        result["profileFetchedAt"] = context["fetchedAt"]
        result["profileCoverage"] = context["coverage"]
    for key, (entry, provider, historical) in records.items():
        row = compare(entry, provider, query, context, checks, aliases, historical)
        if key in bookmarks:
            row["bookmark"] = (
                "following"
                if saved["following"] == key
                else ("archived" if bookmarks[key]["archived"] else "saved")
            )
            if bookmarks[key]["archived"]:
                row["excludedBy"].append("archived")
        group = "players" if provider in PLAYERS else "guides"
        result["excluded" if row["excludedBy"] else group].append(row)
    for group in ("guides", "players"):
        result[group].sort(key=rank)
    return result


def run(request):
    require(isinstance(request, dict))
    op = request.get("op")
    if op == "inspect":
        return inspect_page(request)
    if op == "list":
        fields(request, ["op"])
        return read_collection(location(), validate_entry)
    if op in ("save", "follow", "archive"):
        return update(request, validate_entry)
    require(op in ("plan", "search"), "INVALID_BUILD_OPERATION")
    options = ["profile", "reference"]
    if op == "search":
        options.extend(["entries", "checks", "gaps", "includeSaved"])
    fields(request, ["op", "query"], options)
    query, context = criteria(request)
    if op == "plan":
        terms = query.copy()
        if context.get("skills") and query["mode"] == "similar":
            terms.setdefault("skill", context["skills"][0])
        return plan(terms)
    return search(request, query, context)


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as exc:
        raise SystemExit(json.dumps({"error": exc.detail})) from None
    except OSError:
        raise SystemExit(json.dumps({"error": {"code": "COLLECTION_IO"}})) from None
