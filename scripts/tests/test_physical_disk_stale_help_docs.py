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
            "An old disk temperature never counts as **Running Hot**.",
            "A failed availability check alone does not make a disk stale.",
            "A pool can be current while one of its disks is not. The pool's details then list those disks in a **Disk data** row under **Worth checking**.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_zfs_and_unified_agent_docs_match_linked_and_agent_disk_poll_failure_source(self) -> None:
        pool_drawer = (
            ROOT / "frontend-modern/src/features/storageBackups/storagePoolDrawerPresentation.ts"
        ).read_text(encoding="utf-8")
        disk_presentation = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "const POLL_FAILED_DETAIL_PREFIX = `${PHYSICAL_DISK_POLL_FAILED}.`;",
            "const GENERIC_POLL_FAILED_DISK_DETAIL = `${PHYSICAL_DISK_POLL_FAILED}. ${GENERIC_STALE_DISK_DETAIL}`;",
            "disk.staleDetail.startsWith(POLL_FAILED_DETAIL_PREFIX)",
        ):
            with self.subTest(pool_drawer_marker=marker):
                self.assertIn(marker, pool_drawer)

        for marker in (
            "return hasPhysicalDiskCollectionFailure(disk) ? PHYSICAL_DISK_POLL_FAILED : 'Stale data';",
            "const failed = hasPhysicalDiskCollectionFailure(disk) ? `${PHYSICAL_DISK_POLL_FAILED}. ` : '';",
            "return `${failed}Retained last-known disk readings.${age}${error}`.trim();",
        ):
            with self.subTest(disk_presentation_marker=marker):
                self.assertIn(marker, disk_presentation)

        unified_agent = normalized_text("docs/UNIFIED_AGENT.md")
        for phrase in (
            "For an explicit collection failure, clear disks and inline fault cues show **Poll failed** instead of **Stale** or **Stale data**",
            "the detail notice leads with `Poll failed. Retained last-known disk readings.` together with any reported poll error.",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, unified_agent)

    def test_zfs_monitoring_documents_named_stale_storage_banner_detail_line(self) -> None:
        storage_tsx = (ROOT / "frontend-modern/src/components/Storage/Storage.tsx").read_text(
            encoding="utf-8"
        )
        storage_model = (
            ROOT / "frontend-modern/src/components/Storage/useStoragePageModel.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "const StorageStaleReadingDetail",
            'data-testid="storage-stale-notice-detail"',
            "moreNoun: ['more source', 'more sources']",
        ):
            with self.subTest(storage_tsx_marker=marker):
                self.assertIn(marker, storage_tsx)

        for marker in (
            "const GENERIC_STORAGE_HOST_PATTERN",
            "const groupStaleSourceItems",
        ):
            with self.subTest(storage_model_marker=marker):
                self.assertIn(marker, storage_model)

        text = normalized_text("docs/ZFS_MONITORING.md")
        for phrase in (
            "Each banner names up to three sources: those Pulse has never read first, then the longest silence.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_storage_and_disk_live_ticking_stale_ages_and_quiet_live_regions_match_source(self) -> None:
        storage_stale = (
            ROOT / "frontend-modern/src/features/storageBackups/storageStaleAge.ts"
        ).read_text(encoding="utf-8")
        disk_drawer = (
            ROOT / "frontend-modern/src/components/Storage/DiskDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        standalone_stale = (
            ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "MIN_VALID_STORAGE_STALE_TIMESTAMP_MS = Date.UTC(2000, 0, 1)",
            "export function resolveStorageStaleAge(",
            "export function formatStorageStaleLabel(",
        ):
            with self.subTest(storage_stale_marker=marker):
                self.assertIn(marker, storage_stale)

        self.assertIn('aria-live="off"', disk_drawer)
        self.assertIn("detailLead: string;", standalone_stale)
        self.assertIn("detailBody: string;", standalone_stale)

        vm_disk = normalized_text("docs/VM_DISK_MONITORING.md")
        vm_disk_mirror = (ROOT / "frontend-modern/public/docs/VM_DISK_MONITORING.md").read_bytes()
        self.assertEqual(vm_disk_mirror, (ROOT / "docs/VM_DISK_MONITORING.md").read_bytes())
        for phrase in (
            "**Stale**, with the banner **Some physical disk readings are stale.**",
            "The labels clear by themselves when readings resume.",
        ):
            with self.subTest(doc="VM_DISK_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, vm_disk)

        zfs = normalized_text("docs/ZFS_MONITORING.md")
        for phrase in (
            "Affected pools show **Stale** or **Stale data**.",
            "A **Degraded**, **Faulted** or **Offline** pool keeps that state, and an open alert stays visible.",
            "The warnings clear by themselves when readings resume.",
        ):
            with self.subTest(doc="ZFS_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, zfs)

    def test_storage_help_docs_distinguish_collection_failures_from_stale_readings(self) -> None:
        storage_tsx = (ROOT / "frontend-modern/src/components/Storage/Storage.tsx").read_text(
            encoding="utf-8"
        )
        storage_adapters = (
            ROOT / "frontend-modern/src/features/storageBackups/storageAdapters.ts"
        ).read_text(encoding="utf-8")
        disk_presentation = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            'data-testid="storage-collection-notice"',
            'data-testid="storage-collection-notice-detail"',
            "Some storage pool collections failed.",
            "Some physical disk collections failed.",
        ):
            with self.subTest(storage_tsx_marker=marker):
                self.assertIn(marker, storage_tsx)

        self.assertIn("COLLECTION_FAILURE_STORAGE_SOURCE_STATUSES", storage_adapters)
        self.assertIn("COLLECTION_FAILURE_PHYSICAL_DISK_SOURCE_STATUSES", disk_presentation)

        zfs = normalized_text("docs/ZFS_MONITORING.md")
        for phrase in (
            "**Some storage pool collections failed.**",
            "Capacity, usage and health are then from the last good poll.",
            "The last attempt to read storage failed. Affected pools show **Poll failed**.",
            "The warnings clear by themselves when readings resume.",
        ):
            with self.subTest(doc="ZFS_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, zfs)

        vm_disk = normalized_text("docs/VM_DISK_MONITORING.md")
        for phrase in (
            "**Some physical disk collections failed.**",
            "SMART health, temperature and wear are from the last good poll.",
            "Pulse could not refresh the disk data. Open the disk to read the error.",
            "The labels clear by themselves when readings resume.",
            "A disk marked **Replace Now** or **Needs Attention** keeps that verdict when its readings go stale.",
            "**Poll failed**, with the banner **Some physical disk collections failed.**",
        ):
            with self.subTest(doc="VM_DISK_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, vm_disk)

        faq = normalized_text("docs/FAQ.md")
        faq_mirror = (ROOT / "frontend-modern/public/docs/FAQ.md").read_bytes()
        self.assertEqual(faq_mirror, (ROOT / "docs/FAQ.md").read_bytes())
        for phrase in (
            "For an explicit collection failure, the affected disk row shows **Poll failed** instead of **Stale** or **Stale data**",
            "the expanded disk drawer leads with **Poll failed.** and the reported poll error.",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        disk_list = (
            ROOT / "frontend-modern/src/components/Storage/DiskList.tsx"
        ).read_text(encoding="utf-8")
        disk_drawer = (
            ROOT / "frontend-modern/src/components/Storage/DiskDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("PHYSICAL_DISK_POLL_FAILED = 'Poll failed'", disk_presentation)
        self.assertIn("getPhysicalDiskInlineStaleLabel", disk_list)
        self.assertIn("hasPhysicalDiskCollectionFailure", disk_drawer)

    def test_vm_disk_monitoring_documents_server_anchored_staleness_clocks(self) -> None:
        vm_disk = normalized_text("docs/VM_DISK_MONITORING.md")
        vm_disk_mirror = (ROOT / "frontend-modern/public/docs/VM_DISK_MONITORING.md").read_bytes()
        self.assertEqual(vm_disk_mirror, (ROOT / "docs/VM_DISK_MONITORING.md").read_bytes())

        for phrase in (
            "Ages are measured against the Pulse server's clock, so a wrong clock on your computer does not change them.",
            "Releases up to v6.10.0 used the browser's clock.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, vm_disk)

        relative_clock = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "export function getServerNow()",
            "export function observeServerDateHeader(",
            "SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;",
            "SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;",
        ):
            with self.subTest(relative_clock_marker=marker):
                self.assertIn(marker, relative_clock)

        for rel_path in (
            "frontend-modern/src/features/storageBackups/storageStaleAge.ts",
            "frontend-modern/src/features/standalone/standaloneStaleness.ts",
            "frontend-modern/src/features/platformPage/resourceStaleness.ts",
        ):
            with self.subTest(source_file=rel_path):
                self.assertIn("getServerNow()", (ROOT / rel_path).read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
