#!/usr/bin/env python3
"""Exercise TrueNAS connection and diagnostic recipes safely.

All credentials are synthetic. HTTP checks require the offline source-proof VM.
Log-reader controls establish bounds and exit handling, not native NAS recovery
or automatic redaction.
"""

from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile
import threading
import unittest

from test_troubleshooting_logs import exercise_log_recipe, recipes as shared_log_recipes


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/TRUENAS.md"
TOKEN = "synthetic-pulse-token"
NAS_KEY = "synthetic-truenas-key"
PAYLOAD = {"name": "test-nas", "host": "https://nas.example.invalid",
           "username": "key-owner", "apiKey": NAS_KEY}


def commands():
    section = DOC.read_text().split("### Testing and adding a connection (API)\n", 1)[1]
    section = section.split("\n## Troubleshooting", 1)[0]
    blocks = re.findall(r"```bash\n(.*?)```", section, re.DOTALL)
    if len(blocks) != 3:
        raise AssertionError("expected separate preparation, test and save recipes")
    return blocks[0], blocks[1:]


@contextmanager
def server(status=200):
    requests = []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            body = self.rfile.read(int(self.headers["Content-Length"]))
            requests.append((self.path, dict(self.headers), json.loads(body)))
            self.send_response(status if status != 200 or self.path.endswith("/test") else 201)
            self.end_headers()
            self.wfile.write(b'{"fixture":true}\n')

        def log_message(self, *_args):
            pass

    http = HTTPServer(("127.0.0.1", 0), Handler)
    # Poll only the fixture server more often so teardown need not wait 500 ms.
    # This does not shorten any copied request, reader or cleanup deadline.
    thread = threading.Thread(target=http.serve_forever,
                              kwargs={"poll_interval": 0.05}, daemon=True)
    thread.start()
    try:
        yield http.server_address[1], requests
    finally:
        http.shutdown()
        http.server_close()
        thread.join(timeout=5)


class TrueNASDocsTest(unittest.TestCase):
    def test_shipped_copy_and_safe_diagnostics(self):
        self.assertEqual(DOC.read_bytes(), (ROOT / "frontend-modern/public/docs/TRUENAS.md").read_bytes())
        text = DOC.read_text()
        bash = "\n".join(re.findall(r"```bash\n(.*?)```", text, re.DOTALL))
        self.assertNotRegex(bash, r"Authorization:|Bearer\s|\$TOKEN|apiKey|--insecure")
        self.assertIn("does not establish a live reading", text)
        self.assertIn("Do not upload a full browser network capture", text)

    def disk_health_section(self):
        text = DOC.read_text()
        heading = "## Disk temperature and health\n"
        self.assertIn(heading, text, "disk-health interpretation must have a reachable guide")
        return text.split(heading, 1)[1].split("## Multiple TrueNAS Systems", 1)[0]

    def test_disk_health_guidance_separates_reading_rule_and_recovery(self):
        prose = " ".join(self.disk_health_section().split())
        for boundary in (
            "Heat, native SMART faults and stale or missing readings are separate evidence",
            "last known** temperature is not a current reading", "no temperature is not zero",
            "Alerts → Thresholds → TrueNAS → Disks", "own temperature override",
            "takes precedence", "inherits **Disk temperature by type**",
            "agent **Disk Temp** default is off", "explicit TrueNAS temperature rule",
            "Thresholds are in **°C**", "**Save Changes**", "unsaved edit is not the running rule",
            "**Off is not recovery.**", "not collection or disk-health evidence",
            "disables that rule, not its native SMART faults", "does not repair the disk",
        ):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, prose)
        self.assertNotIn("```", self.disk_health_section(), "no new live diagnostic recipe")

    def test_disk_display_mismatch_has_a_passive_private_reporting_route(self):
        prose = " ".join(self.disk_health_section().split())
        for boundary in (
            "**Storage temperature judgement:**", "inherited agent/by-type policy",
            "saved per-disk temperature override, then the TrueNAS-wide default",
            "reading visible but unjudged", "last known reading is never current heat",
            "not proof that your saved rule failed", "same disk, observation time and saved threshold",
            "existing TrueNAS reading and SMART state", "do not raise thresholds",
            "run new SMART tests", "force a probe or restart", "only the disk type",
            "redacted reason, time", "current or last known", "consistent aliases",
            "keep the full diagnostics and configuration private", "not repeated connection tests",
        ):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, prose)
        self.assertNotIn("Storage display limitation", prose)
        config = ROOT / "docs/CONFIGURATION.md"
        config_prose = " ".join(config.read_text().split())
        self.assertIn("TRUENAS.md#disk-temperature-and-health", config_prose)
        self.assertIn("per-disk override, then the TrueNAS-wide default, then the inherited by-type policy",
                      config_prose)
        self.assertIn("Off leaves the temperature visible but unjudged", config_prose)
        self.assertIn("last known readings are not current heat", config_prose)
        self.assertNotIn("do not yet follow", config_prose)
        self.assertEqual(config.read_bytes(),
                         (ROOT / "frontend-modern/public/docs/CONFIGURATION.md").read_bytes())

    def log_section(self):
        return DOC.read_text().split("### No data appearing after adding connection\n", 1)[1].split(
            "### Inventory works but CPU, memory or History is missing", 1)[0]

    def log_recipes(self):
        # Follow the actual local help link, not an unrelated test fixture or
        # a second copy of the shell commands in this guide.
        links = re.findall(r"\[bounded Pulse log readers\]\(([^)]+)\)", self.log_section())
        self.assertEqual(links, ["TROUBLESHOOTING.md#inspect-notification-logs"])
        self.assertNotIn("```", self.log_section(), "do not leave an unbounded alternate reader")
        target = ROOT / "docs" / links[0].split("#", 1)[0]
        self.assertEqual(target.read_bytes(), (ROOT / "frontend-modern/public/docs" / target.name).read_bytes())
        section = target.read_text().split("### Inspect Notification Logs\n", 1)[1].split("\n### ", 1)[0]
        blocks = re.findall(r"```bash\n(.*?)```", section, re.DOTALL)
        self.assertEqual(len(blocks), 2, "one bounded reader per deployment")
        return {"docker" if "# Docker" in block else "journalctl": block for block in blocks}

    def exercise_log(self, reader, recipe, *, exitcode=0, **settings):
        result, argv = exercise_log_recipe(reader, recipe, exit_code=exitcode, **settings)
        self.assertEqual(argv is None, bool(settings.get("missing_timeout")))
        return result, argv

    def test_log_recipes_bound_the_read_and_keep_unfiltered_output(self):
        expected = {
            "journalctl": ["-u", "pulse", "--since", "15 minutes ago", "--lines", "200", "--no-pager"],
            "docker": ["logs", "--since", "15m", "--tail", "200", "pulse"],
        }
        copied_recipes = self.log_recipes()
        # The linked commands are the same bytes as the shared live deadline
        # cases. Continue to exercise TrueNAS-specific output and failures.
        self.assertEqual(copied_recipes, shared_log_recipes("### Inspect Notification Logs"))
        self.assertEqual(set(copied_recipes), set(expected))
        for reader, recipe in copied_recipes.items():
            with self.subTest(reader=reader):
                result, argv = self.exercise_log(reader, recipe, stdout="startup failed\n",
                                                stderr="TrueNAS collection failed\n")
                self.assertEqual(argv, expected[reader])
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertCountEqual(result.stdout.splitlines(), ["startup failed", "TrueNAS collection failed"])
                self.assertEqual(result.stderr, "")
                self.assertNotRegex(recipe, r"\b(?:grep|curl|inspect|restart|printenv)\b|--follow")
                self.assertIn("--signal=KILL 8s", recipe)

    def test_log_reader_failure_is_preserved_even_with_a_matching_partial_line(self):
        for reader, recipe in self.log_recipes().items():
            for output in ("", "TrueNAS polling\n"):
                with self.subTest(reader=reader, output=output):
                    result, _ = self.exercise_log(reader, recipe, stdout=output,
                                                  stderr="synthetic access failure\n", exitcode=2)
                    self.assertEqual(result.returncode, 2)
                    self.assertEqual(result.stdout, "")
                    self.assertIn("Log read unavailable (exit 2)", result.stderr)
                    self.assertNotIn("synthetic access failure", result.stderr)

    def test_missing_timeout_stops_before_reading_without_an_unbounded_fallback(self):
        for reader, recipe in self.log_recipes().items():
            with self.subTest(reader=reader):
                result, argv = self.exercise_log(reader, recipe, missing_timeout=True)
                self.assertIsNone(argv)
                self.assertEqual(result.returncode, 1)
                self.assertEqual(result.stdout, "")
                self.assertIn("no unbounded fallback", result.stderr)

    def test_legacy_pipelines_demonstrate_the_masked_reader_failure(self):
        legacy = {
            "journalctl": "journalctl -u pulse -n 100 --no-pager | grep -i truenas",
            "docker": "docker logs --tail 100 pulse 2>&1 | grep -i truenas",
        }
        for reader, recipe in legacy.items():
            with self.subTest(reader=reader):
                result, _ = self.exercise_log(reader, recipe, stdout="TrueNAS polling\n",
                                              stderr="synthetic access failure\n", exitcode=2)
                self.assertEqual(result.returncode, 0, "old recipe must expose the masked failure")
                self.assertIn("TrueNAS polling", result.stdout)
        result, _ = self.exercise_log("docker", legacy["docker"], stdout="storage init failed\n")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout, "", "old filter discards related non-TrueNAS errors")

    def test_empty_or_sensitive_logs_are_not_claimed_to_be_safe_or_healthy(self):
        for reader, recipe in self.log_recipes().items():
            result, _ = self.exercise_log(reader, recipe)
            self.assertEqual(result.returncode, 0)
            self.assertEqual(result.stdout + result.stderr, "")
            result, _ = self.exercise_log(reader, recipe, stderr="synthetic-secret-echo\n")
            self.assertIn("synthetic-secret-echo", result.stdout)
        prose = " ".join(self.log_section().split())
        for boundary in ("inside the Pulse container", "actual service or container name",
                         "failed read, not", "successful empty read is inconclusive",
                         "not sanitised", "not the whole excerpt", "manually redacted",
                         "anything echoed in an error", "enable Debug",
                         "record limit alone does not bound a hung reader", "GNU `timeout`",
                         "eight-second hard deadline",
                         "no request ID is required", "only after a successful read",
                         "withholds partial output", "do not use an unbounded substitute"):
            self.assertIn(boundary, prose)

    def test_diagnostics_export_guidance_uses_current_copy_and_preserves_live_check_boundary(self):
        text = " ".join(self.log_section().split())
        copy = (ROOT / "frontend-modern/src/utils/diagnosticsPresentation.ts").read_text()
        for field in ("exportFullLabel", "exportGithubLabel", "runActionLabel"):
            label = re.search(rf"{field}: '([^']+)'", copy).group(1)
            self.assertIn(label, text)
        for boundary in ("without running the checks again", "nothing is uploaded",
                         "review it before sharing", "keep **Full (private)** private",
                         "makes live API and guest-agent requests", "during a backup, freeze/thaw",
                         "unresponsive-host incident", "Keep the existing observations",
                         "TROUBLESHOOTING.md#collect-diagnostics-safely"):
            self.assertIn(boundary, text)
        self.assertNotIn("Export for GitHub (sanitized)", text)

    def test_core_graph_guidance_distinguishes_request_from_reply(self):
        text = DOC.read_text().split("### Inventory works but CPU, memory or History is missing", 1)[1]
        text = text.split("### Stale TrueNAS data", 1)[0]
        for required in (
            "signed-in **TrueNAS** browser session, not the Pulse page",
            "In Firefox on macOS", "**WS**", "**Response** pane",
            "Show **All** messages", "clear any message search for `reporting.get_data`",
            'outgoing `"msg":"method"`', 'incoming `"msg":"result"`',
            "**same `id` as that request**", "expand its `result` (or `error`)",
            "`cputemp` is temperature, not CPU usage",
            "response, not the\n   outgoing request's `params`",
            "one `data`\n   row", "no matching incoming reply",
            "Omit authentication messages, keys, cookies, private hostnames and addresses",
            "Do not upload a full browser network capture or paste code into the browser",
        ):
            with self.subTest(required=required):
                self.assertIn(required, text)
        self.assertNotIn("```", text)

    def test_blank_host_history_help_uses_the_rendered_chart_states(self):
        text = DOC.read_text()
        host = text.split("#### Host totals and individual disk activity", 1)[1]
        host = " ".join(host.split("#### Memory usage and ARC cache", 1)[0].split())
        self.assertIn("[a blank host chart](#when-only-host-disk-io-history-is-blank)", host)
        self.assertIn("Compare the same appliance, disk and time window", host)
        self.assertIn("Boot and data-pool rates are not interchangeable", host)
        section = text.split("## When only host Disk I/O History is blank\n", 1)[1]
        prose = " ".join(section.split("\n## ", 1)[0].split())
        chart = (ROOT / "frontend-modern/src/components/Workloads/GuestDrawerHistory.tsx").read_text()
        # Match the searchable wording to a pending read and to a settled
        # chart without points, not to an assumed connection failure.
        for condition in ("props.loading", "!hasStoredData() && !props.loading"):
            with self.subTest(condition=condition):
                markup = chart.split(f"<Show when={{{condition}}}>", 1)[1]
                match = re.match(r"\s*<div[^>]*>\s*([^<]+)</div>", markup)
                self.assertIsNotNone(match, "History chart state should have readable text")
                label = match.group(1).strip()
                self.assertIn(f"**{label}**", prose)
        self.assertIn("CPU and Network I/O can have points in the same range", prose)
        self.assertIn("does not tell you why points are missing", prose)
        self.assertIn("not a reading of zero activity", prose)
        self.assertIn("Use the same window in TrueNAS **Reporting**", prose)
        self.assertIn("no need to wait through the read again", prose)
        # Current resource drawers chart stored history directly on Overview
        # with History range; there is no separate History tab to select.
        drawer = (
            ROOT / "frontend-modern/src/components/Infrastructure/useResourceDetailDrawerDerivedState.ts"
        ).read_text()
        self.assertIn("{ id: 'overview' as DrawerTab, label: 'Overview' }", drawer)
        self.assertNotIn("id: 'history' as DrawerTab", drawer)
        self.assertIn("stay on the drawer's **Overview** tab", prose)
        self.assertIn("choose the affected **History range**", prose)
        self.assertNotIn("select **History**", prose)

    def test_host_disk_total_gap_help_matches_the_reported_fields(self):
        text = DOC.read_text()
        host = text.split("#### Host totals and individual disk activity", 1)[1]
        host = " ".join(host.split("#### Memory usage and ARC cache", 1)[0].split())
        types_go = (ROOT / "internal/truenas/types.go").read_text()
        rates_go = (ROOT / "internal/truenas/disk_rates.go").read_text()
        observed_go = (ROOT / "internal/monitoring/truenas_poller.go").read_text()
        # The recipe reads the existing connection summary's observed.telemetry.
        self.assertIn('Telemetry *truenas.SystemTelemetryAvailability `json:"telemetry,omitempty"`', observed_go)
        self.assertIn("(#stale-truenas-data)", host)
        self.assertIn("### Stale TrueNAS data\n", text)
        self.assertIn("`/api/truenas/connections`", host)
        self.assertIn("`observed.telemetry`", host)
        for field in ("diskTotalGap", "diskTotalMissingDevices", "diskTotalMissingCount"):
            with self.subTest(field=field):
                self.assertIn(f'json:"{field},omitempty"', types_go)
                self.assertIn(f"`{field}`", host)
        for reason in ("member_without_reading", "readings_not_simultaneous"):
            with self.subTest(reason=reason):
                self.assertIn(f'"{reason}"', rates_go)
                self.assertIn(f"| `{reason}` |", host)
        limit = re.search(r"const diskTotalMissingDeviceLimit = (\d+)", rates_go)
        self.assertIsNotNone(limit)
        self.assertIn(f"names up to {limit.group(1)} of those disks", host)
        # The total is never relaxed to a partial sum, so Help must not
        # suggest one, and absence of the fields must not read as success.
        self.assertIn("Host totals still require every selected member at the same instant", rates_go)
        self.assertIn("It does not add up the disks that answered", host)
        # That all-members rule and the gap fields belong to legacy REST
        # reporting. JSON-RPC live totals come from reporting.realtime, where
        # a flat aggregate (SCALE 27, #6434) wins and per-device rates are
        # summed, and no gap reason is computed.
        client_go = (ROOT / "internal/truenas/client.go").read_text()
        transport_go = (ROOT / "internal/truenas/transport.go").read_text()
        for mode in ("jsonrpc-websocket", "legacy-rest"):
            with self.subTest(mode=mode):
                self.assertIn(f'TransportMode = "{mode}"', transport_go)
                self.assertIn(f"`{mode}`", host)
        self.assertIn("func realtimeDiskRate(", client_go)
        self.assertIn("A measured aggregate (including zero) wins", client_go)
        self.assertEqual(client_go.count("diskTotalGap(history.diskMembers"), 1)
        rest = client_go.split("func (c *Client) getSystemTelemetryREST(", 1)[1].split("\nfunc ", 1)[0]
        self.assertIn("systemInfoFromMetricHistory(history)", rest)
        self.assertEqual(client_go.count("systemInfoFromMetricHistory("), 2)
        self.assertIn("The live reading comes from TrueNAS's own realtime feed", host)
        self.assertIn("The `diskTotalGap` fields below are not reported on this path", host)
        self.assertIn("On the legacy REST path, to see which case you have", host)
        self.assertIn("their absence does not mean every disk was read", host)
        self.assertIn("Replace them with consistent aliases before sharing", host)

        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        api_mirror = (ROOT / "frontend-modern/public/docs/API.md").read_text(encoding="utf-8")
        self.assertEqual(api_doc, api_mirror)
        api_norm = " ".join(api_doc.split())
        # The named-device bound in API Help is the collector's own limit.
        self.assertIn("const diskTotalMissingDeviceLimit = 16", rates_go)
        for phrase in (
            "list configured TrueNAS connections with secrets redacted plus `poll`, `observed`, and `transport` runtime status summaries.",
            "`observed.telemetry` includes `diskTotalGap` (`member_without_reading` or `readings_not_simultaneous`), `diskTotalMissingCount`, and `diskTotalMissingDevices` (up to 16 disk names) without relaxing the host total to a partial sum.",
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, api_norm)

    def test_stale_and_button_labels_match_current_truenas_ui(self):
        text = DOC.read_text()
        slot = (
            ROOT / "frontend-modern/src/components/Settings/ConnectionEditor/CredentialSlots/TrueNASCredentialSlot.tsx"
        ).read_text()
        self.assertIn("'Test connection'", slot)
        self.assertNotIn("**Test Connection**", text)
        page_model = (ROOT / "frontend-modern/src/features/truenas/truenasPageModel.ts").read_text()
        self.assertIn("if (!isTrueNASSourceImpaired(resource)) return resource.status;", page_model)
        self.assertIn(": 'degraded';", page_model)
        dataset_state = (ROOT / "frontend-modern/src/utils/truenasDatasetState.ts").read_text()
        self.assertIn("badge: 'Stale data'", dataset_state)
        self.assertIn("const TRUENAS_COLLECTION_ERROR_BADGE = 'Collection error';", dataset_state)
        self.assertIn(
            "badge: collectionError ? TRUENAS_COLLECTION_ERROR_BADGE : notice.badge,", dataset_state
        )
        table_frame = (ROOT / "frontend-modern/src/features/truenas/TrueNASTableFrame.tsx").read_text()
        self.assertIn(
            "stale.kind === 'collection-error' ? 'collection error' : 'not updated'", table_frame
        )
        services_table = (ROOT / "frontend-modern/src/features/truenas/TrueNASServicesTable.tsx").read_text()
        self.assertIn("resolveTrueNASAttentionNote(", services_table)
        stale_section = " ".join(
            text.split("### Stale TrueNAS data", 1)[1].split("### Disabling", 1)[0].split()
        )
        self.assertIn("**Stale data**", stale_section)
        self.assertIn("**Degraded**", stale_section)
        self.assertIn("**not updated**", stale_section)
        self.assertIn(
            "A **Collection error** row badge (or **collection error** on a service or share row) is different",
            stale_section,
        )

    def test_protection_stale_guidance_matches_truenas_protection_table(self):
        text = DOC.read_text(encoding="utf-8")
        section = " ".join(
            text.split("## Read TrueNAS protection evidence\n", 1)[1]
            .split("## Disk temperature and health", 1)[0]
            .split()
        )
        for phrase in (
            "**TrueNAS → Protection** (`/truenas/protection`)",
            "connection ID or provider scope first (keeping appliances that share a hostname isolated)",
            "excluded from the **Healthy** and **Running** filter counts",
            "included in **Attention**",
            "amber **Stale** filter chip",
            "amber **Stale data** outcome badge (**Stale** on phones)",
            "muted non-pulsing **Running**, and **Unknown** rows keep their primary outcome badge and add an amber **Stale data** cue beneath the dataset name",
            "`Readings from <system> may be out of date.`",
            "`Showing the last reported protection event. Newer snapshots, replication runs, or failures may be missing.`",
            "**Status** (`Stale data`) and **Last reported**",
            "those badges and cues and the expanded **Status** row read **Collection error** instead (`Collection error · <age>`)",
            "Phones keep the whole **Collection error** label rather than abbreviating it",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        table = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
        ).read_text(encoding="utf-8")
        model = (
            ROOT / "frontend-modern/src/features/truenas/truenasPageModel.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("compact={staleCompactLabel()}", table)
        self.assertIn("full={staleBadgeLabel()}", table)
        self.assertIn(
            "detailRow('Status', formatTrueNASStaleBadge(staleNotice), { tone: 'warning' })",
            table,
        )
        self.assertIn("detailRow('Last reported', outcomeLabel, { tone: outcomeTone(point) })", table)
        self.assertIn("point.details?.connectionId", model)
        self.assertIn("point.providerScope", model)

    def test_poll_timeout_and_config_edit_boundaries_match_source(self):
        poller = (ROOT / "internal/monitoring/truenas_poller.go").read_text(encoding="utf-8")
        client = (ROOT / "internal/truenas/client.go").read_text(encoding="utf-8")
        self.assertIn('os.Getenv("PULSE_TRUENAS_POLL_TIMEOUT")', poller)
        self.assertIn("const defaultTrueNASPollTimeout = 45 * time.Second", poller)
        self.assertIn("Invalid PULSE_TRUENAS_POLL_TIMEOUT, using default", poller)
        self.assertIn("delete(p.cachedRecordsByOrg[orgID], connID)", poller)
        self.assertIn('fmt.Errorf("fetch truenas snapshot: %w", err)', client)

        prose = " ".join(DOC.read_text(encoding="utf-8").replace("**", "").replace("`", "").split())
        for phrase in (
            "PULSE_TRUENAS_POLL_TIMEOUT",
            "Bounds the whole refresh rather than individual API requests",
            "Invalid or non-positive values log a warning without printing the value and keep the 45s default",
            "Each whole inventory refresh is bounded by PULSE_TRUENAS_POLL_TIMEOUT (45s default)",
            "stops further reads instead of publishing a truncated snapshot as healthy",
            "keeps the last accepted cached records and poll.lastSuccessAt until a full refresh succeeds",
            "fails client initialization, Pulse closes the previous live connection and clears stale cached records",
            "valid edit that builds a new client preserves the last accepted cached records",
            "retires the old poller ownership before closing its transport and cancels in-flight RPC work (including a socket blocked in negotiation) without waiting for an appliance timeout or replaying interrupted operations",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)

        transport = (ROOT / "internal/truenas/transport.go").read_text(encoding="utf-8")
        self.assertIn("var retired []*truenas.Provider", poller)
        self.assertIn("func (c *Client) rpcLifetimeContext()", transport)

    def test_polling_guidance_preserves_evidence_before_a_manual_test(self):
        text = DOC.read_text().split("### Stale TrueNAS data", 1)[1].split("### Disabling", 1)[0]
        # Markdown wrapping and sentence capitalization do not change the
        # safety guidance. Still require every complete warning and field.
        prose = " ".join(text.split()).casefold()
        for required in (
            "Record the existing state before testing or restarting",
            "signed-in Pulse admin browser session",
            "`/api/truenas/connections`", "read-only request",
            "`poll.intervalSeconds`", "`poll.lastAttemptAt`",
            "`poll.lastSuccessAt`", "`poll.consecutiveFailures`", "`poll.lastError`",
            "`observed.collectedAt`", "`transport.reconnects`",
            "two configured polling cycles", "completed attempt, not an in-flight request",
            "without\n   pressing **Test Connection**",
            "without refreshing `observed.collectedAt`",
            "a successful test is not evidence",
            "Session turnover alone does not establish failed authentication",
            "do not stop Apps or reproduce a hang",
            "Do not post the full connection response",
        ):
            with self.subTest(required=required):
                self.assertIn(" ".join(required.split()).casefold(), prose)
        self.assertNotIn("```", text)
        self.assertNotIn("Check TrueNAS connectivity and API key validity", text)
        # Every suggested field belongs to the existing read-only projection,
        # not a made-up diagnostic endpoint or a field in the secret payload.
        schemas = {
            "poll": (ROOT / "internal/monitoring/truenas_poller.go").read_text().split(
                "type TrueNASConnectionPollStatus struct {", 1)[1].split("\n}", 1)[0],
            "observed": (ROOT / "internal/monitoring/truenas_poller.go").read_text().split(
                "type TrueNASConnectionObservedSummary struct {", 1)[1].split("\n}", 1)[0],
            "transport": (ROOT / "internal/truenas/transport.go").read_text().split(
                "type TransportStatus struct {", 1)[1].split("\n}", 1)[0],
        }
        fields = re.findall(r"`(poll|observed|transport)\.([A-Za-z]+)`", text)
        self.assertGreater(len(fields), 8)
        for projection, field in fields:
            with self.subTest(field=f"{projection}.{field}"):
                self.assertRegex(schemas[projection], rf'json:"{field}(?:,omitempty)?"')

    def test_general_help_links_to_polling_checks_and_uses_the_actual_default(self):
        source = (ROOT / "internal/config/truenas.go").read_text()
        default = re.search(r"const defaultTrueNASPollIntervalSecs = (\d+)", source).group(1)
        general = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        self.assertEqual((ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
                         (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes())
        for text in (DOC.read_text(), general):
            self.assertIn(f"{default} seconds by default", text)
        self.assertIn("TRUENAS.md#stale-truenas-data", general)
        self.assertIn("before testing or restarting", general)
        self.assertIn("a successful connection test is not proof", general)
        self.assertNotIn("(~30 seconds)", DOC.read_text())
        self.assertNotIn("cycle (30s)", general)

    def test_preparation_protects_new_and_existing_payload(self):
        preparation, _ = commands()
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            tools = home / "tools"
            tools.mkdir()
            editor = tools / "vi"
            editor.write_text('#!/bin/sh\n[ "$#" = 1 ] && [ "$1" = "$HOME/.config/pulse/truenas-connection.json" ]\n')
            editor.chmod(0o700)
            env = dict(os.environ, HOME=str(home), PATH=f"{tools}:{os.environ['PATH']}")
            payload = home / ".config/pulse/truenas-connection.json"
            for existing in (False, True):
                if existing:
                    payload.write_text(json.dumps(PAYLOAD))
                    payload.chmod(0o644)
                subprocess.run(["bash", "-eu", "-c", preparation], env=env, check=True)
                self.assertEqual(stat.S_IMODE(payload.stat().st_mode), 0o600)
                self.assertEqual(payload.read_text(), json.dumps(PAYLOAD) if existing else "")

    def request(self, home, command, port):
        private = home / ".config/pulse"
        private.mkdir(parents=True, exist_ok=True)
        for name, content in (("api-header", f"X-API-Token: {TOKEN}\n"),
                              ("truenas-connection.json", json.dumps(PAYLOAD))):
            path = private / name
            path.write_text(content)
            path.chmod(0o600)
        real_curl = shutil.which("curl")
        self.assertIsNotNone(real_curl)
        tools = home / "tools"
        tools.mkdir(exist_ok=True)
        recorder = tools / "curl"
        recorder.write_text(
            "#!/usr/bin/env python3\nimport json, os, sys\nfrom pathlib import Path\n"
            "Path(os.environ['ARGV_RECEIPT']).write_text(json.dumps(sys.argv[1:]))\n"
            "os.execv(os.environ['REAL_CURL'], [os.environ['REAL_CURL'], *sys.argv[1:]])\n"
        )
        recorder.chmod(0o700)
        receipt = home / "argv.json"
        env = dict(os.environ, HOME=str(home), PATH=f"{tools}:{os.environ['PATH']}",
                   REAL_CURL=real_curl, ARGV_RECEIPT=str(receipt))
        command = command.replace("http://127.0.0.1:7655", f"http://127.0.0.1:{port}")
        result = subprocess.run(["bash", "-eu", "-c", command], env=env, capture_output=True, timeout=10)
        argv = json.loads(receipt.read_text())
        self.assertIn("@" + str(private / "api-header"), argv)
        self.assertIn("@" + str(private / "truenas-connection.json"), argv)
        for secret in (TOKEN, NAS_KEY):
            self.assertNotIn(secret, " ".join(argv))
            self.assertNotIn(secret.encode(), result.stdout + result.stderr)
        output = Path(argv[argv.index("--output") + 1])
        self.assertEqual(output.parent, private)
        self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
        self.assertEqual(output.read_bytes(), b'{"fixture":true}\n')
        self.assertNotIn(b'{"fixture":true}', result.stdout + result.stderr)
        return result

    def test_test_and_save_send_header_and_json_from_private_files(self):
        _, recipes = commands()
        self.assertEqual(len(recipes), 2)
        with tempfile.TemporaryDirectory() as temporary, server() as (port, requests):
            for command, endpoint in zip(recipes, ("/api/truenas/connections/test", "/api/truenas/connections")):
                result = self.request(Path(temporary), command, port)
                self.assertEqual(result.returncode, 0, result.stderr.decode())
                path, headers, payload = requests[-1]
                self.assertEqual(path, endpoint)
                self.assertEqual(headers["X-API-Token"], TOKEN)
                self.assertEqual(headers["Content-Type"], "application/json")
                self.assertEqual(payload, PAYLOAD)

    def test_http_auth_failure_is_not_reported_as_success(self):
        _, recipes = commands()
        for status in (401, 403):
            for command in recipes:
                with self.subTest(status=status, command=command), tempfile.TemporaryDirectory() as temporary:
                    with server(status) as (port, _):
                        result = self.request(Path(temporary), command, port)
                        self.assertEqual(result.returncode, 22, result.stderr.decode())
                        self.assertNotIn(b'{"fixture":true}', result.stdout + result.stderr)

    def test_api_reference_matches_registered_truenas_routes_and_scopes(self):
        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        for phrase in (
            "All endpoints require organization-administrator authority (`RequireOrgAdmin`)",
            "`GET` | `/api/truenas/connections` | `settings:read`",
            "`POST` | `/api/truenas/connections` | `settings:write`",
            "`PUT` | `/api/truenas/connections/{id}` | `settings:write`",
            "`DELETE` | `/api/truenas/connections/{id}` | `settings:write`",
            "`POST` | `/api/truenas/connections/test` | `settings:write`",
            "`POST` | `/api/truenas/connections/{id}/test` | `settings:write`",
            "`POST` | `/api/truenas/connections/preview` | `settings:write`",
            "`POST` | `/api/truenas/connections/{id}/preview` | `settings:write`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/TRUENAS.md").read_bytes(),
        )

        reg_routes = (ROOT / "internal/api/router_routes_registration.go").read_text(encoding="utf-8")
        for marker in (
            'r.mux.HandleFunc("/api/truenas/connections"',
            "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.trueNASHandlers.HandleList))",
            "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.trueNASHandlers.HandleAdd))",
            'r.mux.HandleFunc("/api/truenas/connections/test"',
            'r.mux.HandleFunc("/api/truenas/connections/preview"',
            "test:    r.trueNASHandlers.HandleTestSavedConnection,",
            "preview: r.trueNASHandlers.HandlePreviewSavedConnection,",
        ):
            self.assertIn(marker, reg_routes)

        shared = (ROOT / "internal/api/platform_connection_shared.go").read_text(encoding="utf-8")
        for marker in (
            "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.test))",
            "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.preview))",
            "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.delete))",
            "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.update))",
        ):
            self.assertIn(marker, shared)

    def test_protection_table_stale_banner_docs_match_ui(self):
        section = DOC.read_text(encoding="utf-8").split(
            "## Read TrueNAS protection evidence\n", 1
        )[1].split("\n| Row kind |", 1)[0]
        prose = " ".join(section.split())

        for phrase in (
            "**Table banner:**",
            "**Snapshots & Replication**",
            "**Some TrueNAS protection readings are stale.**",
            "Affected snapshot and replication outcomes reflect the last successful TrueNAS poll. Newer runs or failures may be missing.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)

        table_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            'data-testid="truenas-protection-stale-banner"',
            "Some TrueNAS protection readings are stale.",
            "Affected snapshot and",
            "replication outcomes reflect the last successful TrueNAS poll.",
        ):
            with self.subTest(table_marker=marker):
                self.assertIn(marker, table_tsx)

    def test_truenas_stale_and_drawer_qualification_docs_match_ui(self):
        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        for phrase in (
            "**TrueNAS collection failed** instead directs you to check that connection in Settings.",
            "Initial discovery stays quiet unless backend health explicitly marks the reading stale.",
            "backend health staleness (`verdict: stale` or `telemetry_stale`) is qualified with report-age detail",
            "Storage search matches stale labels and collection-error text",
            "positive green status tones are demoted to neutral while every last-reported value and all warning or danger tones remain visible",
            "hybrid appliances with a connected Pulse agent keep live agent host metrics flowing when only the TrueNAS API stalled unless backend health itself marked the system stale",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)

        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/TRUENAS.md").read_bytes(),
        )

        surface_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            'data-testid="truenas-overview-stale-notice"',
            "getTrueNASReadingWarning",
            "if (status === 'pending' && !getResourceStaleness(resource)) return null;",
        ):
            with self.subTest(surface_marker=marker):
                self.assertIn(marker, surface_tsx)

        dataset_state_ts = (
            ROOT / "frontend-modern/src/utils/truenasDatasetState.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "entry.code === 'telemetry_stale'",
            "health.verdict !== 'stale'",
            "(last report ${age} ago)",
            "No TrueNAS report for ${age} — showing the last values received.",
        ):
            with self.subTest(dataset_state_marker=marker):
                self.assertIn(marker, dataset_state_ts)

        drawer_model_ts = (
            ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailDrawerTrueNASModel.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "withoutStaleSuccessTones",
            "detailRow.tone === 'success' ? { ...detailRow, tone: 'default' } : detailRow",
        ):
            with self.subTest(drawer_model_marker=marker):
                self.assertIn(marker, drawer_model_ts)

        history_model_ts = (
            ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "getRetainedTrueNASReading",
            "getResourceSourceHealth(resource, 'agent') === 'connected'",
            "!getResourceStaleness(resource)",
        ):
            with self.subTest(history_model_marker=marker):
                self.assertIn(marker, history_model_ts)

    def test_overview_stale_banner_names_stale_systems_and_alert_counts(self):
        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        summary_ts = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        surface_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
        ).read_text(encoding="utf-8")

        limit = re.search(r"export const STALE_SOURCE_ITEMS_NAMED = (\d+);", summary_ts)
        self.assertIsNotNone(limit)
        self.assertEqual(limit.group(1), "3")
        for phrase in (
            "names up to three affected systems, longest silence first",
            "Last TrueNAS reading: ...",
            "more system",
            "more systems",
            "TrueNAS source's own last reading time rather than a linked agent's refresh time",
            "Affected: ... alert",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)

        for marker in (
            "getResourceSourceStatus(resource, source)?.lastSeen",
            "return `Last ${options.sourceLabel} reading: ${list}.`;",
            "return `Affected: ${pluralize(affected, options.affectedNoun)}.`;",
        ):
            with self.subTest(summary_marker=marker):
                self.assertIn(marker, summary_ts)

        for marker in (
            'testId="truenas-overview-stale-detail"',
            'testId="truenas-overview-collection-detail"',
            "sourceLabel: 'TrueNAS'",
            "moreNoun: ['more system', 'more systems']",
            "affectedNoun: ['alert', 'alerts']",
        ):
            with self.subTest(surface_marker=marker):
                self.assertIn(marker, surface_tsx)

    def test_storage_and_protection_stale_banners_name_stale_systems(self):
        text = DOC.read_text(encoding="utf-8")
        protection_prose = " ".join(
            text.split("## Read TrueNAS protection evidence\n", 1)[1]
            .split("## Disk temperature and health\n", 1)[0]
            .split()
        )
        storage_prose = " ".join(
            text.split("### Stale TrueNAS data\n", 1)[1]
            .split("### Disabling TrueNAS integration\n", 1)[0]
            .split()
        )
        protection_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
        ).read_text(encoding="utf-8")
        storage_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx"
        ).read_text(encoding="utf-8")

        for section_name, prose in (("protection", protection_prose), ("storage", storage_prose)):
            for phrase in (
                "Last TrueNAS reading: ...",
                "naming up to three affected TrueNAS systems, longest silence first"
                if section_name == "protection"
                else "names up to three affected TrueNAS systems, longest silence first",
                "ignoring online linked agent refreshes",
                "`more system` / `more systems`",
            ):
                with self.subTest(section=section_name, phrase=phrase):
                    self.assertIn(phrase, prose)

        for marker in (
            'testId="truenas-protection-stale-banner-detail"',
            'testId="truenas-protection-collection-banner-detail"',
            'data-testid="truenas-protection-collection-banner"',
            'Some TrueNAS protection collections failed.',
            "sourceLabel: 'TrueNAS'",
            "moreNoun: ['more system', 'more systems']",
        ):
            with self.subTest(protection_marker=marker):
                self.assertIn(marker, protection_tsx)

        for marker in (
            'testId="truenas-storage-stale-notice-detail"',
            'testId="truenas-storage-collection-notice-detail"',
            'data-testid="truenas-storage-collection-notice"',
            'Some TrueNAS storage collections failed.',
            "sourceLabel: 'TrueNAS'",
            "moreNoun: ['more system', 'more systems']",
        ):
            with self.subTest(storage_marker=marker):
                self.assertIn(marker, storage_tsx)

        for section_name, prose, phrase in (
            ("protection", protection_prose, "**Some TrueNAS protection collections failed.**"),
            ("storage", storage_prose, "**Some TrueNAS storage collections failed.**"),
        ):
            with self.subTest(section=section_name, collection_phrase=phrase):
                self.assertIn(phrase, prose)

    def test_physical_disks_stale_banner_names_stale_hosts(self):
        text = DOC.read_text(encoding="utf-8")
        disks_prose = " ".join(
            text.split("## Disk temperature and health\n", 1)[1]
            .split("## Multiple TrueNAS Systems\n", 1)[0]
            .split()
        )
        storage_tsx = (
            ROOT / "frontend-modern/src/components/Storage/Storage.tsx"
        ).read_text(encoding="utf-8")
        storage_model = (
            ROOT / "frontend-modern/src/components/Storage/useStoragePageModel.ts"
        ).read_text(encoding="utf-8")

        for phrase in (
            "live-ticking detail line (`Last disk reading: ...`) naming up to three affected hosts longest silence first",
            "each host's own last reading age",
            "`more host` / `more hosts`",
            "**Some physical disk collections failed.**",
            "`SMART health, temperature, and wear for affected disks show the last successful poll because Pulse could not refresh disk data.`",
            "so a stale source cannot hide a collection failure",
            "each clears independently when filtered out or when live polling recovers",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, disks_prose)

        for marker in (
            "const StorageStaleReadingDetail",
            'data-testid="storage-stale-notice-detail"',
            'data-testid="storage-collection-notice"',
            'data-testid="storage-collection-notice-detail"',
            "Some physical disk collections failed.",
            "sourceLabel: 'disk'",
            "moreNoun: ['more host', 'more hosts']",
        ):
            with self.subTest(storage_marker=marker):
                self.assertIn(marker, storage_tsx)

        self.assertIn("const groupStaleSourceItems", storage_model)

        disk_pres = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")
        disk_list = (
            ROOT / "frontend-modern/src/components/Storage/DiskList.tsx"
        ).read_text(encoding="utf-8")
        disk_drawer = (
            ROOT / "frontend-modern/src/components/Storage/DiskDrawerOverview.tsx"
        ).read_text(encoding="utf-8")

        for phrase in (
            "When a disk's TrueNAS source reports an explicit collection failure, clear disks and inline fault cues instead show **Poll failed** (`Poll failed · <age>` when the last reading age is known)",
            "disk search matches stale labels, `poll failed`, `collection failed`, and source errors",
            "or **Poll failed.** with `Retained last-known disk readings.` and any reported poll error for a collection failure",
        ):
            with self.subTest(poll_failed_phrase=phrase):
                self.assertIn(phrase, disks_prose)
        self.assertNotIn(
            "(**Collection error** when the TrueNAS source reports a failed collection)",
            disks_prose,
        )

        for marker in (
            "export const PHYSICAL_DISK_POLL_FAILED = 'Poll failed';",
            "return hasPhysicalDiskCollectionFailure(disk) ? PHYSICAL_DISK_POLL_FAILED : 'Stale data';",
            "'stale stale data poll failed collection failed'",
            "label: hasPhysicalDiskCollectionFailure(disk) ? PHYSICAL_DISK_POLL_FAILED : 'Stale',",
        ):
            with self.subTest(disk_presentation_marker=marker):
                self.assertIn(marker, disk_pres)
        self.assertIn("getPhysicalDiskInlineStaleLabel", disk_list)
        self.assertIn("isCollectionFailure() ? `${PHYSICAL_DISK_POLL_FAILED}.` : 'Stale data.'", disk_drawer)

    def test_health_alerts_stale_cues_document_live_ticking_ages(self):
        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        alerts_tsx = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        for phrase in (
            "appending a live-ticking silence age as `Stale data · <age>` when report age is known",
            "or **Collection error** (`Collection error · <age>` when report age is known, without borrowing an unrelated impaired source's staleness age) when TrueNAS explicitly reports `error`, `failed`, or `unauthorized`",
            "whose silence age ticks live and clears automatically when live polling recovers",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)
        for marker in (
            "const resolveStaleNotice = (incident: T) => {",
            "<Show when={stale().age}>{(age) => <> · {age()}</>}</Show>",
        ):
            with self.subTest(alerts_marker=marker):
                self.assertIn(marker, alerts_tsx)

    def test_truenas_live_ticking_stale_ages_and_publish_before_success_bind_sources(self):
        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        truenas_state = (
            ROOT / "frontend-modern/src/utils/truenasDatasetState.ts"
        ).read_text(encoding="utf-8")
        drawer_truenas = (
            ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailDrawerTrueNASModel.ts"
        ).read_text(encoding="utf-8")
        drawer_history = (
            ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel.ts"
        ).read_text(encoding="utf-8")
        poller = (ROOT / "internal/monitoring/truenas_poller.go").read_text(encoding="utf-8")

        self.assertIn("formatTrueNASStaleBadge", truenas_state)
        self.assertIn("getTrueNASStaleCompactLabel", truenas_state)
        self.assertIn("staleReadingsRow(resource, nowMs)", drawer_truenas)
        self.assertIn("hasLiveResourceMetricsHistoryStaleAge", drawer_history)
        self.assertIn("published := p.rebuildCachedRecordsForOrg(orgID)", poller)
        self.assertIn("if published[read.result.InstanceName] == read.provider", poller)

        for phrase in (
            "sourceStatus.truenas.lastSeen",
            "compact `Stale · <age>` on phones",
            "`Collection error · <age>` at every width when the source reports a failed collection, with the age wrapping beneath the label rather than being clipped",
            "ignoring fresh linked-agent `lastSeen` and unset pre-2000 zero timestamps",
            "drawer **Readings** rows and deferred-metrics **LATEST READINGS** notes advance live in lockstep with the top banners",
            "publishing metrics only for accepted provider batches while preserving the original read timestamp and duration",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, prose)

    def test_stale_truenas_data_section_explains_split_overview_warnings(self):
        text = DOC.read_text(encoding="utf-8")
        section = " ".join(
            text.split("### Stale TrueNAS data\n", 1)[1]
            .split("### Disabling TrueNAS integration\n", 1)[0]
            .split()
        )
        surface_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
        ).read_text(encoding="utf-8")

        for phrase in (
            "**TrueNAS collection failed** means the TrueNAS source explicitly reported an `error`, `failed`, or `unauthorized` status",
            "**Some TrueNAS readings are stale** means the listed readings are no longer current without an explicit collection failure",
            "Both warnings can appear together in the same banner when different appliances or Health Alerts are affected.",
            "Check recovery for each affected connection separately",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        for marker in (
            "if (status === 'error' || status === 'failed' || status === 'unauthorized') return 'collection';",
            'data-testid="truenas-overview-collection-notice"',
            'data-testid="truenas-overview-stale-notice"',
            'href="/docs/TRUENAS#stale-truenas-data"',
        ):
            with self.subTest(surface_marker=marker):
                self.assertIn(marker, surface_tsx)


    def test_scale_agent_noexec_section_matches_installer(self):
        text = DOC.read_text(encoding="utf-8")
        section = " ".join(
            text.split("### Agent install stops at the URL check on SCALE\n", 1)[1]
            .split("### Pool health without capacity\n", 1)[0]
            .split()
        )
        installer = (ROOT / "scripts/install.sh").read_text(encoding="utf-8")
        # The guide quotes the installer's own failure text and SCALE state
        # directory, so a change to either must update this guidance.
        failure = "Could not run the downloaded agent to check the Pulse URL."
        self.assertIn(failure, installer)
        self.assertIn(f"`{failure}`", section)
        self.assertIn('TRUENAS_DEFAULT_STATE_DIR="/data/pulse-agent"', installer)
        self.assertIn("`/data/pulse-agent`", section)
        self.assertIn("read-only /usr/local/bin", installer)
        # #4748: the check falls back to the same runtime directory the SCALE
        # service already uses when the state directory is noexec.
        self.assertIn('TRUENAS_RUNTIME_FALLBACK_DIR="/root/bin"', installer)
        self.assertIn("prepare_truenas_scale_runtime_url_validator", installer)
        self.assertIn("`/root/bin`", section)
        for phrase in (
            "You don't need the Pulse agent to monitor TrueNAS.",
            "findmnt -n -o TARGET,VFS-OPTIONS --target /data",
            "findmnt -n -o TARGET,VFS-OPTIONS --target /root",
            "keep using the API connection",
            "Self-updates on v6.11.0-beta.9 and later also update that stored copy so a reboot does not roll the agent back to an older build.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)
        public = ROOT / "frontend-modern/public/docs/TRUENAS.md"
        self.assertEqual(text, public.read_text(encoding="utf-8"))

        agent_doc = ROOT / "docs/UNIFIED_AGENT.md"
        agent_public = ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md"
        agent_text = agent_doc.read_text(encoding="utf-8")
        self.assertEqual(agent_text, agent_public.read_text(encoding="utf-8"))
        agent_section = " ".join(
            agent_text.split("### Agent URL and executable checks\n", 1)[1]
            .split("### Proxmox or PBS auto-registration times out or queues\n", 1)[0]
            .split()
        )
        for phrase in (
            "On TrueNAS SCALE where both `/tmp` and `/data` are `noexec`, Pulse v6.11.0-beta.9 and later run the URL check from `/root/bin`",
            "stored copy in `/data/pulse-agent` in sync across self-updates",
            "[Agent install stops at the URL check on SCALE](TRUENAS.md#agent-install-stops-at-the-url-check-on-scale)",
        ):
            with self.subTest(agent_phrase=phrase):
                self.assertIn(phrase, agent_section)

    def test_stale_truenas_data_section_covers_server_anchored_clock(self):
        text = DOC.read_text(encoding="utf-8")
        public = ROOT / "frontend-modern/public/docs/TRUENAS.md"
        self.assertEqual(text, public.read_text(encoding="utf-8"))

        section = " ".join(
            text.split("### Stale TrueNAS data\n", 1)[1]
            .split("### Disabling TrueNAS integration\n", 1)[0]
            .split()
        )
        for phrase in (
            "measure ages against the Pulse server's wall clock rather than raw browser time",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps (never snapshot `lastUpdate`)",
            "2.5 s engage / 1.5 s release deadband",
            "round-trip time exceeds 10 s",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        clock_ts = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;",
            "export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;",
            "export const SERVER_CLOCK_MAX_SAMPLE_RTT_MS = 10_000;",
            "export function getServerNow(): number",
            "export function useRelativeTimeNow(): () => number",
        ):
            with self.subTest(clock_marker=marker):
                self.assertIn(marker, clock_ts)

        for rel_path in (
            "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx",
            "frontend-modern/src/features/truenas/TrueNASSystemsTable.tsx",
            "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx",
            "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx",
            "frontend-modern/src/features/truenas/TrueNASTableFrame.tsx",
        ):
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            with self.subTest(truenas_surface=rel_path):
                self.assertIn("useRelativeTimeNow", source)

    def test_inventory_tabs_separate_collection_failures_from_stale_readings(self):
        text = DOC.read_text(encoding="utf-8")
        public = ROOT / "frontend-modern/public/docs/TRUENAS.md"
        self.assertEqual(text, public.read_text(encoding="utf-8"))

        section = " ".join(
            text.split("### Stale TrueNAS data\n", 1)[1]
            .split("### Disabling TrueNAS integration\n", 1)[0]
            .split()
        )
        for phrase in (
            "**TrueNAS → Services** (`/truenas/services`)",
            "**TrueNAS → Apps** (`/truenas/apps`)",
            "**TrueNAS → VMs** (`/truenas/vms`)",
            "**TrueNAS → Shares** (`/truenas/shares`)",
            "**Some TrueNAS service collections failed.**",
            "**Some TrueNAS app collections failed.**",
            "**Some TrueNAS VM collections failed.**",
            "**Some TrueNAS share collections failed.**",
            "**Some TrueNAS service readings are stale.**",
            "**Some TrueNAS app readings are stale.**",
            "**Some TrueNAS VM readings are stale.**",
            "**Some TrueNAS share readings are stale.**",
            "live-ticking `Last TrueNAS reading: ...` detail line",
            "disambiguating identically named appliances across buckets",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        frame_tsx = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASTableFrame.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "export function TrueNASFreshnessNotices",
            "Some TrueNAS ${copy()[0]} collections failed.",
            "Some TrueNAS ${copy()[0]} readings are stale.",
            "sourceLabel: 'TrueNAS'",
            "moreNoun: ['more system', 'more systems']",
        ):
            with self.subTest(frame_marker=marker):
                self.assertIn(marker, frame_tsx)

        for rel_path, markers in (
            (
                "frontend-modern/src/features/truenas/TrueNASServicesTable.tsx",
                ('freshnessKind="services"',),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASAppsTable.tsx",
                ('freshnessKind="apps"',),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASVirtualMachinesTable.tsx",
                ('freshnessKind="vms"',),
            ),
            (
                "frontend-modern/src/features/truenas/TrueNASNetworkSharesTable.tsx",
                ('freshnessKind="shares"',),
            ),
        ):
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(source=rel_path, marker=marker):
                    self.assertIn(marker, source)

if __name__ == "__main__":
    unittest.main()
