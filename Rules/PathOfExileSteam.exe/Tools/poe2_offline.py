"""Local PoE2 handoff. The panel or the matched export supplies the name."""

import hashlib
import json
import os
import sys
import tempfile
from pathlib import Path

import poe2_player_state as profile
from poe2_paths import state_root
from poe2_evidence import StateError, fields, number, read_input, require, utc


def private_dir(path, *, create=True):
    require(not path.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    if create:
        path.mkdir(mode=0o700, parents=True, exist_ok=True)
    if path.exists() and os.name == "posix":
        info = path.stat()
        require(
            info.st_uid == os.getuid() and not info.st_mode & 0o077,
            "PRIVATE_PROFILE_REQUIRED",
        )
    return path


def user_profile(name, *, create=False):
    require(
        isinstance(name, str)
        and 0 < len(name) <= 64
        and name.isprintable()
        and name == name.strip()
        and not name.startswith(".")
        and not any(c in name for c in "/\\:"),
        "INVALID_CHARACTER_NAME",
    )
    root = state_root() / "userProfile"
    require(not root.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    private_dir(root, create=create)
    return private_dir(root / name, create=create)


def read_json(path):
    require(not path.is_symlink() and path.is_file(), "INVALID_PROFILE_FILE")
    with path.open("rb") as stream:
        return read_input(stream)


def save_json(path, data):
    require(not path.is_symlink(), "INVALID_PROFILE_FILE")
    raw = (
        json.dumps(data, ensure_ascii=False, allow_nan=False, indent=2) + "\n"
    ).encode()
    if len(raw) > 2**21:
        raw = json.dumps(data, ensure_ascii=False, allow_nan=False).encode()
    require(len(raw) <= 2**21, "STATE_INPUT_TOO_LARGE")
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        tmp = Path(stream.name)
        try:
            stream.write(raw)
            stream.close()
            tmp.replace(path)
        finally:
            tmp.unlink(missing_ok=True)


def item_coverage(stash):
    """Count copied descriptions separately from page and footprint coverage."""
    pages = []
    for tab in stash["tabs"]:
        if tab.get("items") is None:
            continue
        items = tab["items"]
        detailed = sum(
            isinstance(item.get("sections"), list)
            and bool(item.get("fingerprint"))
            for item in items
        )
        pages.append({
            "index": tab["index"],
            "identified": len(items),
            "detailed": detailed,
            "headerOnly": len(items) - detailed,
            "result": tab["result"],
        })
    return pages


def gem_coverage(stash):
    """Footer counts and positively identified items answer different questions."""
    pages = []
    for tab in stash["tabs"]:
        if tab["layout"] != "GEMS_VISIBLE":
            continue
        total, items = tab["reportedCount"], tab["items"]
        require(
            (total is None or number(total, 0, 99999))
            and isinstance(items, list)
            and len({(i["row"], i["column"]) for i in items}) == len(items)
            and (
                tab["result"] == "PARTIAL"
                or (
                    tab["result"] == "COMPLETE"
                    and total == len(items)
                    and not tab["unresolved"]
                )
            ),
            "SNAPSHOT_GEM_COUNTS",
        )
        pages.append(
            {
                "index": tab["index"],
                "reportedCount": total,
                "identified": len(items),
                "unidentified": total - len(items)
                if total is not None and total >= len(items)
                else None,
                "result": tab["result"],
            }
        )
    return pages


def save_snapshot(name, panel):
    """Archive only the verified watcher crops, after the Harness reads the name."""
    fields(
        panel,
        [
            "image_path",
            "sha256",
            "captureId",
            "capturedAt",
            "invocationId",
            "generation",
        ],
    )
    source = Path(panel["image_path"]).parent
    require(
        source.name.startswith("poe2-snapshot-")
        and not source.is_symlink()
        and source.resolve().parent == Path(tempfile.gettempdir()).resolve(),
        "INVALID_SNAPSHOT_DIRECTORY",
    )
    stash = read_json(source / "stash.json")
    require(
        stash["invocationId"] == panel["invocationId"]
        and stash["ruleVersion"]["generation"] == panel["generation"]
        and utc(panel["capturedAt"]) <= utc(stash["verifiedAt"]),
        "SNAPSHOT_MISMATCH",
    )
    gems = gem_coverage(stash)
    images = {"character.png": panel}
    if stash["currencyImage"] is not None:
        images["currency.png"] = stash["currencyImage"]
    blobs = {}
    for filename, meta in images.items():
        path = source / filename
        require(
            Path(meta["image_path"]) == path
            and not path.is_symlink()
            and path.is_file()
            and meta["invocationId"] == panel["invocationId"],
            "SNAPSHOT_MISMATCH",
        )
        blobs[filename] = path.read_bytes()
        require(
            hashlib.sha256(blobs[filename]).hexdigest() == meta["sha256"],
            "SNAPSHOT_DIGEST",
        )
    folder = user_profile(name, create=True)
    # Keep one dated bundle for each scan. Paths in the index always refer
    # to that bundle, even while the next scan is being published.
    history = private_dir(folder / "stash_scans")
    data = private_dir(folder / "data")
    stamp = utc(panel["capturedAt"]).strftime("%Y%m%dT%H%M%SZ-")
    dest = Path(tempfile.mkdtemp(prefix=stamp, dir=history))
    for filename, raw in blobs.items():
        path = dest / filename
        path.write_bytes(raw)
        path.chmod(0o600)
    if stash["currencyImage"] is not None:
        stash["currencyImage"]["image_path"] = str(dest / "currency.png")
    save_json(dest / "stash.json", stash)
    result = {
        "character": {"name": name},
        "characterImage": dict(panel, image_path=str(dest / "character.png")),
        "stash": {
            "json_path": str(dest / "stash.json"),
            "itemCoverage": item_coverage(stash),
            "gemCoverage": gems,
            **{
                k: stash[k]
                for k in ("result", "tabCount", "verifiedAt", "currencyImage")
            },
        },
    }
    save_json(dest / "snapshot.json", result)
    save_json(
        data / "poe_character.json",
        {"name": name, "characterImage": result["characterImage"]},
    )
    save_json(data / "poe_stash.json", stash)
    save_json(folder / "snapshot.json", result)
    return result


def compose(request, command="player-state"):
    require(isinstance(request, dict))
    inputs = request.copy()
    if command == "player-state" and "characterImage" in inputs:
        fields(inputs, ["name", "characterImage"])
        return save_snapshot(inputs["name"], inputs["characterImage"])
    build = inputs.pop("build", None)
    document = None
    if command == "player-state":
        if build is None:
            return profile.compose(inputs)
        require(build == "working-profile", "UNSUPPORTED_BUILD")
        build = None
    else:
        require(command == "build-progress", "INVALID_COMMAND")
        if "guideSource" in inputs:
            from poe2_build_sources import guide_report

            require(build is None, "AMBIGUOUS_BUILD")
            document = inputs.pop("guideSource")
            build = guide_report(document, inputs.pop("notes", {}))
        elif isinstance(build, dict):
            require("report_type" not in build, "GUIDE_SOURCE_REQUIRED")

    from poe2_build_progress import compare, validate_build

    saving = build is not None
    if saving:
        validate_build(build)

    if command == "build-progress" and (
        "characterImage" in inputs or set(inputs) == {"name"}
    ):
        # The full snapshot can flow directly from the panel handoff or disk.
        folder = user_profile(inputs.get("character", inputs)["name"])
        state = read_json(folder / "snapshot.json")
        require(inputs == state or inputs == state["character"], "SNAPSHOT_MISMATCH")
    else:
        state = profile.compose(inputs)
        folder = user_profile(state["character"]["name"], create=saving)
    path = folder / "build.json"
    if not saving and (path.exists() or path.is_symlink()):
        build = read_json(path)
        validate_build(build)
    result = compare(state, build)
    if saving:
        if document is not None:
            stamp = utc(build["observedAt"]).strftime("%Y%m%dT%H%M%SZ")
            digest = hashlib.sha256(
                json.dumps([document, build], sort_keys=True).encode()
            )
            history = private_dir(folder / "GuideReport")
            archive = private_dir(history / (stamp + "-" + digest.hexdigest()[:12]))
            build["metadata"]["source_file"] = str(
                (archive / "source.json").relative_to(folder)
            )
            save_json(archive / "source.json", document)
            save_json(archive / "build.json", build)
        save_json(path, build)
    return {**state, "build": result}


if __name__ == "__main__":
    try:
        command = sys.argv[1] if len(sys.argv) > 1 else "player-state"
        result = compose(read_input(sys.stdin.buffer), command)
        print(json.dumps(result, ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
    except OSError:
        raise SystemExit(json.dumps({"error": {"code": "PROFILE_IO"}})) from None
    except (KeyError, TypeError, ValueError, IndexError, AttributeError):
        raise SystemExit(
            json.dumps({"error": {"code": "MALFORMED_EVIDENCE"}})
        ) from None
