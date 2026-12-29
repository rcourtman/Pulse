#!/usr/bin/env python3
"""Guard the stable/probation Core E2E verdict boundary and job contracts."""

from pathlib import Path
import json
import re
import unittest
import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github" / "workflows" / "test-e2e.yml"
STABLE_WEIGHTS = ROOT / "tests" / "integration" / "e2e-stable-seconds.json"


class E2EWorkflowContractTest(unittest.TestCase):
    def test_probation_failures_are_bounded_and_non_gating(self) -> None:
        workflow = WORKFLOW.read_text()
        probation_start = workflow.index(
            "- name: Run probation-tier E2E suite (non-gating)"
        )
        report_start = workflow.index(
            "- name: Report probation-tier outcome", probation_start
        )
        probation_step = workflow[probation_start:report_start]

        self.assertIn("continue-on-error: true", probation_step)
        # Non-gating and promotion counts only main runs, so PRs skip it.
        self.assertIn("github.event_name != 'pull_request'", probation_step)
        self.assertIn("timeout-minutes: 12", probation_step)
        self.assertIn("--max-failures=5", probation_step)
        self.assertIn("--global-timeout=600000", probation_step)

        verdict_start = workflow.index("- name: Check E2E results")
        verdict = workflow[verdict_start:]
        self.assertNotIn("needs.probation", verdict)
        self.assertNotIn("steps.probation", verdict)

    def test_offline_org_provisioning_reuses_shard1_non_race_go_cache_read_only(
        self,
    ) -> None:
        data = yaml.safe_load(WORKFLOW.read_text())
        steps = data["jobs"]["offline-org-provisioning"]["steps"]
        by_name = {step.get("name"): (idx, step) for idx, step in enumerate(steps)}

        go_idx, go_step = by_name["Set up Go"]
        locate_idx, locate_step = by_name["Locate non-race Go build cache"]
        restore_idx, restore_step = by_name["Restore non-race Go build objects"]
        prove_idx, _ = by_name["Prove authenticated default and created-org activation"]

        self.assertLess(go_idx, locate_idx)
        self.assertLess(locate_idx, restore_idx)
        self.assertLess(restore_idx, prove_idx)

        self.assertEqual(go_step.get("id"), "go-setup")
        self.assertTrue(go_step.get("with", {}).get("cache"))
        self.assertEqual(locate_step.get("id"), "go-build-cache")
        self.assertIn("go env GOCACHE", locate_step.get("run", ""))

        self.assertTrue(restore_step.get("continue-on-error"))
        self.assertTrue(
            str(restore_step.get("uses", "")).startswith("actions/cache/restore@")
        )
        restore_with = restore_step.get("with", {})
        self.assertEqual(
            restore_with.get("path"), "${{ steps.go-build-cache.outputs.path }}"
        )
        toolchain_prefix = (
            "backend-bench-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
            "${{ steps.go-setup.outputs.go-version }}-"
        )
        mod_prefix = f"{toolchain_prefix}${{{{ hashFiles('go.mod', 'go.sum') }}}}-"
        self.assertEqual(restore_with.get("key", ""), f"{mod_prefix}1-${{{{ github.sha }}}}")
        restore_keys = [
            line.strip()
            for line in str(restore_with.get("restore-keys", "")).splitlines()
            if line.strip()
        ]
        self.assertEqual(restore_keys, [f"{mod_prefix}1-", mod_prefix, toolchain_prefix])

        for step in steps:
            if str(step.get("uses", "")).startswith("actions/cache/save@"):
                self.assertNotIn(
                    "backend-bench-objects-v1-",
                    str(step.get("with", {}).get("key", "")),
                )

    def test_e2e_shards_cache_portal_frontend_lockfile(self) -> None:
        data = yaml.safe_load(WORKFLOW.read_text())
        steps = data["jobs"]["e2e"]["steps"]
        setup_node = next(
            step for step in steps if step.get("name") == "Set up Node.js"
        )
        cache_paths = str(
            setup_node.get("with", {}).get("cache-dependency-path", "")
        ).splitlines()
        self.assertIn("tests/integration/package-lock.json", cache_paths)
        self.assertIn(
            "internal/cloudcp/portal/frontend/package-lock.json", cache_paths
        )

    def test_scroll_audit_shard_matches_fixed_shard_seconds(self) -> None:
        data = yaml.safe_load(WORKFLOW.read_text())
        steps = data["jobs"]["e2e"]["steps"]
        scroll_step = next(
            step
            for step in steps
            if step.get("name") == "Validate native settings scroll geometry"
        )
        condition = str(scroll_step.get("if", "")).strip()
        match = re.fullmatch(r"matrix\.shard\s*==\s*([1-9]\d*)", condition)
        self.assertIsNotNone(
            match,
            f"expected matrix.shard == N guard on scroll audit step, got {condition!r}",
        )
        shard_key = match.group(1)
        weights = json.loads(STABLE_WEIGHTS.read_text())
        fixed = weights.get("fixedShardSeconds") or {}
        self.assertEqual(
            set(fixed.keys()),
            {shard_key},
            f"fixedShardSeconds keys {sorted(fixed.keys())} must match scroll audit shard {shard_key}",
        )
        self.assertGreater(fixed[shard_key], 0)


if __name__ == "__main__":
    unittest.main()
