#!/usr/bin/env python3
"""Keep Patrol Help aligned with host filesystem pressure verdicts in Inbox and Run History.

Static source/document checks only: no live Patrol run, model call, or alert operation is performed.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/AI.md"
MIRROR = ROOT / "frontend-modern/public/docs/AI.md"
HOST_FS_GO = ROOT / "internal/ai/patrol_host_filesystems.go"
PATROL_RUN_GO = ROOT / "internal/ai/patrol_run.go"
CONTROL_TS = ROOT / "frontend-modern/src/features/patrol/patrolControlPresentation.ts"
WORKBENCH_TSX = ROOT / "frontend-modern/src/features/patrol/PatrolAttentionWorkbench.tsx"
RUN_ENTRY_TSX = ROOT / "frontend-modern/src/components/patrol/RunHistoryEntry.tsx"
RUN_PRES_TS = ROOT / "frontend-modern/src/utils/patrolRunPresentation.ts"


def plain(text: str) -> str:
    return " ".join(text.replace("**", "").replace("`", "").split())


class PatrolFilesystemVerdictHelpDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.doc = DOC.read_text(encoding="utf-8")
        self.guide = plain(self.doc)
        self.host_fs_go = HOST_FS_GO.read_text(encoding="utf-8")
        self.patrol_run_go = PATROL_RUN_GO.read_text(encoding="utf-8")
        self.control_ts = CONTROL_TS.read_text(encoding="utf-8")
        self.workbench_tsx = WORKBENCH_TSX.read_text(encoding="utf-8")
        self.run_entry_tsx = RUN_ENTRY_TSX.read_text(encoding="utf-8")
        self.run_pres_ts = RUN_PRES_TS.read_text(encoding="utf-8")

    def test_shipped_guide_matches_source(self) -> None:
        self.assertEqual(DOC.read_bytes(), MIRROR.read_bytes())

    def test_backend_filesystem_observation_contract_matches_help(self) -> None:
        self.assertIn('const patrolRunObservations = "observations"', self.patrol_run_go)
        self.assertIn("p.lastRunStatus != patrolRunObservations", self.patrol_run_go)
        self.assertIn("host.CurrentAgentDisks()", self.host_fs_go)
        self.assertIn("policy.GetHostFilesystemPolicy(owner, disk)", self.host_fs_go)

        for phrase in (
            "status observations",
            "instead of marking it healthy",
            "configured host alert threshold",
            "Stale agent disk readings and mounts outside the check's scope are not used",
            "per-mount filesystem usage (evaluated against host disk alert thresholds)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_inbox_and_run_history_presentation_labels_match_help(self) -> None:
        self.assertIn("input.latestRun?.status === 'observations'", self.control_ts)
        self.assertIn("heading: 'High filesystem usage'", self.control_ts)
        self.assertIn("return 'Latest check';", self.workbench_tsx)
        self.assertIn("run.status === 'observations'", self.run_entry_tsx)
        self.assertIn("High filesystem usage", self.run_entry_tsx)
        self.assertIn("case 'observations':", self.run_pres_ts)
        self.assertIn("normalized === 'observations' ? 'observation' : 'issues found'", self.run_pres_ts)

        for phrase in (
            "observation status badge",
            "High filesystem usage badge in run history",
            "heads with Latest check and shows High filesystem usage",
            "observed mount and usage summary rather than Nothing needs you right now",
            "even while the alert engine waits for another sample",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)


if __name__ == "__main__":
    unittest.main()
