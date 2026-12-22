from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class FaqDegradedCollectionAndSsoDocsTest(unittest.TestCase):
    def test_faq_mirror_matches_source(self):
        self.assertEqual(
            (ROOT / "docs/FAQ.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/FAQ.md").read_bytes(),
        )

    def test_faq_documents_vsphere_degraded_collection_and_search(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Collection error** on affected ESXi host rows when vCenter collection fails",
            "vSphere host, datastore, network, and VM search indexes stale labels and recorded vCenter collection-error messages",
            "**Some vSphere collections failed**",
            "**Some vSphere collection sources are degraded**",
            "`New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.`",
            "an empty Health list is qualified rather than claiming no active issues",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        surface = norm(
            (ROOT / "frontend-modern/src/features/vmware/VmwarePageSurface.tsx").read_text(
                encoding="utf-8"
            )
        )
        for marker in (
            "Some vSphere collections failed",
            "Some vSphere collection sources are degraded",
            "New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.",
        ):
            with self.subTest(source="VmwarePageSurface.tsx", marker=marker):
                self.assertIn(marker, surface)

        hosts_table = (
            ROOT / "frontend-modern/src/features/vmware/VsphereHostsTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Collection error", hosts_table)

    def test_faq_documents_kubernetes_degraded_collection_banner(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Collection error** / **Collection degraded**",
            "**Some Kubernetes collection sources are degraded**",
            "`Readiness and alerts may reflect an older report because Pulse could not refresh Kubernetes data. Check the Pulse agent and cluster API connection.`",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        surface = norm(
            (
                ROOT
                / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
            ).read_text(encoding="utf-8")
        )
        for marker in (
            "Some Kubernetes collection sources are degraded",
            "Readiness and alerts may reflect an older report because Pulse could not refresh Kubernetes data. Check the Pulse agent and cluster API connection.",
        ):
            with self.subTest(source="KubernetesPageSurface.tsx", marker=marker):
                self.assertIn(marker, surface)

    def test_faq_documents_docker_collection_error_banners_and_cues(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "Docker **Active Alerts** rows from a Docker source reporting an explicit `error`, `failed`, or `unauthorized` collection failure likewise read **Collection error**",
            "**Some Compose application collections failed.**",
            "**Some Docker Swarm collections failed.**",
            "**Some Docker image collections failed.**",
            "**Some Docker storage collections failed.**",
            "**Some Docker network collections failed.**",
            "`Collection error · <age>`",
            "`Last Docker reading:`",
            "`Last Docker report: <age> ago`",
            "On narrow phone viewports, the inline **Stale data** or **Collection error** cue stacks below the row name",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        resource_staleness = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        docker_apps = (
            ROOT / "frontend-modern/src/features/docker/DockerApplications.tsx"
        ).read_text(encoding="utf-8")
        docker_shared = (
            ROOT / "frontend-modern/src/features/docker/DockerNativeTableShared.tsx"
        ).read_text(encoding="utf-8")
        docker_images = (
            ROOT / "frontend-modern/src/features/docker/DockerImagesTable.tsx"
        ).read_text(encoding="utf-8")
        docker_networks = (
            ROOT / "frontend-modern/src/features/docker/DockerNetworksTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';", resource_staleness)
        self.assertIn("Last Docker report: ${age} ago", resource_staleness)
        self.assertIn("Some Compose application collections failed.", docker_apps)
        self.assertIn("Some Docker Swarm collections failed.", docker_shared)
        self.assertIn("Some Docker storage collections failed.", docker_shared)
        self.assertIn("Some Docker image collections failed.", docker_images)
        self.assertIn("Some Docker network collections failed.", docker_networks)

    def test_faq_documents_truenas_overview_collection_failure_banner(self):
        faq_text = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        truenas_section = norm(
            faq_text.split("### Does Pulse monitor TrueNAS?\n", 1)[1].split("\n### ", 1)[0]
        )
        no_data_section = norm(
            faq_text.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**TrueNAS → Overview** (`/truenas/overview`)",
            "**TrueNAS collection failed**",
            "**Some TrueNAS readings are stale**",
            "**How to check TrueNAS polling**",
            "[Stale TrueNAS data](TRUENAS.md#stale-truenas-data)",
        ):
            with self.subTest(section="Does Pulse monitor TrueNAS?", phrase=phrase):
                self.assertIn(phrase, truenas_section)

        for phrase in (
            "**TrueNAS collection failed**",
            "`Health alerts may be missing or out of date. Check the affected TrueNAS connections in Settings, even if the Pulse agent is online.`",
            "affected **Systems** and **Health Alerts** rows show **Collection error**",
            "**How to check TrueNAS polling**",
            "[Stale TrueNAS data](TRUENAS.md#stale-truenas-data)",
        ):
            with self.subTest(section="No data showing?", phrase=phrase):
                self.assertIn(phrase, no_data_section)

        surface = norm(
            (
                ROOT
                / "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
            ).read_text(encoding="utf-8")
        )
        for marker in (
            "Some TrueNAS readings are stale",
            "TrueNAS collection failed",
            "Health alerts may be missing or out of date. Check the affected TrueNAS connections in Settings, even if the Pulse agent is online.",
            'href="/docs/TRUENAS#stale-truenas-data"',
            "How to check TrueNAS polling",
        ):
            with self.subTest(source="TrueNASPageSurface.tsx", marker=marker):
                self.assertIn(marker, surface)

        truenas_doc = (ROOT / "docs/TRUENAS.md").read_text(encoding="utf-8")
        self.assertIn("stale-truenas-data", truenas_doc)

    def test_faq_links_sso_outbound_network_boundaries(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### Can I use Single Sign-On (SSO)?\n", 1)[1]
            .split("\n---", 1)[0]
        )
        for phrase in (
            "[Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches)",
            "always blocks cloud metadata and credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`, `metadata.google.internal`, and `metadata.goog`, with or without a trailing dot) ahead of every allow option",
            "On hosted Pulse Cloud, tenant outbound requests also refuse private and shared/special-use internal ranges (`100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`)",
            "15-second HTTP client timeout on both default and custom CA bundle clients",
            "stalled `jwks_uri` or token endpoint fails cleanly and the next sign-in retries without restarting Pulse",
        ):
            with self.subTest(doc="FAQ.md (SSO)", phrase=phrase):
                self.assertIn(phrase, faq)

        oidc = (ROOT / "docs/OIDC.md").read_text(encoding="utf-8")
        self.assertIn("### Outbound network boundaries for IdP fetches", oidc)

        outbound_src = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        for marker in (
            "169.254.169.0/24",
            "169.254.170.0/24",
            "fd00:ec2::/64",
            "fd20:ce::254",
            "100.100.100.200",
            "192.0.0.192",
            "168.63.129.16",
            "TreatSpecialUseAsPrivate",
        ):
            with self.subTest(source="outbound_http.go", marker=marker):
                self.assertIn(marker, outbound_src)

        tenant_src = (ROOT / "internal/securityutil/tenant_outbound.go").read_text(encoding="utf-8")
        self.assertIn("TreatSpecialUseAsPrivate: true", tenant_src)

        oidc_src = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        self.assertIn("oidcHTTPClientTimeout", oidc_src)

    def test_faq_documents_superseded_bound_token_reinstall_recovery(self):
        agent_section = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### Does updating the Pulse server update every agent immediately?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "If a commands-enabled reinstall is refused because an older unexpired token is still bound to that host's agent ID",
            "`Agent exec token refused`",
            "`bound_by_token_ids` and `bound_by_token_names`",
            "revoke the superseded token in **Settings → Security → API Access**",
            "[Agent Security](AGENT_SECURITY.md)",
        ):
            with self.subTest(doc="FAQ.md (agent reinstall)", phrase=phrase):
                self.assertIn(phrase, agent_section)

        binding_src = (ROOT / "internal/api/agent_exec_token_binding.go").read_text(encoding="utf-8")
        for marker in ("bound_by_token_ids", "bound_by_token_names"):
            with self.subTest(source="agent_exec_token_binding.go", marker=marker):
                self.assertIn(marker, binding_src)

    def test_faq_documents_muted_resource_restore_controls(self):
        faq_section = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### How do I un-mute a resource or resume normal monitoring?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "If you muted an entire resource with **Mute all attention** or marked it **Expected offline**",
            "restore **Normal monitoring** without clearing other saved operator overrides",
            "Open **Alerts → Thresholds → Alert delays and exceptions → Configure policies → Per-resource override and preview**, select the resource, and choose **Resume normal monitoring** in the **Resource monitoring mode:** banner (**Alerts muted** or **Expected offline**).",
            "**Maintenance and muting** above that banner only controls whether alert policy evaluation honours or ignores a muted state for that signal",
            "For a Proxmox Backup Server under **Proxmox → Backups → Backup servers**, select **Resume monitoring** beside the **Alerts muted** or **Expected offline** badge on the server header.",
            "For a **Retired** resource (or to inspect or clear all overrides), open the resource's detail drawer (or **Show server** from a PBS datastore row), switch to **Manage**, restore **Normal monitoring** or **Active** lifecycle, and save.",
            "[per-resource monitoring modes](ALERTING.md#control-reminders-and-handle-an-incident)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_section)

        operator_state_api = (
            ROOT / "frontend-modern/src/api/resourceOperatorState.ts"
        ).read_text(encoding="utf-8")
        policy_panel_ui = (
            ROOT / "frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx"
        ).read_text(encoding="utf-8")
        pbs_table_ui = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        alerting_doc = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")

        for marker in (
            "badgeLabel: 'Alerts muted'",
            "badgeLabel: 'Expected offline'",
            "badgeLabel: 'Retired'",
            "buildNormalMonitoringOperatorStateInput",
        ):
            with self.subTest(operator_state_api_marker=marker):
                self.assertIn(marker, operator_state_api)
        for marker in (
            "Per-resource override and preview",
            "Maintenance and muting",
            "Resource monitoring mode:",
            "'Resume normal monitoring'",
        ):
            with self.subTest(policy_panel_marker=marker):
                self.assertIn(marker, policy_panel_ui)
        for marker in ("Backup servers", "Show server", "'Resume monitoring'"):
            with self.subTest(pbs_table_marker=marker):
                self.assertIn(marker, pbs_table_ui)
        self.assertIn("## Control reminders and handle an incident", alerting_doc)

    def test_faq_documents_truenas_storage_and_physical_disk_poll_failure_labels(self):
        faq_text = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        truenas_section = norm(
            faq_text.split("### Does Pulse monitor TrueNAS?\n", 1)[1].split("\n### ", 1)[0]
        )
        no_data_section = norm(
            faq_text.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**TrueNAS → Storage** marks failed-collection rows **Collection error**, while **Storage → Physical Disks** uses **Poll failed** (`Poll failed · <age>` when the last reading age is known) and leads expanded disk drawers with **Poll failed.**.",
        ):
            with self.subTest(section="Does Pulse monitor TrueNAS?", phrase=phrase):
                self.assertIn(phrase, truenas_section)

        for phrase in (
            "Affected **TrueNAS → Storage** rows mark failed collections **Collection error**, while **Storage → Physical Disks** marks failed polls **Poll failed** (`Poll failed · <age>` when the last reading age is known), leads expanded disk drawers with **Poll failed.** and any reported poll error, and matches `poll failed` and `collection failed` in disk search.",
        ):
            with self.subTest(section="No data showing?", phrase=phrase):
                self.assertIn(phrase, no_data_section)

        disk_pres = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")
        disk_drawer = (
            ROOT / "frontend-modern/src/components/Storage/DiskDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "export const PHYSICAL_DISK_POLL_FAILED = 'Poll failed';",
            "'stale stale data poll failed collection failed'",
        ):
            with self.subTest(disk_presentation_marker=marker):
                self.assertIn(marker, disk_pres)
        self.assertIn(
            "isCollectionFailure() ? `${PHYSICAL_DISK_POLL_FAILED}.` : 'Stale data.'",
            disk_drawer,
        )

    def test_faq_documents_infrastructure_map_collection_error_and_stale_banners(self):
        no_data_section = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Infrastructure Map** (`/map`)",
            "**Some map collections failed.**",
            "**Some map collections failed and other readings are stale.**",
            "**Some map readings are stale.**",
            "**Map readings are stale.**",
            "**Map readings are stale and some collections failed.**",
            "`Shown status and metrics reflect the last received report, not current conditions.`",
            "**POLL ERR**",
            "**Collection error**",
            "**Critical & warning**",
            "**Hide names**",
            "[Read the map](MAP.md#read-the-map)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, no_data_section)

        map_surface = (
            ROOT / "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        ).read_text(encoding="utf-8")
        map_drawer = (
            ROOT / "frontend-modern/src/features/infrastructureMap/InfrastructureMapDrawer.tsx"
        ).read_text(encoding="utf-8")
        map_model = (
            ROOT / "frontend-modern/src/features/infrastructureMap/infrastructureMapModel.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "Map readings are stale and some collections failed.",
            "Map readings are stale.",
            "Some map collections failed and other readings are stale.",
            "Some map collections failed.",
            "Some map readings are stale.",
            "Shown status and metrics reflect the last received report, not current conditions.",
            "Hide names",
        ):
            with self.subTest(source="InfrastructureMapSurface.tsx", marker=marker):
                self.assertIn(marker, map_surface)
        self.assertIn("return 'POLL ERR';", map_model)
        self.assertIn("Collection error", map_drawer)
        self.assertIn("## Read the map", (ROOT / "docs/MAP.md").read_text(encoding="utf-8"))

    def test_faq_documents_notification_delivery_failures_and_local_email_rate_limit(self):
        faq_text = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        section = norm(
            faq_text.split(
                "### Alert notifications not arriving or showing Not retried or Rate limited?\n",
                1,
            )[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**Alerts → Notifications** (`/alerts/notifications`)",
            "**Recent delivery activity**",
            "**Failure causes (last 7 days)**",
            "**Notification delivery needs attention**",
            "**Authentication failure**, **Configuration problem**, **Rejected by destination**, and **TLS failure**",
            "**Not retried**",
            "**Allowed Private IP Ranges for Webhooks** under **Settings → System → Network → Webhook Security**",
            "Cloud metadata and platform credential endpoints (and literal link-local URLs) stay refused ahead of **Allowed Private IP Ranges for Webhooks** whatever the list contains.",
            "**60 emails per minute**",
            "`rate_limited` (`local rate limit exceeded`)",
            "one-minute window reset (rounded up to a whole second)",
            "**Retry retained deliveries**",
            "**Dismiss retained failures**",
            "[delivery health and status banners](ALERTING.md#read-delivery-health-and-status-banners)",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, section)

        email_source = (
            ROOT / "internal/notifications/email_enhanced.go"
        ).read_text(encoding="utf-8")
        for marker in (
            "NotificationFailureRateLimited",
            "local rate limit exceeded: %d emails per minute",
            "reset := e.rateLimit.lastSent.Add(time.Minute)",
            "reset.Truncate(time.Second).Add(time.Second).Sub(now)",
        ):
            with self.subTest(source="email_enhanced.go", marker=marker):
                self.assertIn(marker, email_source)

        webhook_ssrf = (
            ROOT / "internal/notifications/webhook_ssrf.go"
        ).read_text(encoding="utf-8")
        for marker in (
            "isCloudMetadataWebhookHost(host)",
            "pkgsecurityutil.IsCloudMetadataIP(ip)",
        ):
            with self.subTest(source="webhook_ssrf.go", marker=marker):
                self.assertIn(marker, webhook_ssrf)


if __name__ == "__main__":
    unittest.main()
