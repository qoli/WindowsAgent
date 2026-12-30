"""Synthetic market-way CLI and price app parser integration, offline only."""

import json
import runpy
import sys
from unittest.mock import Mock, patch
import sqlite3
import subprocess
import tempfile
import time
import unittest
from datetime import datetime, timezone
from pathlib import Path

H = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe/Tools/harness.sh"


class Way(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.db = self.root / "copy.db"
        self.day = datetime.now(timezone.utc).date().isoformat()
        self.save("bases", [dict(EN="Test Shield", TW="試驗盾", Group="armour")])
        self.save(
            "variants",
            [
                dict(
                    Rarity="currency",
                    NameTW="",
                    NameEN="",
                    BaseTW="崇高石",
                    BaseEN="Exalted Orb",
                ),
                dict(
                    Rarity="unique",
                    NameTW="測試",
                    NameEN="Test",
                    BaseTW="試驗盾",
                    BaseEN="Test Shield",
                ),
            ],
        )
        mods = {"增加#%護甲值": {}}
        self.save(
            "appraisal",
            dict(
                revision="7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d",
                modifiers=mods,
                sources={
                    k: mods
                    for k in ("crafted", "fractured", "rune", "desecrated", "enchant")
                },
            ),
        )
        self.conn = sqlite3.connect(self.db)
        self.addCleanup(self.conn.close)
        self.conn.execute(
            "CREATE TABLE public_quotes(league,section,variant,item,fetched,body,PRIMARY KEY(league,section,variant,item))"
        )
        price = dict(
            priceListings=10,
            priceFrom=self.day,
            latestDay=self.day,
            p25Ex=1,
            medianEx=2,
            p75Ex=3,
        )
        self.add(
            "bases",
            "normal",
            14,
            dict(nameEn="Test Shield", baseKind="normal", bands={"80": price}),
        )
        self.add(
            "bases",
            "exceptional_normal",
            14,
            dict(
                nameEn="Test Shield",
                baseKind="exceptional_normal",
                bands={
                    "80": dict(
                        qualities=[dict(price, minQuality=24)],
                        variants=[dict(price, maxQuality=20, sockets=2)],
                    )
                },
            ),
        )
        stat = "explicit.stat_774059442"
        labels = {stat: dict(en="+# to maximum Runic Ward")}
        key = "Test::Test Shield"
        self.add(
            "uniques",
            "standard",
            7,
            dict(
                price,
                nameEn="Test",
                baseEn="Test Shield",
                uniqueKey=key,
                variant="standard",
                optionCount=1,
                optionLabels=labels,
            ),
        )
        self.insert(
            "uniques",
            "standard",
            key,
            dict(
                uniqueKey=key,
                tableDay=self.day,
                optionLabels=labels,
                options=[dict(price, conditions=[[stat, 50, 60]], medianEx=3)],
            ),
        )
        hour = int(time.time()) // 3600 * 3600 - 3600
        self.insert(
            "exchange",
            "",
            "",
            dict(
                league="Demo",
                exPerDiv=100,
                lastHour=datetime.fromtimestamp(hour, timezone.utc).isoformat(),
                items=[dict(nameEn="Exalted Orb", priceEx=1, volume24h=700)],
            ),
        )

    def save(self, name, obj):
        path = self.root / (name + ".json")
        path.write_text(json.dumps(obj))
        return path

    def add(self, section, variant, days, item):
        self.insert(
            section,
            variant,
            "",
            dict(
                league="Demo",
                windowDays=days,
                asOfDay=self.day,
                exPerDiv=100,
                items=[item],
            ),
        )

    def insert(self, section, variant, key, body):
        with self.conn:
            self.conn.execute(
                "INSERT OR REPLACE INTO public_quotes VALUES(?,?,?,?,?,?)",
                ("Demo", section, variant, key, int(time.time()), json.dumps(body)),
            )

    def cli(self, *args, error=None):
        result = subprocess.run(
            [
                H,
                "market-way",
                "--league",
                "Demo",
                "--db",
                self.db,
                "--state",
                self.root,
                *args,
            ],
            text=True,
            capture_output=True,
            timeout=90,
        )
        if error:
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(error, result.stderr)
            return
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def test_offline_parser_and_positions(self):
        item = dict(
            row=1,
            column=1,
            rarity="傳奇",
            name="測試",
            itemClass="塔盾",
            fingerprint="a" * 64,
            sections=[
                ["試驗盾"],
                ["物品等級: 80"],
                ["{ 傳奇詞綴 }", "+55(50-100)最大符文保護"],
            ],
        )
        gear = dict(
            item,
            column=3,
            rarity="稀有",
            name="測試 之盾",
            sections=item["sections"][:2],
        )
        magic = dict(
            gear,
            column=4,
            rarity="魔法",
            name="明亮的試驗盾",
            sections=[[], ["物品等級: 80"]],
        )
        rows = [
            item,
            dict(item, column=2),
            gear,
            magic,
            dict(item, column=5, sections=[]),
            dict(item, column=6, sections=item["sections"] + [["已汙染"]]),
        ]
        stash = self.save(
            "stash",
            dict(
                result="PARTIAL",
                tabs=[
                    dict(
                        index=1,
                        result="COMPLETE",
                        items=rows,
                        verifiedAt="2026-01-01T12:00:00Z",
                    ),
                    dict(index=2, result="PARTIAL", items=None, unresolved=None),
                ],
            ),
        )
        before = self.db.read_bytes()
        report = self.cli("--stash", stash, "--tab", "1")
        self.assertEqual(
            report["coverage"],
            {"REFERENCE": 4, "MISSING_EVIDENCE": 1, "OFFLINE_MISSING_OR_STALE": 1},
            report,
        )
        a, b, c, d, e, f = report["items"]
        self.assertEqual(report["pageAt"], "2026-01-01T12:00:00Z")
        self.assertEqual(a["pageAt"], report["pageAt"])
        self.assertIsNone(report["snapshotAt"])
        self.assertEqual((a["column"], b["column"]), (1, 2))
        self.assertEqual(a["quote"]["groups"], "MATCH")
        self.assertEqual(b["quote"]["rows"][1]["conditions"][0]["min"], 50)
        self.assertEqual(c["scope"], d["scope"])
        self.assertEqual(d["scope"], "WHITE_BASE_ONLY")
        self.assertIsNone(e["quote"])
        self.assertEqual(f["query"]["variant"], "corrupted")
        self.assertEqual(before, self.db.read_bytes())
        self.assertEqual(self.cli("--stash", stash)["gaps"][-1]["tab"], 2)
        self.cli("--stash", stash, "--tab", "3", error="TAB")
        self.cli(
            "--stash",
            self.save("guild", dict(stashKind="GUILD", tabs=[{}])),
            error="PERSONAL_STASH",
        )

    def test_observed_sockets_are_not_query_filters(self):
        gear = dict(
            row=1, rarity="中", name="試驗盾", itemClass="塔盾", fingerprint="a" * 64
        )
        items = [
            dict(gear, column=i, sections=[[], ["物品等級: 80"], *lines])
            for i, lines in enumerate(
                ([["插槽: S S"]], [], [["插槽: S X"]], [["插槽: S"], ["插槽: S"]]), 1
            )
        ]
        stash = self.save(
            "sockets",
            dict(
                result="COMPLETE", tabs=[dict(index=1, result="COMPLETE", items=items)]
            ),
        )
        known, unknown, malformed, duplicate = self.cli("--stash", stash)["items"]
        self.assertEqual(known["observedSockets"], 2)
        self.assertEqual(known["query"]["sockets"], 0)
        self.assertEqual(known["query"]["variant"], "normal")
        self.assertEqual(known["query"], unknown["query"])
        self.assertEqual(known["quote"], unknown["quote"])
        self.assertIsNotNone(known["quote"])
        for item in (unknown, malformed, duplicate):
            self.assertNotIn("observedSockets", item)

    def test_large_projection(self):
        # Both stdin and output exceed typical macOS pipe capacities.
        rows = [
            dict(
                row=i // 24 + 1,
                column=i % 24 + 1,
                rarity="魔法",
                name="明亮的試驗盾",
                itemClass="塔盾",
                fingerprint="b" * 64,
                sections=[[], ["物品等級: 80"], ["甲" * 512]],
            )
            for i in range(576)
        ]
        stash = self.save(
            "large",
            dict(
                result="COMPLETE", tabs=[dict(index=1, result="COMPLETE", items=rows)]
            ),
        )
        report = self.cli("--stash", stash)
        self.assertEqual(report["coverage"], {"REFERENCE": 576})
        self.assertEqual(report["items"][-1]["column"], 24)

    def test_offline_misses_do_not_wait(self):
        with patch.object(sys, "path", sys.path.copy()):
            mod = runpy.run_path(
                str(H.parents[1] / "Skills/poe2-market-way/scripts/way.py")
            )
        market = mod["offline"](self.root, self.db, "Demo")
        stop = Mock()
        stop.is_set.return_value = False
        with sqlite3.connect(market.path) as db:
            self.addCleanup(db.close)
            for i in range(160):
                with self.assertRaisesRegex(
                    mod["WayError"], "OFFLINE_MISSING_OR_STALE"
                ):
                    market.get(
                        db,
                        "uniques",
                        "standard",
                        stop,
                        time.monotonic() + 9,
                        key=f"missing{i}",
                    )
        self.assertTrue(all(c.args == (0,) for c in stop.wait.call_args_list))

    def test_ambiguous_unique(self):
        variants = json.loads((self.root / "variants.json").read_text())
        variants.append(
            dict(variants[-1], BaseEN="Runemastered Shield", BaseTW="符煉盾")
        )
        self.save("variants", variants)
        self.cli("--name", "Test", error="AMBIGUOUS")
        self.assertEqual(
            self.cli("--query", '{"name":"Test","base":"試驗盾"}')["coverage"],
            {"REFERENCE": 1},
        )

    def test_queries(self):
        for name in ("崇高石", "Exalted Orb"):
            self.assertEqual(
                self.cli("--name", name)["items"][0]["quote"]["volume"], 700
            )
        for name in ("測試", "Test"):
            self.assertEqual(
                self.cli("--name", name)["items"][0]["quote"]["groups"], "NO_ROLLS"
            )
        for variant, sockets in (("normal", 0), ("q24", 0), ("socket", 2)):
            q = dict(base="試驗盾", variant=variant, level=80, sockets=sockets)
            self.assertEqual(
                self.cli("--query", json.dumps(q))["items"][0]["quote"]["band"], "80"
            )
        self.cli("--name", "Test Shield", error="LEVEL_REQUIRED")
        self.cli("--query", '{"name":"Test","league":"Other"}', error="REQUEST")
        self.cli("--query", '{"base":"Test Shield","level":true}', error="REQUEST")
        self.cli("--name", "Missing", error="NO_MATCH")

    def test_wal_and_thin(self):
        self.conn.execute("PRAGMA journal_mode=WAL")
        self.add(
            "bases",
            "normal",
            14,
            dict(
                nameEn="Test Shield",
                baseKind="normal",
                bands={
                    "80": dict(priceListings=2, priceFrom=self.day, latestDay=self.day)
                },
            ),
        )
        before = {f.name: f.read_bytes() for f in self.root.glob("copy.db*")}
        out = self.cli("--query", '{"base":"Test Shield","level":80}')
        self.assertEqual(out["coverage"], {"THIN": 1})
        self.assertEqual(
            before, {f.name: f.read_bytes() for f in self.root.glob("copy.db*")}
        )
        with self.conn:
            self.conn.execute(
                "UPDATE public_quotes SET fetched=fetched-3601 WHERE section='exchange'"
            )
        self.assertEqual(
            self.cli("--name", "崇高石")["coverage"], {"OFFLINE_MISSING_OR_STALE": 1}
        )
