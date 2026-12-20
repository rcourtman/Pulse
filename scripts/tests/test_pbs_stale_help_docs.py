#!/usr/bin/env python3
"""Verify PBS Help documents server-anchored backup-age and staleness clocks."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/PBS.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/PBS.md"
FORMAT_PATH = REPO_ROOT / "frontend-modern/src/utils/format.ts"
STALE_AGE_PATH = REPO_ROOT / "frontend-modern/src/features/storageBackups/storageStaleAge.ts"
RESOURCE_STALENESS_PATH = (
    REPO_ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
)
STALE_SUMMARY_PATH = (
    REPO_ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
)


class PBSStaleHelpDocsTest(unittest.TestCase):
    def test_pbs_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/PBS.md must match docs/PBS.md",
        )

    def test_pbs_documents_server_anchored_staleness_and_backup_ages(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "Server-anchored relative and staleness ages:",
            "Backup-age shields, `PBS data stale · <age>`, `PBS collection failed · <age>`, `Last backup reading:` banner ages, and storage refresh ages anchor to live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_runtime_backup_and_storage_staleness_helpers_use_server_clock(self) -> None:
        format_src = FORMAT_PATH.read_text(encoding="utf-8")
        stale_age_src = STALE_AGE_PATH.read_text(encoding="utf-8")
        resource_staleness_src = RESOURCE_STALENESS_PATH.read_text(encoding="utf-8")
        stale_summary_src = STALE_SUMMARY_PATH.read_text(encoding="utf-8")

        self.assertIn("now: number | Date = getServerNow()", format_src)
        self.assertIn("nowMs = getServerNow()", stale_age_src)
        self.assertIn("import { getServerNow } from '@/utils/relativeTimeClock'", resource_staleness_src)
        self.assertIn("now = getServerNow()", stale_summary_src)

    def test_pbs_doc_covers_disabled_backup_collection_cues(self) -> None:
        doc = DOC_PATH.read_text(encoding="utf-8")
        recovery = (REPO_ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        section = " ".join(
            doc.split("### PBS status and jobs work, but no backups are listed\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )

        self.assertIn("### Partial reads, unread sources and undated entries", recovery)
        for phrase in (
            "**Backup polling is turned off.**",
            "**Open General settings**",
            "(Backup snapshots off)",
            "(Datastore monitoring off)",
            "**Open Infrastructure settings**",
            "`· Polling off` or `· Collection off`",
            "**Backup polling off**",
            "**Backup snapshots off**",
            "**Datastore monitoring off**",
            "**Polling off**",
            "**Snapshots off**",
            "**Collection off**",
            "**Backup collection** row in expanded datastore details",
            "RECOVERY.md#partial-reads-unread-sources-and-undated-entries",
        ):
            with self.subTest(doc="PBS.md", phrase=phrase):
                self.assertIn(phrase, section)


if __name__ == "__main__":
    unittest.main()
