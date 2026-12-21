#!/usr/bin/env python3
"""Exercise the copied recipe's group deadline with real GNU timeout.

The fixture first requires the exact documented invocation, then uses a
shorter timer with the same signal and command. No user-facing timeout,
collection or assertion is skipped; a synthetic reader must actually start.
"""
from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor
import subprocess
import threading
import time
import unittest
from unittest import mock

import test_performance_troubleshooting_docs as recipe_fixture


DEADLINE_CASES = (("systemd", "systemctl", False),
                  ("docker", "docker", False),
                  ("docker", "docker", True))


class PerformanceDeadlineDocsTest(recipe_fixture.PerformanceRecipeFixture, unittest.TestCase):
    def test_real_deadlines_stop_all_owned_readers(self):
        def exercise_case(case):
            deployment, name, ignore_term = case
            settings = {"HANG_TOOL": name}
            if ignore_term:
                settings["IGNORE_TERM"] = "1"
            started = time.monotonic()
            result, _ = self.exercise(deployment, short_deadline=True, **settings)
            return result, time.monotonic() - started

        # These three wait-bound controls share no fixture, environment or
        # process group: exercise() owns a private directory and run_owned()
        # starts a new session for each. Overlap only these fixed cases, not
        # unittest's process-global mock controls or arbitrary smoke suites.
        # Observe every future on the main test thread, including after a
        # failed/exceptional case; leaving the executor drains all its work.
        with ThreadPoolExecutor(max_workers=3) as pool:
            pending = [(case, pool.submit(exercise_case, case)) for case in DEADLINE_CASES]
            for case, future in pending:
                with self.subTest(deployment=case[0], ignore_term=case[2]):
                    result, elapsed = future.result()
                    self.assert_unavailable(result)
                    self.assertEqual(result.returncode, 137)
                    self.assertLess(elapsed, 10)

    def test_fixture_refuses_a_different_published_duration(self):
        copied = recipe_fixture.recipes()["systemd"].replace("KILL 80s", "KILL 81s", 1)
        with self.assertRaisesRegex(AssertionError, "exact documented timeout"):
            self.exercise("systemd", copied=copied, short_deadline=True, HANG_TOOL="systemctl")

    def test_fixture_requires_a_hung_reader(self):
        with self.assertRaisesRegex(AssertionError, "did not exercise a live reader"):
            self.exercise("docker", short_deadline=True, HANG_TOOL="not-a-tool")

    def test_deadline_controls_overlap_and_keep_every_case_gating(self):
        # A barrier is causal proof of three live workers, not a fragile
        # elapsed-time speed assertion. Each selected bad result must fail
        # its own subtest while every other case is still observed.
        for failed_case in (None, *DEADLINE_CASES):
            with self.subTest(failed_case=failed_case):
                barrier = threading.Barrier(3)
                calls = []

                def exercise(deployment, **settings):
                    case = (deployment, settings["HANG_TOOL"], settings.get("IGNORE_TERM") == "1")
                    calls.append(case)
                    barrier.wait(timeout=2)
                    status = 0 if case == failed_case else 137
                    return subprocess.CompletedProcess([], status, "", "unavailable"), []

                control = type(self)("test_real_deadlines_stop_all_owned_readers")
                result = unittest.TestResult()
                with mock.patch.object(control, "exercise", side_effect=exercise):
                    control.run(result)
                self.assertEqual(sorted(calls), sorted(DEADLINE_CASES))
                self.assertEqual(result.errors, [])
                self.assertEqual(len(result.failures), int(failed_case is not None))
                if failed_case is not None:
                    self.assertIn(f"deployment={failed_case[0]!r}", result.failures[0][0].id())
                    self.assertIn(f"ignore_term={failed_case[2]!r}", result.failures[0][0].id())

    def test_deadline_control_exceptions_do_not_lose_other_results(self):
        barrier = threading.Barrier(3)
        completed = []

        def exercise(deployment, **settings):
            case = (deployment, settings["HANG_TOOL"], settings.get("IGNORE_TERM") == "1")
            barrier.wait(timeout=2)
            if case == DEADLINE_CASES[0]:
                raise RuntimeError("synthetic owned-reader observation failure")
            completed.append(case)
            # Both later cases fail too: merely submitting them or draining
            # their commands is not enough; their verdicts must be collected.
            return subprocess.CompletedProcess([], 0, "", "unavailable"), []

        control = type(self)("test_real_deadlines_stop_all_owned_readers")
        result = unittest.TestResult()
        with mock.patch.object(control, "exercise", side_effect=exercise):
            control.run(result)
        self.assertEqual(sorted(completed), sorted(DEADLINE_CASES[1:]))
        self.assertEqual(len(result.errors), 1)
        self.assertIn("synthetic owned-reader observation failure", result.errors[0][1])
        self.assertEqual(len(result.failures), 2)


if __name__ == "__main__":
    unittest.main()
