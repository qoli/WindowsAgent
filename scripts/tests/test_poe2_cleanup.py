"""Synthetic item projections, HTTP watches and approved subsets only."""

import copy
import hashlib
import io
import json
import os
import sys
import tempfile
import unittest
from datetime import timedelta
from pathlib import Path
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Skills/poe2-stash-cleanup/scripts"),
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_cleanup as c  # noqa: E402
import poe2_cleanup_policy as policy  # noqa: E402
import poe2_stream as stream  # noqa: E402


REF = "act_review"
AT = "2026-01-01T00:02:01.2001234Z"
NOW = c.utc(AT) + timedelta(seconds=30)
VERSION = {"generation": "b" * 64, "packageSha256": "a" * 64}
REQUEST = {
    "mode": "REVIEW",
    "expectedProcessId": 7,
    "layout": "QUAD",
    "modifier": "WIN_AS_CTRL",
    "tabIndex": 2,
}


def gear(
    row,
    column,
    *,
    kind="頭部",
    name="測試頭盔",
    rarity="中",
    lines=(),
    properties=(),
    protection="NONE",
):
    groups = [["測試基底"] if rarity in ("Rare", "稀有") else []]
    groups.extend([["護甲: 16", *properties], ["需求:", "等級: 3"], ["物品等級: 14"]])
    if lines:
        groups.append(list(lines))
    value = dict(
        row=row,
        column=column,
        width=2,
        height=2,
        itemClass=kind,
        rarity=rarity,
        name=name,
        sections=groups,
        restriction=protection,
    )
    text = "\n".join("\0".join(g) for g in [[kind, rarity, name], *groups])
    value["fingerprint"] = hashlib.sha256(text.encode()).hexdigest()
    return value


def belt_item(column, kind="護符", level=12, *, effect="+20%冰冷抗性", trigger="觸發"):
    charm = kind == "護符"
    item = gear(1, column, kind=kind, name="測試護符" if charm else "優質" + kind)
    properties = [
        "持續 5 秒" if charm else "3 秒內恢復 80 " + kind[:2],
        "每次使用會從 30 充能次數中消耗 10 次",
        "目前有 0 充能次數",
    ]
    groups = [[], properties, ["需求: 等級 4"], [f"物品等級: {level}"]]
    if charm:
        properties.append(effect)
        groups.extend([["{ 固定詞綴 }", trigger], ["達成特定條件時會自動使用。"]])
    else:
        groups.append(["右鍵點擊以喝下藥劑。"])
    item.update(width=1, height=1 if charm else 2, sections=groups)
    item["fingerprint"] = c.fingerprint(item)
    return item


def evidence():
    return {
        "invocationId": REF,
        "actionId": c.ACTION,
        "ruleVersion": VERSION,
        "runtime": stream.RUNTIME,
        "ruleId": stream.RULE,
        "state": "COMPLETED",
        "output": {
            "schemaVersion": 1,
            "mode": "REVIEW",
            "processId": 7,
            "tabIndex": 2,
            "tabCount": 5,
            "layout": "QUAD",
            "modifier": "WIN_AS_CTRL",
            "result": "COMPLETE",
            "source": "resident-wgc",
            "verifiedAt": AT,
            "elapsedMs": 1800,
            "unresolved": [],
            "items": [
                gear(1, 1, kind="弓", name="劇情用弓"),
                gear(1, 3),
                gear(
                    2,
                    6,
                    kind="手套",
                    rarity="魔法",
                    properties=["品質: +7% (augmented)", "插槽: S"],
                    lines=["+9 閃避值"],
                ),
                gear(5, 1, rarity="稀有", lines=["+34 最大生命", "+12% 火焰抗性"]),
                gear(12, 1, kind="戒指", protection="CLASS"),
                gear(23, 23, rarity="傳奇", protection="RARITY"),
            ],
        },
    }


def approved(report):
    plan = c.review(report, REF)
    return {
        "mode": "WITHDRAW",
        "confirmation": c.CONFIRMATION,
        "reviewInvocationId": REF,
        "reviewDigest": plan["reviewDigest"],
        "items": [
            {"id": "R1C3", "decision": "SELL"},
            {"id": "R2C6", "decision": "SALVAGE"},
        ],
    }


def moved(inputs):
    report = evidence()
    report["invocationId"] = "act_withdraw"
    out = report["output"]
    del out["unresolved"]
    out.update(
        mode="WITHDRAW",
        result="VERIFIED",
        verified=len(inputs["items"]),
        reviewInvocationId=REF,
        verifiedAt="2026-01-01T00:02:40Z",
        items=[
            dict(x, inventoryRow=2, inventoryColumn=3 + i * 4)
            for i, x in enumerate(inputs["items"])
        ],
    )
    return report


class Cleanup(unittest.TestCase):
    def setUp(self):
        self.record = evidence()
        self.ask = approved(self.record)
        self.run = Mock()
        self.fetch = Mock(return_value=self.record)

    def test_plain_flasks_and_spare_charms_require_exact_approval(self):
        page = self.record["output"]
        page["items"] = [
            belt_item(1, "生命藥劑"),
            belt_item(2, "魔力藥劑"),
            belt_item(3, level=4),
            belt_item(4, level=16),
            belt_item(5, level=16),
            belt_item(6, effect="+30%冰冷抗性"),
            belt_item(7, trigger="不同觸發"),
            belt_item(8, level=31),
        ]
        plan = c.review(self.record, REF)
        self.assertEqual(
            [v["id"] for v in plan["groups"]["SELL"]], ["R1C1", "R1C2", "R1C3", "R1C5"]
        )
        self.assertEqual(
            [v["id"] for v in plan["groups"]["KEEP"]], ["R1C4", "R1C6", "R1C7", "R1C8"]
        )
        # Same digest, distinct locations. The reserve is not selectable.
        self.assertEqual(
            page["items"][3]["fingerprint"], page["items"][4]["fingerprint"]
        )
        req = dict(self.ask, reviewDigest=plan["reviewDigest"])
        for key, label in [("R1C4", "SELL"), ("R1C2", "SALVAGE"), ("R1C7", "SELL")]:
            with self.assertRaises(c.StateError):
                c.prepare(
                    dict(req, items=[dict(id=key, decision=label)]),
                    fetch=self.fetch,
                    now=NOW,
                )
        req["items"] = [{"id": "R1C5", "decision": "SELL"}]
        inputs, _ = c.prepare(req, fetch=self.fetch, now=NOW)
        self.assertEqual([x["column"] for x in inputs["items"]], [5])
        page["items"].pop(3)
        with self.assertRaises(c.StateError):
            c.prepare(req, fetch=self.fetch, now=NOW)
        page.update(
            result="PARTIAL", unresolved=[dict(row=3, column=1, reason="NO_UPDATE")]
        )
        self.assertFalse(
            any(
                v["itemClass"] == "護符"
                for v in c.review(self.record, REF)["groups"]["SELL"]
            )
        )

    def test_protected_or_uncertain_belt_items_never_become_candidates(self):
        for kind in ("生命藥劑", "魔力藥劑", "護符"):
            for risk in (
                "quality",
                "unparsed",
                "socket",
                "magic",
                "protected",
                "modified",
                "size",
                "high",
                "special",
            ):
                item = belt_item(2, kind, level=31 if risk == "high" else 10)
                if risk == "quality":
                    item["sections"][1].insert(0, "品質: +14% (augmented)")
                elif risk == "unparsed":
                    item["sections"][1].append("品質：?")
                elif risk == "socket":
                    item["sections"][1].append("插槽: S")
                elif risk == "magic":
                    item["rarity"] = "魔法"
                elif risk == "protected":
                    item["restriction"] = "CLASS"
                elif risk == "modified":
                    item["sections"].append(["未知詞綴"])
                elif risk == "size":
                    item["width"] = 2
                elif risk == "special":
                    item["sections"].append(["已污染"])
                item["fingerprint"] = c.fingerprint(item)
                with self.subTest(kind=kind, risk=risk):
                    self.record["output"]["items"] = [belt_item(1), item]
                    self.assertEqual(c.review(self.record, REF)["counts"]["KEEP"], 2)

    def test_preview_calls_only_review_and_preserves_modifiers(self):
        self.run.return_value = self.record
        plan = c.cleanup(REQUEST, run=self.run, fetch=self.fetch)
        self.run.assert_called_once_with(c.ACTION, REQUEST)
        self.fetch.assert_not_called()
        self.assertEqual(plan["counts"], {"SELL": 1, "SALVAGE": 1, "KEEP": 4})
        keep = plan["groups"]["KEEP"][1]
        self.assertEqual(keep["modifiers"], ["+34 最大生命", "+12% 火焰抗性"])
        self.assertEqual(keep["base"], "測試基底")
        salvage = plan["groups"]["SALVAGE"][0]
        self.assertEqual(
            (salvage["quality"], salvage["sockets"], salvage["id"]), (7, 1, "R2C6")
        )
        self.assertEqual(keep["name"], plan["groups"]["SELL"][0]["name"])
        self.assertNotEqual(
            keep["fingerprint"], plan["groups"]["SELL"][0]["fingerprint"]
        )

    def test_only_low_confidence_in_value_is_insufficient(self):
        for opts in [
            {"kind": "箭袋"},
            {"kind": "通貨"},
            {"kind": "Boots", "lines": ["10% increased Movement Speed"]},
            {"properties": ["品質: +20%"]},
            {"properties": ["插槽: S ?", "品質: +5%"]},
            {"properties": ["品質: +5%", "品質: +1%"]},
            {"lines": ["未鑑定"]},
            {"lines": ["+7 to Armour (rune)"]},
            {"lines": ["Note: ~price 2 exalted"]},
            {"rarity": "Unique"},
            {"rarity": "稀有"},
            {"lines": ["未知屬性"]},
            {"lines": ["+16 to Armour"]},
            {"lines": ["Adds 1 to 2 Damage"]},
            {"lines": ["+5 護甲", "腐化"]},
        ]:
            with self.subTest(opts=opts):
                self.assertEqual(
                    policy.classify(gear(1, 1, **opts))["decision"], "KEEP"
                )
        for props in (["Quality: +5% (augmented)"], ["Sockets: S S"]):
            item = gear(
                1,
                1,
                kind="Gloves",
                rarity="Magic",
                properties=props,
                lines=["+9 to Armour"],
            )
            self.assertEqual(policy.classify(item)["decision"], "SALVAGE")
        item = gear(1, 1)
        item["sections"][-1] = ["物品等級: 31"]
        self.assertEqual(policy.classify(item)["decision"], "KEEP")
        item["sections"][-1] = ["物品等級: 10", "物品等級: 13"]
        self.assertEqual(policy.classify(item)["decision"], "KEEP")

    def test_exact_subset_reloaded_and_verified(self):
        self.ask["items"] = self.ask["items"][1:]
        self.run.side_effect = lambda action, inputs, expected_version: moved(inputs)
        out = c.cleanup(self.ask, run=self.run, fetch=self.fetch, now=NOW)
        self.fetch.assert_called_once_with(c.ACTION, REF)
        self.run.assert_called_once()
        action, inputs = self.run.call_args.args
        self.assertEqual(action, c.ACTION)
        self.assertEqual(self.run.call_args.kwargs, {"expected_version": VERSION})
        original = self.record["output"]["items"][2]
        self.assertEqual(
            inputs["items"],
            [
                dict(
                    {
                        k: original[k]
                        for k in ("width", "height", "row", "column", "fingerprint")
                    },
                    decision="SALVAGE",
                )
            ],
        )
        self.assertEqual(out["verified"], 1)
        self.assertEqual(out["items"][0]["inventoryColumn"], 3)
        self.assertEqual(out["reviewInvocationId"], REF)

    def test_bad_selection_never_posts(self):
        for key, value in [
            ("confirmation", "SELL"),
            ("confirmation", True),
            ("mode", "APPLY"),
            ("reviewInvocationId", "../etc"),
            ("reviewDigest", "0" * 64),
            ("items", []),
            ("items", self.ask["items"] * 5),
            ("items", self.ask["items"] * 2),
            ("items", [{"id": "R1C1", "decision": "SELL"}]),
            ("items", [{"id": "R1C3", "decision": "SALVAGE"}]),
            ("items", [{"id": "R1C3", "decision": "KEEP"}]),
            ("items", [{"id": "R1C3", "decision": "SELL", "row": 1}]),
            ("items", [{"id": "R1C8", "decision": "SELL"}]),
            ("file", "/tmp/plan"),
        ]:
            req = dict(self.ask, **{key: value})
            with self.subTest(key=key, value=value), self.assertRaises(c.StateError):
                c.cleanup(req, run=self.run, fetch=self.fetch, now=NOW)
        for when in (NOW + timedelta(minutes=10), NOW - timedelta(minutes=5)):
            with self.assertRaises(c.StateError):
                c.cleanup(self.ask, run=self.run, fetch=self.fetch, now=when)
        self.run.assert_not_called()

    def test_invalid_report_cannot_authorize_input(self):
        for issue in (
            "state",
            "id",
            "action",
            "version",
            "source",
            "partial",
            "overlap",
            "bounds",
            "fingerprint",
            "mutate",
            "replaced",
            "tamper",
            "unknown",
        ):
            record = copy.deepcopy(self.record)
            page = record["output"]
            item = page["items"][1]
            if issue == "state":
                record["state"] = "FAILED"
            if issue == "id":
                record["invocationId"] = "act_other"
            if issue == "action":
                record["actionId"] = "poe2/stash-scan"
            if issue == "version":
                record["ruleVersion"]["generation"] = "c" * 64
            if issue == "source":
                page["source"] = "cache"
            if issue == "partial":
                page.update(
                    result="PARTIAL",
                    unresolved=[dict(row=10, column=12, reason="NO_UPDATE")],
                )
            if issue == "overlap":
                item["column"] = 2
            if issue == "bounds":
                item["row"] = 24
            if issue == "fingerprint":
                item["fingerprint"] = "0" * 64
            if issue == "mutate":
                item["sections"].append(["+9 閃避值"])
            if issue == "replaced":
                page["items"][1] = gear(1, 3, lines=["+1 閃避值"])
            if issue == "tamper":
                item["sections"][1][0] = "a\nb"
            if issue == "unknown":
                item["restriction"] = "INVALID"
            req = approved(record) if issue == "partial" else self.ask
            with self.subTest(issue=issue), self.assertRaises(c.StateError):
                c.cleanup(req, run=self.run, fetch=lambda *args: record, now=NOW)
        self.run.assert_not_called()

    def test_wrong_destination_never_retries(self):
        inputs, _ = c.prepare(self.ask, fetch=self.fetch, now=NOW)
        for issue in (
            "count",
            "status",
            "duplicate",
            "spill",
            "item",
            "tab",
            "version",
            "approval",
            "time",
            "pid",
        ):
            result = moved(inputs)
            out = result["output"]
            if issue == "count":
                out["verified"] = 0
            if issue == "status":
                out["result"] = "PARTIAL"
            if issue == "duplicate":
                out["items"][0]["inventoryColumn"] = 6
            if issue == "spill":
                out["items"][0]["inventoryRow"] = 5
            if issue == "item":
                out["items"].reverse()
            if issue == "tab":
                out["tabIndex"] = 1
            if issue == "version":
                result["ruleVersion"] = dict(VERSION, generation="d" * 64)
            if issue == "approval":
                out["reviewInvocationId"] = "act_other"
            if issue == "time":
                out["verifiedAt"] = AT
            if issue == "pid":
                out["processId"] = 8
            run = Mock(return_value=result)
            with self.subTest(issue=issue), self.assertRaises(c.StateError):
                c.cleanup(self.ask, run=run, fetch=self.fetch, now=NOW)
            run.assert_called_once()

    def test_private_preview_treats_markup_as_data(self):
        name = "</script><img src=x onerror=alert(1)>"
        self.record["output"]["items"][0] = gear(1, 1, name=name)
        plan = c.review(self.record, REF)
        with tempfile.TemporaryDirectory() as root:
            outdir = Path(root) / "private"
            outdir.mkdir(mode=0o700)
            with patch.object(c.tempfile, "mkdtemp", return_value=str(outdir)):
                paths = c.publish(plan)
            self.assertEqual(json.loads(Path(paths["json_path"]).read_text()), plan)
            html = Path(paths["html_path"]).read_text()
            self.assertNotIn(name, html)
            self.assertNotIn("innerHTML", html)
            self.assertIn("default-src 'none'", html)
            raw = html.split('id="data">', 1)[1].split("</script>", 1)[0]
            self.assertEqual(json.loads(raw), dict(plan, example=False))
            self.assertEqual(c.publish({"mode": "WITHDRAW"}), {"mode": "WITHDRAW"})

    def test_no_partial_preview_or_extra_request_fields_can_move_items(self):
        self.record["output"].update(
            result="PARTIAL", unresolved=[dict(row=6, column=9, reason="FOOTPRINT")]
        )
        plan = c.cleanup(REQUEST, run=lambda *args: self.record)
        self.assertEqual(plan["unresolved"][0]["reason"], "FOOTPRINT")
        bad = dict(self.ask, reviewDigest=plan["reviewDigest"])
        for req in (
            bad,
            dict(REQUEST, items=[]),
            dict(REQUEST, expectedProcessId=True),
            dict(REQUEST, layout="CURRENCY"),
        ):
            with self.assertRaises(c.StateError):
                c.cleanup(req, run=self.run, fetch=self.fetch, now=NOW)
        self.run.assert_not_called()

    @staticmethod
    def response(value, location=None):
        body = io.BytesIO(json.dumps(value).encode())
        body.status = 202 if location else 200
        body.headers = {"Location": location} if location else {}
        return body

    def watch_responses(self, report, problem):
        ref = report["invocationId"]
        path = "/v1/action-invocations/" + ref
        accepted = {
            k: report[k]
            for k in ("ruleId", "actionId", "runtime", "ruleVersion", "invocationId")
        }
        if problem == "version":
            accepted["ruleVersion"] = dict(VERSION, generation="d" * 64)
        accepted.update(
            watch={"afterCursor": 0, "url": path + "/events?after=0"},
            stop={"method": "POST", "url": path + "/stop"},
        )
        rows = []
        for i, kind in enumerate(
            ("action.started", "action.poe2.cleanup", "action.completed"), 1
        ):
            payload = (
                {"state": "COMPLETED", "output": report["output"]} if i == 3 else {}
            )
            source = {
                "instanceId": ref,
                "moduleId": c.ACTION,
                "runtime": stream.RUNTIME,
            }
            if problem == "source" and i == 2:
                source["moduleId"] = "poe2/snapshot"
            rows.append(
                json.dumps(
                    dict(
                        sessionId=ref,
                        correlationId=ref,
                        source=source,
                        type=kind,
                        eventId=str(i),
                        sequence=i,
                        causationId=str(i - 1),
                        payload=payload,
                    )
                )
            )
        if problem == "truncated":
            rows.pop()
        replies = [
            self.response(self.record),
            self.response(self.status()),
            self.response(accepted, path),
        ]
        if problem != "version":
            replies.append(io.BytesIO(("\n".join(rows) + "\n").encode()))
        if problem == "mismatch":
            report["output"]["verified"] = 1
        replies.append(self.response(report))
        return replies

    @staticmethod
    def status():
        return dict(
            ruleId=stream.RULE,
            generation=VERSION["generation"],
            schemaVersion=7,
            supportsExpectedRule=True,
        )

    def test_stale_or_unsupported_review_stops_before_submission(self):
        for change in (
            {"generation": "0" * 64},
            {"supportsExpectedRule": False},
            {"schemaVersion": 6},
            {"ruleId": "Other.exe"},
            {"generation": None},
        ):
            with (
                self.subTest(change=change),
                patch.object(
                    stream, "connection", return_value=(None, "http://localhost")
                ),
                patch.object(
                    stream.agent,
                    "request",
                    return_value=self.response({**self.status(), **change}),
                ) as request,
                self.assertRaises(c.StateError),
            ):
                try:
                    stream.invoke(
                        c.ACTION, {"mode": "WITHDRAW"}, expected_version=VERSION
                    )
                finally:
                    self.assertEqual(
                        [v.args[1] for v in request.call_args_list], ["GET"]
                    )

    def test_conflict_during_admission_has_no_stop_or_replay(self):
        with (
            patch.object(stream, "connection", return_value=(None, "http://localhost")),
            patch.object(
                stream.agent,
                "request",
                side_effect=[
                    self.response(self.status()),
                    stream.agent.ClientError("HTTP 409 rule_generation_conflict"),
                ],
            ) as request,
        ):
            with self.assertRaises(c.StateError):
                stream.invoke(c.ACTION, {"mode": "WITHDRAW"})
            request.assert_not_called()
            with self.assertRaisesRegex(
                stream.agent.ClientError, "rule_generation_conflict"
            ):
                stream.invoke(c.ACTION, {"mode": "WITHDRAW"}, expected_version=VERSION)
            self.assertEqual(
                [v.args[1] for v in request.call_args_list], ["GET", "POST"]
            )
            self.assertEqual(
                request.call_args.args[-1]["expectedRule"],
                {"id": stream.RULE, "generation": VERSION["generation"]},
            )

    def test_live_protocol_mock_stops_instead_of_replaying(self):
        for problem in ("ok", "source", "truncated", "version", "mismatch"):
            with self.subTest(problem=problem):
                inputs, _ = c.prepare(self.ask, fetch=self.fetch, now=NOW)
                reply = self.watch_responses(moved(inputs), problem)
                with (
                    patch.dict(
                        os.environ, WINDOWS_AGENT_HTTP_ORIGIN="http://localhost"
                    ),
                    patch.object(stream.agent, "health"),
                    patch.object(stream.agent, "request", side_effect=reply) as request,
                ):
                    if problem == "ok":
                        out = c.cleanup(self.ask, now=NOW)
                        self.assertEqual(out["verified"], 2)
                    else:
                        with self.assertRaises(c.StateError):
                            c.cleanup(self.ask, now=NOW)
                sent = [v.args for v in request.call_args_list if v.args[1] == "POST"]
                self.assertEqual(
                    len(sent), 2 if problem in ("source", "truncated", "version") else 1
                )
                self.assertTrue(sent[0][2].endswith("/v1/actions/invoke"))
                self.assertEqual(
                    sent[0][-1],
                    {
                        "actionId": c.ACTION,
                        "inputs": inputs,
                        "expectedRule": {
                            "id": stream.RULE,
                            "generation": VERSION["generation"],
                        },
                    },
                )
                if len(sent) == 2:
                    self.assertTrue(sent[1][2].endswith("/act_withdraw/stop"))
