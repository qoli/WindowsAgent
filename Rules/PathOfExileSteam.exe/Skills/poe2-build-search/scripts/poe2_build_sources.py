"""Public source routes and evidence extraction for the Harness. No network I/O."""

import re
from hashlib import sha256
from urllib.parse import parse_qsl, unquote, urlencode, urlsplit

from poe2_evidence import fields, require, utc

# A directory is a discovery lead. Only individual guides and observed player
# rows can be ranked. The Harness must open the original before citing it.
SOURCES = {
    "mobalytics": "mobalytics.gg/poe-2/builds",
    "maxroll": "maxroll.gg/poe2/build-guides",
    "vault": "www.poe-vault.com/poe2",
    "ninja": "poe.ninja/poe2/builds",
    "top": "mobalytics.gg/poe-2/top-characters",
    "ggg": "pathofexile2.com/community/post",
    "db": "poe2db.tw/tw",
}
ROUTES = (
    ("mobalytics", r"mobalytics\.gg/poe-2/builds/[\w-]+"),
    ("maxroll", r"maxroll\.gg/poe2/build-guides/[\w-]+"),
    ("vault", r"(?:www\.)?poe-vault\.com/poe2/[\w-]+/[\w-]+/[\w-]+"),
    ("ninja", r"poe\.ninja/poe2/builds/[\w-]+/character/[^/]+/[^/]+"),
    ("ninja", r"poe\.ninja/poe2/profile/[^/]+/[\w-]+/character/[^/]+"),
    ("top", r"mobalytics\.gg/poe-2/top-characters(?:/[\w-]+)*"),
    ("ggg", r"(?:www\.)?pathofexile2\.com/community/post/[0-9]+"),
    ("ggg", r"(?:www\.)?pathofexile\.com/forum/view-thread/[0-9]+"),
    ("db", r"poe2db\.tw/(?:tw|us)/[\w'()-]+"),
    ("pob", r"pobb\.in/[A-Za-z0-9_-]+"),
)
PLAYERS = {"ninja", "top"}
CHECKS = {"ggg", "db"}
PATCH = r"[0-9]+\.[0-9]+(?:\.[0-9]+[a-z]?)?"
UUID = r"[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}"


def label(value, limit=120):
    require(
        isinstance(value, str)
        and 0 < len(value) <= limit
        and value.strip() == value
        and value.isprintable()
    )
    return value


def source(url):
    """Return the provider and canonical identity. Keep the original URL for navigation."""
    label(url, 1024)
    require(
        re.match(r"^https://[a-z0-9.-]+/", url) and not re.search(r"\s|\\", url),
        "INVALID_SOURCE_URL",
    )
    parts = urlsplit(url)
    path = unquote(parts.path).rstrip("/")
    require(
        not re.search(r"[\s\\?#%]|\uFFFD", path)
        and path.isprintable()
        and path.count("/") == parts.path.rstrip("/").count("/")
        and not set(path.split("/")) & {".", ".."},
        "INVALID_SOURCE_URL",
    )
    key = parts.netloc + path
    provider = next((name for name, regex in ROUTES if re.fullmatch(regex, key)), None)
    require(provider, "UNSUPPORTED_SOURCE")
    # Only the active variant is part of the identity. Do not accept signed
    # links, tracking parameters, or arbitrary destinations in a query.
    if parts.query:
        params = parse_qsl(parts.query, keep_blank_values=True)
        require(
            provider == "mobalytics"
            and len(params) == 1
            and re.fullmatch(r"ws-[\w-]+", params[0][0])
            and re.fullmatch(
                r"activeVariantId,(?:" + UUID + r"|[0-9]{1,6}|default-variant)",
                params[0][1],
            ),
            "INVALID_VARIANT_URL",
        )
        key += "?" + urlencode(params)
    require(re.fullmatch(r"[\w-]*", parts.fragment), "INVALID_SOURCE_URL")
    return provider, key.removeprefix("www.")


def passive_spec(variant, title):
    """Normalize the selected nodes, independently of the author's priority order."""
    tree = variant.get("passiveTree")
    branches = {
        "mainTree": "main",
        "set1Tree": "weapon_set_1",
        "set2Tree": "weapon_set_2",
        "ascendancyTree": "ascendancy",
    }
    if isinstance(tree, dict) and "set3Tree" in tree:
        branches["set3Tree"] = "weapon_set_3"
    require(
        isinstance(tree, dict)
        and {k for k in tree if k.endswith("Tree")} == branches.keys(),
        "INCOMPLETE_PASSIVE_TREE",
    )

    def node_id(slug):
        match = re.fullmatch(r"node-([0-9]+)", slug)
        require(match, "INVALID_PASSIVE_NODE")
        return int(match[1])

    groups, priorities = {}, {}
    for key, group in branches.items():
        branch = tree[key]
        require(
            isinstance(branch, dict) and "selectedSlugs" in branch,
            "INCOMPLETE_PASSIVE_TREE",
        )
        slugs = branch["selectedSlugs"]
        require(slugs is None or isinstance(slugs, list), "INVALID_PASSIVE_TREE")
        groups[group] = [node_id(s) for s in slugs or []]
        if branch.get("priorityList"):
            priorities[group] = [
                dict(node, node_id=node_id(node["slug"]))
                for node in branch["priorityList"]
            ]
    nodes = list(dict.fromkeys(n for ids in groups.values() for n in ids))
    require(nodes, "EMPTY_PASSIVE_TREE")
    return {
        "id": variant["id"],
        "title": title,
        "tree_version": tree.get("treeVersion"),
        "allocated_node_count": len(nodes),
        "allocated_node_ids": nodes,
        "node_groups": groups,
        "priority_lists": priorities,
        "attribute_nodes": tree.get("attributeNodes"),
        "choice_nodes": tree.get("choiceNodes"),
        "coins": tree.get("coins"),
        "socketed_items": tree.get("jewels"),
    }


def skill_targets(gems):
    """Each priority must resolve to its own socket group, even for repeated supports."""
    links = {
        (g["activeSkill"]["gemSlug"], sub["gemSlug"]): (g, sub)
        for g in gems["gems"]
        for sub in g["subSkills"] or []
    }
    require(
        len(links) == sum(len(g["subSkills"] or []) for g in gems["gems"]),
        "AMBIGUOUS_GUIDE_LINK",
    )
    targets = []
    for rank, gem in enumerate(gems["priorityGems"] or [], 1):
        key = (gem["parentActiveSkillGemSlug"], gem["gemSlug"])
        require(key in links, "INVALID_GUIDE_LINK")
        group, sub = links.pop(key)
        kind = gem["gemType"]
        require(
            kind in ("ACTIVE", "SUPPORT") and sub.get("gemType", "SUPPORT") == kind,
            "INVALID_GUIDE_LINK",
        )
        step = dict(skill=group["activeSkill"]["name"], priority=rank)
        step["socketedActive" if kind == "ACTIVE" else "support"] = gem["name"]
        if group["weaponSet"]:
            step["weaponSet"] = int(group["weaponSet"].removeprefix("set"))
        targets.append(step)
    require(not links, "INCOMPLETE_GUIDE_LINKS")
    return targets


def guide_items(slots):
    equipped, unarmed = [], []
    for slot, value in slots.items():
        if not value or slot in ("priorityList", "chakras"):
            continue
        entries = value.items() if slot in ("mainHand", "offHand") else [(None, value)]
        for weapon, item in entries:
            if item and item.get("commonItem"):
                equipped.append({"slot": slot, "weapon_set": weapon, **item})
            elif item and item.get("providedSkill"):
                unarmed.append({"slot": slot, "weapon_set": weapon, **item})
    return equipped, unarmed


def guide_report(doc, notes):
    """Project the reviewed public document into a character-independent guide."""
    require(isinstance(notes, dict), "INVALID_GUIDE_NOTES")
    url, active = doc["url"], doc["activeId"]
    require(source(url)[0] == "mobalytics", "UNSUPPORTED_GUIDE")
    utc(doc["observedAt"])
    utc(doc["updatedAt"])
    query = parse_qsl(urlsplit(url).query)
    labels = {v["id"]: label(v["title"]) for v in doc["labels"]}
    values = {v["id"]: v for v in doc["values"]}
    require(
        len(labels) == len(doc["labels"]) == len(doc["values"]) == len(values)
        and labels.keys() == values.keys()
        and active in labels
        and (
            not query
            or (
                query[0][0].endswith(doc["variantKey"])
                and query[0][1] == "activeVariantId," + active
            )
        ),
        "GUIDE_VARIANT_MISMATCH",
    )
    specs = {i: passive_spec(values[i], title) for i, title in labels.items()}
    chosen = specs.pop(active)
    current = values[active]
    gems, slots = current["skillGems"], current["equipment"]
    equipped, unarmed = guide_items(slots)
    tags = {t["groupSlug"]: t["name"] for t in doc["tags"]}
    identity = {k: tags.get(k) for k in ("class", "ascendancy", "patch")}
    return {
        "schema_version": "poe2.guide_report.v1",
        "report_type": "mobalytics_guide",
        "title": label(doc["title"], 220),
        "author": doc["author"],
        "url": url,
        "observedAt": doc["observedAt"],
        "variant": labels[active],
        "metadata": {k: doc[k] for k in ("id", "version", "updatedAt", "activeId")},
        "build_identity": identity,
        "loadout_sets": {
            "tree_specs": len(labels),
            "skill_sets": len(values),
            "item_sets": len(values),
            "variants": doc["labels"],
        },
        "passive_tree": {
            "active_spec": chosen,
            "other_specs": list(specs.values()),
        },
        "skills": {
            "active_skill_groups": gems["gems"],
            "active_gem_details": gems["priorityGems"],
            "requirements": gems["gemRequirements"],
            "other_sets": {i: v["skillGems"] for i, v in values.items() if i != active},
        },
        "items": {
            "active_item_slots": [
                {
                    "slot": r["slot"],
                    "weapon_set": r["weapon_set"],
                    "name": r["commonItem"]["name"],
                }
                for r in equipped
            ],
            "active_item_interpreted_details": equipped,
            "unarmed_skills": unarmed,
            "priority_list": slots.get("priorityList"),
            "chakras": slots.get("chakras"),
            "other_sets": {i: v["equipment"] for i, v in values.items() if i != active},
        },
        "skill_targets": skill_targets(gems),
        "notes": notes,
    }


def identity(entry):
    provider, key = source(entry["url"])
    if provider == "top":
        key += "|" + label(entry.get("row"))
    key += "|" + entry.get("variant", "").casefold() + "|" + entry.get("patch", "")
    return sha256(key.encode()).hexdigest()[:20]


def plan(query):
    # Public search terms are deliberately separate from the private profile,
    # league, inventory, free-form notes, build URLs and budget.
    terms = [query.get(k, "") for k in ("skill", "class", "ascendancy")]
    for term in [*terms, query.get("author", "")]:
        require(re.fullmatch(r"[\w '().-]*", term), "INVALID_SEARCH_TERM")
    topic = " ".join(filter(None, terms))
    stage = {"campaign": "leveling", "endgame": "endgame"}.get(query.get("stage"), "")
    searches = []
    for name, site in SOURCES.items():
        words = [topic]
        if name == "ggg":
            words = ["Path of Exile 2", query.get("patch"), "patch notes"]
        elif name == "db":
            if not query.get("skill"):
                continue
            words = [query["skill"]]
        elif name not in PLAYERS:
            words += [stage, query.get("patch"), query.get("author")]
        searches.append(
            {"source": name, "query": " ".join(filter(None, ["site:" + site, *words]))}
        )
    return {"searches": searches, "collection": "local-only"}


def inspect_page(request):
    """Extract review hints from visible page text. Never promote hints to verified facts."""
    fields(request, ["op", "url", "observedAt", "text"])
    provider, _ = source(request["url"])
    require(provider != "pob", "PRIVATE_REFERENCE_ONLY")
    utc(request["observedAt"])
    text = request["text"]
    require(isinstance(text, str) and 1 <= len(text) <= 300000, "INVALID_PAGE")
    if re.search(
        r"just a moment\.\.\.|requires javascript|access denied|verify you are human|正在執行安全驗證",
        text[:1200],
        re.I,
    ):
        require(False, "SOURCE_BLOCKED")
    lines = [s.strip(" \t#*") for s in text.splitlines()]
    result = {k: request[k] for k in ("url", "observedAt")}
    result["source"] = provider
    if provider in PLAYERS:
        rows = re.findall(r"(?im)^Level[ \t]+(\d{1,3})[ \t]+([^\n|]{1,60})$", text)
        require(len(rows) == 1 and 1 <= int(rows[0][0]) <= 100, "PLAYER_ROW_NEEDED")
        result.update(level=int(rows[0][0]), ascendancy=label(rows[0][1].strip()))
    elif provider == "ggg":
        require(re.search(r"Path of Exile (?:2|II)\b", text, re.I), "POE2_PATCH_NEEDED")
        found = re.search(
            r"(?:Patch Notes|Content Update|Patch|Update)\s+(" + PATCH + r")\b"
            r"|\b(" + PATCH + r")\s+(?:Patch Notes|Hotfix)",
            text,
            re.I,
        )
        require(found, "POE2_PATCH_NEEDED")
        result["patch"] = found[1] or found[2]
    elif provider == "db":
        name = unquote(
            urlsplit(request["url"]).path.rstrip("/").split("/")[-1]
        ).replace("_", " ")
        require(name in lines, "SKILL_NAME_NEEDED")
        result["englishName"] = name
    else:
        require(
            re.search(r"(?i)\b(?:build|guide|leveling|levelling)\b", text),
            "GUIDE_NEEDED",
        )
        if re.search(
            r"do not recommend playing this build|no longer recommend|outdated build|build is outdated",
            text,
            re.I,
        ):
            result["status"] = "withdrawn"
        found = re.search(r"(?i)(?:\[|patch\s+)(" + PATCH + r")\b", text[:3000])
        if found:
            result["patch"] = found[1]
        variants = []
        for line in dict.fromkeys(lines):
            m = re.fullmatch(
                r"(?:(?:lvl?\.?|levels?)\s*)?(\d{1,3})\s*(?:[-–]\s*(\d{1,3})|\+)"
                r"(?:\s*/\s*act\s*\d+)?",
                line,
                re.I,
            )
            if m and 1 <= int(m[1]) <= int(m[2] or "100") <= 100:
                variants.append(
                    {
                        "variant": line,
                        "minLevel": int(m[1]),
                        **({"maxLevel": int(m[2])} if m[2] else {}),
                    }
                )
        result["variants"] = variants[:30]
    return {"hints": result, "needsReview": True}
