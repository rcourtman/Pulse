#!/usr/bin/env python3
"""Verify backend-only CI fast-path admission, negative controls, and repo-wide static safety."""

import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import ci_backend_only  # noqa: E402
BUILD = ROOT / ".github/workflows/build-and-test.yml"


def backend_step_script():
    workflow = BUILD.read_text()
    match = re.search(r"^  changes:\n(.*?)(?=^  [\w-]+:\n|\Z)", workflow, re.M | re.S)
    if match is None:
        raise AssertionError("missing changes job in build-and-test.yml")
    steps = yaml.safe_load(match.group(1))["steps"]
    selected = [step for step in steps if step.get("name") == "Identify backend-only pull requests"]
    if len(selected) != 1 or not isinstance(selected[0].get("run"), str):
        raise AssertionError("expected one Identify backend-only pull requests step")
    return selected[0]["run"]


class BackendOnlyAdmissionTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.repo = Path(self.temp.name)
        self.git("init", "-q", "--initial-branch=main")
        self.write(".gitignore", "__pycache__/\n")
        for name in (
            "scripts/ci_browser_proof_only.py",
            "scripts/ci_backend_only.py",
        ):
            target = self.repo / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, target)
        self.write("internal/notifications/email_delivery.go", "package notifications\n")
        self.base = self.commit()
        self.step = backend_step_script()

    def git(self, *args):
        return subprocess.check_output(
            [
                "git",
                "-c", "user.name=CI fixture",
                "-c", "user.email=ci@example.invalid",
                "-c", "core.hooksPath=/dev/null",
                *args,
            ],
            cwd=self.repo,
            stderr=subprocess.PIPE,
            text=True,
        ).strip()

    def write(self, relpath, content):
        target = self.repo / relpath
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)

    def commit(self):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "Fixture change")
        return self.git("rev-parse", "HEAD")

    def backend_scope(self, base, head):
        with tempfile.TemporaryDirectory() as out_dir:
            output = Path(out_dir) / "outputs"
            subprocess.run(
                ["bash", "-eu", "-o", "pipefail", "-c", self.step],
                cwd=self.repo,
                env={
                    **os.environ,
                    "BASE_SHA": base,
                    "TESTED_SHA": head,
                    "GITHUB_OUTPUT": str(output),
                },
                check=True,
                capture_output=True,
                timeout=10,
            )
            return output.read_text().strip()

    def test_admits_pure_go_backend_and_companion_subsystem_docs(self):
        admitted_sets = (
            (
                "notifications Go + subsystem doc",
                [
                    "internal/notifications/email_delivery.go",
                    "internal/notifications/rate_limit_pacing_test.go",
                    "docs/release-control/v6/internal/subsystems/notifications.md",
                ],
            ),
            (
                "alerts and pkg Go files",
                [
                    "internal/alerts/unified_eval.go",
                    "pkg/fsfilters/filters.go",
                    "cmd/pulse-agent/service.go",
                    "tests/qualification/alert-lifecycle/lifecycle_test.go",
                ],
            ),
            (
                "backend Go with companion static doc test",
                [
                    "internal/ai/chat/agentic.go",
                    "scripts/tests/test_authentication_diagnostic_docs.py",
                ],
            ),
        )
        for label, paths in admitted_sets:
            with self.subTest(label=label):
                before = self.git("rev-parse", "HEAD")
                for idx, relpath in enumerate(paths):
                    self.write(relpath, f"// change {label} {idx}\n")
                head = self.commit()
                self.assertEqual(self.backend_scope(before, head), "only=true")

    def test_rejects_excluded_go_files_frontend_docs_scripts_and_non_regular_changes(self):
        rejected_sets = (
            ("excluded Go file read by frontend tests", ["internal/dockeragent/registry.go"]),
            ("excluded Go file read via path.join by frontend tests", ["internal/api/metrics_reporting_handlers.go"]),
            ("excluded Go file + normal Go file", ["internal/notifications/email_delivery.go", "internal/api/router.go"]),
            ("excluded subsystem doc", ["internal/notifications/email_delivery.go", "docs/release-control/v6/internal/subsystems/unified-resources.md"]),
            ("subsystem doc alone without Go", ["docs/release-control/v6/internal/subsystems/notifications.md"]),
            ("companion doc test alone without Go", ["scripts/tests/test_authentication_diagnostic_docs.py"]),
            ("non-doc script test + Go", ["internal/notifications/email_delivery.go", "scripts/tests/test_ci_backend_only.py"]),
            ("frontend source + Go", ["internal/notifications/email_delivery.go", "frontend-modern/src/App.tsx"]),
            ("shipped doc + Go", ["internal/notifications/email_delivery.go", "docs/ALERTING.md"]),
            ("go.mod + Go", ["internal/notifications/email_delivery.go", "go.mod"]),
            ("workflow + Go", ["internal/notifications/email_delivery.go", ".github/workflows/build-and-test.yml"]),
            ("non-go file in internal", ["internal/PLATFORM_SUPPORT_MANIFEST.json"]),
            ("root go file", ["main.go"]),
        )
        for label, paths in rejected_sets:
            with self.subTest(label=label):
                before = self.git("rev-parse", "HEAD")
                for idx, relpath in enumerate(paths):
                    self.write(relpath, f"// reject {label} {idx}\n")
                head = self.commit()
                self.assertEqual(self.backend_scope(before, head), "only=false")

        with self.subTest(label="classifier script itself"):
            before = self.git("rev-parse", "HEAD")
            script_path = self.repo / "scripts/ci_backend_only.py"
            script_path.write_text(script_path.read_text() + "\n# classifier edit\n")
            head = self.commit()
            self.assertEqual(self.backend_scope(before, head), "only=false")

    def test_rejects_stale_base_parent_and_executable_mode_change(self):
        before = self.git("rev-parse", "HEAD")
        self.write("internal/notifications/email_delivery.go", "// first\n")
        mid = self.commit()
        self.write("internal/notifications/email_delivery.go", "// second\n")
        head = self.commit()
        self.assertEqual(self.backend_scope(before, head), "only=false")

        target = self.repo / "internal/notifications/email_delivery.go"
        target.chmod(0o755)
        exec_head = self.commit()
        self.assertEqual(self.backend_scope(head, exec_head), "only=false")

    def test_workflow_scopes_backend_only_to_main_prs_and_skips_only_frontend_unit(self):
        jobs = yaml.safe_load(BUILD.read_text())["jobs"]
        scope = next(step for step in jobs["changes"]["steps"] if step.get("id") == "backend-only")
        self.assertEqual(
            scope["if"],
            "github.event_name == 'pull_request' && github.base_ref == 'main' "
            "&& steps.filter.outputs.code == 'true' && steps.filter.outputs.go_compile == 'true'",
        )
        self.assertEqual(
            scope["env"],
            {
                "BASE_SHA": "${{ github.event.pull_request.base.sha }}",
                "TESTED_SHA": "${{ github.sha }}",
            },
        )
        self.assertEqual(
            jobs["changes"]["outputs"]["backend_only"],
            "${{ steps.backend-only.outputs.only == 'true' && 'true' || 'false' }}",
        )
        self.assertEqual(
            jobs["frontend-unit"]["if"],
            "needs.changes.outputs.code == 'true' && needs.changes.outputs.backend_only != 'true'",
        )
        for name in ("frontend-build", "frontend-checks", "script-smoke", "scripts-and-build", "backend", "backend-api"):
            self.assertNotIn("backend_only", str(jobs[name]))

    def test_repo_frontend_tests_never_read_admitted_backend_go_files_or_subsystem_docs(self):
        frontend_root = ROOT / "frontend-modern"
        go_pat = re.compile(r"(?:internal|cmd|pkg|tests)/[A-Za-z0-9_./-]+\.go")
        sub_pat = re.compile(r"docs/release-control/v6/internal/subsystems/[a-z0-9-]+\.md")
        doc_test_pat = re.compile(r"scripts/tests/test_[A-Za-z0-9_]+_docs\.py")
        join_pat = re.compile(
            r"""(?:join|resolve)\s*\(([^)]*(?:['"](?:internal|cmd|pkg|tests|subsystems|scripts)['"])[^)]*)\)""",
            re.S,
        )
        str_lit = re.compile(r"""['"]([A-Za-z0-9_./-]+)['"]""")
        unprotected_go = []
        unprotected_sub = []
        unprotected_doc_tests = []
        for dirpath, dirnames, filenames in os.walk(frontend_root):
            dirnames[:] = [d for d in dirnames if d not in ("node_modules", "dist")]
            for fn in filenames:
                if not fn.endswith((".ts", ".tsx", ".js", ".mjs", ".cjs")):
                    continue
                path = Path(dirpath) / fn
                rel = path.relative_to(frontend_root).as_posix()
                if "__tests__" not in rel and ".test." not in fn and ".spec." not in fn:
                    continue
                text = path.read_text(errors="ignore")
                candidates = list(go_pat.findall(text))
                sub_candidates = list(sub_pat.findall(text))
                doc_test_candidates = list(doc_test_pat.findall(text))
                for call_args in join_pat.findall(text):
                    parts = str_lit.findall(call_args)
                    joined = "/".join(parts)
                    candidates.extend(go_pat.findall(joined))
                    sub_candidates.extend(sub_pat.findall(joined))
                    doc_test_candidates.extend(doc_test_pat.findall(joined))
                for match in sorted(set(candidates)):
                    if ci_backend_only.is_admitted_backend_go_file(match.encode("utf-8")):
                        unprotected_go.append(f"{rel} references {match}")
                for match in sorted(set(sub_candidates)):
                    if ci_backend_only.is_admitted_companion_subsystem_doc(match.encode("utf-8")):
                        unprotected_sub.append(f"{rel} references {match}")
                for match in sorted(set(doc_test_candidates)):
                    if ci_backend_only.is_admitted_companion_doc_test(match.encode("utf-8")):
                        unprotected_doc_tests.append(f"{rel} references {match}")
        self.assertEqual(unprotected_go, [], "Add Go files referenced by frontend tests to EXCLUDED_GO_FILES")
        self.assertEqual(unprotected_sub, [], "Add subsystem docs referenced by frontend tests to EXCLUDED_SUBSYSTEM_CONTRACT_SLUGS")
        self.assertEqual(unprotected_doc_tests, [], "Frontend tests must not reference admitted companion doc tests")


if __name__ == "__main__":
    unittest.main()
