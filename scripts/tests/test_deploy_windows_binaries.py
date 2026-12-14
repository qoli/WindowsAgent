import subprocess
from pathlib import Path
import unittest


REPO = Path(__file__).resolve().parents[2]
BASH_SCRIPT = REPO / "scripts" / "deploy-windows-agent.sh"
POWERSHELL_SCRIPT = REPO / "scripts" / "deploy-windows-binaries.ps1"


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
            ["bash", str(BASH_SCRIPT), "--timeout-seconds", "4"],
            cwd=REPO,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        self.assertEqual(invalid.returncode, 2)
        self.assertIn("integer from 5 through 300", invalid.stderr)

        invalid_host = subprocess.run(
            ["bash", str(BASH_SCRIPT), "--host", "-oProxyCommand=bad"],
            cwd=REPO,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        self.assertEqual(invalid_host.returncode, 2)
        self.assertIn("plain SSH host name", invalid_host.stderr)

    def test_validate_only_is_forwarded_and_success_controls_staging_cleanup(self):
        self.assertIn("--validate-only", self.bash)
        self.assertIn("-ValidateOnly:${validate_literal}", self.bash)
        self.assertEqual(self.bash.count("-ValidateOnly:${validate_literal}"), 1)
        self.assertIn('if [[ "$remote_status" -ne 0 ]]', self.bash)
        self.assertIn("staging retained at ${remote_stage}", self.bash)
        self.assertLess(
            self.bash.index('if [[ "$remote_status" -ne 0 ]]'),
            self.bash.index("Remove-Item -LiteralPath \\$stage -Recurse -Force"),
        )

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
        self.assertIn("migrate_literal='$false'", self.bash)
        self.assertIn("--migrate-startup-grace)", self.bash)
        self.assertIn("-MigrateStartupGrace:${migrate_literal}", self.bash)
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
        self.assertIn("windows-event-web.exe", self.bash)
        self.assertIn('"windows-event-web.exe"', self.powershell)
        self.assertIn("windows-sftp.exe", self.bash)
        self.assertIn('"windows-sftp.exe"', self.powershell)
        self.assertNotIn("windows-companion.exe", self.bash)
        self.assertNotIn('"windows-companion.exe"', self.powershell)
        self.assertIn("exactly the thirteen deployed binaries", self.powershell)
        self.assertIn("windows-rule-install.exe", self.bash)
        self.assertIn("windows-rule-install.exe", self.powershell)


if __name__ == "__main__":
    unittest.main()
