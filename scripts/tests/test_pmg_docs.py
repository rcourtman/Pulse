#!/usr/bin/env python3
"""Keep existing PMG guidance tied to the actual navigation and read limits.

Static source/document checks only: no gateway, mail, credentials, network,
service, notification or live diagnostic operation is performed.
"""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/MAIL_GATEWAY.md"


def frontend(path):
    return (ROOT / "frontend-modern/src" / path).read_text(encoding="utf-8")


def plain(text):
    return " ".join(text.replace("**", "").split())


def go_block(text, opening):
    """Read one known source block, including its nested bodies."""
    start = text.index(opening) + len(opening)
    depth = 1
    for end in range(start, len(text)):
        depth += (text[end] == "{") - (text[end] == "}")
        if depth == 0:
            return text[start:end]
    raise AssertionError(f"Unclosed source block: {opening}")


class PMGDocsTest(unittest.TestCase):
    def setUp(self):
        self.text = DOC.read_text(encoding="utf-8")
        self.guide = plain(self.text)

    def test_shipped_guide_matches(self):
        self.assertEqual(DOC.read_bytes(),
                         (ROOT / "frontend-modern/public/docs/MAIL_GATEWAY.md").read_bytes())

    def test_connection_instructions_match_existing_picker_and_form(self):
        picker = frontend("components/Settings/InfrastructureSourcePicker.tsx")
        authentication = frontend("components/Settings/NodeModalAuthenticationSection.tsx")
        self.assertIn("Show more sources", picker)
        self.assertIn("Show more sources", self.guide)
        self.assertIn("Settings → Infrastructure → Add infrastructure", self.guide)
        self.assertNotIn("**Add Node**", self.text)
        self.assertIn("Username & Password", authentication)
        self.assertIn("Username & Password", self.guide)
        self.assertIn("modalProps.nodeType !== 'pmg'", authentication)
        for phrase in ("not the PVE/PBS API-token setup", "minimum read permissions",
                       "password only in the private settings form",
                       "do not put it in a command, URL or issue report",
                       "Keep HTTPS and certificate verification enabled"):
            self.assertIn(phrase, self.guide)

    def test_navigation_and_dataset_detail_match_the_current_surface(self):
        model = frontend("features/proxmox/proxmoxPageModel.ts")
        route = re.search(r"id: 'mail', label: '([^']+)', path: '([^']+)'", model)
        self.assertIsNotNone(route)
        self.assertIn(f"**Proxmox → {route[1]}** (`{route[2]}`)", self.text)
        table = frontend("features/proxmox/ProxmoxMailGatewayTable.tsx")
        self.assertIn("No instances match current filters", table)
        self.assertIn("clear its search and status filters", self.guide)
        self.assertNotIn("on the **Infrastructure** page", self.text)
        drawer = frontend("features/proxmox/ProxmoxMailGatewayDrawer.tsx")
        self.assertIn(".slice(0, 8)", drawer)
        self.assertIn("top eight reported domains, not the entire domain inventory", self.guide)
        # The mail-flow card names the window its counts cover.
        self.assertRegex(drawer, r"stats(?:\(\))?\??\.timeframe")
        self.assertIn("compare the same window in PMG", self.guide)
        self.assertIn("Expand the intended gateway's row", self.guide)

    def test_stale_readings_guidance_matches_table_and_drawer_contract(self):
        table = frontend("features/proxmox/ProxmoxMailGatewayTable.tsx")
        drawer = frontend("features/proxmox/ProxmoxMailGatewayDrawer.tsx")
        self.assertIn("resource.sourceStatus?.pmg?.status === 'stale'", drawer)
        self.assertIn("getMailGatewayStaleNotice", drawer)
        self.assertIn("PMG collection error", drawer)
        self.assertIn("Last reported online", drawer)
        self.assertIn("quietWarning", drawer)
        self.assertIn("const STALE_READINGS = 'Readings stale';", table)
        self.assertIn(". Showing the last poll. ", table)
        self.assertIn("hasStaleMailGatewayReadings(resource)", table)
        self.assertIn("readings stale stale data", table)
        self.assertIn("sourceLabel: 'Mail Gateway'", table)
        self.assertIn("moreNoun: ['more gateway', 'more gateways']", table)
        self.assertIn('aria-live="off"', table)
        section = self.guide.split("When readings are stale", 1)[1].split("Alerts", 1)[0]
        for phrase in (
            "independent availability check",
            "does not make mail, queue or quarantine counts current",
            "collection error",
            "backend health staleness",
            "names up to three affected gateways, longest silence first",
            "Last Mail Gateway reading: ...",
            "(no report for <age>)",
            "more gateway",
            "more gateways",
            "ignoring linked-agent timestamps",
            "ticking live without re-announcing the status region",
            "Initial pending discovery with no error and unrelated non-PMG source stalls stay quiet",
            "keeps the retained mail, quarantine and node queue counts visible",
            "labels the row Readings stale",
            "last-report age as Readings stale · `<age>`",
            "out of Healthy into Attention",
            "Searching for `readings stale`, `stale data`, `poll failed`, or text from the collection error matches affected gateways",
            "Offline gateway remains under Offline",
            "open critical alerts keep their alert indicator alongside the reading warning",
            "Readings stale. Showing the last poll.",
            "PMG collection error: ...",
            "without attributing a quiet poll to PMG itself",
            "demoted from green Online to neutral Last reported online",
            "clears Readings stale or Poll failed, and restores Healthy",
            "without reloading or restarting Pulse",
            "Older published releases may not display Readings stale",
        ):
            self.assertIn(phrase, section)
        self.assertIn("(ALERTING.md#warn-when-expected-polls-stop-succeeding)", self.text)
        self.assertIn("(#when-readings-are-stale)", self.text)
        self.assertNotRegex(section, r"```|\b(?:curl|wget)\b|upgrade to|fixed in|beta")

    def test_collection_failures_and_silent_polls_get_separate_banners(self):
        table = frontend("features/proxmox/ProxmoxMailGatewayTable.tsx")
        drawer = frontend("features/proxmox/ProxmoxMailGatewayDrawer.tsx")
        self.assertIn("const ERROR_PMG_SOURCE_STATUS = /^(error|failed|unauthorized)$/;", drawer)
        self.assertIn("type MailGatewayFreshnessKind = 'stale' | 'collection-error';", drawer)
        self.assertIn("PMG API authentication failed", drawer)
        self.assertIn("PMG collection failed", drawer)
        self.assertIn("badge: 'Poll failed',", drawer)
        self.assertIn("summarizePartitionedStaleSourceItems(", table)
        self.assertIn("(gateway) => gateway.pmg?.hostname", table)
        collection_heading = "Some Mail Gateway collections failed."
        collection_body = (
            "Affected uptime, mail-flow, quarantine, and queue figures may be missing or "
            "out of date. Check the affected Mail Gateway "
            "connections in Settings."
        )
        stale_heading = "Some Mail Gateway readings are stale."
        stale_body = (
            "Affected uptime, mail-flow, quarantine, and queue figures reflect the last "
            "successful Mail Gateway poll, not current conditions."
        )
        flat_table = " ".join(table.split())
        for phrase in (collection_heading, collection_body, stale_heading, stale_body):
            self.assertIn(phrase, flat_table)
        section = " ".join(
            self.guide.split("When readings are stale", 1)[1].split("Alerts", 1)[0].split()
        )
        for phrase in (
            f"{collection_heading} `{collection_body}`",
            f"{stale_heading} `{stale_body}`",
            "Explicit poll failures and silent polls get separate banners",
            "the PMG poll reported `error`, `failed` or `unauthorized`, or it returned an error before reporting any status",
            "When the connection fails, the row shows Poll failed and the banner says no reading time reported. The failed attempt is not a successful reading.",
            "Both banners can appear together, and each hides on its own once no displayed gateway still matches it",
            "followed by its PMG host, such as `mx (mx.east.example)`",
            "`PMG API authentication failed`, `PMG collection failed`",
        ):
            self.assertIn(phrase, section)
        data_flow = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md").read_text(encoding="utf-8").split()
        )
        self.assertIn(f"**{collection_heading}** `{collection_body}`", data_flow)
        self.assertIn("for failed connections and explicit PMG `error`/`failed`/`unauthorized` collection failures", data_flow)

    def test_live_ticking_stale_ages_match_source(self):
        summary = frontend("features/platformPage/staleSourceSummary.ts")
        drawer = frontend("features/proxmox/ProxmoxMailGatewayDrawer.tsx")
        table = frontend("features/proxmox/ProxmoxMailGatewayTable.tsx")
        self.assertIn("const MIN_VALID_STALE_TIMESTAMP_MS = Date.UTC(2000, 0, 1);", summary)
        self.assertIn("export const resolveStaleSourceAge = (", summary)
        self.assertIn("getSourceLastReadingMs(resource, 'pmg')", drawer)
        self.assertIn("resolveStaleSourceAge(lastReadingMs, healthStale?.age ?? null, nowMs)", drawer)
        self.assertIn("hasStaleDisplayedInstances() ? useRelativeTimeNow() : () => undefined", table)
        self.assertIn("getMailGatewayStaleNotice(instance, readStaleNow()())", table)
        self.assertIn('<span aria-live="off">', table)
        self.assertIn("{ensureStaleNoticeSentence(notice().detail)}", table)
        section = self.guide.split("When readings are stale", 1)[1].split("Alerts", 1)[0]
        for phrase in (
            "ticking live in lockstep with the top banner from the gateway's own last Mail Gateway reading while ignoring linked-agent timestamps and unset timestamps",
            "ticking live in lockstep with the top banner without re-announcing the notice to screen readers",
        ):
            self.assertIn(phrase, section)

    def test_documented_thresholds_exist_and_keep_their_units(self):
        config = (ROOT / "internal/alerts/config/types.go").read_text()
        fields = config.split("type PMGThresholdConfig struct {", 1)[1].split("\n}", 1)[0]
        for key in ("queueTotalWarning", "deferredQueueWarn", "holdQueueWarn",
                    "oldestMessageWarnMins", "quarantineSpamWarn", "quarantineVirusWarn",
                    "quarantineGrowthWarnPct", "quarantineGrowthWarnMin"):
            self.assertIn(f'json:"{key}"', fields)
        self.assertNotRegex(fields, r'json:"(?:spamRate|deliveryFailures)')
        self.assertIn("<ThresholdsTableProxmoxPMGSection", frontend(
            "components/Alerts/ThresholdsTableProxmoxTab.tsx"))
        title = re.search(r"ALERT_THRESHOLDS_SECTION_TITLE_PMG = '([^']+)'",
                          frontend("utils/alertThresholdsPresentation.ts"))
        self.assertIsNotNone(title)
        self.assertIn(f"**{title[1]}**", self.text)
        for phrase in ("Alerts → Thresholds → Proxmox", "oldest-message age in minutes",
                       "percentage plus minimum message growth",
                       "do not expose a user-configurable spam-rate or delivery-failure threshold"):
            self.assertIn(phrase, self.guide)
        self.assertIn("m.checkPMGAnomalies(pmg, pmgDefaults)",
                      (ROOT / "internal/alerts/pmg.go").read_text())
        self.assertIn("connectivity and mail anomaly checks", self.guide)

    def test_partial_collection_is_not_a_healthy_zero(self):
        poll = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text()
        poll = poll.split("func (m *Monitor) pollPMGInstance(", 1)[1]
        self.assertLess(poll.index('pmgInst.ConnectionHealth = "healthy"'),
                        poll.index("client.GetMailStatistics"))
        self.assertIn("Healthy is not complete collection", self.guide)
        self.assertIn("Some missing fields can display as zero or an empty section", self.guide)
        self.assertIn("does not prove that every dataset was read", self.guide)
        self.assertIn("Unavailable evidence is unknown, not zero", self.guide)

    def test_saved_scope_guidance_matches_each_owning_gate(self):
        poll = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text()
        poll = poll.split("func (m *Monitor) pollPMGInstance(", 1)[1]
        for condition, methods, description in (
            ("MailStatsEnabled()", ("GetMailStatistics", "GetMailCount", "GetSpamScores"),
             "Mail statistics, hourly mail counts and spam-score distribution"),
            ("MonitorQueues", ("GetQueueStatus",), "Each collected cluster node's queue status"),
            ("MonitorQuarantine", ("GetQuarantineStatus",), "Both spam and virus quarantine counts"),
            ("MonitorDomainStats", ("ListRelayDomains", "GetDomainStatistics"),
             "Relay-domain inventory and domain statistics"),
        ):
            body = go_block(poll, f"if instanceCfg.{condition} {{")
            for method in methods:
                self.assertIn(f"client.{method}(", body)
                self.assertEqual(body.count(f"client.{method}("), poll.count(f"client.{method}("))
            self.assertIn(description, self.guide)
        for phrase in ("respect these saved switches for subsequent ordinary poll requests",
                       "Edits apply to the next poll", "not requests already in flight",
                       "does not dismiss an existing alert or establish recovery"):
            self.assertIn(phrase, self.guide)

    def test_legacy_scope_and_explicit_false_readback_are_not_overpromised(self):
        cfg = (ROOT / "internal/config/config.go").read_text()
        default = go_block(cfg, "func (i PMGInstance) MailStatsEnabled() bool {")
        self.assertIn("!i.MonitoringConfigured", default)
        for flag in ("MonitorQueues", "MonitorQuarantine", "MonitorDomainStats"):
            self.assertIn(f"!i.{flag}", default)
        wire = (ROOT / "internal/api/configapi/config_handlers.go").read_text()
        response = go_block(wire, "type NodeResponse struct {")
        for flag in ("monitorMailStats", "monitorQueues", "monitorQuarantine", "monitorDomainStats"):
            self.assertIn(f'json:"{flag}"', response)
            self.assertNotIn(f'json:"{flag},omitempty"', response)
        for phrase in ("Saving all four options off preserves that choice when settings are reopened",
                       "keeps the legacy mail-statistics default",
                       "until its collection scope is explicitly saved",
                       "cannot distinguish an old opt-out from an unset default"):
            self.assertIn(phrase, self.guide)

    def test_dataset_opt_out_is_not_a_connection_pause(self):
        poll = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text()
        poll = poll.split("func (m *Monitor) pollPMGInstance(", 1)[1]
        for condition in ("MailStatsEnabled()", "MonitorQueues", "MonitorQuarantine", "MonitorDomainStats"):
            body = go_block(poll, f"if instanceCfg.{condition} {{")
            for method in ("GetVersion", "GetClusterStatus", "ListBackups"):
                self.assertIn(f"client.{method}(", poll)
                self.assertNotIn(f"client.{method}(", body)
        for phrase in ("Version, cluster and configuration-backup reads are independent",
                       "all four off does not mean no PMG requests"):
            self.assertIn(phrase, self.guide)
        self.assertIn("if instanceCfg.Disabled", poll)
        self.assertLess(poll.index("if instanceCfg.Disabled"), poll.index("client.GetVersion"))
        self.assertIn("Skipping PMG poll: instance is paused", poll)
        self.assertIn("if skipped {", poll)
        self.assertIn("panic while polling PMG instance", poll)
        for phrase in ("pause the PMG connection", "does not cancel a request already in flight",
                       "arrange independent coverage", "only the connection you deliberately paused",
                       "skipped PMG polls do not record synthetic poll successes or clear an earlier failure"):
            self.assertIn(phrase, self.guide)

    def test_published_warning_is_bounded_to_the_named_release(self):
        for phrase in ("Published v6.5.0 does not contain this scope correction",
                       "In that version, mail, queue and quarantine requests can still run",
                       "domain statistics alone follow their switch",
                       "assume development-source behaviour is present in an installed release"):
            self.assertIn(phrase, self.guide)

    def test_shipped_scope_is_not_described_as_development_only(self):
        self.assertIn("Published v6.6.0 and current source", self.guide)
        self.assertIn("Published v6.6.0 records downstream read failures", self.guide)
        self.assertNotIn("In current development source", self.guide)
        self.assertNotIn("Current development source records", self.guide)

    def test_upgrade_guidance_does_not_turn_missing_queue_data_into_recovery(self):
        section = self.guide.split("Upgraded from v6.5.0 to v6.6.0?", 1)[1]
        section = section.split("Use PMG's own existing queue view", 1)[0]
        for phrase in ("logged only at Debug level", "same failure counts as a failed ordinary poll",
                       "do not establish that your network or credentials changed",
                       "or that queue readings were correct before the upgrade",
                       "Keep any other reported failure separate",
                       "If you deliberately turn off Queue health insights on v6.6.0",
                       "not by repairing it", "Keep independent queue monitoring",
                       "Pulse cannot evaluate new queue data with collection off",
                       "retained alerts do not establish current queue health",
                       "Do not repeatedly toggle collection"):
            self.assertIn(phrase, section)
        self.assertIn("(#collection-scope-and-older-releases)", self.text)
        self.assertNotRegex(section, r"```|\b(?:curl|wget)\b|upgrade to|fixed in|beta")

    def test_incomplete_collection_does_not_promise_zero_or_recovery(self):
        for phrase in ("records downstream read failures as incomplete collection",
                       "retaining the successful version connection",
                       "Missing readings do not become observed zero totals",
                       "Partial queue data can still raise the highest configured severity",
                       "cannot clear or downgrade an existing alert",
                       "quarantine recovery requires both categories",
                       "do not make every empty display a verified zero"):
            self.assertIn(phrase, self.guide)

    def test_diagnostics_preserve_mail_privacy_and_separate_failure_classes(self):
        for phrase in ("refusal is not a password verdict", "Certificate validation error",
                       "401/403", "specific failed request", "configured polling interval",
                       "Do not send test mail", "release quarantine",
                       "Do not enable Debug", "bounded Pulse log readers",
                       "addresses, subjects, message contents, full API responses"):
            self.assertIn(phrase, self.guide)
        self.assertNotRegex(self.text, r"```(?:bash|sh|powershell|http)\b")
        self.assertIn("Pulse's own alert email uses a separate SMTP destination", self.guide)
        self.assertIn("does not guarantee a notification was routed or received", self.guide)
        self.assertIn("TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing", self.text)

    def test_decoder_failure_preserves_native_coverage_without_gateway_changes(self):
        section = self.guide.split("Response decoding is not a network verdict", 1)[1]
        section = section.split("For a new connection", 1)[0]
        for phrase in ("pmg_queue_status", "failed to decode response",
                       "cannot unmarshal array", "received a response it could not interpret",
                       "does not, by itself, establish", "queue is empty",
                       "separate transport or permission error",
                       "Test Connection does not resolve the decoding failure",
                       "PMG's own existing queue view", "short redacted error",
                       "do not attach the full queue response",
                       "Do not change DNS, disable certificate verification, grant broader permissions",
                       "retry, delete or release mail",
                       "Turning off queue collection removes coverage",
                       "does not repair decoding"):
            self.assertIn(phrase, section)
        self.assertNotRegex(section, r"https?://|```|\b(?:curl|wget)\b")

    def test_startup_outage_and_reconnect_recovery_match_monitor_source(self):
        section = self.guide.split("Startup outages and automatic reconnection", 1)[1].split(
            "Response decoding is not a network verdict", 1
        )[0]
        for phrase in (
            "fails during Pulse startup",
            "before its first connectivity poll succeeds",
            "publishes an offline and unhealthy state",
            "records the error in scheduler health and staleness tracking",
            "retries client creation in the background with context-bound authentication",
            "without restarting Pulse or deleting and re-adding the connection",
            "Paused PMG connections are skipped intentionally during startup and reconnect retries",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        client_init = (ROOT / "internal/monitoring/monitor_client_init.go").read_text(encoding="utf-8")
        reconnect = (ROOT / "internal/monitoring/monitor_client_reconnect.go").read_text(encoding="utf-8")
        pbs_pmg = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(encoding="utf-8")
        self.assertIn("Skipping PMG client init: instance is paused", client_init)
        self.assertIn("m.publishPMGStartupFailure(pmgInst, monErr)", client_init)
        self.assertIn("PMG client created; awaiting first connectivity poll", client_init)
        self.assertIn("newPMGClientFunc = pmg.NewClientWithContext", reconnect)
        self.assertIn("retryMissingClients(ctx, InstanceTypePMG, m.retryPMGClients)", reconnect)
        retry_pmg = go_block(
            reconnect, "func (m *Monitor) retryPMGClients(ctx context.Context, delay time.Duration) bool {"
        )
        # Verify that only enabled, missing connections enter the retry roster,
        # without requiring a particular name for the loop variable.
        self.assertRegex(
            retry_pmg,
            r"if _, exists := m\.pmgClients\[(\w+)\.Name\]; !\1\.Disabled && !exists \{\s*"
            r"missingPMG = append\(missingPMG, \1\)",
        )
        self.assertIn("newPMGClientFunc(ctx, clientConfig)", retry_pmg)
        self.assertIn("m.publishPMGStartupFailure(pmgInst, monErr)", retry_pmg)
        self.assertIn("func (m *Monitor) publishPMGStartupFailure(", pbs_pmg)
        self.assertIn('Status:           "offline"', pbs_pmg)
        self.assertIn('ConnectionHealth: "unhealthy"', pbs_pmg)

    def test_partial_collection_prometheus_guidance_matches_monitor_source(self):
        poller = (ROOT / "internal/monitoring/poller.go").read_text(encoding="utf-8")
        metrics = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")
        pbs_pmg = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(encoding="utf-8")

        self.assertIn("Partial      bool", poller)
        record_result = go_block(metrics, "func (pm *PollMetrics) RecordResult(result PollResult) {")
        self.assertIn("case result.Partial:", record_result)
        self.assertIn('resultValue = "partial"', record_result)
        self.assertIn("pm.storeLastSuccess(instType, inst, result.EndTime)", record_result)
        self.assertIn("Partial:      pollErr == nil && readErr != nil,", pbs_pmg)

        for phrase in (
            "docs/monitoring/PROMETHEUS_METRICS.md",
            'pulse_monitor_poll_total{instance_type="pmg", result="partial"}',
            'instead of `result="success"` or `result="error"`',
            "does not increment `pulse_monitor_poll_errors_total`",
            "`pulse_monitor_poll_last_success_timestamp` and `pulse_monitor_poll_staleness_seconds` still track successful contact rather than complete collection",
            "check Scheduler Health for the outstanding read error",
            'an increasing `result="success"` series means a poll finished without a recorded read error',
            'an absent `result="partial"` series (including on older builds that counted partial polls as successes) is not recovery evidence',
            "Include both `success` and `partial` when counting PMG polls that reached the gateway",
            "for reachable gateways with downstream read errors",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_stale_readings_guidance_covers_server_anchored_clock(self):
        table = frontend("features/proxmox/ProxmoxMailGatewayTable.tsx")
        clock = frontend("utils/relativeTimeClock.ts")
        section = self.guide.split("When readings are stale", 1)[1].split("Alerts", 1)[0]

        for marker in (
            "import { useRelativeTimeNow } from '@/utils/relativeTimeClock';",
            "const now = useRelativeTimeNow();",
            "hasStaleDisplayedInstances() ? useRelativeTimeNow() : () => undefined",
            "getMailGatewayStaleNotice(instance, readStaleNow()())",
        ):
            with self.subTest(source="ProxmoxMailGatewayTable.tsx", marker=marker):
                self.assertIn(marker, table)

        for marker in (
            "export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;",
            "export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;",
            "export const SERVER_CLOCK_MAX_SAMPLE_RTT_MS = 10_000;",
            "export function getServerNow(): number {",
        ):
            with self.subTest(source="relativeTimeClock.ts", marker=marker):
                self.assertIn(marker, clock)

        for phrase in (
            "Server-anchored staleness clocks:",
            "Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps (never snapshot `lastUpdate`)",
            "2.5 s engage / 1.5 s release deadband",
            "10 s RTT guard",
            "Published releases through `v6.10.0` do not yet include this anchoring",
        ):
            with self.subTest(doc="MAIL_GATEWAY.md", phrase=phrase):
                self.assertIn(phrase, section)


if __name__ == "__main__":
    unittest.main()
