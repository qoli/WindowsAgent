"""Read-only integration tests with a synthetic WAL-backed price ledger."""
import json
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import unittest

CLI = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe/Tools/harness.sh"
RAW = "物品種類: 戒指\r\n稀有度: 稀有\r\n測試\r\n金戒指\r\n--------\r\n{ 前綴 }\n+12(10-15)生命\r\n"


def fixture(root):
    db = sqlite3.connect(root / "fixture.sqlite3")
    db.executescript("""
        PRAGMA journal_mode=WAL;
        CREATE TABLE valued_snapshots(check_id PRIMARY KEY,league,source,observed_us,observed_at,
            name,base,corrupted,outcome,price,response_id,display_at,display_us,provider,
            conditions,reference,cached_from,sample_count,estimated_d,value_method,conversion_at);
        CREATE TABLE copies(check_id,raw_text);
        CREATE TABLE responses(event_id,check_id,provider,at,partial,error,match_count);
        CREATE TABLE offers(response_id,position,currency,amount);
    """)
    for n, league, status in [(1, "Demo", "priced"), (2, "Demo", "cancelled"), (3, "Other", "priced")]:
        db.execute("""INSERT INTO valued_snapshots VALUES(?,?,'clipboard',?,'seen','測試','金戒指',
                   0,?,?,?,'displayed',?,'進階','生命 >= 10',NULL,NULL,1,NULL,NULL,NULL)""",
                   (n, league, n, status, f"{n} chaos", n, n))
        db.execute("INSERT INTO responses VALUES(?,?,'official','quoted',0,'',1)", (n, n))
        db.execute("INSERT INTO offers VALUES(?,1,'chaos',?)", (n, n))
        db.execute("INSERT INTO copies VALUES(?,?)", (n, RAW))
    db.commit()
    item = dict(itemClass="戒指", rarity="稀有", name="測試", column=1)
    items = [dict(item, row=i, sections=[["金戒指"], lines]) for i, lines in enumerate([
        ["+12生命"], ["+12生命"], ["+13生命"], ["+12生命", "已汙染"],
        ["{ 前綴 }", "+12(10-15)生命"]], 1)]
    stash = dict(result="PARTIAL", tabs=[dict(index=1, result="COMPLETE", items=items),
                                        dict(index=8, result="IMAGE", items=None, unresolved=None)])
    (root / "stash.json").write_text(json.dumps(stash))
    return db


class History(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.db = fixture(self.root)
        self.addCleanup(self.db.close)

    def read(self, *args, league="Demo", fail=False):
        result = subprocess.run([CLI, "price-history", "--league", league, "--db", "fixture.sqlite3", *args],
                                cwd=self.root, capture_output=True, text=True)
        if fail:
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(result.stdout)
            return
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def test_recent_wal(self):
        files = [self.root / x for x in ("fixture.sqlite3", "fixture.sqlite3-wal")]
        before = [p.read_bytes() for p in files]
        r = self.read("--name", "金戒")
        self.assertEqual(before, [p.read_bytes() for p in files])
        self.assertFalse(r["provesOwnership"])
        row, = r["items"]
        self.assertEqual(row["outcome"], "cancelled")
        self.assertEqual(row["quote"]["price"], "1 chaos")
        self.assertEqual(row["quote"]["samples"], [{"currency": "chaos", "amount": 1}])
        self.assertEqual(self.read(league="Missing")["items"], [])

    def test_stash(self):
        r = self.read("--stash", "stash.json")
        self.assertEqual(r["result"], "PARTIAL")
        self.assertIn(dict(tab=8, reason="IMAGE"), r["gaps"])
        self.assertEqual([x["row"] for x in r["items"]], [1, 2, 3, 4, 5])
        self.assertEqual(r["coverage"], dict(VISIBLE_AFFIXES=2, NAME_ONLY=2, EXACT=1))
        self.assertEqual(r["items"][2]["differences"], {"AFFIX_OR_DESCRIPTION": 2})
        self.assertEqual(r["items"][3]["differences"], {"CORRUPTION": 2})
        self.assertEqual([x["quote"] and x["quote"]["checkId"] for x in r["items"]], [1, 1, None, None, 1])

    def test_trade_note_is_diagnostic_only(self):
        path = self.root / "stash.json"
        stash = json.loads(path.read_text())
        items = stash["tabs"][0]["items"]
        note = ["備註: ~b/o 5 chaos"]
        for i in (0, 2, 3):
            items[i]["sections"].append(note)
        items[1]["sections"].append(["備註: 私人備忘"])
        path.write_text(json.dumps(stash))
        rows = self.read("--stash", "stash.json")["items"]
        for row, reason in zip(rows, ["TRADE_NOTE_ONLY", "AFFIX_OR_DESCRIPTION",
                                      "AFFIX_OR_DESCRIPTION", "CORRUPTION"]):
            self.assertEqual(row["differences"], {reason: 2})
            self.assertEqual(row["status"], "NAME_ONLY")
            self.assertIsNone(row["quote"])
        self.assertEqual(rows[4]["status"], "EXACT")
        self.db.execute("UPDATE copies SET raw_text=raw_text || ?", ("--------\n" + note[0],))
        self.db.commit()
        rows = self.read("--stash", "stash.json")["items"]
        self.assertEqual(rows[4]["differences"], {"TRADE_NOTE_ONLY": 2})
        self.assertIsNone(rows[4]["quote"])

    def test_ambiguous(self):
        self.db.execute("UPDATE copies SET raw_text=? WHERE check_id=2", (RAW.replace("10-15", "11-13"),))
        self.db.commit()
        row = self.read("--stash", "stash.json")["items"][0]
        self.assertEqual(row["status"], "AMBIGUOUS")
        self.assertIsNone(row["quote"])

    def test_missing_db(self):
        self.read("--db", "absent", fail=True)
        self.assertFalse((self.root / "absent").exists())
