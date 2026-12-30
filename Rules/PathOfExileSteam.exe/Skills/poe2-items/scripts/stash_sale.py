"""Run a single PC-owned PoE2 stash sale stream and expose progress."""

import json
import re
import sys
from http.client import HTTPException

import poe2_ui as ui
import poe2_transfer as transfer
from poe2_evidence import StateError, fields, number, read_input, require

ACTION = "poe2/stash-sale"
MULTI = "poe2/stash-sale-batch"


def batches(request):
    fields(
        request, ["capture", "items", "modifier", "confirmation"], ["requireFullBag"]
    )
    require(isinstance(request.get("requireFullBag", False), bool))
    require(request["confirmation"] == "SELL_SELECTED_FOR_GOLD", "SALE_AUTHORIZATION")
    require(request["modifier"] in ("CTRL", "WIN_AS_CTRL"))
    require(isinstance(request["items"], list) and 1 <= len(request["items"]) <= 12)
    groups = {}
    count = slots = 0
    for item_index, entry in enumerate(request["items"], 1):
        fields(entry, ["tabIndex", "itemName", "quantity"], ["fingerprint", "origin"])
        require(number(entry["tabIndex"], 1, 24) and number(entry["quantity"], 1, 12))
        require(
            isinstance(entry["itemName"], str)
            and entry["itemName"].strip()
            and len(entry["itemName"]) <= 80
        )
        if "fingerprint" in entry:
            require(
                isinstance(entry["fingerprint"], str)
                and re.fullmatch("[a-f0-9]{64}", entry["fingerprint"])
            )
        if "origin" in entry:
            origin = entry["origin"]
            fields(origin, ["row", "column", "width", "height"])
            require(entry["quantity"] == 1 and "fingerprint" in entry, "SALE_ORIGIN")
            for key, limit in (
                ("row", 24),
                ("column", 24),
                ("width", 2),
                ("height", 4),
            ):
                require(number(origin[key], 1, limit), "SALE_ORIGIN")
            slots += origin["width"] * origin["height"]
        else:
            require(not request.get("requireFullBag"), "SALE_ORIGIN")
        count += entry["quantity"]
        require(count <= 12, "SALE_BATCH_SIZE")
        groups.setdefault(entry["tabIndex"], []).append(
            dict(entry, itemIndex=item_index)
        )
    if request.get("requireFullBag"):
        require(slots == 60 and len(groups) == 1, "SALE_CAPACITY")
    return groups


ORIGIN = (
    "saleIndex",
    "itemIndex",
    "unitIndex",
    "tabIndex",
    "sourceRow",
    "sourceColumn",
)
DESTINATION = ("inventoryRow", "inventoryColumn")


def check_batch(batch, expected, delivered, ref):
    identity = ORIGIN[:4] + (("roundIndex",) if "roundIndex" in expected else ())
    keys = identity + ORIGIN[4:] + (DESTINATION if delivered else ())
    require(
        isinstance(batch, dict)
        and set(batch) == set(keys)
        and all(number(batch[k], 1, 24) for k in keys)
        and all(batch[k] == expected[k] for k in identity)
        and (
            not delivered
            or (batch["inventoryRow"] <= 5 and batch["inventoryColumn"] <= 12)
        ),
        "SALE_BATCH_ID",
        ref,
    )
    if "origin" in expected:
        origin = expected["origin"]
        require(
            batch["sourceRow"] == origin["row"]
            and batch["sourceColumn"] == origin["column"],
            "SALE_BATCH_ORIGIN",
            ref,
        )


class Progress(transfer.Progress):
    """Track withdrawal and sale separately. Loss of contact never closes a batch."""

    def __init__(self, *, quiet=False):
        super().__init__()
        self.stage = self.version = self.terminal = self.recovery = None
        self.initial_cursor = self.cursor = self.last_event = None
        self.units = []
        self.origins = []
        self.history = None
        self.quiet = quiet
        self.rounds = []
        self.closed = 0

    def plan(self, expected):
        # Keep one durable sequence, with saleIndex local to each backpack.
        self.rounds = []
        for i, target in enumerate(expected):
            if "roundIndex" in target and target["saleIndex"] == 1:
                self.rounds.append(i)
        self.units = [
            dict(
                batch={k: entry[k] for k in ORIGIN[:4] + ("roundIndex",) if k in entry},
                withdrawal="UNKNOWN",
                sale="UNKNOWN",
            )
            for entry in expected
        ]
        self.origins = [entry.get("origin") for entry in expected]

    def bounds(self, index):
        require(number(index, 1, len(self.rounds)), "SALE_ROUND_ID", self.ref)
        end = self.rounds[index] if index < len(self.rounds) else len(self.units)
        return self.rounds[index - 1], end

    def accepted(self, ref, cursor, version):
        self.ref, self.version = ref, version
        self.initial_cursor = self.cursor = cursor

    def confirmed(self, ref, state):
        require(ref == self.ref, "SALE_INVOCATION", ref)
        if state == "COMPLETED":
            require(
                self.closed == len(self.rounds) and all(u["sale"] == "SOLD" for u in self.units),
                "SALE_INCOMPLETE", ref,
            )
        self.terminal = state

    def advance(self, data, ref):
        phase = data["phase"]
        batch = data.get("batch")
        require(
            isinstance(batch, dict)
            and number(batch.get("saleIndex"), 1, len(self.units)),
            "SALE_BATCH_ID",
            ref,
        )
        start, end = 0, len(self.units)
        if self.rounds:
            start, end = self.bounds(batch.get("roundIndex"))
            require(batch["roundIndex"] == self.closed + 1, "SALE_ROUND_ORDER", ref)
        i = start + batch["saleIndex"] - 1
        require(i < end, "SALE_BATCH_ID", ref)
        unit = self.units[i]
        expected = unit["batch"]
        if self.origins[i]:
            expected = dict(expected, origin=self.origins[i])
        check_batch(batch, expected, phase != "QUICK_CLICK", ref)
        require(
            all(batch[k] == v for k, v in unit["batch"].items()),
            "SALE_BATCH_CHANGED",
            ref,
        )
        operation, before, after = {
            "QUICK_CLICK": ("withdrawal", "UNKNOWN", "PENDING"),
            "ITEM_VERIFIED": ("withdrawal", "PENDING", "VERIFIED"),
            "SALE_PENDING": ("sale", "UNKNOWN", "PENDING"),
            "SOLD": ("sale", "PENDING", "SOLD"),
        }[phase]
        if operation == "withdrawal":
            require(
                batch["tabIndex"] == data["tabIndex"]
                and batch["sourceRow"] == data["row"]
                and batch["sourceColumn"] == data["column"]
                and (
                    phase == "QUICK_CLICK"
                    or all(batch[k] == data[k] for k in DESTINATION)
                )
                and all(
                    u["withdrawal"] == "VERIFIED" or (
                        phase == "QUICK_CLICK" and u["withdrawal"] == "PENDING"
                        and u["batch"]["tabIndex"] == batch["tabIndex"]
                    )
                    for u in self.units[start:i]
                ),
                "SALE_WITHDRAWAL_ORDER",
                ref,
            )
        else:
            require(
                all(u["withdrawal"] == "VERIFIED" for u in self.units[start:end])
                and all(
                    u["sale"] == "SOLD" or (phase == "SALE_PENDING" and u["sale"] == "PENDING")
                    for u in self.units[start:i]
                ),
                "SALE_ORDER",
                ref,
            )
        require(unit[operation] == before, "SALE_BATCH_PHASE", ref)
        unit["batch"], unit[operation] = batch, after

    def __call__(self, event, ref):
        require(ref == self.ref, "SALE_INVOCATION", ref)
        kind, payload = event["type"], event["payload"]
        show = False
        if kind == "action.poe2.stash-sale":
            self.stage = payload["stage"]
            if self.rounds:
                index = payload.get("roundIndex")
                start, end = self.bounds(index)
                require(index == self.closed + 1, "SALE_ROUND_ORDER", ref)
                if self.stage == "VERIFIED":
                    require(
                        payload["completed"] == end - start
                        and all(u["sale"] == "SOLD" for u in self.units[start:end]),
                        "SALE_ROUND_INCOMPLETE", ref,
                    )
                    self.closed = index
            show = True
        elif kind in ("action.poe2.stash-withdraw", "action.poe2.vendor-sale"):
            phase = payload["phase"]
            if phase in ("QUICK_CLICK", "ITEM_VERIFIED", "SALE_PENDING", "SOLD"):
                require(
                    (kind == "action.poe2.vendor-sale")
                    == (phase in ("SALE_PENDING", "SOLD")),
                    "SALE_EVENT_SOURCE",
                    ref,
                )
                self.advance(payload, ref)
                show = True
        super().__call__(event, ref)
        self.cursor, self.last_event = event["sequence"], event["eventId"]
        if show and not self.quiet:
            print(
                json.dumps(
                    dict(
                        invocationId=ref,
                        cursor=self.cursor,
                        stage=self.stage,
                        progress=payload,
                    )
                ),
                file=sys.stderr,
                flush=True,
            )

    def recover(self, expected, process_id, modifier):
        if not self.ref or self.terminal:
            return
        # One read-only replay. Keep all original evidence on any discrepancy.
        replay = Progress(quiet=True)
        replay.plan(expected)
        replay.accepted(self.ref, self.initial_cursor, self.version)
        matched = self.last_event is None

        def observe(event, ref):
            nonlocal matched
            replay(event, ref)
            if replay.cursor == self.cursor:
                matched = (
                    replay.last_event == self.last_event and replay.units == self.units
                    and replay.closed == self.closed
                )

        try:
            report = transfer.stream.read_history(
                MULTI if self.rounds else ACTION, self.ref, self.initial_cursor, self.version, observe
            )
            require(matched, "SALE_HISTORY_CONFLICT", self.ref)
            replay.confirmed(self.ref, report["state"])
            if replay.terminal == "COMPLETED":
                verify_receipt(report, replay, expected, process_id, modifier)
        except (
            StateError,
            transfer.agent.ClientError,
            OSError,
            HTTPException,
            ValueError,
            KeyError,
            TypeError,
        ) as exc:
            self.recovery = (
                exc.detail["code"] if isinstance(exc, StateError) else "UNAVAILABLE"
            )
            return
        replay.recovery = "VERIFIED_HISTORY"
        self.stage = replay.stage
        self.history = replay.summary()

    def summary(self):
        if self.history is not None:
            return self.history
        units = [dict(u) for u in self.units]
        if self.terminal in ("FAILED", "CANCELLED"):
            for unit in units:
                for key in ("withdrawal", "sale"):
                    if unit[key] == "UNKNOWN":
                        unit[key] = "NOT_ATTEMPTED"
        return dict(
            super().summary(),
            afterCursor=self.initial_cursor,
            cursor=self.cursor,
            lastEventId=self.last_event,
            ruleGeneration=self.version["generation"] if self.version else None,
            terminal=self.terminal,
            recovery=self.recovery,
            units=units,
            **({"verifiedRounds": self.closed} if self.rounds else {}),
        )


def plan_round(request):
    groups = batches(request)
    expected = [
        dict(entry, unitIndex=unit)
        for group in groups.values()
        for entry in group
        for unit in range(1, entry["quantity"] + 1)
    ]
    for i, entry in enumerate(expected, 1):
        entry["saleIndex"] = i
    return expected


def run(request, progress):
    items = request.get("items") if isinstance(request, dict) else None
    if isinstance(items, list) and items and isinstance(items[0], list):
        fields(request, ["capture", "items", "modifier", "confirmation"])
        require(1 <= len(items) <= 8, "SALE_ROUNDS")
        expected = []
        for index, group in enumerate(items, 1):
            for target in plan_round(dict(request, items=group)):
                require("origin" in target, "SALE_ORIGIN")
                expected.append(dict(target, roundIndex=index))
        action = MULTI
    else:
        expected = plan_round(request)
        action = ACTION
    progress.plan(expected)
    inputs = {k: v for k, v in request.items() if k != "capture"}
    if action == ACTION:
        inputs["requireBatchEvidence"] = True
    _, args, rule, created = ui.bind_capture(action, inputs, request["capture"])
    ui.check_catalog(action, rule, created)
    try:
        report = transfer.stream.invoke(
            action,
            args,
            reviewed_rule=rule,
            on_event=progress,
            on_accepted=progress.accepted,
            on_terminal=progress.confirmed,
        )
    except (
        StateError,
        transfer.agent.ClientError,
        OSError,
        HTTPException,
        ValueError,
        KeyError,
        TypeError,
        KeyboardInterrupt,
    ):
        progress.recover(expected, args["expectedProcessId"], request["modifier"])
        raise
    verify_receipt(
        report, progress, expected, args["expectedProcessId"], request["modifier"]
    )
    return report


def verify_receipt(report, progress, expected, process_id, modifier):
    """Use the same per-unit checks for a live receipt and recovered completion."""
    out = report["output"]
    require(
        progress.terminal == "COMPLETED"
        and progress.ref == report["invocationId"]
        and out["processId"] == process_id
        and out["source"] == "resident-wgc"
        and out["result"] == "VERIFIED"
        and out["state"] == "HUD",
        "SALE_RESULT",
        report["invocationId"],
    )
    ref = report["invocationId"]
    if progress.rounds:
        rows = out["rounds"]
        require(len(rows) == len(progress.rounds), "SALE_ROUNDS", ref)
        sold = []
        for index, row in enumerate(rows, 1):
            start, end = progress.bounds(index)
            require(
                all(row[key] == out[key] for key in ("processId", "source", "result", "state"))
                and len(row["sold"]) == end - start,
                "SALE_ROUND_RECEIPT", ref,
            )
            sold.extend(row["sold"])
    else:
        sold = out["sold"]
    require(len(sold) == len(expected), "SALE_RESULT", ref)
    for target, sale, unit in zip(expected, sold, progress.units):
        require(isinstance(sale, dict), "SALE_RECEIPT", report["invocationId"])
        batch, item = sale.get("batch"), sale["item"]
        check_batch(batch, target, True, report["invocationId"])
        require(
            all(batch[k] == item[k] for k in DESTINATION)
            and (
                "origin" not in target
                or all(item[k] == target["origin"][k] for k in ("width", "height"))
            )
            and batch == unit["batch"]
            and sale["processId"] == process_id
            and sale["modifier"] == modifier
            and sale["source"] == out["source"]
            and sale["name"] == target["itemName"]
            and sale["result"] == "SOLD"
            and sale["mode"] == "DIRECT"
            and (
                "fingerprint" not in target
                or sale["item"]["fingerprint"] == target["fingerprint"]
            ),
            "SALE_RECEIPT",
            report["invocationId"],
        )


if __name__ == "__main__":
    progress = Progress()
    try:
        print(
            json.dumps(run(read_input(sys.stdin.buffer), progress), ensure_ascii=False)
        )
    except (
        StateError,
        transfer.agent.ClientError,
        OSError,
        HTTPException,
        ValueError,
        KeyError,
        TypeError,
        KeyboardInterrupt,
    ) as exc:
        sys.exit(
            json.dumps(
                dict(
                    error=exc.detail if isinstance(exc, StateError) else str(exc),
                    stage=progress.stage,
                    progress=progress.summary(),
                ),
                ensure_ascii=False,
            )
        )
