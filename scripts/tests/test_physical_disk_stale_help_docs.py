import pathlib
import unittest


ROOT = pathlib.Path(__file__).resolve().parents[2]


def normalized_text(rel_path: str) -> str:
    return " ".join((ROOT / rel_path).read_text(encoding="utf-8").split())


class PhysicalDiskStaleHelpDocsTest(unittest.TestCase):
    def test_help_mirrors_match_canonical_docs(self) -> None:
        for name in ("UNIFIED_AGENT.md", "ZFS_MONITORING.md"):
            canonical = (ROOT / "docs" / name).read_bytes()
            mirror = (ROOT / "frontend-modern/public/docs" / name).read_bytes()
            self.assertEqual(mirror, canonical, f"{name} Help mirror drifted from docs/{name}")

    def test_unified_agent_documents_backend_health_disk_staleness_and_availability_exclusion(self) -> None:
        text = normalized_text("docs/UNIFIED_AGENT.md")
        for phrase in (
            "backend health reports stale disk telemetry",
            "switch clear disks from **Healthy** or **Online** to amber **Stale**",
            "An availability-only probe stall does not mark physical disks stale while their primary agent or Proxmox telemetry source remains online",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_zfs_monitoring_documents_backend_health_disk_staleness_and_availability_exclusion(self) -> None:
        text = normalized_text("docs/ZFS_MONITORING.md")
        for phrase in (
            "When a linked physical disk's host agent or Proxmox source goes stale, pool member details keep its retained temperature muted as a last-known reading without triggering live **Running Hot**, and clear the stale cue automatically once live reporting resumes.",
            "The same stale qualification applies when backend health reports stale disk telemetry, while an availability-only probe stall does not mark a linked physical disk stale as long as its primary agent or Proxmox telemetry source remains online.",
            "While the pool itself is still current, its drawer also names those disks in one **Disk data** row under **Worth checking**",
            "hovering a stale member disk adds the same **Stale data:** reason. A stale pool leaves that row out, because its **State** reason already covers every disk.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)


if __name__ == "__main__":
    unittest.main()
