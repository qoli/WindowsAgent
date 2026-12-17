"""Bind neutral backpack selections to an existing complete review."""

import poe2_cleanup as cleanup
from poe2_cleanup_policy import details, FLASKS
from poe2_evidence import age, fields, number, require, utc
from poe2_transfer import cli


def backpack(request, report, now):
    fields(
        request,
        ["reviewInvocationId", "reviewDigest", "tabIndex", "items", "confirmation"],
    )
    ref = request["reviewInvocationId"]
    plan = cleanup.review(report, ref)
    require(
        plan["result"] == "COMPLETE"
        and request["reviewDigest"] == plan["reviewDigest"]
        and number(request["tabIndex"], 1, 24)
        and request["tabIndex"] == plan["tabIndex"]
        and request["confirmation"] == cleanup.CONFIRMATION
        and isinstance(request["items"], list)
        and 1 <= len(request["items"]) <= 8,
        "BACKPACK_APPROVAL",
        ref,
    )
    verified = utc(plan["verifiedAt"])
    require(
        age(verified, verified, now, cleanup.MAX_REVIEW_AGE) == "recent",
        "CLEANUP_REVIEW_EXPIRED",
        ref,
    )
    rows = {row["id"]: row for group in plan["groups"].values() for row in group}
    items = []
    for selection in request["items"]:
        fields(selection, ["id", "fingerprint"])
        row = rows.pop(selection["id"], None)
        require(
            row and row["fingerprint"] == selection["fingerprint"],
            "BACKPACK_IDENTITY",
            ref,
        )
        info, ambiguous, special = details(row)
        require(
            row["restriction"] == "NONE"
            and row["itemClass"] not in {*FLASKS, "護符"}
            and not special
            and not ambiguous
            and info["itemLevel"] is not None,
            "BACKPACK_PROTECTED",
            ref,
        )
        items.append(
            dict(
                decision="BACKPACK",
                **{
                    k: row[k]
                    for k in ("row", "column", "width", "height", "fingerprint")
                },
            )
        )
    return dict(
        mode="WITHDRAW",
        confirmation=cleanup.CONFIRMATION,
        reviewInvocationId=ref,
        reviewedAt=plan["verifiedAt"],
        expectedProcessId=plan["processId"],
        items=items,
        **{k: plan[k] for k in ("layout", "tabIndex", "tabCount", "modifier")},
    )


if __name__ == "__main__":
    cli("items", backpack, cleanup.confirm_result)
