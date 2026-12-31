#!/usr/bin/env python3
"""Keep Availability Help aligned with Availability UI, DNS, HTTPS TLS, and retirement code.

Static source/document checks only: no probe, DNS query, network request, or live
alert operation is performed.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/AVAILABILITY.md"
MIRROR = ROOT / "frontend-modern/public/docs/AVAILABILITY.md"
PAGE = ROOT / "frontend-modern/src/features/availability/AvailabilityPageSurface.tsx"
SLOT = (
    ROOT
    / "frontend-modern/src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityTargetSlot.tsx"
)
MODEL = ROOT / "frontend-modern/src/components/Settings/availabilitySettingsModel.ts"
DNS_SECTION = (
    ROOT
    / "frontend-modern/src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityDnsConfigSection.tsx"
)
PRESETS = (
    ROOT
    / "frontend-modern/src/components/Settings/ConnectionEditor/availabilityTargetPresets.ts"
)
HISTORY = ROOT / "frontend-modern/src/utils/availabilityHistoryPresentation.ts"
PROBE_GO = ROOT / "internal/availabilityprobe/probe.go"
POLLER_GO = ROOT / "internal/monitoring/availability_poller.go"


def plain(text: str) -> str:
    return " ".join(text.replace("**", "").replace("`", "").split())


class AvailabilityHelpDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.doc = DOC.read_text(encoding="utf-8")
        self.guide = plain(self.doc)
        self.page = PAGE.read_text(encoding="utf-8")
        self.slot = SLOT.read_text(encoding="utf-8")
        self.model = MODEL.read_text(encoding="utf-8")
        self.dns_section = DNS_SECTION.read_text(encoding="utf-8")
        self.presets = PRESETS.read_text(encoding="utf-8")
        self.history = HISTORY.read_text(encoding="utf-8")
        self.probe_go = PROBE_GO.read_text(encoding="utf-8")
        self.poller_go = POLLER_GO.read_text(encoding="utf-8")

    def test_shipped_guide_matches(self) -> None:
        self.assertEqual(DOC.read_bytes(), MIRROR.read_bytes())

    def test_top_level_page_controls_history_ranges_and_retirement_match_source(self) -> None:
        for token in ("Add check", "Test now", "Pause", "Resume", "Edit"):
            with self.subTest(control=token):
                self.assertIn(token, self.page)
                self.assertIn(token, self.guide)

        for label in ("24h", "7d", "30d", "1y"):
            with self.subTest(range_label=label):
                self.assertIn(f"label: '{label}'", self.history)
                self.assertIn(label, self.guide)

        self.assertIn("refreshAvailabilitySchedule(localTasks)", self.poller_go)
        self.assertIn("retires its pending local poll from the scheduler queue", self.guide)

    def test_uptime_coverage_rule_matches_source(self) -> None:
        fleet = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityFleetView.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("MIN_UPTIME_COVERAGE_PERCENT = 90;", self.history)
        self.assertIn("MIN_DETERMINATE_SHARE = 0.9;", self.history)
        self.assertIn("at least 90% of the selected range", self.guide)
        self.assertIn("more than 10% of the observed time", self.guide)
        for label in ("Insufficient coverage", "Mostly inconclusive results"):
            with self.subTest(label=label):
                self.assertIn(label, fleet)
                self.assertIn(label, self.guide)

    def test_dns_resolution_labels_match_ui_components(self) -> None:
        self.assertIn('<option value="dns">DNS resolution</option>', self.slot)
        self.assertIn("'DNS server address'", self.slot)
        self.assertIn("DNS resolver (Pi-hole / AdGuard / Unbound)", self.presets)
        for label in (
            "Query hostname",
            "Record type",
            "Transport",
            "UDP (default)",
            "TCP",
            "Expected answer (optional)",
            "NOERROR",
        ):
            with self.subTest(dns_label=label):
                self.assertIn(label, self.dns_section)
                self.assertIn(label, self.guide)

        for phrase in (
            "DNS resolution",
            "DNS resolver (Pi-hole / AdGuard / Unbound)",
            "DNS server address",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_https_certificate_pinning_and_refusal_match_source(self) -> None:
        for label in (
            "Monitor TLS certificate validity",
            "Expiry warning (days)",
            "Pinned certificate fingerprint (optional)",
            "Allow an unverified certificate",
        ):
            with self.subTest(tls_label=label):
                self.assertIn(label, self.slot)
                self.assertIn(label, self.guide)
        self.assertIn("presented certificate SHA-256", self.model)
        self.assertIn("presented certificate SHA-256", self.guide)

        self.assertIn("contract.TLSFingerprintSHA256", self.probe_go)
        self.assertIn("contract.InsecureSkipVerify || !contract.SendsStoredValues()", self.probe_go)
        self.assertIn("httpCertificateRefusal", self.probe_go)
        self.assertIn("does not send them to an untrusted certificate", self.guide)

    def test_https_write_only_secrets_reentry_and_probe_bounds_match_source(self) -> None:
        handlers_go = (ROOT / "internal/api/availability_handlers.go").read_text(encoding="utf-8")
        config_go = (ROOT / "internal/config/availability.go").read_text(encoding="utf-8")

        for marker in (
            "func mergeAvailabilityHTTPSecrets(",
            "if !sameAvailabilityHTTPOrigin(previous, next)",
            "if availabilityTargetGainsProbeAgent(previous, target) && availabilityTargetReusesHTTPSecrets(requested, target)",
            '"http_secrets_reentry_required"',
        ):
            self.assertIn(marker, handlers_go)

        for marker in (
            "HTTP certificate fingerprint must be a SHA-256 value (64 hexadecimal characters)",
            "if len(contract.Headers) > 16",
        ):
            self.assertIn(marker, config_go)

        for marker in (
            "const httpProbeErrorLimit = 240",
            "const httpProbeMaxResponseHeaderBytes = 64 << 10",
        ):
            self.assertIn(marker, self.probe_go)

        for phrase in (
            "64-character hexadecimal SHA-256 value",
            "write-only through the API",
            "same scheme, host and port",
            "adding a new observation-location agent",
            "http_secrets_reentry_required",
            "at most 16 custom request headers",
            "at most 64 KiB of response headers",
            "240 bytes",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_attention_cues_and_multi_location_source_labels_match_source(self) -> None:
        presentation = (
            ROOT / "frontend-modern/src/features/standalone/availabilityViewPresentation.ts"
        ).read_text(encoding="utf-8")
        table = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityChecksTable.tsx"
        ).read_text(encoding="utf-8")
        fleet = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityFleetView.tsx"
        ).read_text(encoding="utf-8")

        for cue in ("Stale", "Freshness unknown", "Identity unresolved", "Ambiguous match"):
            with self.subTest(cue=cue):
                self.assertIn(f"label: '{cue}'", presentation)
                self.assertIn(cue, self.guide)

        target_slot = (
            ROOT
            / "frontend-modern/src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityTargetSlot.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('label="Link to resource (optional)"', target_slot)
        self.assertIn("(not currently discovered)", target_slot)
        self.assertIn("Link to resource setting names a resource Pulse does not currently discover", self.guide)
        self.assertIn("full hostname exactly matches more than one resource", self.guide)

        self.assertIn("locations reporting", presentation)
        self.assertIn("locations reporting", self.guide)
        self.assertIn("Local Pulse", fleet)
        self.assertIn("Local Pulse", self.guide)

        for helper in (
            "getAvailabilityCheckAttentionCue",
            "getAvailabilityCheckResultToneClassName",
            "getAvailabilityProbeSourceLabel",
        ):
            with self.subTest(helper=helper):
                self.assertIn(helper, table)
                self.assertIn(helper, fleet)

    def test_stale_checks_banner_and_silent_probe_agent_cue_match_source(self) -> None:
        presentation = (
            ROOT / "frontend-modern/src/features/standalone/availabilityViewPresentation.ts"
        ).read_text(encoding="utf-8")
        table = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityChecksTable.tsx"
        ).read_text(encoding="utf-8")
        probe_agents = (
            ROOT / "frontend-modern/src/utils/availabilityProbeAgents.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("export const PROBE_AGENT_STALE_LABEL = 'No recent probe report'", probe_agents)
        for marker in (
            "export const isAvailabilityCheckStale =",
            "export const summarizeStaleAvailabilityChecks =",
            "if (!availability || availability.enabled === false) return false;",
            "label: PROBE_AGENT_STALE_LABEL",
            "getProbeSourceChipLabel(probeAgentOptions, availability?.probeAgentId)",
            "${reporting}/${expected} locations",
            "getAvailabilityProbeEndpointLabel(availability)",
        ):
            with self.subTest(presentation_marker=marker):
                self.assertIn(marker, presentation)

        for marker in (
            'data-testid="availability-checks-stale-banner"',
            "Some availability check readings are stale.",
            "Affected checks show the last result received before polling stopped. Newer outages or recoveries may be missing.",
            "summarizeStaleAvailabilityChecks(tableState.filtered(), now(), props.probeAgentOptions ?? [])",
            "moreNoun: ['more check', 'more checks']",
        ):
            with self.subTest(table_marker=marker):
                self.assertIn(marker, " ".join(table.split()))

        for phrase in (
            "Some availability check readings are stale.",
            "last result received before polling stopped",
            "newer outages or recoveries may be missing",
            "names up to three stale checks, longest silence first",
            "and 2 more checks when additional checks are stale",
            "ignoring linked host-agent heartbeats",
            "via <host>",
            "X/Y locations",
            "Paused or disabled checks are excluded from the banner",
            "No recent probe report",
            "remote probe agent assigned to the check has stopped reporting",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_docker_application_service_check_freshness_matches_source(self) -> None:
        docker_apps = (
            ROOT / "frontend-modern/src/features/docker/DockerApplications.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            "function endpointOutcomeVariant(",
            "function endpointAttentionCue(",
            "label: 'Stale reading'",
            "label: 'Freshness unknown'",
            "check.aggregateState === 'unavailable'",
            "check.probeOutcome === 'indeterminate'",
            "check.aggregateState === 'degraded'",
            "check.disagreement === true",
            "data-endpoint-check-attention-cue={cue().kind}",
            "Disabled",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, docker_apps)

        for phrase in (
            "Docker → Applications",
            "Service checks",
            "Stale reading",
            "Freshness unknown",
            "indeterminate, degraded, or disagreed multi-location outcomes",
            "stay ahead of staleness",
            "Disabled checks remain muted",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_watchdog_progress_safeguards_match_source(self) -> None:
        task_queue_go = (ROOT / "internal/monitoring/task_queue.go").read_text(encoding="utf-8")
        intake_go = (
            ROOT / "internal/monitoring/agent_report_apply_progress.go"
        ).read_text(encoding="utf-8")
        cycle_stall_go = (
            ROOT / "internal/monitoring/poll_cycle_stall.go"
        ).read_text(encoding="utf-8")

        for marker in (
            "!entry.claimRetired && reschedule != pollNotStarted && reschedule != pollDeferredByBreaker",
            "q.claimProgress.forget(key)",
        ):
            with self.subTest(task_queue_marker=marker):
                self.assertIn(marker, task_queue_go)

        for marker in (
            "const agentReportApplyStallAfter = 3 * time.Minute",
            "now.Sub(p.returnedAt) < after",
        ):
            with self.subTest(intake_marker=marker):
                self.assertIn(marker, intake_go)

        for marker in (
            "const maxConcurrentPollCycles = 2",
            "func (p *pollCycleProgress) stalledSince(now time.Time, budget time.Duration) time.Time",
            "return newest",
        ):
            with self.subTest(cycle_stall_marker=marker):
                self.assertIn(marker, cycle_stall_go)

        for phrase in (
            "deferred by an open circuit breaker keeps its retry slot without counting as poll progress",
            "Removing a claimed target forgets its earlier poll returns immediately",
            "retired worker cannot vouch for a replacement under the same scheduler key",
            "both ordinary poll-cycle slots remain occupied past the poll timeout plus grace",
            "newer cycle's start",
            "detached Availability planning pass does not trigger this rule",
            "only for the three-minute stall window",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_watchdog_restart_record_persistence_matches_source(self) -> None:
        deadman_go = (ROOT / "internal/monitoring/deadman.go").read_text(encoding="utf-8")

        for marker in (
            'filepath.Join(dataDir, "alerts", "deadman-state.json")',
            'Fingerprint: "state-load-failed"',
            'Fingerprint: "state-write-failed"',
            "Future outage reporting has restarted from a clean baseline.",
            "Pulse cannot persist its dead-man restart record, so a later restart may not report the full monitoring gap.",
            "d.alertProjection.clear(alerts.DeadManStateAlertType)",
        ):
            with self.subTest(deadman_marker=marker):
                self.assertIn(marker, deadman_go)

        for phrase in (
            "alerts/deadman-state.json",
            "without blocking external heartbeats or /fail signals",
            "future outage reporting restarted from a clean baseline",
            "later restart may not report the full monitoring gap",
            "clears the warning automatically once a later write succeeds",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_build_stage_push_checks_not_mentioned(self) -> None:
        self.assertNotIn("push check", self.guide.lower())
        self.assertNotIn("push checks", self.guide.lower())

    def test_live_ticking_availability_stale_cues_and_drawer_notice_match_source(self) -> None:
        presentation = (
            ROOT / "frontend-modern/src/features/standalone/availabilityViewPresentation.ts"
        ).read_text(encoding="utf-8")
        notice = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityCheckStaleNotice.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            "export const formatAvailabilityAttentionCueLabel =",
            "export const getAvailabilityCheckStatusIndicator =",
            "drawerLead = isProbeAgentStale ? `${PROBE_AGENT_STALE_LABEL}.` : 'Readings are stale.'",
            "getResourceStaleness(resource)",
        ):
            with self.subTest(presentation_marker=marker):
                self.assertIn(marker, presentation)

        for marker in (
            'role="status"',
            'aria-live="off"',
            'data-testid="availability-check-stale-notice"',
        ):
            with self.subTest(notice_marker=marker):
                self.assertIn(marker, notice)

        for phrase in (
            "telemetry_stale even without a poll interval",
            "leave Healthy, join Attention",
            "Stale · <age>",
            "No recent probe report · <age>",
            "ignoring pre-2000 zero timestamps and linked host agents",
            "Readings are stale.",
            'aria-live="off"',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_availability_planning_roster_read_metrics_match_source(self) -> None:
        metrics_go = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")

        for marker in (
            'Name:      "availability_roster_reads_total"',
            'for _, result := range []string{"error", "empty", "targets"}',
            "func (pm *PollMetrics) recordAvailabilityRosterRead(targets int, err error)",
        ):
            with self.subTest(metrics_marker=marker):
                self.assertIn(marker, metrics_go)

        self.assertIn("m.pollMetrics.recordAvailabilityRosterRead(len(targets), err)", self.poller_go)

        for phrase in (
            "pulse_scheduler_availability_roster_reads_total",
            'result="error", "empty", or "targets"',
            "process-wide with no workspace or target identities",
            "could not read the saved Availability catalog during planning",
            "had no enabled local checks (including agent-only setups)",
            "at least one enabled local check was found",
            "a read alone does not prove a task was queued or a check ran",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_standalone_machines_vms_and_availability_controls_match_source(self) -> None:
        trust_doc = ROOT / "docs/OPERATIONAL_TRUST.md"
        trust_mirror = ROOT / "frontend-modern/public/docs/OPERATIONAL_TRUST.md"
        self.assertEqual(trust_doc.read_bytes(), trust_mirror.read_bytes())
        trust_guide = plain(trust_doc.read_text(encoding="utf-8"))

        availability_table = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityChecksTable.tsx"
        ).read_text(encoding="utf-8")
        machines_table = (
            ROOT / "frontend-modern/src/features/standalone/AgentsMachinesTable.tsx"
        ).read_text(encoding="utf-8")
        vms_table = (
            ROOT / "frontend-modern/src/features/standalone/StandaloneVirtualMachinesTable.tsx"
        ).read_text(encoding="utf-8")
        detail_row = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformResourceDetailTableRow.tsx"
        ).read_text(encoding="utf-8")
        shared_page = (
            ROOT / "frontend-modern/src/features/platformPage/sharedPlatformPage.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("export function useEscapeToClosePlatformResourceDetail(", detail_row)
        self.assertIn("useEscapeToClosePlatformResourceDetail(drawer)", availability_table)
        self.assertIn("useEscapeToClosePlatformResourceDetail(drawer,", machines_table)
        self.assertIn("useEscapeToClosePlatformResourceDetail(drawer)", vms_table)

        for marker in (
            'title="No checks match current filters"',
            "actions={<PlatformTableResetFiltersButton onReset={resetFilters} />}",
        ):
            with self.subTest(availability_table_marker=marker):
                self.assertIn(marker, availability_table)
        self.assertIn("props.label ?? 'Reset filters'", shared_page)

        for marker in (
            "const canManageMachines = () => !presentationPolicyIsReadOnly() && sessionCanWriteOrgSettings();",
            "columns.filter((column) => column.id !== 'actions')",
            "View {vmLabel()}",
            "<span>Remove from Pulse</span>",
            ": 'Confirm remove'",
            "Cancel",
            "const [locallyRemovedResourceIds, setLocallyRemovedResourceIds]",
        ):
            with self.subTest(machines_table_marker=marker):
                self.assertIn(marker, machines_table)

        for marker in (
            "hasActiveFilters={tableState.hasActiveFilters() || Boolean(selectedHostId())}",
            "onResetFilters={resetFilters}",
        ):
            with self.subTest(vms_table_marker=marker):
                self.assertIn(marker, vms_table)

        for phrase in (
            "pressing Escape closes the expanded check detail drawer",
            "No checks match current filters",
            "Reset filters",
        ):
            with self.subTest(availability_phrase=phrase):
                self.assertIn(phrase, self.guide)

        for phrase in (
            "Read-only and kiosk sessions hide the Actions column and Remove from Pulse controls",
            "Remove from Pulse asks you to confirm",
            "A removed host comes back when you enrol it again with the same host ID",
        ):
            with self.subTest(trust_phrase=phrase):
                self.assertIn(phrase, trust_guide)

    def test_availability_history_isolation_error_recovery_and_persistence_watchdog_match_source(self) -> None:
        drawer_history = (
            ROOT / "frontend-modern/src/components/Infrastructure/AvailabilityDrawerHistory.tsx"
        ).read_text(encoding="utf-8")
        table = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityChecksTable.tsx"
        ).read_text(encoding="utf-8")
        fleet = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityFleetView.tsx"
        ).read_text(encoding="utf-8")
        monitor_alerts_go = (ROOT / "internal/monitoring/monitor_alerts.go").read_text(encoding="utf-8")
        system_alerts_go = (ROOT / "internal/monitoring/system_alerts.go").read_text(encoding="utf-8")
        store_go = (ROOT / "pkg/metrics/store.go").read_text(encoding="utf-8")

        for marker in (
            "eventBus.on('org_switched'",
            'data-testid="availability-drawer-history-error"',
            "event.key === 'Home'",
            "event.key === 'End'",
            "event.key === 'Escape'",
        ):
            with self.subTest(drawer_marker=marker):
                self.assertIn(marker, drawer_history)

        self.assertIn('data-testid="availability-table-history-error"', table)
        self.assertIn("History unavailable. Current health is unchanged.", table)
        self.assertIn('data-testid="availability-fleet-history-error"', fleet)
        self.assertIn("History unavailable. Current health is unchanged.", fleet)

        self.assertIn(
            "m.metricsStore.IngestionStall(now, m.metricsStore.IngestionStallAfter())",
            monitor_alerts_go,
        )
        self.assertIn("alerts.MetricsPersistenceAlertType", system_alerts_go)
        self.assertIn("DefaultIngestionStallAfter = 3 * time.Minute", store_go)
        self.assertIn("startupMaintenanceMaxSuppression = 35 * time.Minute", store_go)

        for phrase in (
            "Switching checks or switching organizations clears prior check history immediately",
            "History unavailable. Current health is unchanged.",
            "inline Retry button",
            "Left/Right, Home, End, Escape",
            "Seven safeguards prevent stale or skipped work from masking a stall",
            "For persistent metrics storage (metrics.db)",
            "startup maintenance suppresses stall reporting for at most 35 minutes",
            "recoverable in-app metrics-persistence warning alert",
        ):
            with self.subTest(availability_phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_watchdog_stall_badge_does_not_confirm_delivery(self) -> None:
        stall_row = next(
            (line for line in self.doc.splitlines() if line.startswith("| **Monitoring stalled** |")),
            "",
        )
        self.assertIn("metrics storage", plain(stall_row))
        self.assertIn("badge does not confirm delivery", plain(stall_row))
        self.assertIn("check the remote watchdog for the failure signal", self.guide)
        self.assertIn("Last success is the last accepted healthy heartbeat", self.guide)

    def test_tenant_outbound_metadata_and_special_use_ranges_match_source(self) -> None:
        multi_tenant_doc = ROOT / "docs/MULTI_TENANT.md"
        multi_tenant_mirror = ROOT / "frontend-modern/public/docs/MULTI_TENANT.md"
        self.assertEqual(multi_tenant_doc.read_bytes(), multi_tenant_mirror.read_bytes())
        multi_tenant_guide = plain(multi_tenant_doc.read_text(encoding="utf-8"))

        tenant_outbound = (ROOT / "internal/securityutil/tenant_outbound.go").read_text(encoding="utf-8")
        outbound_http = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")

        self.assertIn("TreatSpecialUseAsPrivate: true", tenant_outbound)
        for marker in (
            '"169.254.169.0/24"',
            '"169.254.170.0/24"',
            '"fd00:ec2::/64"',
            '"fd20:ce::254"',
            '"100.100.100.200"',
            '"192.0.0.192"',
            '"168.63.129.16"',
            "TreatSpecialUseAsPrivate",
        ):
            with self.subTest(runtime_marker=marker):
                self.assertIn(marker, outbound_http)

        for phrase in (
            "169.254.169.0/24",
            "169.254.170.0/24",
            "fd00:ec2::/64",
            "fd20:ce::254",
            "100.100.100.200",
            "192.0.0.192",
            "168.63.129.16",
            "100.64.0.0/10",
            "192.0.0.0/24",
            "198.18.0.0/15",
            "240.0.0.0/4",
        ):
            with self.subTest(availability_phrase=phrase):
                self.assertIn(phrase, self.guide)
            with self.subTest(multi_tenant_phrase=phrase):
                self.assertIn(phrase, multi_tenant_guide)

    def test_external_watchdog_url_redaction_and_auth_rules_match_source(self) -> None:
        deadman_cfg = (ROOT / "internal/notifications/deadman_config.go").read_text(encoding="utf-8")
        deadman_go = (ROOT / "internal/monitoring/deadman.go").read_text(encoding="utf-8")
        alerts_go = (ROOT / "internal/api/alerting/alerts.go").read_text(encoding="utf-8")
        routes_go = (ROOT / "internal/api/router_routes_monitoring.go").read_text(encoding="utf-8")

        for marker in (
            "const MaxDeadManPingURLLength = 2048",
            '[]string{"/start", "/fail", "/log"}',
            "IsDeadManSameHostIP",
        ):
            with self.subTest(deadman_cfg_marker=marker):
                self.assertIn(marker, deadman_cfg)

        for marker in (
            "deadManRequestTimeout               = 10 * time.Second",
            "transport.Proxy = nil",
            "return http.ErrUseLastResponse",
            "transport.DialContext = deadManDialContext",
        ):
            with self.subTest(deadman_go_marker=marker):
                self.assertIn(marker, deadman_go)

        self.assertIn('const deadManRedactedPingURL = "***REDACTED***"', alerts_go)
        self.assertIn('case "config", "deadman/config", "intent-policies":', routes_go)
        self.assertIn("requireAlertPolicyManager", routes_go)
        self.assertIn("`***REDACTED***`", self.doc)

        for phrase in (
            "base success URL (up to 2,048 characters)",
            "trailing /start, /fail, or /log suffix",
            "Pulse rejects localhost, .localhost, loopback, link-local, unspecified, and the Pulse host's own network interface addresses",
            "10-second timeout, bypass HTTP proxy environment variables, and do not follow HTTP redirects",
            "GET /api/alerts/deadman/config returns",
            "GET /api/alerts/deadman/status omits the URL and its fingerprint",
            "PUT /api/alerts/deadman/config",
            "organization administrator or an explicit RBAC alerts-write grant",
        ):
            with self.subTest(watchdog_phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_server_anchored_availability_clocks_match_source(self) -> None:
        clock_ts = (ROOT / "frontend-modern/src/utils/relativeTimeClock.ts").read_text(
            encoding="utf-8"
        )
        api_client_ts = (ROOT / "frontend-modern/src/utils/apiClient.ts").read_text(
            encoding="utf-8"
        )
        websocket_ts = (ROOT / "frontend-modern/src/stores/websocket.ts").read_text(
            encoding="utf-8"
        )
        presentation_ts = (
            ROOT / "frontend-modern/src/features/standalone/availabilityViewPresentation.ts"
        ).read_text(encoding="utf-8")
        table_tsx = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityChecksTable.tsx"
        ).read_text(encoding="utf-8")
        fleet_tsx = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityFleetView.tsx"
        ).read_text(encoding="utf-8")
        status_card_tsx = (
            ROOT / "frontend-modern/src/components/Infrastructure/AvailabilityProbeStatusCard.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            "export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;",
            "export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;",
            "export function getServerNow(): number",
            "export function observeServerDateHeader(",
        ):
            with self.subTest(clock_marker=marker):
                self.assertIn(marker, clock_ts)

        self.assertIn("observeServerDateHeader(", api_client_ts)
        self.assertIn("observeServerClockSample(", websocket_ts)
        self.assertIn("nowMs = getServerNow()", presentation_ts)
        self.assertIn("useRelativeTimeNow", table_tsx)
        self.assertIn("useRelativeTimeNow", fleet_tsx)
        self.assertIn("useRelativeTimeNow", status_card_tsx)

        for phrase in (
            "Checked and Last Healthy times, stale-check warnings and silence ages use the Pulse server's clock",
            "cannot mark live checks as stale or hide stale ones",
        ):
            with self.subTest(clock_phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_machines_and_docker_ui_session_scope_gating_match_source(self) -> None:
        trust_doc = ROOT / "docs/OPERATIONAL_TRUST.md"
        trust_mirror = ROOT / "frontend-modern/public/docs/OPERATIONAL_TRUST.md"
        docker_doc = ROOT / "docs/DOCKER.md"
        docker_mirror = ROOT / "frontend-modern/public/docs/DOCKER.md"
        self.assertEqual(trust_doc.read_bytes(), trust_mirror.read_bytes())
        self.assertEqual(docker_doc.read_bytes(), docker_mirror.read_bytes())

        trust_guide = plain(trust_doc.read_text(encoding="utf-8"))
        docker_guide = plain(docker_doc.read_text(encoding="utf-8"))

        capabilities_ts = (
            ROOT / "frontend-modern/src/stores/sessionSettingsCapabilities.ts"
        ).read_text(encoding="utf-8")
        machines_tsx = (
            ROOT / "frontend-modern/src/features/standalone/AgentsMachinesTable.tsx"
        ).read_text(encoding="utf-8")
        docker_drawer_tsx = (
            ROOT / "frontend-modern/src/features/docker/DockerHostDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        docker_logs_tsx = (
            ROOT / "frontend-modern/src/features/docker/DockerLiveLogs.tsx"
        ).read_text(encoding="utf-8")
        docker_ports_tsx = (
            ROOT / "frontend-modern/src/features/docker/DockerPortChecksNotice.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            "export function sessionCanWriteOrgSettings(): boolean",
            "export function sessionCanManageDocker(): boolean",
            "export function sessionCanManageDockerPortChecks(): boolean",
        ):
            with self.subTest(capability_marker=marker):
                self.assertIn(marker, capabilities_ts)

        self.assertIn(
            "const canManageMachines = () => !presentationPolicyIsReadOnly() && sessionCanWriteOrgSettings();",
            machines_tsx,
        )
        self.assertIn(
            "const canManageDocker = () => !presentationPolicyIsReadOnly() && sessionCanManageDocker();",
            docker_drawer_tsx,
        )
        self.assertIn(
            "const canManageDocker = () => !presentationPolicyIsReadOnly() && sessionCanManageDocker();",
            docker_logs_tsx,
        )
        self.assertIn(
            "Live reads require an administrator session on your Pulse instance.",
            docker_logs_tsx,
        )
        self.assertIn(
            "const canManagePortChecks =",
            docker_ports_tsx,
        )
        self.assertIn(
            "!presentationPolicyIsReadOnly() && sessionCanManageDockerPortChecks();",
            docker_ports_tsx,
        )

        for phrase in (
            "Non-admin browser viewers and API tokens without settings:write (or *) likewise hide the Actions column and Remove from Pulse controls",
            "while keeping read-only machine facts visible",
        ):
            with self.subTest(trust_phrase=phrase):
                self.assertIn(phrase, trust_guide)

        for phrase in (
            "Docker port-check suggestions notice and its background GET /api/availability-targets/docker-suggestions poll",
            "browser sessions with Availability access, or API tokens carrying both settings:read and settings:write, or *",
            "hide the notice and skip polling so they do not trigger 403 requests",
        ):
            with self.subTest(availability_phrase=phrase):
                self.assertIn(phrase, self.guide)

        for phrase in (
            "organization administrator (or an API token with docker:manage or *) in a non-read-only session",
            'Live reads require an administrator session on your Pulse instance.',
            "Check updates requires a non-read-only organization-admin session or an API token with docker:manage (or *)",
            "still see host facts and update counts, but the action buttons are hidden",
        ):
            with self.subTest(docker_phrase=phrase):
                self.assertIn(phrase, docker_guide)


if __name__ == "__main__":
    unittest.main()
