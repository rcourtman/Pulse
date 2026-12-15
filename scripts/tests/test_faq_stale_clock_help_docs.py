#!/usr/bin/env python3
"""Verify FAQ Help documents server-anchored staleness and relative-time clocks."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/FAQ.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/FAQ.md"
RELATIVE_TIME_CLOCK_PATH = (
    REPO_ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
)
PROXMOX_BACKUPS_TABLE_PATH = (
    REPO_ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
)
CEPH_DRAWER_MODEL_PATH = (
    REPO_ROOT / "frontend-modern/src/features/proxmox/proxmoxCephClusterDrawerModel.ts"
)
VMWARE_PAGE_MODEL_PATH = (
    REPO_ROOT / "frontend-modern/src/features/vmware/vmwarePageModel.ts"
)
STALE_SOURCE_SUMMARY_PATH = (
    REPO_ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
)


class FaqStaleClockHelpDocsTest(unittest.TestCase):
    def test_faq_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/FAQ.md must match docs/FAQ.md",
        )

    def test_faq_documents_server_anchored_staleness_clocks(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "**Server-anchored staleness and relative-time clocks:**",
            "relative ages, staleness banners, and running `vzdump` checks anchor to live Pulse server wall time rather than raw workstation browser time.",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps",
            "2.5 s engage / 1.5 s release deadband so synced browsers stay at 0 ms offset",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring.",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_runtime_staleness_and_backup_helpers_anchor_to_server_clock(self) -> None:
        clock_src = RELATIVE_TIME_CLOCK_PATH.read_text(encoding="utf-8")
        backups_src = PROXMOX_BACKUPS_TABLE_PATH.read_text(encoding="utf-8")
        ceph_src = CEPH_DRAWER_MODEL_PATH.read_text(encoding="utf-8")
        vmware_src = VMWARE_PAGE_MODEL_PATH.read_text(encoding="utf-8")
        summary_src = STALE_SOURCE_SUMMARY_PATH.read_text(encoding="utf-8")

        self.assertIn("export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;", clock_src)
        self.assertIn("export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;", clock_src)
        self.assertIn("useServerClockOffsetMs", backups_src)
        self.assertIn("return getServerNow();", backups_src)
        self.assertIn(
            "import { getServerNow } from '@/utils/relativeTimeClock';", ceph_src
        )
        self.assertIn("nowMs = getServerNow()", ceph_src)
        self.assertIn(
            "import { getServerNow } from '@/utils/relativeTimeClock';", vmware_src
        )
        self.assertIn("nowMs = getServerNow()", vmware_src)
        self.assertIn(
            "import { getServerNow } from '@/utils/relativeTimeClock';", summary_src
        )
        self.assertIn("nowMs = getServerNow()", summary_src)


if __name__ == "__main__":
    unittest.main()
