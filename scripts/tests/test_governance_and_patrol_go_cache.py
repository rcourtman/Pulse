#!/usr/bin/env python3
"""Guard read-only non-race Go build-object cache reuse in governance and Patrol workflows."""

from __future__ import annotations

from pathlib import Path
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
CACHE_RESTORE_ACTION = "actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
BENCH_CACHE_PREFIX = "backend-bench-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-${{ steps.go-setup.outputs.go-version }}-"


class GovernanceAndPatrolGoCacheTest(unittest.TestCase):
    def assert_read_only_shard1_go_cache(
        self,
        workflow_path: Path,
        job_name: str,
        first_go_step: str,
        hash_files_expr: str,
    ) -> None:
        data = yaml.safe_load(workflow_path.read_text(encoding="utf-8"))
        job = data["jobs"][job_name]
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

        self.assertTrue(restore_step.get("continue-on-error"))
        self.assertEqual(restore_step.get("uses"), CACHE_RESTORE_ACTION)
        restore_with = restore_step.get("with", {})
        self.assertEqual(
            restore_with.get("path"),
            "${{ steps.go-build-cache.outputs.path }}",
        )
        expected_prefix = f"{BENCH_CACHE_PREFIX}{hash_files_expr}-"
        self.assertEqual(
            restore_with.get("key"),
            f"{expected_prefix}1-${{{{ github.sha }}}}",
        )
        restore_keys = [
            line.strip()
            for line in str(restore_with.get("restore-keys", "")).splitlines()
            if line.strip()
        ]
        self.assertEqual(
            restore_keys,
            [f"{expected_prefix}1-", expected_prefix, BENCH_CACHE_PREFIX],
        )

        for step in steps:
            if str(step.get("uses", "")).startswith("actions/cache/save@"):
                self.assertNotIn(
                    "backend-bench-objects-v1-",
                    str(step.get("with", {}).get("key", "")),
                )
            if step.get("name") != "Restore non-race Go build objects":
                self.assertNotIn("backend-bench-objects-v1-", str(step))

    def test_patrol_qualification_regression_reuses_shard1_non_race_go_cache_read_only(
        self,
    ) -> None:
        self.assert_read_only_shard1_go_cache(
            ROOT / ".github/workflows/patrol-qualification-regression.yml",
            "deterministic-regression",
            "Validate qualification catalogue",
            "${{ hashFiles('go.mod', 'go.sum') }}",
        )
        patrol_steps = yaml.safe_load(
            (ROOT / ".github/workflows/patrol-qualification-regression.yml").read_text(encoding="utf-8")
        )["jobs"]["deterministic-regression"]["steps"]
        for name in (
            "Validate qualification catalogue",
            "Run deterministic qualification regression",
            "Prove Patrol lifecycle and permission boundaries",
        ):
            step = next(s for s in patrol_steps if s.get("name") == name)
            self.assertIn("-trimpath", step["run"], name)

    def test_canonical_governance_reuses_shard1_non_race_go_cache_read_only(
        self,
    ) -> None:
        self.assert_read_only_shard1_go_cache(
            ROOT / ".github/workflows/canonical-governance.yml",
            "governance",
            "Run canonical mutation registry audits",
            "${{ hashFiles('repos/pulse/go.mod', 'repos/pulse/go.sum') }}",
        )
        gov_steps = yaml.safe_load(
            (ROOT / ".github/workflows/canonical-governance.yml").read_text(encoding="utf-8")
        )["jobs"]["governance"]["steps"]
        for name in (
            "Run canonical mutation registry audits",
            "Run governance audits and unit tests",
        ):
            step = next(s for s in gov_steps if s.get("name") == name)
            self.assertEqual(step.get("env", {}).get("GOFLAGS"), "-trimpath", name)


if __name__ == "__main__":
    unittest.main()
