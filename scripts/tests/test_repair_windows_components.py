"""Harness-side repair selection and receipt verification."""
import contextlib
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "deploy-windows-runtime.py"
spec = importlib.util.spec_from_file_location("deploy_runtime", SCRIPT)
runtime = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runtime)


class ComponentRepairTests(unittest.TestCase):
    def test_scope_must_be_explicit(self):
        base = ["--dir", "candidate", "--validate-only"]
        item = ["--repair-target", "visual-log"]
        receipt = ["--repair-baseline", "prior.json"]
        for bad in (item, receipt, item + item + receipt, item + receipt + ["--migrate-startup-grace"],
                    item + receipt + ["--migrate-projection-health"], ["--repair-target", "capture-agent"] + receipt):
            with self.subTest(bad=bad), contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                runtime.arguments(base + bad)
        args = runtime.arguments(base + item + receipt + ["--repair-target", "action-osd"])
        argv = runtime.repair_args(Path("remote"), "e"*32, {runtime.CATALOG: "1"*64}, args, ("a"*32, "2"*64))
        self.assertIn(Path("remote") / runtime.REPAIR, argv)
        self.assertIn("action-osd,visual-log", argv)
        self.assertIn("-PreflightOnly", argv)
        self.assertNotIn("prior.json", argv)

    def test_requires_trusted_full_baseline(self):
        prior = {"schema_version": 1, "deployment_id": "a"*32, "phase": "complete", "status": "SUCCEEDED",
                 "published": True, "validated_only": False, "runtime_catalog_sha256": "1"*64,
                 "task_actions_preserved": True, "final_state": {"healthy": True}}
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "receipt.json"
            path.write_text(json.dumps(prior))
            self.assertEqual(runtime.repair_baseline(path), ("a"*32, hashlib.sha256(path.read_bytes()).hexdigest()))
            for bad in ({"status": "ROLLED_BACK"}, {"validated_only": True}, {"deployment_id": "../prior"},
                        {"published": False}, {"task_actions_preserved": False}, {"final_state": {"healthy": False}}):
                path.write_text(json.dumps({**prior, **bad}))
                with self.subTest(change=bad), self.assertRaises(ValueError):
                    runtime.repair_baseline(path)

    def test_verification_binds_scope_scan_and_readback(self):
        tx, prior = "b"*32, ("d"*32, "1"*64)
        name = "windows-event-web.exe"
        hashes = {runtime.CATALOG: "2"*64, name: "3"*64}
        binary = dict(name=name, payload_sha256=hashes[name], final_sha256=hashes[name])
        result = dict(schema_version=1, deployment_id=tx, baseline_id=prior[0], baseline_sha256=prior[1],
                      targets=["event-web"], validated_only=False, runtime_catalog_sha256=hashes[runtime.CATALOG],
                      phase="complete", status="SUCCEEDED", published=True, healthy=True, tasks_verified=True,
                      config_preserved=True, defender_scan_clean=True, binaries=[binary])
        args = runtime.arguments(["--dir", "new", "--repair-target", "event-web", "--repair-baseline", "old", "--apply"])
        runtime.check_repair_receipt(result, tx, hashes, args, prior)
        for bad in (dict(validated_only=True), dict(status="ROLLED_BACK"), dict(healthy=False), dict(tasks_verified=False),
                    dict(baseline_sha256="0"*64), dict(targets=["visual-log"]), dict(defender_scan_clean=False),
                    dict(config_preserved=False), dict(binaries=[]), dict(binaries=[binary, binary]),
                    dict(binaries=[{**binary, "final_sha256": "0"*64}])):
            with self.subTest(change=bad), self.assertRaises((ValueError, RuntimeError)):
                runtime.check_repair_receipt({**result, **bad}, tx, hashes, args, prior)

    def test_followup_repair_binds_both_retained_receipts(self):
        previous = dict(schema_version=1, deployment_id="e"*32, baseline_id="d"*32,
                        baseline_sha256="1"*64, runtime_catalog_sha256="2"*64, status="SUCCEEDED",
                        phase="complete", validated_only=False, published=True, config_preserved=True,
                        healthy=True, tasks_verified=True, defender_scan_clean=True)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "receipt.json"
            path.write_text(json.dumps(previous))
            prior = runtime.repair_baseline(path)
            self.assertEqual(prior, ("d"*32, "1"*64, "e"*32, hashlib.sha256(path.read_bytes()).hexdigest()))
            for bad in ({"defender_scan_clean": False}, {"baseline_id": "../prior"},
                        {"baseline_sha256": ""}, {"tasks_verified": False}, {"config_preserved": False}):
                path.write_text(json.dumps({**previous, **bad}))
                with self.subTest(change=bad), self.assertRaises(ValueError):
                    runtime.repair_baseline(path)
        args = runtime.arguments(["--dir", "new", "--repair-target", "visual-log",
                                  "--repair-baseline", "previous", "--validate-only"])
        tx, name = "f"*32, "windows-visual-log.exe"
        hashes = {runtime.CATALOG: "3"*64, name: "4"*64}
        command = runtime.repair_args(Path("stage"), tx, hashes, args, prior)
        self.assertEqual(command[command.index("-PreviousId") + 1], prior[2])
        self.assertEqual(command[command.index("-PreviousSha256") + 1], prior[3])
        receipt = dict(previous, deployment_id=tx, previous_id=prior[2], previous_sha256=prior[3],
                       runtime_catalog_sha256=hashes[runtime.CATALOG], status="VALIDATED", published=False,
                       validated_only=True, healthy=False, tasks_verified=False, targets=["visual-log"],
                       binaries=[dict(name=name, payload_sha256=hashes[name])])
        runtime.check_repair_receipt(receipt, tx, hashes, args, prior)
        for key in ("previous_id", "previous_sha256", "baseline_id", "baseline_sha256"):
            with self.subTest(field=key), self.assertRaises(ValueError):
                runtime.check_repair_receipt({**receipt, key: ""}, tx, hashes, args, prior)
