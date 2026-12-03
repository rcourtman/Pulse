#!/usr/bin/env python3
"""Keep Patrol Help aligned with empty-coverage verdicts in Inbox and Run History.

Static source/document checks only: no live Patrol run, model call, or alert operation is performed.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/AI.md"
MIRROR = ROOT / "frontend-modern/public/docs/AI.md"
PATROL_RUN_GO = ROOT / "internal/ai/patrol_run.go"
HISTORY_GO = ROOT / "internal/ai/patrol_history_persistence.go"
CONTROL_TS = ROOT / "frontend-modern/src/features/patrol/patrolControlPresentation.ts"
RUN_PRES_TS = ROOT / "frontend-modern/src/utils/patrolRunPresentation.ts"


def plain(text: str) -> str:
    return " ".join(text.replace("**", "").replace("`", "").split())


class PatrolCoverageHelpDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.doc = DOC.read_text(encoding="utf-8")
        self.guide = plain(self.doc)
        self.patrol_run_go = PATROL_RUN_GO.read_text(encoding="utf-8")
        self.history_go = HISTORY_GO.read_text(encoding="utf-8")
        self.control_ts = CONTROL_TS.read_text(encoding="utf-8")
        self.run_pres_ts = RUN_PRES_TS.read_text(encoding="utf-8")

    def test_shipped_guide_matches_source(self) -> None:
        self.assertEqual(DOC.read_bytes(), MIRROR.read_bytes())

    def test_backend_empty_coverage_contract_matches_help(self) -> None:
        self.assertIn('const patrolRunErrorNoResources = "no_resources"', self.patrol_run_go)
        self.assertIn('const patrolNoResourcesSummary = "No resources checked"', self.patrol_run_go)
        self.assertIn(
            'const patrolNoResourcesDetail = "Patrol could not assess infrastructure health because the check covered no resources."',
            self.patrol_run_go,
        )
        self.assertIn("p.resourcesChecked > 0", self.patrol_run_go)
        self.assertIn("func correctEmptyPatrolVerdict(run *PatrolRunRecord)", self.history_go)
        self.assertIn("correctEmptyPatrolVerdict(&runs[i])", self.history_go)

        for phrase in (
            "covers zero resources",
            "skips provider analysis",
            "error_code no_resources",
            "No resources checked",
            "Patrol could not assess infrastructure health because the check covered no resources.",
            "Patrol status reports unhealthy",
            "Older persisted healthy full runs with zero resources checked are corrected to error (no_resources) on history load",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_inbox_and_run_history_empty_coverage_presentation_matches_help(self) -> None:
        self.assertIn("return normalizeCount(checked) > 0 ? 'ready' : 'uncovered';", self.control_ts)
        self.assertIn("case 'uncovered':", self.control_ts)
        self.assertIn(
            "The last Patrol check recorded no resource coverage. Check your monitored resources.",
            self.control_ts,
        )
        self.assertIn("run.error_code === 'no_resources'", self.run_pres_ts)

        for phrase in (
            "at least one resource checked",
            "recorded no resource coverage",
            "The last Patrol check recorded no resource coverage. Check your monitored resources.",
            "suppresses the provider-retry primary action for no_resources runs",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)


if __name__ == "__main__":
    unittest.main()
