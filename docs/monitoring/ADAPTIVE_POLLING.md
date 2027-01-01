# 📉 Adaptive Polling

Pulse uses an adaptive scheduler to optimize polling based on instance health and activity.

## 🧠 Architecture
- **Planning**: The monitor puts scheduled polls in a queue ordered by when
  they are due. There are two slots for ordinary polling cycles per monitor.
  The periodic plan for Availability checks has its own slot for reading
  saved checks and queuing them. If that read is still running, the next
  tick skips that plan rather than waiting for it. This does not cancel
  checks that are already queued or add another poll worker.
- **Workers**: By default each monitor sizes its worker pool from the targets
  it can poll at startup, with at least one and at most ten workers. Workers
  take due tasks from the queue. A worker is not reserved for each connection.
  A positive `POLL_TASK_WORKERS` override instead caps concurrent poll tasks
  across the whole Pulse process, including across workspaces. The override
  is capped at 128. Both modes apply whether adaptive timing is on or off.
- **Retries**: Backoff spaces out attempts after returned errors. A circuit
  breaker can defer work for one connection without pausing the other
  connections.

### Check where a poll stopped progressing

Queue depth and the number of tasks due soon describe work still in the queue
at the time of the snapshot. A due poll that a worker or dispatcher has already
taken is no longer counted. A snapshot with nothing due can therefore coexist
with an overdue poll.

[Compare recorded poll results](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
for the affected connection. A newer error without a newer success means Pulse
recorded a failed poll. A newer success with a partial error means some
readings are still missing. Neither a quiet queue nor a flat result counter
shows that the target is down.

If you already scrape Pulse, compare these signals on successive fresh scrapes
while expected poll results are not advancing. Check them together rather than
stopping at the first positive result.

| Signal | What it tells you |
| --- | --- |
| Rising `pulse_scheduler_poll_planning_age_seconds` | An active poll planning pass has not finished. It may still be reading the provider roster, building the plan or queuing work. |
| Positive `pulse_scheduler_queued_poll_overdue_seconds` | A scheduled poll is past its due time and still in the queue. The age can grow even if the number of queued polls stays flat. |
| Rising `pulse_scheduler_due_poll_dispatch_idle_seconds` | At least one running scheduler has due polls (including immediately eligible polls without a timestamp) and has seen no newer dequeue or claim return. This separates a stalled dispatch loop from a late backlog that workers are still serving. |
| Positive `pulse_scheduler_claimed_poll_overdue_seconds{stage="waiting_for_slot"}` | A due poll left the queue but is still waiting past its budget for a shared worker slot. |
| Positive `pulse_scheduler_claimed_poll_overdue_seconds{stage="running"}` | A worker took the poll and has not returned within its time budget. |
| Rising `pulse_scheduler_poll_post_plan_age_seconds` | A cycle has finished planning but has not returned. The cycle counter can advance before this work finishes. |

These are [server-wide signals](PROMETHEUS_METRICS.md#-scheduler-health), not
the result of one connection or a trace of one poll through all the stages.
Planning and post-planning ages can rise together for different cycles.
A slow read of the saved Availability checks can also keep planning age
rising while Proxmox VE and Backup Server polls still complete. Compare the
affected connection's last successful poll before treating the gauge as a
Proxmox polling stall. Neither age identifies the operation holding a cycle.
Zero means no wait of
that kind was measured. An absent series on an older build, a missed scrape,
or a busy live task queue or dead-letter queue at scrape time is not zero:
check the next fresh scrape and use `pulse_scheduler_due_poll_dispatch_idle_seconds`
and the claimed-poll gauges to see whether work is still moving. Use the
connection's recorded poll results to check whether it recovered. Check agent
reporting and alert evaluation separately.
Do not change worker limits, timeouts or polling intervals to identify a wait.

If one Pulse server monitors multiple workspaces, a fresh Prometheus poll
result can belong to a different workspace. Connection poll counters and
last-success gauges use the connection type and name, not the workspace.
For example, a working PBS connection called `backup` can keep that series
fresh while a PBS connection also called `backup` in another workspace
stops updating. Filtering to the Pulse scrape target does not separate them.

For a named connection that may share its labels, use the signed-in
[Scheduler Health comparison](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
in the affected workspace. Compare the same connection type and name in
both snapshots and require a new `pollStatus.lastSuccess` inside the
observation window. Check `lastError` before counting that result as complete.
If you cannot read that workspace or identify its connection, record the
result as unknown rather than borrowing another workspace's success.

#### What happens to work already claimed

When a target is removed
while its claim is still waiting for a process-wide slot (`POLL_TASK_WORKERS`),
the dispatcher releases the retired claim without starting provider setup or
changing the worker cap and moves on to another due target, while keeping any
explicit replacement's own due time and leaving already-admitted `running`
polls to finish under normal in-flight fences. Both local per-monitor workers
and the process dispatcher also re-check claim retirement at the execution
boundary before provider setup, so a target removed or replaced after dequeue
or slot admission skips starting an obsolete poll and preserves the
replacement's own due time. When an already-admitted `running` poll returns
after its monitor context or queue claim was retired, the worker releases the
slot without starting another provider cadence lookup for a successor, while
still preserving any explicit replacement's deadline. The `running` stage
also includes a worker occupied in synchronous panic recovery logging after
releasing its queue claim.

## 🔬 Implementation Details (Developer Info)

### Staleness Scoring
The `AdaptiveScheduler` (`internal/monitoring/scheduler.go`) relies on the `StalenessTracker` to compute a `StalenessScore` (0.0 to 1.0) from **how long it has been since the last successful poll recorded by that monitor**.

- `0.0` = fresh (recent success)
- `1.0` = very stale or never succeeded (including a recorded error before any success)

The staleness score is normalized against `AdaptivePollingMaxInterval` (default 5 minutes). Each monitor computes priority and Scheduler Health scores from its own local timestamp rather than the process-wide Prometheus series, so a same-named connection on another monitor cannot mask a stale poll.

The scheduler applies **Exponential Smoothing** (alpha 0.6) and a small jitter (5%) to avoid oscillation.

Additional influences:
- **Error penalty**: retries tighten the interval based on the error count.
- **Queue stretch**: large queues gently stretch intervals to avoid overload.

### Circuit Breaker Recovery
The scheduler's retry delay and the circuit breaker's retry deadline are
separate. For a retryable error, the scheduler uses exponential backoff with
jitter, starting from a base of 5 seconds and capped at 1 minute, so a server
that comes back is read again within about a minute. While a server refuses
Pulse's credentials, the wait can reach 5 minutes instead. With
adaptive timing enabled and a maximum interval of 15 seconds or less, the
scheduler uses a 750ms base and a 4-second cap. An open breaker can defer
execution independently of that delay. Read the connection's recorded
`breaker.retryAt` rather than calculating it from the scheduler backoff.

### Tell whether the breaker is still holding a connection

Use the affected connection's row in the signed-in
[Scheduler Health comparison](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots).
The Prometheus breaker gauges identify a connection by type and name, not
workspace. Two PBS connections called `backup` on one Pulse server share a
breaker series. A fresh scrape can therefore show an open breaker whose
deadline belongs to the other workspace.

- **Open with a future `retryAt`:** The recorded deadline is the earliest
  the breaker can admit a probe, not when a worker will run it. Compare the
  deadline with current UTC before calling it a wait now. The snapshot's
  `updatedAt` is the request start, so a deadline later than `updatedAt`
  could already have elapsed by the time you get the response.
- **Open with an elapsed `retryAt`:** The recorded wait has elapsed, but
  the open state can remain until the scheduler tries a probe. Check the
  queue and claimed-poll stages above, then compare that connection's next
  normal poll result. Zero seconds on the gauge is not a success.
- **Closed, missing, or no readable deadline:** Do not infer a successful
  poll or an active breaker delay from that alone. Check the row's
  `lastSuccess` and current error. A connection with a new partial result
  may still have missing readings.

## ⚙️ Configuration
Adaptive polling is **disabled by default**.

### UI
There is currently no dedicated UI for adaptive polling. Use environment variables or `system.json`.

### Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `ADAPTIVE_POLLING_ENABLED` | `false` | Enable/disable. |
| `ADAPTIVE_POLLING_BASE_INTERVAL` | `10s` | Starting interval before an instance has a schedule. |
| `ADAPTIVE_POLLING_MIN_INTERVAL` | `5s` | Shortest interval, approached as data goes unrefreshed. |
| `ADAPTIVE_POLLING_MAX_INTERVAL` | `5m` | Longest interval. Healthy instances approach it. |

### system.json
You can also set `adaptivePollingEnabled` in `system.json` and restart Pulse. The interval fields are `adaptivePollingBaseInterval`, `adaptivePollingMinInterval` and `adaptivePollingMaxInterval`, each a whole number of seconds (for example `10`, not `"10s"`).

### What changes when it is on
Adaptive polling replaces the Proxmox VE, PBS and PMG polling intervals
(Settings → System → General → Monitoring cadence, `PBS_POLLING_INTERVAL`,
`PMG_POLLING_INTERVAL`) for those platforms. Each successful poll resets an
instance's staleness score, so the scheduler stretches a healthy instance's
interval toward `ADAPTIVE_POLLING_MAX_INTERVAL`. With the defaults, healthy
instances are polled every few minutes, not every 10 seconds.

Freshness follows that cadence. A Proxmox VE, PBS or PMG resource is shown as
stale only when its last sighting from a poll is older than twice the maximum
interval (10 minutes with the defaults). A Proxmox node that stops answering can
keep showing online for the same window after it was last seen online, although
a cluster's own report that a member is offline applies immediately. Offline
nodes and lost data therefore take longer to show than with fixed polling. For a
lighter but predictable load, raise the polling intervals instead: freshness and
offline detection then scale with the interval you choose.

## 📊 Metrics
The separate Prometheus metrics listener binds to `127.0.0.1:9091` by default. `PULSE_METRICS_PORT` overrides the port (with legacy `METRICS_PORT` accepted as a fallback when `PULSE_METRICS_PORT` is unset), `PULSE_METRICS_BIND_ADDRESS` overrides the bind address, and `PULSE_METRICS_TOKEN` enables bearer-token protection. See [Prometheus Metrics](PROMETHEUS_METRICS.md) for the full configuration and remote-scrape rules. Use an existing authorised scrape if available, not a newly exposed port for diagnostics. A missing scrape is not evidence of zero errors.

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_monitor_poll_total` | Counter | Recorded poll outcomes, split by `result` (`success`, `error`, or `partial` for `pbs` and `pmg`). |
| `pulse_monitor_poll_duration_seconds` | Histogram | Poll latency. |
| `pulse_monitor_poll_last_success_timestamp` | Gauge | Unix timestamp of the latest successful completion, paired with staleness on the same scrape snapshot. Readable without blocking on result-bookkeeping writes. |
| `pulse_monitor_poll_staleness_seconds` | Gauge | Age since the latest successful completion at scrape time (`-1` after a failure before the first success). Readable without blocking on result-bookkeeping writes, so the age keeps growing until a newer success is recorded without substituting a fresh value or dropping a recorded series. Older builds update it only when a result is recorded. |
| `pulse_monitor_poll_queue_depth` | Gauge | Total number of tasks still queued across running schedulers at scrape time. Omitted when an active task queue is busy during the scrape rather than blocking or reporting partial totals. |
| `pulse_monitor_poll_inflight` | Gauge | In-flight polls by `instance_type`. `pbs` and `pmg` polls stay incremented until scheduler accounting, freshness accounting, and PBS publication return, so a contended finalizer is not reported idle. Non-empty executing sequential `truenas` and `vmware` platform passes likewise stay incremented from admission through inventory publication (including TrueNAS recovery ingestion and org-level cache rebuild), while empty or pre-canceled passes do not count and cancellation does not subtract running work until it returns. |
| `pulse_monitor_vmware_poll_results_total` | Counter | Completed vSphere connection polls on this Pulse server by `result` (`published`, `timeout`, `error`), with no connection or workspace labels. |
| `pulse_monitor_poll_errors_total` | Counter | Error counts by `error_type`. `error_type="timeout"` covers both poll context deadlines and typed socket or DNS transport timeouts even when wrapped as connection or API errors, while `error_type="canceled"` stays reserved for explicit cancellations. |
| `pulse_scheduler_queue_due_soon` | Gauge | Tasks still queued across running schedulers that are due now or within 12 seconds at scrape time. Omitted when an active task queue is busy during the scrape. Older builds report the last recorded queue sample. |
| `pulse_scheduler_queued_poll_overdue_seconds` | Gauge | Seconds past scheduled time for the most overdue timestamped poll still queued across running schedulers. Omitted when an active task queue is busy during the scrape. |
| `pulse_scheduler_due_poll_dispatch_idle_seconds` | Gauge | Longest time a running scheduler has had due polls (including immediately eligible polls without a timestamp) without taking or returning a claim. Zero if no scheduler has due work. Stays readable even when a live task queue is busy. |
| `pulse_scheduler_poll_planning_age_seconds` | Gauge | Age in seconds of the oldest unfinished poll planning pass at scrape time (`0` when none is running), independent of queue depth, claimed-poll timers, and the watchdog heartbeat. |
| `pulse_scheduler_poll_post_plan_age_seconds` | Gauge | Age in seconds since the oldest unfinished cycle entered post-planning work. Cancellation does not clear this age until the cycle returns. |
| `pulse_scheduler_poll_phase_age_seconds` | Gauge | Seconds the oldest unfinished poll cycle or detached Availability plan has spent in each `phase` (`planning`, `post_plan`, `availability_planning`). Zero if none. |
| `pulse_scheduler_poll_phase_active` | Gauge | Number of unfinished poll cycles or detached Availability plans in each `phase` (`planning`, `post_plan`, `availability_planning`). Zero if none. |
| `pulse_scheduler_availability_roster_reads_total` | Counter | Completed Availability planning roster reads on this Pulse server by `result` (`error`, `empty`, or `targets`), with no workspace or target labels. |
| `pulse_scheduler_claimed_poll_overdue_seconds` | Gauge | Seconds past one poll task timeout for the most overdue claimed poll, split by `waiting_for_slot` and `running` stages (retaining `running` while a worker is occupied in panic recovery logging after releasing its queue claim). |
| `pulse_scheduler_claimed_poll_count` | Gauge | Number of claimed polls held in each `stage` (`waiting_for_slot`, `running`) split by `budget` (`within`, `overdue`) to separate a few late polls from exhausted worker slots. |
| `pulse_scheduler_dead_letter_depth` | Gauge | Terminal poll entries parked in running schedulers at scrape time. Omitted when an active dead-letter queue is busy during the scrape rather than blocking other metrics. Cleared or retired label sets report zero for up to five minutes, then expire from the scrape. |

Stopped or replaced schedulers drop out of the live queue and dead-letter gauges, while any unfinished planning pass remains visible in `pulse_scheduler_poll_planning_age_seconds` until it completes and any worker still holding a claimed poll (or blocked in panic recovery logging) remains visible in `pulse_scheduler_claimed_poll_overdue_seconds` and `pulse_scheduler_claimed_poll_count` until it returns. If an active task queue is busy during a scrape, Pulse omits `pulse_monitor_poll_queue_depth`, `pulse_scheduler_queue_depth`, `pulse_scheduler_queue_due_soon`, and `pulse_scheduler_queued_poll_overdue_seconds` rather than blocking the scrape or reporting partial totals, while keeping `pulse_scheduler_due_poll_dispatch_idle_seconds` and the claimed-poll gauges readable. Likewise, if an active dead-letter queue is busy, Pulse omits `pulse_scheduler_dead_letter_depth` without holding up other metrics. In both cases an absent sample is not a confirmed zero. Check the next fresh scrape. Availability check planning runs in its own single-slot detached pass, so a slow Availability catalog read or blocked synchronous panic recovery log write also stays visible in `pulse_scheduler_poll_planning_age_seconds` until that pass returns and releases its slot, even while ordinary provider poll cycles continue advancing. Similarly, if an ordinary poll cycle panics, it retains its cycle slot and both progress markers until synchronous panic-recovery logging returns, so excess ticks skip once both ordinary slots are occupied and the watchdog's dual-cycle stall check still applies. Use `pulse_scheduler_poll_phase_age_seconds` and `pulse_scheduler_poll_phase_active` to separate occupied ordinary poll cycle slots (`planning` and `post_plan`) from a detached `availability_planning` pass, and check `pulse_scheduler_availability_roster_reads_total` (`result="error"`, `"empty"`, or `"targets"`, process-wide across all workspaces without workspace or target identities) when local Availability readings stop and the phase gauge returns to zero: rising `error` counts mean Pulse could not read the saved Availability catalog during planning (check configuration storage rather than assuming no checks are configured), `empty` means the catalog was readable with no enabled local checks (including when all enabled checks run on agents), `targets` means at least one enabled local check was found, and a roster read does not prove a task was queued or a check ran. Under `POLL_TASK_WORKERS`, a confirmed target removal releases a claim still waiting in `waiting_for_slot` without starting provider setup so another due target can take its turn. Delayed older poll results still increment `pulse_monitor_poll_total` without moving the latest completion timestamp or staleness age backwards. For TrueNAS, successful scheduled polls record into `pulse_monitor_poll_total`, `pulse_monitor_poll_duration_seconds`, `pulse_monitor_poll_last_success_timestamp`, and `pulse_monitor_poll_staleness_seconds` only after the matching provider's inventory batch reaches the org cache: while a sibling read, recovery ingestion, or cache rebuild is pending, or if the provider is replaced before publication, an unpublished read does not advance success counts or freshness, and an accepted read keeps its original read completion timestamp and duration. For vSphere, pair `pulse_monitor_vmware_poll_results_total` (`result="published"`, `"timeout"`, or `"error"`, starting at zero without connection or workspace labels) with `pulse_monitor_poll_inflight{instance_type="vmware"}` on the same scrape target: `published` increments once Pulse accepts inventory into its cache (even when optional reads are missing), `timeout` covers poll-deadline and transport-timeout failures, `error` covers other recorded failures, manual connection tests and canceled or provider-replaced passes do not count, and per-vCenter freshness still requires checking that connection's status and readings separately. For Proxmox Mail Gateway (`instance_type="pmg"`) and Proxmox Backup Server (`instance_type="pbs"`), `pulse_monitor_poll_total{result="partial"}` counts a reachable poll that hit downstream read failures (for `pbs`, in node metrics, datastore discovery or status, namespace discovery, or enabled job health collection, whereas a readable empty datastore list, missing optional readings, or cleanly reported failed jobs do not make a poll partial): it advances `pulse_monitor_poll_last_success_timestamp` and `pulse_monitor_poll_staleness_seconds` without counting as `success` or `error` or incrementing `pulse_monitor_poll_errors_total`, so check Scheduler Health for a `lastError` with category `partial` alongside `lastSuccess`. For PBS, [check the affected reading](../api/SCHEDULER_HEALTH.md#pbs-reachability-is-not-complete-collection) before treating newer contact as restored data. Count `success` and `partial` together for reachability (for `pbs`, neither measures background backup snapshot scans or whether a backup job passed), and do not treat an absent `partial` series on an older exporter as recovery evidence.

If a scrape still works but polling stops producing results, prefer
`pulse_monitor_poll_staleness_seconds` on current builds so Pulse measures the
age on its own clock without comparing clocks with Prometheus (`-1` means a
failure before any success, and an absent series is not zero). On an older
exporter whose staleness gauge updates only when a result is recorded, a gauge
that stays at zero does not rule out a stall: use the
[last-success timestamp](PROMETHEUS_METRICS.md#check-whether-polling-is-still-running)
only when both hosts' clocks agree closely enough for your threshold, or compare
consecutive `pulse_monitor_poll_total` success counts without a restart. If a
circuit breaker is open,
[check the scrape-time retry countdown](PROMETHEUS_METRICS.md#check-whether-backoff-still-explains-the-wait)
or, on an older exporter, compare the recorded retry time in Scheduler
Health before attributing the gap to backoff.

## ⚡ Circuit Breaker

| State | Trigger | Recovery |
| :--- | :--- | :--- |
| **Closed** | Normal operation. | — |
| **Open** | Three consecutive poll failures while closed. | The recorded retry deadline must pass before the breaker admits a poll. |
| **Half-open** | The breaker admits a poll after the open deadline. | A success closes the breaker and resets its failure count. A failure opens it again. |

### Read the dead-letter entry alongside poll results

A permanent failure or five consecutive retryable failures moves the failed
task to the Dead Letter Queue. Pulse records a retry time 30 minutes after
that entry, but this is not a countdown to the next poll. The normal scheduler
can poll the same connection sooner. A later scheduled success clears the
entry for that connection. If a read is partial, the old terminal entry clears
but the current partial error remains. Older builds can keep an entry even
after a later poll succeeds.

Use a [saved scheduler snapshot](../api/SCHEDULER_HEALTH.md#-common-queries-jq).
This query shows the times for connections with a dead-letter entry. It makes
no additional requests. Keep the output private because the key can contain
the connection name.

```bash
snapshot='/absolute/path/to/health.json' # use the printed filename
jq '.instances[] | select(.deadLetter.present == true) |
  {key, deadLetterAt: .deadLetter.lastAttempt, recordedRetryAt: .deadLetter.nextRetry,
   lastSuccess: .pollStatus.lastSuccess, currentErrorAt: .pollStatus.lastError.at,
   currentErrorCategory: .pollStatus.lastError.category}' "$snapshot"
```

If `lastSuccess` is newer than `deadLetterAt` and there is no current error,
Pulse recorded a later successful poll with no outstanding error. If a
`partial` error remains, some readings are still missing. No rows means no
entries in that snapshot, not that polling is healthy. To check a gap now,
[compare two poll results](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
over the normal interval. Do not wait for the recorded retry time or reset
the breaker just to find out whether polling has resumed.

## 🩺 Health API
`GET /api/monitoring/scheduler/health` (signed-in session or `monitoring:read` API token)

Returns:
- Queue depth & breakdown.
- Dead-letter tasks.
- Circuit breaker states.
- Per-instance staleness.

Use the [authenticated snapshot and local queries](../api/SCHEDULER_HEALTH.md#-common-queries-jq)
to inspect it without putting credentials in command arguments or repeatedly
requesting the same data. The response's `enabled` flag describes adaptive
timing. You can still [compare poll results](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
when it is false. Follow the [rollout and rollback checks](../operations/ADAPTIVE_POLLING_ROLLOUT.md)
when changing the flag. Queue depth alone is not a monitoring-health verdict.
