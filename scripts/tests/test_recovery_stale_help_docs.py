import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class RecoveryStaleHelpDocsTest(unittest.TestCase):
    def test_recovery_doc_and_public_copy_stay_identical(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        public_doc = (ROOT / "frontend-modern/public/docs/RECOVERY.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(doc, public_doc)

    def test_recovery_doc_covers_truenas_protection_and_k8s_stale_banners(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        truenas_table = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
        ).read_text(encoding="utf-8")
        k8s_surface = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("sourceLabel: 'TrueNAS'", truenas_table)
        self.assertIn("moreNoun: ['more system', 'more systems']", truenas_table)
        self.assertIn('aria-live="off"', truenas_table)
        self.assertIn("sourceLabel: 'Kubernetes'", k8s_surface)
        self.assertIn("moreNoun: ['more cluster', 'more clusters']", k8s_surface)
        self.assertIn("affectedNoun: ['resource', 'resources']", k8s_surface)
        self.assertIn('aria-live="off"', k8s_surface)

        for phrase in (
            "Some TrueNAS protection readings are stale.",
            "the rows are from the last good poll and newer runs or failures may be missing",
            "Readings stopped arriving without a reported error.",
            "**Some Kubernetes readings are stale** means reports stopped arriving.",
            "**Some Kubernetes collection sources are degraded** means the source reported an error or a degraded state",
        ):
            self.assertIn(phrase, normalized)
        self.assertIn("KUBERNETES.md#stale-kubernetes-readings", doc)

    def test_recovery_doc_separates_truenas_protection_collection_failures(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        where_to_look = " ".join(
            doc.split("## Where to look\n", 1)[1].split("\n## ", 1)[0].split()
        )
        table = " ".join(
            (
                ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
            )
            .read_text(encoding="utf-8")
            .split()
        )
        model = (
            ROOT / "frontend-modern/src/features/truenas/truenasPageModel.ts"
        ).read_text(encoding="utf-8")

        failed_body = (
            "Affected snapshot and replication outcomes reflect the last successful "
            "TrueNAS poll because Pulse could not refresh TrueNAS protection data. "
            "Newer runs or failures may be missing. Check the affected TrueNAS "
            "connections in Settings."
        )
        for marker in (
            'data-testid="truenas-protection-collection-banner"',
            'headline="Some TrueNAS protection collections failed."',
            failed_body,
            'data-testid="truenas-protection-stale-banner"',
        ):
            with self.subTest(source="TrueNASProtectionTable.tsx", marker=marker):
                self.assertIn(marker, table)
        for marker in (
            "if (entry.kind === 'collection-error') {",
            "existing.kind = 'collection-error';",
            "? `${item.name} (${rawSuffix})`",
        ):
            with self.subTest(source="truenasPageModel.ts", marker=marker):
                self.assertIn(marker, model)

        for phrase in (
            "**Some TrueNAS protection collections failed.** Pulse could not read TrueNAS.",
            "Check that connection's credentials and address in **Settings**.",
            "**Some TrueNAS protection readings are stale.**",
            "Affected rows say **Collection error**.",
            "Readings stopped arriving without a reported error.",
            "newer runs or failures may be missing",
            "move out of **Healthy** and **Running** into **Attention**",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, where_to_look)

    def test_recovery_doc_covers_named_proxmox_replication_stale_banner(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("sourceLabel: 'Proxmox'", table)
        self.assertIn("['more node', 'more nodes']", table)
        self.assertIn("['more source', 'more sources']", table)
        self.assertIn("Some replication job collections failed.", table)
        self.assertIn('data-testid="proxmox-replication-collection-notice"', table)
        self.assertIn('aria-live="off"', table)
        for phrase in (
            "Some replication job collections failed.",
            "Status, sync times, duration and failure counts are then the last values received.",
            "The last attempt to read the node failed.",
            "Some replication job readings are stale.",
            "names up to three affected nodes or connections after",
            "`Last Proxmox reading:`, longest silence first",
            "The warnings clear by themselves when polling resumes.",
        ):
            self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_live_ticking_backup_server_stale_ages(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("'PBS collection failed' : 'PBS data stale'", staleness)
        self.assertIn("resolvePBSServerPollStalenessAt", staleness)
        self.assertIn("resolvePBSServerPollStalenessAt", table)
        self.assertIn("useRelativeTimeNow", table)
        self.assertIn("label: 'PBS data'", table)

        for phrase in (
            "The time is always the PVE or PBS source's own last reading.",
            "**Backup servers** shows **PBS collection failed** or **PBS data stale**.",
            "`(no reading time reported)` means Pulse has none.",
        ):
            self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_live_ticking_backups_replication_and_truenas_rows(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        backups_table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        replication_table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")
        truenas_protection = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("hasTimestampedStaleBackupSource", backups_table)
        self.assertIn("useRelativeTimeNow", backups_table)
        self.assertIn("hasTimestampedStaleJob", replication_table)
        self.assertIn("resolveStaleSourceAge", replication_table)
        self.assertIn("useRelativeTimeNow", truenas_protection)
        self.assertIn('aria-live="off"', truenas_protection)

        for phrase in (
            "**Backup health** and **Backup jobs** add `· Poll failed` or `· Stale data`.",
            "The time is always the PVE or PBS source's own last reading.",
            "sources Pulse has never read first, then the longest silence",
            "Rows from other sources are not changed.",
            "Expand a row to read the reason.",
            "a job is only as fresh as that node's last reading",
            "move to the **Stale** filter and show **Stale**, **Stale data** or **Poll failed**",
            "Affected rows say **Stale data** (**Stale** on phones)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_replication_poll_failed_row_and_drawer_cues(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            "`Poll failed · ${age}`",
            ": 'Poll failed'",
            "compactBadge: collectionFailed ? 'Poll failed' : 'Stale'",
            "notice().kind === 'collection-error' ? 'Poll failed.' : 'Stale data.'",
            "staleNotice.kind === 'collection-error' ? ' stale data' : ''",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, table)

        for phrase in (
            "move to the **Stale** filter and show **Stale**, **Stale data** or **Poll failed**, because the last good sync is no longer current evidence.",
            "keep that status and add the **Stale** or **Poll failed** label beside it.",
            "**Some replication job collections failed.** | The last attempt to read the node failed.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_backups_poll_failed_header_row_drawer_and_search(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        shared = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupsTableShared.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "`Poll failed · ${age}`",
            ": 'Poll failed'",
            "compactBadge: collectionFailed ? 'Poll failed' : 'Stale'",
            "poll failed collection error collection failed stale stale data",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, staleness)
        self.assertIn("'· Poll failed'", shared)
        for phrase in (
            "add `· Poll failed` or `· Stale data`",
            "show **Poll failed** or **Stale data**, with the age when known",
            "The time is always the PVE or PBS source's own last reading.",
            "Expand a row to read the reason.",
            "search for `poll failed` or `stale`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_k8s_collection_error_and_degraded_cues(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        where_to_look = " ".join(
            doc.split("## Where to look\n", 1)[1].split("\n## ", 1)[0].split()
        )
        staleness = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        page_model = (
            ROOT / "frontend-modern/src/features/kubernetes/kubernetesPageModel.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "KUBERNETES_COLLECTION_ERROR_LABEL = 'Collection error'",
            "KUBERNETES_COLLECTION_DEGRADED_LABEL = 'Collection degraded'",
            "const KUBERNETES_COLLECTION_ERROR_STATUSES = new Set([",
            "const KUBERNETES_COLLECTION_DEGRADED_STATUSES = new Set(['degraded', 'warning'])",
            "Last Kubernetes report: ${age} ago.",
        ):
            with self.subTest(source="resourceStaleness.ts", marker=marker):
                self.assertIn(marker, staleness)

        self.assertIn("getKubernetesSourceFreshnessNotice,", page_model)

        for phrase in (
            "**Some Kubernetes readings are stale** means reports stopped arriving.",
            "the source reported an error or a degraded state",
            "affected rows say **Collection error** or **Collection degraded**",
            "KUBERNETES.md#stale-kubernetes-readings",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, where_to_look)

    def test_recovery_doc_covers_muted_pbs_server_restore_controls(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        operator_state = (
            ROOT / "frontend-modern/src/api/resourceOperatorState.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "badgeLabel: 'Alerts muted'",
            "badgeLabel: 'Expected offline'",
            "badgeLabel: 'Retired'",
        ):
            with self.subTest(source="resourceOperatorState.ts", marker=marker):
                self.assertIn(marker, operator_state)

        for marker in (
            "data-backup-server-monitoring={summary().kind}",
            "'Resume monitoring'",
            "showLabel: 'Show server'",
        ):
            with self.subTest(source="ProxmoxBackupServersTable.tsx", marker=marker):
                self.assertIn(marker, table)

        for phrase in (
            "separate stale and failed-poll indicators mark affected summaries and rows",
            "also has an **Alerts muted**, **Expected offline** or **Retired** badge",
            "Choose **Resume monitoring** beside the first two to turn alerts back on.",
            "For a **Retired** server, choose **Show server** and use the **Manage** tab.",
            "[Un-muting an API-only PBS server](PBS.md#un-muting-an-api-only-pbs-server)",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_server_clock_anchored_relative_ages(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        clock_src = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")
        format_src = (
            ROOT / "frontend-modern/src/utils/format.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "export function getServerNow()",
            "export function observeServerDateHeader(",
            "export function observeServerClockSample(",
        ):
            with self.subTest(source="relativeTimeClock.ts", marker=marker):
                self.assertIn(marker, clock_src)

        for marker in (
            "const diffMs = (options?.now ?? getServerNow()) - inputMs;",
            "const remainingMs = relativeTimeInputMs(timestamp) - (options?.now ?? getServerNow());",
            "now: number | Date = getServerNow(),",
        ):
            with self.subTest(source="format.ts", marker=marker):
                self.assertIn(marker, format_src)

        self.assertNotIn("follows the browser clock", normalized)
        for phrase in (
            "Ages are measured against the Pulse server's clock, so a wrong clock on your computer does not change them.",
            "Releases up to v6.10.0 used the browser's clock.",
            "A changing relative **Last sync** time only shows that time is passing. It is not proof of a new poll.",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_recovery_doc_links_backup_freshness_hours_and_per_guest_overrides(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        pbs = (ROOT / "docs/PBS.md").read_text(encoding="utf-8")
        card = (
            ROOT / "frontend-modern/src/components/Alerts/BackupGuestFreshnessOverridesCard.tsx"
        ).read_text(encoding="utf-8")
        section = " ".join(
            doc.split("### Backup freshness hours and per-guest cycles\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )

        for marker in (
            "Per-guest backup freshness",
            "Add guest",
            "Fresh Hours",
            "Stale Hours",
            "Global Defaults",
            "'Reset'",
        ):
            with self.subTest(source="BackupGuestFreshnessOverridesCard.tsx", marker=marker):
                self.assertIn(marker, card)

        for heading in (
            "### Backup age colours for a longer backup cycle",
            "#### Different backup cycles for different guests",
        ):
            with self.subTest(source="PBS.md", heading=heading):
                self.assertIn(heading, pbs)

        for phrase in (
            "separately from the **Warning Days** and **Critical Days** alert thresholds",
            "**Alerts → Thresholds → Proxmox → Recovery**",
            "**Global Defaults**",
            "**Per-guest backup freshness**",
            "**Add guest**",
            "**Fresh Hours** and/or **Stale Hours**",
            "**Save Changes**",
            "inherit **Global Defaults**",
            "**Reset**",
            "never turns missing or unknown backup evidence into a healthy reading",
            "PBS.md#backup-age-colours-for-a-longer-backup-cycle",
            "PBS.md#different-backup-cycles-for-different-guests",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, section)

    def test_recovery_doc_covers_disabled_proxmox_backup_collection_cues(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        pbs = (ROOT / "docs/PBS.md").read_text(encoding="utf-8")
        section = " ".join(
            doc.split("### Partial reads, unread sources and undated entries\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )

        self.assertIn("### PBS status and jobs work, but no backups are listed", pbs)
        for phrase in (
            "**Backup polling or per-connection collection turned off:**",
            "**Backup polling is turned off.**",
            "**Open Recovery settings**",
            "(Backup monitoring off)",
            "(Backup snapshots off)",
            "(Datastore monitoring off)",
            "**Open Infrastructure settings**",
            "hidden in read-only or restricted sessions",
            "`· Polling off`",
            "**Protected at last read**",
            "`· Collection off`",
            "**Protected (active sources)**",
            "an empty list does not mean that no backups exist",
            "PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, section)


if __name__ == "__main__":
    unittest.main()
