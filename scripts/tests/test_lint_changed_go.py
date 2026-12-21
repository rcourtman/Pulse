#!/usr/bin/env python3
"""The changed-lines Go lint must select what a change touched and never pass a failed run.

scripts/lint-changed-go.sh is how the required governance job enforces the
golangci-lint check that the commit hook can defer. These tests run the real
script in a scratch repository with a recording stand-in for the linter.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts/lint-changed-go.sh"
WORKFLOW = ROOT / ".github/workflows/canonical-governance.yml"
HOOK = ROOT / ".husky/pre-commit"

LINTER_STUB = """#!/usr/bin/env bash
printf '%s\\n' "$(printf '{"cwd": "%s", "toolchain": "%s", "args": "%s"}' "$PWD" "${GOTOOLCHAIN:-}" "$*")" >> "$LINT_FIXTURE_LOG"
case "$PWD" in
    */"${LINT_FIXTURE_FAIL_IN:-no-such-directory}") exit "${LINT_FIXTURE_FAIL_STATUS:-1}" ;;
esac
exit 0
"""


class LintChangedGoTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        base = Path(self.temp.name).resolve()
        self.repo = base / "repo"
        self.bin = base / "bin"
        self.log = base / "linter.log"
        self.repo.mkdir()
        self.bin.mkdir()
        self.git("init", "-q", "-b", "main")
        self.write("go.mod", "module example.test/root\n\ngo 1.26.0\n\ntoolchain go1.26.11\n")
        self.write("internal/alpha/alpha.go", "package alpha\n")
        self.write("internal/beta/beta.go", "package beta\n")
        self.write("internal/gone/gone.go", "package gone\n")
        self.write("internal/alpha/testdata/fixture.go", "package fixture\n")
        self.write("tests/nested/go.mod", "module example.test/nested\n\ngo 1.26.0\n")
        self.write("tests/nested/server/main.go", "package main\n")
        self.write("docs/guide.md", "guide\n")
        self.base = self.commit("base")

    def git(self, *args):
        return subprocess.run(
            ["git", "-c", "user.name=Lint Fixture", "-c", "user.email=lint@example.test",
             "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", *args],
            cwd=self.repo, check=True, text=True, capture_output=True,
        ).stdout.strip()

    def write(self, relative, content):
        path = self.repo / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)

    def commit(self, message):
        self.git("add", "--all")
        self.git("commit", "-q", "-m", message)
        return self.git("rev-parse", "HEAD")

    def install_linter(self):
        stub = self.bin / "golangci-lint"
        stub.write_text(LINTER_STUB)
        stub.chmod(0o755)

    def run_script(self, *args, **extra_env):
        env = {key: value for key, value in os.environ.items()
               if key not in {"BASH_ENV", "ENV", "GOTOOLCHAIN", "GOLANGCI_LINT_GOTOOLCHAIN",
                              "GOLANGCI_LINT_TIMEOUT", "GOLANGCI_LINT_CONCURRENCY"}}
        # A closed PATH: the stand-in linter if installed, then the system
        # tools. A developer's real golangci-lint must never be reached.
        env["PATH"] = f"{self.bin}:/usr/bin:/bin"
        env["LINT_FIXTURE_LOG"] = str(self.log)
        env.update(extra_env)
        return subprocess.run(["bash", str(SCRIPT), *args], cwd=self.repo, env=env,
                              text=True, capture_output=True)

    def calls(self):
        if not self.log.exists():
            return []
        return [json.loads(line) for line in self.log.read_text().splitlines()]

    def change_everything(self):
        self.write("internal/alpha/alpha.go", "package alpha\n\nvar A = 1\n")
        self.write("internal/beta/extra.go", "package beta\n")
        self.write("internal/alpha/testdata/fixture.go", "package fixture\n\nvar F = 1\n")
        self.write("tests/nested/server/main.go", "package main\n\nfunc main() {}\n")
        self.write("docs/guide.md", "guide, revised\n")
        (self.repo / "internal/gone/gone.go").unlink()
        return self.commit("change")

    def test_list_groups_changed_packages_by_module_and_skips_what_go_ignores(self):
        self.change_everything()
        result = self.run_script("--list", self.base)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines(), [
            ".\t./internal/alpha ./internal/beta",
            "tests/nested\t./...",
        ])
        self.assertEqual(self.calls(), [])

    def test_list_is_empty_when_no_go_file_changed_and_needs_no_linter(self):
        self.write("docs/guide.md", "guide, revised\n")
        self.commit("docs only")
        result = self.run_script("--list", self.base)
        self.assertEqual((result.returncode, result.stdout), (0, ""), result.stderr)

    def test_a_change_that_only_deletes_go_files_selects_nothing(self):
        (self.repo / "internal/gone/gone.go").unlink()
        self.commit("remove package")
        result = self.run_script("--list", self.base)
        self.assertEqual((result.returncode, result.stdout), (0, ""), result.stderr)
        self.install_linter()
        result = self.run_script(self.base)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("nothing to lint", result.stdout)
        self.assertEqual(self.calls(), [])

    def test_lint_reports_only_lines_new_since_the_base_with_the_pinned_toolchain(self):
        self.change_everything()
        self.install_linter()
        result = self.run_script(self.base)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("no new findings", result.stdout)
        root, nested = self.calls()
        self.assertEqual(root["cwd"], str(self.repo))
        self.assertEqual(root["args"],
                         f"run --timeout 12m --new-from-rev={self.base} ./internal/alpha ./internal/beta")
        self.assertEqual(nested["cwd"], str(self.repo / "tests/nested"))
        self.assertEqual(nested["args"], f"run --timeout 12m --new-from-rev={self.base} ./...")
        self.assertEqual({root["toolchain"], nested["toolchain"]}, {"go1.26.11"})

    def test_findings_fail_with_exit_one_and_every_module_is_still_linted(self):
        self.change_everything()
        self.install_linter()
        result = self.run_script(self.base, LINT_FIXTURE_FAIL_IN="repo")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertNotIn("no new findings", result.stdout)
        self.assertEqual(len(self.calls()), 2)

    def test_a_linter_run_that_fails_any_other_way_is_never_reported_as_clean(self):
        self.change_everything()
        self.install_linter()
        for status in ("3", "7", "137"):
            with self.subTest(status=status):
                result = self.run_script(self.base, LINT_FIXTURE_FAIL_IN="nested",
                                         LINT_FIXTURE_FAIL_STATUS=status)
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                self.assertNotIn("no new findings", result.stdout)

    def test_a_missing_linter_is_an_error_when_go_packages_changed(self):
        self.change_everything()
        result = self.run_script(self.base)
        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
        self.assertIn("golangci-lint is not on PATH", result.stderr)

    def test_an_unavailable_base_revision_is_an_error_not_an_empty_selection(self):
        self.change_everything()
        self.install_linter()
        for arguments in (("--list", "0" * 40), ("0" * 40,)):
            with self.subTest(arguments=arguments):
                result = self.run_script(*arguments)
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                self.assertIn("is not available in this checkout", result.stderr)
        self.assertEqual(self.calls(), [])

    def test_missing_or_surplus_arguments_are_usage_errors(self):
        for arguments in ((), ("--list",), (self.base, "extra"), ("",)):
            with self.subTest(arguments=arguments):
                self.assertEqual(self.run_script(*arguments).returncode, 2)


class GovernanceWorkflowLintContractTest(unittest.TestCase):
    """The required governance job must run the lint, unconditionally fail on it, and pin the linter."""

    def setUp(self):
        source = WORKFLOW.read_text()
        self.steps = {}
        for block in re.split(r"(?m)^      - name: ", source.split("\n    steps:\n", 1)[1])[1:]:
            name, _, body = block.partition("\n")
            self.steps[name] = body

    def test_lint_step_runs_the_script_against_the_selected_base_and_cannot_be_tolerated(self):
        lint = self.steps["Lint Go lines changed by this pull request"]
        self.assertIn("        if: steps.go-lint.outputs.needed == 'true'\n", lint)
        self.assertIn('          bash scripts/lint-changed-go.sh "$LINT_BASE"\n', lint)
        self.assertIn("          LINT_BASE: ${{ steps.go-lint.outputs.base }}\n", lint)
        self.assertNotIn("continue-on-error", lint)
        self.assertNotIn("|| true", lint)

    def test_selection_runs_for_every_pull_request_and_measures_against_the_merge_base(self):
        select = self.steps["Select Go packages changed by this pull request"]
        self.assertNotRegex(select, r"(?m)^        if:")
        self.assertNotIn("continue-on-error", select)
        self.assertIn("set -euo pipefail", select)
        self.assertIn('base="$(git rev-parse --verify ' + "'HEAD^1^{commit}'" + ')"', select)
        self.assertIn('targets="$(bash scripts/lint-changed-go.sh --list "$base")"', select)
        self.assertIn('echo "needed=true" >> "$GITHUB_OUTPUT"', select)

    def test_linter_is_one_pinned_version_built_here_and_only_its_cache_is_optional(self):
        build = self.steps["Build pinned golangci-lint"]
        self.assertNotIn("continue-on-error", build)
        versions = set(re.findall(r"golangci-lint(?:@|-)(v\d+\.\d+\.\d+)", WORKFLOW.read_text()))
        self.assertEqual(versions, {"v1.64.8"})
        self.assertIn("go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.64.8", build)
        for name in ("Restore pinned golangci-lint", "Save pinned golangci-lint"):
            self.assertIn("        continue-on-error: true\n", self.steps[name])
            self.assertRegex(self.steps[name], r"uses: actions/cache/(restore|save)@[0-9a-f]{40} ")

    def test_hook_and_script_share_the_changed_lines_rule_and_toolchain_pin(self):
        hook, script = HOOK.read_text(), SCRIPT.read_text()
        self.assertIn("scripts/lint-changed-go.sh", hook)
        self.assertIn(".husky/pre-commit", script)
        pin = re.search(r"awk '\$1 == \"toolchain\".*?' go\.mod", script)
        self.assertIsNotNone(pin)
        self.assertIn(pin.group(0), hook)
        for source in (hook, script):
            self.assertIn("--new-from-rev=", source)


if __name__ == "__main__":
    unittest.main()
