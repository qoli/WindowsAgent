import subprocess
import importlib.util
from unittest.mock import patch
from pathlib import Path
import unittest


REPO = Path(__file__).resolve().parents[2]
BASH_SCRIPT = REPO / "scripts" / "deploy-windows-agent.sh"
POWERSHELL_SCRIPT = REPO / "scripts" / "deploy-windows-binaries.ps1"


spec = importlib.util.spec_from_file_location("deploy_runtime", REPO / "scripts" / "deploy-windows-runtime.py")
runtime = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runtime)


class DeployWindowsBinariesContractTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bash = BASH_SCRIPT.read_text(encoding="utf-8")
        cls.powershell = POWERSHELL_SCRIPT.read_text(encoding="utf-8")

    def test_bash_is_syntax_valid_and_rejects_invalid_timeout_before_deploy(self):
        syntax = subprocess.run(
            ["bash", "-n", str(BASH_SCRIPT)],
            cwd=REPO,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        self.assertEqual(syntax.returncode, 0, syntax.stderr)

        invalid = subprocess.run(
            ["bash", str(BASH_SCRIPT), "--dir", "candidate", "--validate-only", "--timeout-seconds", "4"],
            cwd=REPO,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        self.assertEqual(invalid.returncode, 2)
        self.assertIn("integer from 5 through 300", invalid.stderr)

        invalid_host = subprocess.run(
            ["bash", str(BASH_SCRIPT), "--dir", "candidate", "--apply", "--host=other"],
            cwd=REPO,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        self.assertEqual(invalid_host.returncode, 2)
        self.assertIn("unrecognized arguments", invalid_host.stderr)

    def test_preflight_and_apply_are_distinct(self):
        hashes = {runtime.CATALOG: "1"*64, "SHA256SUMS": "2"*64}
        for mode in ("--validate-only", "--apply"):
            args = runtime.arguments(["--dir", "candidate", mode])
            argv = runtime.preflight_args(Path("stage"), "a"*32, hashes, args)
            self.assertEqual("-PreflightOnly" in argv, mode == "--validate-only")
            self.assertIn(hashes[runtime.CATALOG], argv)
            self.assertIn(hashes["SHA256SUMS"], argv)
            self.assertEqual(argv[argv.index("-F9HelperSha256") + 1],
                             runtime.digest(REPO / "scripts" / runtime.F9_HELPER))
            self.assertNotIn("-MigrateStartupGrace", argv)
            self.assertNotIn("-MigrateProjectionHealth", argv)
        self.assertIn("if ($PreflightOnly) { $ValidateOnly = $true }", self.powershell)
        self.assertNotIn("ssh ", self.bash)
        self.assertNotIn("scp ", self.bash)

    def test_temp_is_a_single_bounded_windows_path(self):
        def stage(value):
            return runtime.remote_stage({"exitCode": 0, "stdout": {"text": "TEMP=" + value}}, "b"*32)
        self.assertEqual(stage(r"C:\Path with spaces\Temp").as_posix(),
                         "C:/Path with spaces/Temp/windowsagent-runtime-" + "b"*32)
        for path in ("relative", "C:\\", r"C:\x\..\y", r"C:\glob*", "C:\\x\nTEMP=other", r"\\host\file", 'C:\\x"'):
            with self.subTest(path=path), self.assertRaises(ValueError):
                stage(path)

    def test_only_remove_configuration_when_proposed(self):
        for proposed in (True, False):
            commands = runtime.cleanup_commands("/C:/staging", ["agent.exe"], {"config_proposed": proposed})
            self.assertEqual(commands[-1], 'rmdir "/C:/staging"')
            self.assertEqual('rm "/C:/staging/proposed-watchdog-config.json"' in commands, proposed)
            self.assertFalse(any(command.startswith("-") for command in commands))

    def test_receipt_binds_action_inventory_and_health(self):
        hashes = {runtime.CATALOG: "a"*64, "SHA256SUMS": "b"*64, "agent.exe": "c"*64}
        tx = "e"*32
        result = {"schema_version": 1, "deployment_id": tx, "runtime_catalog_sha256": hashes[runtime.CATALOG],
                  "payload_sha256": hashes["SHA256SUMS"], "validated_only": False, "published": True,
                  "status": "SUCCEEDED", "phase": "complete", "task_actions_preserved": True,
                  "final_state": {"healthy": True}, "f9": self.absent(), "binaries": [
                      {"name": key, "payload_sha256": value, "final_sha256": value} for key, value in hashes.items()
                  ]}
        runtime.check_receipt(result, tx, hashes, False)
        with self.assertRaisesRegex(RuntimeError, "Runtime published but F9"):
            runtime.check_receipt(dict(result, status="FAILED", failed_phase="restore_f9"), tx, hashes, False)
        with self.assertRaisesRegex(RuntimeError, "previous installation and F9"):
            runtime.check_receipt(dict(result, status="ROLLED_BACK", published=False, rollback_verified=True,
                                       f9=self.restored()), tx, hashes, False)
        with self.assertRaisesRegex(RuntimeError, "both failed"):
            runtime.check_receipt(dict(result, status="FAILED", f9=dict(self.absent(), restore_error="failure")),
                                  tx, hashes, False)
        for change in ({"deployment_id": "a"*32}, {"validated_only": True}, {"published": False},
                       {"task_actions_preserved": False}, {"status": "ROLLED_BACK"}, {"binaries": []},
                       {"f9": None}, {"f9": dict(self.absent(), quit_requested=True)},
                       {"final_state": {"healthy": False}}, {"runtime_catalog_sha256": "c"*64}):
            with self.subTest(change=change), self.assertRaises((RuntimeError, ValueError)):
                runtime.check_receipt({**result, **change}, tx, hashes, False)
        result["binaries"][0]["final_sha256"] = "0"*64
        self.assertRaises(ValueError, runtime.check_receipt, result, tx, hashes, False)

    @staticmethod
    def absent():
        return dict(state="not_attached", previous_pid=None, previous_worker_pid=None,
                    quit_requested=False, stopped=False, restored=False, pid=None, worker_pid=None,
                    registration=None, restore_error=None)

    def restored(self):
        return dict(self.absent(), state="restored", previous_pid=10, previous_worker_pid=11, quit_requested=True,
                    stopped=True, restored=True, pid=20, worker_pid=21, registration="inactive",
                    first_heartbeat_ms=100, last_heartbeat_ms=10_100)

    def test_f9_requires_preflight_without_mutation_and_verified_restoration(self):
        planned = dict(self.absent(), state="planned", previous_pid=10, previous_worker_pid=11)
        restored = self.restored()
        runtime.check_f9(self.absent(), True)
        runtime.check_f9(planned, True)
        runtime.check_f9(restored, False)
        runtime.check_f9(dict(restored, registration="armed"), False)
        for report, preview in [(restored, True), (planned, False), (dict(planned, stopped=True), True),
                                (dict(planned, previous_pid=True), True), (dict(self.absent(), pid=1), False)]:
            with self.subTest(report=report), self.assertRaises((ValueError, RuntimeError)):
                runtime.check_f9(report, preview)
        for change in (dict(pid=0), dict(worker_pid=None), dict(quit_requested=False), dict(stopped=False),
                       dict(worker_pid=20), dict(first_heartbeat_ms=None), dict(last_heartbeat_ms=10099),
                       dict(restored=False), dict(registration="stopped"), dict(restore_error="timeout")):
            with self.subTest(change=change), self.assertRaises((ValueError, RuntimeError)):
                runtime.check_f9(dict(restored, **change), False)

    def test_refuses_live_rule_reader(self):
        rule = {"ruleId": "Example.exe", "generation": "a"*64, "activeInvocations": [{}]}
        with patch.object(runtime, "read_pc", return_value={"rules": [rule]}):
            self.assertRaises(RuntimeError, runtime.rule_state, "configured")
            rule["activeInvocations"] = []
            self.assertEqual(runtime.rule_state("configured"), {"Example.exe": "a"*64})

    def test_legacy_store_cannot_be_partially_upgraded(self):
        for script in ("scripts/update-windows-capture-agent.ps1", "internal/assistinstall/install.ps1"):
            source = (REPO / script).read_text(encoding="utf-8")
            self.assertLess(source.index("active.json"), source.index("Stop-ScheduledTask"))
            self.assertIn("windows-rule-install.exe", source)
        validate = self.powershell.index("--operation check-migration")
        stop = self.powershell.index("Stop-ScheduledTask -TaskName $watchdogTaskName")
        switch = self.powershell.index("[IO.Directory]::Move($preparedRules, $rulesDir)")
        verify = self.powershell.index("--operation verify-migration")
        self.assertLess(validate, stop)
        self.assertLess(stop, switch)
        self.assertLess(switch, verify)
        self.assertIn("[IO.Directory]::Move($legacyRules, $rulesDir)", self.powershell)

    def test_preflight_precedes_any_process_or_binary_mutation(self):
        validate_branch = self.powershell.index("if ($ValidateOnly)")
        transaction = self.powershell.index('$transactionRoot = Join-Path $root')
        stop_watchdog = self.powershell.index("Stop-ScheduledTask -TaskName $watchdogTaskName")
        replace_binary = self.powershell.index(
            "Copy-VerifiedBinary -Source (Join-Path $payload $name)"
        )
        self.assertLess(validate_branch, transaction)
        self.assertLess(validate_branch, stop_watchdog)
        self.assertLess(transaction, replace_binary)

    def test_transaction_has_verified_backup_failed_snapshot_and_verified_restore(self):
        for contract in (
            'Join-Path $transactionRoot "backup"',
            'Join-Path $transactionRoot "failed"',
            'throw "backup hash mismatch: $name"',
            'throw "installed binary escaped the bounded data directory: $destination"',
            'throw "installed binary must not be a reparse point: $destination"',
            '-ExpectedSha256 $previousHashes[$name] -Operation "rollback $name"',
            'throw "previous runtime did not recover before rollback deadline"',
            '$receipt.failed_snapshot_errors += "snapshot ${name}:',
            '$receipt.rollback_verified = $true',
        ):
            self.assertIn(contract, self.powershell)

    def test_binary_copy_retries_the_observed_windows_file_release_race(self):
        self.assertIn("function Copy-VerifiedBinary", self.powershell)
        self.assertIn("binary file-release deadline", self.powershell)
        self.assertIn(
            'Copy-VerifiedBinary -Source (Join-Path $payload $name)',
            self.powershell,
        )
        self.assertIn(
            'Copy-VerifiedBinary -Source (Join-Path $backupRoot $name)',
            self.powershell,
        )

    def test_receipt_contains_identity_hash_tasks_probes_and_errors(self):
        for field in (
            "deployment_id = $DeploymentId",
            "payload_sha256 = $PayloadSha256",
            "last_task_result = [long]$info.LastTaskResult",
            "process_probes = @($processProbes)",
            "http_probes = @($httpProbes)",
            "last_error = $lastError",
            "task_actions_preserved = $false",
            "rollback_error = $null",
        ):
            self.assertIn(field, self.powershell)

    def test_executor_preserves_tasks_and_requires_explicit_grace_migration(self):
        args = runtime.arguments(["--dir", "candidate", "--validate-only", "--migrate-startup-grace"])
        self.assertTrue(args.migrate_startup_grace)
        self.assertIn("$migrate = $MigrateStartupGrace -and $changes.Count -gt 0", self.powershell)
        self.assertIn("[IO.File]::Replace($nextConfig, $configPath, $originalConfig)", self.powershell)
        self.assertIn("[IO.File]::Replace($restoreConfig, $configPath,", self.powershell)
        for forbidden in (
            "Register-ScheduledTask",
            "Set-ScheduledTask",
            "Unregister-ScheduledTask",
            "Set-Content -LiteralPath $configPath",
            "Copy-Item -LiteralPath $configPath",
        ):
            self.assertNotIn(forbidden, self.powershell)

    def test_resident_modules_are_part_of_the_complete_transactional_binary_set(self):
        self.assertIn('"windows-event-web.exe"', self.powershell)
        self.assertIn('"windows-sftp.exe"', self.powershell)
        self.assertNotIn('"windows-companion.exe"', self.powershell)
        self.assertIn("exactly the thirteen deployed binaries", self.powershell)
        self.assertIn("windows-rule-install.exe", self.powershell)


if __name__ == "__main__":
    unittest.main()
