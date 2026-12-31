"""Private-file handoff and logical positions, using only synthetic pages."""
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
RULE = ROOT / "Rules/PathOfExileSteam.exe"
sys.path[:0] = [str(RULE / "Skills/poe2-snapshot/scripts"), str(RULE / "Tools"),
                str(ROOT / ".agents/skills/use-windows-pc/scripts")]
import poe2_visible as visible
from poe2_evidence import StateError


def item(row=1, column=1, **fields):
    return dict(row=row, column=column, width=1, height=1, identification="UNKNOWN",
                metadataKey="Test", missing=["price"], **fields)


class TestVisible(unittest.TestCase):
    def test_visible_title_is_slot_and_deck_bound(self):
        from poe2_visible_names import name_coverage, enrich, tip_name
        from poe2_merchant_sell import visible_identity
        index = ({"Alpha": ["prefix", "冷的", [[12, 14]]]}, "abc")
        self.assertEqual(name_coverage(index), {"Alpha": [0, 12, 14]})
        self.assertEqual(name_coverage(None), {})
        for loc in [dict(row=1, column=4), dict(row=7, column=1, section=2, group=7, page=1)]:
            it = dict(loc, baseName="石板", identification="IDENTIFIED", rarity="MAGIC",
                      metadataKey="Test/A", missing=["name", "price"],
                      affixes=[dict(group="explicit", id="Alpha", rolls=[9])])
            tip = dict(loc, lines=["強韌的石板", "+2力量"])
            for lines in [["石板"], ["石板", "強韌的石板"], ["強韌的石板", "未鑑定"],
                          ["強韌的石板", "稀有的石板"], ["強韌的石板: 2"]]:
                self.assertIsNone(tip_name(it, [dict(tip, lines=lines)]))
            for bad in [[tip, tip], [dict(tip, group=8)], [dict(tip, column=2)], [dict(tip, page=2)]]:
                self.assertIsNone(tip_name(it, bad))
            self.assertIsNone(tip_name(dict(it, affixes=[]), [tip]))
            if "section" not in loc:
                original = visible_identity(it)
            page = dict(source="process-memory", items=[it], tooltipEvidence=[tip])
            self.assertEqual(enrich(page, index), 1)
            self.assertEqual((it["name"], it["nameSource"]), ("強韌的石板", "VISIBLE_TOOLTIP"))
            self.assertEqual(it["missing"], ["price"])
            if "section" not in loc:
                self.assertEqual(visible_identity(it), original)

    def test_same_base_separate_cells(self):
        a = dict(item(), width=2, height=4)
        self.assertEqual(visible.verify_items([a, item(column=3)], 5, 12), 9)
        for conflict in [item(4, 2), item(6), item(2, 3, fingerprint="a"*64),
                         item(2, 3, affixes=[])]:
            with self.assertRaises(StateError):
                visible.verify_items([a, conflict], 5, 12)

    def test_pages_and_counters(self):
        sites = [item(group=g, page=1, section=1) for g in (1, 2)]
        page = dict(layout="WAYSTONES", items=sites, result="COMPLETE", unresolved=[],
                    sections=[dict(section=1, groups=[dict(group=g, count=1, identified=1,
                                                           status="COMPLETE") for g in (1, 2)])])
        self.assertEqual(visible.verify_page(page), 2)
        sites[1]["group"] = 1
        with self.assertRaises(StateError):
            visible.verify_page(page)
        gems = dict(layout="GEMS_VISIBLE", items=[item(30, 12)], result="COMPLETE",
                    unresolved=[], reportedCount=2)
        with self.assertRaises(StateError):
            visible.verify_page(gems)
        gems["reportedCount"] = 1
        self.assertEqual(visible.verify_page(gems), 1)

    def test_partial_stream(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            pages = visible.Pages(path)

            def send(n, field, data):
                pages.receive({"type": "action.poe2.snapshot-page", "payload": dict(
                    index=1, part=n, field=field, data=data)}, "invocation")

            send(0, "header", dict(index=1, layout="NORMAL", items=[], unresolved=[],
                                   source="process-memory", result="COMPLETE"))
            with self.assertRaises(StateError):
                send(2, "commit", dict(items=0, unresolved=0))
            self.assertEqual(list(path.iterdir()), [])
            send(1, "items", [item()])
            send(2, "commit", dict(items=1, unresolved=0))
            self.assertTrue((path / "tab-1.json").is_file())
            with self.assertRaises(StateError):
                send(0, "header", {})


    def test_resume_visible_gaps(self):
        import json
        from types import SimpleNamespace
        from unittest.mock import patch
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)/"visible_content"
            parent = root/"stash-example"
            parent.mkdir(parents=True)
            version = {"generation":"a"*64}
            source = dict(invocationId="act_old",ruleVersion=version,action="poe2/snapshot")
            visible.save(parent/"accepted.json", source)
            page = dict(index=1, layout="NORMAL", result="COMPLETE", items=[item()], occupied=1,
                        source="process-memory", unresolved=[])
            gap = dict(index=2, layout="CURRENCY", result="PARTIAL", items=[], occupied=None,
                       source="process-memory", unresolved=[{"reason":"PAGE_FIXED_PANEL"}])
            data = dict(source="VISIBLE_CONTENT", processId=7, tabCount=3, coverage="PARTIAL",
                        tabs=[page, gap, dict(page,index=3)], lastSelected=1,
                        invocationId="act_old",ruleVersion=version)
            old, new = visible.MOUNTED_IMPORT
            old_version = dict(generation=old)
            visible.save(parent/"accepted.json", dict(source, ruleVersion=old_version))
            visible.seal_stash(parent, dict(data, ruleVersion=old_version))
            sel, kept = visible.resume_plan(root, parent.name, None, dict(generation=new), 7)
            self.assertEqual(sel["pages"], [2])
            self.assertEqual([kept[i]["provenance"]["generation"] for i in (1, 3)], [old, old])
            for pid, dest in [(8, new), (7, "b"*64)]:
                with self.assertRaises(StateError):
                    visible.resume_plan(root, parent.name, None, dict(generation=dest), pid)
            visible.save(parent/"accepted.json", source)
            visible.seal_stash(parent, data)
            capture = dict(foreground=dict(process_id=7,executable_name="Game"),
                           rule=dict(version,schemaVersion=7,status="matched",id="Game"),
                           created_at="2026-01-01T00:00:00Z")
            def invoke(action, args, *, reviewed_rule, on_event, on_accepted):
                self.assertEqual(args,dict(expectedProcessId=7,visibleContent=True,visibleSelection=dict(
                    tabCount=3,pages=[2],selected=1,layout="NORMAL")))
                on_accepted("act_new", 1, version)
                header = dict(gap, items=[], unresolved=[], result="COMPLETE")
                for j,(field,part) in enumerate([("header",header),("items",[item()]),
                                                ("commit",dict(items=1,unresolved=0))]):
                    on_event(dict(type="action.poe2.snapshot-page",
                                  payload=dict(index=2,part=j,field=field,data=part)), "act_new")
                return dict(invocationId="act_new", ruleVersion=version, output=dict(
                    processId=7, source="VISIBLE_CONTENT", result="DELIVERED", tabCount=3, delivered=[2]))
            stream = SimpleNamespace(RULE="Game",invoke=invoke)
            with (patch.object(visible,"state_root",return_value=Path(tmp)),
                  patch.object(visible,"check_catalog"),patch.object(visible,"load_index",return_value=None)):
                saved = visible.observe("stash", capture, stream=stream, resume=parent.name)
            result = json.loads(Path(saved["json_path"]).read_bytes())
            self.assertEqual((result["coverage"],result["inherited"],result["segmentDelivered"],result["itemCount"]),
                             ("COMPLETE",[1,3],[2],3))
            self.assertEqual(result["delivered"], [1,2,3])
            self.assertEqual([t["provenance"]["invocationId"] for t in result["tabs"]],
                             ["act_old","act_new","act_old"])
            for key, rule, pid in [(parent.name,version,8), ("..",version,7),
                                   (parent.name,dict(generation="e"*64),7)]:
                with self.assertRaises(StateError):
                    visible.resume_plan(root,key,None,rule,pid)
            original = parent/"stash.json"
            self.assertEqual(json.loads(original.read_text()),data)
            original.write_bytes(original.read_bytes()+b" ")
            with self.assertRaises(StateError):
                visible.resume_plan(root,parent.name,None,version,7)


class TestVisibleNames(unittest.TestCase):
    def test_identified_words_and_rejections(self):
        from poe2_visible_names import magic_name, enrich
        words = {"A": ("prefix", "寒冷的", [(1, 4)]), "B": ("suffix", "霧之", [(2, 3)])}
        a = dict(group="explicit", id="A", rolls=[1])
        b = dict(group="explicit", id="B", rolls=[3])
        it = dict(item(), identification="IDENTIFIED", rarity="MAGIC", baseName="戒指",
                  missing=["name", "corrupted"], affixes=[b, a])
        self.assertEqual(magic_name(it, words), "寒冷的霧之戒指")
        self.assertEqual(magic_name(dict(it, affixes=[a]), words), "寒冷的戒指")
        self.assertEqual(magic_name(dict(it, affixes=[b]), words), "戒指 霧之")
        for args in [dict(affixes=[dict(a, rolls=[0])]), dict(affixes=[dict(a, rolls=[True])]),
                     dict(affixes=[a, a]), dict(affixes=[dict(a, id="Z"), b]),
                     dict(affixes=[]), dict(identification="UNKNOWN"), dict(identification="UNIDENTIFIED"),
                     dict(name="原名"), dict(rarity="RARE"), dict(missing=["name", "affixes"])]:
            self.assertIsNone(magic_name(dict(it, **args), words))
        self.assertFalse(enrich(dict(items=[it], source="resident-wgc"), (words, "digest")))
        self.assertEqual(enrich(dict(items=[it], source="process-memory"), (words, "digest")), 1)
        self.assertEqual(it["missing"], ["corrupted"])
        self.assertNotIn("corrupted", it)
        self.assertEqual(it["nameIndexSha256"], "digest")

    def test_index_blocks_ambiguity(self):
        import json
        from poe2_visible_names import index_pages
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "refs.html"
            text = '<html lang="zh-Hant">https://www.poe2way.com/db/'
            for key, name in [("A", "－甲"), ("B", "乙"), ("B", "丙"), ("C", "")]:
                mod = dict(gen="prefix", name={"zh-Hant": name, "actualLocales": {"zh-Hant": "zh-Hant"}},
                           stats=[["stat", 1, 3]])
                text += json.dumps(dict(id=key, tier=1, mod=mod), ensure_ascii=False, separators=(",", ":"))
            path.write_text(text)
            self.assertEqual(index_pages(tmp)["words"], {"A": ("prefix", "－甲", ((1, 3),))})
            path.write_text(text.replace('lang="zh-Hant"', 'lang="en"'))
            with self.assertRaises(StateError):
                index_pages(tmp)
