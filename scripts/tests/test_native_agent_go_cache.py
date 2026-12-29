#!/usr/bin/env python3
"""Guard read-only Go build-object cache reuse in Unified Agent Native Verification."""

from __future__ import annotations

from pathlib import Path
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW_PATH = ROOT / ".github/workflows/unified-agent-native.yml"
CACHE_RESTORE_ACTION = "actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
BENCH_TOOLCHAIN_PREFIX = (
    "backend-bench-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
    "${{ steps.go-setup.outputs.go-version }}-"
)
BENCH_CACHE_PREFIX = f"{BENCH_TOOLCHAIN_PREFIX}${{{{ hashFiles('go.mod', 'go.sum') }}}}-"
RACE_TOOLCHAIN_PREFIX = (
    "backend-race-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
    "${{ steps.go-setup.outputs.go-version }}-"
)
RACE_CACHE_PREFIX = f"{RACE_TOOLCHAIN_PREFIX}${{{{ hashFiles('go.mod', 'go.sum') }}}}-"
LINUX_X64_IF = "runner.os == 'Linux' && runner.arch == 'X64'"


class NativeAgentGoCacheTest(unittest.TestCase):
    def setUp(self) -> None:
        self.workflow = yaml.safe_load(WORKFLOW_PATH.read_text(encoding="utf-8"))

    def assert_non_race_restore(
        self,
        job_name: str,
        first_go_step: str,
        *,
        expected_if: str | None = None,
    ) -> tuple[dict[str, tuple[int, dict]], list[dict]]:
        job = self.workflow["jobs"][job_name]
        self.assertNotIn("continue-on-error", job)
        steps = job["steps"]
        by_name = {step.get("name"): (idx, step) for idx, step in enumerate(steps)}

        go_idx, go_step = by_name["Set up Go"]
        locate_idx, locate_step = by_name["Locate non-race Go build cache"]
        restore_idx, restore_step = by_name["Restore non-race Go build objects"]
        first_idx, _ = by_name[first_go_step]

        self.assertLess(go_idx, locate_idx)
        self.assertLess(locate_idx, restore_idx)
        self.assertLess(restore_idx, first_idx)

        self.assertEqual(go_step.get("id"), "go-setup")
        self.assertTrue(go_step.get("with", {}).get("cache"))
        self.assertEqual(locate_step.get("id"), "go-build-cache")
        self.assertEqual(
            locate_step.get("run"),
            'echo "path=$(go env GOCACHE)" >> "$GITHUB_OUTPUT"',
        )
        if expected_if is None:
            self.assertNotIn("if", locate_step)
            self.assertNotIn("if", restore_step)
        else:
            self.assertEqual(locate_step.get("if"), expected_if)
            self.assertEqual(locate_step.get("shell"), "bash")
            self.assertEqual(restore_step.get("if"), expected_if)

        self.assertTrue(restore_step.get("continue-on-error"))
        self.assertEqual(restore_step.get("uses"), CACHE_RESTORE_ACTION)
        restore_with = restore_step.get("with", {})
        self.assertEqual(
            restore_with.get("path"),
            "${{ steps.go-build-cache.outputs.path }}",
        )
        self.assertEqual(
            restore_with.get("key"),
            f"{BENCH_CACHE_PREFIX}1-${{{{ github.sha }}}}",
        )
        restore_keys = [
            line.strip()
            for line in str(restore_with.get("restore-keys", "")).splitlines()
            if line.strip()
        ]
        self.assertEqual(
            restore_keys,
            [f"{BENCH_CACHE_PREFIX}1-", BENCH_CACHE_PREFIX, BENCH_TOOLCHAIN_PREFIX],
        )

        for step in steps:
            if str(step.get("uses", "")).startswith("actions/cache/save@"):
                key = str(step.get("with", {}).get("key", ""))
                self.assertNotIn("backend-bench-objects-v1-", key)
                self.assertNotIn("backend-race-objects-v1-", key)
            if step.get("name") != "Restore non-race Go build objects":
                self.assertNotIn("backend-bench-objects-v1-", str(step))
        return by_name, steps

    def test_windows_update_producer_reuses_shard1_non_race_go_cache_read_only(
        self,
    ) -> None:
        self.assert_non_race_restore(
            "windows-update-producer",
            "Produce exact-source Windows update inputs",
        )

    def test_installed_profile_systemd_reuses_shard1_non_race_go_cache_read_only(
        self,
    ) -> None:
        self.assert_non_race_restore(
            "installed-profile-systemd",
            "Build exact-source installed profile inputs",
        )

    def test_native_agent_linux_x64_reuses_non_race_and_race_go_caches_read_only(
        self,
    ) -> None:
        by_name, steps = self.assert_non_race_restore(
            "native-agent",
            "Check immutable integration images before frontend preparation",
            expected_if=LINUX_X64_IF,
        )

        runtime_idx, _ = by_name["Test native agent runtime"]
        race_restore_idx, race_restore_step = by_name[
            "Restore backend race build objects"
        ]
        helper_idx, _ = by_name["Test native Linux helper boundaries"]

        self.assertLess(runtime_idx, race_restore_idx)
        self.assertLess(race_restore_idx, helper_idx)
        self.assertEqual(race_restore_step.get("if"), LINUX_X64_IF)
        self.assertTrue(race_restore_step.get("continue-on-error"))
        self.assertEqual(race_restore_step.get("uses"), CACHE_RESTORE_ACTION)
        race_with = race_restore_step.get("with", {})
        self.assertEqual(
            race_with.get("path"),
            "${{ steps.go-build-cache.outputs.path }}",
        )
        self.assertEqual(
            race_with.get("key"),
            f"{RACE_CACHE_PREFIX}${{{{ github.sha }}}}",
        )
        race_restore_keys = [
            line.strip()
            for line in str(race_with.get("restore-keys", "")).splitlines()
            if line.strip()
        ]
        self.assertEqual(
            race_restore_keys,
            [RACE_CACHE_PREFIX, RACE_TOOLCHAIN_PREFIX],
        )

        for step in steps:
            if step.get("name") != "Restore backend race build objects":
                self.assertNotIn("backend-race-objects-v1-", str(step))


if __name__ == "__main__":
    unittest.main()
