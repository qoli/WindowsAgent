"""Offline CLI contract. All stash entries and quotes are synthetic."""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

HARNESS = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe/Tools/harness.sh"


class Radar(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        (self.root / "demo").mkdir()
        self.original = dict(name_tw="樣本", name="Sample", base_tw="手套", base_type="Gloves",
                             type="UniqueArmours", kind="stash", key="a", corrupted=False,
                             ts=100, value_div=3, value_ex=6,
                             w={"24h": [.25, 1, 0, -.5, None, 0, 0, [1], .2, .3]})
        self.feed = [self.original, dict(self.original, key="b", base_type="Runemastered Gloves",
                                         base_tw="符煉手套", value_div=7, value_ex=14)]
        self.item = dict(name="樣本", row=1, column=1, rarity="傳奇", fingerprint="a"*64,
                         sections=[["手套"], ["屬性"]])

    def invoke(self, items, league="Demo", bad=False, **extra):
        tab = dict(index=3, result="COMPLETE", items=items)
        stash = dict(result="COMPLETE", tabs=[tab] + extra.pop("more", []), **extra)
        status = dict(leagues=[dict(league="Demo", slug="demo", latest_ts=100, items=len(self.feed))])
        for name, data in [("stash.json", stash), ("status.json", status),
                           ("demo/items.json", dict(league="Demo", latest_ts=100, items=self.feed))]:
            (self.root / name).write_text(json.dumps(data))
        r = subprocess.run([HARNESS, "market-radar", "--stash", self.root / "stash.json",
                            "--league", league, "--offline", self.root], capture_output=True, text=True)
        self.assertEqual(r.returncode, int(bad), r.stderr)
        if bad:
            self.assertFalse(r.stdout)
            return r.stderr
        return json.loads(r.stdout)

    def test_positions_and_counterpart(self):
        r = self.invoke([self.item, dict(self.item, row=2),
                         dict(self.item, row=3, sections=[["符煉手套"], ["屬性"]])])
        self.assertEqual(r["result"], "COMPLETE")
        self.assertEqual(r["estimates"]["div"], {"count": 3, "value": 13})
        first, _, upgraded = r["items"]
        self.assertTrue(first["quote"]["swept24h"])
        self.assertEqual(first["quote"]["change24h"], .25)
        self.assertEqual(first["upgrade"]["runemasteredMinusOriginal"]["div"], 4)
        self.assertEqual(first["upgrade"]["materialCost"], "NOT_INCLUDED")
        self.assertEqual(upgraded["upgrade"]["status"], "ALREADY_RUNEMASTERED")

    def test_corruption_and_gaps(self):
        self.feed.append(dict(self.original, corrupted=True, value_div=1, key="c", w={}))
        r = self.invoke([dict(self.item, sections=[["手套"], ["已汙染"]]),
                         dict(self.item, row=2, sections=[["錯誤底材"]]),
                         dict(self.item, row=3, sections=[]), self.item])
        self.assertEqual(r["result"], "PARTIAL")
        self.assertEqual(r["estimates"]["div"]["value"], 1)
        self.assertIsNone(r["items"][0]["quote"]["swept24h"])
        self.assertEqual(r["coverage"], dict(MATCHED=1, NO_MATCH=1, MISSING_IDENTITY=1, DUPLICATE_POSITION=1))

    def test_nullable_tabs(self):
        image = dict(index=8, layout="CURRENCY", result="IMAGE", items=None, unresolved=None)
        normal = dict(image, index=9, layout="NORMAL", result="COMPLETE")
        for tab, reason in [(image, "IMAGE"), (normal, "MISSING_ITEMS")]:
            r = self.invoke([self.item], more=[tab])
            self.assertEqual(r["result"], "PARTIAL")
            self.assertEqual(r["coverage"], {"MATCHED": 1})
            self.assertIn(dict(tab=tab["index"], reason=reason), r["gaps"])

    def test_ambiguous_or_invalid(self):
        self.feed.append(self.original)
        self.assertEqual(self.invoke([self.item])["coverage"], {"AMBIGUOUS": 1})
        self.assertIn("RADAR_LEAGUE", self.invoke([], league="Other", bad=True))
        self.assertIn("PERSONAL_STASH_REQUIRED", self.invoke([], bad=True, stashKind="GUILD"))
