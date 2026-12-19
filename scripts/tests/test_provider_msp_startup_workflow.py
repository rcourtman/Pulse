#!/usr/bin/env python3
"""Keep the Provider MSP startup run on changes to its actual inputs."""

from pathlib import Path
import re
import unittest

import yaml


WORKFLOWS = Path(__file__).resolve().parents[2] / ".github/workflows"


def triggers(workflow):
    return yaml.load((WORKFLOWS / workflow).read_text(), Loader=yaml.BaseLoader)["on"]


def triggered(paths, patterns):
    """Apply the ordered GitHub paths rules for the literal/*/** subset here."""
    for path in paths:
        included = False
        for rule in patterns:
            exclude = rule.startswith("!")
            pattern = re.split(r"(\*\*|\*)", rule.removeprefix("!"))
            expression = "".join(
                ".*" if part == "**" else "[^/]*" if part == "*" else re.escape(part)
                for part in pattern
            )
            if re.fullmatch(expression, path):
                included = not exclude
        if included:
            return True
    return False


class ProviderMSPStartupWorkflowTest(unittest.TestCase):
    def test_help_markdown_keeps_docs_checks_without_a_compose_runner(self):
        provider = triggers("provider-msp-startup.yml")
        docs = triggers("public-docs.yml")
        for event in ("pull_request", "push"):
            for guide in ("PRODUCTION_SECURITY.md", "PBS.md", "i18n/fr/README.md"):
                paths = [f"docs/{guide}", f"frontend-modern/public/docs/{guide}"]
                with self.subTest(event=event, guide=guide):
                    self.assertFalse(triggered(paths, provider[event]["paths"]))
                    self.assertTrue(triggered(paths, docs[event]["paths"]))

    def test_frontend_unit_changes_still_reach_build_and_test_not_compose(self):
        provider = triggers("provider-msp-startup.yml")
        build = triggers("build-and-test.yml")
        for event in ("pull_request", "push"):
            for path in (
                "frontend-modern/src/__tests__/useAppRuntimeState.test.ts",
                "frontend-modern/src/features/docs/__tests__/missingDataFAQ.test.ts",
                "frontend-modern/src/components/__tests__/Login.test.tsx",
                "frontend-modern/src/App.test.ts",
                "frontend-modern/src/features/softwareUpdates/SoftwareUpdates.test.tsx",
                "frontend-modern/src/features/softwareUpdates/model.test.ts",
                "frontend-modern/browser-verification/9a90002213418475.json",
            ):
                with self.subTest(event=event, path=path):
                    self.assertFalse(triggered(
                        [path, "frontend-modern/public/docs/PBS.md"],
                        provider[event]["paths"],
                    ))
                    # Build and Test does not filter these paths out at the
                    # workflow level; its frontend unit job owns the suites.
                    patterns = build[event].get("paths")
                    self.assertTrue(patterns is None or triggered([path], patterns))

    def test_go_build_cache_is_optional_and_refreshed_only_on_main(self):
        workflow = yaml.load(
            (WORKFLOWS / "provider-msp-startup.yml").read_text(),
            Loader=yaml.BaseLoader,
        )
        steps = workflow["jobs"]["startup"]["steps"]
        by_name = {step["name"]: step for step in steps}
        names = [step["name"] for step in steps]

        go_setup = by_name["Set up Go"]
        self.assertEqual(go_setup["id"], "go-setup")
        self.assertEqual(go_setup["with"]["cache"], "true")

        locate = by_name["Locate Provider MSP Go build cache"]
        self.assertEqual(locate["id"], "go-build-cache")
        self.assertIn("go env GOCACHE", locate["run"])

        restore = by_name["Restore Provider MSP Go build objects"]
        self.assertEqual(restore["id"], "msp-build-cache")
        self.assertEqual(restore["continue-on-error"], "true")
        self.assertTrue(restore["uses"].startswith("actions/cache/restore@"))
        self.assertEqual(restore["with"]["path"], "${{ steps.go-build-cache.outputs.path }}")
        self.assertIn("provider-msp-go-objects-v1-", restore["with"]["key"])
        self.assertIn("${{ hashFiles('go.mod', 'go.sum') }}", restore["with"]["key"])
        self.assertIn("${{ github.sha }}", restore["with"]["key"])

        backdate = by_name["Backdate Provider MSP Go build cache"]
        self.assertEqual(backdate["id"], "msp-cache-backdate")
        self.assertEqual(backdate["continue-on-error"], "true")
        self.assertIn("github.event_name == 'push'", backdate["if"])
        self.assertIn("github.ref == 'refs/heads/main'", backdate["if"])
        self.assertIn("steps.msp-build-cache.outputs.cache-hit != 'true'", backdate["if"])
        self.assertIn("scripts/prune-go-build-cache.py backdate", backdate["run"])

        prune = by_name["Prune stale Provider MSP Go build objects"]
        self.assertEqual(prune["continue-on-error"], "true")
        self.assertIn("github.event_name == 'push'", prune["if"])
        self.assertIn("github.ref == 'refs/heads/main'", prune["if"])
        self.assertIn("steps.msp-build-cache.outputs.cache-hit != 'true'", prune["if"])
        self.assertIn("steps.msp-cache-backdate.outputs.backdate_ts != ''", prune["if"])
        self.assertIn("scripts/prune-go-build-cache.py prune", prune["run"])

        save = by_name["Save Provider MSP Go build objects"]
        self.assertEqual(save["continue-on-error"], "true")
        self.assertTrue(save["uses"].startswith("actions/cache/save@"))
        self.assertEqual(save["with"]["path"], "${{ steps.go-build-cache.outputs.path }}")
        self.assertEqual(save["with"]["key"], "${{ steps.msp-build-cache.outputs.cache-primary-key }}")
        self.assertIn("github.event_name == 'push'", save["if"])
        self.assertIn("github.ref == 'refs/heads/main'", save["if"])
        self.assertIn("steps.msp-build-cache.outputs.cache-hit != 'true'", save["if"])

        proof_idx = names.index("Prove mounted-secret startup, persistence and refusal")
        self.assertLess(names.index("Restore Provider MSP Go build objects"), names.index("Backdate Provider MSP Go build cache"))
        self.assertLess(names.index("Backdate Provider MSP Go build cache"), proof_idx)
        self.assertLess(proof_idx, names.index("Prune stale Provider MSP Go build objects"))
        self.assertLess(names.index("Prune stale Provider MSP Go build objects"), names.index("Save Provider MSP Go build objects"))

    def test_mixed_diffs_still_prove_exact_source_startup(self):
        provider = triggers("provider-msp-startup.yml")
        for event in ("pull_request", "push"):
            self.assertEqual(provider[event]["branches"], ["main"])
            for path in (
                "internal/cloudcp/server.go",
                "cmd/pulse-control-plane/main.go",
                "pkg/licensing/manager.go",
                "deploy/provider-msp/compose.yml",
                "scripts/installtests/provider_msp_startup_test.go",
                "frontend-modern/src/App.tsx",
                "frontend-modern/src/components/__tests__/setup.ts",
                "frontend-modern/public/example.test.ts",
                "frontend-modern/vite.config.ts",
                "frontend-modern/public/docs/diagram.svg",
                "frontend-modern/public/help.md",
                "frontend-modern/package-lock.json",
                "go.mod",
                "go.sum",
                ".github/workflows/provider-msp-startup.yml",
            ):
                with self.subTest(event=event, path=path):
                    self.assertTrue(triggered(
                        [
                            "frontend-modern/public/docs/PBS.md",
                            "frontend-modern/src/stores/__tests__/websocket-resilience.test.ts",
                            path,
                        ],
                        provider[event]["paths"],
                    ))


if __name__ == "__main__":
    unittest.main()
