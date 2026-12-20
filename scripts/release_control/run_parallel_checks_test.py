#!/usr/bin/env python3
"""Unit tests for scripts/release_control/run_parallel_checks.py and its workflow wiring."""

from __future__ import annotations

import io
from pathlib import Path
import re
import sys
import tempfile
import textwrap
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "release_control"))

import run_parallel_checks as runner  # noqa: E402


class ParseManifestTest(unittest.TestCase):
    def test_parses_valid_manifest_with_comments_and_blank_lines(self) -> None:
        specs = runner.parse_manifest(
            textwrap.dedent(
                """
                # Comment line
                First check :: python3 -c "print('one')"

                Second check :: echo hello world
                """
            )
        )
        self.assertEqual(
            specs,
            [
                runner.CheckSpec("First check", ("python3", "-c", "print('one')")),
                runner.CheckSpec("Second check", ("echo", "hello", "world")),
            ],
        )

    def test_rejects_empty_malformed_duplicate_and_bad_quote_manifests(self) -> None:
        bad_manifests = [
            "",
            "# only comments\n\n",
            "Missing separator python3 -V",
            " :: python3 -V",
            "Empty command ::   ",
            "Dup :: echo 1\nDup :: echo 2\n",
            "Bad quote :: python3 -c 'unterminated",
        ]
        for bad in bad_manifests:
            with self.subTest(manifest=bad):
                with self.assertRaises(ValueError):
                    runner.parse_manifest(bad)


class RunChecksTest(unittest.TestCase):
    def test_runs_concurrently_and_emits_output_in_declared_order(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            marker_a = Path(tmpdir) / "a.started"
            marker_b = Path(tmpdir) / "b.started"
            script = textwrap.dedent(
                """
                import pathlib, sys, time
                mine = pathlib.Path(sys.argv[1])
                peer = pathlib.Path(sys.argv[2])
                tag = sys.argv[3]
                mine.write_text("started", encoding="utf-8")
                deadline = time.monotonic() + 5.0
                while not peer.exists():
                    if time.monotonic() > deadline:
                        sys.stderr.write(f"{tag} timed out waiting for peer\\n")
                        sys.exit(2)
                    time.sleep(0.01)
                if tag == "first":
                    time.sleep(0.05)
                print(f"output-from-{tag}")
                """
            )
            specs = [
                runner.CheckSpec(
                    "First",
                    (sys.executable, "-c", script, str(marker_a), str(marker_b), "first"),
                ),
                runner.CheckSpec(
                    "Second",
                    (sys.executable, "-c", script, str(marker_b), str(marker_a), "second"),
                ),
            ]
            out = io.StringIO()
            err = io.StringIO()
            rc = runner.run_checks(specs, jobs=2, stdout=out, stderr=err)
            self.assertEqual(rc, 0, msg=err.getvalue())
            self.assertEqual(err.getvalue(), "")
            output = out.getvalue()
            self.assertLess(output.index("output-from-first"), output.index("output-from-second"))
            self.assertIn("::group::PASS First", output)
            self.assertIn("::group::PASS Second", output)
            self.assertIn("Parallel checks: 2/2 passed", output)

    def test_fails_closed_while_completing_and_reporting_all_checks(self) -> None:
        specs = [
            runner.CheckSpec("Passing one", (sys.executable, "-c", "print('ok-1')")),
            runner.CheckSpec(
                "Failing one",
                (sys.executable, "-c", "import sys; print('boom-out'); sys.stderr.write('boom-err\\n'); sys.exit(3)"),
            ),
            runner.CheckSpec("Passing two", (sys.executable, "-c", "print('ok-2')")),
            runner.CheckSpec("Missing binary", ("/nonexistent/pulse-check-binary",)),
        ]
        out = io.StringIO()
        err = io.StringIO()
        rc = runner.run_checks(specs, jobs=2, stdout=out, stderr=err)
        self.assertEqual(rc, 1)
        output = out.getvalue()
        self.assertIn("ok-1", output)
        self.assertIn("boom-out", output)
        self.assertIn("boom-err", output)
        self.assertIn("ok-2", output)
        self.assertIn("::group::FAIL (exit 3) Failing one", output)
        self.assertIn("::group::FAIL (exit 127) Missing binary", output)
        self.assertIn("Parallel checks: 2/4 passed", output)
        self.assertIn("Failing one (exit 3", err.getvalue())
        self.assertIn("Missing binary (exit 127", err.getvalue())


class CanonicalGovernanceWorkflowWiringTest(unittest.TestCase):
    def test_canonical_governance_manifest_is_valid_unconditional_and_complete(self) -> None:
        workflow_path = ROOT / ".github" / "workflows" / "canonical-governance.yml"
        workflow = yaml.safe_load(workflow_path.read_text(encoding="utf-8"))
        steps = {step["name"]: step for step in workflow["jobs"]["governance"]["steps"]}

        self.assertIn("Run canonical mutation registry audits", steps)
        parallel_step = steps["Run governance audits and unit tests"]
        self.assertNotIn("if", parallel_step)
        self.assertNotIn("continue-on-error", parallel_step)

        run_script = parallel_step["run"]
        match = re.search(
            r"python3 scripts/release_control/run_parallel_checks\.py --jobs 4 <<'EOF'\n(.*?)\nEOF",
            run_script,
            re.DOTALL,
        )
        self.assertIsNotNone(match, "parallel governance step must invoke run_parallel_checks.py with a quoted EOF manifest")
        specs = runner.parse_manifest(match.group(1))
        self.assertGreaterEqual(len(specs), 35)

        commands = {" ".join(spec.argv) for spec in specs}
        self.assertIn(
            "python3 scripts/release_control/run_parallel_checks_test.py",
            commands,
        )
        self.assertIn("go test ./internal/repoctl -count=1", commands)

        for spec in specs:
            for token in spec.argv:
                if token.startswith("scripts/release_control/") and token.endswith(".py"):
                    self.assertTrue(
                        (ROOT / token).is_file(),
                        f"manifest check {spec.label!r} references missing script {token}",
                    )


if __name__ == "__main__":
    unittest.main()
