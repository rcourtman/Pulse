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
            "hovering a stale member disk adds the same **Stale data:** reason.",
            "When a linked physical disk instead reports an explicit collection failure, both the **Disk data** row under **Worth checking** (falling back to `Poll failed. Retained last-known disk readings.` when all affected disks failed with differing details) and hovering that member disk lead with **Poll failed.** instead of **Stale data:**.",
            "A stale pool leaves that row out, because its **State** reason already covers every disk.",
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
            "live-ticking detail line naming up to three affected storage sources longest silence first",
            "naming shared cluster pools by pool name instead of `Shared`",
            "showing each source's last reading age, and counting any additional stale sources",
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
            "live-ticking silence age (`Stale · <age>` on desktop, stacked `Stale` and `<age>` on mobile, or `Stale data · <age>` on faulted rows)",
            "rejecting pre-2000 zero timestamps and falling back to backend `telemetry_stale` age when unset",
            'stale refresh age ticks live inside `aria-live="off"` within the status notice',
            'wrap their live-ticking silence ages in `aria-live="off"`',
        ):
            with self.subTest(doc="VM_DISK_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, vm_disk)

        zfs = normalized_text("docs/ZFS_MONITORING.md")
        for phrase in (
            "compact live-ticking silence age (`Stale · <age>`)",
            "`Stale data · <age>` when an age is known",
            "rejecting pre-2000 zero timestamps and honouring backend `telemetry_stale` age when no timestamp is present",
            "with its refresh age ticking live",
            "with the refresh age ticking live while the drawer is open",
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
            "`Capacity, usage, and health for affected pools show the last successful poll because Pulse could not refresh storage data.`",
            "keeping collection-failure precedence across merged records and Ceph pool consolidation so a stale source cannot hide a collection failure",
            "each clears independently when filtered out or when live updates recover",
        ):
            with self.subTest(doc="ZFS_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, zfs)

        vm_disk = normalized_text("docs/VM_DISK_MONITORING.md")
        for phrase in (
            "**Some physical disk collections failed.**",
            "`SMART health, temperature, and wear for affected disks show the last successful poll because Pulse could not refresh disk data.`",
            "so a stale source cannot hide a collection failure",
            "Both banners can appear together with independent live-ticking detail lines and clear independently when filtered out or when live updates recover.",
            "When a disk reports an explicit collection failure, the affected disk row and linked guest physical disk show **Poll failed** instead of **Stale** or **Stale data**",
            "the expanded disk drawer leads with **Poll failed.** and the reported poll error.",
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
            "Across **Workloads**, **Storage → Physical Disks**, and **Machines** (`/standalone/machines`), those live-ticking silence ages anchor to live Pulse server wall time rather than raw browser clock time.",
            "same-origin non-cached HTTP `Date` headers (ignoring responses with `Age > 0`) and live WebSocket `pong` timestamps, never monitoring snapshot `lastUpdate` timestamps.",
            "engaging above 2.5 seconds of measured skew and releasing below 1.5 seconds",
            "keeps NTP-synced browsers at a `0 ms` offset",
            "Published releases through `v6.10.0` do not yet include this server-clock anchoring.",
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
