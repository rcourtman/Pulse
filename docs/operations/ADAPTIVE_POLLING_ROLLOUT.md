# 🚀 Adaptive Polling Rollout

Adaptive polling is disabled by default. Change it during a maintenance window,
not as an unmeasured remedy for high CPU, excessive writes or a stalled backup.
A Pulse restart interrupts monitoring and notifications until it is running again.

## 📋 Pre-Flight

1. Record the running version, fleet size, current polling settings and whether
   Pulse dashboards are open. Save the existing environment overrides and
   `adaptivePollingEnabled` value so rollback restores the same configuration.
2. Take a [scheduler health snapshot](../api/SCHEDULER_HEALTH.md#-common-queries-jq)
   in the workspace you intend to check.
   Use a signed-in browser or the private header-file recipe there. Keep the
   response local: instance names, addresses and error text can be sensitive.
3. Before changing settings, [compare two snapshots](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
   from that workspace over its normal polling cadence. Record which expected
   connections produce a new success and which still have errors or missing
   readings. One snapshot gives you a timestamp, not evidence that it advances.
   If readings are already stalled, diagnose that first rather than using
   a timing change as the test.

## 🟢 Enable

There is no dedicated UI toggle. Choose one configuration source:

- **Managed environment**: Set `ADAPTIVE_POLLING_ENABLED=true` in the existing
  service, Compose or Kubernetes deployment configuration, then restart or
  redeploy Pulse using that deployment's normal procedure.
- **Persistent settings**: In the instance's actual data directory, edit only
  `adaptivePollingEnabled` in `system.json`, preserving its other settings,
  ownership and permissions, then restart Pulse. Back up the original privately
  first; this file can contain secrets. Do not replace it through a shared
  `/tmp/system.json` or replace the whole document with a single property.

An explicit environment value overrides `system.json`. Do not change both
sources at once or assume a file edit took effect while an override remains.
See [configuration](../monitoring/ADAPTIVE_POLLING.md#-configuration) for intervals.
After restart, the health response's `enabled` field confirms the effective
adaptive timing flag, not whether polls are running or successful. Fixed-interval
polls can still run when the flag is false.

## 🔍 Monitor (First 15m)

For a responsive install, take another snapshot after about 1, 5 and 15 minutes;
run the local jq queries against each saved file, not a separate HTTP request per
query. Stop collection if the system becomes unresponsive. Do not add an
unbounded `watch` loop, enable Debug or expose a metrics port for this check.

[Compare per-connection poll results](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
within the new run. The restart can reset the recorded results and counters.
Use the pre-change baseline to identify which connections and readings to
expect, not as the first capture of the new run. Check breaker state and
allow for the configured intervals and retry delays. On current builds a later
scheduled success clears the
[dead-letter entry](../monitoring/ADAPTIVE_POLLING.md#read-the-dead-letter-entry-alongside-poll-results)
(even when a partial read leaves a `partial` error), while older builds can
still retain it after recovery.
Confirm that the last-success times advance and the expected dashboard data
refreshes. A new success with a partial error is not a complete read.

A snapshot's `updatedAt` is its collection time, not a successful provider
poll. A small or empty queue can leave out an unfinished planning pass
(`pulse_scheduler_poll_planning_age_seconds`) or overdue work a worker has
already taken (`pulse_scheduler_claimed_poll_overdue_seconds`, including while
occupied in panic recovery logging). Pair those with
`pulse_scheduler_due_poll_dispatch_idle_seconds` (to tell a late backlog that
workers are still serving from a due queue with no recent dequeue or claim
return), `pulse_scheduler_poll_phase_age_seconds` and
`pulse_scheduler_poll_phase_active` (`planning`, `post_plan`,
`availability_planning`) to separate occupied ordinary poll cycle slots from a
detached Availability pass, `pulse_scheduler_availability_roster_reads_total`
(`result="error"`, `"empty"`, or `"targets"`, process-wide without workspace or
target labels) to distinguish a failed Availability catalog read from an empty
local roster when local Availability readings stop while the phase gauge
returns to zero (a read does not prove a task was queued or a check ran), and
`pulse_scheduler_claimed_poll_count` (`stage`, `budget`) to separate a single
late poll from exhausted worker slots. If an active task queue or dead-letter
queue is busy during a scrape, Pulse omits the queue-depth, due-soon,
queued-overdue, or dead-letter depth gauges rather than blocking the scrape or
reporting partial totals: treat an absent sample as unobserved rather than zero,
check the next fresh scrape, and use `pulse_scheduler_due_poll_dispatch_idle_seconds`
and the claimed-poll gauges to see whether work is still moving.
Under `POLL_TASK_WORKERS`, removing a target releases a claim still waiting for
a worker slot without starting provider setup so other due targets are not held
behind it, while an already-admitted poll still finishes before releasing its
claim. Both local per-monitor workers and the process dispatcher also check
claim retirement at the execution boundary before provider setup, skipping
obsolete polls retired after dequeue or slot admission while preserving any
explicit replacement's due time. When an already-admitted poll returns after its
monitor context or claim was retired, the worker releases the slot without
reading provider cadence to plan a successor, while keeping any explicit
replacement schedule intact.
See [where a poll stopped progressing](../monitoring/ADAPTIVE_POLLING.md#check-where-a-poll-stopped-progressing)
before interpreting a flat result or changing the cadence again. An open
breaker is a backoff state, not proof of a new regression.

If using an already configured Prometheus scrape, compare queue, in-flight, and
error metrics and the [age of the last recorded success](../monitoring/PROMETHEUS_METRICS.md#check-whether-polling-is-still-running).
Treat these as supporting signals. Two workspaces on the same Pulse server
can share a poll series when their connections have the same type and name.
Check each affected workspace's own Scheduler Health results rather than
count a fresh shared series as a successful rollout. A quiet error counter
can still mean no poll finished: on current builds
`pulse_monitor_poll_staleness_seconds` keeps rising during a stall (`-1`
after a failure before the first success, and absent before any recorded
result), whereas an older exporter that updates it only when a result is
recorded can leave the gauge flat at zero. Both
`pulse_monitor_poll_staleness_seconds` and
`pulse_monitor_poll_last_success_timestamp` also stay readable while result
bookkeeping is busy, so a recorded success keeps aging without substituting a
fresh value or dropping a recorded series. On current builds,
`pulse_monitor_poll_inflight` (`instance_type`) also keeps `pbs` and `pmg`
polls visible until scheduler accounting, freshness accounting, and PBS
publication return, so a contended finalizer is not reported idle, and counts
non-empty executing `truenas` and `vmware` passes through inventory publication
(including TrueNAS recovery ingestion and org-level cache rebuild, without
subtracting canceled work until it returns) so a stalled platform refresh does
not appear idle. TrueNAS successful scheduled reads also wait to update
`pulse_monitor_poll_total`, `pulse_monitor_poll_last_success_timestamp`, and
`pulse_monitor_poll_staleness_seconds` until the matching provider's inventory
batch reaches the org cache (dropping reads whose provider was replaced before
publication while keeping the original read timestamp and duration). For
vSphere, pair `pulse_monitor_vmware_poll_results_total` (`result="published"`,
`"timeout"`, or `"error"`, process-wide without connection or workspace labels)
with `pulse_monitor_poll_inflight{instance_type="vmware"}`: `published` counts
accepted cache publications even when optional reads are missing, `timeout`
covers poll deadlines and transport timeouts, `error` covers other recorded
failures, manual tests and canceled or replaced passes do not count, and
per-vCenter freshness still requires checking each connection separately. For
Proxmox Mail Gateway (`instance_type="pmg"`) and Proxmox Backup Server
(`instance_type="pbs"`), `pulse_monitor_poll_total{result="partial"}` counts a
reachable poll that hit downstream read failures (for `pbs`, in node metrics,
datastore discovery or status, namespace discovery, or enabled job health
collection, not readable empty datastore lists, missing optional readings, or
cleanly reported failed jobs): it advances
`pulse_monitor_poll_last_success_timestamp` and
`pulse_monitor_poll_staleness_seconds` without counting as `success` or
`error` or incrementing `pulse_monitor_poll_errors_total`, so check Scheduler
Health for a `lastError` with category `partial` alongside `lastSuccess`.
For PBS, [check the affected reading](../api/SCHEDULER_HEALTH.md#pbs-reachability-is-not-complete-collection)
before treating newer contact as restored data. Count `success` and `partial` together
for reachability (for `pbs`, neither measures background backup snapshot scans
or whether a backup job passed), and do not treat an absent `partial` series
on an older exporter as recovery evidence. In
`pulse_monitor_poll_errors_total`, `error_type="timeout"` covers both poll
context deadlines and typed socket or DNS transport timeouts even when wrapped
as connection or API errors, while `error_type="canceled"` stays reserved for
explicit shutdown or replacement cancellations (such as the rollout restart
itself). Missing metrics or a failed read
are unavailable evidence, not zero errors. Do not prolong a failure merely
to finish the 15-minute observation.

## ↩️ Rollback

If freshness deteriorates or failures rise after the change:

1. Restore the saved environment and persistent settings. For an originally
   disabled install, an explicit `ADAPTIVE_POLLING_ENABLED=false` override disables
   the flag; merely removing `true` can uncover a persisted `true` value.
2. Restart or redeploy through the same procedure. This pauses monitoring again.
3. Confirm the effective flag in a fresh snapshot. Within the restored run,
   compare it with a later snapshot from the same workspace after allowing
   for the restored polling cadence. Check for a new success without an
   outstanding error and fresh dashboard readings for each expected connection
   from the pre-change baseline. An unread connection, a partial result,
   an empty queue or `enabled: false` alone does not establish recovery.

Keep the versions, times, changed settings and relevant redacted observations
when reporting a problem. Do not share the header file, raw health response,
deployment environment or `system.json`.
