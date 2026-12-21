#!/usr/bin/env python3
"""Verify ZFS Monitoring Help documents server-anchored storage staleness clocks."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/ZFS_MONITORING.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/ZFS_MONITORING.md"
STORAGE_STALE_AGE_PATH = (
    REPO_ROOT / "frontend-modern/src/features/storageBackups/storageStaleAge.ts"
)
STALE_SOURCE_SUMMARY_PATH = (
    REPO_ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
)
RELATIVE_TIME_CLOCK_PATH = (
    REPO_ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
)


class ZfsStaleClockHelpDocsTest(unittest.TestCase):
    def test_zfs_monitoring_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/ZFS_MONITORING.md must match docs/ZFS_MONITORING.md",
        )

    def test_zfs_monitoring_documents_server_anchored_staleness_clocks(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "Storage pool and member-disk silence ages, refresh notices (`Last successful refresh ...`), and stale-source banner ages anchor to live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps",
            "2.5 s engage / 1.5 s release deadband so synced browsers stay at 0 ms offset",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring.",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_runtime_storage_staleness_helpers_anchor_to_server_clock(self) -> None:
        storage_src = STORAGE_STALE_AGE_PATH.read_text(encoding="utf-8")
        summary_src = STALE_SOURCE_SUMMARY_PATH.read_text(encoding="utf-8")
        clock_src = RELATIVE_TIME_CLOCK_PATH.read_text(encoding="utf-8")

        self.assertIn(
            "import { getServerNow } from '@/utils/relativeTimeClock';", storage_src
        )
        self.assertIn("nowMs = getServerNow()", storage_src)
        self.assertIn(
            "import { getServerNow } from '@/utils/relativeTimeClock';", summary_src
        )
        self.assertIn("nowMs = getServerNow()", summary_src)
        self.assertIn("export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;", clock_src)
        self.assertIn("export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;", clock_src)


if __name__ == "__main__":
    unittest.main()
