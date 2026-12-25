from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
METRICS_DATA_FLOW_DOC = ROOT / "docs/monitoring/METRICS_DATA_FLOW.md"


class MetricsDataFlowDocsTests(unittest.TestCase):
    def test_stale_banner_detail_lines_match_frontend_sources(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        pmg_src = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx"
        ).read_text(encoding="utf-8")
        truenas_src = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx"
        ).read_text(encoding="utf-8")
        k8s_src = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("sourceLabel: 'Mail Gateway'", pmg_src)
        self.assertIn("moreNoun: ['more gateway', 'more gateways']", pmg_src)
        self.assertIn('aria-live="off"', pmg_src)

        self.assertIn("sourceLabel: 'TrueNAS'", truenas_src)
        self.assertIn("moreNoun: ['more system', 'more systems']", truenas_src)
        self.assertIn('aria-live="off"', truenas_src)

        self.assertIn("sourceLabel: 'Kubernetes'", k8s_src)
        self.assertIn("moreNoun: ['more cluster', 'more clusters']", k8s_src)
        self.assertIn('aria-live="off"', k8s_src)

        for phrase in (
            "Last Mail Gateway reading: ...",
            "more gateway",
            "more gateways",
            "Last TrueNAS reading: ...",
            "more system",
            "more systems",
            "Last Kubernetes reading: ...",
            "more cluster",
            "more clusters",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

    def test_check_what_is_still_moving_binds_prometheus_stall_metrics(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        metrics_src = (ROOT / "internal/monitoring/metrics.go").read_text(
            encoding="utf-8"
        )
        pbs_pmg_src = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(
            encoding="utf-8"
        )
        truenas_poller_src = (ROOT / "internal/monitoring/truenas_poller.go").read_text(
            encoding="utf-8"
        )
        vmware_poller_src = (ROOT / "internal/monitoring/vmware_poller.go").read_text(
            encoding="utf-8"
        )
        progress_src = (ROOT / "internal/monitoring/poll_work_progress.go").read_text(
            encoding="utf-8"
        )
        adaptive_doc = (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md").read_text(
            encoding="utf-8"
        )
        truenas_doc = (ROOT / "docs/TRUENAS.md").read_text(encoding="utf-8")
        truenas_mirror = (
            ROOT / "frontend-modern/public/docs/TRUENAS.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(truenas_doc, truenas_mirror)
        truenas_norm = " ".join(truenas_doc.split())

        self.assertIn('Name:      "poll_inflight"', metrics_src)
        self.assertIn('Name:      "poll_errors_total"', metrics_src)
        self.assertIn('Name:      "node_poll_errors_total"', metrics_src)
        self.assertIn("var netErr net.Error", metrics_src)
        self.assertIn('defer m.pollMetrics.DecInFlight("pbs")', pbs_pmg_src)
        self.assertIn('defer m.pollMetrics.DecInFlight("pmg")', pbs_pmg_src)
        self.assertIn('pm.IncInFlight("truenas")', truenas_poller_src)
        self.assertIn('defer pm.DecInFlight("truenas")', truenas_poller_src)
        self.assertIn('pm.IncInFlight("vmware")', vmware_poller_src)
        self.assertIn('defer pm.DecInFlight("vmware")', vmware_poller_src)

        for metric in (
            "pulse_monitor_agent_report_apply_age_seconds",
            "pulse_monitor_connection_alert_check_age_seconds",
            "pulse_monitor_connection_alert_observations_total",
            "pulse_monitor_notification_delivery_health_check_age_seconds",
        ):
            with self.subTest(metric=metric):
                self.assertIn(f'"{metric}"', progress_src)
                self.assertIn(metric, guide)

        guide_norm = " ".join(guide.split())
        for phrase in (
            "pulse_monitor_poll_inflight",
            "Keep the affected `instance_type` separate.",
            "Zero does not show that a poll completed.",
            "If the series is absent, leave this check unobserved.",
            "Look for a new poll result and a new reading from the affected source before counting recovery.",
            "PROMETHEUS_METRICS.md#-polling--nodes",
            "ADAPTIVE_POLLING.md#-metrics",
            'error_type="timeout"',
            'error_type="canceled"',
            "measured before monitor lock admission",
            "A zero age alone can't tell an idle check from a finished one.",
            "It advances when the periodic connection-alert check returns for an enabled connection, but it doesn't show that a rule fired or a threshold was evaluated.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide_norm)

        self.assertIn(
            "Non-empty executing sequential `truenas` and `vmware` platform passes likewise stay incremented from admission through inventory publication (including TrueNAS recovery ingestion and org-level cache rebuild), while empty or pre-canceled passes do not count and cancellation does not subtract running work until it returns.",
            adaptive_doc,
        )
        self.assertIn(
            '`pulse_monitor_poll_inflight{instance_type="truenas"}` stays incremented for a non-empty executing TrueNAS pass from admission through recovery ingestion and org-level inventory publication (empty or pre-canceled passes do not count, and cancellation does not subtract running work until it returns).',
            truenas_norm,
        )

    def test_stale_banner_ordering_binds_never_read_first_ranking(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        summary_src = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        backup_src = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("export const compareStaleSourceItems", summary_src)
        self.assertIn("export const parseStaleReportedAgeMs", summary_src)
        self.assertIn("if (silenceA === null) return -1;", summary_src)
        self.assertIn("compareStaleSourceItems(", backup_src)

        self.assertIn(
            "ranking sources that have never delivered a reading since startup first, then longest silence first across provider timestamps and backend staleness ages",
            " ".join(guide.split()),
        )
        for doc_name, expected_phrase in (
            ("docs/AVAILABILITY.md", "ranking checks that have never delivered a reading since startup first"),
            ("docs/KUBERNETES.md", "longest silence first (clusters with neither a report time nor an age come first)"),
            ("docs/MAIL_GATEWAY.md", "gateways Pulse has never read first, then the longest silence"),
            ("docs/PBS.md", "sources Pulse has never read, then the longest silence"),
            ("docs/RECOVERY.md", "sources Pulse has never read first, then the longest silence"),
            ("docs/TRUENAS.md", "systems Pulse has never read first, then the longest silence"),
            ("docs/ZFS_MONITORING.md", "those Pulse has never read first, then the longest silence"),
        ):
            with self.subTest(doc=doc_name):
                text = (ROOT / doc_name).read_text(encoding="utf-8")
                self.assertIn(expected_phrase, " ".join(text.split()))

    def test_standalone_stale_banners_bind_never_read_first_and_zero_timestamp_handling(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        vm_disk_doc = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        standalone_src = (
            ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
        ).read_text(encoding="utf-8")

        for token in (
            "const MIN_VALID_TIMESTAMP_MS = Date.UTC(2000, 0, 1);",
            "compareStaleSourceItems(left, right, nowMs)",
            "(no reading time reported)",
            "Telemetry is stale for ${list}. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            "Host agent telemetry is stale for ${list}. VM states and metrics shown for affected guests are last known values.",
            "+${ordered.length - STALE_SOURCE_ITEMS_NAMED} more",
        ):
            with self.subTest(source_token=token):
                self.assertIn(token, standalone_src)

        for phrase in (
            "Machines → VMs",
            "/standalone/vms",
            "Telemetry is stale for ... CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            "Host agent telemetry is stale for ... VM states and metrics shown for affected guests are last known values.",
            "(no reading time reported)",
            "+N more",
            "sourceStatus.agent.lastSeen",
            "pre-2000 zero timestamps",
        ):
            with self.subTest(metrics_phrase=phrase):
                self.assertIn(phrase, guide)

        for phrase in (
            "shows a banner starting `Telemetry is stale\nfor ...`",
            "marks the host **Stale**",
            "reporting.` and give any `Last error:`",
        ):
            with self.subTest(vm_disk_phrase=phrase):
                self.assertIn(phrase, vm_disk_doc)

    def test_live_ticking_row_and_drawer_stale_ages_bind_frontend_sources(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        stale_summary_src = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        resource_staleness_src = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        platform_alerts_src = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        ceph_model_src = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxCephClusterDrawerModel.ts"
        ).read_text(encoding="utf-8")
        vmware_display_src = (
            ROOT / "frontend-modern/src/utils/vmwareDisplay.ts"
        ).read_text(encoding="utf-8")
        vsphere_helpers_src = (
            ROOT / "frontend-modern/src/features/vmware/vsphereStaleHelpers.tsx"
        ).read_text(encoding="utf-8")
        docker_model_src = (
            ROOT / "frontend-modern/src/features/docker/dockerPageModel.ts"
        ).read_text(encoding="utf-8")
        docker_shared_src = (
            ROOT / "frontend-modern/src/features/docker/DockerNativeTableShared.tsx"
        ).read_text(encoding="utf-8")
        truenas_state_src = (
            ROOT / "frontend-modern/src/utils/truenasDatasetState.ts"
        ).read_text(encoding="utf-8")
        drawer_history_src = (
            ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel.ts"
        ).read_text(encoding="utf-8")
        proxmox_backups_src = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        proxmox_repl_src = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")
        truenas_poller_src = (
            ROOT / "internal/monitoring/truenas_poller.go"
        ).read_text(encoding="utf-8")

        self.assertIn("export const resolveStaleSourceAge", stale_summary_src)
        self.assertIn("export const resolveResourceStaleAge", resource_staleness_src)
        self.assertIn('<span aria-live="off">', platform_alerts_src)
        self.assertIn("resolveStaleSourceAge(", ceph_model_src)
        self.assertIn("resolveResourceStaleAge(", vmware_display_src)
        self.assertIn('aria-live="off"', vsphere_helpers_src)
        self.assertIn("export const resolveDockerStaleAge", docker_model_src)
        self.assertIn("export const formatDockerStaleCueLabel", docker_model_src)
        self.assertIn('<span class="hidden sm:inline"> data</span>', docker_shared_src)
        self.assertIn('<span aria-live="off">', docker_shared_src)
        self.assertIn("formatTrueNASStaleBadge", truenas_state_src)
        self.assertIn("hasLiveResourceMetricsHistoryStaleAge", drawer_history_src)
        self.assertIn("hasTimestampedStaleBackupSource", proxmox_backups_src)
        self.assertIn("hasTimestampedStaleJob", proxmox_repl_src)
        self.assertIn("published := p.rebuildCachedRecordsForOrg(orgID)", truenas_poller_src)

        guide_norm = " ".join(guide.split())
        for phrase in (
            "Across Workloads, Proxmox Backups (Coverage, By date, and **Backup servers**), Proxmox Replication, Proxmox Ceph, Proxmox Mail Gateway, TrueNAS (Systems, Storage, and Protection), Kubernetes, vSphere (hosts, datastores, networks, Activity, and Health reasons), Docker native surfaces (Applications, Images, Networks, Storage, Swarm, and host drawers), shared resource-drawer deferred-metrics **LATEST READINGS** notes (TrueNAS, vSphere, and Standalone), and platform Active Alerts tables",
            "Stale data · <age>",
            "Stale · <age>",
            "sourceStatus.<provider>.lastSeen",
            "ignoring fresh linked-agent timestamps and unset pre-2000 zero timestamps",
            "keeping healthy rows unsubscribed from the clock",
            'aria-live="off"',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide_norm)

        metrics_src = (ROOT / "internal/monitoring/metrics.go").read_text(
            encoding="utf-8"
        )
        vmware_poller_src = (
            ROOT / "internal/monitoring/vmware_poller.go"
        ).read_text(encoding="utf-8")
        self.assertIn('Name:      "vmware_poll_results_total"', metrics_src)
        self.assertIn(
            'getPollMetrics().vmwarePollResults.WithLabelValues("published").Inc()',
            vmware_poller_src,
        )

    def test_docker_collection_error_banners_and_cues_match_source(self) -> None:
        guide_norm = " ".join(METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8").split())
        resource_staleness_src = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        docker_model_src = (
            ROOT / "frontend-modern/src/features/docker/dockerPageModel.ts"
        ).read_text(encoding="utf-8")
        docker_shared_src = (
            ROOT / "frontend-modern/src/features/docker/DockerNativeTableShared.tsx"
        ).read_text(encoding="utf-8")
        docker_apps_src = (
            ROOT / "frontend-modern/src/features/docker/DockerApplications.tsx"
        ).read_text(encoding="utf-8")
        docker_images_src = (
            ROOT / "frontend-modern/src/features/docker/DockerImagesTable.tsx"
        ).read_text(encoding="utf-8")
        docker_networks_src = (
            ROOT / "frontend-modern/src/features/docker/DockerNetworksTable.tsx"
        ).read_text(encoding="utf-8")

        for phrase in (
            "explicit `error`, `failed`, or `unauthorized` collection failure",
            "**Some Compose application collections failed.**",
            "**Some Docker image collections failed.**",
            "**Some Docker network collections failed.**",
            "**Some Docker storage collections failed.**",
            "**Some Docker Swarm collections failed.**",
            "**Collection error** (`Collection error · <age>`",
            "Docker **Active Alerts** rows",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide_norm)

        self.assertIn("export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';", resource_staleness_src)
        self.assertIn("Last Docker report: ${age} ago", resource_staleness_src)
        self.assertIn("export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';", docker_model_src)
        self.assertIn(
            'Collection error{props.age ? <span class="whitespace-nowrap"> · {props.age}</span> : \'\'}',
            docker_shared_src,
        )
        self.assertIn("Some Docker storage collections failed.", docker_shared_src)
        self.assertIn("Some Docker Swarm collections failed.", docker_shared_src)
        self.assertIn("Some Compose application collections failed.", docker_apps_src)
        self.assertIn("Some Docker image collections failed.", docker_images_src)
        self.assertIn("Some Docker network collections failed.", docker_networks_src)

    def test_collection_error_and_pre_lock_registration_updates_match_source(self) -> None:
        guide_norm = " ".join(METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8").split())
        reg_dns_src = (
            ROOT / "internal/api/configapi/registration_dns.go"
        ).read_text(encoding="utf-8")
        workloads_src = (
            ROOT / "frontend-modern/src/hooks/useWorkloads.ts"
        ).read_text(encoding="utf-8")
        pve_surface_src = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxPageSurface.tsx"
        ).read_text(encoding="utf-8")
        map_surface_src = (
            ROOT / "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        ).read_text(encoding="utf-8")
        map_model_src = (
            ROOT / "frontend-modern/src/features/infrastructureMap/infrastructureMapModel.ts"
        ).read_text(encoding="utf-8")
        backup_staleness_src = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        storage_pool_src = (
            ROOT / "frontend-modern/src/features/storageBackups/rowPresentation.ts"
        ).read_text(encoding="utf-8")
        disk_pres_src = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("workers := min(registrationLookupWorkers, len(names))", reg_dns_src)
        self.assertIn("context.WithTimeout(ctx, 2*time.Second)", reg_dns_src)
        self.assertIn("const WORKLOAD_COLLECTION_ERROR_LABEL = 'Collection error';", workloads_src)
        self.assertIn('data-testid="pve-overview-collection-notice"', pve_surface_src)
        self.assertIn("Some map collections failed.", map_surface_src)
        self.assertIn("Some map collections failed and other readings are stale.", map_surface_src)
        self.assertIn("return 'POLL ERR';", map_model_src)
        self.assertIn("? `Poll failed · ${age}`", backup_staleness_src)
        self.assertIn("const STORAGE_POOL_POLL_FAILED = 'Poll failed';", storage_pool_src)
        self.assertIn("export const PHYSICAL_DISK_POLL_FAILED = 'Poll failed';", disk_pres_src)

        for phrase in (
            "pre-lock hostname resolution (bounded at 2 seconds per lookup across up to 32 workers per request)",
            "Cancelled or timed-out client requests leave the gauge immediately without incrementing `pulse_monitor_proxmox_registration_check_responses_total`",
            "It shows its own live-ticking **Last Proxmox VE reading** detail naming up to three failing nodes",
            "label the fault **Poll failed** rather than quiet **Stale** or **Stale data**",
            "**Backup health** and **Backup jobs** headers show **Poll failed**",
            "**Poll failed · <age>** or **Poll failed**",
            "### Infrastructure Map",
            "**Some map collections failed.**",
            "**Some map collections failed and other readings are stale.**",
            "**POLL ERR**",
            "**Collection error · <age>**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide_norm)

    def test_truenas_vsphere_alert_errors_and_docker_registry_budget_match_source(
        self,
    ) -> None:
        guide_norm = " ".join(METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8").split())
        resource_staleness_src = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        truenas_model_src = (
            ROOT / "frontend-modern/src/features/truenas/truenasPageModel.ts"
        ).read_text(encoding="utf-8")
        vmware_model_src = (
            ROOT / "frontend-modern/src/features/vmware/vmwarePageModel.ts"
        ).read_text(encoding="utf-8")
        docker_budget_src = (
            ROOT / "internal/dockeragent/registry_check_budget.go"
        ).read_text(encoding="utf-8")

        self.assertIn(
            "export const PROVIDER_COLLECTION_ERROR_LABEL = 'Collection error';",
            resource_staleness_src,
        )
        self.assertIn("hasUnrelatedImpairedSourceFor(resource, targetSource", resource_staleness_src)
        self.assertIn("staleNotice ? 'Stale data' : undefined", truenas_model_src)
        self.assertIn("staleNotice ? 'Stale data' : undefined", vmware_model_src)
        self.assertIn("dockerRegistryCheckCycleBudget = 2 * time.Minute", docker_budget_src)
        self.assertIn("dockerRegistryCheckTimeout = 60 * time.Second", docker_budget_src)
        self.assertIn('errCollectCycleIncomplete = errors.New("docker collection cycle incomplete")', docker_budget_src)

        for phrase in (
            "In **TrueNAS → Health Alerts** and **VMware / vSphere → Health Signals**",
            "explicit provider collection failures (`error`, `failed`, or `unauthorized`)",
            "without borrowing an unrelated impaired source's aggregate `telemetry_stale` age when `lastSeen` is absent",
            "Both `collection error` and `stale data` match affected alert rows in search",
            "registry image-update lookups share a 2-minute per-cycle budget (capped at 60 seconds per lookup)",
            "deferred to a later cycle and leave the container's update status unknown while still reporting the container",
            "fails the cycle instead of sending a partial report so Pulse keeps the last complete inventory",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide_norm)


if __name__ == "__main__":
    unittest.main()
