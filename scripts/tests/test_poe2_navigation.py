import copy
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

NAV = (
    Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe/Tools/navigation"
)
sys.path.insert(0, str(NAV))
try:
    from review_sessions import assignment, make_index, compare, review, travel
finally:
    sys.path.pop(0)


def stream(tag=0):
    return b"\n".join(
        json.dumps(dict(T=t, Mode=x, tag=tag)).encode()
        for t, x in enumerate(
            [
                "LOCK",
                "EXPLORE",
                "MAP",
                "MAP",
                "EXPLORE",
                "STILL",
                "MAP",
                "NO_ROUTE",
                "HIDE",
                "LOCK",
            ],
            10,
        )
    )


def pair():
    result = []
    for k, arm in enumerate(("visible", "hidden")):
        r = make_index(stream(k))
        r.update(
            instance=arm + str(k),
            pair="p1",
            layout="doors",
            cohort="endgame",
            arm=arm,
            verified=True,
            finished=True,
            exclude=[[18, 19]],
        )
        r["events"][0]["purpose"] = "navigation"
        r["events"][1]["purpose"] = "navigation" if k else "unclear"
        result.append(r)
    return result


class ReviewTests(unittest.TestCase):
    def test_invalid_or_repeated_slots_outside_selection(self):
        for line in (b"null", b"[]", b'{"T":9,"Mode":[]}', b'{"T":10,"Mode":"LOCK"}'):
            with self.subTest(line=line):
                self.assertRaises(
                    ValueError, make_index, line + b"\n" + stream(), 14, 18
                )

    def test_single_map_cli_keeps_all_reasons_separate(self):
        r = pair()[0]
        r["events"][0]["purpose"] = "progress"
        r["events"][1]["purpose"] = "other"
        with tempfile.TemporaryDirectory() as temporary:
            form = Path(temporary) / "review.json"
            form.write_text(json.dumps(r), encoding="utf-8")
            output = subprocess.check_output(
                [sys.executable, NAV / "review_sessions.py", "score", form]
            )
        result = json.loads(output)
        self.assertEqual(result, review(r))
        self.assertEqual(result["allOpens"], 2)
        self.assertEqual(result["findOpens"], 0)
        self.assertEqual(result["progressOpens"], 1)
        self.assertEqual(result["otherOpens"], 1)
        self.assertNotIn("differences", result)

    def test_malformed_forms_do_not_report_zero_opens(self):
        for key, value in (
            ("schema", True),
            ("sha256", "wrong"),
            ("exclude", {}),
            ("events", {}),
            ("events", [[]]),
        ):
            with self.subTest(key=key, value=value):
                r = pair()[0]
                r[key] = value
                self.assertRaises(ValueError, review, r)

    def test_adjacent_and_separate_openings(self):
        m = make_index(stream())
        self.assertEqual(m["candidates"], [[12, 13], [16, 16]])
        self.assertEqual(make_index(stream(), 14, 18)["candidates"], [[16, 16]])
        self.assertRaises(ValueError, review, m)
        self.assertRaises(ValueError, make_index, b'{"decision":{"T":1}}')
        self.assertRaises(ValueError, make_index, stream() + b"\n" + stream())

    def test_missing_is_never_a_zero(self):
        m = make_index(stream(), 9, 21)
        self.assertEqual(m["missing"], [[9, 9], [20, 21]])
        r = pair()[0]
        r["missing"] = [[17, 17]]
        self.assertRaises(ValueError, review, r)

    def test_known_duration_and_counts(self):
        q = pair()
        a = review(q[0])
        self.assertEqual(
            (a["activeSeconds"], a["openSeconds"], a["findOpens"], a["unclear"]),
            (8, 3, 1, 1),
        )
        v = compare(q)
        self.assertEqual(v["differences"]["findPer10m"]["visibleMinusHidden"], -75)
        self.assertEqual(v["differences"]["allPer10m"]["visibleMinusHidden"], 0)
        self.assertEqual(v["differences"]["finished"]["equal"], 1)
        q[0]["events"] = []
        self.assertEqual(review(q[0])["findPer10m"], 0)

    def test_mixed_or_incomplete_pairs_rejected(self):
        self.assertRaises(ValueError, compare, [])
        self.assertRaises(ValueError, compare, pair()[:1])
        for key, value in [
            ("layout", "other"),
            ("cohort", "campaign"),
            ("arm", "visible"),
            ("verified", False),
            ("instance", "visible0"),
            ("finished", None),
            ("pair", "p2"),
            ("exclude", [[9, 9]]),
        ]:
            q = pair()
            q[1][key] = value
            with self.subTest(key=key):
                self.assertRaises(ValueError, compare, q)
        q = pair()
        q[1]["sha256"] = q[0]["sha256"]
        self.assertRaises(ValueError, compare, q)

    def test_overlap_and_false_positives(self):
        r = pair()[0]
        for x in ([12, 13], [14, 14], [18, 19], [16, 15]):
            d = copy.deepcopy(r)
            d["events"][1].update(first=x[0], last=x[1])
            self.assertRaises(ValueError, review, d)
        r["events"][1]["purpose"] = "unreviewed"
        self.assertRaises(ValueError, review, r)

    def test_order_is_static_and_paired(self):
        a = assignment(20, 991)
        self.assertEqual(a, assignment(20, 991))
        self.assertTrue(all(sorted(z["order"]) == ["hidden", "visible"] for z in a))
        self.assertEqual(len(set(z["pair"] for z in a)), 20)


class TravelTest(unittest.TestCase):
    @staticmethod
    def log(*samples):
        return b"\n".join(
            json.dumps(
                dict(T=t, Segment=g, Mode=mode, P=dict(X=x, Y=y), Linked=link)
            ).encode()
            for t, g, mode, x, y, link in samples
        )

    def test_reverse_and_partial_overlap(self):
        r = travel(
            self.log(
                (1, 1, "LOCK", -40, 0, False),
                (2, 1, "EXPLORE", 0, 0, True),
                (3, 1, "RETURN", -20, 0, True),
                (4, 1, "EXPLORE", 20, 0, True),
            )
        )
        self.assertEqual((r["measuredPx"], r["repeatedPx"]), (100, 40))
        self.assertEqual(r["repeatedShare"], 0.4)

    def test_crossing_gap_map_and_respawn(self):
        r = travel(
            self.log(
                (1, 1, "LOCK", 0, 0, False),
                (2, 1, "EXPLORE", 40, 0, True),
                (3, 1, "MAP", 0, 0, False),
                (4, 1, "RETURN", 20, -20, False),
                (5, 1, "EXPLORE", 20, 20, True),
                (7, 2, "LOCK", 40, 0, False),
                (8, 2, "EXPLORE", 0, 0, True),
                (9, 2, "STILL", 1, 0, True),
            )
        )
        self.assertEqual((r["missing"], r["segments"]), ([[6, 6]], 2))
        self.assertEqual((r["measuredPx"], r["repeatedPx"]), (120, 0))
        self.assertEqual(r["subThresholdSteps"], 1)

    def test_same_segment_remembers_without_bridging(self):
        raw = self.log(
            (5, 1, "LOCK", 0, 0, False),
            (6, 1, "EXPLORE", 40, 0, True),
            (7, 1, "NO_ROUTE", 40, 8, False),
            (8, 1, "RETURN", 0, 8, True),
        )
        r = travel(raw)
        self.assertEqual((r["measuredPx"], r["repeatedPx"]), (80, 40))
        self.assertIsNone(travel(raw, 6, 7)["repeatedShare"])
        self.assertEqual(travel(raw, 7, 8)["repeatedPx"], 0)

    def test_reject_invalid_links(self):
        self.assertRaises(ValueError, travel, stream())
        for x in (71, float("nan"), True):
            with self.assertRaises(ValueError):
                travel(
                    self.log(
                        (1, 1, "LOCK", 0, 0, False),
                        (2, 1, "EXPLORE", x, 0, True),
                    )
                )


if __name__ == "__main__":
    unittest.main()
