#!/usr/bin/env python3
"""Keep External watchdog Help aligned with AlertDeadManDestinationSection.tsx.

Static source/document checks only: no watchdog URL, network request, or live
alert operation is performed.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/AVAILABILITY.md"
MIRROR = ROOT / "frontend-modern/public/docs/AVAILABILITY.md"
COMPONENT = ROOT / "frontend-modern/src/features/alerts/AlertDeadManDestinationSection.tsx"


def plain(text: str) -> str:
    return " ".join(text.replace("**", "").replace("`", "").split())


class WatchdogHelpDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.doc = DOC.read_text(encoding="utf-8")
        self.guide = plain(self.doc)
        self.component = COMPONENT.read_text(encoding="utf-8")

    def test_shipped_guide_matches(self) -> None:
        self.assertEqual(DOC.read_bytes(), MIRROR.read_bytes())

    def test_watchdog_status_badges_match_runtime_presentation(self) -> None:
        for label in (
            "Heartbeat healthy",
            "No recent heartbeat",
            "Status read overdue",
            "Status unavailable",
            "Delivery failing",
            "Monitoring stalled",
            "Starting",
            "Not configured",
            "Configuration invalid",
            "Configuration unavailable",
        ):
            with self.subTest(label=label):
                self.assertIn(f"'{label}'", self.component)
                self.assertIn(label, self.guide)

    def test_watchdog_polling_and_interruption_details_match_component(self) -> None:
        self.assertIn("DEAD_MAN_STATUS_POLL_MS = 30_000", self.component)
        self.assertIn("DEAD_MAN_STATUS_READ_OVERDUE_MS = 2 * DEAD_MAN_STATUS_POLL_MS", self.component)
        self.assertIn("recommendedGraceSeconds", self.component)
        self.assertIn("Last interruption", self.component)
        self.assertIn("clean restart", self.component)
        self.assertIn("unexpected stop", self.component)
        self.assertIn("const watchdogTimeUtc = (timestamp: string) =>", self.component)
        self.assertIn("Stopped: ", self.component)
        self.assertIn("Last known progress: ", self.component)
        self.assertIn("Restarted: ", self.component)
        self.assertIn("function isWatchdogStatus(value: unknown): value is DeadManStatus {", self.component)
        self.assertIn("((value.state === 'healthy' || lastSuccessAt !== undefined) && !isTimestamp(lastSuccessAt))", self.component)

        for phrase in (
            "Alerts → Notifications → External watchdog",
            "3-minute grace period",
            "A live status read does not mean a heartbeat was sent",
            "two 30-second poll intervals (60 seconds)",
            "failed or returned an incomplete snapshot (including a healthy response without a recorded successful heartbeat)",
            "Use Refresh to retry",
            "last known snapshot rather than claiming recovery",
            "Last interruption",
            "clean restart",
            "unexpected stop",
            "shows the interruption window in UTC (Stopped for a clean restart or Last known progress for an unexpected stop, plus Restarted) regardless of browser time zone",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_claimed_poll_alert_keeps_stage_and_requires_a_fresh_scrape(self) -> None:
        guide = (ROOT / "docs/monitoring/PROMETHEUS_METRICS.md").read_text(
            encoding="utf-8"
        )
        alert = guide.split("**Claimed polls still waiting or running.**", 1)[1]
        alert = alert.split("**Circuit breaker open.**", 1)[0]
        query = alert.split("```promql\n", 1)[1].split("\n```", 1)[0]
        self.assertEqual(
            query.splitlines(),
            [
                '(pulse_scheduler_claimed_poll_overdue_seconds{job="pulse"} > 120)',
                'and on (job, instance) (up{job="pulse"} == 1)',
                'and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)',
            ],
        )
        self.assertIn("#-scheduler-health", alert)
        self.assertIn("before counting recovery", alert)

    def test_availability_lifecycle_truthfulness_matches_poller_source(self) -> None:
        poller = (ROOT / "internal/monitoring/availability_poller.go").read_text(encoding="utf-8")
        probe_agent = (ROOT / "internal/monitoring/availability_probe_agent.go").read_text(
            encoding="utf-8"
        )
        staleness = (ROOT / "internal/monitoring/staleness_tracker.go").read_text(encoding="utf-8")

        for token in (
            "availabilityRefreshMu",
            "currentLocalAvailabilityTarget",
            "pausedIDs",
            "context.Canceled",
        ):
            with self.subTest(poller_token=token):
                self.assertIn(token, poller)
        self.assertIn("Rejecting probe availability result for disabled target", probe_agent)
        self.assertIn("func (t *StalenessTracker) Remove(", staleness)

        for phrase in (
            "clears its scheduler health, retry, failure, dead-letter and staleness entries",
            "Local probes cancelled during a server reload or shutdown are discarded",
            "in-flight local or remote results for a check that was paused, deleted, edited or reassigned to remote-only locations are dropped",
            "clears its pre-pause observations and external-probe grace tracking without raising stale-probe errors while paused",
            "starts a fresh first-report grace window instead of immediately reporting an unavailable probe",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_watchdog_recovery_and_replacement_truthfulness_matches_deadman_source(self) -> None:
        deadman = (ROOT / "internal/monitoring/deadman.go").read_text(encoding="utf-8")
        for token in (
            "func (d *deadManRuntime) recordHealthyProgress(",
            "func (d *deadManRuntime) recordSignalFailure(",
            "func (d *deadManRuntime) notifyConfigChangedFor(",
            "d.status.LastSuccessAt = nil",
            "d.status.LastAttemptAt = nil",
            "if d.stopping || ctx.Err() != nil {",
        ):
            with self.subTest(deadman_token=token):
                self.assertIn(token, deadman)

        self.assertIn("Last success", self.component)
        self.assertNotIn("Last attempt", self.component)
        self.assertIn('json:"lastAttemptAt,omitempty"', deadman)
        for phrase in (
            "Monitoring stalled clears immediately and moves to Starting or Delivery failing if the recovery heartbeat fails to deliver",
            "Replacing, removing, or saving an invalid watchdog URL clears prior Last success and API lastAttemptAt timestamps",
            "clears prior delivery alerts on replacement",
            "re-saving the same configured URL preserves its Last success",
            "Concurrent shutdown or configuration replacement cancels superseded watchdog cycles",
            "cannot overwrite a clean shutdown record or the new destination's status",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, self.guide)

    def test_poll_planning_retirement_and_panic_logging_help_matches_runtime(self) -> None:
        alerting_path = ROOT / "docs/ALERTING.md"
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(alerting_path.read_bytes(), alerting_mirror.read_bytes())

        schedule_src = (ROOT / "internal/monitoring/monitor_polling_schedule.go").read_text(
            encoding="utf-8"
        )
        alert_sync_src = (ROOT / "internal/monitoring/monitor_alert_sync.go").read_text(
            encoding="utf-8"
        )
        progress_src = (ROOT / "internal/monitoring/poll_work_progress.go").read_text(
            encoding="utf-8"
        )
        workers_src = (ROOT / "internal/monitoring/poll_task_workers.go").read_text(
            encoding="utf-8"
        )

        for token in (
            "func (m *Monitor) planScheduledPolls(ctx context.Context, now time.Time)",
            "id := progress.beginPhase(pollWorkPlanning, startTime)",
            "defer progress.finishPhase(id)",
            "progress.startPostPlan(id, time.Now())",
            "m.taskQueue.upsertPlan(task, revision)",
            "m.state.UpdatePollStats(",
        ):
            with self.subTest(schedule_token=token):
                self.assertIn(token, schedule_src)

        # A live scheduled cycle must still project acknowledgements, but
        # must not take the explicit sync path that logs routine snapshots.
        self.assertRegex(
            schedule_src,
            r"if ctx\.Err\(\) == nil \{\s*m\.projectAlertState\(false\)\s*\}",
        )
        self.assertRegex(
            alert_sync_src,
            r"func \(m \*Monitor\) syncAlertsToState\(\) \{\s*m\.projectAlertState\(true\)\s*\}",
        )

        # The roster read uses the monitor context but can still return after
        # cancellation. Both planning paths must use the shared discard check
        # before building or publishing tasks.
        for call in (
            "m.planProviderPolls(ctx, now, providers, 0)",
            "m.planProviderPolls(ctx, now, []PollProvider{provider}, revision)",
        ):
            self.assertIn(call, schedule_src)
        self.assertRegex(
            schedule_src,
            r"descriptors := m\.describePollProviders\(ctx, providers\)\s*"
            r"(?://[^\n]*\n\s*)*if ctx\.Err\(\) != nil \{\s*return\s*\}",
        )

        for token in (
            '"pulse_scheduler_poll_planning_age_seconds"',
            '"pulse_scheduler_claimed_poll_overdue_seconds"',
            '"waiting_for_slot", "running"',
        ):
            with self.subTest(progress_token=token):
                self.assertIn(token, progress_src)

        for token in (
            "defer progress.finish(work)",
            'Msg("Recovered from panic in scheduled poll task")',
            "defer func() { m.taskQueue.completeClaim(task, next, reschedule) }()",
        ):
            with self.subTest(workers_token=token):
                self.assertIn(token, workers_src)
        self.assertLess(
            workers_src.index("defer progress.finish(work)"),
            workers_src.index('Msg("Recovered from panic in scheduled poll task")'),
        )
        self.assertLess(
            workers_src.index('Msg("Recovered from panic in scheduled poll task")'),
            workers_src.index(
                "defer func() { m.taskQueue.completeClaim(task, next, reschedule) }()"
            ),
        )

        docs_checks = (
            (
                "docs/ALERTING.md",
                (
                    'stage="running"',
                    "panic recovery logging after releasing its queue claim",
                    "Unfinished poll planning:",
                    "pulse_scheduler_poll_planning_age_seconds",
                    "reading provider rosters, building the plan, or queuing tasks",
                    "When a monitor is retired during a planning pass, Pulse abandons the returned plan once cancellation is observed instead of queuing tasks or running post-plan statistics and alert reconciliation",
                    "keeping any still-running roster read visible in pulse_scheduler_poll_planning_age_seconds until it returns",
                ),
            ),
            (
                "docs/monitoring/PROMETHEUS_METRICS.md",
                (
                    "stays visible in this stage while occupied in panic recovery logging even after releasing its queue claim",
                    "When a monitor is retired while a planning pass is reading rosters, Pulse abandons the returned plan once cancellation is observed instead of queuing tasks or running post-plan statistics and alert reconciliation",
                    "keeping the still-running pass visible in pulse_scheduler_poll_planning_age_seconds until it returns",
                ),
            ),
            (
                "docs/api/SCHEDULER_HEALTH.md",
                (
                    'releases its queue claim during panic recovery logging stays visible under stage="running" until logging finishes',
                    "When a monitor is retired during poll planning, Pulse abandons the returned plan once cancellation is observed instead of queuing tasks or running post-plan statistics and alert reconciliation",
                    "keeping any still-running roster read visible in pulse_scheduler_poll_planning_age_seconds until it returns",
                    "For Availability checks, Scheduler Health describes every enabled check from one catalog snapshot, including remote-only checks run by external agents, without reloading the catalog to look up local-only tasks",
                    "Once cancellation is observed, the retired planner also stops starting further provider roster or cadence reads between providers without pretending to cancel a callback already in flight",
                ),
            ),
        )
        for rel_path, phrases in docs_checks:
            text = plain((ROOT / rel_path).read_text(encoding="utf-8"))
            for phrase in phrases:
                with self.subTest(doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, text)

        avail_poller = (ROOT / "internal/monitoring/availability_poller.go").read_text(encoding="utf-8")
        poll_providers = (ROOT / "internal/monitoring/poll_providers.go").read_text(encoding="utf-8")
        task_queue_src = (ROOT / "internal/monitoring/task_queue.go").read_text(encoding="utf-8")
        self.assertIn("func (availabilityPollProvider) describesCompleteHealthRoster() {}", avail_poller)
        self.assertIn("type completeInstanceInfoPollProvider interface {", poll_providers)
        self.assertIn("func (m *Monitor) describeInstancesForScheduler(ctx context.Context) []InstanceDescriptor {", schedule_src)

        for token in (
            "func (l *pollTaskWorkerLimiter) acquireClaim(",
            "if !limiter.acquireClaim(ctx, m.taskQueue, task) {",
            "retired := q.watchClaimRetirement(task)",
            "if ctx.Err() != nil || !q.canStartClaim(task) {",
            "if ctx.Err() != nil || !m.taskQueue.canStartClaim(task) {",
        ):
            with self.subTest(retired_claim_worker_token=token):
                self.assertIn(token, workers_src)

        for token in (
            "func (q *TaskQueue) watchClaimRetirement(",
            "func (q *TaskQueue) canStartClaim(",
            "entry.claimRetired = true",
            "close(entry.retirement)",
        ):
            with self.subTest(retired_claim_queue_token=token):
                self.assertIn(token, task_queue_src)

        retired_claim_docs_checks = (
            (
                "docs/ALERTING.md",
                (
                    'Under POLL_TASK_WORKERS, a confirmed removal releases a claim still waiting under stage="waiting_for_slot" without starting provider setup or changing the worker limit so another due target can run',
                    'preserving any explicit replacement\'s due time while already-admitted stage="running" polls keep their claim until they return',
                    "Both default per-monitor workers and the process dispatcher also check claim retirement again at the execution boundary before provider setup, so a target removed or replaced after dequeue or slot admission skips starting an obsolete poll while keeping any saved replacement's own due time",
                ),
            ),
            (
                "docs/monitoring/PROMETHEUS_METRICS.md",
                (
                    "If the connection or check is removed while its claim is still waiting for a slot, the dispatcher releases the retired claim without starting provider setup or changing the POLL_TASK_WORKERS limit and moves on to another due target",
                    "An explicit replacement keeps its own due time, while a poll already admitted to running keeps its claim until it returns",
                    "Both local per-monitor workers and the process dispatcher also re-check claim retirement at the execution boundary before provider setup, so a target removed or replaced after dequeue or slot admission skips starting an obsolete poll while keeping the replacement's own schedule",
                    "When an already-admitted running poll returns after its monitor context or queue claim was retired, the worker releases its slot without starting another provider cadence read to plan a successor while keeping any explicit replacement's schedule intact",
                ),
            ),
            (
                "docs/api/SCHEDULER_HEALTH.md",
                (
                    'Under POLL_TASK_WORKERS, a confirmed removal also retires a claim still waiting for a process worker slot (stage="waiting_for_slot"): the dispatcher releases that claim without starting provider setup or changing the concurrency cap and moves on to another due target',
                    'preserving any explicit replacement\'s due time while an already-admitted stage="running" poll keeps its claim until it returns',
                    "Both local per-monitor workers and the process dispatcher also check claim retirement at the execution boundary before provider setup, so retirement after dequeue or slot admission skips starting an obsolete poll while keeping the replacement's own due time",
                    'When an already-admitted stage="running" poll returns after its monitor context or queue claim was retired, the worker releases its process-wide slot without starting another provider cadence read to plan a successor while still preserving any explicit replacement\'s due time',
                    "Proxmox offline-grace logging, monitoring cache expiry logging, and History expiry logging release their shared locks before writing diagnostics, and opportunistic removed-agent tombstone expiry defers cleanup when another host report or lifecycle operation already holds the lock, so a blocked log sink or busy sweep does not stall peer polling, host reports, or History reads and writes",
                ),
            ),
            (
                "docs/monitoring/ADAPTIVE_POLLING.md",
                (
                    "Both local per-monitor workers and the process dispatcher also re-check claim retirement at the execution boundary before provider setup, so a target removed or replaced after dequeue or slot admission skips starting an obsolete poll and preserves the replacement's own due time",
                ),
            ),
            (
                "docs/operations/ADAPTIVE_POLLING_ROLLOUT.md",
                (
                    "Both local per-monitor workers and the process dispatcher also check claim retirement at the execution boundary before provider setup, skipping obsolete polls retired after dequeue or slot admission while preserving any explicit replacement's due time",
                ),
            ),
            (
                "docs/API.md",
                (
                    "Both local per-monitor workers and the process dispatcher also re-check claim retirement at the execution boundary before provider setup, so a target removed or replaced after dequeue or slot admission skips starting an obsolete poll while preserving any explicit replacement's own due time",
                ),
            ),
        )
        for rel_path, phrases in retired_claim_docs_checks:
            text = plain((ROOT / rel_path).read_text(encoding="utf-8"))
            for phrase in phrases:
                with self.subTest(retired_claim_doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, text)

        # Verify retired-poll post-execution slot release (#5399) and
        # lock-free logging / non-blocking tombstone expiry (#5382, #5394, #5403).
        self.assertRegex(
            workers_src,
            r"m\.executeScheduledTask\(ctx, task\)\s*"
            r"(?://[^\n]*\n\s*)*if ctx\.Err\(\) != nil \|\| !m\.taskQueue\.canStartClaim\(task\) \{\s*return\s*\}\s*"
            r"next, reschedule = m\.nextScheduledPoll\(task\)",
        )
        node_helpers_src = (
            ROOT / "internal/monitoring/monitor_polling_node_helpers.go"
        ).read_text(encoding="utf-8")
        agents_src = (ROOT / "internal/monitoring/monitor_agents.go").read_text(encoding="utf-8")
        history_src = (ROOT / "internal/monitoring/metrics_history.go").read_text(encoding="utf-8")
        self.assertLess(
            node_helpers_src.index("m.mu.RUnlock()"),
            node_helpers_src.index("Node offline but within grace period - preserving online status"),
        )
        self.assertIn("if !m.hostAgentLifecycleMu.TryLock() {", agents_src)
        self.assertLess(
            history_src.index("mh.mu.Unlock()\n\tlog.Debug()"),
            history_src.index('Msg("Cleaned up stale metrics history entries")'),
        )
        pbs_pmg_src = (
            ROOT / "internal/monitoring/monitor_pbs_pmg.go"
        ).read_text(encoding="utf-8")
        pbs_poll_fn = pbs_pmg_src.split(
            "func (m *Monitor) pollPBSInstance(", 1
        )[1].split("\nfunc ", 1)[0]
        self.assertLess(
            pbs_poll_fn.index("config.Mu.RUnlock()"),
            pbs_poll_fn.index('Msg("Found PBS instance config")'),
        )
        scheduler_doc = plain(
            (ROOT / "docs/api/SCHEDULER_HEALTH.md").read_text(encoding="utf-8")
        )
        self.assertIn(
            "PBS poll setup also releases the shared config read lock before logging the copied instance scope, so a stalled log sink does not block configuration writers or queue unrelated configuration readers",
            scheduler_doc,
        )

        # Verify detached Availability planning-age visibility through panic recovery (#5733, #5774).
        avail_plan_fn = schedule_src.split(
            "func (m *Monitor) startAvailabilityPollPlan(", 1
        )[1].split("\nfunc ", 1)[0]
        self.assertIn("!q.availabilityPlanSlot.TryLock()", avail_plan_fn)
        self.assertIn("id := progress.beginPhase(pollWorkAvailabilityPlanning, time.Now())", avail_plan_fn)
        self.assertIn("defer progress.finishPhase(id)", avail_plan_fn)
        self.assertIn('defer recoverFromPanic("availabilityPollPlan")', avail_plan_fn)
        self.assertLess(
            avail_plan_fn.index("defer progress.finishPhase(id)"),
            avail_plan_fn.index('defer recoverFromPanic("availabilityPollPlan")'),
        )
        avail_plan_docs = (
            (
                "docs/monitoring/PROMETHEUS_METRICS.md",
                (
                    "Availability check planning runs in its own single-slot detached pass, so a slow Availability catalog read or blocked synchronous panic recovery log write also keeps pulse_scheduler_poll_planning_age_seconds rising until that pass returns and releases its slot, even while ordinary provider poll cycles continue advancing",
                    "Use the phase gauges to separate the two plans, then compare pulse_monitor_poll_total and pulse_monitor_poll_staleness_seconds by instance_type to see what is still returning results",
                ),
            ),
            (
                "docs/monitoring/ADAPTIVE_POLLING.md",
                (
                    "Availability check planning runs in its own single-slot detached pass, so a slow Availability catalog read or blocked synchronous panic recovery log write also stays visible in pulse_scheduler_poll_planning_age_seconds until that pass returns and releases its slot, even while ordinary provider poll cycles continue advancing",
                ),
            ),
            (
                "docs/ALERTING.md",
                (
                    "Availability check planning runs in its own single-slot detached pass, so a blocked Availability catalog read or synchronous panic recovery log write also keeps pulse_scheduler_poll_planning_age_seconds rising until that pass returns and releases its slot, even while ordinary provider poll cycles continue advancing",
                ),
            ),
            (
                "frontend-modern/public/docs/ALERTING.md",
                (
                    "Availability check planning runs in its own single-slot detached pass, so a blocked Availability catalog read or synchronous panic recovery log write also keeps pulse_scheduler_poll_planning_age_seconds rising until that pass returns and releases its slot, even while ordinary provider poll cycles continue advancing",
                ),
            ),
            (
                "docs/api/SCHEDULER_HEALTH.md",
                (
                    "Availability check planning runs in its own single-slot detached pass, so a blocked Availability catalog read or synchronous panic recovery log write also stays visible in pulse_scheduler_poll_planning_age_seconds until that pass returns and releases its slot, even while ordinary provider poll cycles continue advancing",
                ),
            ),
        )
        for rel_path, phrases in avail_plan_docs:
            text = plain((ROOT / rel_path).read_text(encoding="utf-8"))
            for phrase in phrases:
                with self.subTest(avail_plan_doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, text)

    def test_deadman_api_docs_cover_agent_report_intake_stall(self) -> None:
        api_doc = ROOT / "docs/API.md"
        api_mirror = ROOT / "frontend-modern/public/docs/API.md"
        self.assertEqual(api_doc.read_bytes(), api_mirror.read_bytes())

        alerting_doc = ROOT / "docs/ALERTING.md"
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(alerting_doc.read_bytes(), alerting_mirror.read_bytes())

        intake_src = (
            ROOT / "internal/monitoring/agent_report_apply_progress.go"
        ).read_text(encoding="utf-8")
        for token in (
            "const agentReportApplyStallAfter = 3 * time.Minute",
            "func (p *agentReportApplyProgress) stall(",
            "!p.returnedAt.Before(newestWedged) && now.Sub(p.returnedAt) < after",
        ):
            with self.subTest(intake_token=token):
                self.assertIn(token, intake_src)

        api_text = plain(api_doc.read_text(encoding="utf-8"))
        for phrase in (
            "GET /api/alerts/deadman/status",
            "last poll or agent-intake progress while stalled",
            "monitor_stalled also triggers (and Pulse sends /fail) when a Host, Docker, or Kubernetes agent report apply has been running for three minutes with no other apply completing within the last three minutes since it started (an older sibling completion expires after three minutes so it cannot hide a still-wedged apply indefinitely, while an idle intake with no applies in flight is never stalled)",
            "one stuck agent does not trip it if other agent reports keep completing",
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, api_text)

        alerting_text = plain(alerting_doc.read_text(encoding="utf-8"))
        for phrase in (
            "when an agent report has been processing for three minutes and no other agent report has been applied within the last three minutes since it started",
            "an older sibling completion expires after three minutes and does not hide a still-wedged report indefinitely (with no applies in flight, an idle agent intake is never stalled)",
        ):
            with self.subTest(alerting_phrase=phrase):
                self.assertIn(phrase, alerting_text)

    def test_breaker_deferral_watchdog_and_poll_phase_help_match_runtime(self) -> None:
        task_queue_src = (ROOT / "internal/monitoring/task_queue.go").read_text(encoding="utf-8")
        workers_src = (ROOT / "internal/monitoring/poll_task_workers.go").read_text(encoding="utf-8")
        progress_src = (ROOT / "internal/monitoring/poll_work_progress.go").read_text(encoding="utf-8")

        self.assertIn("pollDeferredByBreaker", task_queue_src)
        self.assertIn(
            "reschedule != pollNotStarted && reschedule != pollDeferredByBreaker",
            task_queue_src,
        )
        self.assertIn("next, reschedule = task, pollDeferredByBreaker", workers_src)

        for token in (
            '"pulse_scheduler_poll_phase_age_seconds"',
            '"pulse_scheduler_poll_phase_active"',
            '"planning"',
            '"post_plan"',
            '"availability_planning"',
        ):
            with self.subTest(phase_token=token):
                self.assertIn(token, progress_src)

        breaker_docs = (
            (
                "docs/ALERTING.md",
                (
                    "A scheduled poll deferred before execution to wait for a circuit-breaker retry deadline keeps its protected retry slot without counting as a returned poll, so breaker deferrals do not hide a polling stall from the watchdog or its standing stall alert",
                    "A later admitted poll that runs and returns still counts",
                ),
            ),
            (
                "frontend-modern/public/docs/ALERTING.md",
                (
                    "A scheduled poll deferred before execution to wait for a circuit-breaker retry deadline keeps its protected retry slot without counting as a returned poll, so breaker deferrals do not hide a polling stall from the watchdog or its standing stall alert",
                ),
            ),
            (
                "docs/API.md",
                (
                    "A scheduled poll deferred before execution by a circuit breaker's retry deadline keeps its protected retry slot without counting as poll progress toward clearing or preventing monitor_stalled, while a later admitted poll that runs and returns still counts",
                ),
            ),
            (
                "frontend-modern/public/docs/API.md",
                (
                    "A scheduled poll deferred before execution by a circuit breaker's retry deadline keeps its protected retry slot without counting as poll progress toward clearing or preventing monitor_stalled, while a later admitted poll that runs and returns still counts",
                ),
            ),
        )
        for rel_path, phrases in breaker_docs:
            text = plain((ROOT / rel_path).read_text(encoding="utf-8"))
            for phrase in phrases:
                with self.subTest(breaker_doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, text)

        phase_docs = (
            (
                "docs/ALERTING.md",
                (
                    'Use pulse_scheduler_poll_phase_age_seconds and pulse_scheduler_poll_phase_active (phase="planning", "post_plan", "availability_planning") on current builds to separate occupied ordinary poll cycle slots from a detached Availability plan',
                ),
            ),
            (
                "frontend-modern/public/docs/ALERTING.md",
                (
                    'Use pulse_scheduler_poll_phase_age_seconds and pulse_scheduler_poll_phase_active (phase="planning", "post_plan", "availability_planning") on current builds to separate occupied ordinary poll cycle slots from a detached Availability plan',
                ),
            ),
            (
                "docs/API.md",
                (
                    "pulse_scheduler_poll_phase_age_seconds and pulse_scheduler_poll_phase_active (planning, post_plan, availability_planning) to separate occupied ordinary poll cycle slots from a detached Availability plan",
                ),
            ),
            (
                "frontend-modern/public/docs/API.md",
                (
                    "pulse_scheduler_poll_phase_age_seconds and pulse_scheduler_poll_phase_active (planning, post_plan, availability_planning) to separate occupied ordinary poll cycle slots from a detached Availability plan",
                ),
            ),
            (
                "docs/api/SCHEDULER_HEALTH.md",
                (
                    "On current builds, check pulse_scheduler_poll_phase_age_seconds and pulse_scheduler_poll_phase_active (planning, post_plan, availability_planning) to separate occupied ordinary poll cycle slots from a detached Availability plan",
                ),
            ),
            (
                "docs/monitoring/ADAPTIVE_POLLING.md",
                (
                    "pulse_scheduler_poll_phase_age_seconds",
                    "pulse_scheduler_poll_phase_active",
                    "Use pulse_scheduler_poll_phase_age_seconds and pulse_scheduler_poll_phase_active to separate occupied ordinary poll cycle slots (planning and post_plan) from a detached availability_planning pass",
                ),
            ),
        )
        for rel_path, phrases in phase_docs:
            text = plain((ROOT / rel_path).read_text(encoding="utf-8"))
            for phrase in phrases:
                with self.subTest(phase_doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, text)

    def test_dispatch_stall_and_per_attempt_freshness_help_match_runtime(self) -> None:
        trust_doc = ROOT / "docs/OPERATIONAL_TRUST.md"
        trust_mirror = ROOT / "frontend-modern/public/docs/OPERATIONAL_TRUST.md"
        self.assertEqual(trust_doc.read_bytes(), trust_mirror.read_bytes())

        claim_src = (
            ROOT / "internal/monitoring/task_queue_claim_progress.go"
        ).read_text(encoding="utf-8")
        deadman_src = (ROOT / "internal/monitoring/deadman.go").read_text(
            encoding="utf-8"
        )
        for token in (
            "func (q *TaskQueue) pollDispatchStall(",
            "func (p *pollClaimProgress) dispatchIdleSince(",
            "func (p *pollClaimProgress) noteDispatchHead(",
        ):
            with self.subTest(claim_token=token):
                self.assertIn(token, claim_src)
        for token in (
            "func (d *deadManRuntime) sendCurrentSignal(",
            "fresh, err = d.sendCurrentSignal(ctx, endpoint, monitorProgress, checkpoint)",
        ):
            with self.subTest(deadman_token=token):
                self.assertIn(token, deadman_src)

        for rel_path, phrases in (
            (
                "docs/AVAILABILITY.md",
                (
                    "Seven safeguards prevent stale or skipped work from masking a stall",
                    "When due scheduled polls sit unclaimed past the poll stall budget without a worker dequeueing or returning work, Pulse withholds a healthy heartbeat and sends /fail.",
                    "ages from the continuous due backlog rather than the heap head",
                    "an empty or future-only queue resets the timer and stays healthy.",
                    "Pulse re-reads monitoring progress before every watchdog HTTP attempt, including retries after a transient delivery failure, so an expired healthy sample cannot renew the external heartbeat and a recovered monitor stops sending /fail.",
                ),
            ),
            (
                "docs/OPERATIONAL_TRUST.md",
                (
                    "Dispatch stalls and per-attempt freshness:",
                    "when due scheduled polls sit unclaimed past the poll stall budget without a worker dequeueing or returning work, Pulse withholds a healthy heartbeat and sends /fail",
                    "aged from the continuous due backlog rather than the heap head, while an empty or future-only queue stays healthy",
                    "Pulse also re-reads monitoring progress before every watchdog HTTP attempt, including retries after a transient delivery failure, so an expired healthy sample never renews the external heartbeat and a recovered monitor stops sending /fail.",
                    "completed deliveries show a Sent badge, non-retryable failure causes are tagged Not retried with a shared explanation rather than queued for retry, and locally rate-limited email deliveries are deferred until the one-minute rate window resets rather than dead-lettered immediately",
                ),
            ),
        ):
            text = plain((ROOT / rel_path).read_text(encoding="utf-8"))
            for phrase in phrases:
                with self.subTest(doc=rel_path, phrase=phrase):
                    self.assertIn(phrase, text)

    def test_operational_trust_aligns_collection_errors_superseded_tokens_and_smtp_rate_limit(
        self,
    ) -> None:
        trust_doc = ROOT / "docs/OPERATIONAL_TRUST.md"
        trust_mirror = ROOT / "frontend-modern/public/docs/OPERATIONAL_TRUST.md"
        self.assertEqual(trust_doc.read_bytes(), trust_mirror.read_bytes())

        token_binding_src = (
            ROOT / "internal/api/agent_exec_token_binding.go"
        ).read_text(encoding="utf-8")
        email_src = (
            ROOT / "internal/notifications/email_enhanced.go"
        ).read_text(encoding="utf-8")
        for token in ("bound_by_token_ids", "bound_by_token_names"):
            with self.subTest(binding_token=token):
                self.assertIn(token, token_binding_src)
        self.assertIn("FailfWithClassAndRetryAfter(NotificationFailureRateLimited", email_src)

        trust_text = plain(trust_doc.read_text(encoding="utf-8"))
        for phrase in (
            "bound_by_token_ids, bound_by_token_names",
            "revoke the superseded token in Settings → Security → API Access so the running agent is admitted on its next reconnect without reinstalling again",
            "Distinguish explicit Collection error or Poll failed cues",
            "TrueNAS Health Alerts, VMware/vSphere Health Signals, Infrastructure Map, /portal, and Workload rows, headers, and drawers when collection fails",
            "deriving its last-reading age from its own provider's lastSeen rather than borrowing an unrelated impaired source's staleness age",
            "locally rate-limited email deliveries are deferred until the one-minute rate window resets rather than dead-lettered immediately",
        ):
            with self.subTest(trust_phrase=phrase):
                self.assertIn(phrase, trust_text)

    def test_alerting_watchdog_clock_and_import_outbound_policy_match_runtime(self) -> None:
        alerting_doc = ROOT / "docs/ALERTING.md"
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(alerting_doc.read_bytes(), alerting_mirror.read_bytes())

        deadman_ui = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeadManDestinationSection.tsx"
        ).read_text(encoding="utf-8")
        for token in (
            "now() - getServerClockOffsetMs()",
            "DEAD_MAN_STATUS_READ_OVERDUE_MS",
            "Status read overdue",
            "No recent heartbeat",
        ):
            with self.subTest(deadman_ui_token=token):
                self.assertIn(token, deadman_ui)

        import_limits = (
            ROOT / "internal/api/configapi/config_import_tenant_limits.go"
        ).read_text(encoding="utf-8")
        self.assertIn(
            'checkTenantImportDestination(ctx, "External watchdog", archive.DeadMan.PingURL)',
            import_limits,
        )

        alerting_text = plain(alerting_doc.read_text(encoding="utf-8"))
        for phrase in (
            "Resource maintenance-window defaults under Operator overrides, optimistic acknowledgement timestamps, and External watchdog heartbeat freshness (No recent heartbeat) also use server wall time",
            "cannot pre-fill an already-expired maintenance window",
            "External watchdog status-read age (Status read overdue) measures elapsed time on the local clock so a skewed browser clock neither locks a healthy watchdog on Status read overdue nor hides a genuinely stalled status read",
            "Importing a configuration backup (POST /api/config/import) with an excluded External watchdog ping URL is refused the same way with HTTP 403 (Backup not imported.) before anything is staged",
        ):
            with self.subTest(alerting_phrase=phrase):
                self.assertIn(phrase, alerting_text)

    def test_system_alert_labels_and_recovery_links_match_frontend(self) -> None:
        metrics_doc = ROOT / "docs/METRICS_HISTORY.md"
        metrics_mirror = ROOT / "frontend-modern/public/docs/METRICS_HISTORY.md"
        self.assertEqual(metrics_doc.read_bytes(), metrics_mirror.read_bytes())

        helpers_src = (
            ROOT / "frontend-modern/src/features/alerts/helpers.ts"
        ).read_text(encoding="utf-8")
        card_src = (
            ROOT / "frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx"
        ).read_text(encoding="utf-8")

        for alert_type, label in (
            ("deadman-monitoring-stalled", "Monitoring stalled"),
            ("deadman-delivery", "Watchdog Delivery"),
            ("deadman-interruption", "Monitoring Interruption"),
            ("deadman-state", "Watchdog State"),
            ("metrics-persistence", "Metrics Persistence"),
            ("external-probe-unavailable", "Availability Check"),
        ):
            with self.subTest(alert_type=alert_type):
                self.assertIn(f"case '{alert_type}':", helpers_src)
                self.assertIn(f"return '{label}';", helpers_src)

        self.assertIn('id="external-watchdog"', self.component)
        for token in (
            "EXTERNAL_WATCHDOG_URL = '/alerts/notifications#external-watchdog'",
            "Check monitoring progress",
            "Open external watchdog",
            "check monitoring recovery steps",
            "Check metrics storage health",
        ):
            with self.subTest(card_token=token):
                self.assertIn(token, card_src)

        for phrase in (
            "Monitoring stalled (deadman-monitoring-stalled)",
            "Watchdog Delivery (deadman-delivery)",
            "Monitoring Interruption (deadman-interruption)",
            "Watchdog State (deadman-state)",
            "Availability Check (external-probe-unavailable)",
            "Check monitoring progress",
            "Open external watchdog (/alerts/notifications#external-watchdog)",
            "check monitoring recovery steps",
            "recoverable in-app metrics-persistence warning alert (displayed as Metrics Persistence",
            "Check metrics storage health",
        ):
            with self.subTest(availability_phrase=phrase):
                self.assertIn(phrase, self.guide)

        metrics_text = plain(metrics_doc.read_text(encoding="utf-8"))
        for phrase in (
            "displayed as Metrics Persistence in Alerts → Overview, History, and Delivery Log",
            "Check metrics storage health",
        ):
            with self.subTest(metrics_phrase=phrase):
                self.assertIn(phrase, metrics_text)

    def test_monitoring_stalled_links_to_health_and_troubleshooting_guides(self) -> None:
        self.assertIn("[System Health](API.md#system-health)", self.doc)
        self.assertIn(
            "[stalled-dashboard troubleshooting](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled)",
            self.doc,
        )
        self.assertIn("preserve the diagnostic evidence", self.guide)
        self.assertIn("before restarting Pulse", self.guide)


if __name__ == "__main__":
    unittest.main()
