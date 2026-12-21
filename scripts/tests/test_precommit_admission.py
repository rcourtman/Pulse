#!/usr/bin/env python3
"""Run the real hook with synthetic index input and recording tool doubles.

These controls establish hook admission and failure propagation, not a secret
scanner, browser, linter or governance verdict. No repository is created and
no host hook, Git configuration or enforcement is changed.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
HOOK = ROOT / ".husky/pre-commit"
BASH = shutil.which("bash")
# Well beyond a pipe's capacity, with the only match before the neutral tail.
TAIL = [f"z-fixture/path-{i:05d}.txt" for i in range(16000)]


class PrecommitAdmissionTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="pulse-hook-admission-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.calls = self.root / "calls.jsonl"
        self.names = self.root / "names.txt"
        self.patch = self.root / "patch.txt"
        self.names.write_text("README.md\n")
        self.patch.write_text("+ordinary synthetic content\n")
        self.hook = self.root / "pre-commit"
        shutil.copyfile(HOOK, self.hook)
        # A closed PATH makes scanner-present and fallback cases independent
        # of whatever happens to be installed on the developer/CI host.
        for tool in ("grep", "awk", "dirname", "sed", "sort", "xargs"):
            target = shutil.which(tool)
            self.assertIsNotNone(target, tool)
            (self.bin / tool).symlink_to(target)
        self.env = {
            **os.environ,
            "PATH": str(self.bin),
            "HOOK_FIXTURE_CALLS": str(self.calls),
            "HOOK_FIXTURE_NAMES": str(self.names),
            "HOOK_FIXTURE_PATCH": str(self.patch),
        }
        # Do not inherit local hook overrides from the caller.
        for key in ("HOOK_FIXTURE_FAIL", "HOOK_FIXTURE_REFUSE", "HOOK_FIXTURE_HEAVY",
                    "HOOK_FIXTURE_GIT_FAIL", "GOLANGCI_LINT_GOTOOLCHAIN",
                    "PULSE_HOOK_GO_TEST_TIMEOUT"):
            self.env.pop(key, None)
        # A startup file named here runs inside the hook's bash and can put
        # real tools (or a workstation's tool wrappers, which rewrite
        # arguments) back in front of the closed PATH.
        for key in ("BASH_ENV", "ENV"):
            self.env.pop(key, None)
        self.tool("git", """
args = sys.argv[1:]
if args == ['config', '--get', 'pulse.heavyHooks']:
    # Unset is exit 1 with no output, exactly as git reports it.
    value = os.environ.get('HOOK_FIXTURE_HEAVY')
    if value is None:
        raise SystemExit(1)
    print(value)
    raise SystemExit(0)
kind = 'names' if args == ['diff', '--cached', '--name-only'] else 'patch'
if args not in (['diff', '--cached', '--name-only'], ['diff', '--cached']):
    raise SystemExit(64)
if os.environ.get('HOOK_FIXTURE_GIT_FAIL') == kind:
    raise SystemExit(31)
path = os.environ['HOOK_FIXTURE_NAMES' if kind == 'names' else 'HOOK_FIXTURE_PATCH']
sys.stdout.buffer.write(Path(path).read_bytes())
if os.environ.get('HOOK_FIXTURE_GIT_FAIL') == 'partial-' + kind:
    raise SystemExit(31)
""")
        for name in ("gitleaks", "python3", "go", "npm"):
            self.recording_tool(name)

    def tool(self, name, body):
        target = self.bin / name
        target.write_text(f"#!{sys.executable}\nimport json, os, sys\nfrom pathlib import Path\n" + body)
        target.chmod(0o700)
        return target

    def recording_tool(self, name):
        return self.tool(name, r"""
with Path(os.environ['HOOK_FIXTURE_CALLS']).open('a') as output:
    output.write(json.dumps([Path(sys.argv[0]).name, *sys.argv[1:]]) + '\n')
selector = ' '.join([Path(sys.argv[0]).name, *sys.argv[1:]])
# 75 is a workload gate refusing to start the tool, not the tool failing.
if os.environ.get('HOOK_FIXTURE_REFUSE') == selector:
    raise SystemExit(75)
raise SystemExit(23 if os.environ.get('HOOK_FIXTURE_FAIL') == selector else 0)
""")

    def staged(self, match=None, *, position=0):
        paths = list(TAIL)
        if match is not None:
            paths.insert(position, match)
        self.names.write_text("\n".join(paths) + "\n")

    def observed(self):
        return [json.loads(line) for line in self.calls.read_text().splitlines()] if self.calls.exists() else []

    def run_hook(self, *, fail=None, git_fail=None, refuse=None, heavy=None):
        env = {**self.env}
        if fail:
            env['HOOK_FIXTURE_FAIL'] = fail
        if refuse:
            env['HOOK_FIXTURE_REFUSE'] = refuse
        if heavy is not None:
            env['HOOK_FIXTURE_HEAVY'] = heavy
        if git_fail:
            env['HOOK_FIXTURE_GIT_FAIL'] = git_fail
        return subprocess.run([BASH, str(self.hook)], cwd=self.root, env=env,
                              capture_output=True, text=True, timeout=20)

    def test_every_restricted_file_blocks_before_scanner_or_other_checks(self):
        for name in ('active_subs.json', 'charges.json', 'customers.json', 'subscriptions.json'):
            with self.subTest(name=name):
                self.staged(name)
                result = self.run_hook()
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn('BLOCKED: restricted file pattern matched:', result.stdout)
                self.assertEqual(self.observed(), [])

    def test_sensitive_extension_at_either_end_blocks_before_scanner(self):
        for position in (0, len(TAIL)):
            with self.subTest(position=position):
                self.staged('fixture.pem', position=position)
                result = self.run_hook()
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn('BLOCKED: sensitive file type', result.stdout)
                self.assertEqual(self.observed(), [])

    def test_docs_match_runs_mirror_and_preserves_its_failure(self):
        self.staged('docs/fixture.md')
        result = self.run_hook(fail='python3 scripts/check_docs_mirror.py --staged')
        self.assertEqual(result.returncode, 23, result.stdout + result.stderr)
        self.assertIn(['python3', 'scripts/check_docs_mirror.py', '--staged'], self.observed())
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_governance_match_runs_guard_and_preserves_its_failure(self):
        status = self.root / 'docs/release-control/v6/internal/status.json'
        status.parent.mkdir(parents=True)
        status.write_text('{}')
        self.staged('internal/api/fixture.go')
        result = self.run_hook(fail='python3 scripts/release_control/governance_stage_guard.py')
        self.assertEqual(result.returncode, 23, result.stdout + result.stderr)
        self.assertIn(['python3', 'scripts/release_control/governance_stage_guard.py'], self.observed())
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_frontend_match_runs_lint_and_preserves_its_failure(self):
        frontend = self.root / 'frontend-modern'
        frontend.mkdir()
        (frontend / 'package.json').write_text('{}')
        self.staged('frontend-modern/src/fixture.ts')
        result = self.run_hook(fail='npm run lint')
        self.assertEqual(result.returncode, 23, result.stdout + result.stderr)
        self.assertIn(['npm', 'run', 'lint'], self.observed())
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_go_match_runs_lint_and_preserves_its_failure(self):
        self.recording_tool('golangci-lint')
        source = self.root / 'internal/api/fixture.go'
        source.parent.mkdir(parents=True)
        source.write_text('package api\n')
        (self.root / 'go.mod').write_text('module fixture\n\ngo 1.26.10\n')
        self.staged('internal/api/fixture.go')
        self.env['GOLANGCI_LINT_GOTOOLCHAIN'] = 'go1.26.10'
        result = self.run_hook(fail='golangci-lint run --concurrency 2 --timeout 20m --new-from-rev=HEAD ./internal/api')
        self.assertEqual(result.returncode, 23, result.stdout + result.stderr)
        self.assertTrue(any(call[0] == 'golangci-lint' for call in self.observed()))
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_large_nonmatching_list_does_not_invent_checks(self):
        (self.root / 'frontend-modern').mkdir()
        (self.root / 'frontend-modern/package.json').write_text('{}')
        self.recording_tool('golangci-lint')
        self.staged()
        result = self.run_hook()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(any(call[0] in ('npm', 'golangci-lint', 'go') for call in self.observed()))
        self.assertIn(['python3', 'scripts/release_control/browser_verification_guard.py'], self.observed())
        self.assertIn('Pre-commit checks passed!', result.stdout)

    def test_index_read_failure_is_not_a_clean_or_nonmatching_index(self):
        self.staged('active_subs.json')
        for mode in ('names', 'partial-names'):
            with self.subTest(mode=mode):
                result = self.run_hook(git_fail=mode)
                self.assertEqual(result.returncode, 31, result.stdout + result.stderr)
                self.assertEqual(self.observed(), [])
                self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_scanner_rejection_stays_gating_before_other_checks(self):
        result = self.run_hook(fail='gitleaks protect --staged --config .gitleaks.toml --no-banner')
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn('BLOCKED: gitleaks detected secrets', result.stdout)
        self.assertEqual(len(self.observed()), 1)
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def fallback(self, text):
        (self.bin / 'gitleaks').unlink()
        self.patch.write_text(text)
        return self.run_hook()

    def test_large_fallback_stripe_match_cannot_disappear_on_pipe_close(self):
        result = self.fallback('+cus_synthetic_fixture\n' + '+ordinary fixture line\n' * 50000)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn('WARNING: Potential Stripe identifiers', result.stdout)
        self.assertEqual(self.observed(), [])

    def test_large_fallback_key_match_cannot_disappear_on_pipe_close(self):
        marker = '-----BEGIN ' + 'OPENSSH PRIVATE ' + 'KEY-----'
        result = self.fallback('+' + marker + '\n' + '+ordinary fixture line\n' * 50000)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn('BLOCKED: Likely secret detected', result.stdout)
        self.assertEqual(self.observed(), [])

    def test_fallback_empty_filtered_patch_is_a_valid_no_match(self):
        for patch in ('', '-deleted content\n', '+fixture_test.go\n', '+.husky/pre-commit\n'):
            with self.subTest(patch=patch):
                if not (self.bin / 'gitleaks').exists():
                    self.recording_tool('gitleaks')
                result = self.fallback(patch)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn('Pre-commit checks passed!', result.stdout)

    def test_fallback_patch_read_failure_stays_gating(self):
        (self.bin / 'gitleaks').unlink()
        for mode in ('patch', 'partial-patch'):
            with self.subTest(mode=mode):
                result = self.run_hook(git_fail=mode)
                self.assertEqual(result.returncode, 31, result.stdout + result.stderr)
                self.assertEqual(self.observed(), [])
                self.assertNotIn('Pre-commit checks passed!', result.stdout)

    GO_TEST = 'go test ./internal/repoctl -count=1 -timeout 30m'
    FORMATTER = 'python3 scripts/release_control/format_staged_frontend.py'

    def governance_tree(self):
        status = self.root / 'docs/release-control/v6/internal/status.json'
        status.parent.mkdir(parents=True)
        status.write_text('{}')
        self.staged('internal/api/fixture.go')

    def frontend_tree(self):
        frontend = self.root / 'frontend-modern'
        frontend.mkdir()
        (frontend / 'package.json').write_text('{}')
        self.staged('frontend-modern/src/fixture.ts')

    def go_lint_tree(self):
        self.recording_tool('golangci-lint')
        source = self.root / 'internal/api/fixture.go'
        source.parent.mkdir(parents=True)
        source.write_text('package api\n')
        (self.root / 'go.mod').write_text('module fixture\n\ngo 1.26.10\n')
        self.staged('internal/api/fixture.go')
        self.env['GOLANGCI_LINT_GOTOOLCHAIN'] = 'go1.26.10'

    def test_deferred_governance_commit_runs_cheap_guards_and_names_what_it_left_out(self):
        self.governance_tree()
        result = self.run_hook(heavy='defer')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        observed = self.observed()
        for cheap in ('governance_stage_guard.py', 'staged_commit_shape_guard.py',
                      'canonical_completion_guard.py', 'browser_verification_guard.py'):
            self.assertIn(['python3', f'scripts/release_control/{cheap}'], observed)
        for audit in ('control_plane_audit.py', 'status_audit.py', 'registry_audit.py', 'contract_audit.py'):
            self.assertIn(['python3', f'scripts/release_control/{audit}', '--check', '--staged'], observed)
        self.assertFalse(any(call[0] == 'go' for call in observed))
        self.assertFalse(any('readiness_assertion_guard.py' in ' '.join(call) for call in observed))
        self.assertFalse(any(call[-1].endswith('_test.py') or call[-1] == '-' for call in observed))
        self.assertIn('DEFERRED: pulse.heavyHooks=defer', result.stdout)
        for name in ('governance guardrail tests', 'readiness assertion proofs',
                     'release-control helper unit tests'):
            self.assertIn(name, result.stdout)
        self.assertIn("enforced by: required CI job 'governance'", result.stdout)
        self.assertIn('Heavy checks deferred as listed above.', result.stdout)
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_deferred_frontend_lint_is_named_with_its_required_job(self):
        self.frontend_tree()
        result = self.run_hook(heavy='defer')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(any(call[0] == 'npm' for call in self.observed()))
        self.assertIn('frontend lint (npm run lint)', result.stdout)
        self.assertIn("enforced by: required CI job 'Frontend'", result.stdout)
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_deferred_go_lint_is_named_with_its_required_job(self):
        self.go_lint_tree()
        result = self.run_hook(heavy='defer')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(any(call[0] == 'golangci-lint' for call in self.observed()))
        self.assertIn('golangci-lint on the staged Go packages\n'
                      "      enforced by: required CI job 'governance'", result.stdout)
        self.assertNotIn('Pre-commit checks passed!', result.stdout)

    def test_every_deferrable_check_names_a_ci_job_that_runs_it(self):
        # A deferral that names no enforcement, or one CI does not perform,
        # would let a check disappear. Every label must be a real job, and the
        # governance job must run the lint this hook can defer.
        hook = (ROOT / '.husky/pre-commit').read_text()
        labels = re.findall(r'heavy_runs "[^"]+" "\$(\w+)"', hook)
        self.assertEqual(len(labels), 5)
        self.assertEqual(set(labels), {'CI_GOVERNANCE', 'CI_FRONTEND'})
        governance = (ROOT / '.github/workflows/canonical-governance.yml').read_text()
        self.assertIn('bash scripts/lint-changed-go.sh "$LINT_BASE"', governance)

    def test_defer_with_nothing_heavy_to_run_reports_a_plain_pass(self):
        self.staged()
        result = self.run_hook(heavy='defer')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn('DEFERRED', result.stdout)
        self.assertIn('Pre-commit checks passed!', result.stdout)

    def test_explicit_run_matches_the_unset_default(self):
        self.frontend_tree()
        for heavy in (None, 'run'):
            with self.subTest(heavy=heavy):
                result = self.run_hook(heavy=heavy, fail='npm run lint')
                self.assertEqual(result.returncode, 23, result.stdout + result.stderr)

    def test_unknown_heavy_mode_blocks_before_any_check(self):
        self.governance_tree()
        result = self.run_hook(heavy='skip')
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("BLOCKED: pulse.heavyHooks is 'skip'", result.stderr)
        self.assertEqual(self.observed(), [])

    def test_refused_heavy_check_stops_the_commit_and_is_not_reported_as_passed(self):
        self.governance_tree()
        result = self.run_hook(refuse=self.GO_TEST)
        self.assertEqual(result.returncode, 75, result.stdout + result.stderr)
        self.assertIn('STOPPED (exit 75)', result.stderr)
        self.assertIn('governance guardrail tests (go test ./internal/repoctl)', result.stderr)
        self.assertIn("It is also enforced by: required CI job 'governance'", result.stderr)
        self.assertIn('no commit was created', result.stderr)
        self.assertNotIn('Pre-commit checks passed', result.stdout)
        self.assertNotIn('DEFERRED', result.stdout)
        # Nothing after the refused check ran.
        self.assertEqual(self.observed()[-1], self.GO_TEST.split())

    def test_refused_cheap_formatter_stops_the_commit_even_when_heavy_checks_are_deferred(self):
        self.frontend_tree()
        for heavy in (None, 'defer'):
            with self.subTest(heavy=heavy):
                self.calls.unlink(missing_ok=True)
                result = self.run_hook(heavy=heavy, refuse=self.FORMATTER)
                self.assertEqual(result.returncode, 75, result.stdout + result.stderr)
                self.assertIn('STOPPED (exit 75)', result.stderr)
                self.assertIn('staged frontend formatting (Prettier)', result.stderr)
                self.assertIn('it is never deferred', result.stderr)
                self.assertNotIn('Pre-commit', result.stdout)
                self.assertEqual(self.observed()[-1], self.FORMATTER.split())

    def test_an_ordinary_failure_is_not_described_as_a_refusal(self):
        self.governance_tree()
        result = self.run_hook(fail=self.GO_TEST)
        self.assertEqual(result.returncode, 23, result.stdout + result.stderr)
        self.assertNotIn('STOPPED', result.stderr)


class TrackedHookStubsTest(unittest.TestCase):
    """Git runs hooks from `.husky/_` (core.hooksPath, set by Husky).

    Husky generates that directory per checkout, so a linked worktree used to
    have none and ran no hooks at all, silently. The runtime file and the stub
    for each hook Pulse defines are therefore tracked.
    """

    HOOKS = ("pre-commit", "commit-msg", "prepare-commit-msg", "pre-push")

    def test_every_defined_hook_has_a_tracked_executable_stub(self):
        if shutil.which("git") is None or not (ROOT / ".git").exists():
            self.skipTest("not a git checkout")
        listed = subprocess.run(["git", "-C", str(ROOT), "ls-files", "-s", "--", ".husky"],
                                check=True, capture_output=True, text=True).stdout
        modes = {line.split("\t", 1)[1]: line.split()[0] for line in listed.splitlines()}
        self.assertEqual(modes.get(".husky/_/h"), "100644")
        for name in self.HOOKS:
            with self.subTest(hook=name):
                self.assertIn(f".husky/{name}", modes)
                self.assertEqual(modes.get(f".husky/_/{name}"), "100755")
                self.assertEqual((ROOT / ".husky/_" / name).read_text(),
                                 '#!/usr/bin/env sh\n. "$(dirname "$0")/h"')
        # A hook file added without its stub would never run in a worktree.
        defined = {path.split("/")[1] for path in modes if path.count("/") == 1}
        self.assertEqual(defined, set(self.HOOKS))

    def test_runtime_starts_the_hook_beside_the_stub_directory(self):
        runtime = (ROOT / ".husky/_/h").read_text()
        self.assertIn('s=$(dirname "$(dirname "$0")")/$n', runtime)
        self.assertIn('sh -e "$s" "$@"', runtime)

    def test_pre_commit_hands_over_to_bash_before_using_bash_options(self):
        hook = HOOK.read_text()
        self.assertLess(hook.index('exec bash "$0" "$@"'), hook.index("set -euo pipefail"))


if __name__ == '__main__':
    unittest.main()
