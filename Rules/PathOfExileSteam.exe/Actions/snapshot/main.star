def event(phase, reason, index=0, count=0, command="NONE"):
    elapsed = task.elapsed_milliseconds()
    if elapsed >= 900000:
        fail("SNAPSHOT_DEADLINE")
    stream.emit(type="action.poe2.snapshot", payload={
        "phase": phase, "reason": reason, "index": index, "count": count,
        "command": command, "elapsedMs": elapsed,
    })

def fresh(pid, obs, after=""):
    t = obs["capturedAt"]
    if pid and obs["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    if not t.endswith("Z") or (after and after[:-1] >= t[:-1]):
        fail("SNAPSHOT_STALE_FRAME")
    return obs

def panel(pid=0, expected="", after="", verify="", tab=None, stash_kind=None):
    inputs = {"verifyLayout": verify} if verify else {}
    if tab:
        inputs["expectedTab"] = tab
    if expected in ["CHARACTER", "HUD"]:
        inputs["verifyPanel"] = expected
    if stash_kind:
        inputs["stashKind"] = stash_kind
    p = fresh(pid, action.call(id="poe2/snapshot-panel", inputs=inputs), after)
    if p.get("stashKind") != stash_kind:
        fail("SNAPSHOT_STASH_KIND_CHANGED")
    if p["panel"] == "UNKNOWN" or (expected and p["panel"] != expected):
        fail("SNAPSHOT_PANEL_MISMATCH: expected %s, observed %s" % (expected, p["panel"]))
    return p

def sheet(pid):
    ready = fresh(pid, action.call(id="poe2/open-character", inputs={
        "expectedProcessId": pid,
    }))
    if ready["panel"] != "CHARACTER" or ready["inputMode"] != "KEYBOARD":
        fail("SNAPSHOT_PANEL_MISMATCH: expected keyboard character sheet")
    # Move away from the player name and stats so tooltips cannot cover them.
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=180)
    first = panel(pid, "CHARACTER", ready["capturedAt"])
    frame = {"processId": pid, "source": "resident-wgc", "openedAt": first["capturedAt"],
             "crop": {"left": 0, "top": 0, "width": 888, "height": 1148}}
    # The live watcher captures once here. Do not put a desktop image into the journal.
    stream.emit(type="action.poe2.character-frame", payload=frame)
    task.sleep(milliseconds=4000)
    verified = panel(pid, "CHARACTER", first["capturedAt"])
    event("CHARACTER", "TITLE_VERIFIED", command="C")
    hud = fresh(pid, action.call(id="poe2/close-panel", inputs={
        "expectedProcessId": pid, "panel": "CHARACTER", "after": verified["capturedAt"],
    }), verified["capturedAt"])
    if hud["inputMode"] != "KEYBOARD":
        fail("KEYBOARD_UI_UNVERIFIED")
    return dict(frame, verifiedAt=verified["capturedAt"]), hud

def read_selected(before, selected, verify=""):
    tab = {"index": selected, "count": before["tabCount"]}
    p = panel(before["processId"], "STASH", before["capturedAt"], verify, tab, before.get("stashKind"))
    if p["tabCount"] != before["tabCount"] or p["selected"] != selected:
        fail("SNAPSHOT_TAB_CHANGED")
    return p

def settle_entry(p):
    # The selected row can update before its contents finish drawing.
    # Only an unclassified first frame may be replaced, before any scan.
    if p["layout"] != "UNSUPPORTED":
        return p
    event("SETTLE", "UNCLASSIFIED_TAB", p["selected"], p["tabCount"])
    task.sleep(milliseconds=160)
    return read_selected(p, p["selected"])

def verify_page(before, selected):
    kind = before["layout"]
    verify = kind if kind in SECTIONS or kind in ["CURRENCY", "GEMS_VISIBLE"] else ""
    p = read_selected(before, selected, verify)
    if p["layout"] != kind:
        fail("SNAPSHOT_LAYOUT_CHANGED")
    return p

def click_and_park(pid, x, y):
    # The click Action finishes mouse-up before returning. Settle only
    # off the control so its hover cannot mask the selection.
    action.call(id="poe2/stash-section-click", inputs={"expectedProcessId": pid, "x": x, "y": y})
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=100)

def navigate(p, index):
    if p["selected"] == index:
        return p
    event("NAVIGATE", "GUILD_ARROW" if "stashKind" in p else "PINNED_INDEX", p["selected"], index)
    request = {
        "expectedProcessId": p["processId"], "expectedTab": p["selected"], "tabCount": p["tabCount"],
        "tabIndex": index, "after": p["capturedAt"], "expectedLayout": p["layout"],
    }
    if "stashKind" in p:
        request["stashKind"] = p["stashKind"]
    next_page = fresh(p["processId"], action.call(id="poe2/select-stash-tab", inputs=request), p["capturedAt"])
    if (next_page.get("stashKind") != p.get("stashKind") or next_page["selected"] != index or
        next_page["tabCount"] != p["tabCount"]):
        fail("SNAPSHOT_TAB_CHANGED")
    return next_page

def gem_count(pid, after):
    result = action.call(id="poe2/gem-window", inputs=dict(mode="COUNT", expectedProcessId=pid, after=after))
    return result["count"], result["at"]

SECTIONS = {"WAYSTONES": 1, "FRAGMENTS": 3, "SOCKETABLES": 5}

def select_section(p, section):
    if not p["section"] or not section:
        fail("SNAPSHOT_MISSING_SECTION")
    if p["section"] == section:
        return p
    event("SECTION", p["layout"], p["selected"], section, "SECTION")
    return fresh(p["processId"], action.call(id="poe2/select-stash-section", inputs={
        "expectedProcessId": p["processId"], "expectedTab": p["selected"], "tabCount": p["tabCount"],
        "layout": p["layout"], "section": section, "after": p["capturedAt"],
    }), p["capturedAt"])

# Shared stack grammar. Validate grouping before converting, never rewrite sections.
def stack_number(token):
    groups = token.strip(" ").split(",")
    if len(groups) > 1 and (not groups[0] or len(groups[0]) > 3 or any([len(g) != 3 for g in groups[1:]])):
        return 0
    digits = "".join(groups)
    if not digits or len(digits) > 7 or digits.startswith("0") or not all([c in "0123456789" for c in digits.elems()]):
        return 0
    return int(digits)

def stack_values(fraction):
    if fraction == None:
        return None
    parts = fraction.split("/")
    if len(parts) != 2:
        return None
    size, limit = [stack_number(v) for v in parts]
    if not size or size > limit:
        return None
    return (size, limit)

def stack_fraction(sections):
    if len(sections) > 1 and sections[1]:
        line = sections[1][0]
        for prefix in ["堆疊數量:", "Stack Size:"]:
            if line.startswith(prefix):
                return line[len(prefix):]
    return None

def special_items(pid, section, candidates, modifier, budget, items, unresolved, trial=None, endgame=None, fixed=False):
    footer = {"expectedProcessId": pid, "x": 440, "y": 1136}
    probes = 0
    for c in candidates:
        loc = {"row": c["row"], "column": c["column"]}
        if section:
            loc["section"] = section
        if endgame:
            loc.update(group=endgame["group"], page=endgame["page"])
        if trial:
            loc.update(trialGroup=trial["trialGroup"], trialPage=trial["trialPage"])
        if c["state"] != "OCCUPIED" and not (fixed and c["state"] == "UNKNOWN"):
            unresolved.append(dict(loc, reason=c["state"]))
            continue
        if modifier == None:
            unresolved.append(dict(loc,reason="OCCUPANCY_ONLY",state=c["state"]))
            probes += 1
            continue
        if probes >= budget:
            fail("SNAPSHOT_ITEM_LIMIT")
        if not probes:
            action.on_failure(id="poe2/stash-move", inputs=footer)
        probes += 1
        point = {"expectedProcessId": pid, "x": c["x"], "y": c["y"]}
        if section == None:
            point["gemViewport"] = True
        action.call(id="poe2/stash-move", inputs=point)
        # Socketable and fragment slots need more time than the gem list.
        task.sleep(milliseconds=90 if section == None else 140)
        copy = action.call(id="poe2/snapshot-copy", inputs=dict(point, modifier=modifier))
        if copy["status"] != "FRESH":
            unresolved.append(dict(loc, reason="NO_UPDATE"))
            continue
        category, rarity, name = copy["fields"]
        fraction = stack_fraction(copy["sections"])
        item = dict(loc, itemClass=category, rarity=rarity, name=name, width=1, height=1,
                    sections=copy["sections"], fingerprint=copy["fingerprint"])
        if fraction != None or category in ["可堆疊通貨", "Stackable Currency"]:
            values = stack_values(fraction)
            if not values:
                evidence = {k: item[k] for k in ["itemClass", "rarity", "name", "sections", "fingerprint"]}
                unresolved.append(dict(loc, state=c["state"], evidence=evidence,
                                       reason="MISSING_STACK" if fraction == None else "INVALID_STACK"))
                continue
            size, limit = values
            item.update(stackSize=size, stackLimit=limit)
        items.append(item)
    if probes and modifier != None:
        action.call(id="poe2/stash-move", inputs=footer)
        task.sleep(milliseconds=180)
        action.clear_on_failure()
    return probes

def section_evidence(index, section, stage, obs):
    sample = obs["candidates"][:4]
    payload = {
        "index": index, "section": section, "stage": stage, "capturedAt": obs["capturedAt"],
        "measurement": obs["measurement"], "checked": obs["checked"],
        "candidates": len(obs["candidates"]),
        "sample": [[v["row"], v["column"], v["state"]] for v in sample],
        "elapsedMs": task.elapsed_milliseconds(),
    }
    if obs["measurement"] == "TRIAL_GRID":
        payload.update(trialGroup=obs["trialGroup"], trialPage=obs["trialPage"], trialCounts=obs["trialCounts"])
    stream.emit(type="action.poe2.section-evidence", payload=payload)

def verify_section(p, section, after):
    current = verify_page(dict(p, capturedAt=after), p["selected"])
    if current["section"] != section:
        fail("SNAPSHOT_SECTION_SELECTION_CHANGED")
    return current

def memory_grid(p,section,after):
    # No second per-slot pass. Only the visible deck can supply item data.
    items,meta=read_special(p,section)
    if "gap" in meta:
        return meta
    page=meta.get("page",0)
    if page<1 or page>6:
        fail("SNAPSHOT_MEMORY_PAGE")
    group=meta.get("group",0)
    counters=meta.get("counters")
    if p["layout"]=="FRAGMENTS":
        if not counters or len(counters)!=(2 if section==3 else 9):
            fail("SNAPSHOT_MEMORY_BAR")
        if not group:
            mark=fresh(p["processId"],action.call(id="poe2/stash-special",inputs=dict(
                layout="FRAGMENTS",section=section,patch=True)),after)
            if mark["measurement"]!="GROUP_PATCH" or mark["checked"]!=len(counters) or min(mark["votes"])<24:
                fail("SNAPSHOT_MEMORY_PATCH")
            group=mark["group"]
            if "attempts" in p and not any([v.get("section")==section and v["status"]=="GROUP_PATCH" for v in p["attempts"]]):
                p["attempts"].append(dict(source="resident-wgc",status="GROUP_PATCH",section=section,
                                          initialGroup=group,minVotes=min(mark["votes"])))
            after=mark["capturedAt"]
    if group<1 or group>(len(counters) if counters else 16):
        fail("SNAPSHOT_MEMORY_GROUP")
    if any([i["row"]>8 or i["column"]>12 for i in items]):
        fail("SNAPSHOT_MEMORY_GRID")
    return dict(processId=p["processId"],capturedAt=after,group=group,page=page,
                counters=counters,candidates=items,checked=96,measurement="ENDGAME_GRID")

def memory_trial(p,after):
    grid=memory_grid(p,3,after)
    if "gap" in grid:
        return grid
    return dict(grid,trialGroup=grid["group"],trialPage=grid["page"],trialCounts=grid["counters"],measurement="TRIAL_GRID")

def trial_view(p, after, counts, group, page, stage):
    if p.get("memory"):
        obs=memory_trial(p,after)
        if "gap" in obs:
            return dict(gap=dict(obs["gap"],trialGroup=group,trialPage=page))
        if obs["trialGroup"]!=group or (page and obs["trialPage"]!=page) or obs["trialCounts"]!=counts:
            fail("SNAPSHOT_TRIAL_SELECTION")
        return obs
    obs = action.call(id="poe2/stash-special", inputs={"layout": "FRAGMENTS", "section": 3})
    fresh(p["processId"], obs, after)
    section_evidence(p["selected"], 3, stage, obs)
    if obs["measurement"] != "TRIAL_GRID" or obs["trialGroup"] != group or (page and obs["trialPage"] != page):
        fail("SNAPSHOT_TRIAL_SELECTION")
    if obs["trialCounts"] != counts:
        fail("SNAPSHOT_TRIAL_COUNTS_CHANGED")
    return obs

def select_trial(p, view, group, page=0):
    # A category change can expose any page. Read its selection before
    # targeting a numbered page. Never use a count badge as a click point.
    if view["trialGroup"] != group:
        reason, target, x, y = "TRIAL_GROUP", group, [302, 364][group-1], 239
    elif view["trialPage"] != page:
        reason, target, x, y = "TRIAL_PAGE", page, 185+60*(page-1), 302
    else:
        return view
    before = verify_section(p, 3, view["capturedAt"])
    event("SECTION", reason, p["selected"], target, "SECTION")
    click_and_park(p["processId"], x, y)
    ready = verify_section(p, 3, before["capturedAt"])
    return trial_view(p, ready["capturedAt"], view["trialCounts"], group, page, "BASELINE")

def restore_trial(p, view, entry):
    group = entry["trialGroup"]
    if view["trialGroup"] != group:
        view = select_trial(p, view, group)
    if "gap" in view:
        return view
    view = select_trial(p, view, group, entry["trialPage"])
    if "gap" in view:
        return view
    if view["candidates"] != entry["candidates"]:
        fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
    return view

# Only failures from a read-only child at its own domain boundary qualify.
# Unknown failures (including host, input and identity errors) stay terminal.
def read_gap(attempt, direct=False):
    if attempt["ok"]:
        return None
    err=attempt["error"]
    prefix="child Action poe2/stash-page-memory failed: "
    if not direct:
        prefix="child Action poe2/stash-page-read failed: "+prefix
    for code in ["PAGE_MOUNTED_PARENT","PAGE_MOUNTED_GROUPS","PAGE_MOUNTED_PAGES","PAGE_MOUNTED_GAP","PAGE_MOUNTED_OWNER","PAGE_SPECIAL_SELECTION","PAGE_FIXED_PANEL","PAGE_FIXED_MISSING","PAGE_SLOT_LAYOUT",
                 "PAGE_FIXED_ROOT_HIDDEN","PAGE_SPECIAL_ROOT_HIDDEN","PAGE_SPECIAL_ROOT",
                 "PAGE_SPECIAL_LAYOUT","PAGE_SPECIAL_GRID","PAGE_SPECIAL_BAR","PAGE_GEM_CLIP",
                 "PAGE_GEOMETRY","PAGE_EXTENT","PAGE_SPECIAL_CELL","PAGE_GEM_CELL","PAGE_GEM_RANGE","PAGE_GEM_PITCH","PAGE_GEM_GROUP","PAGE_GEM_VIEW"]:
        if attempt["errorCode"] in [None,code] and err.startswith(prefix+code+" at executing-script:"):
            return code
    fail(err)

def read_special(p, section=1):
    attempt=action.try_call(id="poe2/stash-page-read",inputs=dict(surface="STASH",layout=p["layout"],section=section,
                     expectedProcessId=p["processId"],details=True,mode="MEMORY_ONLY"))
    reason=read_gap(attempt)
    if reason:
        return None,dict(gap=dict(section=section,reason=reason))
    view=attempt["output"]
    if view["processId"]!=p["processId"] or view["source"]!="process-memory":
        fail("SNAPSHOT_SPECIAL_SOURCE")
    if view["status"]=="NO_VISIBLE_ITEMS":
        return [],view.get("special",{})
    if view["status"]!="PARTIAL_ITEMS" or view.get("geometry")!="SPECIAL" or not view.get("special"):
        fail("SNAPSHOT_SPECIAL_DATA")
    return view["items"],view["special"]

def collect_page(p, section, view, items, trial=False):
    group,page=(view["trialGroup"],view["trialPage"]) if trial else (view["group"],view["page"])
    batch,meta=view["candidates"],view
    if batch and (meta.get("page")!=page or (p["layout"]=="WAYSTONES" and meta.get("group")!=group)):
        fail("SNAPSHOT_GROUP_CHANGED")
    loc=dict(trialGroup=group,trialPage=page) if trial else dict(group=group,page=page)
    items.extend([dict(it,section=section,**loc) for it in batch])
    return len(batch)

def scan_trials(p, first, modifier, budget, items, unresolved):
    if first["measurement"] != "TRIAL_GRID":
        fail("SNAPSHOT_TRIAL_SELECTION")
    view, used, pages = first, 0, [[], []]
    for group in [first["trialGroup"], 3-first["trialGroup"]]:
        total = first["trialCounts"][group-1]
        gap = dict(section=3, row=1, column=group, reason="COUNTER")
        if view["trialGroup"] != group:
            if not total:
                if total == None:
                    unresolved.append(gap)
                continue
            view = select_trial(p, view, group)
            if "gap" in view:
                return view, used, pages
        entry, seen = view, 0
        start = entry["trialPage"]
        for page in [start]+[i for i in range(1, 7) if i != start]:
            view = select_trial(p, view, group, page)
            if "gap" in view:
                return view, used, pages
            pages[group-1].append(page)
            cells = view["candidates"]
            if modifier==None:
                n=collect_page(p,3,view,items,True)
                seen+=n
                used+=n
            else:
                seen += len([c for c in cells if c["state"] == "OCCUPIED"])
            if modifier!=None and total != None and total > 0 and seen <= total:
                used += special_items(p["processId"], 3, cells, modifier, budget-used, items, unresolved, view)
            last = trial_view(p, view["capturedAt"], first["trialCounts"], group, page, "VERIFY")
            if "gap" in last:
                if modifier==None and cells:
                    for _ in cells:
                        items.pop()
                return last, used, pages
            if last["candidates"] != cells:
                fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
            view = last
            if total == None or seen >= total:
                break
        if seen != total or (not total and view["candidates"]):
            unresolved.append(gap)
        view = restore_trial(p, view, entry)
        if "gap" in view:
            return view, used, pages
    return restore_trial(p, view, first), used, pages

def scan_sections(p, row, modifier, budget, coverage=None):
    pid, initial = p["processId"], p["section"]
    items, unresolved, sections, probes = [], [], [], 0
    for section in range(1, SECTIONS[p["layout"]]+1):
        p = select_section(p, section)
        inputs = {"layout": p["layout"], "section": section}
        if modifier==None:
            p=dict(p,memory=True,attempts=row["attempts"])
            captured=p["capturedAt"]
            if p["layout"]=="WAYSTONES" or section==2 and p["layout"]=="FRAGMENTS":
                size=16 if p["layout"]=="WAYSTONES" else 9
                request=dict(groups=range(1,size+1),maxProbes=budget-probes)
                if p["layout"]=="FRAGMENTS" and coverage:
                    request.update(coverage=coverage,evidence=row)
                p,data,used=read_groups(p,request,None)
                if "gap" in data:
                    items.extend(data["items"])
                    probes+=used
                    unresolved.extend(data["unresolved"]+[data["gap"]])
                    p=verify_section(p,section,p["capturedAt"])
                    continue
                items.extend(data["items"])
                unresolved.extend(data["unresolved"])
                probes+=used
                sections.append(dict(section=section,measurement="COUNTERS",checked=size,capturedAt=captured,
                                     counts=data["counts"],groups=data["groups"],verifiedAt=data["verifiedAt"]))
                continue
            if p["layout"]=="FRAGMENTS" and section==3:
                first=memory_trial(p,captured)
                if "gap" in first:
                    unresolved.append(first["gap"])
                    p=verify_section(p,section,captured)
                    continue
                last,used,pages=scan_trials(p,first,None,budget-probes,items,unresolved)
                probes+=used
                if "gap" in last:
                    unresolved.append(last["gap"])
                    p=verify_section(p,section,captured)
                    continue
                report=dict(section=3,measurement="TRIAL_GRID",capturedAt=captured,trialCounts=first["trialCounts"],
                            trialPages=pages,checked=96*(len(pages[0])+len(pages[1])))
                captured=last["capturedAt"]
            else:
                found,info=read_special(p,section)
                if "gap" in info:
                    unresolved.append(info["gap"])
                    p=verify_section(p,section,captured)
                    continue
                checked=info.get("slotCount",0)
                if not found:
                    patch=fresh(pid,action.call(id="poe2/stash-special",inputs=dict(inputs,patch=True)),captured)
                    captured=patch["capturedAt"]
                    if not checked or patch["measurement"]!="FIXED_SLOTS" or checked!=patch["checked"]:
                        fail("SNAPSHOT_FIXED_LAYOUT")
                    row["attempts"].append(dict(source="resident-wgc",status="FIXED_PATCH",section=section))
                    for cell in patch["candidates"]:
                        unresolved.append(dict(section=section,row=cell["row"],column=cell["column"],reason="UNKNOWN"))
                items.extend([dict(it,section=section) for it in found])
                probes+=len(found)
                report=dict(section=section,measurement="FIXED_SLOTS",checked=checked,observed=len(found),
                            memorySlots=checked,capturedAt=p["capturedAt"])
            p=verify_section(p,section,captured)
            sections.append(dict(report,verifiedAt=p["capturedAt"]))
            continue
        first = fresh(pid, action.call(id="poe2/stash-special", inputs=inputs), p["capturedAt"])
        section_evidence(p["selected"], section, "BASELINE", first)
        report = dict(section=section, measurement=first["measurement"], checked=first["checked"], capturedAt=first["capturedAt"])
        if "counts" in first:
            report["counts"] = first["counts"]
        if p["layout"] == "FRAGMENTS" and section == 3:
            last, used, pages = scan_trials(p, first, modifier, budget-probes, items, unresolved)
            probes += used
            report.update(trialCounts=first["trialCounts"], trialPages=pages, checked=96*(len(pages[0])+len(pages[1])))
        else:
            probes += special_items(pid, section, first["candidates"], modifier, budget-probes, items, unresolved, fixed=first["measurement"] == "FIXED_SLOTS")
            last = fresh(pid, action.call(id="poe2/stash-special", inputs=inputs), first["capturedAt"])
            section_evidence(p["selected"], section, "VERIFY", last)
            if last.get("counts") != first.get("counts") or last["candidates"] != first["candidates"] or last["checked"] != first["checked"]:
                fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
        p = verify_section(p, section, last["capturedAt"])
        sections.append(dict(report, verifiedAt=last["capturedAt"]))
    p = select_section(p, initial)
    row.update(sections=sections, items=items, unresolved=unresolved, result="PARTIAL" if unresolved else "COMPLETE")
    return p, probes

def gem_view(p, after, direction="READ", previous=None):
    args = dict(mode=direction, expectedProcessId=p["processId"], tabIndex=p["selected"], tabCount=p["tabCount"], after=after)
    if previous:
        event("SCROLL", "GEMS_VISIBLE", p["selected"], 8, "WHEEL_"+direction)
        args["previous"] = {k: previous[k] for k in ["rows", "states", "thumb", "stop"]}
    view = action.call(id="poe2/gem-window", inputs=args)
    cells = [dict(row=r+1, column=c+1, x=72+c*64, y=y, state=view["states"][r][c])
             for r, y in enumerate(view["rows"]) for c in range(12)]
    return dict(view, cells=cells)

def measured_top(view):
    # The pinned panel and grid have already verified full divider bands.
    # There must be no room above the first centre for another complete
    # row (minimum visible centre 284, minimum continuation pitch 63).
    return (view["stop"] == "TOP" and len(view["thumb"]) == 2 and
            view["rows"][0] < 284+63)

def group_order(view):
    # Geometry is already independently checked by the panel and grid.
    # Distinguish wrapped rows from new groups, independent of screen y.
    rows = view["rows"]
    return [rows[i]-rows[i-1] < 106 for i in range(1, len(rows))]

def restore_error(p, reason, step, first, top, current):
    event("GEM_VIEW", "RETURN_"+reason, p["selected"], step)
    fail("SNAPSHOT_GEM_RESTORE reason=%s step=%d first=%d stop=%s thumb=%s/%s rows=%s/%s" % (
        reason, step, first, current["stop"], top["thumb"], current["thumb"], top["rows"], current["rows"]))

def verify_return(p, top, view, step, first):
    if not measured_top(view) or first != 0:
        restore_error(p, "POSITION", step, first, top, view)
    # Both thumbs are anchored at TOP. Use the same height tolerance as
    # gem-window's independent motion check on every up/down step.
    if abs(view["thumb"][1]-top["thumb"][1]) > 1:
        restore_error(p, "THUMB", step, first, top, view)
    if top["states"] != view["states"] or group_order(top) != group_order(view):
        restore_error(p, "CONTENT", step, first, top, view)

def same_view(a, b):
    return a["thumb"] == b["thumb"] and a["stop"] == b["stop"] and a["cells"] == b["cells"]

def copy_gem_rows(p, row, view, overlap, modifier, budget):
    start = row["slotsChecked"]//12
    tail = view["cells"][12*overlap:]
    candidates = [dict(c, row=start+c["row"]-overlap) for c in tail if c["state"] != "EMPTY"]
    if modifier==None:
        if view["unknown"] or overlap>start or not tail:
            fail("SNAPSHOT_VISIBLE_WINDOW")
        window=dict(start=start,centres=view["rows"][overlap:],
                    counts=[len([v for v in states if v=="OCCUPIED"]) for states in view["states"][overlap:]])
        attempt=action.try_call(id="poe2/stash-page-memory",inputs=dict(expectedProcessId=p["processId"],
                    layout="GEMS_VISIBLE",details=True,window=window))
        reason=read_gap(attempt,True)
        if reason:
            row["unresolved"].append(dict(reason=reason,row=start+1))
            return None,0
        result=attempt["output"]
        if (result["processId"]!=p["processId"] or result["status"]!="PARTIAL_ITEMS" or
            result["special"]["visibleRows"]!=len(window["centres"]) or len(result["items"])!=len(candidates)):
            fail("SNAPSHOT_VISIBLE_GEMS")
        levels=list(result["special"]["levels"])
        continuations=result["special"]["continuations"]
        if len(levels)!=len(window["counts"]) or len(levels)!=len(continuations):
            fail("SNAPSHOT_LEVEL_LAYOUT")
        carry=row["items"][-1].get("skillLevel") if row["items"] else None
        for i,level in enumerate(levels):
            if continuations[i] and carry:
                levels[i]=carry
            carry=levels[i]
        for it in sorted([(it["row"],it["column"],it) for it in result["items"]]):
            line,col,cell=it
            level=levels[line-1]
            if level and cell.get("skillLevel",level)==level:
                cell=dict(cell,skillLevel=level,missing=[k for k in cell["missing"] if k!="skillLevel"])
            row["items"].append(dict(cell,row=start+line))
        used=len(candidates)
    else:
        used = special_items(p["processId"], None, candidates, modifier, budget, row["items"], row["unresolved"])
    checked = gem_view(p, view["at"])
    if not same_view(checked, view):
        fail("SNAPSHOT_GEM_CHANGED")
    row["slotsChecked"] += len(tail)
    event("GEM_VIEW", view["stop"], p["selected"], len(row["items"]))
    return checked, used

def gem_overflow(p, row, top, counted, modifier, budget, checkpoint):
    pid, count = p["processId"], row["reportedCount"]
    if count-top["occupied"] > budget:
        fail("SNAPSHOT_ITEM_LIMIT")
    upper = gem_view(p, counted)
    if not same_view(top, upper):
        fail("SNAPSHOT_GEM_CHANGED")
    initial = upper["at"]
    known, steps, used = list(top["states"]), [], 0
    for _ in range(64):
        lower = gem_view(p, upper["at"], "DOWN", upper)
        overlap, shift = lower["overlap"], lower["shift"]
        tail = lower["states"][overlap:]
        if lower["unknown"] or len(known)+len(tail) > 64:
            fail("SNAPSHOT_GEM_GEOMETRY")
        added = len([c for c in lower["cells"][overlap*12:] if c["state"] == "OCCUPIED"])
        total = top["occupied"]+used+added
        if total > count or (lower["stop"] == "BOTTOM" and total != count):
            fail("SNAPSHOT_GEM_COUNT")
        checked, probes = copy_gem_rows(p, row, lower, overlap, modifier, budget-used)
        if checked==None:
            return used,lower["at"]
        known.extend(tail)
        used += probes
        steps.append(dict(overlapRows=overlap, shift=shift, addedRows=len(tail), occupied=added,
                          thumb=lower["thumb"], capturedAt=lower["at"], verifiedAt=checked["at"]))
        upper = checked
        if lower["stop"] == "BOTTOM":
            break
    if upper["stop"] != "BOTTOM":
        fail("SNAPSHOT_GEM_SCROLL_LIMIT")
    if checkpoint:
        # Seal independently verified item data before attempting any
        # return input. A failed return is not evidence of a new top.
        bottom_count, bottom_at = gem_count(pid, upper["at"])
        if bottom_count != count:
            fail("SNAPSHOT_GEM_COUNT phase=BOTTOM expected=%s got=%s" % (count, bottom_count))
        bottom = gem_view(p, bottom_at)
        if not same_view(upper, bottom):
            fail("SNAPSHOT_GEM_CHANGED phase=BOTTOM")
        upper = bottom
        result = "COMPLETE" if count == len(row["items"]) and not row["unresolved"] else "PARTIAL"
        deliver(dict(row, verifiedAt=upper["at"], result=result, returnPending=True))
        event("GEM_VIEW", "DATA_VERIFIED", p["selected"], count)
    # The last downward step can be clipped. The return need not visit
    # the same intermediate positions, but it must rediscover the same rows.
    current = upper
    first = len(known)-len(current["rows"])
    for i in range(len(steps)):
        previous = gem_view(p, current["at"], "UP", current)
        overlap = previous["overlap"]
        first -= len(previous["rows"])-overlap
        if first < 0 or known[first:first+len(previous["rows"])] != previous["states"]:
            restore_error(p, "CONTENT", i+1, first, top, previous)
        current = previous
        if current["stop"] == "TOP":
            break
    verify_return(p, top, current, i+1, first)
    final, recounted = gem_count(pid, current["at"])
    if final != count:
        event("GEM_VIEW", "RETURN_COUNT", p["selected"], i+1)
        fail("SNAPSHOT_GEM_COUNT phase=RETURN expected=%s got=%s" % (count, final))
    row["gemOverflow"] = {
        "overlapRows": min([s["overlapRows"] for s in steps]),
        "addedSlots": row["slotsChecked"]-len(top["cells"]), "occupied": used,
        "steps": steps, "returnSteps": i+1, "countedAt": counted, "topAt": initial,
        "bottomAt": steps[-1]["capturedAt"], "bottomVerifiedAt": upper["at"],
        "restoredAt": current["at"], "recountedAt": recounted,
    }
    event("GEM_VIEW", "RESTORED", p["selected"], len(row["items"]))
    return used, recounted

def scan_gems(p, row, modifier, budget, checkpoint):
    top = gem_view(p, p["capturedAt"])
    if top["stop"] in ["MIDDLE", "BOTTOM"]:
        # A newly opened stash can retain a previous scroll position.
        # No row from that position is copied or assigned a logical index.
        event("GEM_VIEW", "SEEK_TOP", p["selected"])
        for step in range(64):
            if top["unknown"]:
                fail("SNAPSHOT_GEM_GEOMETRY")
            top = gem_view(p, top["at"], "UP", top)
            # UP proves unique reverse overlap and strictly decreasing
            # thumb position in gem-window, including the clipped last step.
            if top["stop"] == "TOP":
                break
            if top["stop"] != "MIDDLE":
                fail("SNAPSHOT_GEM_TOP")
        if not measured_top(top) or top["unknown"]:
            fail("SNAPSHOT_GEM_TOP")
        checked = gem_view(p, top["at"])
        if not same_view(top, checked):
            fail("SNAPSHOT_GEM_CHANGED")
        top = checked
        event("GEM_VIEW", "TOP_VERIFIED", p["selected"], step+1)
    # OTHER has no positive thumb evidence. Preserve the stationary,
    # non-scrolling short-list calibration only for that legacy case.
    if not measured_top(top) and not (top["stop"] == "OTHER" and top["rows"][0] == 322):
        fail("SNAPSHOT_GEM_TOP stop=%s first=%d" % (top["stop"], top["rows"][0]))
    row.update(items=[], unresolved=[], slotsChecked=0)
    checked, used = copy_gem_rows(p, row, top, 0, modifier, budget)
    if checked==None:
        row["result"]="PARTIAL"
        return verify_page(p,p["selected"]),0
    count, stamp = gem_count(p["processId"], checked["at"])
    row["reportedCount"] = count
    # Only the gap to measured occupancy can justify scrolling. A missing
    # clipboard update must never cause another attempt on the same slot.
    if count != None and top["occupied"] < count and count <= 500 and top["stop"] == "TOP" and not top["unknown"]:
        added, stamp = gem_overflow(p, row, checked, stamp, modifier, budget-used, checkpoint)
        used += added
    complete = count == len(row["items"]) and not row["unresolved"]
    row["result"] = "COMPLETE" if complete else "PARTIAL"
    return verify_page(dict(p, capturedAt=stamp), p["selected"]), used

def name_gap(it,coverage):
    # Hints only suppress unnecessary hovers. They cannot supply names.
    if (not coverage or it.get("name") or it.get("rarity")!="MAGIC" or
        it.get("identification")!="IDENTIFIED" or not it.get("baseName")):
        return False
    sides=[]
    for mod in it.get("affixes",[]):
        if mod["group"]!="explicit":
            continue
        rule=coverage.get(mod["id"])
        rolls=mod["rolls"]
        if (not rule or len(rule)!=1+2*len(rolls) or rule[0] in sides or
            any([v<rule[1+2*i] or v>rule[2+2*i] for i,v in enumerate(rolls)])):
            return True
        sides.append(rule[0])
    return False

def visible_inspect(pid,layout,items,page,coverage=None,deck=None):
    out=list(items)
    targets=[] if deck else [i for i,it in enumerate(items) if it["identification"]=="UNKNOWN" and
             it.get("baseName") and ("itemLevel" in it or "rarity" in it)]
    targets.extend([i for i,it in enumerate(items) if name_gap(it,coverage)])
    targets=targets[:8-len(page.get("tooltipEvidence",[]))]
    if not targets:
        return out
    footer=dict(expectedProcessId=pid,x=440,y=1136)
    action.on_failure(id="poe2/stash-move",inputs=footer)
    x,y,pitch=(40,186,35) if layout=="QUAD" else (58,203,70)
    for i in targets[:8]:
        it=items[i]
        r,c=it["row"],it["column"]
        args=dict(expectedProcessId=pid,surface="STASH",layout=layout,details=True,inspectAt=dict(row=r,column=c))
        px,py=x+pitch*(c-1),y+pitch*(r-1)
        if deck:
            args["section"]=2
            px=[90,155,220,285,350,414,479,544,609,674,738,803][c-1]
            py=[461,526,591,656,720,785,850,915][r-1]
        action.call(id="poe2/stash-move",inputs=dict(expectedProcessId=pid,x=px,y=py))
        task.sleep(milliseconds=310)
        obs=action.call(id="poe2/stash-page-memory",inputs=args)
        if deck and (obs.get("special",{}).get("page")!=deck["page"] or
                     obs["special"].get("counters")!=deck["counters"]):
            fail("SNAPSHOT_TIP_DECK")
        if obs["processId"]!=pid or obs["status"]!="PARTIAL_ITEMS" or len(obs["items"])!=len(items):
            fail("SNAPSHOT_TIP_BINDING")
        current=obs["items"]
        if current[:i]!=items[:i] or current[i+1:]!=items[i+1:]:
            fail("SNAPSHOT_TIP_PAGE_CHANGED")
        enriched=current[i]
        if (any([enriched.get(k)!=v for k,v in it.items() if k not in ["missing","identification"]]) or
            enriched["identification"] not in ["UNKNOWN","IDENTIFIED"]):
            fail("SNAPSHOT_TIP_ITEM_CHANGED")
        if "tooltipEvidence" not in page:
            page["tooltipEvidence"]=[]
        evidence=dict(row=r,column=c,lines=obs.get("lines",[]))
        if deck:
            evidence.update(section=2,group=deck["group"],page=deck["page"])
        page["tooltipEvidence"].append(evidence)
        out[i]=enriched
    action.call(id="poe2/stash-move",inputs=footer)
    action.clear_on_failure()
    return out

def visible_page(p, row, coverage=None):
    # Navigation owns the page. Enrich only unresolved modifier records.
    pid, layout = p["processId"], p["layout"]
    attempt = action.try_call(id="poe2/stash-page-read",inputs=dict(expectedProcessId=pid, surface="STASH",layout=layout,details=True,mode="MEMORY_THEN_GRID"))
    reason=read_gap(attempt)
    if reason:
        final=verify_page(p,p["selected"])
        row.update(items=[],result="PARTIAL",source="process-memory",attempts=[dict(source="process-memory",status=reason)],
                   unresolved=[dict(reason=reason)],verifiedAt=final["capturedAt"])
        event("VERIFY","PARTIAL",p["selected"])
        return final,row,0
    view=attempt["output"]
    if view["processId"] != pid or view["surface"] != "STASH":
        fail("SNAPSHOT_VISIBLE_BINDING")
    row.update(result="PARTIAL",source=view["source"],attempts=view["attempts"])
    if view["source"] == "process-memory":
        if view["status"] != "PARTIAL_ITEMS" or not view["items"] or view["geometry"] != ("24x24" if layout=="QUAD" else "12x12"):
            fail("SNAPSHOT_VISIBLE_GEOMETRY")
        row.update(result="COMPLETE",items=visible_inspect(pid,layout,view["items"],row,coverage),missing=view["missing"],unresolved=[])
    else:
        if (view["status"]!="OCCUPANCY_ONLY" or view["layout"]!=layout or
            view["tabIndex"]!=p["selected"] or view["tabCount"]!=p["tabCount"]):
            fail("SNAPSHOT_VISIBLE_PAGE")
        p = fresh(pid,dict(p,capturedAt=view["after"]),p["capturedAt"])
        row.update(items=[],states=view["states"],votes=view["votes"],slotsChecked=len(view["states"]))
    row["verifiedAt"] = p["capturedAt"]
    event("VERIFY",row["result"],p["selected"],len(row["items"]))
    return p,row,0

def mounted_page(p,row,budget):
    kind,index,pid=p["layout"],p["selected"],p["processId"]
    call=action.try_call(id="poe2/stash-page-memory",inputs=dict(expectedProcessId=pid,layout=kind,details=True,mounted=True))
    reason=read_gap(call,True)
    data=call.get("output") or {}
    if not reason:
        if data["processId"]!=pid or data["status"] not in ["NO_VISIBLE_ITEMS","PARTIAL_ITEMS"]:
            fail("SNAPSHOT_MOUNTED_SOURCE")
        if data["status"]=="NO_VISIBLE_ITEMS":
            reason="NO_VISIBLE_ITEMS"
    info=data.get("special",{})
    items=data.get("items",[])
    n=len(items)
    if n>budget:
        fail("SNAPSHOT_ITEM_LIMIT")
    attempts=[dict(source="process-memory",status=reason or "MOUNTED_TREE",count=n)]
    row.update(source="process-memory",attempts=attempts)
    if kind=="WAYSTONES":
        event("SECTION","MOUNTED_SELECTION",info.get("group",0),info.get("page",0))
        if reason:
            event("SECTION",reason,index)
            return None
    missing=[]
    if reason:
        missing.append(dict(reason=reason))
        event("SECTION",reason,index)
    elif kind=="GEMS_VISIBLE":
        event("GEM_VIEW","MOUNTED_TREE_NO_SCROLL",index,n)
        row.update(reportedCount=n,slotsChecked=info["visibleRows"]*12,countSource="MOUNTED_SLOTS")
    else:
        mounted=info["mountedPages"]
        event("SECTION","MOUNTED_WAYSTONES",index,n)
        counts=[0]*16
        for item in items:
            counts[item["group"]-1]+=1
        primary=info["mountedCounts"]
        if len(primary)!=16 or len(mounted)!=16 or any([v!=None and v!=counts[i] for i,v in enumerate(primary)]):
            fail("SNAPSHOT_MOUNTED_COUNT")
        labels=info["tierCounts"]
        expected=[v if v!=None else labels[i] for i,v in enumerate(primary)]
        event("SECTION","MOUNTED_TIER_LABELS",index,len([v for v in labels if v!=None]))
        if None in expected:
            # Only unresolved tiers may use screen counters.
            badges=fresh(pid,action.call(id="poe2/stash-special",inputs=dict(layout=kind,section=1)),p["capturedAt"])
            if len(badges["counts"])!=16:
                fail("SNAPSHOT_ENDGAME_COUNTS")
            attempts.append(dict(source="resident-wgc",status="COUNTERS",section=1))
        reports=[]
        for i,total in enumerate(counts):
            known=expected[i] if expected[i]!=None else badges["counts"][i]
            if known!=total:
                missing.append(dict(section=1,group=i+1,reason="MOUNTED_COUNT",observed=total,expected=known))
            reports.append(dict(group=i+1,count=known,identified=total,mountedPages=mounted[i],
                                deckSize=info["deckSizes"][i],tierCount=labels[i],
                                countSource="MOUNTED_TREE" if primary[i]!=None else "MEMORY_LABEL" if labels[i]!=None else "COUNTERS",
                                status="COMPLETE" if known==total else "PARTIAL"))
        row.update(sections=[dict(section=1,measurement="MOUNTED_TREE",checked=16,counts=[r["count"] for r in reports],groups=reports)])
        items=[dict(it,section=1) for it in items]
    row.update(items=items,unresolved=missing,result="PARTIAL" if missing else "COMPLETE",verifiedAt=p["capturedAt"])
    event("VERIFY",row["result"],index,n)
    return p,row,n

def scan(p, inputs, budget):
    index, kind, pid = p["selected"], p["layout"], p["processId"]
    event("SCAN", kind, index)
    row = {"index": index, "layout": kind, "capturedAt": p["capturedAt"], "items": None}
    probes = 0
    after = None
    if inputs.get("visibleContent"):
        if kind in ["GEMS_VISIBLE","WAYSTONES"]:
            mounted=mounted_page(p,row,budget)
            if mounted:
                return mounted
        if kind in ["NORMAL","QUAD"]:
            return visible_page(p,row,inputs.get("nameCoverage"))
        if kind=="UNSUPPORTED":
            row.update(source="resident-wgc",attempts=[dict(source="process-memory",status="UNSUPPORTED_LAYOUT"),dict(source="resident-wgc",status="UNSUPPORTED")])
        else:
            row.update(source="process-memory",attempts=row.get("attempts",[])+[dict(source="process-memory",status="VISIBLE_ITEMS")])
        inputs = dict(inputs,modifier=None)
    if kind == "CURRENCY":
        if inputs.get("visibleContent"):
            found,info=read_special(p)
            if "gap" in info:
                final=verify_page(p,index)
                row.update(items=[],unresolved=[info["gap"]],result="PARTIAL",verifiedAt=final["capturedAt"])
                event("VERIFY","PARTIAL",index)
                return final,row,0
            row.update(items=found,slotsChecked=info.get("slotCount",0),unresolved=[],result="COMPLETE" if found else "PARTIAL")
            probes=len(found)
        else:
            row["result"] = "IMAGE"
    elif kind == "UNSUPPORTED":
        row["result"] = "UNSUPPORTED"
    elif kind == "GEMS_VISIBLE":
        after, probes = scan_gems(p, row, inputs["modifier"], budget, "checkpoint" in inputs)
    elif kind == "WAYSTONES" and "tiers" in inputs:
        if p["section"] != 1 or p["inputMode"] != "KEYBOARD":
            fail("SNAPSHOT_ENDGAME_ENTRY")
        request = dict(groups=inputs["tiers"], maxProbes=min(budget, inputs["maxProbes"]))
        after, data, probes = read_groups(p, request, inputs["modifier"])
        # Keep every unopened positive or unreadable badge as a page gap.
        # Requested tiers have their own coverage verdict, including BUDGET.
        missing = data["unresolved"]
        for i, count in enumerate(data["counts"]):
            if count != 0 and i+1 not in inputs["tiers"]:
                missing.append(dict(section=1, row=i//8+1, column=i%8+1, reason="COUNTER"))
        summary = dict(section=1, measurement="COUNTERS", checked=16, counts=data["counts"],
                       capturedAt=data["capturedAt"], verifiedAt=data["verifiedAt"])
        row.update(items=data["items"], unresolved=missing, sections=[summary], tierGroups=data["groups"],
                   restoredGroup=data["restoredGroup"], restoredPage=data["restoredPage"],
                   result="PARTIAL" if missing else data["result"])
    elif kind in SECTIONS:
        p, probes = scan_sections(p, row, inputs["modifier"], budget, inputs.get("nameCoverage"))
    else:
        if inputs.get("visibleContent"):
            fail("SNAPSHOT_VISIBLE_LAYOUT")
        if budget < 1:
            fail("SNAPSHOT_ITEM_LIMIT")
        request = {
            "mode": "ITEMS", "modifier": inputs["modifier"], "layout": kind,
            "expectedProcessId": pid, "maxProbes": budget,
        }
        if kind in ["NORMAL", "QUAD"]:
            request["expectedTab"] = {"index": index, "count": p["tabCount"]}
            request["itemDetails"] = True
            request["extentPolicy"] = inputs.get("extentPolicy", "DATA_GRID")
            request["maxInteriorProbes"] = 4
        if "stashKind" in p:
            request["stashKind"] = p["stashKind"]
        report = action.call(id="poe2/stash-scan", inputs=request)
        if report["processId"] != pid or report["layout"] != kind or report["mode"] != "ITEMS":
            fail("SNAPSHOT_SCAN_SOURCE")
        if "expectedTab" in request:
            grid = report["verifiedGrid"]
            if grid.get("stashKind") != p.get("stashKind"):
                fail("SNAPSHOT_STASH_KIND_CHANGED")
            if grid["selected"] != index or grid["tabCount"] != p["tabCount"]:
                fail("SNAPSHOT_TAB_CHANGED")
            if report["source"] != "resident-wgc" or report["times"][0][:-1] <= p["capturedAt"][:-1]:
                fail("SNAPSHOT_SCAN_SOURCE")
            after = fresh(pid, dict(p, capturedAt=grid["capturedAt"]), report["verifiedTimes"][-1])
            if "reason" in report:
                if (p.get("stashKind") != "GUILD" or report["reason"] != "OCCUPANCY_CHANGED" or
                    report["result"] != "PARTIAL" or "cells" in report or "landingPlan" in report):
                    fail("SNAPSHOT_SCAN_SOURCE")
                probes = report["probes"]
                if probes < 0 or probes > budget:
                    fail("SNAPSHOT_ITEM_LIMIT")
                row.update(result="PARTIAL", reason=report["reason"], verifiedAt=after["capturedAt"])
                event("VERIFY", report["reason"], index, probes)
                return after, row, probes
            if (report.get("extentPolicy") != request["extentPolicy"] or
                ("landingPlan" in report) != (request["extentPolicy"] == "ML_GRID")):
                fail("SNAPSHOT_SCAN_SOURCE")
            if "landingPlan" in report:
                row["landingPlan"] = report["landingPlan"]
            else:
                row["extentPolicy"] = "DATA_GRID"
        items, unresolved, interior = [], [], 0
        for cell in report["cells"]:
            if "interiorProbe" in cell:
                interior += 1
            if cell.get("unresolved") and "extentConflict" not in cell and cell.get("copy") == "FRESH":
                if report["result"] != "PARTIAL":
                    fail("SNAPSHOT_SCAN_SOURCE")
                evidence = {k: cell[k] for k in ["itemClass", "rarity", "name", "sections", "fingerprint", "stackSize", "stackLimit"] if k in cell}
                unresolved.append(dict(row=cell["row"], column=cell["column"], reason=cell.get("stackIssue", "UNVERIFIED_EXTENT"),
                                       state=cell["state"], evidence=evidence))
            elif "extentConflict" in cell:
                if report["result"] != "PARTIAL" or not cell.get("unresolved") or cell.get("copy") != "FRESH":
                    fail("SNAPSHOT_SCAN_SOURCE")
                evidence = {k: cell[k] for k in ["itemClass", "rarity", "name", "sections", "fingerprint", "stackSize", "stackLimit"] if k in cell}
                unresolved.append(dict(row=cell["row"], column=cell["column"], reason="CLASS_EXTENT_MISMATCH",
                                       state=cell["state"], extentConflict=cell["extentConflict"], evidence=evidence))
            elif cell.get("copy") == "FRESH":
                items.append({k: v for k, v in cell.items() if k not in ["copy", "state", "classWitness", "mlExtent", "dataExtent", "interiorProbe"]})
            elif cell.get("unresolved") or cell.get("copy") == "NO_UPDATE":
                unresolved.append({"row": cell["row"], "column": cell["column"], "reason": cell.get("copy", "EXTENT")})
        probes = len(items)+len(unresolved)+interior
        if request.get("extentPolicy") == "DATA_GRID":
            if report["probes"] < probes:
                fail("SNAPSHOT_SCAN_SOURCE")
            probes = report["probes"]
        if interior > request.get("maxInteriorProbes", 0) or probes > budget:
            fail("SNAPSHOT_ITEM_LIMIT")
        row.update(result=report["result"], items=items, unresolved=unresolved, slotsChecked=len(report["cells"]))
    # scan_sections already checks the final selection after its last
    # measurement and again after any restoration of the original section.
    if not after:
        after = p if kind in SECTIONS else verify_page(p, index)
    row["verifiedAt"] = after["capturedAt"]
    event("VERIFY", row["result"], index, probes)
    return after, row, probes

def endgame_view(p, counts, after, group=0, page=0):
    ready = verify_section(p, p["section"], after)
    args = dict(layout=p["layout"], section=p["section"])
    pid = p["processId"]
    if p.get("memory"):
        grid=memory_grid(p,p["section"],ready["capturedAt"])
        if "gap" in grid:
            return dict(gap=dict(grid["gap"],group=group,page=page))
        actual=grid["counters"]
        if actual==None:
            totals=fresh(pid,action.call(id="poe2/stash-special",inputs=args),grid["capturedAt"])
            actual=totals["counts"]
            grid["capturedAt"]=totals["capturedAt"]
        if actual!=counts:
            fail("SNAPSHOT_ENDGAME_COUNTS_CHANGED")
    else:
        totals = fresh(pid, action.call(id="poe2/stash-special", inputs=args), ready["capturedAt"])
        if totals["counts"] != counts:
            fail("SNAPSHOT_ENDGAME_COUNTS_CHANGED")
        grid = fresh(pid, action.call(id="poe2/stash-special", inputs=dict(args, grid=True)), totals["capturedAt"])
    if (group and grid["group"] != group) or (page and grid["page"] != page):
        fail("SNAPSHOT_ENDGAME_SELECTION")
    event("SECTION", "ENDGAME_VIEW", grid["group"], grid["page"])
    return grid

def endgame_select(p, counts, view, group, page=0):
    maps = p["layout"] == "WAYSTONES"
    if view["group"] != group:
        if maps:
            x, y = [88,158,228,298,368,438,508,578][(group-1)%8], 181 if group <= 8 else 246
        else:
            x, y = 84+62*(group-1), 239
        page = 0
    elif page and page != view["page"]:
        x, y = 185+60*(page-1), 322 if maps else 302
    else:
        return view
    before = verify_section(p, p["section"], view["capturedAt"])
    event("SECTION", "ENDGAME_SELECT", group, page, "SECTION")
    click_and_park(p["processId"], x, y)
    return endgame_view(p, counts, before["capturedAt"], group, page)

def endgame_restore(p, counts, view, entry):
    view = endgame_select(p, counts, view, entry["group"])
    if "gap" in view:
        return view
    view = endgame_select(p, counts, view, entry["group"], entry["page"])
    if "gap" in view:
        return view
    if view["candidates"] != entry["candidates"]:
        fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
    return view

def endgame(ctx, pid):
    request = ctx.inputs["endgame"]
    p = panel(pid, "STASH")
    section = 1 if request["layout"] == "WAYSTONES" else 2
    if p["inputMode"] != "KEYBOARD" or p["selected"] != request["tab"] or p["tabCount"] != request["tabCount"] or p["layout"] != request["layout"] or p["section"] != section:
        fail("SNAPSHOT_ENDGAME_ENTRY")
    _, data, used = read_groups(p, request, ctx.inputs["modifier"])
    event("END", data["result"], p["selected"], used)
    return dict(endgame=data, processId=pid, source="resident-wgc", elapsedMs=task.elapsed_milliseconds())

def read_groups(p, request, modifier):
    pid, section = p["processId"], p["section"]
    args = dict(layout=p["layout"], section=section)
    if modifier==None:
        p=dict(p,memory=True)
        original=memory_grid(p,section,p["capturedAt"])
        if "gap" in original:
            return p,dict(original,items=[],unresolved=[]),0
        counts=original["counters"]
        first=original
        if counts==None:
            first=fresh(pid,action.call(id="poe2/stash-special",inputs=args),p["capturedAt"])
            counts=first["counts"]
            if "attempts" in p:
                p["attempts"].append(dict(source="resident-wgc",status="COUNTERS",section=section))
            original["capturedAt"]=first["capturedAt"]
    else:
        first = fresh(pid, action.call(id="poe2/stash-special", inputs=args), p["capturedAt"])
        counts = first["counts"]
    physical=counts
    items, gaps, reports, used = [], [], [], 0
    if len(counts) != (16 if p["layout"] == "WAYSTONES" else 9):
        fail("SNAPSHOT_ENDGAME_COUNTS")
    if modifier!=None:
        original = endgame_view(p, physical, first["capturedAt"])
    view = original
    for group in request["groups"]:
        total = counts[group-1]
        report = dict(group=group, count=total, pages=[], identified=0)
        reports.append(report)
        if total == None and modifier!=None:
            report["status"] = "UNREADABLE"
            continue
        if total!=None and total > request["maxProbes"]-used:
            report["status"] = "BUDGET"
            continue
        if total==0 and group != view["group"]:
            report["status"] = "COMPLETE"
            continue
        view = endgame_select(p, physical, view, group)
        if "gap" in view:
            return p,dict(view,items=items,unresolved=gaps),used
        entry, seen, start, missing = view, 0, len(items), len(gaps)
        for page in [entry["page"]]+[i for i in range(1,7) if i != entry["page"]]:
            view = endgame_select(p, physical, view, group, page)
            if "gap" in view:
                return p,dict(view,items=items,unresolved=gaps),used
            report["pages"].append(page)
            cells = view["candidates"]
            if modifier==None:
                if request.get("coverage"):
                    visible_inspect(pid,p["layout"],cells,request["evidence"],request["coverage"],view)
                n=collect_page(p,section,view,items)
                seen+=n
                used+=n
                if used>request["maxProbes"]:
                    fail("SNAPSHOT_ITEM_LIMIT")
            else:
                seen += len([c for c in cells if c["state"] == "OCCUPIED"])
            if total!=None and seen > total:
                fail("SNAPSHOT_ENDGAME_COUNT_CONFLICT")
            if modifier!=None:
                used += special_items(pid, section, cells, modifier, request["maxProbes"]-used, items, gaps, endgame=view)
            last = endgame_view(p, physical, view["capturedAt"], group, page)
            if "gap" in last:
                return p,dict(last,items=items[:-len(cells)] if cells else items,unresolved=gaps),used
            if last["candidates"] != cells:
                fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
            view = last
            if seen == total:
                break
        if total==None and modifier==None and len(report["pages"])==6 and seen>0:
            total=seen
            report.update(count=seen,countSource="ENUMERATED")
        if modifier==None and seen!=total:
            gaps.append(dict(section=section,row=1,column=group,reason="COUNTER"))
        report["identified"] = len(items)-start
        report["status"] = "COMPLETE" if report["identified"] == total and len(gaps) == missing else "PARTIAL"
        view = endgame_restore(p, physical, view, entry)
        if "gap" in view:
            return p,dict(view,items=items,unresolved=gaps),used
    view = endgame_restore(p, physical, view, original)
    if "gap" in view:
        return p,dict(view,items=items,unresolved=gaps),used
    last = endgame_view(p, physical, view["capturedAt"], original["group"], original["page"])
    if "gap" in last:
        return p,dict(last,items=items,unresolved=gaps),used
    if last["candidates"] != original["candidates"]:
        fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
    final = verify_section(p, section, last["capturedAt"])
    complete = all([r["status"] == "COMPLETE" for r in reports]) if reports else None not in counts
    result = "COMPLETE" if complete else "PARTIAL"
    data = dict(layout=p["layout"], tab=p["selected"], counts=counts, groups=reports, items=items,
                unresolved=gaps, result=result, capturedAt=first["capturedAt"], verifiedAt=final["capturedAt"],
                restoredGroup=last["group"], restoredPage=last["page"])
    return final, data, used

def guild_ready(current):
    for attempt in range(6):
        if current["layout"] != "UNSUPPORTED":
            break
        event("SETTLE", "GUILD_GRID", current["selected"], attempt+1)
        task.sleep(milliseconds=250)
        current = read_selected(current, current["selected"])
    return current

def guild_snapshot(ctx, pid):
    current = panel(pid, "STASH", stash_kind="GUILD")
    n = current["tabCount"]
    if current["inputMode"] != "KEYBOARD" or not (1 <= current["selected"] and current["selected"] <= n):
        fail("SNAPSHOT_GUILD_ENTRY")
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=180)
    current = read_selected(current, current["selected"])
    event("OPEN", current["layout"], current["selected"], n)
    reverse = current["selected"]-1 > n-current["selected"]
    first = n if reverse else 1
    step = 1 if reverse else -1
    for index in range(current["selected"]+step, first+step, step):
        current = navigate(guild_ready(current), index)
    pages, probes = [], 0
    for index in (range(n, 0, -1) if reverse else range(1, n+1)):
        current = guild_ready(navigate(current, index))
        if current["layout"] not in ["NORMAL", "QUAD", "UNSUPPORTED"]:
            fail("SNAPSHOT_GUILD_LAYOUT")
        current, page, used = scan(current, ctx.inputs, 1024-probes)
        probes += used
        pages.append(page)
    result = "COMPLETE" if all([page["result"] == "COMPLETE" for page in pages]) else "PARTIAL"
    event("END", result, current["selected"], probes)
    return {"stash": dict(schemaVersion=1, stashKind="GUILD", source="resident-wgc", processId=pid,
                          result=result, label=None, tabCount=n, tabs=pages[::-1] if reverse else pages,
                          currencyTab=None, currencyImage=None, verifiedAt=current["capturedAt"],
                          elapsedMs=task.elapsed_milliseconds())}

# Header preserves null vs absent vs empty. Each array is independently
# ordered. A consumer publishes a page only after its final count seal.
def chunk(index, part, field, data):
    stream.emit(type="action.poe2.snapshot-page", payload=dict(index=index, part=part, field=field, data=data))

def deliver(page):
    index = page["index"]
    header = dict(page)
    arrays = {}
    for field in ["items", "unresolved"]:
        if header.get(field) != None:
            arrays[field] = header[field]
            header[field] = []
    if header.get("landingPlan") != None:
        arrays["points"] = header["landingPlan"]["points"]
        header["landingPlan"] = dict(header["landingPlan"], points=[])
    chunk(index, 0, "header", header)
    part = 1
    for field, rows in arrays.items():
        for i in range(0, len(rows), 8):
            chunk(index, part, field, rows[i:i+8])
            part += 1
    chunk(index, part, "commit", {k:len(v) for k,v in arrays.items()})

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    if ctx.inputs.get("stashKind") == "GUILD":
        return guild_snapshot(ctx, pid)
    if "endgame" in ctx.inputs:
        return endgame(ctx, pid)
    if "gemTab" in ctx.inputs:
        entry = panel(pid, "STASH")
        if entry["inputMode"] != "KEYBOARD" or not entry["selected"] or entry["layout"] == "UNSUPPORTED":
            fail("SNAPSHOT_GEM_SELECTION")
        current = navigate(entry, ctx.inputs["gemTab"])
        if current["layout"] != "GEMS_VISIBLE":
            fail("SNAPSHOT_GEM_SELECTION")
        current, page, used = scan(current, ctx.inputs, 500)
        restored = navigate(current, entry["selected"])
        if restored["layout"] != entry["layout"]:
            fail("SNAPSHOT_LAYOUT_CHANGED")
        event("END", page["result"], restored["selected"], used)
        return {"gemPage": page, "processId": pid, "source": "resident-wgc", "elapsedMs": task.elapsed_milliseconds()}
    # A modifier is a binding, never permission to switch the full scan to copies.
    visible = not ctx.inputs.get("clipboard")
    with_sheet = not ctx.inputs.get("visibleContent") or ctx.inputs.get("includeCharacter")
    selection=ctx.inputs.get("visibleSelection")
    if visible:
        tree=action.call(id="poe2/stash-page-memory",inputs=dict(entryTree=True,surface="STASH",expectedProcessId=pid))
        if tree["processId"]!=pid or tree["status"] not in ["TREE_PRESENT","TREE_MISSING","NO_SIGNATURE"]:
            fail("SNAPSHOT_SURFACE")
        event("SETTLE",tree["status"])
    if selection:
        # A mounted root alone has no ordinal. Bind only navigation to the rail.
        current=panel(pid,"STASH")
        if current["inputMode"]!="KEYBOARD" or current["tabCount"]!=selection["tabCount"] or current["selected"]!=selection["selected"] or current["layout"]!=selection["layout"] or any([i>current["tabCount"] for i in selection["pages"]]):
            fail("SNAPSHOT_VISIBLE_SCOPE")
        hud=None
    elif not with_sheet:
        current=fresh(pid,action.call(id="poe2/snapshot-panel",inputs=dict(entryPatch=True)))
        if current.get("stashKind"):
            fail("SNAPSHOT_STASH_KIND_CHANGED")
        if current["inputMode"] != "KEYBOARD" or current["panel"] not in ["HUD","STASH"]:
            fail("SNAPSHOT_VISIBLE_ENTRY")
        hud = current if current["panel"] == "HUD" else None
    else:
        character, hud = sheet(pid)
    if hud:
        event("LOCATE", "HUD_VERIFIED")
        result = action.call(id="poe2/open-stash", inputs={"expectedProcessId": pid})
        label = result["label"]
        if not label or label["capturedAt"][:-1] <= hud["capturedAt"][:-1]:
            fail("SNAPSHOT_STALE_FRAME")
        current = settle_entry(fresh(pid, result["opened"], label["verifiedAt"]))
    if current["selected"] < 1 or current["selected"] > current["tabCount"]:
        fail("SNAPSHOT_VISIBLE_SELECTION")
    event("OPEN", current["layout"], current["selected"], current["tabCount"])
    # Start at the nearer end. Always report in the user's list order.
    n = current["tabCount"]
    cp = ctx.inputs.get("checkpoint")
    if cp != None:
        if (cp.get("tabCount", n) != n or cp.get("currencyTab", 0) > n or
            any([k > n for k in cp.get("pages", [])])):
            fail("SNAPSHOT_CHECKPOINT_SCOPE")
        stream.emit(type="action.poe2.snapshot-index", payload=dict(count=n,
                    selected=current["selected"], at=current["capturedAt"], characterAt=character["verifiedAt"]))
        task.sleep(milliseconds=3000)
        current = verify_page(current, current["selected"])
        stream.emit(type="action.poe2.snapshot-index-end", payload=dict(at=current["capturedAt"]))
    reverse = current["selected"]-1 > n-current["selected"]
    order = range(n, 0, -1) if reverse else range(1, n+1)
    pages, currency, probes = [], 0, 0
    remaining = ctx.inputs.get("maxProbes", 128)
    if cp != None:
        currency = cp.get("currencyTab", 0)
    for index in order:
        if selection and index not in selection["pages"]:
            continue
        if cp != None and "pages" in cp and index not in cp["pages"]:
            continue
        current = navigate(current, index)
        options = dict(ctx.inputs,visibleContent=True) if visible else ctx.inputs
        if current["layout"] == "WAYSTONES" and "tiers" in options:
            options = dict(options, maxProbes=remaining)
        current, page, used = scan(current, options, min(1024, 2048-probes))
        if "tierGroups" in page:
            remaining -= used
        probes += used
        pages.append(page)
        if page["layout"] == "CURRENCY":
            if currency:
                fail("SNAPSHOT_CURRENCY_NOT_UNIQUE")
            currency = index
        if visible:
            deliver(page)
        elif cp != None:
            if "gemOverflow" in page:
                chunk(index, 0, "restored", dict(verifiedAt=page["verifiedAt"], gemOverflow=page["gemOverflow"]))
            else:
                deliver(page)
    if cp == None and "tiers" in ctx.inputs and not any(["tierGroups" in page for page in pages]):
        fail("SNAPSHOT_WAYSTONES_NOT_FOUND")
    if reverse:
        pages = pages[::-1]
    if visible:
        event("END","DELIVERED",current["selected"],probes)
        result = dict(processId=pid,source="VISIBLE_CONTENT",result="DELIVERED",tabCount=n,
                      delivered=[v["index"] for v in pages],elapsedMs=task.elapsed_milliseconds())
        if with_sheet:
            result["characterImage"]=character
        return result
    descriptor = None
    if currency:
        current = navigate(current, currency)
        if current["layout"] != "CURRENCY":
            fail("SNAPSHOT_CURRENCY_CHANGED")
        descriptor = fresh(pid, action.call(id="poe2/currency-scan", inputs={}), current["capturedAt"])
        if descriptor["hud"] != "KEYBOARD" or len(descriptor["slots"]) != 37:
            fail("SNAPSHOT_CURRENCY_PROFILE")
        current = verify_page(current, currency)
    if cp != None:
        event("END", "DELIVERED", current["selected"], probes)
        return dict(characterImage=character, checkpoint=dict(schemaVersion=1, source="resident-wgc",
                    processId=pid, result="DELIVERED", label=label, tabCount=n,
                    delivered=[page["index"] for page in pages], currencyTab=currency or None,
                    currencyImage=descriptor, verifiedAt=current["capturedAt"], elapsedMs=task.elapsed_milliseconds()))
    complete = currency and all([r["result"] in ["COMPLETE", "IMAGE"] for r in pages])
    result = "COMPLETE" if complete else "PARTIAL"
    event("END", result, current["selected"], probes)
    return {"characterImage": character, "stash": {
        "schemaVersion": 1, "source": "resident-wgc", "processId": pid,
        "result": result, "label": label, "tabCount": len(pages), "tabs": pages,
        "currencyTab": currency or None, "currencyImage": descriptor, "verifiedAt": current["capturedAt"],
        "elapsedMs": task.elapsed_milliseconds(),
    }}
