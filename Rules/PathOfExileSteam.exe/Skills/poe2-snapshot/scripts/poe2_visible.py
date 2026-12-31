"""Read-only visible inventory handoff. This reader never initiates a trade."""
import json
import tempfile
from pathlib import Path

from poe2_evidence import number, require, utc
from poe2_paths import state_root
from poe2_visible_names import enrich, load_index, name_coverage
from poe2_ui import check_catalog

ACTIONS = {"stash": "poe2/snapshot", "backpack": "poe2/backpack-audit", "shop": "poe2/merchant-list"}


def save(path, data):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        tmp = Path(f.name)
        try:
            f.write(json.dumps(data, ensure_ascii=False, allow_nan=False).encode())
            f.close()
            tmp.replace(path)
        finally:
            tmp.unlink(missing_ok=True)


def verify_items(items, rows, columns):
    require(isinstance(items, list) and 0 < len(items) <= rows * columns, "VISIBLE_COUNT")
    occupied = set()
    for it in items:
        r, c = it["row"], it["column"]
        w, h = it["width"], it["height"]
        require(number(w, 1, 2) and number(h, 1, 4) and number(r, 1, rows-h+1)
                and number(c, 1, columns-w+1) and it["metadataKey"] and "fingerprint" not in it
                and it["missing"] and ("affixes" not in it or it["identification"] == "IDENTIFIED"),
                "VISIBLE_ITEM")
        area = {(y, x) for y in range(r, r+h) for x in range(c, c+w)}
        require(not occupied.intersection(area), "VISIBLE_OVERLAP")
        occupied.update(area)
    return len(occupied)


def verify_page(page):
    kind = page["layout"]
    items = page["items"]
    if kind in ("NORMAL", "QUAD"):
        size = 24 if kind == "QUAD" else 12
        return verify_items(items, size, size)
    require(kind in ("CURRENCY", "FRAGMENTS", "SOCKETABLES", "WAYSTONES", "GEMS_VISIBLE"),
            "VISIBLE_LAYOUT")
    groups = {}
    for it in items:
        section = it.get("section", 1)
        require(number(section, 1, {"FRAGMENTS": 3, "SOCKETABLES": 5}.get(kind, 1)), "VISIBLE_SECTION")
        trial = kind == "FRAGMENTS" and section == 3
        group = it.get("trialGroup" if trial else "group", 1)
        subpage = it.get("trialPage" if trial else "page", 1)
        require(number(group, 1, 2 if trial else 16 if kind == "WAYSTONES" else 9)
                and number(subpage, 1, 6) and it["width"] == it["height"] == 1, "VISIBLE_SLOT")
        groups.setdefault((section, group, subpage), []).append(it)
    if page["result"] == "COMPLETE":
        require(not page["unresolved"] and bool(items), "VISIBLE_EMPTY")
        if kind == "GEMS_VISIBLE":
            require(page["reportedCount"] == len(items), "VISIBLE_GEM_COUNT")
        for section in page.get("sections", []):
            for g in section.get("groups", []):
                n = sum(len(v) for k, v in groups.items() if k[:2] == (section["section"], g["group"]))
                require(n == g["count"] == g["identified"] and g["status"] == "COMPLETE", "VISIBLE_GROUP_COUNT")
            for g, count in enumerate(section.get("trialCounts", []), 1):
                require(sum(len(v) for k, v in groups.items() if k[:2] == (3, g)) == count, "VISIBLE_TRIAL_COUNT")
    return sum(verify_items(v, 64 if kind == "GEMS_VISIBLE" else 24, 12) for v in groups.values())


class Pages:
    def __init__(self, folder, index=None):
        self.index = index
        self.folder = folder
        self.pages = {}
        self.page = None
        self.part = 0

    def receive(self, event, ref):
        if event["type"] != "action.poe2.snapshot-page":
            return
        chunk = event["payload"]
        i, part, field, data = (chunk[k] for k in ("index", "part", "field", "data"))
        require(number(i, 1, 24) and i not in self.pages and part == self.part, "VISIBLE_ORDER", ref)
        if part == 0:
            require(field == "header" and data["index"] == i and data.get("items") in (None, [])
                    and data.get("unresolved") in (None, []), "VISIBLE_HEADER", ref)
            self.page = data
        elif field == "commit":
            page = self.page
            require(i == page["index"] and data == {k: len(page[k]) for k in ("items", "unresolved")
                                                     if page.get(k) is not None}, "VISIBLE_COUNTS", ref)
            if page["source"] == "process-memory":
                page["occupied"] = verify_page(page)
            enrich(page, self.index)
            self.pages[i] = page
            save(self.folder / f"tab-{i}.json", {"invocationId": ref, "page": page})
            self.part, self.page = 0, None
            return
        else:
            require(field in ("items", "unresolved") and self.page["index"] == i
                    and isinstance(data, list) and 1 <= len(data) <= 8, "VISIBLE_CHUNK", ref)
            self.page[field].extend(data)
        self.part += 1


def observe(kind, capture, *, stream, prices=False):
    require(not prices or kind == "shop", "VISIBLE_PRICES_TARGET")
    rule, fg = capture["rule"], capture["foreground"]
    pid = fg["process_id"]
    require(number(pid) and rule["schemaVersion"] == 7 and rule["status"] == "matched"
            and rule["id"] == fg["executable_name"] == stream.RULE, "VISIBLE_FOREGROUND")
    action = ACTIONS[kind]
    check_catalog(action, rule, utc(capture["created_at"]))
    root = state_root() / "visible_content"
    require(not root.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    folder = Path(tempfile.mkdtemp(prefix=kind+"-", dir=root))
    pages = Pages(folder, load_index())
    args = {"expectedProcessId": pid}
    if kind == "stash":
        from poe2_snapshot import copy_modifier
        args.update(visibleContent=True, modifier=copy_modifier())
        coverage = name_coverage(pages.index)
        if coverage:
            args["nameCoverage"] = coverage
    else:
        args["mode"] = "VISIBLE_CONTENT"
    if prices:
        args["readPrices"] = True

    def accepted(ref, cursor, version):
        save(folder/"accepted.json", dict(invocationId=ref, cursor=cursor, ruleVersion=version, action=action))
    report = stream.invoke(action, args, reviewed_rule=rule, on_event=pages.receive, on_accepted=accepted)
    result = report["output"]
    require(result["processId"] == pid, "VISIBLE_PID")
    if kind == "stash":
        indexes = list(range(1, result["tabCount"]+1))
        require(result["result"] == "DELIVERED" and result["delivered"] == indexes
                and sorted(pages.pages) == indexes and pages.page is None, "VISIBLE_INCOMPLETE")
        tabs = [pages.pages[i] for i in indexes]
        full = all(p["result"] == "COMPLETE" and p["source"] == "process-memory" and p["items"]
                   and not p.get("unresolved") for p in tabs)
        result = dict(result, tabs=tabs, coverage="COMPLETE" if full else "PARTIAL",
                      itemCount=sum(len(p.get("items") or []) for p in tabs),
                      fieldCoverage="PARTIAL" if any(it.get("missing") for p in tabs
                                                     for it in p.get("items") or []) else "COMPLETE")
    else:
        require(result["surface"] == kind.upper(), "VISIBLE_SURFACE")
        if result["source"] == "process-memory":
            result["occupied"] = verify_items(result["items"], 5 if kind == "backpack" else 12, 12)
            enrich(result, pages.index)
    path = folder / (kind + ".json")
    save(path, dict(result, invocationId=report["invocationId"], ruleVersion=report["ruleVersion"]))
    return {"invocationId": report["invocationId"], "json_path": str(path), "source": result["source"]}
