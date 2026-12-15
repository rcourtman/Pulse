#!/usr/bin/env python3
"""Verify fail-closed parallel unittest execution for direct script suites."""

from __future__ import annotations

from pathlib import Path
import subprocess
import sys
import tempfile
import textwrap
import unittest


ROOT = Path(__file__).resolve().parents[2]
TESTS_DIR = ROOT / "scripts" / "tests"


class ParallelUnittestSupportTest(unittest.TestCase):
    def run_fixture(self, body: str, *cli_args: str) -> subprocess.CompletedProcess[str]:
        with tempfile.TemporaryDirectory(prefix="pulse-parallel-ut-") as directory:
            script = Path(directory) / "fixture_suite.py"
            header = textwrap.dedent(
                f"""\
                import os
                import sys
                import time
                import unittest
                from unittest import mock

                sys.path.insert(0, {str(TESTS_DIR)!r})
                from parallel_unittest_support import main_or_exit
                """
            )
            footer = textwrap.dedent(
                """\
                if __name__ == "__main__":
                    main_or_exit(__name__, max_workers=4)
                """
            )
            script.write_text(
                header + "\n" + textwrap.dedent(body) + "\n" + footer,
                encoding="utf-8",
            )
            return subprocess.run(
                [sys.executable, str(script), *cli_args],
                capture_output=True,
                text=True,
                timeout=30,
                check=False,
            )

    def test_passing_suite_runs_all_tests_in_isolated_processes(self):
        result = self.run_fixture(
            """
            GLOBAL_STATE = "original"

            class IsolatedTests(unittest.TestCase):
                def test_one_mutates_env_and_global(self):
                    os.environ["PULSE_PARALLEL_FIXTURE"] = "one"
                    with mock.patch(__name__ + ".GLOBAL_STATE", "patched-one"):
                        time.sleep(0.05)
                        self.assertEqual(GLOBAL_STATE, "patched-one")
                        self.assertEqual(os.environ["PULSE_PARALLEL_FIXTURE"], "one")

                def test_two_sees_clean_env_and_global(self):
                    time.sleep(0.05)
                    self.assertNotIn("PULSE_PARALLEL_FIXTURE", os.environ)
                    self.assertEqual(GLOBAL_STATE, "original")

                def test_three_passes_with_subtests(self):
                    for value in (1, 2, 3):
                        with self.subTest(value=value):
                            self.assertGreater(value, 0)
            """
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Ran 3 tests in ", result.stderr)
        self.assertIn("\nOK\n", result.stderr)

    def test_failure_error_and_subtest_failure_all_fail_closed(self):
        result = self.run_fixture(
            """
            class FailingTests(unittest.TestCase):
                def test_pass(self):
                    self.assertTrue(True)

                def test_fail(self):
                    self.assertEqual(1, 2)

                def test_error(self):
                    raise ValueError("boom")

                def test_subtest_fail(self):
                    with self.subTest(case="bad"):
                        self.assertEqual("a", "b")
            """
        )
        self.assertNotEqual(result.returncode, 0, result.stderr)
        self.assertIn("Ran 4 tests in ", result.stderr)
        self.assertIn("FAIL: test_fail", result.stderr)
        self.assertIn("FAIL: test_subtest_fail", result.stderr)
        self.assertIn("ERROR: test_error", result.stderr)
        self.assertIn("FAILED (failures=2, errors=1)", result.stderr)

    def test_unexpected_success_fails_closed(self):
        result = self.run_fixture(
            """
            class UnexpectedSuccessTest(unittest.TestCase):
                @unittest.expectedFailure
                def test_surprising_pass(self):
                    self.assertTrue(True)
            """
        )
        self.assertNotEqual(result.returncode, 0, result.stderr)
        self.assertIn("UNEXPECTED SUCCESS: test_surprising_pass", result.stderr)
        self.assertIn("FAILED (unexpected successes=1)", result.stderr)

    def test_worker_process_crash_fails_closed(self):
        result = self.run_fixture(
            """
            class CrashingTests(unittest.TestCase):
                def test_pass(self):
                    self.assertTrue(True)

                def test_hard_exit(self):
                    os._exit(2)
            """
        )
        self.assertNotEqual(result.returncode, 0, result.stderr)
        self.assertIn("FAILED (", result.stderr)
        self.assertNotIn("\nOK\n", result.stderr)

    def test_explicit_cli_arguments_delegate_to_unittest_main(self):
        result = self.run_fixture(
            """
            class Alpha(unittest.TestCase):
                def test_alpha(self):
                    self.assertTrue(True)

            class Beta(unittest.TestCase):
                def test_beta(self):
                    self.fail("must not run when Alpha is selected")
            """,
            "-v",
            "Alpha",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("test_alpha (__main__.Alpha.test_alpha) ... ok", result.stderr)
        self.assertIn("Ran 1 test in ", result.stderr)


if __name__ == "__main__":
    unittest.main()
