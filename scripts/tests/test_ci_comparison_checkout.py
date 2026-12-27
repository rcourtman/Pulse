#!/usr/bin/env python3
"""Exercise changed-area admission with shallow, exact-tree Git fixtures."""

import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/build-and-test.yml"
SCAN = WORKFLOW.with_name("secret-scan.yml")
ALL_CHECKS = dict.fromkeys(("code", "frontend_deps", "go_compile", "triage_helper"), "true")
NO_CHECKS = dict.fromkeys(ALL_CHECKS, "false")


class ComparisonCheckoutTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.seed = self.root / "seed"
        self.seed.mkdir()
        self.git(self.seed, "init", "-q", "-b", "main")
        self.git(self.seed, "config", "user.email", "fixture@example.invalid")
        self.git(self.seed, "config", "user.name", "CI fixture")
        for name in ("ci_browser_proof_only.py", "ci_triage_only.py", "ci_completion_only.py",
                     "go-test-compile-required.sh"):
            dest = self.seed / "scripts" / name
            dest.parent.mkdir(exist_ok=True)
            shutil.copyfile(ROOT / "scripts" / name, dest)
        self.write("docs/readme.md", "initial\n")
        self.base = self.commit()
        # A depth-two checkout cannot cover this range. Unrelated refs must not
        # be imported to obtain the two trees needed by the actual classifier.
        self.git(self.seed, "branch", "unrelated", self.base)
        self.git(self.seed, "tag", "unrelated-tag", self.base)
        for number in range(8):
            self.write("docs/readme.md", f"history {number}\n")
            self.commit()
        # Form cases compare after the unrelated history. Using self.base
        # would also include docs/readme.md and exercise the mixed path.
        self.after_history = self.git(self.seed, "rev-parse", "HEAD")
        workflow = yaml.safe_load(WORKFLOW.read_text())
        self.job = workflow["jobs"]["changes"]
        self.prepare = next(step for step in self.job["steps"]
                            if step.get("name") == "Fetch exact comparison base")
        self.classifier = next(step["run"] for step in self.job["steps"]
                               if step.get("id") == "filter")

    def git(self, cwd, *args):
        result = subprocess.run(["git", *args], cwd=cwd, text=True,
                                capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, f"git {args}: {result.stdout}{result.stderr}")
        return result.stdout.strip()

    def write(self, name, content):
        path = self.seed / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)

    def commit(self):
        self.git(self.seed, "add", ".")
        self.git(self.seed, "commit", "-qm", "fixture")
        return self.git(self.seed, "rev-parse", "HEAD")

    def checkout(self):
        self.repo = self.root / "checkout"
        self.git(self.root, "clone", "-q", "--depth=1", "--single-branch", "--no-tags",
                 self.seed.as_uri(), str(self.repo))
        self.head = self.git(self.repo, "rev-parse", "HEAD")
        self.assertEqual(self.git(self.repo, "rev-list", "--count", "HEAD"), "1")
        absent = subprocess.run(["git", "cat-file", "-e", self.base], cwd=self.repo,
                                capture_output=True, timeout=5)
        self.assertNotEqual(absent.returncode, 0)

    def run_prepare(self, base, extra_env=None):
        result = subprocess.run(["bash", "-c", self.prepare["run"]], cwd=self.repo,
                                env={**os.environ, "COMPARISON_BASE": base, **(extra_env or {})},
                                capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.git(self.repo, "rev-parse", "HEAD"), self.head)
        self.assertEqual(self.git(self.repo, "status", "--porcelain"), "")
        return result

    def classify(self, base, event="push", branch="main"):
        script = self.classifier
        for name, value in {"github.event_name": event,
                            "github.event.pull_request.base.sha": base,
                            "github.event.before": base, "github.sha": self.head}.items():
            script = script.replace("${{ " + name + " }}", value)
        self.assertNotIn("${{", script)
        output = self.root / "outputs"
        output.write_text("")
        result = subprocess.run(["bash", "-c", script], cwd=self.repo,
                                env={**os.environ, "GITHUB_OUTPUT": str(output),
                                     "GOVERNANCE_TARGET_BRANCH": branch},
                                capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return dict(line.split("=", 1) for line in output.read_text().splitlines())

    def test_only_admission_checkout_changes_not_history_secret_scan(self):
        checkout = next(step for step in self.job["steps"] if "uses" in step)
        self.assertEqual(checkout["with"]["fetch-depth"], 1)
        self.assertIs(checkout["with"]["persist-credentials"], False)
        self.assertEqual(self.job["timeout-minutes"], 5)
        self.assertEqual(self.prepare["env"]["COMPARISON_BASE"],
                         "${{ github.event_name == 'pull_request' && github.event.pull_request.base.sha || github.event.before }}")
        steps = self.job["steps"]
        # A comparison fetch must not displace the existing fail-fast mirror
        # gate or make it conditional on history being available.
        self.assertEqual(steps[1]["run"], "python3 scripts/check_docs_mirror.py")
        self.assertNotIn("if", steps[1])
        self.assertNotIn("continue-on-error", steps[1])
        self.assertGreater(steps.index(self.prepare), 1)
        self.assertLess(steps.index(self.prepare),
                        next(index for index, step in enumerate(steps) if step.get("id") == "filter"))
        secret = yaml.safe_load(SCAN.read_text())["jobs"]["secret-scan"]
        checkout = next(step for step in secret["steps"] if "uses" in step)
        self.assertEqual(checkout["with"]["fetch-depth"], 0)
        self.assertNotIn("if", secret)

    def test_old_base_fetches_only_exact_tree_and_preserves_runtime_selection(self):
        self.write("internal/fixture.go", "package fixture\n")
        self.write("frontend-modern/package-lock.json", "{}\n")
        self.commit()
        self.checkout()
        self.run_prepare(self.base)
        self.assertEqual(self.git(self.repo, "rev-list", "--count", "--all"), "1")
        self.assertEqual(self.git(self.repo, "tag", "--list"), "")
        self.assertNotIn("unrelated", self.git(self.repo, "branch", "-a"))
        self.assertEqual(self.git(self.repo, "rev-list", "--count", self.base), "1")
        self.assertEqual(self.classify(self.base),
                         {**ALL_CHECKS, "triage_helper": "false"})
        self.assertEqual(self.classify(self.base, "pull_request"),
                         {**ALL_CHECKS, "triage_helper": "false"})

    def test_docs_and_receipt_only_ranges_keep_the_existing_decisions(self):
        self.checkout()
        self.run_prepare(self.base)
        self.assertEqual(self.classify(self.base), NO_CHECKS)
        # Compare two exact trees without requiring their intervening ancestry.
        receipt_base = self.head
        (self.repo / "frontend-modern/browser-verification").mkdir(parents=True)
        (self.repo / "frontend-modern/browser-verification/fixture.json").write_text("{}\n")
        self.git(self.repo, "-c", "user.name=CI fixture", "-c",
                 "user.email=fixture@example.invalid", "add", ".")
        self.git(self.repo, "-c", "user.name=CI fixture", "-c",
                 "user.email=fixture@example.invalid", "commit", "-qm", "receipt")
        self.head = self.git(self.repo, "rev-parse", "HEAD")
        self.assertEqual(self.classify(receipt_base), NO_CHECKS)

    def test_the_bug_form_and_its_locked_tests_use_triage_on_main(self):
        self.write(".github/ISSUE_TEMPLATE/bug_report.yml", "name: Bug report\n")
        self.write(".github/scripts/issue-version-triage.test.cjs", "// changed form test\n")
        self.commit()
        self.checkout()
        self.run_prepare(self.after_history)
        for event in ("pull_request", "push"):
            with self.subTest(event=event):
                self.assertEqual(self.classify(self.after_history, event),
                                 {**NO_CHECKS, "triage_helper": "true"})
                for branch in ("", "pulse/v6-release", "release/v6.8.1"):
                    self.assertEqual(self.classify(self.after_history, event, branch)["code"], "true")
        self.run_prepare(self.base)
        self.assertEqual(self.classify(self.base, "pull_request")["code"], "true")

    def test_intake_scope_does_not_include_mixed_product_changes(self):
        self.write(".github/ISSUE_TEMPLATE/bug_report.yml", "name: Bug report\n")
        self.write("internal/fixture.go", "package fixture\n")
        self.commit()
        self.checkout()
        self.run_prepare(self.after_history)
        flags = self.classify(self.after_history, "pull_request")
        self.assertEqual(flags["code"], "true")
        self.assertEqual(flags["triage_helper"], "true")

    def test_a_rename_into_intake_cannot_hide_a_product_deletion(self):
        self.write("internal/fixture.go", "package fixture\n")
        base = self.commit()
        (self.seed / ".github/ISSUE_TEMPLATE").mkdir(parents=True, exist_ok=True)
        (self.seed / "internal/fixture.go").rename(
            self.seed / ".github/ISSUE_TEMPLATE/bug_report.yml")
        self.commit()
        self.checkout()
        self.run_prepare(base)
        flags = self.classify(base, "pull_request")
        self.assertEqual(flags["code"], "true")
        self.assertEqual(flags["triage_helper"], "true")

    def test_non_intake_forms_are_not_in_the_allowlist(self):
        self.write(".github/ISSUE_TEMPLATE/bug_report.yml", "name: Bug report\n")
        self.write(".github/ISSUE_TEMPLATE/config.yml", "blank_issues_enabled: false\n")
        self.commit()
        self.checkout()
        self.run_prepare(self.after_history)
        flags = self.classify(self.after_history, "pull_request")
        self.assertEqual(flags["code"], "true")
        self.assertEqual(flags["triage_helper"], "true")

    def test_governance_checks_the_pr_against_the_base_actually_merged(self):
        self.git(self.seed, "checkout", "-qb", "proposal", self.base)
        self.write("proposal.md", "proposal\n")
        proposal = self.commit()
        self.git(self.seed, "checkout", "-q", "main")
        self.git(self.seed, "merge", "-q", "--no-edit", "proposal")
        merge = self.git(self.seed, "rev-parse", "HEAD")
        workflow = yaml.safe_load(WORKFLOW.with_name("canonical-governance.yml").read_text())
        script = next(s["run"] for s in workflow["jobs"]["governance"]["steps"]
                      if s.get("id") == "diff")
        output = self.root / "range"
        for key, value in {"event_name": "pull_request", "event.pull_request.base.sha": self.base,
                           "event.pull_request.head.sha": proposal, "sha": merge}.items():
            script = script.replace("${{ github." + key + " }}", value)
        subprocess.run(["bash", "-c", script], cwd=self.seed, check=True,
                       env={**os.environ, "GITHUB_OUTPUT": str(output), "GITHUB_SHA": merge})
        self.assertEqual(output.read_text().strip(), f"range={self.after_history}...{merge}")

    def test_form_checks_are_independent_and_triage_failure_blocks_required_frontend(self):
        governance = yaml.load((ROOT / ".github/workflows/canonical-governance.yml").read_text(),
                               Loader=yaml.BaseLoader)
        for event in ("pull_request", "push"):
            self.assertIn("main", governance["on"][event]["branches"])
            self.assertNotIn("paths-ignore", governance["on"][event])
            self.assertNotIn("paths", governance["on"][event])
        # The form policy tests run inside the governance job's parallel check
        # manifest; that step must stay unconditional and fail-closed.
        form_command = "python3 scripts/release_control/release_promotion_policy_test.py"
        form_policy = next(
            step for step in governance["jobs"]["governance"]["steps"]
            if step.get("run") == form_command
            or (step.get("run", "").startswith("python3 scripts/release_control/run_parallel_checks.py")
                and any(line.strip().partition(" :: ")[2] == form_command
                        for line in step["run"].splitlines())))
        self.assertNotIn("if", form_policy)
        self.assertNotIn("continue-on-error", form_policy)

        frontend = yaml.safe_load(WORKFLOW.read_text())["jobs"]["frontend"]
        self.assertEqual(frontend["name"], "Frontend")
        self.assertIn("triage-helper", frontend["needs"])
        gate = frontend["steps"][0]
        self.assertEqual(gate["if"], "${{ !cancelled() }}")
        self.assertEqual(gate["env"], {
            "TRIAGE_REQUIRED": "${{ needs.changes.outputs.triage_helper }}",
            "TRIAGE_RESULT": "${{ needs.triage-helper.result }}",
        })
        for required, result, expected in (
            ("true", "success", 0), ("false", "skipped", 0), ("true", "failure", 1),
            ("true", "cancelled", 1), ("true", "skipped", 1), ("true", "", 1),
            ("", "skipped", 1), ("false", "failure", 1),
        ):
            with self.subTest(required=required, result=result):
                verdict = subprocess.run(["bash", "-c", gate["run"]],
                                         env={**os.environ, "TRIAGE_REQUIRED": required,
                                              "TRIAGE_RESULT": result},
                                         capture_output=True, text=True, timeout=5)
                self.assertEqual(verdict.returncode, expected, verdict.stdout + verdict.stderr)

    def test_absent_or_invalid_base_cannot_become_a_fetch_option_or_skip_tests(self):
        self.checkout()
        for base in ("", "0" * 40, "--upload-pack=unexpected", self.base + "\n"):
            with self.subTest(base=base):
                result = self.run_prepare(base)
                self.assertIn("No comparison base", result.stdout)
        for base in ("", "0" * 40):
            self.assertEqual(self.classify(base), ALL_CHECKS)

    def test_failed_fetch_retains_full_checks_without_widening_refs(self):
        self.checkout()
        self.git(self.repo, "remote", "set-url", "origin", str(self.root / "absent"))
        result = self.run_prepare(self.base)
        self.assertIn("::warning::Comparison base fetch failed", result.stdout)
        self.assertEqual(self.classify(self.base), ALL_CHECKS)

    def test_bounded_fetch_timeout_retains_full_checks(self):
        self.checkout()
        commands = self.root / "commands"
        commands.mkdir()
        timeout = commands / "timeout"
        # Check production's exact deadline argv, then shorten only this inert
        # timeout fixture. Actual Git and both workflow scalars remain in use.
        timeout.write_text('#!/bin/bash\nset -eu\n'
                           'test "$1" = --kill-after=5s\ntest "$2" = 60s\nshift 2\n'
                           f'exec {shutil.which("timeout")} --kill-after=0.1s 0.2s "$@"\n')
        timeout.chmod(0o700)
        git = commands / "git"
        git.write_text('#!/bin/bash\n'
                       'if [ "${3:-}" = fetch ]; then sleep 5; exit 0; fi\n'
                       f'exec {shutil.which("git")} "$@"\n')
        git.chmod(0o700)
        result = self.run_prepare(self.base, {"PATH": str(commands) + ":" + os.environ["PATH"]})
        self.assertIn("::warning::Comparison base fetch failed", result.stdout)
        self.assertEqual(self.classify(self.base), ALL_CHECKS)


class E2EScopeComparisonCheckoutTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.seed = self.root / "seed"
        self.seed.mkdir()
        self.git(self.seed, "init", "-q", "-b", "main")
        self.git(self.seed, "config", "user.email", "fixture@example.invalid")
        self.git(self.seed, "config", "user.name", "CI fixture")
        for name in ("ci_browser_proof_only.py", "ci_docs_only.py"):
            dest = self.seed / "scripts" / name
            dest.parent.mkdir(exist_ok=True)
            shutil.copyfile(ROOT / "scripts" / name, dest)
        self.write("docs/FAQ.md", "initial\n")
        self.write("frontend-modern/public/docs/FAQ.md", "initial\n")
        self.base = self.commit()
        self.git(self.seed, "branch", "unrelated", self.base)
        self.git(self.seed, "tag", "unrelated-tag", self.base)
        for number in range(8):
            self.write("docs/FAQ.md", f"history {number}\n")
            self.write("frontend-modern/public/docs/FAQ.md", f"history {number}\n")
            self.commit()
        workflow = yaml.safe_load((ROOT / ".github/workflows/test-e2e.yml").read_text())
        self.job = workflow["jobs"]["scope"]
        self.prepare = next(step for step in self.job["steps"]
                            if step.get("name") == "Fetch exact comparison base")
        self.diff = next(step for step in self.job["steps"] if step.get("id") == "diff")

    def git(self, cwd, *args):
        result = subprocess.run(["git", *args], cwd=cwd, text=True,
                                capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, f"git {args}: {result.stdout}{result.stderr}")
        return result.stdout.strip()

    def write(self, name, content):
        path = self.seed / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)

    def commit(self):
        self.git(self.seed, "add", ".")
        self.git(self.seed, "commit", "-qm", "fixture")
        return self.git(self.seed, "rev-parse", "HEAD")

    def checkout(self):
        self.repo = self.root / "checkout"
        self.git(self.root, "clone", "-q", "--depth=1", "--single-branch", "--no-tags",
                 self.seed.as_uri(), str(self.repo))
        self.head = self.git(self.repo, "rev-parse", "HEAD")
        self.assertEqual(self.git(self.repo, "rev-list", "--count", "HEAD"), "1")

    def run_prepare(self, base):
        result = subprocess.run(["bash", "-c", self.prepare["run"]], cwd=self.repo,
                                env={**os.environ, "COMPARISON_BASE": base},
                                capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result

    def classify(self, base, event="pull_request", branch="main"):
        output = self.root / "e2e_outputs"
        output.write_text("")
        result = subprocess.run(["bash", "-c", self.diff["run"]], cwd=self.repo,
                                env={**os.environ, "GITHUB_OUTPUT": str(output),
                                     "DIFF_BASE": base, "DIFF_HEAD": self.head,
                                     "EVENT_NAME": event, "GOVERNANCE_TARGET_BRANCH": branch},
                                capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return dict(line.split("=", 1) for line in output.read_text().splitlines() if "=" in line)

    def test_e2e_scope_uses_shallow_exact_base_fetch_and_fails_open_when_unavailable(self):
        checkout = next(step for step in self.job["steps"] if "uses" in step)
        self.assertEqual(checkout["with"]["fetch-depth"], 1)
        self.assertIs(checkout["with"]["persist-credentials"], False)
        self.checkout()
        self.run_prepare(self.base)
        self.assertEqual(self.git(self.repo, "tag", "--list"), "")
        self.assertNotIn("unrelated", self.git(self.repo, "branch", "-a"))
        self.assertEqual(self.classify(self.base), {"proof_only": "false", "docs_only": "true"})

        # Failed fetch leaves base absent and retains full E2E checks.
        self.checkout_absent = self.root / "checkout_absent"
        self.git(self.root, "clone", "-q", "--depth=1", "--single-branch", "--no-tags",
                 self.seed.as_uri(), str(self.checkout_absent))
        self.repo = self.checkout_absent
        self.head = self.git(self.repo, "rev-parse", "HEAD")
        self.git(self.repo, "remote", "set-url", "origin", str(self.root / "absent"))
        result = self.run_prepare(self.base)
        self.assertIn("::warning::Comparison base fetch failed", result.stdout)
        self.assertEqual(self.classify(self.base), {"proof_only": "false", "docs_only": "false"})


if __name__ == "__main__":
    unittest.main()
