"""Check which Security Scan jobs each trigger starts.

Dependency advisory scans run daily so a new Go or npm advisory against an
unchanged main is reported the day it is published, not first by a release
build. Release continuity keeps its six-hour lock watch and weekly full
verification, and the daily trigger adds no release or container reads.
"""

from pathlib import Path
from types import SimpleNamespace
import re
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/security-scan.yml"

SIX_HOUR = "17 */6 * * *"
DAILY = "45 4 * * *"
WEEKLY = "30 5 * * 1"


def evaluate(expression: str, event_name: str, schedule=None, display_title=None) -> bool:
    """Evaluate the small GitHub expression subset this workflow uses."""
    body = expression.strip()
    if body.startswith("${{") and body.endswith("}}"):
        body = body[3:-2]
    # Translate only the operators present; refuse anything else.
    allowed = re.compile(r"^[\w\s.'*/,()!=&|-]+$")
    if not allowed.match(body):
        raise AssertionError(f"unsupported expression: {expression}")
    body = body.replace("&&", " and ").replace("||", " or ")
    body = re.sub(r"!(?!=)", " not ", body)
    github = SimpleNamespace(
        event_name=event_name,
        event=SimpleNamespace(
            schedule=schedule,
            workflow_run=SimpleNamespace(display_title=display_title),
        ),
    )
    return bool(eval(body, {"__builtins__": {}}, {
        "github": github,
        "contains": lambda haystack, needle: needle in (haystack or ""),
    }))


class SecurityScanScheduleTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.workflow = yaml.safe_load(WORKFLOW.read_text())
        # PyYAML reads the bare "on" key as boolean True.
        cls.triggers = cls.workflow.get("on", cls.workflow.get(True))
        cls.jobs = cls.workflow["jobs"]

    def started(self, **trigger):
        return {
            name for name, job in self.jobs.items()
            if evaluate(job.get("if", "${{ true }}"), **trigger)
        }

    def test_schedules_are_the_lock_watch_daily_advisories_and_weekly_full_run(self):
        self.assertEqual(
            [entry["cron"] for entry in self.triggers["schedule"]],
            [SIX_HOUR, DAILY, WEEKLY],
        )

    def test_daily_schedule_runs_only_dependency_advisory_scans(self):
        self.assertEqual(
            self.started(event_name="schedule", schedule=DAILY),
            {"govulncheck", "npm-audit"},
        )

    def test_six_hour_schedule_runs_only_the_release_lock_watch(self):
        self.assertEqual(
            self.started(event_name="schedule", schedule=SIX_HOUR),
            {"release-continuity"},
        )

    def test_weekly_schedule_and_manual_dispatch_run_everything(self):
        everything = set(self.jobs)
        self.assertEqual(
            everything,
            {"release-continuity", "container-lifecycle", "govulncheck", "npm-audit"},
        )
        self.assertEqual(self.started(event_name="schedule", schedule=WEEKLY), everything)
        self.assertEqual(self.started(event_name="workflow_dispatch"), everything)

    def test_convergence_read_back_follows_only_stable_releases(self):
        self.assertEqual(
            self.started(event_name="workflow_run", display_title="Release Convergence v6.11.0"),
            {"release-continuity"},
        )
        self.assertEqual(
            self.started(event_name="workflow_run", display_title="Release Convergence v6.11.0-rc.2"),
            set(),
        )

    def test_scans_cover_go_modules_and_fail_on_findings(self):
        govulncheck = self.jobs["govulncheck"]
        self.assertEqual(
            set(govulncheck["strategy"]["matrix"]["directory"]),
            {".", "tests/integration/mock-github-server"},
        )
        steps = {step["name"]: step for step in govulncheck["steps"]}
        self.assertEqual(steps["Set up Go"]["with"]["go-version-file"], "go.mod")
        scan = steps["Scan Go module for reachable vulnerabilities"]
        self.assertEqual(scan["run"], "govulncheck ./...")
        self.assertNotIn("continue-on-error", scan)

    def test_evaluator_rejects_unsupported_expressions(self):
        with self.assertRaises(AssertionError):
            evaluate("${{ fromJSON('[]') }}", event_name="schedule")


if __name__ == "__main__":
    unittest.main()
