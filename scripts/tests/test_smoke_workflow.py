#!/usr/bin/env python3
"""Every smoke suite remains required when CI runs two isolated inventories."""

from __future__ import annotations

import fnmatch
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import tempfile
import unittest

import yaml

from test_frontend_real_embed import recipe as real_embed_recipe
from test_public_docs_workflow import job_body, step_body, workflow_fixture_environment


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/build-and-test.yml"
SMOKE_STEP = "Require every script smoke shard"
BACKEND_STEP = "Require same-run real-embed backend proof"
REQUIRED_NAME = "Script smoke tests & backend build"


def smoke_suites() -> list[str]:
    return sorted(path.name for path in (ROOT / "scripts/tests").iterdir()
                  if path.is_file() and (fnmatch.fnmatch(path.name, "test-*.sh")
                                         or fnmatch.fnmatch(path.name, "test_*.py")))


def smoke_command(source: str, shard: int) -> str:
    body = step_body(job_body(source, "script-smoke"), "Script smoke tests")
    commands = re.findall(r"^        run: (.+)$", body, re.MULTILINE)
    if len(commands) != 1:
        raise AssertionError("expected one literal smoke-shard command")
    return commands[0].replace("${{ matrix.shard }}", str(shard))


class SmokeWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.source = WORKFLOW.read_text(encoding="utf-8")
        self.jobs = yaml.safe_load(self.source)["jobs"]

    def run_verdict(self, step_name: str, **results: str):
        step = next(step for step in self.jobs["scripts-and-build"]["steps"]
                    if step["name"] == step_name)
        env = dict(os.environ)
        for name in ("SMOKE_RESULT", "BACKEND_RESULT"):
            env.pop(name, None)
        env.update(results)
        return subprocess.run(
            ["bash", "-e", "-u", "-o", "pipefail", "-c", step["run"]],
            env=env, text=True, capture_output=True, timeout=5,
        )

    def test_two_isolated_complete_shards_keep_source_setup_and_deadlines(self):
        smoke = job_body(self.source, "script-smoke")
        for required in (
            "    needs: changes\n", "    if: needs.changes.outputs.code == 'true'\n",
            "    runs-on: ubuntu-24.04\n", "    timeout-minutes: 30\n",
            "      fail-fast: false\n", "        shard: [0, 1]\n",
            "          persist-credentials: false\n", "          fetch-depth: 0\n",
            "          go-version-file: go.mod\n", "          cache: true\n",
            "      - name: Provide frontend embed stub\n",
        ):
            self.assertIn(required, smoke)
        self.assertNotRegex(smoke, r"(?m)^\s*(?:include|exclude):")
        # Only the optional Go stdlib cache transport/seeding steps may carry
        # continue-on-error or step-level skip conditions; checkout, Go setup,
        # embed stub, smoke execution, and receipt upload stay unconditional.
        optional_stdlib_steps = {
            "Restore Go stdlib cache for script smoke fixtures",
            "Warm Go stdlib cache for script smoke fixtures",
            "Save Go stdlib cache for script smoke fixtures",
            "Seed Go build cache with stdlib objects",
        }
        smoke_job = self.jobs["script-smoke"]
        self.assertEqual(smoke_job["if"], "needs.changes.outputs.code == 'true'")
        self.assertNotIn("continue-on-error", smoke_job)
        for step in smoke_job["steps"]:
            name = step["name"]
            if name in optional_stdlib_steps:
                self.assertTrue(step.get("continue-on-error"), name)
            else:
                self.assertNotIn("continue-on-error", step, name)
                if name == "Retain script smoke observations":
                    self.assertEqual(step.get("if"), "always()")
                else:
                    self.assertNotIn("if", step, name)
        self.assertNotIn("continue-on-error:", job_body(self.source, "scripts-and-build"))
        self.assertIn("permissions:\n  contents: read\n", self.source)
        for shard in range(2):
            self.assertEqual(shlex.split(smoke_command(self.source, shard)),
                             ["scripts/tests/run.sh", "--smoke-shard", str(shard)])

    def test_stdlib_cache_is_version_bound_source_free_and_optional(self):
        steps = {step["name"]: step for step in self.jobs["script-smoke"]["steps"]}
        setup = steps["Set up Go"]
        self.assertEqual(setup["id"], "go-setup")
        restore = steps["Restore Go stdlib cache for script smoke fixtures"]
        self.assertEqual(restore["id"], "stdlib-cache")
        self.assertEqual(
            restore["uses"],
            "actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9",
        )
        self.assertEqual(restore["with"], {
            "path": "${{ runner.temp }}/go-stdlib-gocache",
            "key": (
                "script-smoke-go-stdlib-v1-${{ runner.os }}-${{ runner.arch }}"
                "-ubuntu24-${{ steps.go-setup.outputs.go-version }}"
            ),
        })
        warm = steps["Warm Go stdlib cache for script smoke fixtures"]
        self.assertEqual(warm["if"], "steps.stdlib-cache.outputs.cache-hit != 'true'")
        self.assertIn("GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local", warm["run"])
        self.assertIn('work_dir="$(mktemp -d)"', warm["run"])
        save = steps["Save Go stdlib cache for script smoke fixtures"]
        self.assertEqual(
            save["if"],
            "steps.stdlib-cache.outputs.cache-hit != 'true' && matrix.shard == 0",
        )
        self.assertEqual(
            save["uses"],
            "actions/cache/save@55cc8345863c7cc4c66a329aec7e433d2d1c52a9",
        )
        self.assertEqual(save["with"], {
            "path": "${{ runner.temp }}/go-stdlib-gocache",
            "key": "${{ steps.stdlib-cache.outputs.cache-primary-key }}",
        })
        seed = steps["Seed Go build cache with stdlib objects"]
        self.assertIn('cp -rn "$stdlib_cache"/. "$go_cache"/', seed["run"])

    def test_returned_suite_observations_are_bound_and_retained_after_failure(self):
        smoke = self.jobs['script-smoke']
        execute = next(step for step in smoke['steps'] if step['name'] == 'Script smoke tests')
        upload = next(step for step in smoke['steps']
                      if step['name'] == 'Retain script smoke observations')
        destination = '${{ runner.temp }}/script-smoke-${{ matrix.shard }}-${{ github.run_attempt }}.json'
        self.assertEqual(execute['env'], {'PULSE_GO_STDLIB_GOCACHE': '${{ runner.temp }}/go-stdlib-gocache',
                                         'PULSE_SCRIPT_TEST_RECEIPT': destination,
                                         'PULSE_SCRIPT_TEST_SOURCE_SHA': '${{ github.sha }}'})
        self.assertEqual(upload['if'], 'always()')
        self.assertEqual(upload['with'], {
            'name': 'script-smoke-${{ matrix.shard }}-${{ github.run_attempt }}',
            'path': destination, 'if-no-files-found': 'warn', 'retention-days': 7})
        self.assertTrue(upload['uses'].startswith('actions/upload-artifact@'))
        self.assertNotIn('continue-on-error', upload)

    def test_existing_required_check_is_fail_closed(self):
        build = job_body(self.source, "scripts-and-build")
        self.assertIn("    needs: [changes, script-smoke, frontend-checks]\n", build)
        self.assertIn("    if: ${{ !cancelled() && needs.changes.outputs.code == 'true' }}\n", build)
        self.assertEqual(self.source.count(f"    name: {REQUIRED_NAME}\n"), 1)
        self.assertIn("          SMOKE_RESULT: ${{ needs.script-smoke.result }}\n", build)
        self.assertIn("          BACKEND_RESULT: ${{ needs.frontend-checks.result }}\n", build)
        states = ("success", "failure", "cancelled", "skipped", "", "unknown", None)
        for step, variable, error in (
            (SMOKE_STEP, "SMOKE_RESULT", "Script smoke shards did not all pass"),
            (BACKEND_STEP, "BACKEND_RESULT", "This run's real-embed backend proof did not pass"),
        ):
            for state in states:
                with self.subTest(step=step, result=state):
                    result = self.run_verdict(step, **({variable: state} if state is not None else {}))
                    self.assertEqual(result.returncode, 0 if state == "success" else 1,
                                     result.stdout + result.stderr)
                    if state != "success":
                        self.assertIn(f"::error::{error} (result: {state or 'unavailable'})",
                                      result.stdout)

    def test_successful_smoke_with_skipped_embed_names_only_the_missing_proof(self):
        # An over-budget frontend build can skip real-embed validation even
        # when both smoke shards pass. The failed step must not name smoke.
        results = {"SMOKE_RESULT": "success", "BACKEND_RESULT": "skipped"}
        outcomes = {step: self.run_verdict(step, **results) for step in (SMOKE_STEP, BACKEND_STEP)}
        self.assertEqual([step for step, result in outcomes.items() if result.returncode],
                         [BACKEND_STEP])
        self.assertIn("Every script smoke shard passed.", outcomes[SMOKE_STEP].stdout)
        self.assertIn("Frontend backend and runtime", outcomes[BACKEND_STEP].stdout)

    def test_verdict_reuses_required_same_run_real_embed_build_without_another_compiler(self):
        jobs = self.jobs
        verdict = jobs["scripts-and-build"]
        self.assertEqual(verdict["runs-on"], "ubuntu-24.04")
        self.assertEqual(verdict["timeout-minutes"], 5)
        self.assertEqual(verdict["needs"], ["changes", "script-smoke", "frontend-checks"])
        self.assertEqual(verdict["if"], "${{ !cancelled() && needs.changes.outputs.code == 'true' }}")
        self.assertNotIn("continue-on-error", verdict)
        self.assertEqual([step["name"] for step in verdict["steps"]], [SMOKE_STEP, BACKEND_STEP])
        smoke_step, backend_step = verdict["steps"]
        self.assertEqual(smoke_step["env"], {"SMOKE_RESULT": "${{ needs.script-smoke.result }}"})
        self.assertEqual(backend_step["env"], {"BACKEND_RESULT": "${{ needs.frontend-checks.result }}"})
        self.assertNotIn("if", smoke_step)
        # Override implicit success(): an active run reports both independent
        # failures, but it does not carry on after workflow cancellation.
        self.assertEqual(backend_step["if"], "${{ !cancelled() }}")
        for step in (smoke_step, backend_step):
            self.assertNotIn("continue-on-error", step)
            self.assertNotIn("uses", step)
            self.assertNotRegex(step["run"], r"\b(?:go|npm|git)\b")

        # The reused producer is in this same workflow/DAG, not a cached status
        # or an unrelated successful job. Check its actual production-asset
        # transfer, declared compiler, readonly build/vet recipe and ordering.
        real_embed_recipe(self.source)
        backend = jobs["frontend-checks"]
        self.assertEqual(backend["if"], "${{ !cancelled() && needs.changes.outputs.code == 'true' && needs.frontend-build.outputs.runtime_admitted == 'true' }}")
        self.assertNotIn("continue-on-error", backend)
        go_runtime = {"Check current-source unattended recovery on native systemd",
                      "Check ordinary notification policy and restart"}
        required = {"Verify backend with real frontend embed"} | go_runtime
        found = {step["name"] for step in backend["steps"] if step["name"] in required}
        self.assertEqual(found, required)
        for step in backend["steps"]:
            if step["name"] in required:
                if step["name"] in go_runtime:
                    self.assertEqual(step.get("if"), "needs.changes.outputs.component_only != 'true'")
                else:
                    self.assertNotIn("if", step)
                self.assertNotIn("continue-on-error", step)

    def run_adapters(self, shard: int, failing: str = ""):
        """Run actual workflow/runner commands on every source-selected name.

        Only this fixture replaces suites with exit adapters; the full real
        suites run separately in the source-proof VM.
        """
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            tests = root / "scripts/tests"
            tests.mkdir(parents=True)
            shutil.copyfile(ROOT / "scripts/tests/run.sh", tests / "run.sh")
            shutil.copyfile(ROOT / "scripts/run-script-tests.py", root / "scripts/run-script-tests.py")
            shutil.copyfile(ROOT / "scripts/select-smoke-test-shard.py",
                            root / "scripts/select-smoke-test-shard.py")
            hints = root / ".github/scripts/smoke-test-seconds.txt"
            hints.parent.mkdir(parents=True)
            shutil.copyfile(ROOT / ".github/scripts/smoke-test-seconds.txt", hints)
            for name in smoke_suites():
                status = 7 if name == failing else 0
                if name.endswith(".sh"):
                    code = f'#!/bin/bash\nprintf "%s\\n" {shlex.quote(name)} >> "$CALLS"\nexit {status}\n'
                else:
                    code = ("import os\n"
                            f"with open(os.environ['CALLS'], 'a', encoding='utf-8') as log: log.write({name!r} + '\\n')\n"
                            f"raise SystemExit({status})\n")
                (tests / name).write_text(code, encoding="utf-8")
                (tests / name).chmod(0o700)
            calls = root / "calls"
            # Bash is the hosted step's interpreter; execute the runner itself.
            (tests / "run.sh").chmod(0o700)
            result = subprocess.run(
                ["bash", "-e", "-o", "pipefail", "-c", smoke_command(self.source, shard)],
                cwd=root, env=workflow_fixture_environment(root, calls), text=True,
                capture_output=True, timeout=15,
            )
            return result, calls.read_text().splitlines() if calls.exists() else []

    def test_actual_workflow_commands_cover_every_current_suite_once(self):
        suites = smoke_suites()
        self.assertIn("test_smoke_workflow.py", suites)
        self.assertIn("test_performance_troubleshooting_docs.py", suites)
        self.assertTrue(any(name.endswith(".sh") for name in suites))
        seen = []
        for shard in range(2):
            result, calls = self.run_adapters(shard)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertTrue(calls)
            self.assertEqual(len(calls), len(set(calls)))
            self.assertIn(f"Summary: {len(calls)}/{len(calls)} passed", result.stdout)
            seen.extend(calls)
        self.assertEqual(sorted(seen), suites)
        self.assertEqual(len(seen), len(set(seen)))

    def test_failure_in_either_shard_keeps_remaining_suites_and_required_gate(self):
        for shard in range(2):
            # Observe the actual source-bound selection, not the old filename
            # parity. The failing adapter must not hide any later selected suite.
            selected, names = self.run_adapters(shard)
            self.assertEqual(selected.returncode, 0, selected.stdout + selected.stderr)
            self.assertTrue(names)
            expected_names = sorted(names)
            result, calls = self.run_adapters(shard, expected_names[0])
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertEqual(sorted(calls), expected_names)
            self.assertIn(f"Summary: {len(expected_names)-1}/{len(expected_names)} passed", result.stdout)
            gate = self.run_verdict(SMOKE_STEP, SMOKE_RESULT="failure")
            self.assertNotEqual(gate.returncode, 0)


if __name__ == "__main__":
    unittest.main()
