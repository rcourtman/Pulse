#!/usr/bin/env python3
"""Bind Proxmox, vSphere, Kubernetes, Docker stale-reading, Availability nav, and agent opt-out Help to live source.

Documentation consistency checks only, not live Proxmox, vSphere, Kubernetes, Docker, or agent runtime tests.
"""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]


def doc_text(rel: str) -> str:
    return (ROOT / rel).read_text(encoding="utf-8")


def norm(text: str) -> str:
    return " ".join(text.split())


class StaleReadingAndAgentHelpDocsTest(unittest.TestCase):
    def test_faq_documents_top_level_availability_navigation(self):
        faq = doc_text("docs/FAQ.md")
        section = norm(
            faq.split("### How is navigation organised in Pulse v6?\n", 1)[1].split(
                "\n### ", 1
            )[0]
        )
        for phrase in (
            "**Availability** (`/availability`)",
            "website, service, device, and TLS certificate checks",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)
        self.assertNotIn("Push checks", section)

        layout = doc_text("frontend-modern/src/AppLayout.tsx")
        for marker in (
            "id: 'availability'",
            "label: 'Availability'",
            "route: ROOT_AVAILABILITY_PATH",
            "tooltip: 'Website, service, device, and TLS certificate checks'",
        ):
            self.assertIn(marker, layout)

    def test_faq_documents_proxmox_node_reading_status_badges(self):
        faq = doc_text("docs/FAQ.md")
        section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Proxmox nodes**",
            "beside the node name on both desktop and phones",
            "withholding live metrics and uptime when readings are not current",
            "**Offline** (a failed Proxmox read does not prove the host is powered off)",
            "**Stale · API error**",
            "**Stale · Degraded**",
            "**Stale** (Pulse has no recent Proxmox readings)",
            "**Degraded** (a node warning with current Proxmox readings)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        table = doc_text("frontend-modern/src/features/proxmox/ProxmoxNodesTable.tsx")
        for marker in (
            "Offline in Pulse. A failed Proxmox read does not prove the host is powered off.",
            "label: 'Stale · API error'",
            "label: 'Stale · Degraded'",
            "Pulse has no recent Proxmox readings.",
            "label: 'Degraded'",
            "const showReadings = () => readingState().variant === 'success';",
        ):
            self.assertIn(marker, table)

    def test_faq_documents_proxmox_ceph_stale_readings(self):
        faq = doc_text("docs/FAQ.md")
        ceph_section = norm(
            faq.split("### Does Pulse monitor Ceph?\n", 1)[1].split("\n### ", 1)[0]
        )
        stale_banner = (
            "Health, monitors, OSDs, pools and capacity are last known, not current."
        )
        for phrase in (
            "**Proxmox → Ceph**",
            "**Monitors** shows how many reported daemons are running",
            "a topology count when that is all Pulse received, or **Not reported**",
            "These counts do not establish quorum membership.",
            "isolate unrecognised-health clusters with the **Unknown** status filter",
            "**Some Ceph cluster readings are stale.**",
            f"`{stale_banner}`",
            "They hide when active filters narrow to current-only clusters or live readings recover",
            "marks failed polls **Poll failed** (or `Poll failed · <age>` when the last reading age is known)",
            "quiet clusters **Stale data** (`Stale · <age>`) beneath the cluster name on both desktop and phones",
            "switches affected **Healthy** or **Unknown** rows and drawer headers to amber **Poll failed** or **Stale**",
            "out of **Healthy** into **Warning**",
            "keeping worse **Warning** and **Critical** verdicts visible",
            "[No data showing?](#no-data-showing)",
        ):
            with self.subTest(section="Does Pulse monitor Ceph?", phrase=phrase):
                self.assertIn(phrase, ceph_section)

        no_data_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Proxmox Ceph clusters** (`/proxmox/ceph`)",
            "**Some Ceph cluster readings are stale.**",
            f"`{stale_banner}`",
            "hiding when filters narrow to current-only clusters or live readings recover",
            "Affected rows show **Poll failed** (`Poll failed · <age>`) for failed polls and **Stale data** (`Stale · <age>`) for quiet clusters beneath the cluster name on desktop and phones",
            "moving affected **Healthy** or **Unknown** clusters out of **Healthy** into **Warning** with an amber **Poll failed** or **Stale** indicator (repeated in the open drawer header)",
            "keeping worse **Warning** and **Critical** verdicts ahead of staleness",
            "`Ceph collection error`",
            "`No recent Ceph report`",
            "**Readings** under **Worth checking** (`Shown figures are last reported values.`)",
            "**Last collector** identifies **Proxmox VE** or **Host agent** when known",
            "withholds stale snapshot values as live chart readings until fresh Ceph readings arrive",
        ):
            with self.subTest(section="No data showing?", phrase=phrase):
                self.assertIn(phrase, no_data_section)

        model = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxCephClusterDrawerModel.ts"
        )
        for marker in (
            "`Poll failed · ${age}`",
            "'Poll failed'",
            "`Stale · ${age}`",
            "'Stale data'",
            "`Ceph collection error: ${error}${ageSuffix}`",
            "'No recent Ceph report'",
            "resource.ceph?.poolHealth?.source",
            "Last collector: ${collector}",
            "makeDetailRow('Readings', `${staleNotice.detail}. Shown figures are last reported values.`",
        ):
            self.assertIn(marker, model)

        table = doc_text("frontend-modern/src/features/proxmox/ProxmoxCephTable.tsx")
        self.assertIn(stale_banner, norm(table))
        for marker in (
            "type CephStatusFilter = 'all' | CephHealth;",
            "value: 'unknown',\n    label: 'Unknown',",
            "items={displayedCephFreshness().stale}",
            "sourceLabel: 'Ceph'",
            'data-testid="proxmox-ceph-stale-notice"',
            "Some Ceph cluster readings are stale.",
            "if (reported === 'critical') return 'critical';",
            "return getCephClusterStaleNotice(resource) ? 'warning' : reported;",
            "label: 'Stale'",
            "label: 'Poll failed'",
            "staleNotice.kind === 'collection-error' ? POLL_FAILED_INDICATOR : STALE_INDICATOR",
            "if (staleNotice && (reported === 'healthy' || reported === 'unknown')) {",
            'data-proxmox-ceph-stale="cluster"',
            "healthMessageCell(cluster, staleNotice())",
        ):
            self.assertIn(marker, table)

        drawer = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxCephClusterDrawer.tsx"
        )
        self.assertIn("liveReadingsAvailable={!staleNotice()}", drawer)

    def test_faq_documents_vsphere_datastore_stale_readings_and_unknown_capacity(self):
        faq = doc_text("docs/FAQ.md")
        section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**vSphere datastores**",
            "**Last reported inaccessible**",
            "**Stale data** beside the name, or **Collection error** when their vCenter connection reports a collection error",
            "`vCenter has not updated this datastore recently.`",
            "Missing or unreadable capacity displays as a dash (`—`), not `0%`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        table = doc_text("frontend-modern/src/features/vmware/VsphereDatastoresTable.tsx")
        model = doc_text("frontend-modern/src/features/vmware/vmwarePageModel.ts")
        history = doc_text(
            "frontend-modern/src/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel.ts"
        )
        stale_helpers = doc_text("frontend-modern/src/features/vmware/vsphereStaleHelpers.tsx")
        # The row label comes from the shared vSphere helper, which names
        # collection failures and keeps "Stale data" for aged-out readings.
        self.assertIn("getVsphereRowStaleLabel(issue()?.staleCollectionFailed)", table)
        self.assertIn("VSPHERE_COLLECTION_ERROR_LABEL = 'Collection error'", stale_helpers)
        self.assertIn("collectionFailed ? VSPHERE_COLLECTION_ERROR_LABEL : 'Stale data'", stale_helpers)
        self.assertIn("PlatformTableMetricFallback", table)
        self.assertIn("'Last reported inaccessible'", model)
        self.assertIn(
            "const subject = kind === 'host' ? 'host' : kind === 'vm' ? 'VM' : 'datastore';",
            history,
        )
        self.assertIn(
            "`vCenter has not updated this ${subject} recently.`",
            history,
        )

    def test_faq_documents_vsphere_host_and_network_stale_readings(self):
        faq = doc_text("docs/FAQ.md")
        section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**vSphere ESXi hosts and networks**",
            "**Stale data** beneath stale names",
            "Network rows from a vCenter connection that reports a collection error show **Collection error** with the last reading age instead of **Stale data**",
            "vSphere Activity rows from a vCenter connection with a collection error read **Collection error** instead",
            "**Last reported offline**",
            "**Worth checking** (**Readings**)",
            "`vCenter has not updated this host recently.`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        hosts_table = doc_text("frontend-modern/src/features/vmware/VsphereHostsTable.tsx")
        networks_table = doc_text("frontend-modern/src/features/vmware/VsphereNetworksTable.tsx")
        model = doc_text("frontend-modern/src/features/vmware/vmwarePageModel.ts")
        drawer_model = doc_text(
            "frontend-modern/src/components/Infrastructure/resourceDetailDrawerVmwareModel.ts"
        )
        shared_notice = doc_text("frontend-modern/src/utils/truenasDatasetState.ts")
        self.assertIn("getVmwareStaleNotice(host)", hosts_table)
        stale_helpers = doc_text("frontend-modern/src/features/vmware/vsphereStaleHelpers.tsx")
        self.assertIn("getVsphereRowStaleLabel(issue()?.staleCollectionFailed)", networks_table)
        self.assertIn("collectionFailed ? VSPHERE_COLLECTION_ERROR_LABEL : 'Stale data'", stale_helpers)
        self.assertIn("'Last reported offline'", model)
        self.assertIn("wrapRow('Readings', staleNotice.detail, { tone: 'warning' })", drawer_model)
        self.assertIn("badge: 'Stale data'", shared_notice)

    def test_faq_and_kubernetes_guide_document_kubernetes_stale_readings(self):
        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Kubernetes clusters, nodes, pods, Deployments and controllers**",
            "**Stale data**",
            "**Offline**, **NotReady**, **Unschedulable**, **Failed**, **CrashLoopBackOff**",
            "**Healthy** into **Attention** and **Nodes needing attention**",
            "`Showing the last Kubernetes report — no fresh update received recently.`",
            "[stale Kubernetes readings](KUBERNETES.md#stale-kubernetes-readings)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        k8s_doc = doc_text("docs/KUBERNETES.md")
        k8s_section = norm(k8s_doc.split("### Stale Kubernetes readings\n", 1)[1])
        for phrase in (
            "**Stale data**",
            "**Offline**, **NotReady**, **Unschedulable**, **Failed**, **CrashLoopBackOff**",
            "**Healthy** and appear under **Attention**",
            "**Nodes needing attention** on **Kubernetes → Overview**",
            "`Showing the last Kubernetes report — no fresh update received recently.`",
            "`Last error:`",
        ):
            with self.subTest(doc="KUBERNETES.md", phrase=phrase):
                self.assertIn(phrase, k8s_section)

        k8s_model = doc_text("frontend-modern/src/features/kubernetes/kubernetesPageModel.ts")
        k8s_detail = doc_text("frontend-modern/src/features/kubernetes/KubernetesRecordDetail.tsx")
        k8s_surface = doc_text("frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx")
        freshness = doc_text("frontend-modern/src/features/platformPage/resourceStaleness.ts")
        for marker in (
            "export const KUBERNETES_STALE_READINGS_LABEL = 'Stale data';",
            "'Showing the last Kubernetes report — no fresh update received recently.'",
            "Last error: ${sourceError}",
        ):
            self.assertIn(marker, freshness)
        for marker in (
            "if (hasStaleKubernetesReadings(resource) || hasImpairedKubernetesSource(resource)) {",
            "return 'degraded';",
        ):
            self.assertIn(marker, k8s_model)
        self.assertIn("KubernetesStaleDataCue", k8s_detail)
        self.assertIn('data-testid="kubernetes-stale-readings-notice"', k8s_detail)
        self.assertIn('title="Nodes needing attention"', k8s_surface)

    def test_help_documents_kubernetes_inventory_record_drawers_and_events_staleness(
        self,
    ):
        k8s_doc = doc_text("docs/KUBERNETES.md")
        k8s_section = norm(k8s_doc.split("### Stale Kubernetes readings\n", 1)[1])
        for phrase in (
            "**Autoscaling**, **Services**, **Networking**, **Storage**, **Configuration**, **Policy**, and **Events**",
            "**Active Alerts** on **Kubernetes → Overview**",
            "**Events**, rows keep their **Warning** and **Normal** severity dots",
            "Inventory table search matches the **Stale data** label and recorded Kubernetes source error text",
            "inline record drawer (ConfigMaps, Secrets, ServiceAccounts, RBAC, Policy and Events)",
            "`No Kubernetes report for <age> — showing the last values received.`",
            "`This alert reflects the last report received and may no longer be current.`",
        ):
            with self.subTest(doc="KUBERNETES.md", phrase=phrase):
                self.assertIn(phrase, k8s_section)

        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Autoscaling**, **Services**, **Networking**, **Storage**, **Configuration**, **Policy** and **Events**",
            "**Events** rows keep their **Warning** and **Normal** severity dots alongside the **Stale data** cue",
            "inventory search matches **Stale data** and recorded source errors",
            "expanded object and record drawers (including ConfigMaps, Secrets, ServiceAccounts, RBAC, Policy and Events)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        k8s_model = doc_text("frontend-modern/src/features/kubernetes/kubernetesPageModel.ts")
        k8s_detail = doc_text("frontend-modern/src/features/kubernetes/KubernetesRecordDetail.tsx")
        k8s_events = doc_text("frontend-modern/src/features/kubernetes/KubernetesEventsTable.tsx")
        for marker in (
            "export function mapKubernetesInventoryStatus(resource: Resource): StatusIndicator",
            "hasStaleKubernetesReadings(resource) ? KUBERNETES_STALE_READINGS_LABEL : undefined",
            "hasStaleKubernetesReadings(resource) ? getKubernetesSourceError(resource) : undefined",
        ):
            self.assertIn(marker, k8s_model)
        self.assertIn("<KubernetesStaleReadingsNotice resource={props.resource} />", k8s_detail)
        self.assertIn('staleScope="event"', k8s_events)
        for rel in (
            "frontend-modern/src/features/kubernetes/KubernetesAutoscalingTable.tsx",
            "frontend-modern/src/features/kubernetes/KubernetesServicesTable.tsx",
            "frontend-modern/src/features/kubernetes/KubernetesNetworkingTable.tsx",
            "frontend-modern/src/features/kubernetes/KubernetesStorageTable.tsx",
            "frontend-modern/src/features/kubernetes/KubernetesConfigTable.tsx",
            "frontend-modern/src/features/kubernetes/KubernetesPolicyTable.tsx",
        ):
            with self.subTest(source=rel):
                self.assertIn("mapKubernetesInventoryStatus", doc_text(rel))

    def test_help_documents_platform_alerts_and_vsphere_activity_staleness(self):
        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**vSphere Activity** (`/vmware/activity`) and **platform alert tables**",
            "**Health Signals** on **VMware → Overview** and **VMware → Health**",
            "**Health Alerts** on **TrueNAS → Overview**",
            "**Active Alerts** on **Docker → Overview** and **Kubernetes → Overview**",
            "VMware **Health Signals** and TrueNAS **Health Alerts** rows from a source reporting an explicit `error`, `failed`, or `unauthorized` collection failure likewise read **Collection error** with the live last-reading age when known rather than borrowing an unrelated impaired source's staleness age",
            "Kubernetes **Active Alerts** rows from a Kubernetes source reporting an explicit collection failure or degraded status read **Collection error** or **Collection degraded** with the live last-reading age derived strictly from the Kubernetes source's own `lastSeen` timestamp when valid rather than borrowing unrelated host-agent or resource-wide staleness ages",
            "`This alert reflects the last report received and may no longer be current.`",
            "`Activity records reflect the last report received and newer vCenter tasks or events may be missing.`",
            "search matches stale labels and collection errors on vSphere, TrueNAS and Docker alert/activity tables",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        truenas = norm(doc_text("docs/TRUENAS.md"))
        for phrase in (
            "**Health Alerts** on **TrueNAS → Overview** (`/truenas/overview`)",
            "**Critical**, **Warning**, and **Info** severity indicators",
            "show an amber **Stale data** cue beneath the affected resource name when polling is quiet",
            "or **Collection error** (`Collection error · <age>` when report age is known, without borrowing an unrelated impaired source's staleness age) when TrueNAS explicitly reports `error`, `failed`, or `unauthorized`",
            "match stale labels and collection-error text in search",
            "`This alert reflects the last report received and may no longer be current.`",
        ):
            with self.subTest(doc="TRUENAS.md", phrase=phrase):
                self.assertIn(phrase, truenas)

        unified = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "In **TrueNAS → Overview** **Health Alerts**, rows whose TrueNAS source reports an explicit collection failure (`error`, `failed`, or `unauthorized`) show **Collection error** (`Collection error · <age>` when report age is known, without borrowing an unrelated impaired source's staleness age) instead of **Stale data**, while keeping both `collection error` and `stale data` searchable.",
            "In **vSphere → Overview** and **vSphere → Health** **Health Signals**, rows whose vCenter source reports an explicit collection failure (`error`, `failed`, or `unauthorized`) likewise show **Collection error** (`Collection error · <age>` when report age is known, without borrowing an unrelated impaired source's staleness age) instead of **Stale data**, while keeping both `collection error` and `stale data` searchable.",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, unified)

        alerts_table = doc_text("frontend-modern/src/features/platformPage/PlatformAlertsTable.tsx")
        staleness = doc_text("frontend-modern/src/features/platformPage/resourceStaleness.ts")
        activity = doc_text("frontend-modern/src/features/vmware/VsphereActivityTable.tsx")
        for marker in (
            "getPlatformResourceStaleNotice(props.platform, incident.resource)",
            "data-platform-alert-stale={props.attrPrefix}",
            "This alert",
            "reflects the last report received and may no longer be",
            "current.",
        ):
            self.assertIn(marker, alerts_table)
        for marker in (
            "export const getPlatformResourceStaleNotice =",
            "PROVIDER_COLLECTION_ERROR_LABEL",
            "if (platform === 'kubernetes')",
            "KUBERNETES_COLLECTION_ERROR_LABEL",
            "KUBERNETES_COLLECTION_DEGRADED_LABEL",
            "getResourceSourceStatus(resource, 'kubernetes')?.lastSeen",
        ):
            with self.subTest(staleness_marker=marker):
                self.assertIn(marker, staleness)
        for marker in (
            'data-vsphere-activity-stale="true"',
            'data-testid="vsphere-activity-stale-readings-notice"',
            "Activity records reflect the last report",
            "received and newer vCenter tasks or events may be missing.",
        ):
            self.assertIn(marker, activity)
        for rel in (
            "frontend-modern/src/features/docker/dockerPageModel.ts",
            "frontend-modern/src/features/truenas/truenasPageModel.ts",
            "frontend-modern/src/features/vmware/vmwarePageModel.ts",
        ):
            with self.subTest(source=rel):
                src = doc_text(rel)
                self.assertIn("staleNotice?.label", src)
                self.assertIn("staleNotice?.detail", src)

    def test_faq_documents_docker_compose_and_swarm_stale_readings(self):
        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Docker Compose applications and Swarm**",
            "`/docker/applications` and `/docker/swarm`",
            "Services, Tasks, Nodes, Configs and Secrets",
            "**Stale data**",
            "**Failed**, **Rejected**, **Orphaned**, **Manager unreachable**, **Down**, **Drained**, **Update paused**, **Rolling back**, **Rollback paused**, and `0 / N running`",
            "Stale Compose applications move out of **Healthy** into **Attention**",
            "stale Swarm resources move out of **Healthy** into **Attention**",
            "`Showing the last Docker report — no fresh update received recently.`",
            "`No Docker report for <age> — showing the last values received.`",
            "`Docker collection error — showing the last report received.`",
            "`Last error:`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, faq_section)

        docker_model = doc_text("frontend-modern/src/features/docker/dockerPageModel.ts")
        docker_apps = doc_text("frontend-modern/src/features/docker/DockerApplications.tsx")
        docker_shared = doc_text("frontend-modern/src/features/docker/DockerNativeTableShared.tsx")
        for marker in (
            "export const DOCKER_STALE_READINGS_LABEL = 'Stale data';",
            "'Docker collection error — showing the last report received.'",
            "`No Docker report for ${age} — showing the last values received.`",
            "'Showing the last Docker report — no fresh update received recently.'",
            "Last error: ${sourceError}",
            "getNotice: DockerStaleNoticeReader = getDockerStaleNotice,",
            "if ((triad === 'online' || triad === 'unknown') && getNotice(resource)) {",
            "return 'degraded';",
        ):
            self.assertIn(marker, docker_model)
        self.assertIn("label: 'Attention'", docker_apps)
        self.assertIn('data-testid="docker-application-stale-notice"', docker_apps)
        self.assertIn('data-testid="docker-stale-readings-notice"', docker_shared)

    def test_unified_agent_aligns_external_probes_nav_and_proxmox_opt_out_preservation(
        self,
    ):
        agent_doc = doc_text("docs/UNIFIED_AGENT.md")
        probes = norm(
            agent_doc.split("## External Probes (Pro)\n", 1)[1].split("\n## ", 1)[0]
        )
        for phrase in (
            "Open **Settings → Monitoring → Availability checks**, or **Availability** once you have a check",
            "**Observation locations**",
            "**This Pulse server**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, probes)

        auto_update = norm(
            agent_doc.split("## Auto-Update\n", 1)[1].split("\n## ", 1)[0]
        )
        for phrase in (
            "Current installers preserve the selected agent's installed Proxmox setup choice during `--update`",
            "`--enable-proxmox=false`",
            "Older installers (including v6.8.0 and v6.9.0)",
            "passing `--disable-proxmox` alongside `--update` remains safe across versions",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, auto_update)

        installer = doc_text("scripts/install.sh")
        for marker in (
            "EXEC_ARG_ITEMS+=(--enable-proxmox=false)",
            "recover_installed_proxmox_setup()",
            'ENABLE_PROXMOX="${ENABLE_PROXMOX:-false}"',
        ):
            self.assertIn(marker, installer)

    def test_faq_truenas_and_recovery_document_truenas_protection_stale_readings(self):
        faq = doc_text("docs/FAQ.md")
        truenas_faq = norm(
            faq.split("### Does Pulse monitor TrueNAS?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**TrueNAS → Protection** (`/truenas/protection`)",
            "**Stale data** (**Stale** on phones for stale **Healthy** rows)",
            "or **Collection error** when the TrueNAS source reports a failed collection",
            "excludes stale **Healthy** and **Running** events from those filters",
            "dynamic amber **Stale** filter chip",
            "**Status** and **Last reported**",
            "[Read TrueNAS protection evidence](TRUENAS.md#read-truenas-protection-evidence)",
        ):
            with self.subTest(section="Does Pulse monitor TrueNAS?", phrase=phrase):
                self.assertIn(phrase, truenas_faq)

        no_data_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**TrueNAS protection** (`/truenas/protection`)",
            "by connection ID or provider scope first, then unambiguous hostname",
            "Stale **Healthy** and **Running** events leave those filters, join **Attention** and the dynamic amber **Stale** filter chip",
            "Stale **Healthy** rows show an amber **Stale data** badge (**Stale** on phones)",
            "muted non-pulsing **Running**, and **Unknown** rows keep their outcome badge with an amber **Stale data** cue beneath the dataset name",
            "`Readings from <system> may be out of date.`",
            "`Showing the last reported protection event. Newer snapshots, replication runs, or failures may be missing.`",
            "**Status** (`Stale data`) and **Last reported**",
            "A failed collection (`error`, `failed`, or `unauthorized`) shows **Collection error** in place of **Stale data**, on phones too.",
        ):
            with self.subTest(section="No data showing?", phrase=phrase):
                self.assertIn(phrase, no_data_section)

        recovery = doc_text("docs/RECOVERY.md")
        where_to_look = norm(
            recovery.split("## Where to look\n", 1)[1].split("\n## ", 1)[0]
        )
        for phrase in (
            "**TrueNAS → Protection** (`/truenas/protection`)",
            "**Stale data** indicators (**Stale** on phones for stale **Healthy** rows)",
            "move out of **Healthy** and **Running** into **Attention** and the dynamic **Stale** filter chip",
            "[Read TrueNAS protection evidence](TRUENAS.md#read-truenas-protection-evidence)",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, where_to_look)

        surface = doc_text("frontend-modern/src/features/truenas/TrueNASPageSurface.tsx")
        table = doc_text("frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx")
        model = doc_text("frontend-modern/src/features/truenas/truenasPageModel.ts")
        self.assertIn("systems={model().systems}", surface)
        for marker in (
            "const TRUENAS_PROTECTION_STALE_OPTION",
            "label: 'Stale'",
            "compact={staleCompactLabel()}",
            "return stale ? getTrueNASStaleCompactLabel(stale) : '';",
            "full={staleBadgeLabel()}",
            "detailRow('Status', formatTrueNASStaleBadge(staleNotice), { tone: 'warning' })",
            "detailRow('Last reported', outcomeLabel, { tone: outcomeTone(point) })",
            "pulse={!staleNotice() && statusBucket() === 'running'}",
            "Readings from {notice().systemName} may be out of date.",
            "Showing the last reported protection event.",
            "Newer snapshots, replication runs, or failures may be missing.",
        ):
            self.assertIn(marker, table)
        for marker in (
            "export function buildTrueNASProtectionStaleNoticeMap(",
            "if (status === 'stale' && !isStale) return false;",
            "if (status === 'success' && (pointStatus !== 'success' || isStale)) return false;",
            "if (status === 'running' && (pointStatus !== 'running' || isStale)) return false;",
            "if (staleNotices?.has(point.id)) return 2;",
        ):
            self.assertIn(marker, model)

    def test_faq_documents_docker_images_storage_and_networks_stale_readings(self):
        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Docker images, storage and networks**",
            "`/docker/images`, `/docker/storage` covering **Volumes** and **Engine Storage Usage**, and `/docker/networks`",
            "amber **Stale data** status indicator and inline **Stale data** cue beside the row name",
            "On `/docker/images`, stale **Current** update badges switch from green to muted",
            "On `/docker/networks`, stale networks move out of **In use** and **Unused** into **Attention**",
            "keep last-reported container counts without painting **State** green",
            "apply source freshness to attached containers while keeping worse states (such as **Offline** or **Unhealthy**) ahead of staleness",
            "same inline Docker stale-readings notice and freshness-aware status indicator",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, faq_section)

        images = doc_text("frontend-modern/src/features/docker/DockerImagesTable.tsx")
        volumes = doc_text("frontend-modern/src/features/docker/DockerVolumesTable.tsx")
        storage = doc_text("frontend-modern/src/features/docker/DockerStorageUsageTable.tsx")
        networks = doc_text("frontend-modern/src/features/docker/DockerNetworksTable.tsx")
        shared = doc_text("frontend-modern/src/features/docker/DockerNativeTableShared.tsx")
        model = doc_text("frontend-modern/src/features/docker/dockerPageModel.ts")

        self.assertIn("return staleNotice() && tone === 'success' ? 'muted' : tone;", images)
        self.assertIn('<DockerStaleDataCue notice={staleNotice()} scope="image" />', images)
        self.assertIn('<DockerStaleReadingsNotice notice={staleNotice()} class="mb-3" />', images)
        self.assertIn('<DockerStaleDataCue notice={staleNotice()} scope="volume" />', volumes)
        self.assertIn('<DockerStaleReadingsNotice notice={staleNotice()} class="mb-3" />', volumes)
        self.assertIn('<DockerStaleDataCue notice={staleNotice()} scope="storage-usage" />', storage)
        self.assertIn("<DockerStaleReadingsNotice notice={staleNotice()} />", storage)
        for marker in (
            '<DockerStaleDataCue notice={staleNotice()} scope="network" />',
            "variant: attention.variant === 'success' ? 'muted' : attention.variant,",
            "if (filter === 'attention' && !hasAttention) return false;",
            "if (filter === 'in-use' && (hasAttention || attachments.length === 0)) return false;",
            "if (filter === 'unused' && (hasAttention || attachments.length > 0)) return false;",
        ):
            self.assertIn(marker, networks)
        self.assertIn('data-docker-stale={props.scope}', shared)
        self.assertIn('<DockerStaleReadingsNotice notice={staleNotice()} />', shared)
        self.assertIn(
            "const status = applyDockerSourceFreshness(container, mapDockerContainerStatus(container));",
            model,
        )

    def test_agent_help_documents_runner_free_apt_inspection_and_windows_staging_flush(self):
        unified = norm(doc_text("docs/UNIFIED_AGENT.md"))
        for phrase in (
            "After upgrading the agent, checks are off until you opt in on that machine.",
            "`PULSE_ENABLE_APT_UPDATE_CHECKS=true`",
            "To revoke permission, change the value to `false` and restart again.",
            "removes package results from queued reports before retrying delivery",
            "Remote profiles and command access cannot grant this permission.",
            "Read-only Linux APT pending-update inspection runs directly in the collector without requiring an action runner or package-remediation authority.",
            "`apt-get -s -o Debug::NoLocking=1 upgrade`",
            "clean environment (`LC_ALL=C`) with a 20-second deadline and process-group cancellation",
            "failing closed on truncated or cancelled output rather than reporting zero pending updates",
            "Current Windows agents flush the downloaded binary through its original writable handle before closing rather than reopening it for write after identity and self-tests, while still refusing replacement if flushing fails.",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, unified)

        security = norm(doc_text("docs/AGENT_SECURITY.md"))
        for phrase in (
            "A collector installs package updates only when the machine itself allows both command execution and APT checks.",
            "A monitoring-only collector still refuses.",
            "The package cache cleanup stays with the action runner.",
            "The APT check requires a local opt-in on each machine",
            "The server cannot turn it on.",
            "Read-only Linux APT pending-update inspection (`apt-get -s -o Debug::NoLocking=1 upgrade`) is a local monitoring read that runs in the collector without an action runner or privilege gain.",
        ):
            with self.subTest(doc="AGENT_SECURITY.md", phrase=phrase):
                self.assertIn(phrase, security)

        pkg_linux = doc_text("internal/hostagent/package_inspection_linux.go")
        pkg_common = doc_text("internal/hostagent/package_inspection.go")
        updater = doc_text("internal/agentupdate/update.go")
        for marker in (
            "const packageInspectionTimeout = 20 * time.Second",
            'exec.CommandContext(ctx, path, "-s", "-o", "Debug::NoLocking=1", "upgrade")',
            '"LC_ALL=C"',
            "configureCommandProcessGroup(cmd)",
            "if stdout.truncated || stderr.truncated {",
            "result.err = errors.Join(result.err, errPackageInspectionOutputLimit)",
        ):
            self.assertIn(marker, pkg_linux)
        self.assertIn(
            'errPackageInspectionOutputLimit = errors.New("package inspection output exceeded its limit")',
            pkg_common,
        )
        self.assertIn(
            'only the fixed APT report simulation is allowed',
            pkg_common,
        )
        for marker in (
            "if runtimeGOOS == goOSWindows {",
            "if err := syncOpenFileFn(tmpFile); err != nil {",
            'syncErr = fmt.Errorf("failed to sync staged binary: %w", err)',
            "if runtimeGOOS != goOSWindows {",
        ):
            self.assertIn(marker, updater)

    def test_agent_help_documents_monitoring_only_ceilings_signed_config_and_docker_report_shedding(
        self,
    ):
        security = norm(doc_text("docs/AGENT_SECURITY.md"))
        for phrase in (
            "That ceiling also governs the Docker agent module in both foreground and Windows service runtimes, rejecting legacy `update_container` and `update_all` commands in server report responses regardless of server settings.",
            "On Windows services, the local `CommandAuthorityProfile`, `DisableUpdateChecks`, and `DisableRegistryCredentials` settings are forwarded to match foreground behavior.",
            "When signed remote configuration is required (`PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED=true`), an unsigned `commandsEnabled` flag in a host report acknowledgement can still turn command execution off, but cannot enable it.",
        ):
            with self.subTest(doc="AGENT_SECURITY.md", phrase=phrase):
                self.assertIn(phrase, security)

        unified = norm(doc_text("docs/UNIFIED_AGENT.md"))
        for phrase in (
            "a `monitoring-only` install cannot be promoted remotely, including in the Docker module and Windows service runtimes",
            "With signature verification required, unsigned `commandsEnabled` overrides carried in report acknowledgements can disable command execution, but cannot enable it.",
            "shared report size limit of **2 MiB** encoded HTTP body or **10 MiB** decoded JSON on Docker and Podman reports",
            "objects over **32 KiB**, then **4 KiB**, then all free-form metadata",
            "containers with more than **64** attachments, then all ports and mounts",
            "HTTP **413** (`report exceeds the size the destination accepts`)",
            "drops that report without buffering or replaying it",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, unified)

        win_svc = doc_text("cmd/pulse-agent/service_windows.go")
        for marker in (
            "CommandAuthorityProfile: ws.cfg.CommandAuthorityProfile,",
            "MonitoringOnly:     ws.cfg.CommandAuthorityProfile == hostagent.CommandAuthorityMonitoringOnly,",
            "DisableUpdateChecks:        ws.cfg.DisableDockerUpdateChecks,",
            "DisableRegistryCredentials: ws.cfg.DisableRegistryCredentials,",
        ):
            self.assertIn(marker, win_svc)

        host_agent = doc_text("internal/hostagent/agent.go")
        self.assertIn("if commandsEnabled && remoteconfig.SignatureRequired() {", host_agent)
        remote_cfg = doc_text("internal/remoteconfig/client.go")
        self.assertIn('utils.GetenvTrim("PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED")', remote_cfg)

        docker_agent = doc_text("internal/dockeragent/agent.go")
        for marker in (
            'var errReportTooLarge = errors.New("report exceeds the size the destination accepts")',
            "var reportMetadataShedSteps = []int{32 * 1024, 4 * 1024, 0}",
            "for _, limit := range []int{64, 0} {",
            "if errors.Is(err, errReportTooLarge) {",
        ):
            self.assertIn(marker, docker_agent)

        report_limits = doc_text("pkg/agents/docker/report_limits.go")
        self.assertIn("ReportEncodedBodyLimitBytes int64 = 2 * 1024 * 1024", report_limits)
        self.assertIn("ReportDecodedBodyLimitBytes int64 = 10 * 1024 * 1024", report_limits)

    def test_help_documents_physical_disk_stale_readings_across_storage_and_drawers(self):
        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Physical disks**",
            "**Physical Disks & SMART** cards in guest, machine, and host drawers",
            "switch from **Healthy** or **Online** to amber **Stale**",
            "leave the **Healthy** filter, join **Attention** and **Warning**, and sort ahead of fresh healthy disks",
            "Worse verdicts (**Replace Now** and **Needs Attention**) stay visible with an inline amber **Stale data** cue beneath the disk name",
            "Stale temperatures and SSD **Life remaining** percentages render in muted dotted-underline last-known styling and never trigger a live **Running Hot** verdict",
            "Physical disk search matches `stale`, `stale data`, refresh age, and recorded source error text",
            "`Stale data. Retained last-known disk readings.`",
            "`Health, temperature, and SMART readings reflect the last report received and may no longer be current.`",
            "labels the health card **Last known temperature**, and defers temperature and SMART history charts as last-known values until live reporting recovers",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        truenas = doc_text("docs/TRUENAS.md")
        truenas_disk = norm(
            truenas.split("## Disk temperature and health\n", 1)[1].split(
                "## Multiple TrueNAS Systems", 1
            )[0]
        )
        for phrase in (
            "switch from **Healthy** to amber **Stale** (leaving the **Healthy** filter and joining **Attention** and **Warning**)",
            "**Replace Now** and **Needs Attention** verdicts stay visible with an inline amber **Stale data** cue beneath the disk name",
            "Stale temperatures and SSD **Life remaining** values render as muted last-known readings without triggering **Running Hot**",
            "`Stale data. Retained last-known disk readings.`",
            "deferring temperature and SMART history charts as last-known values until live polling recovers",
        ):
            with self.subTest(doc="TRUENAS.md", phrase=phrase):
                self.assertIn(phrase, truenas_disk)

        unified = doc_text("docs/UNIFIED_AGENT.md")
        smart_section = norm(
            unified.split("## S.M.A.R.T. Disk Health\n", 1)[1].split(
                "\n## Auto-Update", 1
            )[0]
        )
        for phrase in (
            "**Physical Disks & SMART** cards inside guest, machine, and host drawers",
            "switch clear disks from **Healthy** or **Online** to amber **Stale**",
            "keep **Replace Now** and **Needs Attention** verdicts visible with an inline amber **Stale data** cue",
            "style stale temperatures and SSD **Life remaining** as muted last-known values so they never trigger **Running Hot**",
            "`Stale data. Retained last-known disk readings.`",
            "deferring temperature and SMART history charts until fresh agent reports arrive",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, smart_section)

        disk_pres = doc_text("frontend-modern/src/features/storageBackups/diskPresentation.ts")
        disk_temp = doc_text(
            "frontend-modern/src/features/storageBackups/diskTemperaturePresentation.ts"
        )
        disk_drawer = doc_text(
            "frontend-modern/src/features/storageBackups/diskDrawerPresentation.ts"
        )
        disk_list = doc_text("frontend-modern/src/components/Storage/DiskList.tsx")
        disk_overview = doc_text("frontend-modern/src/components/Storage/DiskDrawerOverview.tsx")
        guest_disks = doc_text("frontend-modern/src/components/Workloads/GuestPhysicalDisks.tsx")
        pool_detail = doc_text(
            "frontend-modern/src/features/storageBackups/storagePoolDetailPresentation.ts"
        )

        for marker in (
            "export function extractPhysicalDiskFreshness(resource: Resource)",
            "export const PHYSICAL_DISK_POLL_FAILED = 'Poll failed';",
            "return `${failed}Retained last-known disk readings.${age}${error}`.trim();",
            "'stale stale data poll failed collection failed'",
            "label: hasPhysicalDiskCollectionFailure(disk) ? PHYSICAL_DISK_POLL_FAILED : 'Stale',",
            "if (verdict.kind === 'attention' || disk.freshness === 'stale') return 'warning';",
            "return disk.freshness === 'stale' ? 100 : 0;",
        ):
            self.assertIn(marker, disk_pres)
        for marker in (
            "if (freshness === 'stale') return false;",
            "if (!isPhysicalDiskTemperatureCurrent(disk.collection, disk.freshness)) return false;",
        ):
            self.assertIn(marker, disk_temp)
        for marker in (
            "if (disk.freshness === 'stale') return {};",
            "if (disk.freshness === 'stale') {",
            "temperature.current ? 'Temperature' : 'Last known temperature'",
        ):
            self.assertIn(marker, disk_drawer)
        self.assertIn("data-disk-stale-cue", disk_list)
        self.assertIn('data-life-reading={isStale() ? \'last-known\' : \'current\'}', disk_list)
        for marker in (
            'data-testid="disk-drawer-stale-notice"',
            "{isCollectionFailure() ? `${PHYSICAL_DISK_POLL_FAILED}.` : 'Stale data.'}",
            "Health, temperature, and",
            "SMART readings reflect the last report received and may no longer be current.",
        ):
            self.assertIn(marker, disk_overview)
        self.assertIn("data-disk-stale-cue", guest_disks)
        self.assertIn("extractPhysicalDiskFreshness(disk)", pool_detail)

    def test_help_documents_proxmox_backups_stale_telemetry(self):
        recovery = doc_text("docs/RECOVERY.md")
        where_to_look = norm(
            recovery.split("## Where to look\n", 1)[1].split("\n## ", 1)[0]
        )
        self.assertIn("(#stale-proxmox-backup-telemetry)", where_to_look)

        stale_section = norm(
            recovery.split("## Stale Proxmox backup telemetry\n", 1)[1].split(
                "\n## ", 1
            )[0]
        )
        for phrase in (
            "**Proxmox → Backups** (`/proxmox/backups`)",
            "optional stale host agent on a Proxmox host does not mark backup telemetry stale",
            "**Some Proxmox backup readings are stale.** `Protection status, job counts, and restore points show the last values received before polling stopped.`",
            "live-ticking detail line (`Last backup reading: ...`) naming up to three quiet PVE nodes or PBS servers, longest silence first",
            "disambiguating namesake sources with `(<instance>)` or `(PBS)` / `(PVE)`",
            "`more source` / `more sources`",
            "without re-announcing the status region",
            "Failed collections date their last backup reading only from the provider's own `lastSeen` timestamp, never from a linked host agent, and show `(no reading time reported)` when no provider timestamp is present.",
            "keeps `(reported stale age: <age>)` visible (and can name one extra source when its longer gap would otherwise be hidden) until the provider clock catches up.",
            "stays visible while **Backup servers** remain mounted during inventory failures or loading",
            "**Backup health** switches a green protected verdict indicator to amber and adds `· Stale data` (or `· Poll failed` when any affected source reports an explicit collection failure)",
            "**Backup jobs** adds `· Stale data` (or `· Poll failed` for collection failures) in its header while keeping **Last 24h** pills and 14-day bars intact",
            "`Poll failed · <age>` or `Poll failed`, or `Poll failed` on compact phone layouts",
            "`Stale · <age>` or `Stale data`, or `Stale` on compact phone layouts",
            "Unaffected fresh siblings stay untouched",
            "`Poll failed.` for explicit collection failures or `Readings are stale.` for quiet staleness (`protection status and restore points show the last values received.`)",
            "`Poll failed.` for explicit collection failures or `Source telemetry is stale.` for quiet staleness (`newer backups or prunes may not appear yet.`)",
            "Search in both **Coverage** and **By date** matches `poll failed` and `collection error` for failed-poll rows, `stale` / `stale data` across non-fresh rows, stale details, and recorded source error text",
            "[Stale PBS readings and unread datastore capacity](PBS.md#stale-pbs-readings-and-unread-datastore-capacity)",
            "VM_DISK_MONITORING.md#backup-safety",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, stale_section)

        pbs = doc_text("docs/PBS.md")
        pbs_section = norm(
            pbs.split("### Stale PBS readings and unread datastore capacity\n", 1)[1].split(
                "\n### ", 1
            )[0]
        )
        for phrase in (
            "**Page-wide Proxmox Backups cues:**",
            "shares its PBS poll-staleness check with the rest of **Proxmox → Backups** (`/proxmox/backups`)",
            "`· Poll failed` (for collection failures) or `· Stale data` header cues on **Backup health** and **Backup jobs**",
            "[Stale Proxmox backup telemetry](RECOVERY.md#stale-proxmox-backup-telemetry)",
        ):
            with self.subTest(doc="PBS.md", phrase=phrase):
                self.assertIn(phrase, pbs_section)

        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "When the displayed Ceph observation carries its own timestamp, the warning banner, row, and drawer all date **Last Ceph reading** from that observation rather than a separate Proxmox source timestamp.",
            "**Proxmox Backups** (`/proxmox/backups`)",
            "**Some Proxmox backup collections failed.**: `Protection status, job counts, and restore points for affected sources show the last values received before polling failed. Check the affected Proxmox VE or PBS connections in Settings.`",
            "**Some Proxmox backup readings are stale.**: `Protection status, job counts, and restore points show the last values received before polling stopped.`",
            "Failed collections take their age only from the provider's own reading timestamp (never from a linked host agent, showing `(no reading time reported)` when absent).",
            "keep `(reported stale age: <age>)` visible alongside a newer provider reading until the provider clock catches up",
            "**Backup health** downgrades a green protected dot to amber with a `· Poll failed` (for collection failures) or `· Stale data` header cue",
            "**Backup jobs** adds `· Poll failed` or `· Stale data` while preserving **Last 24h** pills and 14-day bars",
            "`Poll failed · <age>` or `Poll failed`, including on phones, for explicit collection failures",
            "`Poll failed.` for collection failures, or `Readings are stale.` in **Coverage** and `Source telemetry is stale.` in **By date** for quiet sources",
            "[Stale Proxmox backup telemetry](RECOVERY.md#stale-proxmox-backup-telemetry)",
            "[Stale PBS readings](PBS.md#stale-pbs-readings-and-unread-datastore-capacity)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        staleness = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        )
        backups_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        )
        strip = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxBackupsCoverageStrip.tsx"
        )
        jobs_card = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxBackupJobsCard.tsx"
        )
        coverage = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxCoverageTable.tsx"
        )
        recoverable = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxRecoverableTable.tsx"
        )
        shared = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxBackupsTableShared.tsx"
        )

        for marker in (
            "Backup telemetry is stale for ${list}. Protection status, job counts, and restore points show the last values received before polling stopped.",
            "`Poll failed · ${age}`",
            ": 'Poll failed'",
            "`Stale · ${age}`",
            ": 'Stale data'",
            "compactBadge: collectionFailed ? 'Poll failed' : 'Stale'",
            "'protection status and restore points show the last values received.'",
            "'newer backups or prunes may not appear yet.'",
            "export const isPBSServerPollStale =",
            "export const hasStaleTextMatch =",
            "poll failed collection error collection failed stale stale data",
        ):
            self.assertIn(marker, staleness)
        self.assertIn("data-failed-backup-sources", backups_table)
        self.assertIn("Some Proxmox backup collections failed.", backups_table)
        self.assertIn("data-stale-backup-sources", backups_table)
        self.assertIn("Some Proxmox backup readings are stale.", backups_table)
        self.assertIn("const resolveCollectionFailureAge =", staleness)
        stale_summary = doc_text(
            "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        )
        self.assertIn("(reported stale age: ", stale_summary)
        ceph_model = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxCephClusterDrawerModel.ts"
        )
        self.assertIn("export const getCephReadingTime =", ceph_model)
        self.assertIn("resource.ceph?.poolHealth?.observedAt", ceph_model)
        self.assertIn("sourceLabel: 'backup'", backups_table)
        self.assertIn("moreNoun: ['more source', 'more sources']", backups_table)
        self.assertIn('aria-live="off"', backups_table)
        self.assertIn("export const toStaleBackupSourceItems =", staleness)
        self.assertIn("hasStaleTextMatch(coverageRowStaleNotice(row), term)", backups_table)
        self.assertIn("hasStaleTextMatch(artifactStaleNotice(artifact), term)", backups_table)
        self.assertIn("props.staleNotice && props.verdict.tone === 'protected' ? 'attention' : props.verdict.tone", strip)
        self.assertIn('attr="verdict"', strip)
        self.assertIn("kind={props.staleKind}", strip)
        self.assertIn('attr="jobs"', jobs_card)
        self.assertIn("kind={props.staleKind}", jobs_card)
        self.assertIn("'Poll failed.'", coverage)
        self.assertIn("'Readings are stale.'", coverage)
        self.assertIn("'Poll failed.'", recoverable)
        self.assertIn("'Source telemetry is stale.'", recoverable)
        self.assertIn("'· Poll failed'", shared)
        self.assertIn("'· Stale data'", shared)

    def test_help_documents_workload_stale_telemetry_across_rows_filters_and_drawers(self):
        faq = doc_text("docs/FAQ.md")
        faq_section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Workloads (VMs and containers)** across Proxmox, VMware vSphere, Docker, and Kubernetes",
            "without falsely flagging fresh hypervisor readings when only an optional linked Pulse agent goes quiet",
            "Stale running and stopped workloads leave **Running** and join **Attention**",
            "explicit **Offline**, **Error**, and **Failed** states stay ahead of staleness",
            "amber **Stale data** badge in the node group header (`Node telemetry is stale. Workload readings below reflect the last poll received.`)",
            "without dimming guests as **Node offline**",
            "inline amber cue (`Stale · <age>` or `Stale data`)",
            "workload search matches stale labels, details, and recorded source errors",
            "display an inline **Readings are stale** notice",
            "defer stale primary-provider metrics in inline History as last-known (`Last value received <age> ago.` or `Last value received before polling stopped.`)",
            "keeping live linked-agent disk readings current when the agent supplies disk usage",
            "static total disk capacity (`<total> disk`) in the facts strip instead of stale used bytes until live telemetry recovers",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        # standaloneVms was promoted to Stage 5 released (#5665), so FAQ.md
        # documents /standalone/vms alongside Machines.
        self.assertIn("/standalone/vms", faq)

        for phrase in (
            "**Machines** (`/standalone/machines`) keep last-known metrics visible when a Pulse Agent stops reporting",
            "when `agent.stale` is true, `lastSeen` is older than 5 minutes, the agent source records an error or an impaired status, or backend `health.verdict` is `stale` for the agent itself",
            "A host whose agent is still reporting is not marked **Stale** when only another source on it, such as an availability check or Docker, stalls.",
            "**Temp** column shows a stale host's reading as last known without threshold colour",
            "moving the host out of **Healthy** into **Attention** with an amber **Stale** status indicator",
            "keeping explicit **Offline** and awaiting-first-report states distinct",
            "`Telemetry is stale for <host> (<age>). CPU, memory, disk, and sensor readings shown are last known values until their agents report again.`",
            "`Stale · <age>` or `Stale data` on desktop, and `Stale` on phones",
            "`RAID Arrays (last known)`",
            "`Agent has stopped reporting.`",
            "`Showing last known readings.`",
            "`Last error:`",
        ):
            with self.subTest(doc="FAQ.md (Machines)", phrase=phrase):
                self.assertIn(phrase, faq_section)

        unified = doc_text("docs/UNIFIED_RESOURCES.md")
        stale_section = norm(
            unified.split("### Stale workload telemetry\n", 1)[1].split("\n## ", 1)[0]
        )
        for phrase in (
            "primary hypervisor or container provider (`Proxmox`, `vCenter`, `Docker`, or `Kubernetes`)",
            "fresh hypervisor readings stay unflagged when only the linked agent goes silent",
            "Stale running and stopped workloads leave **Running** and route into **Attention**",
            "explicit `offline`, `error`, and `failed` resource states stay ahead of staleness",
            "`Running, not responding to probe · <stale label>`",
            "Only a confirmed offline parent node marks its guests **Node offline** and dims them",
            "`Node telemetry is stale. Workload readings below reflect the last poll received.`",
            "`Stale · <age>` when report age is available, or `Stale data`",
            "Workload search matches stale labels, stale detail text (`Showing the last values received.`), and recorded source error text",
            "inline **Readings are stale** warning notice with the provider stale detail",
            "defers stale primary-provider metrics in inline History as last-known (`Last value received <age> ago.` or `Last value received before polling stopped.`)",
            "keeping live linked-agent disk readings current when the agent supplies disk usage",
            "static total disk capacity (`<total> disk`) in the drawer facts strip instead of showing stale used bytes",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, stale_section)

        use_workloads = doc_text("frontend-modern/src/hooks/useWorkloads.ts")
        selectors = doc_text("frontend-modern/src/components/Workloads/workloadSelectors.ts")
        panel = doc_text("frontend-modern/src/components/Workloads/WorkloadPanel.tsx")
        node_header = doc_text("frontend-modern/src/components/shared/NodeGroupHeader.tsx")
        guest_row = doc_text("frontend-modern/src/components/Workloads/GuestRow.tsx")
        guest_drawer = doc_text("frontend-modern/src/components/Workloads/GuestDrawer.tsx")
        guest_overview = doc_text("frontend-modern/src/components/Workloads/GuestDrawerOverview.tsx")
        status_util = doc_text("frontend-modern/src/utils/status.ts")
        standalone_staleness = doc_text("frontend-modern/src/features/standalone/standaloneStaleness.ts")
        machines_table = doc_text("frontend-modern/src/features/standalone/AgentsMachinesTable.tsx")

        for marker in (
            "case 'proxmox-pve':",
            "label: 'Proxmox'",
            "case 'vmware-vsphere':",
            "label: 'vCenter'",
            "case 'docker':",
            "label: 'Docker'",
            "case 'kubernetes':",
            "label: 'Kubernetes'",
            "if (primarySource && CONNECTED_WORKLOAD_SOURCE_STATUS.test(primaryStatus)) {",
            "Showing the last values received.",
            "telemetryStale: resolveWorkloadTelemetryStale(resource, platformType)",
            "export const resolveWorkloadStalePresentation = (",
            "const WORKLOAD_COLLECTION_ERROR_LABEL = 'Collection error';",
            "stale.kind === 'collection-error' ? WORKLOAD_COLLECTION_ERROR_LABEL : 'Stale';",
            "const badge = age ? `${badgePrefix} · ${age}` : stale.label;",
            "`Last value received ${age} ago.`",
            "'Last value received before polling stopped.'",
        ):
            self.assertIn(marker, use_workloads)
        for marker in (
            "guest.telemetryStale &&",
            "resourceStatus !== 'offline' &&",
            "resourceStatus !== 'error' &&",
            "resourceStatus !== 'failed'",
            "return 'degraded';",
            "guest.telemetryStale?.label,",
            "guest.telemetryStale?.detail,",
            "guest.telemetryStale?.error,",
        ):
            self.assertIn(marker, selectors)
        self.assertIn(
            "return pn ? getNodeStatusIndicator(pn).variant !== 'danger' : true;",
            panel,
        )
        for marker in (
            "data-node-group-stale",
            'title="Node telemetry is stale. Workload readings below reflect the last poll received."',
            "Stale data",
        ):
            self.assertIn(marker, node_header)
        for marker in (
            "data-workload-stale-cue",
            "resolveWorkloadStalePresentation(props.stale, now())",
            "{presentation().badge}",
        ):
            self.assertIn(marker, guest_row)
        for marker in (
            "getGuestHealthIndicator(props.guest, props.parentNodeOnline !== false, poweredOff)",
            'data-testid="guest-telemetry-stale-notice"',
            '<p class="font-medium">Readings are stale</p>',
            "props.guest.disksFromAgent && current.disk !== undefined ? { disk: current.disk } : {}",
            "resolveWorkloadStalePresentation(stale, now())",
            "const staleMessage = stale.deferredMetricMessage;",
        ):
            self.assertIn(marker, guest_drawer)
        self.assertIn(
            "if (props.deferredMetrics?.disk) return `${formatBytes(disk.total)} disk`;",
            guest_overview,
        )
        for marker in (
            "const AGENT_REPORT_STALE_AFTER_MS = 5 * 60 * 1000;",
            "Telemetry is stale for ${list}. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            "detail: `Agent has stopped reporting.${lastReportText} Showing last known readings.${errorText}`,",
        ):
            self.assertIn(marker, standalone_staleness)
        self.assertIn("title={lastKnownTitle() ? 'RAID Arrays (last known)' : 'RAID Arrays'}", machines_table)
        for marker in (
            "`Running, not responding to probe · ${stale.label}`",
            "if (stale) {",
            "return { variant: 'warning', label: stale.detail || stale.label };",
        ):
            self.assertIn(marker, status_util)

    def test_recovery_series_window_and_rollup_scope_isolation_match_source(self):
        recovery = norm(doc_text("docs/RECOVERY.md"))
        types_go = (ROOT / "internal/recovery/model/types.go").read_text(encoding="utf-8")
        series_go = (ROOT / "internal/recovery/store/store_series.go").read_text(encoding="utf-8")
        handlers_go = (ROOT / "internal/api/recovery_handlers.go").read_text(encoding="utf-8")
        keys_go = (ROOT / "internal/recovery/keys.go").read_text(encoding="utf-8")

        self.assertIn("const MaxPointsSeriesDays = 3660", types_go)
        self.assertIn("1-recovery.MaxPointsSeriesDays", series_go)
        self.assertIn("1-recovery.MaxPointsSeriesDays", handlers_go)
        self.assertIn("func externalSubjectScope(p RecoveryPoint) string", keys_go)
        self.assertIn("case ProviderKubernetes, ProviderTrueNAS:", keys_go)

        for phrase in (
            "`/api/recovery/series` returns dense daily buckets bounded to at most **3,660** UTC days ending at `to`",
            "Unlinked Kubernetes PVC and TrueNAS dataset rollups include their reporting cluster or connection scope",
            "stay separate instead of sharing one rollup",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, recovery)

    def test_help_binds_dashboard_updates_stalled_header_badge_to_runtime_source(self):
        runtime = doc_text("frontend-modern/src/useAppRuntimeState.ts")
        layout = doc_text("frontend-modern/src/AppLayout.tsx")

        for marker in (
            "label: 'Connected'",
            "detail: 'Live updates are connected. Source readings may be older.'",
            "label: 'Updates stalled'",
            "detail: 'Backend is reachable, but live dashboard state updates are stalled.'",
            "label: 'Waiting for data'",
            "detail: 'Live updates are connected. Waiting for the first dashboard snapshot.'",
            "if (websocketStateStalled() && (connected() || backendHealthy())) {",
            "isConnected ? (resolved ? 30000 : 15000) : reconnecting() ? 5000 : 15000",
        ):
            with self.subTest(source="useAppRuntimeState.ts", marker=marker):
                self.assertIn(marker, runtime)
        # Tie Help to the explicit boolean stall branch. Recovery and malformed
        # responses are exercised through the hook's behavioral tests.
        self.assertRegex(
            runtime,
            r"const\s+flag\s*=\s*payload\.websocketStateStalled;\s*"
            r"if\s*\(flag\s*===\s*true\)\s*\{\s*stalled\s*=\s*true;",
        )
        # Bind the documented no-store health read to its actual request
        # options without pinning formatting or forbidding cancellation.
        health_fetch = re.search(
            r"await\s+apiFetch\(\s*'/api/health'\s*,\s*\{([^}]*)\}\s*\)",
            runtime,
        )
        self.assertIsNotNone(health_fetch, "dashboard must read the health endpoint")
        options = norm(health_fetch.group(1))
        self.assertRegex(options, r"(?:^|,\s*)cache:\s*'no-store'(?:,|$)")
        self.assertRegex(options, r"(?:^|,\s*)signal:\s*controller\.signal(?:,|$)")

        for marker in (
            "export function ConnectionStatusBadge(",
            "const showLabelByDefault = () => status().tone !== 'healthy';",
        ):
            with self.subTest(source="AppLayout.tsx", marker=marker):
                self.assertIn(marker, layout)

        api_health = norm(
            doc_text("docs/API.md")
            .split("### System Health\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "poll `GET /api/health` (`cache: 'no-store'`) every 30 seconds while connected with initial data (15 seconds while waiting for the first snapshot or disconnected, 5 seconds while reconnecting)",
            "replaces **Connected** (or **Waiting for data**, **Sync reconnecting**, or **Backend healthy**) with an amber **Updates stalled** badge (`Backend is reachable, but live dashboard state updates are stalled.`)",
            "clearing automatically once the flag clears",
            "green **Connected** badge (`Live updates are connected. Source readings may be older.`)",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_health)

        proxy = norm(
            doc_text("docs/REVERSE_PROXY.md").split("### Other Issues\n", 1)[1]
        )
        for phrase in (
            '"Waiting for data", "Updates stalled"',
            "**Waiting for data** means the WebSocket connected before the first dashboard snapshot arrived",
            "amber **Updates stalled** badge means `GET /api/health` reported `websocketStateStalled: true` (`Backend is reachable, but live dashboard state updates are stalled.`)",
            "Neither is fixed by changing proxy headers.",
        ):
            with self.subTest(doc="REVERSE_PROXY.md", phrase=phrase):
                self.assertIn(phrase, proxy)

        upgrade_post = norm(
            doc_text("docs/UPGRADE_v6.md")
            .split("## Post-Upgrade Checklist\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "An amber **Updates stalled** badge in the header means `GET /api/health` reported `websocketStateStalled: true` on a standalone server",
            "**Waiting for data** means the WebSocket connected before the first snapshot arrived",
        ):
            with self.subTest(doc="UPGRADE_v6.md", phrase=phrase):
                self.assertIn(phrase, upgrade_post)

        alerting_outage = norm(
            doc_text("docs/ALERTING.md").split("## Detect an outage of Pulse itself\n", 1)[1]
        )
        self.assertIn(
            "`/api/health` can also report `websocketStateStalled: true` (which surfaces an amber **Updates stalled** warning in the dashboard header)",
            alerting_outage,
        )

        bootstrap = doc_text(
            "frontend-modern/src/components/AppBootstrapStatus.tsx"
        )
        for marker in (
            "export const APP_BOOTSTRAP_SLOW_DELAY_MS = 10_000;",
            "export const APP_BOOTSTRAP_HEALTH_RECHECK_MS = 30_000;",
            "export const APP_BOOTSTRAP_HEALTH_TIMEOUT_MS = 8_000;",
            "const SLOW_START_TROUBLESHOOTING_URL = `${SHIPPED_DOCS_ROOT}/TROUBLESHOOTING.md`;",
            "apiFetch('/api/health', { cache: 'no-store', signal })",
            "The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.",
            "Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.",
            "Open troubleshooting guide",
        ):
            with self.subTest(source="AppBootstrapStatus.tsx", marker=marker):
                self.assertIn(marker, bootstrap)

        for phrase in (
            "if the **Connecting to Pulse** screen stays open for more than 10 seconds, the browser checks `GET /api/health` (`cache: 'no-store'`, 8-second timeout, rechecked every 30 seconds while still waiting)",
            "When `websocketStateStalled: true`, the screen says `The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.`",
            "When `/api/health` returns an error status or does not answer, it says `Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.`",
            "**Open troubleshooting guide** links the static `/docs/TROUBLESHOOTING.md` file",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_health)

        for phrase in (
            "If the **Connecting to Pulse** screen waits longer than 10 seconds, it checks `GET /api/health` directly: `The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.` means `websocketStateStalled: true` rather than a proxy-header fault",
            "`Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.` points to an upstream or proxy reachability error",
        ):
            with self.subTest(doc="REVERSE_PROXY.md", phrase=phrase):
                self.assertIn(phrase, proxy)

        for phrase in (
            "If the **Connecting to Pulse** screen waits longer than 10 seconds before the workspace opens, it checks `GET /api/health` itself and distinguishes a stalled state build (`The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.`) from an unanswered health check (`Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.`)",
            "with **Open troubleshooting guide** linked to the static `/docs/TROUBLESHOOTING.md` file",
        ):
            with self.subTest(doc="UPGRADE_v6.md", phrase=phrase):
                self.assertIn(phrase, upgrade_post)

        for rel in ("API.md", "REVERSE_PROXY.md", "UPGRADE_v6.md"):
            with self.subTest(mirror=rel):
                self.assertEqual(
                    doc_text(f"docs/{rel}"),
                    doc_text(f"frontend-modern/public/docs/{rel}"),
                )

    def test_help_describes_in_page_live_updates_notice_from_its_source(self):
        notice = doc_text("frontend-modern/src/components/ConnectionStatusNotice.tsx")
        stalled = (
            "Live updates have stalled. The Pulse server is responding, but "
            "preparing new dashboard data has been stuck for at least 30 seconds."
        )
        stream_lost = (
            "Live updates are disconnected. The Pulse server answers its health "
            "check, but this page is not receiving new data."
        )
        unreachable = (
            "Pulse is not answering. The server may be stopped, restarting or "
            "unreachable from this browser."
        )
        for marker in (
            "export const CONNECTION_NOTICE_GRACE_MS = 30_000;",
            "#health-is-green-but-the-dashboard-is-stalled",
            "case 'state-stalled':\n      return 'stalled';",
            "case 'backend-healthy':\n    case 'sync-reconnecting':\n      return 'stream-lost';",
            "case 'reconnecting':\n    case 'disconnected':\n      return 'unreachable';",
            "`Readings on this page are from the last refresh at ${lastUpdate}.`",
            "actionLabel={current() === 'unreachable' ? undefined : 'What to check'}",
            '<div role="status"',
        ):
            with self.subTest(source="ConnectionStatusNotice.tsx", marker=marker):
                self.assertIn(marker, notice)
        # The component tests exercise grace and the transitions between warning states.
        # This Help check binds operator-visible wording, not the component timer logic.
        notice_text = norm(notice)
        for message in (stalled, stream_lost, unreachable):
            with self.subTest(source="ConnectionStatusNotice.tsx", message=message):
                self.assertIn(message, notice_text)

        api_health = norm(
            doc_text("docs/API.md")
            .split("### System Health\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            f"A server-reported stall shows at once: `{stalled}`",
            "A new interruption otherwise gets 30 seconds to recover before a warning appears.",
            "Once shown, the warning stays visible and updates as the reason changes.",
            f"**Backend healthy** or **Sync reconnecting** shows `{stream_lost}`",
            f"**Reconnecting...** or **Disconnected** shows `{unreachable}`",
            "Each adds the time of the last refresh.",
            "The first two link **What to check** to the stalled-dashboard section of Troubleshooting.",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_health)

        alerting_outage = norm(
            doc_text("docs/ALERTING.md").split("## Detect an outage of Pulse itself\n", 1)[1]
        )
        for phrase in (
            "An open dashboard also says in the page, under the header, when it stops receiving live updates, including in kiosk mode where the header is hidden.",
            "A server-reported stall shows at once.",
            "a new interruption gets 30 seconds to recover, so an ordinary reconnect does not flash a warning.",
            "Once shown, the warning stays visible and updates as the reason changes.",
            "it cannot alert you when nobody is looking, which is what the external watchdog is for.",
        ):
            with self.subTest(doc="ALERTING.md", phrase=phrase):
                self.assertIn(phrase, alerting_outage)

        proxy = norm(
            doc_text("docs/REVERSE_PROXY.md").split("### Other Issues\n", 1)[1]
        )
        for phrase in (
            "Once the dashboard is open, a notice under the header shows a server-reported stall at once.",
            "Other new interruptions get 30 seconds to recover before the warning appears.",
            "Once shown, the warning stays visible and updates as the reason changes.",
            f"`{stream_lost}` means the server answers but this page's live connection has not recovered.",
            "`Live updates have stalled.` is a server-side state stall that proxy changes do not fix.",
        ):
            with self.subTest(doc="REVERSE_PROXY.md", phrase=phrase):
                self.assertIn(phrase, proxy)

        for rel in ("ALERTING.md", "API.md", "REVERSE_PROXY.md"):
            with self.subTest(mirror=rel):
                self.assertEqual(
                    doc_text(f"docs/{rel}"),
                    doc_text(f"frontend-modern/public/docs/{rel}"),
                )

    def test_help_docs_bind_overview_and_storage_stale_reading_banners(self):
        faq = norm(
            doc_text("docs/FAQ.md")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Some Proxmox VE collections failed.**",
            "affected node and guest readings may be missing or out of date",
            "**Some Proxmox VE readings are stale.**",
            "affected readings are historical, not current",
            "(`Last Proxmox VE reading: ...`)",
            "naming up to three stale nodes longest silence first with each node's own Proxmox VE reading age",
            "`and N more node(s)`",
            "`(no reading time reported)`",
            "distinguishing same-named nodes by connection or cluster",
            "`Affected: N guest(s).` when only guests are stale",
            "even if a separate linked agent is current",
            "Both warnings can appear together without hiding node or guest details.",
            "Pending discovery without an error and agent-only staleness do not trigger either warning.",
            "**Some TrueNAS readings are stale**",
            "`An online Pulse agent does not confirm that TrueNAS is still updating. Health alerts may be missing or still reflect an earlier poll.`",
            "without treating a stale linked agent as stale TrueNAS collection",
            "Across all Kubernetes tabs (**Overview**, **Nodes**, **Workloads**, **Services**, **Storage**, **Configuration**, and **Events**, including direct bookmarks)",
            "**Some Kubernetes readings are stale**",
            "`Readiness and alerts may reflect an older report. Check that the Pulse agent is still reporting Kubernetes data.`",
            "without labelling a pending or unrelated source stale, and clears automatically when live reporting recovers",
            "**Some physical disk readings are stale.**",
            "`SMART health, temperature, and wear for affected disks show the last successful poll, not current conditions.`",
            "**Some physical disk collections failed.**",
            "`SMART health, temperature, and wear for affected disks show the last successful poll because Pulse could not refresh disk data.`",
            "**Some storage pool readings are stale.**",
            "`Capacity, usage, and health for affected pools show the last successful poll, not current conditions.`",
            "**Some storage pool collections failed.**",
            "`Capacity, usage, and health for affected pools show the last successful poll because Pulse could not refresh storage data.`",
            "hides when filters narrow to current-only disks or live readings recover",
            "hides when filters narrow to current-only pools or live readings recover",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        truenas_doc = norm(
            doc_text("docs/TRUENAS.md")
            .split("## Unified Resource Mapping\n", 1)[1]
            .split("\n## ", 1)[0]
        )
        for phrase in (
            "**Some TrueNAS readings are stale**",
            "`An online Pulse agent does not confirm that TrueNAS is still updating. Health alerts may be missing or still reflect an earlier poll.`",
            "**TrueNAS collection failed**",
            "Both warnings can appear together for different readings.",
            "[compare the last attempt and successful refresh](#stale-truenas-data)",
        ):
            with self.subTest(doc="TRUENAS.md", phrase=phrase):
                self.assertIn(phrase, truenas_doc)

        k8s_doc = norm(
            doc_text("docs/KUBERNETES.md").split("### Stale Kubernetes readings\n", 1)[1]
        )
        for phrase in (
            "**Page-level banner across all Kubernetes tabs.**",
            "across **Overview**, **Nodes**, **Workloads**, **Services**, **Storage**, **Configuration**, and **Events** (including when opening a bookmarked tab directly)",
            "**Some Kubernetes readings are stale**",
            "`Readiness and alerts may reflect an older report. Check that the Pulse agent is still reporting Kubernetes data.`",
            "**Some Kubernetes collection sources are degraded**",
            "If both problems are present, the banner shows both warnings",
            "clears when its affected sources recover",
            "A pending or unrelated (agent-only) source does not trigger the banner.",
        ):
            with self.subTest(doc="KUBERNETES.md", phrase=phrase):
                self.assertIn(phrase, k8s_doc)

        pve_surface = norm(
            doc_text("frontend-modern/src/features/proxmox/ProxmoxPageSurface.tsx")
        )
        for marker in (
            'data-testid="pve-overview-collection-notice"',
            "Some Proxmox VE collections failed.",
            "Affected node and guest readings from Proxmox may be missing or out of date.",
            'data-testid="pve-overview-stale-notice"',
            "Some Proxmox VE readings are stale.",
            "Treat affected node and guest readings from Proxmox as historical, not current.",
            'data-testid="pve-overview-stale-detail"',
        ):
            with self.subTest(source="ProxmoxPageSurface.tsx", marker=marker):
                self.assertIn(marker, pve_surface)

        pve_stale_summary = doc_text(
            "frontend-modern/src/features/proxmox/proxmoxVeStaleSummary.ts"
        )
        for marker in (
            "const PROXMOX_VE_STALE_NODES_NAMED = 3;",
            "return `Last Proxmox VE reading: ${list}.`;",
            "return `${node.name} (no reading time reported)`;",
            "pluralize(remaining, 'more node', 'more nodes')",
            "return `Affected: ${pluralize(guestCount, 'guest', 'guests')}.`;",
            "describeProxmoxVeReadingGroup(summary.nodes, summary.guestCount, now)",
            "export const describeFailedProxmoxVeReadings =",
        ):
            with self.subTest(source="proxmoxVeStaleSummary.ts", marker=marker):
                self.assertIn(marker, pve_stale_summary)

        truenas_surface = doc_text(
            "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
        )
        for marker in (
            "getTrueNASStaleNotice(resource)",
            "status === 'pending' && !getResourceStaleness(resource)",
            "TrueNAS collection failed",
            'href="/docs/TRUENAS#stale-truenas-data"',
            "Some TrueNAS readings are stale",
            "An online Pulse agent does not confirm that TrueNAS is still updating.",
            "Health alerts may be missing or still reflect an earlier poll.",
        ):
            with self.subTest(source="TrueNASPageSurface.tsx", marker=marker):
                self.assertIn(marker, truenas_surface)

        k8s_surface = norm(
            doc_text("frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx")
        )
        for marker in (
            "function KubernetesStaleReadingsBanner",
            "activeTab() !== 'overview'",
            "<KubernetesStaleReadingsBanner model={model} />",
            "getKubernetesSourceFreshnessKind(resource)",
            "const group = kind === 'stale' ? stale : collection",
            "<Show when={warnings().stale}>",
            "<Show when={warnings().collection}>",
            "Some Kubernetes readings are stale",
            "Some Kubernetes collection sources are degraded",
            "Readiness and alerts may reflect an older report. Check that the Pulse agent is still reporting Kubernetes data.",
        ):
            with self.subTest(source="KubernetesPageSurface.tsx", marker=marker):
                self.assertIn(marker, k8s_surface)

        storage_surface = doc_text("frontend-modern/src/components/Storage/Storage.tsx")
        for marker in (
            'data-testid="storage-stale-notice"',
            'data-testid="storage-collection-notice"',
            "Some storage pool readings are stale.",
            "Capacity, usage, and",
            "health for affected pools show the last successful poll, not current conditions.",
            "Some storage pool collections failed.",
            "health for affected pools show the last successful poll because Pulse could not",
            "refresh storage data.",
            "Some physical disk readings are stale.",
            "SMART health, temperature,",
            "and wear for affected disks show the last successful poll, not current conditions.",
            "Some physical disk collections failed.",
            "and wear for affected disks show the last successful poll because Pulse could not",
            "refresh disk data.",
        ):
            with self.subTest(source="Storage.tsx", marker=marker):
                self.assertIn(marker, storage_surface)

        storage_model = doc_text(
            "frontend-modern/src/components/Storage/useStoragePageModel.ts"
        )
        for marker in (
            "const staleReadingsNoticeKind = createMemo<'pools' | 'disks' | null>",
            "visibleDisks.some((disk) => extractPhysicalDiskFreshness(disk).freshness === 'stale')",
            "filteredRecords().some((record) => record.freshness === 'stale')",
        ):
            with self.subTest(source="useStoragePageModel.ts", marker=marker):
                self.assertIn(marker, storage_model)

    def test_faq_documents_vsphere_overview_and_health_stale_banner(self):
        faq = norm(
            doc_text("docs/FAQ.md")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**VMware → Overview** and **VMware → Health**",
            "**Some vSphere health readings are stale**",
            "`New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.`",
            "without treating unknown or pending sightings as stale",
            "preserving existing alarm severity, age, and detail",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        vmware_surface = norm(
            doc_text("frontend-modern/src/features/vmware/VmwarePageSurface.tsx")
        )
        for marker in (
            "Some vSphere health readings are stale",
            "New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.",
        ):
            with self.subTest(source="VmwarePageSurface.tsx", marker=marker):
                self.assertIn(marker, vmware_surface)

    def test_unified_agent_documents_windows_probe_access_denied_recovery(self):
        agent_doc = norm(
            doc_text("docs/UNIFIED_AGENT.md")
            .split("### Agent Not Updating\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "`downloaded executable --version failed` with `Access is denied`",
            "before the updater replaced the service executable",
            "Older agents can report a `pulse-agent-*.tmp` path.",
            "Agents that stage a `pulse-agent-*.exe` file retry some launch failures briefly",
            "persistent denial still stops the update",
            "The message does not identify the process or policy responsible.",
            "Keep endpoint protection and TLS verification enabled.",
            "**Settings → Infrastructure → Agent Doctor**",
            "`install.ps1` to prepare a `.exe` binary before replacing the service",
            "**Local Machine** Trusted Root Certification Authorities store",
            "Pulse agent runs as a Windows service",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, agent_doc)

        identity_go = doc_text("internal/agentupdate/identity.go")
        self.assertIn('downloaded executable %s failed: %w', identity_go)

        install_ps1 = doc_text("scripts/install.ps1")
        self.assertIn("'.pulse-agent-' + [Guid]::NewGuid().ToString('N') + '.exe'", install_ps1)

    def test_pbs_and_pmg_help_document_last_report_and_service_health_states(self):
        pbs = doc_text("docs/PBS.md")
        pbs_section = norm(
            pbs.split("### Stale PBS readings and unread datastore capacity\n", 1)[1].split(
                "\n### ", 1
            )[0]
        )
        for phrase in (
            "Retained datastore job results are labelled **Last report** in the desktop **Jobs** and narrow **State** columns",
            "**Service connection health in the detail drawer:**",
            "shows green **Healthy** only for an explicit `healthy` or `online` state",
            "An `unhealthy` connection renders red **Unhealthy** (distinct from **Offline**)",
            "unrecognised or qualified states stay neutral rather than being certified healthy",
        ):
            with self.subTest(doc="PBS.md", phrase=phrase):
                self.assertIn(phrase, pbs_section)

        pmg = doc_text("docs/MAIL_GATEWAY.md")
        pmg_view = norm(
            pmg.split("## Read the Mail Gateway view\n", 1)[1].split("\n## ", 1)[0]
        )
        for phrase in (
            "Non-healthy rows name their state (such as **Offline** or the active alert or degraded state) as text directly beneath the instance name",
            "only an explicit `healthy` or `online` state shows green **Healthy**, keeping **Unhealthy** red and distinct from **Offline**",
            "Non-healthy state text beneath the instance name also stays visible alongside **Readings stale**",
        ):
            with self.subTest(doc="MAIL_GATEWAY.md", phrase=phrase):
                self.assertIn(phrase, pmg_view)

        pbs_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        )
        for marker in (
            "const STALE_JOB_NOTE = 'Last report';",
            "row.pollStale && compactState().jobs && row.jobs.state !== 'none'",
            "row.pollStale && row.jobs.state !== 'none'",
            "{STALE_JOB_NOTE}",
        ):
            with self.subTest(source="ProxmoxBackupServersTable.tsx", marker=marker):
                self.assertIn(marker, pbs_table)

        pmg_table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx"
        )
        for marker in (
            "indicator().variant !== 'success' &&",
            "indicator().label !== STALE_READINGS",
            "{indicator().label}",
            'data-proxmox-pmg-stale="gateway"',
            "{notice().badge}",
        ):
            with self.subTest(source="ProxmoxMailGatewayTable.tsx", marker=marker):
                self.assertIn(marker, pmg_table)

        pmg_notice = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxMailGatewayDrawer.tsx"
        )
        self.assertIn("badge: age ? `Readings stale · ${age}` : 'Readings stale',", pmg_notice)
        self.assertIn("badge: 'Poll failed',", pmg_notice)

        service_health = doc_text(
            "frontend-modern/src/utils/serviceHealthPresentation.ts"
        )
        for marker in (
            "if (normalized === 'healthy' || normalized === 'online')",
            "if (normalized === 'unhealthy')",
            "label: 'Unhealthy'",
            "label: 'Offline'",
            "label: 'Unknown'",
        ):
            with self.subTest(source="serviceHealthPresentation.ts", marker=marker):
                self.assertIn(marker, service_health)

    def test_zfs_vm_disk_and_truenas_disk_help_document_storage_stale_banners(self):
        zfs = norm(doc_text("docs/ZFS_MONITORING.md"))
        for phrase in (
            "**Storage → Pools** shows a filter-aware warning banner above the table",
            "**Some storage pool readings are stale.**",
            "`Capacity, usage, and health for affected pools show the last successful poll, not current conditions.`",
            "hiding automatically when filters narrow to current-only pools or live reporting recovers",
        ):
            with self.subTest(doc="ZFS_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, zfs)

        vm_disk = norm(doc_text("docs/VM_DISK_MONITORING.md"))
        for phrase in (
            "On **Storage → Physical Disks**, any visible stale disk triggers a filter-aware warning banner above the table",
            "**Some physical disk readings are stale.**",
            "`SMART health, temperature, and wear for affected disks show the last successful poll, not current conditions.`",
            "hiding automatically when filters narrow to current-only disks or live reporting recovers",
        ):
            with self.subTest(doc="VM_DISK_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, vm_disk)

        truenas_disk = norm(
            doc_text("docs/TRUENAS.md")
            .split("## Disk temperature and health\n", 1)[1]
            .split("## Multiple TrueNAS Systems", 1)[0]
        )
        for phrase in (
            "**Storage → Physical Disks** shows a filter-aware warning banner above the table whenever visible disks are stale",
            "**Some physical disk readings are stale.**",
            "`SMART health, temperature, and wear for affected disks show the last successful poll, not current conditions.`",
            "hiding automatically when filters narrow to current-only disks or live polling recovers",
        ):
            with self.subTest(doc="TRUENAS.md", phrase=phrase):
                self.assertIn(phrase, truenas_disk)

        storage_ui = doc_text("frontend-modern/src/components/Storage/Storage.tsx")
        for marker in (
            'data-testid="storage-stale-notice"',
            "Some storage pool readings are stale.",
            "Capacity, usage, and",
            "health for affected pools show the last successful poll, not current conditions.",
            "Some physical disk readings are stale.",
            "SMART health, temperature,",
            "and wear for affected disks show the last successful poll, not current conditions.",
        ):
            with self.subTest(source="Storage.tsx", marker=marker):
                self.assertIn(marker, storage_ui)

    def test_recovery_and_faq_document_proxmox_replication_stale_banner(self):
        recovery = norm(
            doc_text("docs/RECOVERY.md")
            .split("## Proxmox replication freshness\n", 1)[1]
            .split("\n## ", 1)[0]
        )
        for phrase in (
            "a filter-aware warning banner appears above the table",
            "**Some replication job readings are stale.**",
            "`Affected status, sync times, duration, and failure counts reflect the last successful Proxmox poll, not current conditions.`",
            "hiding automatically when active filters narrow to current-only jobs or when live polling recovers",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, recovery)

        faq = norm(
            doc_text("docs/FAQ.md")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Proxmox Replication** (`/proxmox/replication`)",
            "**Some replication job readings are stale.**",
            "`Affected status, sync times, duration, and failure counts reflect the last successful Proxmox poll, not current conditions.`",
            "**Some replication job collections failed.**",
            "hiding automatically when active filters narrow to current-only jobs or live polling recovers",
            "explicit collection error (`error`, `failed`, or `unauthorized`), those rows display **Poll failed · `<age>`** or **Poll failed** (**Poll failed** on phones) instead, expanded drawers lead with **Poll failed.** instead of **Stale data.**, and search matches both `poll failed` and `stale`",
            "[Proxmox replication freshness](RECOVERY.md#proxmox-replication-freshness)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        )
        for marker in (
            "const hasStaleDisplayedJobs = createMemo(() =>",
            # Only source evidence drives this filter-aware Proxmox warning.
            # A failed inventory refresh is a separate table-wide warning.
            "filtered().some((job) => Boolean(staleNoticeByJobId().get(job.id))),",
            '<Show when={showingRetainedJobs()}>',
            'data-testid="proxmox-replication-retained-notice"',
            "Could not refresh replication jobs.",
            'actionAriaLabel="Refresh replication jobs"',
            'data-testid="proxmox-replication-stale-notice"',
            "Some replication job readings are stale.",
            "Affected status, sync",
            "times, duration, and failure counts reflect the last successful Proxmox poll, not",
            "current conditions.",
            "`Poll failed · ${age}`",
            ": 'Poll failed'",
            "compactBadge: collectionFailed ? 'Poll failed' : 'Stale'",
            "notice().kind === 'collection-error' ? 'Poll failed.' : 'Stale data.'",
            "staleNotice.kind === 'collection-error' ? ' stale data' : ''",
        ):
            with self.subTest(source="ProxmoxReplicationTable.tsx", marker=marker):
                self.assertIn(marker, table)

    def test_faq_documents_docker_applications_stale_banner(self):
        faq = norm(
            doc_text("docs/FAQ.md")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "On **Docker → Applications** (`/docker/applications`), whenever any displayed Compose application has stale readings, a filter-aware warning banner",
            "**Some Compose application readings are stale.**",
            "`Affected service, container, and status figures reflect the last successful Docker report, not current conditions.`",
            "hides automatically when active status or search filters narrow to current-only applications or when live readings recover",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        apps = doc_text("frontend-modern/src/features/docker/DockerApplications.tsx")
        for marker in (
            "const hasStaleDisplayedApplications = createMemo(() =>",
            "filteredEntries().some((entry) => Boolean(entry.staleness)),",
            'data-testid="docker-applications-stale-notice"',
            "Some Compose application readings are stale.",
            "Affected service,",
            "container, and status figures reflect the last successful Docker report, not",
            "current conditions.",
        ):
            with self.subTest(source="DockerApplications.tsx", marker=marker):
                self.assertIn(marker, apps)

    def test_truenas_guide_documents_storage_tab_stale_banner(self):
        truenas = norm(
            doc_text("docs/TRUENAS.md")
            .split("### Stale TrueNAS data\n", 1)[1]
            .split("### Disabling TrueNAS integration", 1)[0]
        )
        for phrase in (
            "**TrueNAS → Storage** (`/truenas/storage`) separates explicit collection failures from silent staleness with two independent, filter-aware warning banners above the table",
            "**Some TrueNAS storage readings are stale.**",
            "`Affected pool, dataset, and disk capacity, health, and temperature figures reflect the last successful TrueNAS poll, not current conditions.`",
            "**Some TrueNAS storage collections failed.**",
            "`Affected pool, dataset, and disk capacity, health, and temperature figures reflect the last successful TrueNAS poll because Pulse could not refresh TrueNAS storage data. Check the affected TrueNAS connections in Settings.`",
            "hiding independently when active status, storage type, or search filters narrow to current-only items or when live readings recover",
        ):
            with self.subTest(doc="TRUENAS.md", phrase=phrase):
                self.assertIn(phrase, truenas)

        table = norm(
            doc_text("frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx")
        )
        for marker in (
            "const hasImpairedDisplayedRows = createMemo(() =>",
            "sortedRows().some((row) => Boolean(getTrueNASStaleNotice(row.resource))),",
            "partitionTrueNASWarningSystems(entries)",
            'data-testid="truenas-storage-collection-notice"',
            "Some TrueNAS storage collections failed.",
            'data-testid="truenas-storage-stale-notice"',
            "Some TrueNAS storage readings are stale.",
            "Affected pool, dataset, and disk capacity, health, and temperature figures reflect the last successful TrueNAS poll, not current conditions.",
        ):
            with self.subTest(source="TrueNASStorageTopologyTable.tsx", marker=marker):
                self.assertIn(marker, table)

    def test_mail_gateway_guide_documents_table_stale_banner(self):
        pmg = norm(
            doc_text("docs/MAIL_GATEWAY.md")
            .split("### When readings are stale\n", 1)[1]
            .split("\n## ", 1)[0]
        )
        for phrase in (
            "**Proxmox → Mail Gateway** (`/proxmox/mail`) shows a filter-aware warning banner above the table whenever any displayed gateway has stale PMG readings",
            "**Some Mail Gateway readings are stale.**",
            "`Affected uptime, mail-flow, quarantine, and queue figures reflect the last successful Mail Gateway poll, not current conditions.`",
            "hiding automatically when active status or search filters narrow to current-only gateways or when live readings recover",
        ):
            with self.subTest(doc="MAIL_GATEWAY.md", phrase=phrase):
                self.assertIn(phrase, pmg)

        table = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx"
        )
        for marker in (
            "const hasStaleDisplayedInstances = createMemo(() =>",
            "tableState.filtered().some(hasStaleMailGatewayReadings),",
            'data-testid="proxmox-mail-gateway-stale-notice"',
            "Some Mail Gateway readings are stale.",
            "Affected uptime, mail-flow,",
            "quarantine, and queue figures reflect the last successful Mail Gateway poll, not",
            "current conditions.",
        ):
            with self.subTest(source="ProxmoxMailGatewayTable.tsx", marker=marker):
                self.assertIn(marker, table)

    def test_faq_mail_gateway_documents_failed_connections_and_banner(self):
        faq = doc_text("docs/FAQ.md")
        no_data = norm(faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0])
        table = norm(
            doc_text("frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx")
        )
        drawer = doc_text(
            "frontend-modern/src/features/proxmox/ProxmoxMailGatewayDrawer.tsx"
        )
        collection_body = (
            "Affected uptime, mail-flow, quarantine, and queue figures may be missing "
            "or out of date. Check the affected Mail Gateway connections in Settings."
        )
        self.assertIn("Some Mail Gateway collections failed.", table)
        self.assertIn(collection_body, table)
        self.assertIn(". This poll did not return readings. ", table)
        self.assertIn("badge: 'Poll failed',", drawer)
        self.assertIn("'PMG API connection failed'", drawer)

        for phrase in (
            "**Some Mail Gateway collections failed.**",
            f"`{collection_body}`",
            "the row shows **Poll failed** instead of **Readings stale**",
            "the banner says **no reading time reported**",
            "the expanded drawer shows **Poll failed. This poll did not return readings.**",
            "`PMG API connection failed`",
            "search matches `poll failed` alongside `readings stale` and `stale data`",
            "**Readings stale. Showing the last poll.**",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, no_data)
        self.assertNotIn(
            "quarantine, and queue figures reflect the last values received before polling failed.",
            no_data,
        )

    def test_unified_resources_documents_platform_stale_reading_banners(self):
        unified = doc_text("docs/UNIFIED_RESOURCES.md")
        section = norm(
            unified.split("### Platform stale-reading banners\n", 1)[1].split(
                "\n## API", 1
            )[0]
        )
        banners = (
            (
                "Some Proxmox VE collections failed.",
                "frontend-modern/src/features/proxmox/ProxmoxPageSurface.tsx",
            ),
            (
                "Some Proxmox VE readings are stale.",
                "frontend-modern/src/features/proxmox/ProxmoxPageSurface.tsx",
            ),
            (
                "Some storage pool readings are stale.",
                "frontend-modern/src/components/Storage/Storage.tsx",
            ),
            (
                "Some storage pool collections failed.",
                "frontend-modern/src/components/Storage/Storage.tsx",
            ),
            (
                "Some physical disk readings are stale.",
                "frontend-modern/src/components/Storage/Storage.tsx",
            ),
            (
                "Some physical disk collections failed.",
                "frontend-modern/src/components/Storage/Storage.tsx",
            ),
            (
                "Some Ceph cluster readings are stale.",
                "frontend-modern/src/features/proxmox/ProxmoxCephTable.tsx",
            ),
            (
                "Some replication job readings are stale.",
                "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx",
            ),
            (
                "Some Mail Gateway readings are stale.",
                "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx",
            ),
            (
                "Some Compose application readings are stale.",
                "frontend-modern/src/features/docker/DockerApplications.tsx",
            ),
            (
                "Some Kubernetes readings are stale",
                "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx",
            ),
            (
                "Some TrueNAS readings are stale",
                "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx",
            ),
            (
                "Some TrueNAS storage readings are stale.",
                "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx",
            ),
            (
                "Some vSphere health readings are stale",
                "frontend-modern/src/features/vmware/VmwarePageSurface.tsx",
            ),
        )
        for phrase, rel_source in banners:
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, section)
            with self.subTest(source=rel_source, marker=phrase):
                self.assertIn(phrase, doc_text(rel_source))

        for phrase in (
            "all seven Kubernetes tabs",
            "excluding pending or agent-only staleness",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, section)

    def test_unified_resources_documents_capacity_percentage_point_scale(self):
        unified = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "canonical `0`–`100` percentage-point scale",
            "sub-1% usage such as `0.88%` stays in percentage points",
            "Proxmox and PBS CPU ratios are normalised into percentage points",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, unified)

        metrics_src = doc_text("internal/unifiedresources/metrics.go")
        for marker in (
            "Proxmox and PBS CPU inputs can be ratios. Their capacity usage inputs",
            "already carry percentage points, including 0..1, and must not use this.",
            "func percentFromCPUUsage(value float64) float64",
            "Percent: node.Memory.Usage",
            "Percent: node.Disk.Usage",
        ):
            with self.subTest(source="internal/unifiedresources/metrics.go", marker=marker):
                self.assertIn(marker, metrics_src)

    def test_help_documents_unreported_kubernetes_resource_quota_values(self):
        k8s_doc = doc_text("docs/KUBERNETES.md")
        quota_section = norm(
            k8s_doc.split("### Unreported ResourceQuota usage and limits\n", 1)[1].split(
                "\n### ", 1
            )[0]
        )
        for phrase in (
            "**Kubernetes → Configuration** (`/kubernetes/configuration`)",
            "**ResourceQuota** rows in the **Policy** table",
            "separate missing observations from an observed `0` or an absent limit",
            "`Limits not reported`",
            "`<resource> unknown/<limit>`",
            "`<resource> <usage>/—`",
            "`No quota values`",
            "**Quota (used of hard limit)**",
            "`Usage not reported · limit <limit>`",
            "`<usage> used · limit not reported`",
            "`Usage not reported · limit not reported`",
        ):
            with self.subTest(doc="KUBERNETES.md", phrase=phrase):
                self.assertIn(phrase, quota_section)

        policy_table = doc_text(
            "frontend-modern/src/features/kubernetes/KubernetesPolicyTable.tsx"
        )
        for marker in (
            "usage || 'unknown'",
            "limit || '—'",
            "'Limits not reported'",
            "label: 'Quota (used of hard limit)'",
            "'Usage not reported'",
            "'limit not reported'",
        ):
            with self.subTest(
                source="frontend-modern/src/features/kubernetes/KubernetesPolicyTable.tsx",
                marker=marker,
            ):
                self.assertIn(marker, policy_table)

    def test_unified_agent_documents_capped_nvme_smart_counters(self):
        doc = norm(doc_text("docs/UNIFIED_AGENT.md"))
        for phrase in (
            "128-bit SMART counter (`media_errors`, `power_on_hours`, `power_cycles`, or `unsafe_shutdowns`) above the 64-bit reporting limit",
            "keeps the drive's health, temperature, wear, and remaining SMART readings instead of dropping the record",
            "**At or above reporting limit**",
            "`Media errors detected (count at or above reporting limit)`",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, doc)

        smartctl = doc_text("internal/hostagent/smartctl.go")
        for marker in (
            "func normalizeNVMeSMARTCounter(raw json.RawMessage) *int64",
            'PowerOnHours    json.RawMessage `json:"power_on_hours"`',
            'UnsafeShutdowns json.RawMessage `json:"unsafe_shutdowns"`',
            'MediaErrors     json.RawMessage `json:"media_errors"`',
            'PowerCycles     json.RawMessage `json:"power_cycles"`',
        ):
            with self.subTest(source="internal/hostagent/smartctl.go", marker=marker):
                self.assertIn(marker, smartctl)

        risk = doc_text("internal/storagehealth/risk.go")
        self.assertIn(
            'Media errors detected (count at or above reporting limit)',
            risk,
        )

        presentation = doc_text(
            "frontend-modern/src/features/storageBackups/diskDetailPresentation.ts"
        )
        self.assertIn(
            "const NVME_COUNTER_LIMIT_LABEL = 'At or above reporting limit';",
            presentation,
        )

    def test_faq_and_temperature_monitoring_document_capped_nvme_smart_counters(self):
        for rel_path, expected_phrases in (
            (
                "docs/FAQ.md",
                (
                    "128-bit SMART counter (`media_errors`, `power_on_hours`, `power_cycles`, or `unsafe_shutdowns`) above the 64-bit reporting limit",
                    "keeps the drive's health, temperature, wear, and remaining SMART readings instead of dropping the record",
                    "**At or above reporting limit**",
                    "`Media errors detected (count at or above reporting limit)`",
                    "[S.M.A.R.T. Disk Health](UNIFIED_AGENT.md#smart-disk-health)",
                ),
            ),
            (
                "docs/TEMPERATURE_MONITORING.md",
                (
                    "128-bit SMART counter (`media_errors`, `power_on_hours`, `power_cycles`, or `unsafe_shutdowns`) above the 64-bit reporting limit",
                    "keeps the drive's SMART temperature, health, wear, and remaining readings instead of dropping the record",
                    "**At or above reporting limit**",
                    "`Media errors detected (count at or above reporting limit)`",
                    "[S.M.A.R.T. Disk Health](UNIFIED_AGENT.md#smart-disk-health)",
                ),
            ),
        ):
            doc = norm(doc_text(rel_path))
            for phrase in expected_phrases:
                with self.subTest(doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, doc)

    def test_kubernetes_guide_documents_live_ticking_stale_ages(self):
        k8s_doc = doc_text("docs/KUBERNETES.md")
        k8s_section = norm(k8s_doc.split("### Stale Kubernetes readings\n", 1)[1])
        for phrase in (
            "append the silence age (`Stale data · <age>`, `Collection error · <age>`, or `Collection degraded · <age>`) and tick live in lockstep with the top banner",
            "Each cue shows the live age of the last Kubernetes report when Pulse knows it.",
            "whose silence age ticks live while the drawer stays open",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, k8s_section)

        detail = doc_text("frontend-modern/src/features/kubernetes/KubernetesRecordDetail.tsx")
        for marker in (
            "const LiveKubernetesStaleDataCue",
            "export const useLiveKubernetesFreshness =",
            "const LiveKubernetesStaleReadingsNoticeBody",
            "<Show when={notice()?.age}>{(age) => <> · {age()}</>}</Show>",
        ):
            with self.subTest(detail_marker=marker):
                self.assertIn(marker, detail)

        alerts_table = doc_text(
            "frontend-modern/src/features/platformPage/PlatformAlertsTable.tsx"
        )
        for marker in (
            "const resolveStaleNotice = (incident: T) => {",
            "<Show when={stale().age}>{(age) => <> · {age()}</>}</Show>",
        ):
            with self.subTest(alerts_marker=marker):
                self.assertIn(marker, alerts_table)

    def test_faq_and_unified_resources_separate_ceph_and_replication_collection_failures(self):
        ceph_failed = (
            "Health, monitors, OSDs, pools and capacity are last known. "
            "Check the VE connection in Settings or the host agent."
        )
        replication_failed = (
            "Affected status, sync times, duration, and failure counts reflect the last "
            "values received before polling failed. Check the affected Proxmox VE "
            "connections in Settings."
        )
        ceph_table = norm(doc_text("frontend-modern/src/features/proxmox/ProxmoxCephTable.tsx"))
        replication_table = norm(
            doc_text("frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx")
        )
        model = doc_text("frontend-modern/src/features/proxmox/proxmoxCephClusterDrawerModel.ts")
        self.assertIn("Some Ceph cluster collections failed.", ceph_table)
        self.assertIn(ceph_failed, ceph_table)
        self.assertIn("Some replication job collections failed.", replication_table)
        self.assertIn(replication_failed, replication_table)
        for marker in (
            "`Ceph collection failed${ageSuffix}`",
            "`Ceph authentication failed${ageSuffix}`",
        ):
            self.assertIn(marker, model)

        faq = doc_text("docs/FAQ.md")
        ceph_section = norm(faq.split("### Does Pulse monitor Ceph?\n", 1)[1].split("\n### ", 1)[0])
        no_data = norm(faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0])
        for phrase in ("**Some Ceph cluster collections failed.**", f"`{ceph_failed}`", "Both banners can show at once"):
            with self.subTest(section="Does Pulse monitor Ceph?", phrase=phrase):
                self.assertIn(phrase, ceph_section)
        for phrase in (
            "**Some Ceph cluster collections failed.**",
            "so a quiet cluster cannot hide a failed one",
            "`Ceph collection failed`",
            "`Ceph authentication failed`",
            "**Some replication job collections failed.**",
            f"`{replication_failed}`",
        ):
            with self.subTest(section="No data showing?", phrase=phrase):
                self.assertIn(phrase, no_data)
        self.assertNotIn(
            "When Proxmox polling goes quiet or hits a collection error, **Proxmox → Ceph** shows a filter-aware warning banner above the table (**Some Ceph cluster readings are stale.**",
            ceph_section,
        )

        unified = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Some Ceph cluster collections failed.** and **Some replication job collections failed.** banners",
            "so a stale source cannot hide a failed one",
            "labelled with that connection (`(<instance>)`)",
            "**Proxmox → Mail Gateway** likewise shows a separate **Some Mail Gateway collections failed.** banner",
            "pointing to the affected Mail Gateway connections in Settings",
            "labels gateways that share a name with their PMG host (`<name> (<PMG host>)`)",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", phrase=phrase):
                self.assertIn(phrase, unified)

    def test_temperature_monitoring_guide_documents_stale_and_poll_failed_disk_temperatures(self):
        doc = norm(doc_text("docs/TEMPERATURE_MONITORING.md"))
        for phrase in (
            "retains the last-known reading rather than blanking it or raising a live **Running Hot** verdict",
            "the affected disk row shows **Poll failed** (`Poll failed · <age>` when the last reading age is known) instead of **Stale** or **Stale data** while keeping **Replace Now** or **Needs Attention** visible",
            "leads with **Poll failed. Retained last-known disk readings.** alongside any reported poll error (or **Stale data. Retained last-known disk readings.** for quiet staleness)",
            "The drawer labels the retained value **Last known temperature** and defers temperature and SMART history charts as last-known values until live reporting recovers.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        disk_presentation = doc_text(
            "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        )
        disk_drawer = doc_text(
            "frontend-modern/src/features/storageBackups/diskDrawerPresentation.ts"
        )
        disk_detail = doc_text(
            "frontend-modern/src/features/storageBackups/diskDetailPresentation.ts"
        )
        self.assertIn("Retained last-known disk readings.", disk_presentation)
        self.assertIn("label: 'Running Hot'", disk_presentation)
        self.assertIn("temperature.current ? 'Temperature' : 'Last known temperature'", disk_drawer)
        self.assertIn("label: 'Last known temperature'", disk_detail)

    def test_unified_resources_documents_whole_map_two_minute_reading_expiry(self):
        doc = " ".join(doc_text("docs/UNIFIED_RESOURCES.md").split())
        for phrase in (
            "If the entire map goes two minutes without a new sample, healthy dots change to **not reporting** across both layouts, the inspector, and saved images while keeping warnings, critical findings, and off states visible, and restore reported health automatically when fresh readings arrive.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        map_model = doc_text(
            "frontend-modern/src/features/infrastructureMap/infrastructureMapModel.ts"
        )
        self.assertIn("export const MAP_LIVE_SAMPLE_MAX_AGE_MS = 2 * 60 * 1000;", map_model)

    def test_api_docs_document_stalled_websocket_state_build_logging(self):
        hub = doc_text("internal/websocket/hub.go")
        for marker in (
            "stateBuildStallThreshold  = 30 * time.Second",
            "stateBuildStallCheckInterval = 5 * time.Second",
            "stateBuildStallStackInterval = time.Hour",
            "stateBuildStallStackLimit = 256 << 10",
            'Str("action", "state_build_stalled")',
            'Msg("WebSocket state build stalled")',
            'Bool("stacks_omitted", true)',
            'Str("action", "state_build_stall_cleared")',
            'Msg("WebSocket state build stall cleared")',
            '"\\n[truncated]"',
        ):
            with self.subTest(source="hub.go", marker=marker):
                self.assertIn(marker, hub)

        api_health = " ".join(
            doc_text("docs/API.md")
            .split("### System Health\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        for phrase in (
            "Starting in `v6.12.0` builds (not in `v6.10.0` or `v6.11.0`)",
            "watches the shared slot every 5 seconds",
            '`action: "state_build_stalled"`',
            "`WebSocket state build stalled`",
            "grouped `debug=1` goroutine profile in `goroutines` (without argument values), capped at 256 KiB with a `[truncated]` marker",
            "`stacks_omitted: true`",
            '`action: "state_build_stall_cleared"`',
            "`WebSocket state build stall cleared`",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_health)

        troubleshooting_stalled = norm(
            doc_text("docs/TROUBLESHOOTING.md")
            .split("### Health is green but the dashboard is stalled\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Checking server logs?**",
            "Starting in `v6.12.0` builds (not in `v6.10.0` or `v6.11.0`)",
            '`action: "state_build_stalled"`',
            '`action: "state_build_stall_cleared"`',
            "[System Health](API.md#system-health)",
        ):
            with self.subTest(doc="TROUBLESHOOTING.md", phrase=phrase):
                self.assertIn(phrase, troubleshooting_stalled)

    def test_shipped_public_docs_mirrors_match_byte_for_byte(self):
        for name in (
            "AGENT_SECURITY.md",
            "ALERTING.md",
            "API.md",
            "FAQ.md",
            "KUBERNETES.md",
            "MAIL_GATEWAY.md",
            "PBS.md",
            "RECOVERY.md",
            "REVERSE_PROXY.md",
            "TEMPERATURE_MONITORING.md",
            "TROUBLESHOOTING.md",
            "TRUENAS.md",
            "UNIFIED_AGENT.md",
            "UNIFIED_RESOURCES.md",
            "UPGRADE_v6.md",
            "VM_DISK_MONITORING.md",
            "ZFS_MONITORING.md",
        ):
            with self.subTest(doc=name):
                self.assertEqual(
                    (ROOT / "docs" / name).read_bytes(),
                    (ROOT / "frontend-modern/public/docs" / name).read_bytes(),
                )


if __name__ == "__main__":
    unittest.main()
