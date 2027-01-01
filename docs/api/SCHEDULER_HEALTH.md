# 🩺 Scheduler Health API

**Endpoint**: `GET /api/monitoring/scheduler/health`
**Auth**: Required. Use a signed-in Pulse browser or an API token with
`monitoring:read` in a private header file (other tokens receive HTTP `403`);
do not copy a session cookie or token into a command.

Returns a snapshot of polling, including queue state, circuit breakers, and
dead-letter tasks. `enabled: false` means adaptive timing is off. Configured
connections can still poll at fixed intervals, and their queue and results still
appear here. Neither `enabled` nor the queue depth is a health verdict.

## 📦 Response Format

```json
{
  "updatedAt": "2025-10-20T13:05:42Z",
  "enabled": true,
  "queue": {
    "depth": 7,
    "dueWithinSeconds": 2,
    "perType": { "pve": 4, "pbs": 3 },
    "oldestOverdueSeconds": 90
  },
  "deadLetter": {
    "count": 1,
    "tasks": [
      {
        "instance": "pbs-main",
        "type": "pbs",
        "nextRun": "2025-10-20T13:06:40Z",
        "lastError": "connection timeout",
        "failures": 5
      }
    ]
  },
  "breakers": [
    {
      "instance": "pve-a",
      "type": "pve",
      "state": "half_open",
      "failures": 3,
      "retryAt": "2025-10-20T13:06:15Z"
    }
  ],
  "staleness": [
    {
      "instance": "pve-a",
      "type": "pve",
      "lastSuccess": "2025-10-20T13:05:10Z",
      "score": 0.12
    }
  ],
  "instances": [
    {
      "key": "pve::pve-a",
      "type": "pve",
      "displayName": "Pulse PVE Cluster",
      "instance": "pve-a",
      "connection": "https://pve-a:8006",
      "pollStatus": {
        "lastSuccess": "2025-10-20T13:05:10Z",
        "lastError": {
          "at": "2025-10-20T13:05:40Z",
          "message": "connection timeout",
          "category": "transient"
        },
        "consecutiveFailures": 2,
        "firstFailureAt": "2025-10-20T13:05:20Z"
      },
      "breaker": {
        "state": "half_open",
        "retryAt": "2025-10-20T13:06:15Z",
        "failureCount": 3,
        "since": "2025-10-20T12:58:10Z",
        "lastTransition": "2025-10-20T13:05:40Z"
      },
      "deadLetter": {
        "present": false,
        "reason": "",
        "retryCount": 0
      },
      "warnings": []
    }
  ]
}
```

## 🔍 Key Fields

### Instances (`instances`)
The scheduler's record of each connection's recent poll results. It covers Proxmox VE, Proxmox Backup Server, Proxmox Mail Gateway and Availability checks. TrueNAS and vSphere connections have no row here. Check their status in **Settings → Infrastructure**. For Availability checks, Scheduler Health describes every enabled check from one catalog snapshot, including remote-only checks run by external agents, without reloading the catalog to look up local-only tasks.

*   **`pollStatus`**: `lastSuccess` timestamp, the current outstanding `lastError` if present, and `consecutiveFailures`. A complete success clears the error. A partial read can record both a success and a `partial` error with no consecutive failures. Proxmox VE startup and reconnect construction failures populate `pollStatus`, breaker state, and staleness tracking immediately. TrueNAS and VMware pollers drop explicit shutdown cancellations without fabricating poll failures while still reporting genuine poll timeouts, and fence in-flight completions against active provider ownership so deleted, paused, or unreadable-config fail-closed connections cannot resurrect cached state or overwrite a replacement provider.
*   **`breaker`**: `state` (`closed`/`open`/`half_open`), `retryAt` next retry, `since` state start, `lastTransition` timestamp.
*   **`deadLetter`**: `present` flag, `reason` (`permanent_failure` or
    `max_retry_attempts`),
    `retryCount`, `lastAttempt` (when Pulse last recorded a terminal failure
    for this entry) and the recorded `nextRetry`. The retry time does not schedule
    a poll. When a later scheduled result succeeds, Pulse removes the terminal
    entry. A partial read can clear that entry and still leave a
    `pollStatus.lastError` with category `partial`.
*   **`warnings`**: Problems that do not fail the poll, such as a Proxmox VE
    token without permission to read backups. Empty when there are none.

### Top-Level Queue and DLQ
*   **`queue`**: Snapshot of the active task queue (depth + per-type counts).
    `dueWithinSeconds` counts tasks due now or within 12 seconds. It is not a
    duration. `oldestOverdueSeconds` is how far past its scheduled time the
    most overdue timestamped poll still in the queue was at capture. Zero
    means none was past its scheduled time. It does not count future work
    (including a future scheduled retry), claimed work or dead-letter entries.
    Deleting a saved availability check retires its queued poll on catalogue
    refresh without disturbing unrelated providers, while a failed catalogue
    read leaves existing scheduled work unchanged.
*   **`deadLetter`**: Aggregate DLQ summary plus up to 25 queued tasks.

### Optional Summaries
*   **`breakers`**: Only breakers that are not in default `closed`/zero-failure state.
*   **`staleness`**: Snapshot of staleness scores (if the tracker is enabled).
    Each score ages from the row's own `lastSuccess` in this monitor, from
    zero just after success to one at the tracker's maximum staleness window.
    A recorded error with no successful poll also scores one. A success from
    a same-named connection monitored elsewhere does not change this row.

## 🛠️ Common Queries (jq)

For a one-off check, open `/api/monitoring/scheduler/health` in your signed-in
browser on that same Pulse instance. For curl, first prepare the private header
file from [API authentication](../API.md#api-token-recommended), using a token
with `monitoring:read` and only the other access your monitoring task needs. The recipe requires curl
7.55 or later and jq. It makes one read-only request and keeps its response in
a new private directory:

```bash
(
  set -eu
  umask 077
  snapshot_dir="$(mktemp -d "${TMPDIR:-/tmp}/pulse-scheduler.XXXXXX")"
  snapshot="$snapshot_dir/health.json"
  requested_at="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  status="$(curl --disable --silent --connect-timeout 5 --max-time 15 \
    --header "@$HOME/.config/pulse/api-header" --output "$snapshot" \
    --write-out '%{http_code}' http://127.0.0.1:7655/api/monitoring/scheduler/health)" || {
    printf 'Scheduler snapshot unavailable (curl exit %s). No poll result.\n' "$?" >&2
    exit 1
  }
  received_at="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  case "$status" in
    200) ;;
    401|403)
      printf 'Scheduler snapshot unavailable (HTTP %s). Check access to this Pulse instance.\n' "$status" >&2
      exit 1 ;;
    *)
      printf 'Scheduler snapshot unavailable (HTTP %s). No poll result.\n' "$status" >&2
      exit 1 ;;
  esac
  if ! jq -es 'length == 1 and (.[0] | type == "object" and
    (.updatedAt | type == "string" and length > 0) and
    (.enabled | type == "boolean") and
    (.deadLetter.count | type == "number") and (.queue.depth | type == "number") and
    (.instances | type == "array" and all(.[];
      (.key | type == "string" and length > 0) and
      (.pollStatus | type == "object")) and
      (map(.key) | length == (unique | length))))' "$snapshot" >/dev/null 2>&1; then
    printf 'Scheduler snapshot unavailable. The response was not a scheduler snapshot.\n' >&2
    exit 1
  fi
  printf 'Requested (UTC): %s\nReceived (UTC): %s\n' \
    "$requested_at" "$received_at" >"$snapshot_dir/request-times.txt"
  printf 'Saved scheduler snapshot: %s\nRequest times: %s\n' \
    "$snapshot" "$snapshot_dir/request-times.txt"
)
```

The loopback URL is only for curl running on the Pulse host. Elsewhere, use your
Pulse HTTPS URL with certificate verification enabled, never `--insecure`.
Keep `--disable` first to ignore curl configuration that could enable trace
output. A 401 or 403 is an access failure on this request, not a poll failure.
A redirect, other non-200 status, curl error or unexpected response leaves no
snapshot to compare. Do not use a partial file or treat it as an empty queue.
Only continue if the recipe prints **Saved scheduler snapshot**. A response
with missing or duplicate connection keys or missing poll status objects
is not usable. An empty instance list can be valid, but does not show that
an expected connection is polling. Do not enable verbose or trace output or
share the header file.

Use the printed filename in the following local queries. They make no further
requests. Keep the raw response private: it includes infrastructure names,
addresses and error text; redact these before sharing selected observations.
`request-times.txt` stays beside that snapshot and records the client's clock
just before the request and after curl has received the response. Keep it
with the private snapshot. It does not record the time a poll ran.
`updatedAt` is when Pulse started assembling the snapshot, not when it
finished or when the last successful poll ran. The response reads different
parts of the scheduler in sequence.
Use the per-connection timestamps to check for progress. Do not enable adaptive
polling or restart Pulse just to collect this evidence.

**Summarise the Snapshot:**
```bash
snapshot='/absolute/path/to/health.json' # use the printed filename
jq '{updatedAt, enabled, queueDepth: .queue.depth, deadLetterCount: .deadLetter.count,
  oldestQueuedOverdueSeconds: .queue.oldestOverdueSeconds,
  instanceCount: (.instances | length)}' "$snapshot"
```

**Find incomplete and failed polls:**

A poll can record a new `lastSuccess` and still leave a `partial` error.
Pulse reached the connection, but some readings were unavailable. The
consecutive failure count is zero in this case. Check which read failed in
your private snapshot rather than treating the whole connection as down.

```bash
snapshot='/absolute/path/to/health.json' # use the printed filename
jq '.instances[] | select(.pollStatus.lastError != null or .pollStatus.consecutiveFailures > 0) |
  {key, lastSuccess: .pollStatus.lastSuccess, failures: .pollStatus.consecutiveFailures,
   lastErrorAt: .pollStatus.lastError.at, lastErrorCategory: .pollStatus.lastError.category}' "$snapshot"
```

No rows means the listed connections have no recorded poll error or consecutive
failure in this snapshot. It does not show that their polls have run. Compare
the last-success timestamps over the connection's normal poll interval.
For Proxmox Backup Server, [check the affected reading](#pbs-reachability-is-not-complete-collection)
before counting newer contact as restored collection. Older builds can record
a partial PBS poll without a `lastError` here.

**Check Dead Letter Queue:**
```bash
snapshot='/absolute/path/to/health.json' # use the printed filename
jq '.instances[] | select(.deadLetter.present) |
  {key, reason: .deadLetter.reason}' "$snapshot"
```

**Find open or half-open breakers:**

```bash
snapshot='/absolute/path/to/health.json' # use the printed filename
jq '.instances[] | select(.breaker.state == "open" or .breaker.state == "half_open") |
  {key, state: .breaker.state}' "$snapshot"
```

An open breaker can defer a poll. A half-open breaker has admitted a probe,
but does not tell you whether it finished. A missing or unknown breaker state
is not an open breaker. An empty list only means neither state was reported in
the returned rows. [Compare poll results below](#compare-two-poll-snapshots) to
check whether the expected connection is present and its polls are progressing.

### Compare two poll snapshots

Use two snapshots from the affected workspace on the same running Pulse
instance. Keep each capture with a private note of which workspace it came
from. The saved response has no workspace identifier, and the query joins by
connection key alone. For example, `pbs::backup` can refer to different
connections in two workspaces. A newer success from the other workspace can
look like recovery. If you cannot confirm the workspace of either capture, or
the connection was replaced under the same name, don't use that pair to judge
whether the original connection recovered.

Allow enough time for the connection's normal poll interval and any retry
delay. If a snapshot request times out, keep that result and stop rather than
repeatedly requesting it. Put the earlier capture first. The query works even
if the row order changes. It leaves out addresses and error messages. Keep its
output private too: the connection keys can include names.

If a particular connection stopped updating, set `PULSE_EXPECTED_POLL_KEY`
to its exact key from an earlier known-good snapshot, for example
`pbs::backup`. The comparison will include that key even if it is absent from
both captures, without filtering out any other connection. Leave it unset
for a comparison of just the rows returned by the two captures.

If you're checking whether polling, agent reports and alerts recovered together,
set `PULSE_WINDOW_START_UTC` and `PULSE_WINDOW_END_UTC` to both ends of the
same [observation window](../monitoring/METRICS_DATA_FLOW.md#check-what-is-still-moving)
in RFC 3339 format. Replace the example times below. Leave both variables
unset if the clocks cannot be compared or you are only comparing two requests.

```bash
earlier='/absolute/path/to/earlier/health.json'
later='/absolute/path/to/later/health.json'
# Optional, for example:
# PULSE_WINDOW_START_UTC='2026-10-03T12:01:00Z'
# PULSE_WINDOW_END_UTC='2026-10-03T12:05:00Z'
jq -ne --slurpfile earlier "$earlier" --slurpfile later "$later" \
  --arg expected "${PULSE_EXPECTED_POLL_KEY:-}" \
  --arg start "${PULSE_WINDOW_START_UTC:-}" --arg end "${PULSE_WINDOW_END_UTC:-}" '
  def snapshot:
    if length == 1 and (.[0] | type == "object" and
      (.updatedAt | type == "string" and length > 0) and
      (.enabled | type == "boolean") and
      (.instances | type == "array" and all(.[];
        (.key | type == "string" and length > 0) and (.pollStatus | type == "object"))))
    then .[0] else error("Expected one saved scheduler snapshot per file") end;
  # Go timestamps can carry a UTC offset and up to nine fractional digits.
  # Keep nanoseconds separate from epoch seconds to retain their precision.
  def instant:
    (capture("^(?<second>[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\\.(?<fraction>[0-9]{1,9}))?(?:Z|(?<sign>[+-])(?<hours>[01][0-9]|2[0-3]):(?<minutes>[0-5][0-9]))\\z")
      // error("Expected an RFC 3339 timestamp")) |
    (.second + "Z") as $stamp |
    ($stamp | fromdateiso8601) as $seconds |
    if ($seconds | todateiso8601) != $stamp then error("Invalid calendar date") else . end |
    ((.hours // "0" | tonumber) * 3600 + (.minutes // "0" | tonumber) * 60) as $offset |
    [$seconds - (if .sign == "-" then -$offset else $offset end),
     (((.fraction // "") + "000000000")[:9] | tonumber)];
  def capture_time:
    try instant catch error("Invalid RFC 3339 capture time in updatedAt");
  def movement($before; $after):
    ($before | try instant catch null) as $old |
    ($after | try instant catch null) as $new |
    if ($before != null and $old == null) or ($after != null and $new == null) then "unreadable"
    elif $old == null and $new == null then "not_recorded"
    elif $old == null then "appeared"
    elif $new == null then "disappeared"
    elif $new > $old then "advanced"
    elif $new < $old then "backward"
    else "unchanged" end;
  def timing($movement; $value; $first; $second):
    if $movement != "appeared" and $movement != "advanced" then null
    else ($value | instant) as $when |
      if $when <= $first then "at_or_before_first_start"
      elif $when <= $second then "between_starts"
      else "after_second_start" end
    end;
  def observation_window:
    if $start == "" and $end == "" then null
    else (try [($start | instant), ($end | instant)]
          catch error("Provide both observation window times in RFC 3339 format")) as $bounds |
      if $bounds[0] >= $bounds[1]
      then error("The observation window start must be before its end")
      else $bounds end
    end;
  def in_window($movement; $value; $bounds):
    if $movement != "appeared" and $movement != "advanced" then null
    else ($value | instant) as $when |
      if $when < $bounds[0] then "before_window"
      elif $when > $bounds[1] then "after_window"
      else "within_window" end
    end;
  def by_key:
    INDEX(.instances[]; .key) as $rows |
    if ($rows | length) == (.instances | length)
    then $rows else error("Duplicate connection key in a snapshot") end;
  def poll:
    if . == null then null else .pollStatus |
      {lastSuccess, lastErrorAt: .lastError.at, lastErrorCategory: .lastError.category,
       consecutiveFailures}
    end;
  def retry_context:
    if . == null then null else
      {breaker: {state: .breaker.state, retryAt: .breaker.retryAt},
       deadLetter: {present: .deadLetter.present, lastAttempt: .deadLetter.lastAttempt,
                    nextRetry: .deadLetter.nextRetry}}
    end;
  def breaker_transition($before; $after; $window):
    if $before == null or $after == null then null
    else $before.breaker.lastTransition as $old |
      $after.breaker.lastTransition as $new |
      movement($old; $new) as $movement |
      {earlier: $old, later: $new, movement: $movement}
      + (if $window == null then {} else {window: in_window($movement; $new; $window)} end)
    end;
  ($earlier | snapshot) as $a | ($later | snapshot) as $b |
  ($a.updatedAt | capture_time) as $first | ($b.updatedAt | capture_time) as $second |
  if $first >= $second
  then error("Use two different capture times, with the earlier one first") else . end |
  observation_window as $window |
  ($a | by_key) as $old | ($b | by_key) as $new |
  {earlier: ($a | {updatedAt, enabled}), later: ($b | {updatedAt, enabled}),
   oldestQueuedOverdueSeconds: {earlier: $a.queue.oldestOverdueSeconds, later: $b.queue.oldestOverdueSeconds},
   polls: [((($old + $new | keys) + (if $expected == "" then [] else [$expected] end))
     | unique[]) as $key |
     ($old[$key] | poll) as $before | ($new[$key] | poll) as $after |
     (if $before == null or $after == null then null else
       {lastSuccess: movement($before.lastSuccess; $after.lastSuccess),
        lastErrorAt: movement($before.lastErrorAt; $after.lastErrorAt)}
     end) as $movement |
     {key: $key, before: $before, after: $after,
      breakerTransition: breaker_transition($old[$key]; $new[$key]; $window),
      retry: {before: ($old[$key] | retry_context), after: ($new[$key] | retry_context),
              terminalAttemptMovement:
                (if $old[$key].deadLetter.present == true and $new[$key].deadLetter.present == true
                 then movement($old[$key].deadLetter.lastAttempt; $new[$key].deadLetter.lastAttempt)
                 else null end)},
      resultMovement: $movement,
      resultTiming: (if $movement == null then null else
        {lastSuccess: timing($movement.lastSuccess; $after.lastSuccess; $first; $second),
         lastErrorAt: timing($movement.lastErrorAt; $after.lastErrorAt; $first; $second)}
      end),
      changes: (if $before == null or $after == null then null else
        [$before | keys[] as $field | select(.[$field] != $after[$field]) | $field]
      end)}
      + (if $window == null then {} else
          {resultWindow: (if $movement == null then null else
            {lastSuccess: in_window($movement.lastSuccess; $after.lastSuccess; $window),
             lastErrorAt: in_window($movement.lastErrorAt; $after.lastErrorAt; $window)}
          end)}
        end)]}
  + (if $window == null then {} else {observationWindow: {start: $start, end: $end}} end)'
```

The query rejects a missing or invalid capture time, the same instant written
with different offsets, and captures supplied in reverse chronological order.
If Pulse restarted or its clock changed between captures, take a new pair
before interpreting the difference. In each row, read `resultMovement` to see
whether the recorded success or error time advanced. The query compares
instants: a different UTC offset or fractional representation of the same time
is `unchanged`. `appeared` only means a timestamp is now visible. `changes`
still lists which raw fields differ, even when only a timestamp's spelling
changed. If a connection was absent from a capture, its `before` or `after`
field is null, and there is no movement or timing comparison. If both are null,
neither capture returned the expected row. Confirm the key and workspace and
check whether the connection is still configured. Do not record a missing row
as an unchanged poll, a poll failure, or recovery.

For each `appeared` or `advanced` result, check `resultTiming`:

- `at_or_before_first_start`: The later snapshot shows an old result. Don't
  count it as work done after the first capture started.
- `between_starts`: The recorded result falls after the first capture started
  and no later than the start of the second.
- `after_second_start`: The timestamp is later than Pulse began assembling the
  second snapshot, not necessarily later than the client sent its request.
  Pulse can record a result while that request is still assembling its response.
  Use the later capture's **Received (UTC)** time as an outer bound only if
  the client and server clocks agree. It is recorded to the second. If the
  clocks do not agree or that precision leaves the ordering unclear, leave
  the ordering unknown. A result can be before receipt and still be outside
  your shared observation window. Compare the result timestamp with the
  [window itself](../monitoring/METRICS_DATA_FLOW.md#check-what-is-still-moving).

Other movements have no timing classification. In particular, a disappearing
error, missing timestamp or unreadable timestamp does not establish progress.

When you supply both window times, `resultWindow` places each newly seen
success and error timestamp before, within or after that window, including
both endpoints. For example, a PBS result at 12:06 can be `between_starts`
if the second request started at 12:07, but `after_window` if the window
ended at 12:05. Keep the success and error together: newer PBS contact
within the window is not proof of a complete read if a partial error remains.
The comparison does not check the other monitoring paths or establish
that they overlapped.

An increasing `oldestQueuedOverdueSeconds` shows the queue has work further
past its scheduled time, even if the task counts did not change. It does not
show that the same task was late in both snapshots, or identify a connection
or cause. `null` means the capture did not include this measurement (for
example, from an older Pulse build). Zero does not rule out a poll already
taken by a worker or an unfinished poll planning pass blocked before tasks reach
the queue. If your build exposes the series and you already scrape Pulse,
compare the [claimed-poll stages and poll planning age](../monitoring/PROMETHEUS_METRICS.md#-scheduler-health)
(`pulse_scheduler_claimed_poll_overdue_seconds` and
`pulse_scheduler_poll_planning_age_seconds`) on successive scrapes, alongside
`pulse_scheduler_claimed_poll_count` split by `budget="within"` and
`budget="overdue"` to separate a few late polls from exhausted worker slots.

**Due work with no recent dispatch.** If you already scrape Pulse, compare
[`pulse_scheduler_due_poll_dispatch_idle_seconds`](../monitoring/PROMETHEUS_METRICS.md#-scheduler-health)
on fresh scrapes. A rising age means at least one running scheduler has
due work without a newer dequeue or claim return. This can happen even when
another scheduler is making progress or a worker still holds a claim. The
gauge is process-wide and can fall when due work is removed or rescheduled,
not just when a worker takes it.

On builds with dispatch stall detection, the
[external watchdog](../AVAILABILITY.md#detect-when-pulse-cannot-alert)
uses that dispatch clock with the poll timeout plus grace. A single scrape
does not establish that the watchdog detected a stall.
The watchdog badge does not identify the cause or confirm the remote service
received the failure signal. Check the remote watchdog's history separately.
After dispatch resumes, confirm a new poll result and a fresh reading for
each affected connection rather than relying on a cleared badge.

An empty queue does not rule out a cycle holding its slot after planning,
either. If `pulse_scheduler_poll_post_plan_age_seconds` rises
while `pulse_scheduler_poll_planning_age_seconds` stays at zero, check
post-planning work rather than assuming roster reads are stuck. This is not
part of the Scheduler Health JSON response, and a missing series is not zero.

A worker that releases its queue claim during panic recovery logging stays
visible under `stage="running"` until logging finishes.

When a monitor is retired during poll planning, Pulse abandons the returned
plan once cancellation is observed instead of queuing tasks or running
post-plan statistics and alert reconciliation, while keeping any still-running
roster read visible in `pulse_scheduler_poll_planning_age_seconds` until it
returns.

Availability check planning runs in its own single-slot detached pass, so a
blocked Availability catalog read or synchronous panic recovery log write also
stays visible in `pulse_scheduler_poll_planning_age_seconds` until that pass
returns and releases its slot, even while ordinary provider poll cycles
continue advancing.

Similarly, if an ordinary poll cycle panics, it retains its cycle slot and
both progress markers until synchronous panic-recovery logging returns, so
excess ticks skip once both ordinary slots are occupied and the watchdog's
dual-cycle stall check still applies.

On current builds, check `pulse_scheduler_poll_phase_age_seconds` and
`pulse_scheduler_poll_phase_active` (`planning`, `post_plan`,
`availability_planning`) to separate occupied ordinary poll cycle slots from a
detached Availability plan. These metrics cover other paths:

- `pulse_scheduler_availability_roster_reads_total` (`result="error"`,
  `"empty"`, or `"targets"`, process-wide with no workspace or target labels)
  when local Availability readings stop and the phase gauge returns to zero
  (rising `error` means Pulse could not read the saved Availability catalog
  during planning, `empty` means no enabled local checks including agent-only
  setups, `targets` means at least one enabled local check was found, and a
  read does not prove a task was queued or a check ran)
- `pulse_monitor_poll_inflight` (`instance_type`, keeping `pbs` and `pmg`
  polls visible until scheduler accounting, freshness accounting, and PBS
  publication return rather than reporting a contended finalizer idle, and
  counting non-empty executing sequential `truenas` and `vmware` platform
  passes from admission through inventory publication, including TrueNAS
  recovery ingestion and org-level cache rebuild, without subtracting canceled
  work until it returns)
- `pulse_monitor_agent_report_apply_age_seconds` for unfinished Host, Docker,
  or Kubernetes agent report applies
- `pulse_monitor_connection_alert_check_age_seconds` for unfinished periodic
  connection-alert checks
- `pulse_monitor_connection_alert_observations_total` (`instance_type`) for
  enabled connections whose periodic connection-alert check returned (pending,
  paused and disabled connections do not count, and a returned check does not
  show that a rule fired or a threshold was evaluated)
- `pulse_monitor_notification_delivery_health_check_age_seconds` for
  unfinished notification delivery-health checks (periodic or immediate after
  a queue-health change, measured from before monitor-lock admission so a
  check waiting to read monitor state before its cadence check also raises the
  age, while a check that skips the queue read on cadence stops being measured
  when it returns)
- `pulse_monitor_poll_errors_total` / `pulse_monitor_node_poll_errors_total`
  (`error_type="timeout"`, covering poll context deadlines as well as typed
  socket or DNS transport timeouts even when wrapped as connection or API
  errors, versus `error_type="canceled"`) to separate genuine poll deadlines
  from explicit shutdown or replacement cancellations.

For TrueNAS, successful scheduled reads update Prometheus poll success,
duration, and freshness metrics only after the matching provider's inventory
batch reaches the org cache (dropping reads whose provider was replaced before
publication and keeping the original read timestamp and duration).

For vSphere, `pulse_monitor_vmware_poll_results_total` (`result="published"`,
`"timeout"`, or `"error"`, process-wide with no connection or workspace
labels) pairs with `pulse_monitor_poll_inflight{instance_type="vmware"}`:
`published` counts inventory accepted into the cache (even when optional reads
are missing), `timeout` covers poll deadlines and transport timeouts, `error`
covers other recorded failures, manual connection tests and canceled or
provider-replaced passes do not count, and per-vCenter freshness must still be
checked per connection.

For Proxmox Mail Gateway (`instance_type="pmg"`) and Proxmox Backup Server
(`instance_type="pbs"`), `pulse_monitor_poll_total` uses `result="partial"`
for a reachable poll that hit downstream read failures. The
`pulse_monitor_poll_last_success_timestamp` and
`pulse_monitor_poll_staleness_seconds` gauges still track successful contact.
A partial poll does not count as `success` or `error` or increment
`pulse_monitor_poll_errors_total`. Include both `success` and `partial` when
measuring reachability. For both providers, Scheduler Health records the
outstanding `partial` read error alongside `lastSuccess`. A clean foreground
poll clears the error.

Once cancellation is observed, the retired planner also stops starting further
provider roster or cadence reads between providers without pretending to
cancel a callback already in flight.

Under `POLL_TASK_WORKERS`, a confirmed removal also retires a claim still
waiting for a process worker slot (`stage="waiting_for_slot"`): the dispatcher
releases that claim without starting provider setup or changing the
concurrency cap and moves on to another due target, preserving any explicit
replacement's due time while an already-admitted `stage="running"` poll keeps
its claim until it returns.

Both local per-monitor workers and the process dispatcher also check claim
retirement at the execution boundary before provider setup, so retirement
after dequeue or slot admission skips starting an obsolete poll while keeping
the replacement's own due time.

When an already-admitted `stage="running"` poll returns after its monitor
context or queue claim was retired, the worker releases its process-wide slot
without starting another provider cadence read to plan a successor while still
preserving any explicit replacement's due time.

Proxmox offline-grace logging, monitoring cache expiry logging, and History
expiry logging release their shared locks before writing diagnostics, and
opportunistic removed-agent tombstone expiry defers cleanup when another host
report or lifecycle operation already holds the lock, so a blocked log sink or
busy sweep does not stall peer polling, host reports, or History reads and
writes. PBS poll setup also releases the shared config read lock before
logging the copied instance scope, so a stalled log sink does not block
configuration writers or queue unrelated configuration readers.

Alert evaluation, lifecycle projection replay, alert
persistence/policy/history, and alert event-log paths likewise release their
shared locks before writing diagnostics (and raise dead-man persistence alerts
before logging), while notification queue, delivery-continuity, and webhook
rate-limit/allowlist paths release their shared locks and per-alert delivery
gates before logging.

Config watcher `.env` reloads also hash plaintext `PULSE_AUTH_PASS` outside
`config.Mu`, and API-token reloads release shared config and watcher locks
during retry backoff while re-checking root-import state on each attempt.

If no result advanced, read `retry.after` beside the later snapshot's
`updatedAt`. For an `open` or `half_open` breaker, `retryAt` is the earliest
time the breaker would permit another attempt, not a scheduled start. After
that time the breaker may still show the same state until work reaches it.
Compare the deadline with current UTC before deciding whether it is still
in the future. The snapshot may have taken time to arrive.

Use `breakerTransition` to tell when Pulse recorded the breaker entering a
state, separately from completed poll results. For example, a transition
from `open` to `half_open` inside the window shows the breaker admitted a
probe, not that the probe returned. If the state stays `half_open` and only
`retryAt` advances, another probe can have been admitted without a state
change. An unchanged transition time does not rule out those probes. An
`appeared` time is newly visible, not necessarily a new transition. A new
breaker also has an initial state time. If the field is absent or either
connection row is missing, don't infer a transition from the deadline.

If `deadLetter.present` is true, the scheduler has recorded this connection
in its dead-letter queue. Older builds may keep the entry after recovery.
A null `nextRetry` means this snapshot has no recorded retry time for it.
A retry timestamp changing or passing does not mean a poll ran. If both
captures show an entry, check `retry.terminalAttemptMovement`. An `advanced`
`lastAttempt` distinguishes a newly recorded terminal failure from the same
entry still being listed. It dates the dead-letter record, not when the
provider failed. Use `pollStatus.lastError` in the private snapshot to place
the poll result in your observation window. An `unchanged` entry does not
rule out other poll attempts. `appeared` means the timestamp is newly visible,
not necessarily new. Missing or unreadable timestamps are not evidence of a
new terminal failure. If the entry is only in one capture, no movement is
reported. A removed entry alone does not prove that readings recovered.
Only the poll fields are included in `changes`. If neither result moved
after the normal polling interval and any recorded wait, keep this as a
gap in recorded results. Don't reset the breaker or retry just to check it.

| What changes | What it tells you |
| --- | --- |
| A new `lastSuccess` falls in the window | Pulse recorded successful contact. A `partial` error means some reads failed even though the server answered. |
| A new `lastErrorAt` falls in the window without a newer success | Pulse recorded a failure for that connection. Check the error in your local snapshot. |
| `lastSuccess` moves backwards or disappears | Check the capture order and whether Pulse restarted or its clock changed. This is not a newly recorded success. |
| Neither advances during an expected poll window | You have no new recorded result. A slow poll, a pause or a wait for retry can look this way. Do not assume the target is offline. |

A missing success timestamp is not a fresh reading. A complete success can
also clear an outstanding error. Check agent reports and alert evaluation
separately. If you already scrape Prometheus, compare
[completed poll outcomes](../monitoring/PROMETHEUS_METRICS.md#check-whether-polling-is-still-running)
alongside these snapshots.

If poll results advance but a chart does not, compare
[Bars, Trends and drawer History](../monitoring/METRICS_DATA_FLOW.md#if-the-views-disagree).
They do not share the same read, and a successful poll does not prove a
particular metric was stored or that the browser received it.

## PBS reachability is not complete collection

In Scheduler Health, a new `lastSuccess` with a `lastError.category` of
`partial` means PBS answered but a foreground read failed. Settings →
Infrastructure shows the connection as **Degraded**, not offline, and names
the missing reading. The next clean foreground poll clears that error.

If you already scrape Pulse, compare
[`pulse_monitor_poll_total` across the same window](../monitoring/PROMETHEUS_METRICS.md#check-whether-polling-is-still-running)
for `instance_type="pbs"` and the affected `instance`. Make sure the series is
for the intended connection: it has no workspace label, so same-named PBS
connections on one Pulse server can contribute to the same series.

- If `result="partial"` increases, Pulse reached PBS, but a foreground read
  failed: node metrics, datastore discovery or status, namespace discovery, or
  enabled job health collection. A readable empty datastore list, an expected
  optional endpoint limitation, or a backup job that reported failure is not
  by itself a partial poll.
- If `result="success"` increases, a foreground poll completed without a
  recorded read failure. That does not prove an affected reading advanced,
  that background backup snapshot scans finished, or that a backup job passed.
- On an older build that does not record partial PBS errors in Scheduler
  Health, check the counter for that connection if available. In all builds,
  check the timestamp of the affected reading or backup observation directly
  to verify recovery. Do not treat an absent `partial` series as proof of
  complete collection.

### Check backup history separately

On builds that show **Backup history incomplete** on a server header in
**Proxmox → Backups → Backup servers**, Pulse has evidence that it could not
list all backup history for that PBS connection. The server can still be
reachable and report capacity and job results. A clean Scheduler Health poll
does not clear a gap in the separate background scan. Similarly, explicit PVE
or PBS collection failures show **Poll failed** (`Poll failed · <age>` on
Coverage and By-date rows and drawers, and `· Poll failed` on Backup health and
Backup jobs headers) rather than quiet staleness, whereas an operator-suppressed
PBS server shows **Alerts muted**, **Expected offline**, or **Retired** on its
server header (with a direct **Resume monitoring** control for muted and
expected-offline servers) without disabling polling or requiring connection
recreation. Across Proxmox VE and vSphere workload tables, TrueNAS **Health
Alerts**, and VMware/vSphere **Health Signals**, explicit provider poll failures
show **Collection error** rather than quiet **Stale data** so you can match
failed Scheduler Health rows directly to impaired UI surfaces. For Docker hosts
with image-update checks enabled, registry lookups share a two-minute per-cycle
budget (at most 60 seconds per lookup), defer remaining lookups with an unknown
update status, and fail an incomplete collection cycle rather than replacing
the host's last complete container inventory with a truncated report.

Treat the backup count as the entries Pulse has listed, not the total on PBS.
If an expected snapshot is missing from Pulse, check the same datastore and
namespace on PBS itself. If PBS shows it but its access log has no group or
snapshot requests from Pulse, start with the
[backup collection settings for that connection](../PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed).
A connected server can have backup collection switched off without the edit
dialog showing it. The guide shows how to check the saved setting in a signed-in
browser and, if needed, turn it on without deleting the connection or replacing
its token. If Pulse does request snapshots, check read access to the affected
datastore and namespace.

Once the next backup history scan has run, look for the expected snapshot in
Pulse. A newer connection timestamp or the absence of the warning on its own
is not proof that the missing snapshot was collected.
