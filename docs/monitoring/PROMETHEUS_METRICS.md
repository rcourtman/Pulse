# 📊 Prometheus Metrics

Pulse exposes metrics at `/metrics` (default port `9091`).

Example scrape target:

- `http://127.0.0.1:9091/metrics`

This listener is separate from the main UI/API port (`7655`) and binds to loopback by default. Use `PULSE_METRICS_BIND_ADDRESS` only when a scraper must reach Pulse from another host.

When `PULSE_METRICS_TOKEN` is set, Pulse refuses to serve that bearer token on a non-loopback plaintext listener unless `PULSE_METRICS_ALLOW_INSECURE_REMOTE=true` is explicitly set. Prefer a local Prometheus agent, SSH tunnel, VPN-private scrape path, or TLS/mTLS reverse proxy for remote scraping.

| Variable | Description | Default |
| :--- | :--- | :--- |
| `PULSE_METRICS_PORT` | Metrics listener port. | `9091` |
| `PULSE_METRICS_BIND_ADDRESS` | Metrics listener bind address. Keep loopback unless a protected remote scraper needs direct access. | `127.0.0.1` |
| `PULSE_METRICS_TOKEN` | Optional bearer token required for `/metrics`. | *(empty)* |
| `PULSE_METRICS_ALLOW_INSECURE_REMOTE` | Explicit opt-in to serve `PULSE_METRICS_TOKEN` on a non-loopback plaintext listener. Use only behind a trusted private network or TLS-terminating proxy. | `false` |

In Docker and Kubernetes you must expose `9091` explicitly if you want to scrape it from outside the container/pod, and the container/pod should set `PULSE_METRICS_BIND_ADDRESS` to the intended listener address.

**Helm note:** the current chart exposes only port `7655`, so Prometheus scraping requires an additional Service that targets `9091` (and a matching ServiceMonitor).

## 🌐 HTTP Ingress

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_http_request_duration_seconds` | Histogram | Latency buckets by `method`, `route`, `status`. |
| `pulse_http_requests_total` | Counter | Total requests by `method`, `route`, `status`. |
| `pulse_http_request_errors_total` | Counter | Error totals by `method`, `route`, `status_class` (`client_error` for 4xx, `server_error` for status 500 and above). Successful requests do not increment this counter. |
| `pulse_http_deprecated_api_usage_total` | Counter | Requests routed through deprecated API compatibility paths by `feature` and `route`. |

On builds that report registered route patterns, `route` identifies the
pattern (for example `/api/state` or `/api/orgs/{id}`) rather than the
requested path. Requests that match no pattern, including frontend pages and
assets, are recorded as `unmatched`. Earlier builds use a normalised request
path. The fixed paths in the agent example below work with both. `method` is
a standard HTTP method, or `other` on builds that report registered patterns.

## 🔄 Polling & Nodes

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_monitor_poll_duration_seconds` | Histogram | Per-instance poll latency. |
| `pulse_monitor_poll_total` | Counter | Poll outcomes per instance (`result` label: `success`, `error`, or `partial` for Proxmox Backup Server and Mail Gateway). |
| `pulse_monitor_poll_errors_total` | Counter | Whole-poll failures by `error_type`. |
| `pulse_monitor_poll_last_success_timestamp` | Gauge | Unix timestamp of last success. |
| `pulse_monitor_poll_staleness_seconds` | Gauge | Seconds since the last successful connection poll, measured at scrape time. |
| `pulse_monitor_poll_queue_depth` | Gauge | Total tasks still in active scheduler queues at scrape time. |
| `pulse_monitor_poll_inflight` | Gauge | In-flight polls by `instance_type`. |
| `pulse_monitor_pbs_backup_scan_active` | Gauge | Number of unfinished background PBS backup-history scans on this Pulse server. |
| `pulse_monitor_pbs_backup_scan_age_seconds` | Gauge | Seconds since the oldest unfinished background PBS backup-history scan started, or zero if none. |
| `pulse_monitor_vmware_poll_results_total` | Counter | Completed vSphere connection polls on this Pulse server by `result`: `published`, `timeout`, or `error`. No connection or workspace labels. |
| `pulse_monitor_node_poll_duration_seconds` | Histogram | Per-node poll latency. |
| `pulse_monitor_node_poll_total` | Counter | Success/error counts per node (`result` label). |
| `pulse_monitor_node_poll_errors_total` | Counter | Node poll failures by `error_type`. |
| `pulse_monitor_node_poll_last_success_timestamp` | Gauge | Unix timestamp of last node success. |
| `pulse_monitor_node_poll_staleness_seconds` | Gauge | Seconds since the last successful node poll, measured at scrape time. |
| `pulse_monitor_agent_report_apply_age_seconds` | Gauge | Seconds the oldest active Host, Docker (including Podman), or Kubernetes agent report apply has been running, measured at scrape time. Process-wide, without labels, and zero if none. |
| `pulse_monitor_proxmox_registration_check_inflight` | Gauge | Authenticated Proxmox registration checks in canonical handling, including pre-lock hostname resolution and waiting for the registration lock, by `instance_type` (`pve` or `pbs`). Process-wide across all workspaces. |
| `pulse_monitor_proxmox_registration_check_responses_total` | Counter | Proxmox registration check responses written without an encoding or write error, regardless of the registration result (including `registered: false`), by `instance_type` (`pve` or `pbs`). Process-wide across all workspaces. |
| `pulse_monitor_connection_alert_check_age_seconds` | Gauge | Seconds since the oldest unfinished periodic connection-alert check started, measured at scrape time. Process-wide, without labels, and zero if none. |
| `pulse_monitor_connection_alert_observations_total` | Counter | Enabled platform connection observations whose periodic alert check returned, by `instance_type` (`pve`, `pbs`, `pmg`, `vmware`, `truenas`). Process-wide, without connection or workspace labels. |
| `pulse_monitor_notification_delivery_health_check_age_seconds` | Gauge | Seconds since the oldest unfinished notification delivery-health check started, measured at scrape time. Process-wide, without labels, and zero if none. |

For vSphere, compare the counter lines on the same Pulse scrape target with
`pulse_monitor_poll_inflight{instance_type="vmware"}`. The gauge can be nonzero
while a read or publication is still in progress. `published` rises when Pulse
accepts the inventory into its cache, even if optional reads were missing.
`timeout` covers failed reads with a poll deadline or transport timeout;
`error` covers other recorded failures. Manual connection tests and poll
results discarded after cancellation or provider replacement do not count.
The three counters start at zero. Neither a zero nor an increase tells you
whether a particular vCenter is configured or fresh; check that connection's
status and readings separately.

### Check whether polling is still running

Use your existing scrape. A successful scrape means Pulse served metrics, not
that polling succeeded.

First match the Pulse server and the monitored connection. With Prometheus's
default `honor_labels: false`, the `instance` label on scraped poll metrics
identifies the **Pulse scrape target**. Pulse's own `instance` label is renamed
to `exported_instance` and identifies the **monitored connection**. Filter on
both, especially if two Pulse servers use the same connection name. For
example, check the scrape and the PVE poll results separately over the same
window, replacing the example labels with yours:

```promql
up{job="pulse", instance="pulse-a.example:9091"}
```

```promql
pulse_monitor_poll_total{
  job="pulse", instance="pulse-a.example:9091",
  instance_type="pve", exported_instance="home-pve"
}
```

Keep the `result` series separate. For a PBS connection, select its `pbs`
type and name. For the per-node counters, also select the expected `node`.
If the scrape failed (`up` is `0`) or the matching `up` series is missing,
you cannot tell from a flat poll graph whether collection stopped. If you
preserve exporter labels (`honor_labels: true`) or relabel metrics, inspect
the actual series labels instead. A poll metric's `instance` may then be the
connection name, not a label you can match to `up`.

For Proxmox Mail Gateway (`instance_type="pmg"`), a rising
`result="partial"` counter means the gateway answered, but at least one
later read failed. Pulse counts the poll once as partial instead of counting
it as a success or a whole-poll error. The connection's last-success timestamp
and staleness age still track successful contact, not complete collection.
Check Scheduler Health for the outstanding read error. On this exporter, an
increase in `result="success"` means a poll finished without a recorded
read error. An absent partial series, including on older exporters that
counted partial polls as successes, is not recovery evidence. Include both
`success` and `partial` when counting PMG polls that reached the gateway.

For Proxmox Backup Server (`instance_type="pbs"`), a rising `result="partial"`
counter means PBS was reachable but that poll recorded a read failure in node
metrics, datastore discovery or status, namespace discovery, or enabled job
health collection. It advances the connection's last-success timestamp without
counting as a `success` or `error`. A readable empty datastore list is not a
failure. Missing optional readings (such as node metrics unavailable to an
API token) do not by themselves make the poll partial. Count `success` and
`partial` together for reachability; neither measures the separate background
backup snapshot scan or tells you whether a backup job passed.

If the same Pulse server monitors more than one workspace, check for
connections of the same type and name before using these series to verify
recovery. The connection counters and freshness gauges have no workspace
label. For example, if two workspaces each have a PBS connection named
`backup`, a successful poll in one can advance the shared success counter
and keep its age low while the other stops receiving new readings. Node
metrics add a node name, not a workspace. Matching the scrape target does
not separate connections or nodes that share all their labels.

For a shared label set, use [Scheduler Health in the affected workspace](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
to verify that the named connection recorded a new success in your window,
and check for a partial error. That confirms a connection poll, not that
every node refreshed. Check the affected node's readings separately. If you
cannot verify the workspace or the node, leave its recovery unknown rather
than borrowing another source's success.

A line at `up = 1` can still include missed scrapes. An instant query can
reuse the last sample until Prometheus's lookback expires. Graph the age of
that sample over the same window:

```promql
time() - timestamp(up{job="pulse", instance="pulse-a.example:9091"})
```

Compare it with your scrape interval, allowing for normal scrape timing.
For example, with 30-second scrapes, an age rising past two minutes while
`up` still shows 1 means the last success is old, not that Pulse kept
answering. An absent result is not zero age. Treat that part of the window as
unobserved rather than judging the flat poll counters there. Fresh successful
scrapes on either side of a gap do not establish what happened inside it.

A dashboard with a coarse graph step can skip a brief scrape failure or gap
entirely. Before calling the interval continuously observed, use a **Table**
(instant) query in Prometheus to inspect the actual samples for that target.
Set the evaluation time to the end of the interval and replace `15m` with
the interval you want to inspect:

```promql
up{job="pulse", instance="pulse-a.example:9091"}[15m]
```

Check the sample times as well as the values. A recorded `0` is a failed
scrape. For a 30-second scrape interval, two `1` samples two minutes apart
with nothing between them are not evidence that Pulse answered throughout
those two minutes. Allow for ordinary timing variation and check gaps at the
start and end of the window too. If no samples are returned, that window has
no scrape evidence for this target. Mark gaps as unobserved when comparing
poll and agent progress.

When errors are increasing, inspect `error_type` on
`pulse_monitor_poll_errors_total` or `pulse_monitor_node_poll_errors_total`.
A returned deadline is classified as `timeout`, including when a provider
wraps it in a connection error. `canceled` means the context was canceled;
it is not evidence that the provider was unreachable. These values count
returned failures only. An unfinished poll does not increment either counter,
and older exporters may group these failures under `unknown` or the outer
provider error type.

The staleness gauges above measure age on every scrape, including when polls
stop finishing. They show `-1` after an observed failure before the first
success; the corresponding last-success timestamp is absent until a success.
The age and timestamp for each label set on a scrape use the same successful
completion. A delayed older result still counts as a poll but does not move
that completion backwards. When result bookkeeping is busy, a scrape can
still read each recorded result. The age of a recorded success keeps growing
until a newer success is recorded; the scrape does not substitute a fresh
value or drop a recorded series. Prefer the age gauge when your Pulse version
recalculates it on each scrape. It measures elapsed time on the Pulse server,
without comparing Pulse's clock with Prometheus's clock.

Choose the alert expression for the Pulse server you actually scrape.
For example, v6.9.0 updates the age gauges only when it records a result, so
an age can stay at zero through a stall. v6.10.0 recalculates the age during
each scrape.

If you're unsure which behaviour your exporter has, compare raw samples from
fresh, successful scrapes of the same connection between normal polls. Pick
an already successful connection. Check that Pulse didn't restart and that
its `pulse_monitor_poll_last_success_timestamp` and matching
`pulse_monitor_poll_total` counters for all results stayed unchanged.
If a counter advances or a new result series appears, use another interval:
a failed poll can raise the older gauge without changing the last-success
timestamp. With no new result, the scrape-time age keeps rising while the
older gauge stays flat. An absent age series, `-1`, or cached sample cannot
distinguish the two. There's no need to pause polling to make this check.

On versions that only update age on a result, if the two hosts' clocks agree
closely enough for your threshold, subtract the last successful poll time from
query time:

- **Per connection:** `time() - pulse_monitor_poll_last_success_timestamp`
- **Per node:** `time() - pulse_monitor_node_poll_last_success_timestamp`

If Pulse's clock is five minutes ahead, a poll that actually last completed
two minutes ago can appear to have an age of minus three minutes by this
calculation. A negative timestamp-derived age is not a fresh poll and is
not the age gauge's `-1` flag. A clock offset can also give a plausible but
wrong positive age. If you cannot compare the clocks, use consecutive
successful scrapes to check whether that source's success counter advanced
without a restart. That shows another success was recorded between scrapes,
not how old it is or that every reading on the connection refreshed.

Look at the connections and nodes you still expect Pulse to poll. Paused or
removed targets can retain old series. Allow for the configured cadence,
including adaptive polling, and normal poll duration. An age that keeps rising
means no new success has been recorded. An absent series is not an age of zero:
the exporter may not have recorded the required observation since startup, or
Prometheus may not have a current scrape. Check expected series and scrape
gaps separately.

If the age keeps rising during successful scrapes, plot the matching
`pulse_monitor_poll_total` for each connection, split by `result`. For a
Proxmox node, use `pulse_monitor_node_poll_total` instead. Compare several
scrapes of the same source without a Pulse restart. Choose a window longer
than its usual time between results, including poll duration and retry
backoff. Do not fill absent series with zero. For example, the
`result="error"` series may not exist until the first failure is recorded.

| What you see | What it means |
| :--- | :--- |
| A result series first appears at `1` | Pulse has recorded one outcome of that kind for these labels by the time of that scrape. There is no earlier sample for this series in the window, so `increase()` may show no result or miss that first outcome. Check the raw series and the connection's recorded result time before calling the window idle or counting it as recovery. |
| No new success, but the `result="error"` counter rises | Pulse is still recording outcomes for that source. Check why its polls are failing. |
| No new outcomes across several sources that normally poll in that window, despite fresh scrapes | Check for intentional pauses and normal backoff. If neither explains the gap, note when the last readings advanced and whether the monitored systems were still responding. Flat counters alone do not distinguish slow polls from stopped work. |

For example, a newly visible PBS `result="partial"` at `1` and an unchanged
`result="success"` can mean PBS answered but a read failed. Do not report that
polling stopped or that backup collection recovered. Use the affected
connection's [recorded poll result](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
to see when the latest result occurred, then check the affected reading itself.

When comparing runs before and after an update, check the same connections and
nodes in both windows. A new poll timestamp does not prove every guest or
backup datastore refreshed. [Check agent requests separately](#check-whether-agent-requests-finished).

### Verify recovery after readings and alerts go quiet

A green watchdog, a working Health page, or a fresh scrape is not enough to
call an outage over. Pick one UTC window on the affected Pulse server and
workspace, long enough for each affected source's normal cadence. Check for
[scrape gaps](#check-whether-polling-is-still-running) and
[restarts](#check-for-a-restart-before-interpreting-recovery) before comparing:

| What stopped | What to look for in that window |
| --- | --- |
| Proxmox VE or PBS readings | A new result for each affected connection in [Scheduler Health](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots) and a fresh observation for the affected node or datastore. A partial PBS result only proves contact. |
| PBS backup history, when enabled | Check that the [expected snapshot is listed](../api/SCHEDULER_HEALTH.md#check-backup-history-separately). If you scrape Pulse, [check for an unfinished history scan](#check-whether-a-pbs-backup-history-scan-is-still-running). A new foreground poll timestamp does not show that the separate history scan ran. |
| Agent readings | Check [completed report requests](#check-whether-agent-requests-finished) and new collection times for the affected agents. A burst of accepted reports may just be older readings catching up. An ordinary Proxmox registration check is a separate request. [Check its dedicated series](#check-whether-proxmox-registration-checks-finished) to separate checks from enrollment traffic. A completion counter alone cannot show that it overlapped an active poll. |
| Connection-health alerts | Compare [returned observations and unfinished checks](#check-whether-connection-alert-checks-are-waiting) for the provider, then check the affected connection's own alert state. These counters do not cover threshold alerts. |
| Threshold alerts | Check [the evaluation time of an already-open affected alert](#check-whether-an-open-threshold-alert-was-reevaluated). An alert staying open at the same value can still be evaluated. If there is no eligible alert, this check cannot establish recovery for that path. |

Record which checks advanced, which did not and which could not be observed.
Do not use a success on one connection, agent or rule to fill a gap on another.
Use existing activity. There is no need to restart Pulse, re-register an agent,
change a threshold or send a test notification to collect this evidence.

### Check whether a PBS backup-history scan is still running

On the same scrape target, compare `pulse_monitor_pbs_backup_scan_active` and
`pulse_monitor_pbs_backup_scan_age_seconds` with the foreground
`pulse_monitor_poll_total{instance_type="pbs"}`. A rising scan age with fresh
foreground results means at least one earlier history scan is still occupied.
That can be a read, local processing, or a worker draining after cancellation
or connection replacement. On builds that track panic recovery, a scan can
also stay counted until its recovery log write returns. The five-minute scan
deadline requests cancellation. It does not make an unfinished worker exit
at that instant. Neither gauge identifies the stage or connection.

If the expected backup still isn't listed, check Pulse's existing logs for
the affected connection in that window. A skip reason of
`a backup scan is already in progress` means that connection's worker still
held its scan slot when the next scan tried to start. `next run scheduled for`
means Pulse had not reached the next eligible time. A process-wide age above
the deadline alone cannot tell those cases apart for your connection. See the
[PBS scan checks](../PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed)
for the log filter and saved backup settings. Don't change PBS permissions
or replace a token solely because the age keeps rising.

The two scan gauges span all workspaces in one Pulse process and have no
connection, datastore or namespace labels. A measured count of zero means
no scan is currently active, not that one ran, finished successfully, or
found every snapshot. An absent series on an older build is not zero.
Check the [affected connection and expected snapshot](../api/SCHEDULER_HEALTH.md#check-backup-history-separately)
before calling history collection recovered.

### Check for a restart before interpreting recovery

On Linux, graph these process metrics over the same window as the polls, using
the same Pulse **server** scrape target. Do not mix in samples from the unified
agent's metrics endpoint or from a load-balanced target that can change servers
between scrapes.

| Series | What to compare |
| :--- | :--- |
| `process_start_time_seconds` | The server process start time. If it changes, split the comparison at the change. Progress after a restart does not show that the original process recovered. |
| `process_resident_memory_bytes` | Resident memory for the server process. This is not total container memory. Compare it under similar load and only when collection and reporting are keeping up. |
| `process_open_fds` | All open file descriptors in the server process, not just sockets. A rise alongside stalled requests is a clue, not proof of a socket leak or its cause. |

If the start-time series is missing, use an existing service or container
start record to check for a restart. A scrape gap or a counter that did not
visibly reset does not prove the same process kept running. Keep unknown
periods separate. A drop in memory during a restart or a gap in collection
is not evidence that Pulse now uses less memory for the same work.

### Check whether agent requests finished

If you already scrape Pulse, graph this alongside the poll results, over the
same window and for the same Pulse scrape target. It uses existing traffic.
Do not re-register an agent or send a test report to make a counter move.

```promql
pulse_http_requests_total{
  job="pulse", instance="pulse-a.example:9091", method="POST",
  route=~"/api/auto-register|/api/agents/(agent|host|docker|kubernetes)/report"
}
```

Keep the lines separate by `route` and `status`. `/api/auto-register` includes
Proxmox registration checks and is not a telemetry report.
`/api/agents/agent/report` and its older `/api/agents/host/report` alias are
separate lines. `/api/agents/docker/report` is the Docker and Podman report
stream, including when the same Pulse Agent also reports machine readings.
`/api/agents/kubernetes/report` is the Kubernetes report stream. Compare the
lines your installation normally produces. Machine reports can keep arriving
while Docker or Kubernetes reports stop, so do not add the routes together.

An increasing 2xx counter shows the status Pulse recorded, not that the agent
received and understood the response. A registration check can return
HTTP 200 with `registered: false`. The counter also does not identify the agent
or show whether a reading changed. Check **Last seen** and the readings for
the same machine, Docker host or Kubernetes cluster in Pulse. If you also scrape the sending agent,
[check the individual destination](#check-report-delivery-from-the-agent-side).

Pulse can return HTTP 200 for an older or duplicate machine or Docker report
without replacing newer readings. Receipt-time connection health can also
refresh without a new sample. A rising 200 count and a live connection can
therefore coexist with unchanged readings. For recovery, look for a newer
observation of the same reading in the shared window, not necessarily a
different value. If the view does not show when the reading was collected
and no existing logs supply that time, leave fresh collection unknown.

After an interruption, distinguish reports arriving from live collection
catching up. **Last seen** can advance when Pulse applies a queued report
collected before the connection recovered. Several successful requests close
together can be a backlog draining, not several new collection cycles. Keep
the first successful burst separate from the following window. Check whether
the same machine or Docker host continues updating at its usual report
interval and, if you already have collection times in your agent logs,
whether they are current. If you cannot tell when a sample was collected,
record that as unknown rather than using **Last seen** as the collection time.

Choose a window that covers the agents' normal request intervals. With fresh
scrapes and no Pulse restart, a flat line shows no increase for that route and
status between samples. A missing line gives you no reading, not zero. An HTTP
request still waiting to return has not been counted. These counters alone
cannot tell you whether requests stopped reaching Pulse or stopped finishing.
If an agent reports a timeout, compare its timestamp with the poll results
and, if available, your reverse proxy's existing log for that route. If the
proxy timed out waiting for Pulse and generated a 504, that is the proxy's
status. It need not appear as a 504 in Pulse's metrics. Keep proxy and Pulse
status counts separate: they can cover different requests even in the same
time window.
If scrapes failed or are missing, do not infer a stall from a flat graph.

On the Pulse **server**, graph `pulse_monitor_agent_report_apply_age_seconds`
alongside those request counters. It shows how long the oldest Host, Docker
(including Podman), or Kubernetes report still being applied has been in
that work. If it keeps rising during fresh scrapes, at least one apply is
still running or waiting, even if other requests keep finishing. If the
request counter has gone flat and the gauge is zero, it does not establish
that requests are reaching the apply step. Earlier builds omit the series.

The gauge has no labels and spans all workspaces served by that process. It
does not identify a stuck agent, indicate that *all* applies are stuck, or
prove that an apply succeeded when its age clears. Use readings from the
affected agent to verify recovery. Proxmox registration checks are not
included. See [Check whether Proxmox registration checks finished](#check-whether-proxmox-registration-checks-finished).

Neither this graph nor a fresh reading proves that alert rules ran. If a
threshold alert is already open, you can [check its evaluation time](#check-whether-an-open-threshold-alert-was-reevaluated)
in the same window without changing a rule or sending a test notification.

### Check whether Proxmox registration checks finished

In `pulse_http_requests_total`, `/api/auto-register` combines Proxmox
registration checks with enrollment completions. On builds that expose the
check-specific series, graph both on the same Pulse **server** scrape target,
keeping `instance_type="pve"` and `instance_type="pbs"` separate:

```promql
pulse_monitor_proxmox_registration_check_inflight{
  job="pulse", instance="pulse-a.example:9091"
}
```

```promql
pulse_monitor_proxmox_registration_check_responses_total{
  job="pulse", instance="pulse-a.example:9091"
}
```

Both series cover all workspaces in that Pulse process, split only by
`instance_type="pve"` or `"pbs"`, and publish measured zeroes even before any
check arrives. An absent series on an older build means unobserved, not zero.

- `pulse_monitor_proxmox_registration_check_inflight` counts authenticated
  checks still in canonical handling, including pre-lock hostname resolution
  (bounded at 2 seconds per lookup across up to 32 workers per request, or 8
  before `v6.12.0`) and
  those waiting for the registration lock. It includes installer checks as well
  as periodic agent checks, not enrollment requests. Cancelled or timed-out
  client requests leave the gauge immediately without incrementing
  `pulse_monitor_proxmox_registration_check_responses_total`. A brief rise in
  `inflight` with flat `responses_total` can therefore reflect slow DNS
  lookups or client timeouts exiting early, whereas a sustained multi-minute
  pileup points to an older build (before pre-lock DNS resolution and
  context-aware waiting) or an unrelated completion holding the lock. A
  sustained nonzero gauge across fresh scrapes means checks were present at
  each scrape, not necessarily the same check. A zero count between scrapes
  does not rule out short checks.
- `pulse_monitor_proxmox_registration_check_responses_total` counts check
  responses Pulse wrote without an encoding or write error, including HTTP 200
  responses with `registered: false`. A rising counter separates checks from
  enrollment traffic, but it does not show that the caller received the
  response, identify which host checked, or prove fresh readings.

A nonzero check gauge alongside an in-flight poll (`pulse_monitor_poll_inflight`)
is a cue to compare their recorded start and finish times. Separate scrape
samples cannot establish exact overlap or identify the source. Use existing
traffic rather than re-enrolling an agent to make a counter move.

## 🧠 Scheduler Health

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_scheduler_queue_due_soon` | Gauge | Tasks still queued that are due now or within 12 seconds, measured at scrape time. |
| `pulse_scheduler_queued_poll_overdue_seconds` | Gauge | Seconds past the scheduled time of the most overdue timestamped poll still queued across running schedulers; zero if none. |
| `pulse_scheduler_due_poll_dispatch_idle_seconds` | Gauge | Longest time a running scheduler has had due polls without taking or returning a claim; zero if no dispatch wait is observed. |
| `pulse_scheduler_queue_depth` | Gauge | Tasks still queued at scrape time, by `instance_type`. |
| `pulse_scheduler_queue_wait_seconds` | Histogram | Wait time between task readiness and execution. |
| `pulse_scheduler_claimed_poll_overdue_seconds` | Gauge | Seconds past one poll task timeout for the most overdue claimed poll, by stage. Zero if no claimed poll is over that budget. |
| `pulse_scheduler_claimed_poll_count` | Gauge | Outstanding claimed polls in each `stage`, split by `budget="within"` or `budget="overdue"`. Zero for combinations with no matching work. |
| `pulse_scheduler_claimed_poll_count_by_type` | Gauge | The same claim counts split by `instance_type` as well as `stage` and `budget`. Zero for combinations with no matching work. |
| `pulse_scheduler_poll_planning_age_seconds` | Gauge | Seconds the oldest active poll planning pass has spent reading rosters, building the plan or putting work on the queue. Process-wide, without labels. Zero means no measurable planning wait, not healthy monitoring. |
| `pulse_scheduler_poll_post_plan_age_seconds` | Gauge | Seconds since the oldest unfinished cycle entered post-planning work. Process-wide, without labels. Zero means no measurable post-planning work, not healthy monitoring. |
| `pulse_scheduler_poll_phase_age_seconds` | Gauge | Seconds the oldest unfinished poll cycle or detached Availability plan has spent in each `phase`; zero if none. |
| `pulse_scheduler_poll_phase_active` | Gauge | Number of unfinished poll cycles or detached Availability plans in each `phase`; zero if none. |
| `pulse_scheduler_availability_roster_reads_total` | Counter | Completed Availability planning roster reads by `result`: `error`, `empty`, or `targets`. |
| `pulse_scheduler_dead_letter_depth` | Gauge | Terminal poll entries still parked in running schedulers at scrape time, by `instance_type` and `instance`. |
| `pulse_scheduler_breaker_state` | Gauge | `0`=Closed, `1`=Half-Open, `2`=Open, `-1`=Unknown. |
| `pulse_scheduler_breaker_failure_count` | Gauge | Consecutive failure count. |
| `pulse_scheduler_breaker_retry_seconds` | Gauge | Seconds left until the last recorded breaker retry deadline, measured at scrape time. Zero if that deadline has passed or none was recorded for this breaker. |

If an active dead-letter queue is busy during a scrape, Pulse omits
`pulse_scheduler_dead_letter_depth` without holding up other metrics.
An absent depth is not a confirmed zero: check the next fresh scrape before
concluding that terminal entries cleared.

The queue gauges count waiting tasks across the running schedulers, not work
already claimed by a worker or parked in the dead-letter queue. A stopped
scheduler drops out of these queue gauges even if a blocked worker has not
returned yet; check the claimed-poll gauges for that worker. Older builds
publish the last recorded queue sample: a flat due-soon gauge on those builds
does not show that nothing has become due.

If an active task queue is busy, the scrape omits total depth
(`pulse_monitor_poll_queue_depth`), per-type depth, due-soon and queued-overdue
age rather than waiting or reporting partial totals. A missing sample is not
zero; check the next fresh scrape. The dispatch-idle clock and claimed-poll
gauges are separate and can still tell you whether work is moving.

The overdue age can grow while the due-soon count stays flat. Check it
on successive fresh scrapes: it measures delay **before a worker claims
the poll**, from the scheduled time, not from the worker's timeout budget.
It excludes future retries and queue entries without a scheduled time.
The value has no connection or workspace labels. If the series is missing,
or you need to check one workspace, use `queue.oldestOverdueSeconds` in a
[Scheduler Health snapshot](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
when available. Neither a zero age nor an empty queue establishes that
collection ran or recovered.

Use `pulse_scheduler_due_poll_dispatch_idle_seconds` to tell whether the
overdue backlog is still moving. It uses the watchdog's dispatch clock,
before the watchdog applies its timeout and grace. It starts when the queue
first has due work, or from the latest dequeue or claim return if one
happened later. A backdated poll does not backdate this clock. For example,
a backlog may be five minutes late while a worker took a poll a second ago.
A rising dispatch age across fresh scrapes means at least one running
scheduler has due work and no newer dequeue or claim return, even if
another scheduler is busy or a worker still owns a claim.

The gauge takes the maximum across running schedulers and has no connection
or workspace labels. It includes immediately eligible polls with no timestamp,
which the first gauge excludes. A drop can mean a claim moved, the remaining
polls were removed or rescheduled, or a scheduler stopped; it does not prove
that a provider ran. If the series is missing, don't treat it as zero.

Dead-letter depth adds the entries from running schedulers with the same
labels. After a connection recovers, or after its scheduler is stopped or
replaced, its old entries no longer contribute. A label with no remaining entries
reads zero for up to five minutes after its last positive scrape, then Pulse
omits the series. Neither zero nor an absent series proves collection is running;
compare with the poll result counters and freshness in the same window.

When expected results stop, check both claimed-poll gauges on successive scrapes.
`pulse_scheduler_claimed_poll_overdue_seconds` shows the longest overrun in
each stage. `pulse_scheduler_claimed_poll_count` shows how many claims are
still within budget and how many are overdue. Both use the same two stages:

- `waiting_for_slot`: a due poll left the scheduler queue but is still waiting
  for a process-wide worker slot (`POLL_TASK_WORKERS`). The budget starts at
  the poll's scheduled time. If the connection or check is removed while its
  claim is still waiting for a slot, the dispatcher releases the retired claim
  without starting provider setup or changing the `POLL_TASK_WORKERS` limit
  and moves on to another due target. An explicit replacement keeps its own
  due time, while a poll already admitted to `running` keeps its claim until
  it returns. Both local per-monitor workers and the process dispatcher also
  re-check claim retirement at the execution boundary before provider setup, so
  a target removed or replaced after dequeue or slot admission skips starting
  an obsolete poll while keeping the replacement's own schedule.
- `running`: a worker took the poll but has not returned, including task
  preparation, provider calls, rescheduling and recovery logging. A worker
  stays visible in this stage while occupied in panic recovery logging even
  after releasing its queue claim. When an already-admitted `running` poll
  returns after its monitor context or queue claim was retired, the worker
  releases its slot without starting another provider cadence read to plan a
  successor while keeping any explicit replacement's schedule intact. The budget
  starts at worker admission. An execution deadline can expire before the work
  actually returns.

For example, if `POLL_TASK_WORKERS` is 8 and the process-limited dispatcher is
in use, eight `running` claims (sum of both budget values) and a nonzero
`waiting_for_slot` count show that tracked workers occupy all eight slots
and at least one claim is waiting at that scrape. If only one running claim is
overdue, don't read the longest overdue duration as applying to all eight.
Waiting claims have their own budgets; when admitted they get a fresh running
budget. Without the process-wide limit, the running count spans all local
worker pools and should not be compared with a process slot limit.

### Check where polls are waiting

If you already scrape Pulse, graph the claimed poll counts during the same
window as the stopped readings. Match your Pulse scrape job and target.
This example selects PBS work. Remove the `instance_type` filter to compare
providers. Keep the `stage` and `budget` lines separate, including counts
that are still within budget:

```promql
pulse_scheduler_claimed_poll_count_by_type{
  job="pulse", instance="pulse-a.example:9091", instance_type="pbs"
}
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

This assumes default scrape labels (`honor_labels: false`). The 90-second
guard suits the [30-second scrape example](#-alerting-examples). Adjust it to
your scrape interval. Compare with `pulse_scheduler_queued_poll_overdue_seconds`
on the same target and only where scrapes are fresh.

If the per-type metric is missing on your build, use
`pulse_scheduler_claimed_poll_count` in the query and remove the
`instance_type` filter. You can still see whether work is waiting for a
slot or running, but not which kind of poll it is. If neither metric is
available, leave that distinction unknown and compare the connection's
[Scheduler Health results](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots).

| What you see | What you can conclude |
| --- | --- |
| Overdue queued work grows, with no claims of any type observed | Check whether work is being dispatched. The queue alone cannot identify the provider, and a scrape can miss short claims. |
| Overdue PBS claims in `waiting_for_slot` | PBS work left the queue but hasn't started. Check `running` counts for **all** types before judging worker occupancy. |
| Overdue PBS claims in `running` | A worker hasn't returned. The provider call, preparation and work after the call aren't separated by this count. |

The fixed type labels are `pve`, `pbs`, `pmg`, `availability`, and `unknown`.
On builds with the per-type metric, use
`pulse_scheduler_claimed_poll_count_by_type{budget="overdue"} > 0` to see
which scheduler task types are over budget. Keep the fresh-scrape checks
above when using this filter.
The counts cannot name a connection or workspace. To check the affected
connection, compare its recorded poll result and reading. A missing line or
scrape gap is unobserved, and a count returning to zero isn't a fresh reading.

If `pulse_scheduler_queued_poll_overdue_seconds` keeps rising but the claim
**counts** stay at zero in both stages and both budgets, overdue work remains
queued with no claim observed at those scrapes. Check worker admission rather
than treating zero claimed-poll age as a clean bill of health. A zero overdue
age alone can also mean workers have claims that are still within budget.
These are process-wide samples: they do not identify the affected workspace
or explain why a worker did not take the poll. A running scheduler's queue
remains visible even if its workers exit; once the scheduler itself stops,
its backlog no longer contributes to the queue gauges. A missing series is
not zero.

If expected poll results are not advancing, also check
`pulse_scheduler_poll_phase_age_seconds` and `pulse_scheduler_poll_phase_active`
on successive scrapes. Planning and claimed work measure different parts of
the poll path, and slow planning can coexist with an overdue queue:

- `planning`: ordinary cycles reading provider rosters, building a plan or
  queuing tasks.
- `post_plan`: ordinary cycles counting WebSocket clients, recording
  statistics or synchronizing alert state.
- `availability_planning`: separate saved Availability catalog planning; this
  does not occupy an ordinary slot.

On a single-monitor server, `planning` and `post_plan` counts adding up to two
on successive scrapes, with a rising age, show both slots occupied at those
samples. An old Availability plan with both ordinary counts at zero is not
ordinary slot saturation. On a multi-monitor server the counts are aggregated,
so they cannot show which monitor has both slots occupied.

For existing queries, `pulse_scheduler_poll_planning_age_seconds` still
reports the oldest planning pass of either kind. A rising age does not by
itself identify which plan is slow.
When a monitor is retired while a planning pass is reading rosters, Pulse
abandons the returned plan once cancellation is observed instead of queuing
tasks or running post-plan statistics and alert reconciliation, while keeping
the still-running pass visible in `pulse_scheduler_poll_planning_age_seconds`
until it returns. Availability check planning runs in its own single-slot
detached pass, so a slow Availability catalog read or blocked synchronous panic
recovery log write also keeps `pulse_scheduler_poll_planning_age_seconds`
rising until that pass returns and releases its slot, even while ordinary
provider poll cycles continue advancing. Use the phase gauges to separate
the two plans, then compare `pulse_monitor_poll_total` and
`pulse_monitor_poll_staleness_seconds` by `instance_type` to see what is still
returning results.
Zero means no active planning wait is measured at scrape time,
not that polling is healthy or that the watchdog heartbeat or alert rules ran.

If local Availability readings stop and the phase gauge returns to zero,
check `increase(pulse_scheduler_availability_roster_reads_total{result="error"}[10m])`
over fresh scrapes of the same Pulse server. An increase means Pulse could
not read the saved Availability catalog during planning. Check the server's
configuration storage rather than assuming no checks were configured.
Compare with `result="empty"` (the catalog was read but had no enabled local
checks, including when all enabled checks run on agents) and
`result="targets"` (the read found at least one enabled local check).
The counter spans all workspaces on that process; it exposes no workspace or
target identities. A read is not proof that any task was queued or a check ran.

Also check `pulse_scheduler_poll_post_plan_age_seconds` on successive scrapes.
If it rises, a cycle is still holding a slot after planning returned. It can
rise at the same time as the planning age: those gauges track the oldest cycle
in each phase, not the same cycle. Check post-planning work (counting
WebSocket clients, updating poll statistics, or synchronizing alert state)
before assuming a provider roster is blocked. The gauge cannot tell you
which operation is waiting. Cancellation does not clear it until the cycle
returns, and the poll-cycle count can advance before this work finishes.

Compare these gauges with the [result counters](#check-whether-polling-is-still-running).
A returned error waiting for its next retry is not overdue work. The gauges
are process-wide, not per connection, and the claimed-poll gauges do not
include tasks still in the queue. Zero does not prove polling is healthy,
and a missing series is not zero. These gauges do not measure agent reports
or rule evaluation, decide that a target is down, or send an alert.

### Check whether backoff still explains the wait

On fresh scrapes, check `pulse_scheduler_breaker_retry_seconds` for the
same expected connection as the poll results. A positive value means
the recorded deadline is still ahead. It can count down to zero with the
breaker still recorded as open: a scrape does not admit or run a poll.
An elapsed deadline means this breaker delay no longer explains the wait,
not that a worker is free or that collection recovered. Check poll
results and the overdue stages above before drawing that conclusion.
A missing series is not zero. Breaker series can outlive a removed
connection, so check only targets you still expect Pulse to poll.

Older exporters can keep reporting the last recorded positive value even
after the deadline. If using an older exporter or checking a connection
in a particular workspace, compare `instances[].breaker.retryAt` with
`updatedAt` for the same connection `key` in a
[saved scheduler snapshot](../api/SCHEDULER_HEALTH.md#-common-queries-jq).
A future deadline is the earliest time the breaker could allow a probe.
A missing deadline or a failed snapshot does not establish a retry or a
healthy connection. Allow for the normal poll interval before judging a gap.
Do not reset the breaker, change settings or restart Pulse to make a result appear.

## ⚡ Diagnostics Cache

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_diagnostics_cache_hits_total` | Counter | Cache hits. |
| `pulse_diagnostics_cache_misses_total` | Counter | Cache misses. |
| `pulse_diagnostics_refresh_duration_seconds` | Histogram | Refresh latency. |

These series are absent until diagnostics are first requested after Pulse starts.

## 🚨 Alert Lifecycle

Do not use `pulse_alerts_active` or `pulse_alerts_fired_total` to count open
alerts. They follow notifications, not alerts. Use the Alerts page or
`GET /api/alerts/active` instead.

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_alerts_active` | Gauge | `pulse_alerts_fired_total` minus `pulse_alerts_resolved_total`, by `level` and `type`. Repeat notifications raise it again, and an alert that closes without having been counted as fired lowers it, so it can be too high or below zero. |
| `pulse_alerts_fired_total` | Counter | Alerts passed on for notification, by `level` and `type`. Repeat notifications for the same alert count again. Nothing is counted while alert delivery is off, or while the alert is acknowledged, snoozed, muted or flapping. |
| `pulse_alerts_resolved_total` | Counter | Total alerts resolved by `type`. |
| `pulse_alerts_acknowledged_total` | Counter | Total alerts acknowledged. |
| `pulse_alerts_suppressed_total` | Counter | Alerts suppressed by `reason`. The only reason recorded is `flapping`. Quiet hours and notification rate limits are not counted here. |
| `pulse_alerts_rate_limited_total` | Counter | Reserved for alerts held back by rate limiting. Nothing records it yet, so it stays at 0. |
| `pulse_alert_duration_seconds` | Histogram | Time from alert fire to resolve (by `type`). |

### Check whether connection-alert checks are waiting

Provider polls can keep succeeding while Pulse waits for the connection
ledger or for a connection-alert check to finish. Compare
`pulse_monitor_connection_alert_check_age_seconds` on successive fresh
scrapes of the same Pulse server. A rising age shows an unfinished check,
even if the provider polls are still returning. It stays visible during
shutdown until the accepted check returns.

The gauge covers the periodic check for connection health alerts, not all
threshold rules or notification delivery. It does not identify a connection
or workspace, or say which part of the check is waiting. Zero means no
unfinished check was measured; it does not prove an eligible connection was
evaluated. A missing series is not zero.

Compare `pulse_monitor_connection_alert_observations_total` on the same
fresh scrapes and keep the provider lines separate. This counter advances
after the check returns for an enabled connection with an active, stale,
degraded, unreachable, or unauthorized observation. Pending, paused and
disabled connections do not count. A returned check can suppress an alert
under policy; it does not show that a rule fired, a resource threshold was
evaluated, or a notification was delivered. One connection on the same server
can advance its provider line while another is not observed. Use the affected
connection's own readings and alert state to verify its recovery.

### Check whether the notification-delivery warning can update

Compare `pulse_monitor_notification_delivery_health_check_age_seconds` on
successive fresh scrapes. A rising age means a check has not returned: it can
be waiting to read monitor state, waiting for an earlier check, reading queue
health, or applying the notification-delivery warning. This includes periodic
checks and immediate checks after a queue-health change, not pending timer
ticks. An evaluation that gets to the cadence check and skips the queue read
stops being measured when it returns. Polls and connection-alert checks can
still run while this age rises.

Zero means there is no measurable unfinished check, not that messages were
sent or that the warning reflects a recent check. A missing series is not
zero. This metric does not identify a destination or test its delivery.

### Check whether an open threshold alert was reevaluated

An alert can be evaluated again without firing or clearing. The lifecycle
metrics above do not count each evaluation. This check uses an already-open
threshold alert and does not require a Prometheus scrape.

1. On a standalone server, open `/api/alerts/active` on your own Pulse
   address in a new tab in the browser where you are already signed in. For
   example, if you open Pulse at `https://pulse.example.net`, use
   `https://pulse.example.net/api/alerts/active`. Keep any base path your
   proxy uses to serve Pulse. Use your existing session. If the endpoint
   refuses the request or shows a sign-in page instead of JSON, leave the
   check unobserved. Do not add a token to the URL or change access settings.
2. In the JSON list, find the affected alert. Privately note its `id`,
   `startTime` and `metricStatus.observedAt`. Also note when you received
   the response in UTC.
3. After allowing for the normal interval of that rule's polls or agent
   reports, reload the tab and note the same fields. Compare readings only
   from the same Pulse server and workspace. Match both `id` and
   `startTime`, since another firing of the same rule can reuse the ID.

Compare `metricStatus.observedAt` for that alert. If it moves forward during
your observation window, Pulse evaluated that threshold again. Record when
you receive each successful response in UTC. To count an evaluation in a
shared recovery window, the later `observedAt` must also fall within that
window and no later than the time you received the second response. Compare
the times as instants, including their timezone offsets. If the clocks are
not comparable, leave the timing unknown.

For example, if you are checking 12:00–12:05 UTC and the later response
shows an advance from 11:54 to 11:58 UTC, it shows a newer observation, not
an evaluation in the recovery window. An advance from 11:54 to 12:03 UTC
does show an evaluation in that window for the same firing.

The value does not have to change. A temperature alert can stay open at 78 °C
with an alert level of 80 °C and a clear level of 75 °C. `lastSeen` still dates
the last breach, even when the live `observedAt` advances.

If the time does not advance, the alert is missing, or there is no live
`metricStatus` (for example, just after a restart), this check does not
establish progress. It does not prove a stall either. A failed request is not
an empty alert list. This only checks the selected rule. A newer evaluation
does not date the agent or provider reading it used, verify other rules,
or show that a destination accepted a notification. If reporting the result,
share the times and whether they advanced under a private alias, not the
alert IDs, full JSON response or browser network export.
Do not change thresholds or cause an alert just to run this check.

## Operational Trust

Operational Trust metrics use closed low-cardinality labels. They never label
series with resource, operational-record, evidence, actor, provider-instance,
or notification-destination IDs.

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_operational_trust_observation_to_open_seconds` | Histogram | Time from the first canonical observation to an open operational record. |
| `pulse_operational_trust_open_to_notification_enqueue_seconds` | Histogram | Time from an open transition to durable notification enqueue. |
| `pulse_operational_trust_evidence_observations_total` | Counter | Evidence observations by bounded `source` and state (`current`, `stale`, `unknown`, `partial`, `unavailable`, `partial_permission`, `denied`, or `other`). |
| `pulse_operational_trust_identity_correlations_total` | Counter | Resource correlation outcomes (`attached`, `standalone`, `ambiguous`, `unresolved`, or `other`). |
| `pulse_operational_trust_protection_posture_evaluations_total` | Counter | Protection posture evaluations by state. |
| `pulse_operational_trust_protection_posture_evaluation_failures_total` | Counter | Posture evaluation failures by bounded reason. |
| `pulse_operational_trust_notification_delivery_total` | Counter | Transition-linked delivery outcomes (`queued`, `retry`, `sent`, `failed`, `dead_letter`, `cancelled`, or `other`). |
| `pulse_operational_trust_active_count_mismatch_total` | Counter | Detected disagreement between the canonical active records and attention projection. |
| `pulse_operational_trust_action_offers_total` | Counter | Action-offer projections by eligibility. |
| `pulse_operational_trust_action_verification_total` | Counter | Verification outcomes, including confirmed, contradicted, inconclusive, timed out, and not attempted. |

Example rollout alerts:

- `increase(pulse_operational_trust_active_count_mismatch_total[15m]) > 0`
- `increase(pulse_operational_trust_notification_delivery_total{outcome="dead_letter"}[15m]) > 0`
- `increase(pulse_operational_trust_action_verification_total{outcome=~"contradicted|timed_out"}[30m]) > 0`

## AI Runtime & Patrol

AI and Patrol metrics initialize lazily when the server records its first AI loop, Patrol, or attention observation. A missing series before Patrol runs is not a scrape failure.

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_ai_agentic_iterations_total` | Counter | Agentic LLM loop turns by `provider` and `model`. |
| `pulse_ai_strict_resolution_block_total` | Counter | Actions blocked because the target resource was not resolved, by `tool` and `action`. |
| `pulse_ai_routing_mismatch_block_total` | Counter | Operations blocked for targeting a parent host instead of a child resource, by `tool`, `target_kind`, and `child_kind`. |
| `pulse_ai_phantom_detected_total` | Counter | Detected phantom execution claims by `provider` and `model`. |
| `pulse_patrol_run_total` | Counter | Patrol runs by `trigger` and `type` (`full` or `scoped`). |
| `pulse_patrol_circuit_block_total` | Counter | Patrol runs blocked by the AI provider circuit breaker. |
| `pulse_patrol_finding_rejected_total` | Counter | Findings rejected by threshold validation, by `resource_type` and `metric`. |
| `pulse_patrol_investigation_outcome_total` | Counter | Patrol investigation completions by `outcome`. |
| `pulse_patrol_fix_verification_total` | Counter | Patrol fix verification results by `result`. |
| `pulse_patrol_triage_flags` | Histogram | Deterministic triage flags produced per Patrol run. |
| `pulse_patrol_triage_quiet_total` | Counter | Patrol runs recorded as quiet infrastructure with no triage flags and no active findings. |
| `pulse_patrol_scoped_dropped_total` | Counter | Scoped Patrol runs dropped because another run was already in progress. |
| `pulse_patrol_scoped_dropped_final_total` | Counter | Scoped Patrol runs permanently dropped after exhausting retries. |
| `pulse_patrol_stream_resume_outcome_total` | Counter | Patrol event-stream subscriber resume outcomes by `outcome`. |
| `pulse_patrol_stream_resync_reason_total` | Counter | Synthetic Patrol stream snapshots by `reason`. |
| `pulse_patrol_stream_replay_events_total` | Counter | Patrol stream events replayed to resuming subscribers. |
| `pulse_patrol_stream_replay_batch_size` | Histogram | Patrol stream replay batch size per subscriber sync. |
| `pulse_patrol_stream_subscriber_drop_total` | Counter | Patrol stream subscribers dropped by `reason`. |
| `pulse_patrol_attention_items` | Gauge | Current Patrol attention item count by canonical lifecycle `state`. |
| `pulse_patrol_attention_oldest_age_seconds` | Gauge | Age in seconds of the oldest active Patrol attention item. |
| `pulse_patrol_attention_acknowledgement_latest_seconds` | Gauge | Elapsed seconds from first observation to the newest current acknowledgement. |
| `pulse_patrol_calm_evaluation_timestamp_seconds` | Gauge | Unix timestamp of the latest canonical Patrol calm-day evaluation. |

## Database, Discovery & Access

Database and RBAC metrics initialize lazily on their first wrapped database or RBAC event. Discovery metrics register at startup.

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_db_query_duration_seconds` | Histogram | Wrapped SQLite query execution time by `database` and `operation`. |
| `pulse_db_slow_queries_total` | Counter | Wrapped database queries at or above 100 ms by `database` and `operation`. |
| `pulse_discovery_scans_total` | Counter | Network discovery scans by `result`. |
| `pulse_discovery_scan_duration_seconds` | Histogram | Network discovery scan duration in seconds. |
| `pulse_discovery_last_scan_servers` | Gauge | Servers found in the most recent discovery scan. |
| `pulse_discovery_last_scan_errors` | Gauge | Errors encountered in the most recent discovery scan. |
| `pulse_rbac_managers_active` | Gauge | Active tenant RBAC manager instances in cache. |
| `pulse_rbac_role_mutations_total` | Counter | RBAC role mutations by `action` (`create`, `update`, `delete`, `deprovision`, `assign`). |
| `pulse_rbac_integrity_checks_total` | Counter | RBAC integrity checks by `result` (`healthy`, `unhealthy`). |

## Hosted & Control Plane

Hosted-mode metrics initialize lazily on the Pulse server's `/metrics` listener when hosted signup, provisioning, or organization lifecycle endpoints run. Control-plane metrics are served on `pulse-control-plane`'s `/metrics` endpoint, which requires `CP_ADMIN_KEY` by default unless `CP_PUBLIC_METRICS=true` is explicitly set.

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_hosted_signups_total` | Counter | Total successful hosted signups. |
| `pulse_hosted_provisions_total` | Counter | Hosted tenant provisioning attempts by `status` (`success`, `failure`). |
| `pulse_hosted_lifecycle_transitions_total` | Counter | Hosted lifecycle transitions by `from_status` and `to_status` (`active`, `suspended`, `pending_deletion`). |
| `pulse_hosted_active_tenants` | Gauge | Current number of active hosted tenants. |
| `pulse_cp_tenants_by_state` | Gauge | Control-plane tenant count by lifecycle `state`. |
| `pulse_cp_webhook_requests_total` | Counter | Control-plane Stripe webhook requests by `event_type` and HTTP `status`. |
| `pulse_cp_webhook_duration_seconds` | Histogram | Control-plane Stripe webhook processing duration in seconds by `event_type`. |
| `pulse_cp_health_check_results_total` | Counter | Control-plane tenant health check results by `result` (`healthy`, `unhealthy`). |
| `pulse_cp_provisioning_total` | Counter | Control-plane provisioning attempts by `outcome`. |

## Unified Agent Metrics (`127.0.0.1:9191/metrics`)

The `pulse-agent` binary exposes its own Prometheus endpoint on each monitored host, separate from the Pulse server listener on port `9091`. By default it binds to `127.0.0.1:9191` and can be changed with `--health-addr` or disabled with `--health-addr ""` or `PULSE_HEALTH_ADDR=off` (see [Agent Security](../AGENT_SECURITY.md#agent-privilege-model)).

| Metric | Type | Description |
| :--- | :--- | :--- |
| `pulse_agent_info` | Gauge | Agent metadata labeled by `version`, `host_enabled`, `docker_enabled`, and `kubernetes_enabled`. |
| `pulse_agent_up` | Gauge | Agent liveness (`1` = up, `0` = down). |
| `pulse_agent_module_enabled` | Gauge | Whether each agent `module` is configured to run (`1` or `0`). |
| `pulse_agent_module_ready` | Gauge | Whether each configured agent `module` initialized successfully (`1` or `0`). |
| `pulse_agent_destination_configured` | Gauge | Configured Pulse report destinations by `module`, `destination`, and `role`. |
| `pulse_agent_destination_delivery_up` | Gauge | Last recorded report send outcome (`1` for success, `0` for failure), by `module`, `destination`, and `role`. |
| `pulse_hostagent_command_approval_grant_rejections_total` | Counter | Approval-required commands rejected by the host agent due to invalid approval grants, by `reason`. |

### Check report delivery from the agent side

On the **agent's** scrape target, match the expected `module`, `destination`
and `role`. A successful scrape, an enabled or ready module, and a configured
destination are not evidence that a report reached Pulse. An observer can
continue receiving reports while the primary cannot, so don't combine their
delivery gauges.

The delivery gauge has no timestamp and a fresh scrape can repeat an old
outcome. A missing delivery series alongside a configured destination can mean
no outcome has been recorded yet. In particular, the host module does not update
this gauge while flushing its buffer. A successful buffered send can leave the
gauge at `0` until a fresh report succeeds. Neither a steady `1` nor a steady
`0` tells you how many reports got through in the window.

Compare that destination's
[server-side report results](#check-whether-agent-requests-finished), the sending
agent's existing log if available, and the same machine's or runtime's readings
on that Pulse server. Keep backlog delivery separate from fresh samples. Do not
re-enrol the agent or send a report just to change the gauge.

## 🚨 Alerting Examples

**Expected Pulse scrape unavailable.** Pair the examples below with a
separate alert for each Pulse server you expect Prometheus to scrape. The
other rules deliberately return no result for a target when it has no
fresh successful scrape. A firing alert can clear as a result. Without a
separate check, that can look like recovery even though Prometheus can
no longer see the server's metrics.

Replace both example labels with the target's actual `up` labels:

```promql
group by (job, instance) (
  (up{job="pulse", instance="pulse-a.example:9091"} == 0)
  or (time() - timestamp(up{job="pulse", instance="pulse-a.example:9091"}) >= 90)
  or absent(up{job="pulse", instance="pulse-a.example:9091"})
)
```

The first branch catches a failed scrape. The second catches an old sample
that Prometheus is still returning, even if it says `up = 1`. The last
catches a missing series, including when the target disappears from scrape
configuration. Keep the exact target match: another Pulse server in the
same job must not hide a missing server. Update the expected target if you
move or intentionally retire it. Grouping keeps only `job` and `instance` and
returns 1 in each failure case. Extra scrape labels such as `environment`
are present on the failed or stale sample but are not restored by `absent()`.
Keeping the same alert labels prevents a scrape disappearing from restarting
the alert's pending timer when the outage is continuous.

The 90-second threshold is an example for a 30-second scrape interval. Use
the same age limit in this check and the fresh-scrape guards below. A fresh
successful scrape clears this condition, but does not prove polls, agent
reports or alert evaluation have recovered. This rule also cannot notify you
if Prometheus itself stops evaluating. Monitor Prometheus separately.

**High share of Pulse HTTP 5xx responses.** This example fires when more than
5% of requests recorded by a Pulse target over the last five minutes returned
5xx. Replace `job="pulse"` with your scrape job. Both sides use the same
request counter and aggregate by scrape target, so neither a busy peer nor
frequent client-side 4xx responses will be counted as this target's server
errors. Apply `rate()` before summing so Prometheus handles counter resets
in each series.

```promql
(
  sum by (job, instance) (
    rate(pulse_http_requests_total{job="pulse", status=~"5[0-9][0-9]"}[5m])
  )
  /
  sum by (job, instance) (
    rate(pulse_http_requests_total{job="pulse"}[5m])
  )
  > 0.05
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

The 90-second sample age limit is an example for a 30-second scrape interval.
Adjust it to your interval and allow for normal scrape delays. Without this
limit, Prometheus can reuse an old `up = 1` sample and still evaluate the
five-minute error ratio after scrapes stop. Use the separate expected-scrape
check above. If the 5xx alert
disappears during a scrape gap, that does not mean the errors stopped.

This is a percentage threshold, not 0.05 errors per second. On a low-traffic
server, a single error can exceed it once the series has enough samples.
Choose a threshold and duration that fit your traffic. A 5xx series that has
not been emitted yet or has too few samples does not produce an alert, and
zero request rate does not give a meaningful percentage.
The query sees only responses recorded by Pulse, not errors generated by a
reverse proxy or evidence that polling and alert evaluation are progressing.

**Overdue node poll with a recorded success.** On v6.10.0, Pulse recalculates
the age of the last success at each scrape, even when polling has stopped.
Use that age directly so a difference between the Pulse and Prometheus clocks
doesn't hide a late poll or make a recent one look overdue. Replace
`job="pulse"` with your scrape job and adjust the 300-second threshold to
your poll cadence and retry delays.

```promql
(
  pulse_monitor_node_poll_staleness_seconds{job="pulse"} > 300
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

Matching on `(job, instance)` assumes Prometheus's default
`honor_labels: false`, where `instance` is the Pulse scrape target and
`exported_instance` is the monitored connection. If you set
`honor_labels: true` or relabel `instance`, join on your scrape-target labels
instead. Keep the fresh-scrape checks so a cached overdue sample doesn't keep
the alert firing while Pulse is unobserved. If the alert disappears during a
scrape gap, check the **Expected Pulse scrape unavailable** alert above
rather than treating it as recovery. Paused or removed nodes can keep their last
success until Pulse restarts, so check that the node is still meant to be
polled. If two workspaces share the same connection type, connection name
and node name, a fresh poll in one can keep this alert quiet for both.
Treat it as a signal for the shared series, not as a per-workspace alert.

This alert cannot fire before the first successful poll because `-1` is below
the threshold. If the Pulse scrape is fresh but an expected
node is absent from this alert, look at that node's
`pulse_monitor_node_poll_staleness_seconds` series. For the whole connection,
use `pulse_monitor_poll_staleness_seconds`. A value of `-1` means Pulse recorded
a failure but has not recorded a success. Check the connection's most recent
failure in **Scheduler Health**. An absent age series is different: there is
no poll result visible in the scrape for that source. Compare the expected
connection and node with the [poll and scrape checks](#check-whether-polling-is-still-running)
above. Do not treat either case as a recent successful poll.

On an older Pulse version whose age gauge only updates when a result is
recorded, use
`time() - pulse_monitor_node_poll_last_success_timestamp{job="pulse"} > 300`
with both fresh-scrape guards, and only if the two hosts' clocks agree closely
enough for your threshold. With that expression a cached timestamp otherwise
keeps ageing in Prometheus during a scrape gap.

**Scheduled polls still waiting in the queue.** The node-age alert needs a
recorded success. On a Pulse build that exposes
`pulse_scheduler_queued_poll_overdue_seconds`, this separate alert can catch a
scheduled poll waiting to be taken even before its first result. Replace
`job="pulse"` with your scrape job and choose a threshold that allows for
ordinary scheduling delays. The example uses five minutes.

```promql
(pulse_scheduler_queued_poll_overdue_seconds{job="pulse"} > 300)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

This is one alert per Pulse scrape target, not per connection or workspace.
The age starts at the scheduled time, so a retry that isn't due yet doesn't
count. Once a worker or dispatcher takes a poll, it leaves this queue even
if it hasn't completed. While the alert is firing, check
`pulse_scheduler_claimed_poll_count` on that same target to distinguish
overdue queued work with no claim observed from overdue queued work alongside
[claimed polls](#-scheduler-health). To alert specifically on a due
backlog with no recent dequeue or claim return, rather than any wait past a
scheduled time, use the **Due polls no longer being dispatched** example
below. A missing series is not a zero count.

Keep the expected-scrape alert above. This queue alert can also clear if the
scheduler stops or the overdue poll leaves the queue without a new result.
Check the affected connection's [poll results in Scheduler Health](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
before treating a cleared alert as recovery.

**Due polls no longer being dispatched.** On builds that expose
`pulse_scheduler_due_poll_dispatch_idle_seconds`, this example fires when a
running scheduler has had due polls for more than 240 seconds without taking
one or getting a claim back. The queue alert above fires for any backlog past
its scheduled time, including one that workers are still working through. This
one fires when at least one scheduler's due backlog has stopped moving,
even if others are still making progress. Replace `job="pulse"` with
your scrape job and keep both fresh-scrape guards.

```promql
(pulse_scheduler_due_poll_dispatch_idle_seconds{job="pulse"} > 240)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

The 240 seconds match the point at which Pulse's own external watchdog treats
dispatch as stopped with default settings: the poll timeout plus a two-minute
grace. The poll timeout is twice the connection timeout (60 seconds by
default, or `CONNECTION_TIMEOUT`), at least 90 seconds and at most
`MAX_POLL_TIMEOUT` (three minutes by default). If you changed either setting,
use your poll timeout plus 120 seconds.

A low value at one scrape does not show that workers are keeping up. A value
of `0` can mean no due work, newly due work, or a just-reset clock. A dequeue
or claim return can reset the clock while a backlog remains. Compare successive
fresh scrapes and check poll results before judging progress. A missing series
on an older build is not zero. The gauge spans all schedulers in one Pulse
process and has no connection or workspace labels, so use
[Scheduler Health](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots) to
find the affected connection. If the alert clears, check for a new successful
poll before treating it as recovery, because a stopped scheduler also drops
out of this gauge.

**Claimed polls still waiting or running.** A poll can leave the queue and
remain unfinished even if dispatch continues and there has never been a
successful result. On builds that expose the claimed-poll age, alert when
a claim has stayed beyond its own time budget. Replace `job="pulse"` with
your scrape job. The example allows an additional 120 seconds **after**
the budget expires, not 120 seconds from the start of the poll.

```promql
(pulse_scheduler_claimed_poll_overdue_seconds{job="pulse"} > 120)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

Keep `stage` in the alert labels. `waiting_for_slot` means the dispatcher has
taken a due poll but it has not started. `running` means a worker took it but has
not returned, even if its deadline expired. Compare the
[counts by stage and provider](#-scheduler-health) on the same target.
Use [the claimed-poll graph](#check-where-polls-are-waiting) to compare those
stages during an incident.
The age is the oldest overrun in that stage across the Pulse process, not the
duration of every claim or evidence that a specific connection failed.

If the alert clears, check **Expected Pulse scrape unavailable** first. A
fresh scrape with no overdue claim can mean work returned, moved to another
stage, or was abandoned. Check for a new poll result and a fresh reading from
the affected connection before counting recovery. A missing series is not zero.

**Circuit breaker open.** Replace `job="pulse"` with your scrape job and keep
the same fresh-scrape guard so a cached sample does not keep an old breaker
alert firing. A scrape failure or gap can clear the alert without closing the
breaker. Check the **Expected Pulse scrape unavailable** alert before treating
a cleared breaker alert as recovery. Once scrapes resume, check for a new
successful poll of that connection rather than relying on the breaker alert
alone.

```promql
(
  pulse_scheduler_breaker_state{job="pulse"} == 2
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

Matching on `(job, instance)` uses the same default `honor_labels: false`
assumption as above. Scraping does not advance the circuit breaker: an open
breaker stays at `2` even after `pulse_scheduler_breaker_retry_seconds` reaches
zero until the scheduler runs a probe, and a closed (`0`) or missing series
does not mean polling is running if the scheduler itself has stalled. Breaker
series can also outlive paused or removed connections until Pulse restarts, so
scope alerts to connections you still expect Pulse to poll. See
[Check whether backoff still explains the wait](#check-whether-backoff-still-explains-the-wait).

**Wedged agent report application.** On builds that expose
`pulse_monitor_agent_report_apply_age_seconds`, this example fires when the
oldest unfinished Host, Docker (including Podman), or Kubernetes agent report
apply has been running for more than 180 seconds, matching the three-minute
threshold used by Pulse's external watchdog. Replace `job="pulse"` with your
scrape job and keep both fresh-scrape guards so a cached sample does not keep
the alert firing while Pulse is unobserved.

```promql
(
  pulse_monitor_agent_report_apply_age_seconds{job="pulse"} > 180
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

If this alert disappears during a scrape gap, check the **Expected Pulse scrape
unavailable** alert above before treating it as recovery. A value of `0` means
no agent report apply is currently in flight, not that agents are reporting or
that an earlier apply succeeded. Because the gauge has no labels and spans all
workspaces served by that process, it cannot identify which agent is stuck, and
it does not cover Proxmox registration checks. Compare it with
[server-side agent request counters](#check-whether-agent-requests-finished)
and readings from the affected agent to verify recovery.

**Stalled connection-alert check.** On builds that expose
`pulse_monitor_connection_alert_check_age_seconds`, this example fires when the
oldest unfinished periodic connection-alert check has been running for more than
120 seconds. Adjust the threshold to suit your scrape interval, replace
`job="pulse"` with your scrape job, and keep both fresh-scrape guards so a
cached sample does not keep the alert firing while Pulse is unobserved.

```promql
(
  pulse_monitor_connection_alert_check_age_seconds{job="pulse"} > 120
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

If this alert disappears during a scrape gap, check the **Expected Pulse scrape
unavailable** alert above before treating it as recovery. A value of `0` means
no connection-alert check is currently in flight, not that an eligible
connection was evaluated, and a missing series is not zero. Because the gauge
has no labels and spans all workspaces served by that process, it cannot
identify a connection or workspace. See
[Check whether connection-alert checks are waiting](#check-whether-connection-alert-checks-are-waiting).

**Stalled notification delivery-health check.** On builds that expose
`pulse_monitor_notification_delivery_health_check_age_seconds`, this example
fires when the oldest unfinished notification delivery-health check has been
running for more than 120 seconds. Periodic checks are throttled to every 5
minutes while queue-health transitions trigger immediate checks, so adjust the
threshold to suit your scrape interval, replace `job="pulse"` with your scrape
job, and keep both fresh-scrape guards.

```promql
(
  pulse_monitor_notification_delivery_health_check_age_seconds{job="pulse"} > 120
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

If this alert disappears during a scrape gap, check the **Expected Pulse scrape
unavailable** alert above before treating it as recovery. A value of `0` means
no delivery-health check is currently in flight, not that notifications were
sent or that the warning reflects a recent check, and a missing series is not
zero. Because the gauge has no labels, it does not identify a destination or
test its delivery. See
[Check whether the notification-delivery warning can update](#check-whether-the-notification-delivery-warning-can-update).

**Unfinished PBS backup-history scan.** On builds that expose
`pulse_monitor_pbs_backup_scan_age_seconds`, this example fires when the oldest
unfinished background PBS backup-history scan has been open for more than 360
seconds, past its five-minute scan deadline. Replace `job="pulse"` with your
scrape job and keep both fresh-scrape guards so a cached sample does not keep the
alert firing while Pulse is unobserved.

```promql
(
  pulse_monitor_pbs_backup_scan_age_seconds{job="pulse"} > 360
)
and on (job, instance) (up{job="pulse"} == 1)
and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)
```

If this alert disappears during a scrape gap, check the **Expected Pulse scrape
unavailable** alert above before treating it as recovery. A value of `0` means
no background PBS backup-history scan is currently active, not that one ran,
finished successfully, or collected every snapshot, and a missing series on an
older build is not zero. Because the gauge spans all workspaces in one Pulse
process and has no connection, datastore or namespace labels, it cannot
identify which PBS connection or stage is occupied. While it fires, compare
`pulse_monitor_pbs_backup_scan_active` with foreground PBS polls as described
in [Check whether a PBS backup-history scan is still running](#check-whether-a-pbs-backup-history-scan-is-still-running),
and check the [affected connection and expected snapshot](../api/SCHEDULER_HEALTH.md#check-backup-history-separately)
before treating a cleared alert as recovery.
