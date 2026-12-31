"""Read-only visible inventory handoff. This reader never initiates a trade."""
import hashlib
import json
import re
import tempfile
from pathlib import Path

from poe2_evidence import number, require, utc
from poe2_paths import state_root
from poe2_rule import generation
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
        if not items and page["result"] == "PARTIAL" and page.get("unresolved"):
            return None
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
                occupied = verify_page(page)
                if page.get("unresolved") and not page.get("items"):
                    page["occupied"] = None
                else:
                    page["occupied"] = occupied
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


# The old and new packages share the page chunk contract. Only the audited
# pair can import a pre-continuation failure with its private terminal log.
IMPORT_PAIR = (
    "949d9bb8aee0be67794084126ff0d9bea9bc0468a29bf1153f9801634583fcbb",
    "0a0cfaf093f29155d5244ad5a9ee93ee7d532d10f0815957e95aa4958a9db42b",
)


# v48 sealed page chunks remain compatible with the mounted collection reader.
MOUNTED_IMPORT = (IMPORT_PAIR[1], "3936b18232f52d3bd27ac3e874b94802ee4a318f1d11226ce7a1eefd64e89931")


COUNT_IMPORT = (MOUNTED_IMPORT[1], "b3ed82d94e2e21e2a052a0aba3c564bb92f8fe40a4372ff70c2f16b931f29f17")


LABEL_IMPORT = (COUNT_IMPORT[1], "5668cea981bc6a4025b4e75af3cd24a087895d5abf2ab39dfb0e7bb1304b6a60")


def complete(page):
    return (page["result"] == "COMPLETE" and page["source"] == "process-memory"
            and bool(page.get("items")) and not page.get("unresolved"))


def private_bytes(path, limit=2 << 20):
    require(path.is_file() and not path.is_symlink() and path.stat().st_size <= limit, "VISIBLE_FILE")
    return path.read_bytes()


def load_prior(folder, evidence, accepted, pid):
    # Old failed invocations have no stash.json. Never import from a
    # cancellation, an uncertain input or an unbound set of JSON files.
    require(re.fullmatch(r"[A-Za-z0-9_-]{1,96}", evidence), "VISIBLE_EVIDENCE")
    base = state_root().parent/"Rules"/"PathOfExileSteam.exe"/"tmp"
    run = base/evidence
    require(not run.is_symlink() and run.resolve().parent == base.resolve(), "VISIBLE_EVIDENCE")
    terminal = json.loads(private_bytes(run/"terminal.json"))
    log = [json.loads(x) for x in private_bytes(run/"timeline.jsonl").splitlines()]
    ref = accepted["invocationId"]
    require(terminal["invocationId"] == ref and terminal["ruleVersion"] == accepted["ruleVersion"]
            and terminal["actionId"] == accepted["action"] == ACTIONS["stash"]
            and terminal["ruleId"] == "PathOfExileSteam.exe" and terminal["state"] == "FAILED"
            and terminal["watch"]["afterCursor"] == accepted["cursor"]
            and log and log[-1]["type"] == "action.failed" and log[-1]["payload"]["error"] == terminal["error"]
            and terminal["error"].startswith(tuple("child Action poe2/stash-page-read failed: child Action "
                "poe2/stash-page-memory failed: "+code+" at executing-script:"
                for code in ("PAGE_FIXED_PANEL", "PAGE_SPECIAL_SELECTION"))), "VISIBLE_TERMINAL")
    sheet = json.loads(private_bytes(folder/"character.json"))
    require(sheet["invocationId"] == ref and sheet["generation"] == generation(accepted["ruleVersion"])
            and sheet["status"] == "TITLE_VERIFIED" and sheet["processId"] == pid
            and sheet["sha256"] == hashlib.sha256(private_bytes(folder/"character.png", 6 << 20)).hexdigest()
            and log[0]["type"] == "action.poe2.character-frame"
            and all(sheet[k] == log[0]["payload"][k] for k in ("processId","crop","openedAt","source")),
            "VISIBLE_CHARACTER_BINDING")
    cursor, count, active, pages = accepted["cursor"], None, None, {}
    for event in log:
        require(event["sequence"] > cursor, "VISIBLE_SEQUENCE")
        cursor = event["sequence"]
        if event["type"] != "action.poe2.snapshot":
            continue
        data = event["payload"]
        phase, i = data["phase"], data["index"]
        if phase == "OPEN":
            require(count is None and number(data["count"], 1, 24), "VISIBLE_COUNT")
            count = data["count"]
        if phase == "SCAN":
            require(active is None and count and number(i, 1, count) and i not in pages, "VISIBLE_ORDER")
            active = (i, data["reason"])
        if phase == "VERIFY":
            doc = json.loads(private_bytes(folder/f"tab-{i}.json", 32 << 20))
            page = doc["page"]
            require(active == (i, page["layout"]) and doc["invocationId"] == ref and page["index"] == i
                    and page["result"] == data["reason"] and len(page["items"]) == data["count"]
                    and utc(sheet["capturedAt"]) < utc(page["capturedAt"]) <= utc(page["verifiedAt"])
                    <= utc(event["committedAt"]), "VISIBLE_SEAL")
            pages[i] = page
            active = None
    require(active is not None and pages, "VISIBLE_NO_GAPS")
    return count, active, pages


def resume_plan(root, key, evidence, rule, pid):
    require(re.fullmatch(r"stash-[A-Za-z0-9_-]{1,80}", key), "VISIBLE_PARENT")
    folder = root/key
    require(folder.is_dir() and not folder.is_symlink(), "VISIBLE_PARENT")
    accepted = json.loads(private_bytes(folder/"accepted.json"))
    old = generation(accepted["ruleVersion"])
    if evidence is not None:
        require((old, generation(rule)) == IMPORT_PAIR, "VISIBLE_VERSION")
        count, active, pages = load_prior(folder, evidence, accepted, pid)
    else:
        require(old == generation(rule) or (old, generation(rule)) in (MOUNTED_IMPORT, COUNT_IMPORT, LABEL_IMPORT), "VISIBLE_VERSION")
        raw = private_bytes(folder/"stash.json", 32 << 20)
        seal = json.loads(private_bytes(folder/"sealed.json"))
        doc = json.loads(raw)
        require(hashlib.sha256(raw).hexdigest() == seal["sha256"]
                and doc["processId"] == pid and doc["ruleVersion"] == accepted["ruleVersion"]
                and doc["invocationId"] == accepted["invocationId"] and accepted["action"] == ACTIONS["stash"]
                and doc["source"] == "VISIBLE_CONTENT" and doc["coverage"] == "PARTIAL", "VISIBLE_PARENT")
        count = doc["tabCount"]
        selected = doc["lastSelected"]
        require(number(selected,1,count), "VISIBLE_SELECTION")
        require(number(count,1,24) and [p["index"] for p in doc["tabs"]] == list(range(1,count+1)),
                "VISIBLE_PARENT_PAGES")
        pages = {p["index"]:p for p in doc["tabs"]}
        active = (selected, pages[selected]["layout"])
    kept = {}
    for i, page in pages.items():
        if complete(page):
            require(verify_page(page) == page["occupied"], "VISIBLE_PARENT_COVERAGE")
            kept[i] = dict(page, provenance=page.get("provenance", {
                "invocationId":accepted["invocationId"], "generation":old}))
    todo = [i for i in range(1, count+1) if i not in kept]
    require(todo and kept and number(active[0],1,count), "VISIBLE_NO_RESUMABLE_GAPS")
    return dict(tabCount=count, selected=active[0], layout=active[1], pages=todo), kept


def seal_stash(folder, data):
    path = folder/"stash.json"
    save(path, data)
    if data.get("coverage") == "PARTIAL":
        save(folder/"sealed.json", dict(sha256=hashlib.sha256(path.read_bytes()).hexdigest()))


def observe(kind, capture, *, stream, prices=False, on_character=None, resume=None, prior=None):
    require(resume is None or (kind == "stash" and not on_character), "VISIBLE_RESUME_TARGET")
    require(not on_character or kind == "stash", "VISIBLE_CHARACTER_TARGET")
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
    selection, inherited = resume_plan(root, resume, prior, rule, pid) if resume is not None else (None, {})
    folder = Path(tempfile.mkdtemp(prefix=kind+"-", dir=root))
    pages = Pages(folder, load_index())
    args = {"expectedProcessId": pid}
    if kind == "stash":
        args.update(visibleContent=True)
        if selection:
            args.update(visibleSelection=selection)
        if on_character:
            args["includeCharacter"] = True
        coverage = name_coverage(pages.index)
        if coverage:
            args["nameCoverage"] = coverage
    else:
        args["mode"] = "VISIBLE_CONTENT"
    if prices:
        args["readPrices"] = True

    sheet_ref = persist_sheet = None

    def accepted(ref, cursor, version):
        nonlocal sheet_ref
        if on_character:
            require(generation(version) == generation(rule), "VISIBLE_CHARACTER_VERSION", ref)
            sheet_ref = ref
        save(folder/"accepted.json", dict(invocationId=ref, cursor=cursor, ruleVersion=version, action=action))
    def receive(event, ref):
        nonlocal persist_sheet
        if event["type"] == "action.poe2.character-frame":
            require(on_character is not None and sheet_ref == ref, "VISIBLE_UNEXPECTED_SHEET", ref)
            persist_sheet = on_character(event["payload"], ref)
        elif (on_character and event["type"] == "action.poe2.snapshot"
              and event["payload"]["phase"] == "CHARACTER" and event["payload"]["reason"] == "TITLE_VERIFIED"):
            require(sheet_ref == ref and persist_sheet is not None, "VISIBLE_CHARACTER_ORDER", ref)
            persist_sheet(folder)
            persist_sheet = None
        else:
            pages.receive(event, ref)

    report = stream.invoke(action, args, reviewed_rule=rule, on_event=receive, on_accepted=accepted)
    result = report["output"]
    require(result["processId"] == pid, "VISIBLE_PID")
    if kind == "stash":
        indexes = list(range(1, result["tabCount"]+1))
        require(result["result"] == "DELIVERED" and result["delivered"] == (selection["pages"] if selection else indexes)
                and (not selection or result["tabCount"] == selection["tabCount"])
                and sorted(pages.pages) == result["delivered"] and pages.page is None, "VISIBLE_INCOMPLETE")
        last = next(reversed(pages.pages))
        if inherited:
            for tab in pages.pages.values():
                tab["provenance"] = dict(invocationId=report["invocationId"], generation=generation(rule))
            result = dict(result, parent=resume, inherited=sorted(inherited), observationScope="MULTI_INVOCATION")
            result.update(segmentDelivered=result["delivered"], delivered=indexes)
        merged = inherited | pages.pages
        tabs = [merged[i] for i in indexes]
        full = all(complete(p) for p in tabs)
        result.update(lastSelected=last, missingPages=[p["index"] for p in tabs if not complete(p)])
        result = dict(result, tabs=tabs, coverage="COMPLETE" if full else "PARTIAL",
                      itemCount=sum(len(p.get("items") or []) for p in tabs),
                      fieldCoverage="PARTIAL" if not full or any(it.get("missing") for p in tabs
                                                     for it in p.get("items") or []) else "COMPLETE")
    else:
        require(result["surface"] == kind.upper(), "VISIBLE_SURFACE")
        if result["source"] == "process-memory":
            result["occupied"] = verify_items(result["items"], 5 if kind == "backpack" else 12, 12)
            enrich(result, pages.index)
    if on_character:
        return report, result, folder
    path = folder / (kind + ".json")
    doc = dict(result, invocationId=report["invocationId"], ruleVersion=report["ruleVersion"])
    if kind == "stash":
        seal_stash(folder, doc)
        return dict(invocationId=report["invocationId"], json_path=str(path), source=result["source"],
                    coverage=result["coverage"], missingPages=result["missingPages"], itemCount=result["itemCount"])
    save(path, doc)
    return {"invocationId": report["invocationId"], "json_path": str(path), "source": result["source"]}
