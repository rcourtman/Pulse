#!/usr/bin/env python3
"""Verify shipped Scheduler Health API Help matches live runtime structs and routes.

Binds the in-app API.md Scheduler Health section and docs/api/SCHEDULER_HEALTH.md
to the live Go response structs, route registration, and shipped Help headings.
"""

from __future__ import annotations

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
API_DOC = ROOT / "docs/API.md"
SHIPPED_API_DOC = ROOT / "frontend-modern/public/docs/API.md"
SCHEDULER_DOC = ROOT / "docs/api/SCHEDULER_HEALTH.md"


def scheduler_section() -> str:
    text = API_DOC.read_text(encoding="utf-8")
    marker = "### Scheduler Health\n"
    if marker not in text:
        raise AssertionError("missing Scheduler Health section in docs/API.md")
    after = text.split(marker, 1)[1]
    return after.split("\n### ", 1)[0]


def heading_slug(title: str) -> str:
    slug = title.strip().lower()
    slug = re.sub(r"[^\w\s-]", "", slug)
    return re.sub(r"\s+", "-", slug).strip("-")


class SchedulerHealthAPIHelpDocsTest(unittest.TestCase):
    def test_shipped_api_copy_matches_source(self) -> None:
        self.assertEqual(API_DOC.read_bytes(), SHIPPED_API_DOC.read_bytes())

    def test_route_methods_and_auth_match_server_registration(self) -> None:
        section = " ".join(scheduler_section().split())
        routes = (ROOT / "internal/api/router_routes_monitoring.go").read_text(
            encoding="utf-8"
        )
        router = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")

        self.assertIn(
            'r.mux.HandleFunc("/api/monitoring/scheduler/health", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleSchedulerHealth)))',
            routes,
        )
        self.assertIn(
            "req.Method != http.MethodGet && req.Method != http.MethodHead",
            router.split("func (r *Router) handleSchedulerHealth", 1)[1][:400],
        )
        self.assertIn("`GET /api/monitoring/scheduler/health` (also accepts `HEAD`)", section)
        self.assertIn("Requires a signed-in browser session or an API token with `monitoring:read`. Other tokens receive HTTP `403`.", section)
        self.assertNotIn("No specific scope is enforced.", section)

    def test_documented_fields_match_go_response_structs(self) -> None:
        section = " ".join(scheduler_section().split())
        monitor = (ROOT / "internal/monitoring/monitor.go").read_text(encoding="utf-8")
        task_queue = (ROOT / "internal/monitoring/task_queue.go").read_text(
            encoding="utf-8"
        )

        for field, source in (
            ("updatedAt", monitor),
            ("enabled", monitor),
            ("queue", monitor),
            ("depth", task_queue),
            ("dueWithinSeconds", task_queue),
            ("perType", task_queue),
            ("oldestOverdueSeconds", task_queue),
            ("deadLetter", monitor),
            ("count", monitor),
            ("tasks", monitor),
            ("breakers", monitor),
            ("instances", monitor),
            ("key", monitor),
            ("pollStatus", monitor),
            ("lastSuccess", monitor),
            ("lastError", monitor),
            ("at", monitor),
            ("category", monitor),
            ("message", monitor),
            ("consecutiveFailures", monitor),
            ("breaker", monitor),
            ("state", monitor),
            ("retryAt", monitor),
            ("present", monitor),
            ("reason", monitor),
            ("nextRetry", monitor),
        ):
            with self.subTest(field=field):
                self.assertIn(field, section)
                self.assertRegex(source, rf'json:"{re.escape(field)}(?:,omit(?:empty|zero))?"')

    def test_runtime_boundaries_and_retirement_notes_present(self) -> None:
        section = " ".join(scheduler_section().split())
        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())
        availability_poller = (
            ROOT / "internal/monitoring/availability_poller.go"
        ).read_text(encoding="utf-8")

        self.assertIn("RefreshAvailabilityTargets", availability_poller)

        for boundary in (
            "`dueWithinSeconds` is a **task count**",
            "not a duration",
            "excludes future retries, claimed work already held by a worker and dead-letter entries",
            "Deleting a saved availability check removes its queued poll",
            "catalogue read failure leaves queued work unchanged",
            "`category: \"partial\"` and `consecutiveFailures: 0`",
            "Having no error rows does not prove polling ran.",
            "Passing `retryAt` does not prove a poll ran",
            "`nextRetry` does not schedule a poll.",
            "This endpoint covers scheduled polling only.",
            "that host or Docker agent reports arrived",
            "that alert rules ran.",
            "never in a command line or URL",
        ):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, section)

        self.assertIn(
            "Deleting a saved availability check retires its queued poll",
            sched_doc,
        )
        self.assertIn(
            "failed catalogue read leaves existing scheduled work unchanged",
            sched_doc,
        )

    def test_poller_startup_and_fencing_notes_match_runtime_source(self) -> None:
        api_text = " ".join(API_DOC.read_text(encoding="utf-8").split())
        section = " ".join(scheduler_section().split())
        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())
        pve_init = (ROOT / "internal/monitoring/monitor_client_init.go").read_text(
            encoding="utf-8"
        )
        vmware_poller = (ROOT / "internal/monitoring/vmware_poller.go").read_text(
            encoding="utf-8"
        )
        readiness = (ROOT / "internal/api/update_readiness.go").read_text(
            encoding="utf-8"
        )
        resource_links = (
            ROOT / "frontend-modern/src/routing/resourceLinks.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("publishPVEStartupFailure", pve_init)
        self.assertIn("pveStartupFailureError", pve_init)
        self.assertIn("errors.Is(ctx.Err(), context.Canceled)", vmware_poller)
        self.assertIn("p.providersByOrg[entry.orgID][entry.connectionID] != entry.provider", vmware_poller)
        self.assertIn("AVAILABILITY_PATH = '/availability'", resource_links)

        for phrase in (
            "Proxmox VE startup and reconnect construction failures populate `pollStatus.lastError`, breaker state, and staleness tracking immediately",
            "TrueNAS and VMware pollers drop explicit shutdown cancellations (`context.Canceled`) without recording fabricated poll failures",
            "fence in-flight completions against active provider ownership",
            "unreadable-config fail-closed connections cannot resurrect cached state or overwrite a replacement provider",
        ):
            with self.subTest(scheduler_phrase=phrase):
                self.assertIn(phrase, section)

        for phrase in (
            "Proxmox VE startup and reconnect construction failures populate `pollStatus`, breaker state, and staleness tracking immediately.",
            "TrueNAS and VMware pollers drop explicit shutdown cancellations without fabricating poll failures",
            "fence in-flight completions against active provider ownership",
        ):
            with self.subTest(sched_doc_phrase=phrase):
                self.assertIn(phrase, sched_doc)

        for phrase in (
            "Newly created or recreated Proxmox VE clients stay `pending` with no `lastError` until their first connectivity poll completes",
            "classify transport or TLS errors as `unreachable` rather than `unauthorized`",
            "ICMP ping, TCP port, UDP, DNS, HTTP, or HTTPS probes.",
            "**Settings → Monitoring → Availability checks** or, once a check exists, the **Availability** page (`/availability`)",
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, api_text)
        self.assertNotIn("Settings -> Monitoring -> Availability checks", api_text)

        for check_id in (
            "server-update-path",
            "agent-continuity",
            "agent-migration-security",
            "agent-token-scopes",
            "container-data-persistence",
        ):
            with self.subTest(check_id=check_id):
                self.assertIn(f'ID:      "{check_id}"', readiness)
                self.assertIn(f"`{check_id}`", api_text)

    def test_staleness_locality_and_deadman_recovery_match_runtime_source(self) -> None:
        api_text = " ".join(API_DOC.read_text(encoding="utf-8").split())
        section = " ".join(scheduler_section().split())
        monitor = (ROOT / "internal/monitoring/monitor.go").read_text(encoding="utf-8")
        staleness = (ROOT / "internal/monitoring/staleness_tracker.go").read_text(
            encoding="utf-8"
        )
        deadman = (ROOT / "internal/monitoring/deadman.go").read_text(encoding="utf-8")

        self.assertIn('json:"staleness"', monitor)
        for field in ("instance", "type", "score", "lastSuccess", "lastError"):
            with self.subTest(staleness_field=field):
                self.assertIn(f"`{field}`", section)
                self.assertRegex(staleness, rf'json:"{re.escape(field)}(?:,omit(?:empty|zero))?"')
        for phrase in (
            "computed locally inside this monitor",
            "ages from `0` right after a successful poll up to `1` at the maximum staleness window",
            "A success from a same-named connection monitored elsewhere does not change this monitor's score.",
        ):
            with self.subTest(staleness_phrase=phrase):
                self.assertIn(phrase, section)

        for field in ("lastSuccessAt", "lastAttemptAt"):
            with self.subTest(deadman_field=field):
                self.assertRegex(deadman, rf'json:"{re.escape(field)}(?:,omit(?:empty|zero))?"')
                self.assertIn(f"`{field}`", api_text)
        self.assertIn("func (d *deadManRuntime) recordHealthyProgress(", deadman)
        self.assertIn("func (d *deadManRuntime) notifyConfigChangedFor(", deadman)
        self.assertIn("func (d *deadManRuntime) writeCheckpoint()", deadman)
        self.assertIn("deadManPersistenceAlert(err)", deadman)
        cycle_stall = (
            ROOT / "internal/monitoring/poll_cycle_stall.go"
        ).read_text(encoding="utf-8")
        monitor_alerts = (
            ROOT / "internal/monitoring/monitor_alerts.go"
        ).read_text(encoding="utf-8")
        self.assertIn("const maxConcurrentPollCycles = 2", cycle_stall)
        self.assertIn("func (p *pollCycleProgress) stalledSince(", cycle_stall)
        self.assertIn("m.taskQueue.cycleProgress.stalledSince(now, pollBudget)", monitor_alerts)
        for phrase in (
            "It also triggers when both ordinary poll cycle slots stay continuously occupied past the poll timeout plus the two-minute grace period (even before either cycle claims a target or while held in post-planning work), whereas one slow cycle or a detached Availability plan alone does not trip it.",
            "When monitoring progress recovers after a stall, `monitor_stalled` clears immediately and reports `starting` or `delivery_failed` if the recovery heartbeat fails.",
            "Restart-state checkpoints (`alerts/deadman-state.json`) write off the heartbeat sender path so a slow or blocked data volume can delay restart-gap bookkeeping (a failed write raises a local persistence warning alert) without blocking external heartbeats or `/fail` signals, while shutdown drains any pending checkpoint before releasing alert projection.",
            "Replacing, removing, or saving an invalid watchdog URL clears stale `lastSuccessAt` and `lastAttemptAt` timestamps immediately while re-saving the same configured URL preserves `lastSuccessAt`",
            "shutdown or configuration changes fence superseded cycles from overwriting clean shutdown records or the new destination's status.",
        ):
            with self.subTest(deadman_phrase=phrase):
                self.assertIn(phrase, api_text)

    def test_poll_planning_and_panic_recovery_visibility_match_runtime_source(self) -> None:
        section = " ".join(scheduler_section().split())
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")
        task_workers = (
            ROOT / "internal/monitoring/poll_task_workers.go"
        ).read_text(encoding="utf-8")

        task_queue = (
            ROOT / "internal/monitoring/task_queue.go"
        ).read_text(encoding="utf-8")

        self.assertIn('"pulse_scheduler_poll_planning_age_seconds"', work_progress)
        self.assertIn('"pulse_scheduler_poll_post_plan_age_seconds"', work_progress)
        self.assertIn('"pulse_scheduler_claimed_poll_overdue_seconds"', work_progress)
        self.assertIn('"pulse_scheduler_claimed_poll_count"', work_progress)
        self.assertIn('pollWorkBudgetNames = [pollWorkBudgetCount]string{"within", "overdue"}', work_progress)
        self.assertIn("defer progress.finish(work)", task_workers)
        self.assertIn("Recovered from panic in scheduled poll task", task_workers)
        self.assertIn("func (l *pollTaskWorkerLimiter) acquireClaim(", task_workers)
        self.assertIn("func (q *TaskQueue) watchClaimRetirement(", task_queue)
        self.assertIn("func (q *TaskQueue) canStartClaim(", task_queue)

        for phrase in (
            "does not prove that poll planning finished",
            "post-planning work (client count, statistics or alert state sync) returned",
            "`pulse_scheduler_poll_planning_age_seconds`",
            "`pulse_scheduler_poll_post_plan_age_seconds`",
            "`pulse_scheduler_claimed_poll_overdue_seconds`",
            "`pulse_scheduler_claimed_poll_count` (`stage` × `budget=\"within\"` / `budget=\"overdue\"`) for held workers and worker-slot occupancy",
            "occupied in panic recovery logging after releasing its queue claim",
            "Under `POLL_TASK_WORKERS`, a confirmed removal releases a claim still waiting in `waiting_for_slot` without starting provider setup or changing the concurrency limit so another due target can proceed",
            "preserving any explicit replacement's due time while an already-admitted `running` poll keeps its claim until it returns",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())
        self.assertIn(
            "`pulse_scheduler_claimed_poll_count` split by `budget=\"within\"` and `budget=\"overdue\"` to separate a few late polls from exhausted worker slots",
            sched_doc,
        )

    def test_watchdog_retirement_and_monitor_prometheus_gauges_match_runtime_source(
        self,
    ) -> None:
        api_text = " ".join(API_DOC.read_text(encoding="utf-8").split())
        section = " ".join(scheduler_section().split())
        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())
        claim_progress = (
            ROOT / "internal/monitoring/task_queue_claim_progress.go"
        ).read_text(encoding="utf-8")
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")
        system_alerts = (
            ROOT / "internal/monitoring/system_alerts.go"
        ).read_text(encoding="utf-8")
        metrics = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")

        self.assertIn("func (p *pollClaimProgress) forget(", claim_progress)
        self.assertIn("func (p *pollClaimProgress) release(", claim_progress)
        self.assertIn('"pulse_monitor_agent_report_apply_age_seconds"', work_progress)
        self.assertIn(
            '"pulse_monitor_connection_alert_check_age_seconds"', work_progress
        )
        self.assertIn(
            '"pulse_monitor_notification_delivery_health_check_age_seconds"',
            work_progress,
        )
        self.assertIn(
            '"pulse_monitor_connection_alert_observations_total"', work_progress
        )
        observed_body = work_progress.split(
            "func (p *pollWorkProgress) recordConnectionAlertObservation(", 1
        )[1].split("\nfunc ", 1)[0]
        self.assertIn("!snap.Enabled", observed_body)
        self.assertNotIn("ConnectionStatePending", observed_body)
        self.assertNotIn("ConnectionStatePaused", observed_body)
        self.assertIn("beginDeliveryHealthCheck(", system_alerts)
        eval_body = system_alerts.split(
            "func (m *Monitor) evaluateNotificationDeliveryAt(", 1
        )[1].split("\nfunc ", 1)[0]
        self.assertLess(
            eval_body.index("beginDeliveryHealthCheck("),
            eval_body.index("m.mu.Lock()"),
        )
        self.assertIn('Name:      "poll_inflight"', metrics)
        pbs_pmg = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(
            encoding="utf-8"
        )
        pbs_body = pbs_pmg.split(
            "func (m *Monitor) pollPBSInstance(", 1
        )[1].split("\nfunc ", 1)[0]
        pmg_body = pbs_pmg.split(
            "func (m *Monitor) pollPMGInstance(", 1
        )[1].split("\nfunc ", 1)[0]
        self.assertLess(
            pbs_body.index('defer m.pollMetrics.DecInFlight("pbs")'),
            pbs_body.index("m.recordTaskOutcome(InstanceTypePBS, instanceName, pollErr, readErr)"),
        )
        self.assertLess(
            pbs_body.index('defer m.pollMetrics.DecInFlight("pbs")'),
            pbs_body.index("m.publishPBSConnectionOutcome(pbsInst, pollErr)"),
        )
        self.assertLess(
            pmg_body.index('defer m.pollMetrics.DecInFlight("pmg")'),
            pmg_body.index("m.recordTaskOutcome(InstanceTypePMG"),
        )
        self.assertIn('Name:      "poll_errors_total"', metrics)
        self.assertIn('Name:      "node_poll_errors_total"', metrics)
        self.assertIn("stdErrors.Is(err, context.DeadlineExceeded)", metrics)
        self.assertIn('return "canceled"', metrics)
        classify_body = metrics.split(
            "func (pm *PollMetrics) classifyError(err error) string {", 1
        )[1].split("\n}", 1)[0]
        self.assertLess(
            classify_body.index('return "canceled"'),
            classify_body.index("stdErrors.As(err, &netErr) && netErr.Timeout()"),
        )
        self.assertLess(
            classify_body.index("stdErrors.As(err, &netErr) && netErr.Timeout()"),
            classify_body.index("var monitorErr *internalerrors.MonitorError"),
        )

        self.assertIn(
            "Removing a claimed target also forgets its earlier poll returns immediately, and its retired worker cannot vouch for remaining targets or a replacement under the same scheduler key when it eventually returns.",
            api_text,
        )

        for phrase in (
            "`pulse_monitor_poll_inflight` (`instance_type`, keeping `pbs` and `pmg` polls visible until scheduler accounting, freshness accounting, and PBS publication return rather than reporting a contended finalizer idle, and counting non-empty executing sequential `truenas` and `vmware` platform passes from admission through inventory publication, including TrueNAS recovery ingestion and org-level cache rebuild, without subtracting canceled work until it returns)",
            "`pulse_monitor_agent_report_apply_age_seconds` for unfinished Host, Docker, or Kubernetes agent report applies",
            "`pulse_monitor_connection_alert_check_age_seconds` for unfinished periodic connection-alert checks",
            "`pulse_monitor_connection_alert_observations_total` (`instance_type`) for enabled connections whose periodic connection-alert check returned (pending, paused and disabled connections do not count, and a returned check does not show that a rule fired or a threshold was evaluated)",
            "`pulse_monitor_notification_delivery_health_check_age_seconds` for unfinished notification delivery-health checks (periodic or immediate after a queue-health change, measured from before monitor-lock admission so a check waiting to read monitor state before its cadence check also raises the age, while a check that skips the queue read on cadence stops being measured when it returns)",
            "`pulse_monitor_poll_errors_total` / `pulse_monitor_node_poll_errors_total` (`error_type=\"timeout\"`, covering poll context deadlines as well as typed socket or DNS transport timeouts even when wrapped as connection or API errors, versus `error_type=\"canceled\"`) to separate genuine poll deadlines from explicit shutdown or replacement cancellations",
        ):
            with self.subTest(api_scheduler_phrase=phrase):
                self.assertIn(phrase, section)
            with self.subTest(sched_doc_phrase=phrase):
                self.assertIn(phrase, sched_doc)

    def test_ordinary_poll_cycle_panic_recovery_visibility_matches_runtime_source(
        self,
    ) -> None:
        schedule_src = (
            ROOT / "internal/monitoring/monitor_polling_schedule.go"
        ).read_text(encoding="utf-8")
        poll_body = schedule_src.split(
            "func (m *Monitor) poll(ctx context.Context, wsHub *websocket.Hub) {", 1
        )[1].split("\nfunc ", 1)[0]

        slot_defer = poll_body.index("defer atomic.AddInt32(&m.activePollCount, -1)")
        cycle_defer = poll_body.index("defer cycles.finish(slot)")
        phase_defer = poll_body.index("defer progress.finishPhase(id)")
        recover_defer = poll_body.index('defer recoverFromPanic("poll")')
        self.assertLess(slot_defer, recover_defer)
        self.assertLess(cycle_defer, recover_defer)
        self.assertLess(phase_defer, recover_defer)

        availability_doc = ROOT / "docs/AVAILABILITY.md"
        availability_mirror = ROOT / "frontend-modern/public/docs/AVAILABILITY.md"
        self.assertEqual(availability_doc.read_bytes(), availability_mirror.read_bytes())

        availability_text = " ".join(availability_doc.read_text(encoding="utf-8").split())
        api_text = " ".join(API_DOC.read_text(encoding="utf-8").split())
        section = " ".join(scheduler_section().split())
        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())

        self.assertIn(
            "If an ordinary cycle panics, it keeps its slot and progress markers occupied until synchronous panic-recovery logging returns, so excess ticks skip once both slots are full and the same dual-cycle stall check still applies.",
            availability_text,
        )
        self.assertIn(
            "If an ordinary poll cycle panics, it keeps its slot and progress markers occupied until synchronous panic-recovery logging returns, so excess ticks skip once both slots are full and the same dual-cycle rule still applies.",
            api_text,
        )
        self.assertIn(
            "If an ordinary poll cycle panics, it retains its cycle slot and both progress markers until synchronous panic-recovery logging returns, so excess ticks skip once both ordinary slots are occupied and the phase gauges stay active until recovery finishes.",
            section,
        )
        self.assertIn(
            "Similarly, if an ordinary poll cycle panics, it retains its cycle slot and both progress markers until synchronous panic-recovery logging returns, so excess ticks skip once both ordinary slots are occupied and the watchdog's dual-cycle stall check still applies.",
            sched_doc,
        )

    def test_lock_offload_and_pbs_backup_header_notes_match_runtime_source(
        self,
    ) -> None:
        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())
        deadman = (ROOT / "internal/monitoring/deadman.go").read_text(encoding="utf-8")
        eventlog = (ROOT / "internal/alerts/eventlog/eventlog.go").read_text(
            encoding="utf-8"
        )
        queue = (ROOT / "internal/notifications/queue.go").read_text(encoding="utf-8")
        watcher = (ROOT / "internal/config/watcher.go").read_text(encoding="utf-8")
        backup_staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        backup_servers = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn(
            "func deadManPersistenceAlert(err error) (alerts.SystemAlertInput, func())",
            deadman,
        )
        self.assertIn("func (s *Store) AppendDiagnostic(event Event)", eventlog)
        self.assertIn(
            "func (nq *NotificationQueue) cancelOccurrenceNotificationsGuarded(",
            queue,
        )
        self.assertIn('normalizeEnvAuthPassword(envMap["PULSE_AUTH_PASS"])', watcher)
        self.assertIn("cw.waitForDuration(retryDelay)", watcher)
        self.assertIn("Poll failed", backup_staleness)
        self.assertIn("Resume monitoring", backup_servers)

        for phrase in (
            "Alert evaluation, lifecycle projection replay, alert persistence/policy/history, and alert event-log paths likewise release their shared locks before writing diagnostics (and raise dead-man persistence alerts before logging)",
            "notification queue, delivery-continuity, and webhook rate-limit/allowlist paths release their shared locks and per-alert delivery gates before logging.",
            "Config watcher `.env` reloads also hash plaintext `PULSE_AUTH_PASS` outside `config.Mu`, and API-token reloads release shared config and watcher locks during retry backoff while re-checking root-import state on each attempt.",
            "explicit PVE or PBS collection failures show **Poll failed** (`Poll failed · <age>` on Coverage and By-date rows and drawers, and `· Poll failed` on Backup health and Backup jobs headers) rather than quiet staleness",
            "an operator-suppressed PBS server shows **Alerts muted**, **Expected offline**, or **Retired** on its server header (with a direct **Resume monitoring** control for muted and expected-offline servers) without disabling polling or requiring connection recreation.",
        ):
            with self.subTest(sched_doc_phrase=phrase):
                self.assertIn(phrase, sched_doc)

    def test_collection_error_and_docker_registry_budget_docs_match_runtime(self) -> None:
        sched_doc = " ".join(SCHEDULER_DOC.read_text(encoding="utf-8").split())
        resource_staleness = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        registry_budget = (
            ROOT / "internal/dockeragent/registry_check_budget.go"
        ).read_text(encoding="utf-8")

        self.assertIn("Collection error", resource_staleness)
        self.assertIn("dockerRegistryCheckCycleBudget = 2 * time.Minute", registry_budget)
        self.assertIn("dockerRegistryCheckTimeout = 60 * time.Second", registry_budget)

        for phrase in (
            "Across Proxmox VE and vSphere workload tables, TrueNAS **Health Alerts**, and VMware/vSphere **Health Signals**, explicit provider poll failures show **Collection error** rather than quiet **Stale data**",
            "registry lookups share a two-minute per-cycle budget (at most 60 seconds per lookup), defer remaining lookups with an unknown update status, and fail an incomplete collection cycle rather than replacing the host's last complete container inventory with a truncated report.",
        ):
            with self.subTest(sched_doc_phrase=phrase):
                self.assertIn(phrase, sched_doc)

    def test_in_app_links_target_real_shipped_docs_and_headings(self) -> None:
        section = scheduler_section()
        links = re.findall(r"\[[^\]]+\]\(([^)]+)\)", section)
        self.assertGreaterEqual(len(links), 4)
        for target in links:
            self.assertFalse(target.startswith("http"), target)
            if target.startswith("#"):
                doc_path = SHIPPED_API_DOC
                fragment = target[1:]
            else:
                file_part, _, fragment = target.partition("#")
                doc_path = ROOT / "frontend-modern/public/docs" / file_part
            self.assertTrue(doc_path.is_file(), f"missing shipped doc for link {target}")
            if fragment and not fragment.startswith("-"):
                headings = re.findall(
                    r"^#{1,6}\s+(.+)$", doc_path.read_text(encoding="utf-8"), re.M
                )
                slugs = {heading_slug(h) for h in headings}
                self.assertIn(fragment, slugs, f"missing heading #{fragment} in {doc_path.name}")


if __name__ == "__main__":
    unittest.main()
