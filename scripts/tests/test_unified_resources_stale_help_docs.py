#!/usr/bin/env python3
"""Bind Unified Resources Help vSphere and Map stale-reading banners to live frontend source.

Documentation consistency checks only, not live vSphere or Infrastructure Map runtime tests.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def doc_text(rel: str) -> str:
    return (ROOT / rel).read_text(encoding="utf-8")


def norm(text: str) -> str:
    return " ".join(text.split())


class UnifiedResourcesStaleHelpDocsTest(unittest.TestCase):
    def test_unified_resources_mirror_matches_canonical_doc(self):
        self.assertEqual(
            doc_text("docs/UNIFIED_RESOURCES.md"),
            doc_text("frontend-modern/public/docs/UNIFIED_RESOURCES.md"),
        )

    def test_unified_resources_documents_vsphere_tab_stale_banners(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**VMware vSphere Overview, Storage, Networks, and Activity**",
            "**Some vSphere health readings are stale**",
            "**vSphere → Storage** (`/vmware/storage`, **Some vSphere datastore readings are stale.**)",
            "**vSphere → Networks** (`/vmware/networks`, **Some vSphere network readings are stale.**)",
            "**vSphere → Activity** (`/vmware/activity`, **Some vSphere activity readings are stale.**)",
            "hiding when filters narrow to current-only rows, on agent-only staleness, or when live vCenter polling recovers",
            "**Some vSphere datastore collections failed.**",
            "**Some vSphere network collections failed.**",
            "**Some vSphere activity collections failed.**",
            "point to the affected vCenter connections in Settings, so a stale source cannot hide a failed one",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        self.assertIn(
            "Some vSphere datastore readings are stale.",
            doc_text("frontend-modern/src/features/vmware/VsphereDatastoresTable.tsx"),
        )
        self.assertIn(
            "Some vSphere datastore collections failed.",
            doc_text("frontend-modern/src/features/vmware/VsphereDatastoresTable.tsx"),
        )
        self.assertIn(
            "Some vSphere network readings are stale.",
            doc_text("frontend-modern/src/features/vmware/VsphereNetworksTable.tsx"),
        )
        self.assertIn(
            "Some vSphere network collections failed.",
            doc_text("frontend-modern/src/features/vmware/VsphereNetworksTable.tsx"),
        )
        self.assertIn(
            "Some vSphere activity readings are stale.",
            doc_text("frontend-modern/src/features/vmware/VsphereActivityTable.tsx"),
        )
        self.assertIn(
            "Some vSphere activity collections failed.",
            doc_text("frontend-modern/src/features/vmware/VsphereActivityTable.tsx"),
        )

    def test_unified_resources_documents_infrastructure_map_stale_banners(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Infrastructure Map** (`/map`)",
            "**Some map readings are stale.**",
            "**Map readings are stale.**",
            "**By host** and **By role** layouts",
            "prevents affected tiles from showing a green **Healthy** dot",
            "avoids leaking resource names under **Hide names**",
            "clears automatically on live recovery",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        map_surface = doc_text(
            "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        )
        for marker in (
            "headline: 'Map readings are stale.'",
            "headline: 'Some map readings are stale.'",
            "hasStaleMapResourceTelemetry",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, map_surface)

    def test_unified_resources_documents_stale_standalone_vm_shutdowns(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Standalone VMs (`/standalone/vms`):**",
            "On **Machines → VMs**, stale VMs, including guests last reported stopped",
            "join **Attention** instead of **Running** or **Stopped**",
            "appending `· Stale` to the status label",
            "withhold live CPU, memory, disk I/O, and network utilization for VMs last reported stopped",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        vm_model = doc_text(
            "frontend-modern/src/features/standalone/standaloneVmTableModel.ts"
        )
        for marker in (
            "isStandaloneVMLastReportedStopped",
            "if (isStandaloneVMSourceImpaired(resource, parentHost, nowMs)) return 'attention';",
            "if (isStandaloneVMLastReportedStopped(resource)) return 'stopped';",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vm_model)

        vm_table = doc_text(
            "frontend-modern/src/features/standalone/StandaloneVirtualMachinesTable.tsx"
        )
        for marker in (
            "const isStopped = () => isStandaloneVMLastReportedStopped(vm);",
            "`${stateLabel()} · Stale`",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vm_table)

    def test_unified_resources_documents_stale_vsphere_host_power_qualifier(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "In the **vSphere → Overview** ESXi hosts table, stale rows keep the last reported power state visible next to the stale notice without a green current-power dot:",
            "desktop shows a muted dot for a stale powered-on state with **Last reported** beneath the power label",
            "narrow screens show `Last power: <state>` inline beneath the host name",
            "restoring the current state cue on the first fresh snapshot",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        hosts_table = doc_text(
            "frontend-modern/src/features/vmware/VsphereHostsTable.tsx"
        )
        for marker in (
            "const powerLabelIsRetained = () =>",
            "staleNotice() && powerVariant() === 'success' ? 'muted' : powerVariant();",
            "Last power: {powerLabel()}",
            "Last reported",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, hosts_table)

    def test_unified_resources_documents_docker_compose_health_truthfulness(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Docker Compose Applications** (`/docker/applications`): **Some Compose application readings are stale.**",
            "shows a green **Healthy** pill only when every container is running and confirms a Docker healthcheck",
            "the row shows **Running** under the **Running normally** filter (compact **Running**)",
            "stay under **Attention** (showing `<N> needs attention` / `<N> need attention` or the amber stale cue)",
            "neutral **Not all running** status (compact **Not all up**, detail `Not all containers report running.`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        docker_apps = doc_text(
            "frontend-modern/src/features/docker/DockerApplications.tsx"
        )
        for marker in (
            "label: 'Running normally'",
            "compactLabel: 'Running'",
            "label: 'Not all running'",
            "compactLabel: 'Not all up'",
            "status === 'other' ? 'Not all running' : allHealthy ? 'Healthy' : 'Running'",
            "status === 'other' ? 'Not all containers report running.' : statusLabel",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, docker_apps)

        compose_model = doc_text(
            "frontend-modern/src/features/docker/dockerComposeApplication.ts"
        )
        for marker in (
            "export function summarizeComposeContainers(app: DockerComposeApplication)",
            "allRunning &&= variant === 'success';",
            "allHealthy &&= variant === 'success' && label === 'Healthy';",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, compose_model)

    def test_unified_resources_documents_stale_docker_host_drawer(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Docker host drawer** (`/docker/hosts`): Stale or collection-errored Docker hosts no longer show a green **Online** status dot in the drawer header across the **Overview** and **Manage** tabs",
            "surfaces the stale or collection-error notice at the top",
            "`Docker collection error. Showing its history only.` or `No recent report. Showing its history only.`",
            "lifts non-offline danger states into **Observed state**",
            "leaves unreported Network I/O directions unfabricated rather than showing `0 B/s`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        host_drawer = doc_text(
            "frontend-modern/src/features/docker/DockerHostDrawer.tsx"
        )
        self.assertIn(
            "applyDockerSourceFreshness(props.host, getSimpleStatusIndicator(props.host.status))",
            host_drawer,
        )

        host_overview = doc_text(
            "frontend-modern/src/features/docker/DockerHostDrawerOverview.tsx"
        )
        for marker in (
            "<DockerStaleReadingsNotice notice={staleNotice()} />",
            "'Docker collection error. Showing its history only.'",
            "'No recent report. Showing its history only.'",
            "liveReadingsAvailable={!liveReadingsWithheld()}",
            "formatObservedSpeed(props.host.network?.rxBytes)",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, host_overview)

    def test_unified_resources_documents_stale_docker_application_service_checks(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "Attached **Service checks** on a Compose application never show a green dot or green result text when their latest probe reading is stale (**Stale reading**), lacks a poll interval or validity window (**Freshness unknown**), or reports an indeterminate, degraded, or disagreed outcome",
            "Red and amber failure pills stay ahead of staleness while keeping last measured latency and hover details visible.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        docker_apps = doc_text(
            "frontend-modern/src/features/docker/DockerApplications.tsx"
        )
        for marker in (
            "label: 'Stale reading'",
            "label: 'Freshness unknown'",
            "check.probeOutcome === 'indeterminate'",
            "check.aggregateState === 'degraded'",
            "check.disagreement === true",
            "if (outcome === 'danger' || outcome === 'warning') return outcome;",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, docker_apps)

    def test_unified_resources_documents_vsphere_health_read_failure_and_empty_state(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "On **vSphere → Overview** and **vSphere → Health** (`/vmware/health`), if the separate Health read fails",
            "keeps the host overview and any retained alarms visible",
            "**Could not refresh vSphere health signals** (`New alarms may be missing, and older alarms may still be listed.`)",
            "with a **Retry health read** action until a Health read succeeds",
            "replaces **No active vSphere health signals** with **No vSphere health signals in the available readings** (`Pulse cannot confirm whether there are new alarms.`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        vmware_surface = doc_text(
            "frontend-modern/src/features/vmware/VmwarePageSurface.tsx"
        )
        for marker in (
            "retainReadError: tab === 'health'",
            'actionLabel="Retry health read"',
            "Could not refresh vSphere health signals",
            "New alarms may be missing, and older alarms may still be listed.",
            "'No vSphere health signals in the available readings'",
            "'No active vSphere health signals'",
            "'Pulse cannot confirm whether there are new alarms.'",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vmware_surface)

    def test_unified_resources_documents_vsphere_degraded_collection_and_search(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Some vSphere collections failed**",
            "**Some vSphere collection sources are degraded**",
            "`New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.`",
            "ESXi host rows whose vCenter source is in an error state display **Collection error** beneath the host name",
            "while pending or unknown vCenter sightings without an error stay quiet instead of showing **Stale data**",
            "vSphere host, datastore, network, and VM search indexes stale labels and vCenter collection-error messages.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        vmware_surface = norm(
            doc_text("frontend-modern/src/features/vmware/VmwarePageSurface.tsx")
        )
        for marker in (
            "Some vSphere collections failed",
            "Some vSphere collection sources are degraded",
            "New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vmware_surface)

        hosts_table = doc_text(
            "frontend-modern/src/features/vmware/VsphereHostsTable.tsx"
        )
        for marker in (
            "? 'Collection error'",
            "notice.kind === 'error' ? 'collection error' : ''",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, hosts_table)

        vmware_display = doc_text("frontend-modern/src/utils/vmwareDisplay.ts")
        for marker in (
            "const QUIET_VMWARE_SOURCE_STATUSES = new Set(['pending', 'unknown']);",
            "if (QUIET_VMWARE_SOURCE_STATUSES.has(status) && !error) return null;",
            "hasUnrelatedImpairedSourceFor(resource, 'vmware-vsphere'",
            "if (!healthStale || hasUnrelatedImpaired) return null;",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vmware_display)

    def test_unified_resources_documents_vsphere_table_row_collection_error(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "Datastore, network, and activity rows from that connection show **Collection error** beneath the name with the last reading age (`Collection error · <age>`), matching the ESXi host rows,",
            "the activity drawer heads its notice **Collection error.**",
            "while rows whose readings only aged out keep **Stale data · <age>**.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        helpers = doc_text("frontend-modern/src/features/vmware/vsphereStaleHelpers.tsx")
        for marker in (
            "const VSPHERE_COLLECTION_ERROR_LABEL = 'Collection error';",
            "collectionFailed ? VSPHERE_COLLECTION_ERROR_LABEL : 'Stale data'",
            "age ? `${label} · ${age}` : label",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, helpers)

        for table, marker in (
            ("VsphereDatastoresTable.tsx", "getVsphereRowStaleLabel(issue()?.staleCollectionFailed)"),
            ("VsphereNetworksTable.tsx", "getVsphereRowStaleLabel(issue()?.staleCollectionFailed)"),
            ("VsphereActivityTable.tsx", "isVsphereCollectionFailure(activity.resource)"),
            ("VsphereActivityTable.tsx", "getVsphereRowStaleLabel(isVsphereCollectionFailure(props.activity.resource))"),
        ):
            with self.subTest(table=table, marker=marker):
                self.assertIn(marker, doc_text(f"frontend-modern/src/features/vmware/{table}"))

    def test_unified_resources_documents_truenas_stale_and_drawer_qualification(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**TrueNAS Overview, Storage, Protection, and Drawers**",
            "**TrueNAS collection failed** instead identifies an explicit error, failure, or unauthorized source status",
            "Initial discovery stays quiet unless backend health explicitly marks the reading stale.",
            "Storage search matching stale labels and collection-error text",
            "backend health staleness (`verdict: stale` or `telemetry_stale`) includes report-age detail",
            "positive green status tones are demoted to neutral while last-reported values and warning or danger tones remain visible",
            "hybrid appliances with a connected Pulse agent keep live agent host metrics flowing when only the TrueNAS API stalled unless backend health marked the system stale",
            "**Some TrueNAS storage collections failed.** or **Some TrueNAS protection collections failed.** when an owning system reports an explicit collection failure (`error`, `failed`, or `unauthorized`), ending `Check the affected TrueNAS connections in Settings.`",
            "**Some TrueNAS storage readings are stale.** or **Some TrueNAS protection readings are stale.** when readings went quiet without a reported failure",
            "A system with both failed and stale rows is listed only under the failure banner",
            "identically named appliances are labelled `<name> (<connection ID>)`",
            "**TrueNAS → Services** (`/truenas/services`), **TrueNAS → Apps** (`/truenas/apps`), **TrueNAS → VMs** (`/truenas/vms`), and **TrueNAS → Shares** (`/truenas/shares`) apply the same filter-aware split above their tables",
            "**Some TrueNAS service collections failed.**, **Some TrueNAS app collections failed.**, **Some TrueNAS VM collections failed.**, or **Some TrueNAS share collections failed.**",
            "**Some TrueNAS service readings are stale.**, **Some TrueNAS app readings are stale.**, **Some TrueNAS VM readings are stale.**, or **Some TrueNAS share readings are stale.**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        for source, markers in (
            (
                "frontend-modern/src/features/truenas/TrueNASTableFrame.tsx",
                (
                    "export type TrueNASInventoryFreshnessKind = 'services' | 'apps' | 'vms' | 'shares';",
                    "services: ['service', 'service states, boot settings, and process details'],",
                    "apps: ['app', 'app states, resource usage, container counts, and update indicators'],",
                    "vms: ['VM', 'VM states and configuration details'],",
                    "shares: ['share', 'share states, paths, access settings, and client rules'],",
                    "`Some TrueNAS ${copy()[0]} collections failed.`",
                    "`Some TrueNAS ${copy()[0]} readings are stale.`",
                    "Check the affected TrueNAS connections in Settings.",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASServicesTable.tsx",
                (
                    'freshnessKind="services"',
                    "freshness={displayedFreshness()}",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASAppsTable.tsx",
                (
                    'freshnessKind="apps"',
                    "freshness={displayedFreshness()}",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASVirtualMachinesTable.tsx",
                (
                    'freshnessKind="vms"',
                    "freshness={displayedFreshness()}",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASNetworkSharesTable.tsx",
                (
                    'freshnessKind="shares"',
                    "freshness={displayedFreshness()}",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx",
                (
                    'data-testid="truenas-storage-collection-notice"',
                    "<strong>Some TrueNAS storage collections failed.</strong>",
                    'data-testid="truenas-storage-stale-notice"',
                    "<strong>Some TrueNAS storage readings are stale.</strong>",
                    "Check the affected TrueNAS connections in Settings.",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx",
                (
                    'data-testid="truenas-protection-collection-banner"',
                    "<strong>Some TrueNAS protection collections failed.</strong>",
                    'data-testid="truenas-protection-stale-banner"',
                    "<strong>Some TrueNAS protection readings are stale.</strong>",
                    "Check the affected TrueNAS connections in Settings.",
                ),
            ),
            (
                "frontend-modern/src/features/truenas/truenasPageModel.ts",
                (
                    "existing.kind = 'collection-error';",
                    "? `${item.name} (${rawSuffix})`",
                ),
            ),
        ):
            normalized_source = norm(doc_text(source))
            for marker in markers:
                with self.subTest(source=source, marker=marker):
                    self.assertIn(marker, normalized_source)

        surface_tsx = doc_text(
            "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
        )
        for marker in (
            'data-testid="truenas-overview-stale-notice"',
            'data-testid="truenas-overview-collection-notice"',
            "if (status === 'pending' && !getResourceStaleness(resource)) return null;",
        ):
            with self.subTest(surface_marker=marker):
                self.assertIn(marker, surface_tsx)

        dataset_state_ts = doc_text(
            "frontend-modern/src/utils/truenasDatasetState.ts"
        )
        for marker in (
            "entry.code === 'telemetry_stale'",
            "health.verdict !== 'stale'",
            "(last report ${age} ago)",
            "No TrueNAS report for ${age} — showing the last values received.",
        ):
            with self.subTest(dataset_state_marker=marker):
                self.assertIn(marker, dataset_state_ts)

        drawer_model_ts = doc_text(
            "frontend-modern/src/components/Infrastructure/resourceDetailDrawerTrueNASModel.ts"
        )
        for marker in (
            "withoutStaleSuccessTones",
            "detailRow.tone === 'success' ? { ...detailRow, tone: 'default' } : detailRow",
        ):
            with self.subTest(drawer_model_marker=marker):
                self.assertIn(marker, drawer_model_ts)

        history_model_ts = doc_text(
            "frontend-modern/src/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel.ts"
        )
        for marker in (
            "getRetainedTrueNASReading",
            "getResourceSourceHealth(resource, 'agent') === 'connected'",
            "!getResourceStaleness(resource)",
        ):
            with self.subTest(history_model_marker=marker):
                self.assertIn(marker, history_model_ts)

    def test_unified_resources_documents_proxmox_ceph_pmg_and_disk_stale_qualification(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Proxmox VE Overview** (`/proxmox/overview`): **Some Proxmox VE collections failed.**",
            "an explicit failure (`error`, `failed`, or `unauthorized`)",
            "**Some Proxmox VE readings are stale.** qualifies retained values",
            "Both warnings can appear together for different readings and clear independently as VE recovers.",
            "Pending discovery without an error and linked-agent-only stalls do not trigger a VE warning.",
            "Physical disk freshness also honours backend health staleness (`verdict: stale` or `telemetry_stale`), while ignoring availability-only staleness when the disk's primary telemetry source is online.",
            "On **Proxmox → Ceph**, failed polls show **Poll failed** (`Poll failed · <age>` when report age is known) beneath the cluster name and switch affected **Healthy** or **Unknown** rows and drawer headers to amber **Poll failed** while preserving worse **Warning** and **Critical** verdicts. Quiet or backend health-stale clusters keep **Stale data** / `Stale · <age>` and amber **Stale**, initial `pending` clusters stay out of **Stale**, Ceph search matches `poll failed`, `collection error`, and `stale data`, and all-running MON/MGR **Services** rows demote from bright green to neutral inside stale Ceph drawers while keeping last-reported values visible.",
            "On **Proxmox → Mail Gateway**, failed connections show **Poll failed** without using the attempt time as a reading.",
            "For other collection errors and backend health staleness, the table and drawer show the report age when known.",
            "The view keeps error details searchable, keeps pending or unrelated stalls quiet, and demotes stale cluster node dots from green to neutral.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        pve_surface = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxPageSurface.tsx"
        )
        self.assertIn(
            "summarizeProxmoxVeReadings(pveNodes, guests, getProxmoxVeReadingIssue)",
            pve_surface,
        )
        self.assertIn(
            "COLLECTION_ERROR_NODE_CONNECTIONS = new Set(['error', 'failed', 'unauthorized'])",
            doc_text("frontend-modern/src/utils/status.ts"),
        )
        pve_summary = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxVeStaleSummary.ts"
        )
        for marker in (
            "export const getProxmoxVeReadingIssue",
            "COLLECTION_ERROR_NODE_CONNECTIONS.has(sourceStatus)",
            "COLLECTION_ERROR_NODE_CONNECTIONS.has(connHealth)",
            "if (sourceStatus === 'stale') return 'stale';",
            "!hasUnrelatedImpairedSourceFor(resource, 'proxmox')",
            "IMPAIRED_PROXMOX_SOURCE_STATUSES.has(connHealth)",
        ):
            with self.subTest(pve_marker=marker):
                self.assertIn(marker, pve_summary)

        ceph_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxCephTable.tsx"
        )
        self.assertIn("staleNotice ? 'stale data' : undefined", ceph_table)
        self.assertIn(
            "staleNotice?.kind === 'collection-error' ? 'collection error' : undefined",
            ceph_table,
        )

        ceph_model = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxCephClusterDrawerModel.ts"
        )
        for marker in (
            "if (status === 'pending' && !error) return null;",
            "`Poll failed · ${age}`",
            "'Poll failed'",
            "`Stale · ${age}`",
            "'Stale data'",
            "if (service.running >= service.total) return isStale ? 'default' : 'success';",
        ):
            with self.subTest(ceph_marker=marker):
                self.assertIn(marker, ceph_model)

        disk_pres = doc_text(
            "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        )
        for marker in (
            "const healthStale = getResourceStaleness(resource);",
            "const staleAvailabilityOnly =",
            "if (healthStale && !staleAvailabilityOnly)",
        ):
            with self.subTest(disk_marker=marker):
                self.assertIn(marker, disk_pres)

    def test_unified_resources_documents_failed_poll_and_kubernetes_collection_row_labels(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "affected storage pool rows show **Poll failed** with the last reading age when known (without hiding the pool state or an open alert, and keeping the reported poll error in the expanded row)",
            "affected physical disk rows and linked guest physical disks show **Poll failed** instead of **Stale** or **Stale data** (with the last reading age when known and without hiding **Replace Now** or **Needs Attention**), while the expanded disk drawer leads with **Poll failed.** and the reported poll error.",
            "rows whose Proxmox VE source reports an explicit collection failure show **Poll failed** (`Poll failed · <age>` when an age is known) instead of **Stale** or **Stale data**, matching `poll failed` in search without hiding **Failed** job verdicts or quiet **Stale** controls.",
            "On Kubernetes clusters, nodes, pods, and deployments whose Kubernetes source is in collection error or degraded state, rows show the specific **Collection error** or **Collection degraded** status label with a live age derived from `sourceStatus.kubernetes.lastSeen` (rather than a generic **Degraded** label or a duplicate inline freshness cue)",
            "keep native non-healthy statuses (`NotReady`, `CrashLoopBackOff`, `Failed`, `Pending`, `Unschedulable`, `Offline`, and replica shortfalls) visible alongside the inline freshness cue",
            "include `Last Kubernetes report: <age> ago.` in open drawer notices without borrowing unrelated `health.telemetry_stale` ages.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        pool_row = doc_text(
            "frontend-modern/src/features/storageBackups/rowPresentation.ts"
        )
        self.assertIn("const STORAGE_POOL_POLL_FAILED = 'Poll failed';", pool_row)

        disk_pres = doc_text(
            "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        )
        self.assertIn("export const PHYSICAL_DISK_POLL_FAILED = 'Poll failed';", disk_pres)

        repl_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        )
        for marker in (
            "`Poll failed · ${age}`",
            "compactBadge: collectionFailed ? 'Poll failed' : 'Stale'",
        ):
            with self.subTest(repl_marker=marker):
                self.assertIn(marker, repl_table)

        k8s_model = doc_text(
            "frontend-modern/src/features/kubernetes/kubernetesPageModel.ts"
        )
        k8s_staleness = doc_text(
            "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        )
        for marker in (
            "KUBERNETES_COLLECTION_DEGRADED_LABEL",
            "KUBERNETES_COLLECTION_ERROR_LABEL",
            "getKubernetesSourceFreshnessNotice,",
        ):
            with self.subTest(k8s_marker=marker):
                self.assertIn(marker, k8s_model)
        for marker in (
            "getResourceSourceStatus(resource, 'kubernetes')?.lastSeen",
            "resolveResourceStaleAge(k8sLastSeen, null, nowMs)",
            "Last Kubernetes report: ${age} ago.",
        ):
            with self.subTest(k8s_staleness_marker=marker):
                self.assertIn(marker, k8s_staleness)

    def test_unified_resources_documents_docker_collection_error_banners_and_cues(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Docker Swarm, Images, Storage, and Networks** (`/docker/swarm`, `/docker/images`, `/docker/storage`, `/docker/networks`)",
            "**Some Compose application collections failed.**",
            "**Some Docker Swarm collections failed.**",
            "**Some Docker image collections failed.**",
            "**Some Docker storage collections failed.**",
            "**Some Docker network collections failed.**",
            "show **Collection error** (`Collection error · <age>` when a valid Docker `lastSeen` timestamp is present, without adopting unrelated `health.telemetry_stale` ages) instead of **Stale data**",
            "on narrow phone viewports the inline cue stacks below the row name so long names remain readable",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        self.assertIn(
            "Some Compose application collections failed.",
            doc_text("frontend-modern/src/features/docker/DockerApplications.tsx"),
        )
        native_shared = doc_text(
            "frontend-modern/src/features/docker/DockerNativeTableShared.tsx"
        )
        for marker in (
            'collectionHeading="Some Docker storage collections failed."',
            'collectionHeading="Some Docker Swarm collections failed."',
            "Collection error{props.age ?",
        ):
            with self.subTest(native_marker=marker):
                self.assertIn(marker, native_shared)
        self.assertIn(
            'collectionHeading="Some Docker image collections failed."',
            doc_text("frontend-modern/src/features/docker/DockerImagesTable.tsx"),
        )
        self.assertIn(
            'collectionHeading="Some Docker network collections failed."',
            doc_text("frontend-modern/src/features/docker/DockerNetworksTable.tsx"),
        )
        staleness = doc_text(
            "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        )
        self.assertIn("export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';", staleness)

    def test_unified_resources_documents_proxmox_backups_collection_error_banners_and_cues(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Proxmox Backups** (`/proxmox/backups`)",
            "**Some Proxmox backup collections failed.**",
            "**Some Proxmox backup readings are stale.**",
            "**Backup health** and **Backup jobs** headers add `· Poll failed` when any affected backup source failed collection (or `· Stale data` when only quiet sources remain)",
            "Affected **Coverage** and **By date** rows and open drawer headers show **Poll failed** (`Poll failed · <age>` when a failed source has a prior reading, dating failed-poll badges strictly from failed sources so a quiet sibling never invents an age for a never-read failure, and `Poll failed` on compact phone layouts)",
            "Expanded **Coverage** and **By date** drawer warnings lead with `Poll failed.` for collection failures while keeping `Readings are stale.` (Coverage) and `Source telemetry is stale.` (By date) for quiet staleness",
            "search in both tables matches `poll failed`, `collection error`, and `stale data`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        backups_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        )
        for marker in (
            "Some Proxmox backup collections failed.",
            "Some Proxmox backup readings are stale.",
        ):
            with self.subTest(backups_marker=marker):
                self.assertIn(marker, backups_table)

        backups_shared = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxBackupsTableShared.tsx"
        )
        self.assertIn(
            "{props.kind === 'collection-error' ? '· Poll failed' : '· Stale data'}",
            backups_shared,
        )

        backups_staleness = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        )
        for marker in (
            "`Poll failed · ${age}`",
            "compactBadge: collectionFailed ? 'Poll failed' : 'Stale'",
            "'poll failed collection error collection failed stale stale data'",
        ):
            with self.subTest(staleness_marker=marker):
                self.assertIn(marker, backups_staleness)

        coverage_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxCoverageTable.tsx"
        )
        for marker in ("? 'Poll failed.'", ": 'Readings are stale.'"):
            with self.subTest(coverage_marker=marker):
                self.assertIn(marker, coverage_table)

        recoverable_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxRecoverableTable.tsx"
        )
        for marker in ("? 'Poll failed.'", ": 'Source telemetry is stale.'"):
            with self.subTest(recoverable_marker=marker):
                self.assertIn(marker, recoverable_table)

    def test_unified_resources_documents_server_clock_anchored_staleness(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Server-anchored staleness clocks:**",
            "across Machines, Standalone VMs, workload tables and drawers, storage pools, physical disks and the Infrastructure Map use the Pulse server's clock",
            "cannot mark live resources as stale or change the reported silence age",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        clock_src = doc_text("frontend-modern/src/utils/relativeTimeClock.ts")
        for marker in (
            "SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500",
            "SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500",
            "export function useServerClockOffsetMs()",
            "export function getServerNow()",
        ):
            with self.subTest(clock_marker=marker):
                self.assertIn(marker, clock_src)

        for rel in (
            "frontend-modern/src/features/platformPage/resourceStaleness.ts",
            "frontend-modern/src/features/platformPage/staleSourceSummary.ts",
            "frontend-modern/src/features/standalone/standaloneStaleness.ts",
            "frontend-modern/src/features/storageBackups/storageStaleAge.ts",
            "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx",
        ):
            with self.subTest(helper=rel):
                self.assertIn("getServerNow", doc_text(rel))


if __name__ == "__main__":
    unittest.main()
