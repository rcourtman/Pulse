#!/usr/bin/env python3
"""Verify safe existing-view guidance, not polling, routing or native recovery."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
HEADING = "### Current, retained and unavailable disk readings\n"
ANCHOR = "#current-retained-and-unavailable-disk-readings"


def assert_disk_reason_wiring(test, row, presentation):
    # An unavailable caption is optional presentation, not the reading's state
    # or explanation. Bind the actual disk cell (not another metric's N/A) to
    # its reason, and keep the current/retained/unavailable producer distinct.
    disk_cell = row.split("{/* Disk */}", 1)[1].split("{/* IP Address", 1)[0]
    test.assertIn("title={diskReadStatus()?.message}", disk_cell)
    test.assertIn("title={getDiskStatusTooltip()}", disk_cell)
    test.assertIn("{status().message}", disk_cell)
    test.assertIn("state: reason.startsWith('prev-') ? 'last-known' : 'unavailable'", presentation)
    test.assertIn("message: getWorkloadGuestDiskStatusMessage(reason)", presentation)


class GuestDiskReadingDocsTest(unittest.TestCase):
    def section(self):
        guide = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        self.assertEqual(guide.count(HEADING), 1)
        return " ".join(guide.split(HEADING, 1)[1].split("\n### ", 1)[0].split())

    def test_explanations_distinguish_reading_states_without_requiring_an_empty_caption(self):
        text = self.section()
        row = (ROOT / "frontend-modern/src/components/Workloads/GuestRow.tsx").read_text()
        drawer = (ROOT / "frontend-modern/src/components/Workloads/GuestDrawerOverview.tsx").read_text()
        presentation = (ROOT / "frontend-modern/src/utils/workloadGuestPresentation.ts").read_text()
        for label in ("Prior", "Last known", "No permission", "Agent error", "Denied", "Error"):
            with self.subTest(label=label):
                self.assertIn(label, text)
                self.assertIn(f"'{label}'", row)
        for empty_state in ("Usage unavailable", "No permission", "Agent error", "a dash"):
            self.assertIn(empty_state, text)
        assert_disk_reason_wiring(self, row, presentation)
        for distinction in ("select the disk reading indicator", "same guest's details",
                            "phone or with a keyboard", "rather than relying on a hover tooltip",
                            "presence or absence of a caption does not establish freshness",
                            "same guest's explanation before treating it as an agent setup problem"):
            self.assertIn(distinction, text)
        self.assertIn("Filesystems → Status", text)
        self.assertIn("label: 'Filesystems'", drawer)
        self.assertIn("makeDetailRow('Status'", drawer)
        self.assertIn("Using last known disk stats", text)
        self.assertIn("Using last known disk stats", presentation)
        for distinction in ("not current free space", "unknown, not zero",
                            "not proof that the disk is full", "freshness unknown",
                            "A cooldown ending does not establish a successful new read"):
            self.assertIn(distinction, text)

    def test_reason_contract_accepts_caption_removal_not_reason_removal(self):
        row = (ROOT / "frontend-modern/src/components/Workloads/GuestRow.tsx").read_text()
        presentation = (ROOT / "frontend-modern/src/utils/workloadGuestPresentation.ts").read_text()
        # A future caption-only edit must not require false documentation or
        # pass just because another metric still contains the old label.
        assert_disk_reason_wiring(self, row.replace("'N/A'", "null").replace("'Unavailable'", "null"),
                                 presentation)
        for required in ("title={diskReadStatus()?.message}", "title={getDiskStatusTooltip()}",
                         "{status().message}"):
            with self.subTest(missing=required), self.assertRaises(AssertionError):
                assert_disk_reason_wiring(self, row.replace(required, ""), presentation)
        for required in ("state: reason.startsWith('prev-') ? 'last-known' : 'unavailable'",
                         "message: getWorkloadGuestDiskStatusMessage(reason)"):
            with self.subTest(missing=required), self.assertRaises(AssertionError):
                assert_disk_reason_wiring(self, row, presentation.replace(required, ""))

    def test_inventory_workflow_does_not_confuse_selection_with_coverage(self):
        text = self.section()
        for distinction in ("not a monitoring-coverage check", "clear numeric disk conditions",
                            "existing name search or unfiltered inventory",
                            "same guest's explanation and filesystem rows",
                            "not evidence of low usage, deletion or healthy monitoring",
                            "neither changes access nor stops API polling",
                            "keep intentionally restricted targets restricted"):
            self.assertIn(distinction, text)

    def test_source_and_recovery_boundaries_remain_distinct(self):
        text = self.section()
        for distinction in ("existing linked Pulse Agent", "stale agent",
                            "same guest identity and filesystem",
                            "does not prove that the QEMU-only path recovered",
                            "without installing another agent", "normally collected observations",
                            "Do not run Diagnostics, guest-agent probes", "backup or a restart",
                            "Do not bypass a guest-read pause or widen token access",
                            "None of these display states proves thaw", "Backup safety"):
            self.assertIn(distinction, text)
        self.assertNotIn("```", text, "use existing observations, not an active command")

    def test_existing_entry_points_reach_the_guidance_and_mirrors_match(self):
        guide = (ROOT / "docs/VM_DISK_MONITORING.md").read_text()
        diagnosis = guide.split("### A missing reading is not an installation diagnosis\n", 1)[1]
        self.assertIn(f"[Check the reading's context]({ANCHOR})", diagnosis)
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        dash_help = trouble.split('#### VMs show "-" for disk usage\n', 1)[1].split("\n#### ", 1)[0]
        self.assertIn(f"VM_DISK_MONITORING.md{ANCHOR}", dash_help)
        self.assertIn("A filtered list or disk sort is not proof of complete monitoring", dash_help)
        for name in ("VM_DISK_MONITORING.md", "TROUBLESHOOTING.md"):
            self.assertEqual((ROOT / "docs" / name).read_bytes(),
                             (ROOT / "frontend-modern/public/docs" / name).read_bytes())

    def test_disabled_guest_file_help_matches_agent_info_skip_and_backoff(self):
        guide = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        self.assertEqual(
            guide.encode("utf-8"),
            (ROOT / "frontend-modern/public/docs/VM_DISK_MONITORING.md").read_bytes(),
        )
        permissions = " ".join(
            guide.split("## ⚙️ Permissions\n", 1)[1].split("\n## ", 1)[0].split()
        )
        mem_agent = (ROOT / "internal/monitoring/guest_memory_agent.go").read_text(encoding="utf-8")
        metadata = (ROOT / "internal/monitoring/guest_metadata.go").read_text(encoding="utf-8")
        self.assertIn("guestFileReadDisabled(", mem_agent)
        self.assertIn("IsGuestAgentCommandDisabled(err)", mem_agent)
        self.assertIn("fileReadDisabled", metadata)
        for phrase in (
            "guest-file-open",
            "guest-file-read",
            "/agent/info",
            "skips `/proc/meminfo` when either command is disabled",
            "without triggering a guest-agent cooldown or deferring VM filesystem reads",
            "Leave `guest-file-*` disabled in `qemu-guest-agent`",
        ):
            self.assertIn(phrase, permissions)
        self.assertIn(
            "File-read restrictions can explain missing `/proc/meminfo` readings, not missing filesystem usage",
            guide,
        )


    def test_uncertain_meminfo_backoff_help_matches_runtime(self):
        guide = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        permissions = " ".join(
            guide.split("## ⚙️ Permissions\n", 1)[1].split("\n## ", 1)[0].split()
        )
        mem_agent = (ROOT / "internal/monitoring/guest_memory_agent.go").read_text(encoding="utf-8")
        # The Help names five minutes and a retained earlier sample; keep both
        # bound to the runtime that applies them.
        self.assertRegex(mem_agent, r"vmAgentMemUncertainCompletionTTL\s*=\s*5 \* time\.Minute")
        self.assertIn("guestAgentReadLeftCompletionUncertain(err)", mem_agent)
        self.assertIn("!ok || entry.negative || entry.fetchedAt.IsZero()", mem_agent)
        for phrase in (
            "can't confirm that it finished",
            "pauses every guest-agent read for that VM for about a minute",
            "waits five minutes before sending that memory read again",
            "keeps it, with its original time",
            "do not change [Backup safety](#backup-safety)",
        ):
            self.assertIn(phrase, permissions)

    def test_qemu_agent_column_help_matches_workloads_source(self):
        guide = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        self.assertEqual(
            guide.encode("utf-8"),
            (ROOT / "frontend-modern/public/docs/VM_DISK_MONITORING.md").read_bytes(),
        )
        col_heading = "### Check QEMU guest-agent versions in Workloads\n"
        self.assertEqual(guide.count(col_heading), 1)
        section = " ".join(guide.split(col_heading, 1)[1].split("\n## ", 1)[0].split())

        model = (
            ROOT / "frontend-modern/src/components/Workloads/guestRowModel.tsx"
        ).read_text(encoding="utf-8")
        controls = (
            ROOT / "frontend-modern/src/components/Workloads/useWorkloadsControlsState.ts"
        ).read_text(encoding="utf-8")
        selectors = (
            ROOT / "frontend-modern/src/components/Workloads/workloadSelectors.ts"
        ).read_text(encoding="utf-8")
        row = (
            ROOT / "frontend-modern/src/components/Workloads/GuestRow.tsx"
        ).read_text(encoding="utf-8")
        hook = (
            ROOT / "frontend-modern/src/hooks/useWorkloads.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("qemuAgentVersion: 'wide'", model)
        self.assertIn("label: 'QEMU agent'", model)
        self.assertIn("defaultHidden: true", model)
        self.assertIn("resolveWorkloadType(guest) === 'vm'", model)
        self.assertIn("hasQemuAgentVersionData", controls)
        self.assertIn("['backup', 'qemuAgentVersion']", controls)
        self.assertIn("getWorkloadQemuAgentVersion(guest)", selectors)
        self.assertIn("sortKey === 'info' || sortKey === 'qemuAgentVersion'", selectors)
        self.assertIn("naturalTextCollator.compare(aStr, bStr)", selectors)
        self.assertIn("Proxmox reports no QEMU guest-agent version for this VM", row)
        self.assertIn("qemuAgentVersion:", hook)
        self.assertIn("agentVersion: resource.agent?.agentVersion", hook)

        for phrase in (
            "wide screen",
            "**QEMU agent**",
            "hidden by default",
            "saved column layouts",
            "at least one VM in the current view reports a QEMU guest-agent version",
            "narrow or phone layouts",
            "orders versions naturally",
            "unreported versions last",
            "search matches the reported version string",
            "separate from an in-guest **Pulse Agent**",
            "show `—`",
            "sends no guest-agent probes",
        ):
            self.assertIn(phrase, section)

    def test_workload_live_ticking_stale_ages_match_workloads_source(self):
        text = self.section()
        for phrase in (
            "that provider's own `lastSeen` timestamp",
            "ignoring unset or pre-2000 zero timestamps",
            "live-ticking `Stale · <age>` cue",
            "`Collection error · <age>`",
            "`Collection error` when no age is available",
            "`error`, `failed`, or `unauthorized` status or an error before a status is established",
            "explicit `stale` status keeps quiet staleness even if an older error lingers",
            "healthy rows stay unsubscribed from the clock",
            "**Readings are stale** warning notice whose silence age ticks live without re-announcing the status region (`aria-live=\"off\"`)",
            "`Last value received <age> ago.`",
            "`Last value received before collection failed.`",
            "`Last value received before polling stopped.`",
            "keeping active linked-agent disk readings separate",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        hook = (ROOT / "frontend-modern/src/hooks/useWorkloads.ts").read_text(encoding="utf-8")
        for marker in (
            "const MIN_VALID_PROVIDER_LAST_SEEN_MS = Date.UTC(2000, 0, 1);",
            "const FAILED_WORKLOAD_SOURCE_STATUS = /^(error|failed|unauthorized)$/i;",
            "const UNESTABLISHED_WORKLOAD_SOURCE_STATUS = /^(|pending|unknown)$/i;",
            "export const resolveWorkloadStalePresentation =",
            "const WORKLOAD_COLLECTION_ERROR_LABEL = 'Collection error';",
            "stale.kind === 'collection-error' ? WORKLOAD_COLLECTION_ERROR_LABEL : 'Stale';",
            "const badge = age ? `${badgePrefix} · ${age}` : stale.label;",
            "`Last value received ${age} ago.`",
            "'Last value received before collection failed.'",
            "'Last value received before polling stopped.'",
        ):
            with self.subTest(hook_marker=marker):
                self.assertIn(marker, hook)

        row = (ROOT / "frontend-modern/src/components/Workloads/GuestRow.tsx").read_text(
            encoding="utf-8"
        )
        for marker in (
            "function LiveStaleStatusDot(",
            "function WorkloadStaleCue(",
            "data-workload-stale-kind={props.stale.kind ?? 'stale'}",
            "resolveWorkloadStalePresentation(stale, now())",
        ):
            with self.subTest(row_marker=marker):
                self.assertIn(marker, row)

        drawer = (ROOT / "frontend-modern/src/components/Workloads/GuestDrawer.tsx").read_text(
            encoding="utf-8"
        )
        for marker in (
            "const liveTelemetryStale = createMemo(",
            "stale.deferredMetricMessage",
            "if (metric === 'disk' && props.guest.disksFromAgent) continue;",
            '<p class="font-medium">Readings are stale</p>',
            '<p aria-live="off">{stale().detail}</p>',
        ):
            with self.subTest(drawer_marker=marker):
                self.assertIn(marker, drawer)

    def test_proxmox_overview_and_workload_collection_error_help_matches_source(self):
        for name in ("FAQ.md", "VM_DISK_MONITORING.md", "UNIFIED_RESOURCES.md"):
            with self.subTest(mirror=name):
                self.assertEqual(
                    (ROOT / "docs" / name).read_bytes(),
                    (ROOT / "frontend-modern/public/docs" / name).read_bytes(),
                )

        faq = " ".join((ROOT / "docs/FAQ.md").read_text(encoding="utf-8").split())
        for phrase in (
            "naming up to three failing nodes longest silence first with each node's own Proxmox VE reading age",
            "distinguishing same-named nodes by connection, cluster, or node ID, or showing `Affected: N guest(s).` when only guests fail",
            "explicit `error`, `failed`, or `unauthorized` status (or an error before status is established), affected workload rows instead show `Collection error · <age>` / `Collection error`",
            "deferred History without an age shows `Last value received before collection failed.`",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        unified = " ".join(
            (ROOT / "docs/UNIFIED_RESOURCES.md").read_text(encoding="utf-8").split()
        )
        for phrase in (
            "Both warnings add a detail line (`Last Proxmox VE reading: ...`) naming up to three affected nodes longest silence first with each node's own Proxmox VE reading age",
            "distinguishing same-named nodes by connection, cluster, or node ID, or showing `Affected: N guest(s).` when only guests are affected",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, unified)

        pve_surface = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxPageSurface.tsx"
        ).read_text(encoding="utf-8")
        pve_summary = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxVeStaleSummary.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "describeFailedProxmoxVeReadings(summary, relativeTimeNow())",
            'data-testid="pve-overview-collection-detail"',
        ):
            with self.subTest(surface_marker=marker):
                self.assertIn(marker, pve_surface)
        for marker in (
            "export const describeFailedProxmoxVeReadings =",
            "summary.collectionErrorNodes",
            "summary.collectionErrorGuestCount",
            "`ID: ${node.id}`",
        ):
            with self.subTest(summary_marker=marker):
                self.assertIn(marker, pve_summary)


if __name__ == "__main__":
    unittest.main()
