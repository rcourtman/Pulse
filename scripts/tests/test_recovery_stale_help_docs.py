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
            "Affected snapshot and replication outcomes reflect the last successful TrueNAS poll. Newer runs or failures may be missing.",
            "Last TrueNAS reading: ...",
            "naming up to three affected TrueNAS systems, longest silence first",
            "more system",
            "more systems",
            "coexists with refresh-failure alerts",
            "Some Kubernetes readings are stale",
            "Some Kubernetes collection sources are degraded",
            "Last Kubernetes reading: ...",
            "naming up to three stale or degraded clusters, longest silence first",
            "more cluster",
            "more clusters",
            "Affected: ... resource",
            "resources",
            "without re-announcing the status region",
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
            "<strong>Some TrueNAS protection collections failed.</strong> " + failed_body,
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
            "**Some TrueNAS protection collections failed.** (`" + failed_body + "`)",
            "explicit collection failure (`error`, `failed`, or `unauthorized`)",
            "**Some TrueNAS protection readings are stale.**",
            "A system with both failed and stale rows is listed only under the failure banner",
            "both banners can appear together for different appliances",
            "Each banner appends its own live-ticking detail line (`Last TrueNAS reading: ...`)",
            "(`<name> (<connection ID>)`)",
            "hides on its own when filters narrow to current-only rows or when live polling recovers",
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
            "Affected status, sync times, duration, and failure counts reflect the last values received before polling failed. Check the affected Proxmox VE connections in Settings.",
            "Some replication job readings are stale.",
            "names up to three affected Proxmox nodes or all-stale connections, longest silence first",
            "Last Proxmox reading: ...",
            "deduplicating multiple jobs on the same node or connection",
            "disambiguating namesake nodes across instances with `(<instance>)`",
            "(no report for <age>)",
            "more node",
            "more nodes",
            "more source",
            "more sources",
            "ignoring linked-agent timestamps",
            "ticking live without re-announcing the status region",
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
            "sourceStatus.pbs.lastSeen",
            "**PBS data stale** for quiet polls and **PBS collection failed** for explicit failures",
            "Server header badges, status indicators, and expanded datastore **PBS data** notices update the age live",
            "With no PBS reading time, the failure badge has no age and the collection banner says **no reading time reported**.",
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
            "Header tooltips in both cards tick their silence ages live in lockstep with the top banner.",
            "sourceStatus.{proxmox,pbs}.lastSeen",
            "sorting multi-source notices never-read and longest-silence first",
            "keeping healthy tables unsubscribed from the clock",
            'whose silence age ticks live with `aria-live="off"` inside `role="status"`',
            "sourceStatus.proxmox.lastSeen",
            "all-stale instance fallbacks using the oldest reading across instance nodes",
            "stacked live-ticking `Stale · <age>` cue on desktop",
            "sourceStatus.truenas.lastSeen",
            "compact **Stale · `<age>`** on phones",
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
            "live-ticking **Poll failed · `<age>`** or **Poll failed** (and **Poll failed** on compact phone layouts) instead, omitting the age when no Proxmox reading timestamp is available",
            "For explicit collection failures, that cue reads **Poll failed · `<age>`** or **Poll failed** (and **Poll failed** on compact phone layouts).",
            "search for `poll failed` to list only jobs affected by a Proxmox collection failure",
            "(or **Poll failed.** when the owning Proxmox poll failed) warning banner",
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
            "`· Stale data` (or `· Poll failed` when any affected source reports an explicit collection failure)",
            "`Poll failed · <age>` or `Poll failed`, or `Poll failed` on compact phone layouts",
            "dating `Poll failed` badges strictly from failed sources",
            "starting `Poll failed.` for explicit collection failures or `Readings are stale.` for quiet staleness",
            "starting `Poll failed.` for explicit collection failures or `Source telemetry is stale.` for quiet staleness",
            "matches `poll failed` and `collection error` for failed-poll rows",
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
            "both banners can appear together for different clusters",
            "(`error`, `failed`, `unauthorized`, `offline`, `unreachable`, or `disconnected`)",
            "(`degraded` or `warning`)",
            "show **Collection error** or **Collection degraded** instead of **Stale data**",
            "(`Collection error · <age>` or `Collection degraded · <age>`)",
            "`sourceStatus.kubernetes.lastSeen`",
            "`Last Kubernetes report: <age> ago.` in open drawer notices",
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
            "displays an **Alerts muted**, **Expected offline**, or **Retired** badge in its **Backup servers** header",
            "in the collapsed **Server** disclosure summary on its datastore rows",
            "choose **Resume monitoring** beside the badge to restore **Normal monitoring** without clearing unrelated operator overrides",
            "restore a **Retired** server's **Active** lifecycle",
            "choose **Show server**, and switch to the **Manage** tab",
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
            "Live relative ages, backup-age shields, and schedule countdowns anchor to live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and WebSocket `pong` timestamps, never from snapshot `lastUpdate`",
            "2.5 s engage and 1.5 s release deadband so synced browsers stay at 0 ms offset",
            "a skewed workstation clock neither makes live backups or syncs look falsely stale nor masks real staleness",
            "A changing relative **Last sync** or elapsed schedule time still only reflects advancing time and is not proof of a new poll.",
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
            "**Open General settings**",
            "(Backup monitoring off)",
            "(Backup snapshots off)",
            "(Datastore monitoring off)",
            "**Open Infrastructure settings**",
            "hidden in read-only or restricted sessions",
            "`· Polling off`",
            "**Protected at last read**",
            "`· Collection off`",
            "**Protected (active sources)**",
            "**Backup collection is turned off for some connections**",
            "**Backup polling off**",
            "**Backup snapshots off**",
            "**Datastore monitoring off**",
            "**Polling off**",
            "**Snapshots off**",
            "**Collection off**",
            "**Backup collection** row in expanded datastore details",
            "PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, section)


if __name__ == "__main__":
    unittest.main()
