# Metrics History (Persistent)

Pulse persists metrics history to disk so trend views and sparklines survive restarts.

## Read a History panel

In current drawers, open the affected resource's **Overview** and use **History
range** beside its charts. Proxmox guests and nodes, Docker hosts and resource
drawers (including PBS) show stored charts there instead of a separate History
tab. If your installed version still has a **History** tab, use that tab; do not
upgrade or restart just to follow this guide. A resource without a supported
history target may have no chart.

**On a phone**, drawers can show only **Utilization** and panels with active
alerts. Use the **Show …** button below the charts to reveal the others, for
example **Show Network I/O, Disk I/O, Thermals**. Its labels name the currently
collapsed panels, so they vary by resource and alert. **Show fewer charts**
collapses them again. Wider layouts show all panels and may have no button;
older installed layouts may differ.

This button changes only the layout, preserving **History range**; it does not
refresh history or collect new measurements. A collapsed panel is not missing
data or measured zero. After revealing it, **No stored history in this range**
means that panel has no plotted stored samples for the selected range, not zero
usage or proof that collection stopped. Loading, an access error, a locked range
and **History unavailable** are different states (locked ranges apply only to
older pre-v6.9.0 builds): retain the existing message and range. Do not refresh, run Diagnostics
or restart just to reveal a chart.

These charts are separate from **Alerts → History**, table sparklines and
current summary cards. A current card or a short trend preview does not
establish the observations in the selected stored range. For a PBS host, use
the [Backup Server chart](PBS.md#pbs-is-connected-but-history-stays-empty),
not its datastore or the VM that happens to host it.

For a Proxmox VM, a linked Pulse Agent supplies the VM's Disk I/O while it is
reporting. Otherwise Proxmox does. Without an agent, passed-through storage can
be busy while the chart is quiet. Stored points do not say which source they
came from, so read [which readings the VM chart uses](VM_DISK_MONITORING.md#vm-disk-io-is-quiet-but-linked-agent-disks-are-busy)
before treating that trace as an idle guest.

For a quick look without opening a drawer, use the row itself. On workload
tables and the Docker tables, hovering a row replaces its current bars with
small history charts for CPU, memory, disk and I/O. To see the details of each
reading instead, open **View → Row hover** and choose **Details**. The choice is
saved in your browser.

Start with the existing chart, not a restart or a storage change. A current
reading does not prove that it was stored, and a selected time range does not
prove continuous coverage. **Window start** and **Window end** bound the
requested interval; they are not the first and last successful observations.

VM and LXC drawer panels can show these labels. Other charts and older Pulse
versions may differ; if a time or source is not shown, keep it unknown rather
than borrowing one from the current overview.

| Display | How to read it | What it does not establish |
| --- | --- | --- |
| **Latest stored** | The newest stored observation time in this panel. Each value belongs to that time; a dash means no stored observation for that metric at that time. | Not necessarily now, every metric's newest value, or another panel's time. |
| **Stored** while inspecting | Values at the selected stored observation time. | Not a live reading or an interpolated observation between points. |
| **current**, **last known** or **freshness unknown** with no stored history | A separately qualified fallback reading. Keep its label and explanation. | Not proof that the value was persisted or belongs to a past incident. |
| **Single observation. No trend yet.** | One stored time in that panel. | Not a flat trend or sustained recovery. |
| **Missing observations** | A series lacks readings between its points: another metric in the same panel has a stored point there, or the whole panel was silent for at least three times its usual spacing. Lines stop across those gaps. | Not the cause or duration of a monitoring outage. Missing is not measured zero. |
| **Shaded low–high band** | The recorded minimum and maximum within an aggregated bucket, when supplied; the line shows its average. | Not continuous coverage, every original sample, or the duration of a spike. |
| **peak** while inspecting | That metric's maximum in the inspected bucket, when the panel shows it beside the average. | Not necessarily the highest value in the whole selected range or the value at an alert's exact time. |
| **42.0% (3.40 GB)** beside **Memory** for a Proxmox VM or system container | The share in use and the amount recorded with it at that time. In an aggregated bucket both are averages. | Not worked out from today's memory size. A percentage alone means no amount was recorded for that time. |

For example, CPU **22% at 12:02** and memory **95% at 12:01** are not one
observation. At **Latest stored · 12:02**, memory is a dash if there is no
memory point at 12:02; the earlier 95% remains inspectable. Network and disk
I/O panels have their own times, not a shared snapshot of the guest.

An aggregated CPU bucket can show **22% average, 10% to 95%**. The line at 22%
does not rule out the recorded 95% peak, and the band does not say how long
that peak lasted. No visible band may mean a single reading, equal bounds or
unavailable bounds; it does not prove that usage stayed constant. Older panels
may not show these bounds. Keep that limitation rather than inferring a peak
from the line alone.

1. Keep the same resource, metric and range when comparing existing readings.
   **Inspect history**, when offered, steps through stored times: focus the
   slider and use the arrow keys, **Home** or **End**, or move it by touch.
   Hover is another way to inspect; it is not required. Leaving the slider
   returns to the latest stored display.
2. Keep the displayed observation time and qualification with the value.
   Stored points can be aggregated or downsampled; they are not a measurement
   of every instant in the selected range. A page refresh time is not the
   observation time. If an absolute time is unavailable, retain that limit.
3. Compare an alert or Patrol finding with the original episode, not just
   today's overview. Today's source cannot identify the source of a past
   warning. Follow [guest memory interpretation](TROUBLESHOOTING.md#guest-memory-is-high-but-available-memory-is-plentiful)
   when unlike readings suggest memory pressure.

**Did collection resume after Pulse stopped?** Compare observation times in
the shortest range that includes the stop. The line breaks where readings stopped
for much longer than their usual spacing. A short stop can still be spanned. **Latest from
device** can show readings the device saved while Pulse was off, and **Latest
recorded** can mix sources. A new chart point is not proof of a new Pulse poll.

Wait for the next ordinary poll or agent report. Look for a fresh live reading
from the same connection. For an agent, check that **Last seen** and the reading
you need both advance. That checks only that source. If Pulse hit its memory
limit, follow the
[checks after a memory stop](TROUBLESHOOTING.md#after-a-memory-cgroup-kill)
without restarting again.

Use already available observations; do not run Diagnostics or guest-agent
probes, restart a guest, repeat a backup, clear History or change retention to
make a comparison agree. An unresponsive guest or an uncertain freeze/thaw
operation needs [Backup safety](VM_DISK_MONITORING.md#backup-safety), not chart
inspection. When reporting a display disagreement, keep the panel, time,
range, labels and relevant values with consistent private aliases; do not
share raw responses, credentials or a full network export.

### Stale readings and first-report deferral

When a drawer History panel falls back to the latest snapshot instead of stored
points, Pulse withholds live **current** fallback values whenever the owning
source is stale or has not reported yet, showing any retained value as a
qualified **last known** reading with the source's stale notice:

- **vCenter hosts and datastores**: when vCenter has not updated a host or
  datastore recently, host CPU, memory, network I/O and disk I/O (or datastore
  capacity usage) are withheld from **current** fallback and shown as **last
  known** with the vCenter stale notice.
- **TrueNAS systems, pools, datasets and physical disks**: when TrueNAS polling
  is stale, TrueNAS system metrics, pool or dataset capacity usage, and
  physical-disk SMART temperature and disk I/O are withheld from **current**
  fallback and shown as **last known** with the TrueNAS stale notice. On a
  TrueNAS system that also has a live connected Pulse Agent and is not itself
  marked stale, live agent host metrics continue to appear.
- **Standalone machines and standalone agent VMs**: when a standalone machine or
  standalone agent VM is stale, CPU, memory, disk, network I/O and disk I/O
  (plus temperature and GPU metrics on standalone machines) are withheld from
  **current** fallback and shown as **last known** with the agent stale notice.
  Clock-only staleness alone does not withhold standalone machine metrics.
- **Non-current physical-disk SMART temperatures**: when a disk's SMART
  temperature is not current, Pulse withholds it from **current** fallback and
  shows the retained temperature as **last known** with its retention notice.
- **Agents awaiting their first report**: before a newly connected agent sends
  its first report, Pulse withholds live fallback values so placeholder zeros do
  not appear as **current**.
- **Server-anchored staleness clocks**: drawer stale-reading checks and relative
  ages across vCenter, TrueNAS, standalone machines, and unified resources
  anchor to live Pulse server wall time (derived from same-origin non-cached
  HTTP `Date` headers and WebSocket `pong` timestamps, never snapshot
  `lastUpdate`, with a 2.5 s engage / 1.5 s release deadband) rather than raw
  workstation browser time. A skewed browser clock (such as a one-hour DST or
  timezone mismatch) therefore does not falsely withhold live **current**
  fallback readings or mark fresh sources stale. Published releases through
  v6.10.0 do not yet include this server-clock anchoring.

### Zoom and custom time windows

On desktop, click and drag horizontally across a drawer chart to highlight a
synchronized time selection across every panel in the drawer. Releasing the
pointer zooms all panels to that exact window, down to a minimum span of 1
minute. Press **Escape** while dragging to cancel without closing the drawer.

For keyboard use or exact timestamps, click **Select time window** to open the
**Start** and **End** editor and choose **Apply** (or **Cancel** / **Escape**).
When a local time falls in a daylight-saving fallback overlap, Pulse offers a
timezone-offset selector for that endpoint. **Select time window** stays
available even when the current preset has no stored readings, so you can jump
directly to an older period. Custom drawer windows must be between 1 minute and
365 days and cannot end in the future.

While zoomed, the toolbar shows the active window summary and **Reset zoom**.
Live 30-second background polling and live fallback readings pause so the pinned
window stays stable while you inspect it. Double-click a chart, click **Reset
zoom**, or choose a preset in **History range** to return to live preset
polling.

### Proxmox live migration and VMID reuse

When a Proxmox VE guest migrates to another node in the same cluster, Pulse
splices stored history chronologically across the cluster's sibling nodes so the
guest's History charts stay continuous across the move.

On Proxmox VE 9.3 and later, Pulse reads each guest's persistent `uid` from the
Proxmox API. If a VMID is deleted and later reused for a different guest with a
new `uid`, Pulse gives the replacement guest its own canonical identity and
withholds sibling-node history from the previous guest so old metrics do not
blend into the new workload's charts. Guests upgraded to Proxmox VE 9.3 keep
their existing identity and history when they receive their first `uid`.

## Retention and accessible range

Metric history is free on every plan. Charts can show any supported range,
up to **90 days**, and return whatever storage retention still holds. With the
default settings that is 90 days of daily averages. A range longer than the
database has existed, or than retention keeps, shows only what was stored, and
no plan can recover observations that were never stored.

**Relay is no longer sold.** Continuing Relay subscribers receive Pro features
at their existing price. See
[plans and legacy subscriptions](PULSE_PRO.md#self-hosted-commercial-model).

A short or empty chart is not a plan limit: no plan unlocks more history.
Storage defaults below do not guarantee that every resource has data for every
range; do not buy a licence, reset history or reinstall merely to diagnose a gap.

## Storage Location

Metrics history is stored in a SQLite database named `metrics.db` under the Pulse data directory:

- **systemd/LXC installs**: typically `/etc/pulse/metrics.db`
- **Docker/Kubernetes installs**: typically `/data/metrics.db`
- **Volumes that another user owns** (`v6.12.0`+, usual on Kubernetes): `/data/metrics/metrics.db`

## Retention Model (Tiered)

Pulse keeps multiple resolutions of the same data, which allows longer history without storing raw samples forever:

- **Raw** (high-resolution, short window)
- **Minute aggregates**
- **Hourly aggregates**
- **Daily aggregates**

Default retention values (subject to change) are:

- Raw: 2 hours
- Minute: 24 hours
- Hourly: 7 days
- Daily: 90 days
- Rollups: every 15 minutes by default, bounded so rollups still run well
  before raw samples expire

## Advanced: Retention Tuning

Do not change retention or polling merely because a chart is empty or writes
are high. First follow [Troubleshooting](#troubleshooting) and preserve the
original observations. Shorter retention removes history; slower polling also
changes how quickly monitoring can notice a problem.

Tiered retention is stored in `system.json` in the Pulse data directory:

- **systemd/LXC installs**: typically `/etc/pulse/system.json`
- **Docker/Kubernetes installs**: typically `/data/system.json`

Keys:

```json
{
  "metricsRetentionRawHours": 2,
  "metricsRetentionMinuteHours": 24,
  "metricsRetentionHourlyDays": 7,
  "metricsRetentionDailyDays": 90
}
```

After changing these values, restart Pulse.

## Advanced: Disk Write Tuning

**Keep history on persistent storage.** SSD write pressure is a reason to
identify the writer using [bounded performance checks](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth),
not to discard observations. Do not move history to tmpfs, clear it or shorten
retention as a diagnostic workaround.

`PULSE_METRICS_DB_PATH` remains a supported storage-location override for only
the default organization's `metrics.db`; it does not move secrets or general
configuration. This is not a repair for missing history or unexplained writes.
**Changing the path opens a different history store; it does not migrate the
existing history or merge stores.** An empty chart after a path change is
not proof that the original data was deleted or that collection recovered.
Keep the original store intact.

For an existing override, distinguish these cases from the deployment's saved
configuration and storage settings, using observations already available:

| Selected storage | What survives, and what can be lost |
|---|---|
| Persistent directory, volume or bind mount | History can survive service restarts and container recreation while that same storage remains attached. Retention still applies; persistence is not a backup. |
| Container writable layer without a volume or bind mount | A process restart can retain it, but container recreation discards it. Setting the path alone does not create a persistent mount. |
| RAM-backed storage such as tmpfs or `/dev/shm` | History is lost when that mount is discarded, including host reboot or container recreation. A service restart alone is not guaranteed to clear it. |

Do not use volatile storage for the whole data directory: it also holds
configuration, encrypted credentials, tokens and other state that must remain
durable. A separate durable metrics path must be writable by the actual Pulse
service account and permitted by the deployment's existing sandbox. Use a
dedicated private directory, not a shared parent such as `/tmp`; do not relax
ownership or service confinement just to make a path work.

**If history has already disappeared**, retain the last known chart range and
the original update, recreation or reboot time if known. Compare the current
configured path and mount with the previous deployment's saved settings; an
unset override uses the [default storage location](#storage-location).
Do not restart, recreate a container, switch paths again, copy an open database
or delete the original store to test an explanation. Do not post configuration,
databases or full container inspections. An unavailable previous path remains
unknown; a new empty store cannot recover observations lost with a discarded
mount. Use [Getting Help](TROUBLESHOOTING.md#-getting-help) with a relevant,
locally redacted description of the storage type and sequence instead.

The aggregation cadence can also be lengthened when an install prefers fewer,
larger rollup writes over more frequent smaller writes:

```bash
PULSE_METRICS_ROLLUP_INTERVAL=30m
```

Values below 5 minutes are ignored. Values longer than half of the raw-retention
window are capped by the metrics store so raw samples are still rolled up before
retention pruning can remove them.

## API Access

Pulse exposes the persistent metrics store via:

- `GET /api/metrics-store/stats`
- `GET /api/metrics-store/history`

These endpoints require authentication with the `monitoring:read` scope.

### Store Health Stats (`/api/metrics-store/stats`)

`GET /api/metrics-store/stats` reports live ingestion health from lock-free store counters alongside database size (`dbSize`) and tier row counts (`rawCount`, `minuteCount`, `hourlyCount`, `dailyCount`):

- `countsAvailable`: whether the tier row-count query completed within its 5-second timeout on the dedicated read-only stats connection. When SQLite is busy and `countsAvailable` is `false`, live ingestion-health fields still return without blocking.
- `totalWrites`, `bufferSize`, `writeQueueDepth`, `writeQueueCapacity`, and `droppedBatches`: current queue occupancy and cumulative write-batch counters since startup.
- `writeStalled`, `writeStallDurationSeconds`, and `activeWritePhase`: whether metrics persistence is currently stalled, how long the stall has lasted, and the active write phase (`metrics_batch`, `availability_batch`, or `availability_delete`, or empty when idle).
- `consecutiveWriteErrors`, `lastWriteError`, `lastFlush`, `lastRollup`, and `lastRetention`: current write-error streak and the last completed flush, rollup, and retention timestamps.

In **Diagnostics**, the metrics store summary maps these counters to `healthy`, `stalled`, `degraded`, `buffering`, `empty`, or `unavailable`. Current write health stays separate from historical `droppedBatches`: a store that has recovered cleanly reports `healthy` with a note stating how many batches were dropped earlier since startup rather than remaining falsely degraded.

### History Query Parameters

`GET /api/metrics-store/history` supports:

- `resourceType` (required): `node`, `storage`, `agent`, `disk`, `k8s` (or the
  Kubernetes kinds `pod`, `k8s-cluster`, `k8s-node`, `k8s-deployment`, which read
  the same history), `vm`, `system-container`, `oci-container`, `app-container`,
  or `docker-host`
- `resourceId` (required): the source identifier used by that chart, not its
  display name (for Proxmox guests this is normally `instance:node:vmid`)
- `metric` (optional): `cpu`, `memory`, `disk`, etc. Omit to return all metrics for the resource.
- `range` (optional): Positive whole days (for example `7d`, `90d`) or a duration like `30m` or `24h`. Omitted or blank defaults to `24h`. Maximum `365d` (`8760h`) per request on every plan. Invalid or longer ranges return `400`. This is a read limit, not a retention setting.
- `start` and `end` (optional, mutually exclusive with `range`): Positive integer Unix-millisecond timestamps defining an exact custom window. Both must be provided once when either is supplied, `end` must be greater than `start`, the span must be between `1s` and `365d`, and `end` cannot be in the future. Combining `start`/`end` with `range` or violating these bounds returns `400`.
- `maxPoints` (optional): Downsample to a target number of points within the requested range or custom window.

For a one-off check, open the affected resource's History panel in your signed-in
Pulse browser. If an API read is needed, use the path and query from that
panel's request on the same instance; do not extract its session cookie, use
**Copy as cURL**, or share a full network export. `/api/metrics-store/stats`
describes the store overall, not whether this resource has the requested metric.

For curl, follow [API authentication](API.md#-authentication) to prepare the
private header file with only `monitoring:read` and define its `pulse_api`
helper **in the same Bash session**. It is example code, not an installed Pulse
command. The default helper runs **on the Pulse host**; for remote access,
follow that guide's HTTPS-origin and verified-CA instructions. Then make one
read-only request (curl 7.76 or later):

```bash
pulse_api GET '/api/metrics-store/history?resourceType=vm&resourceId=pve1%3Anode1%3A100&range=7d&metric=cpu'
```

Replace the example type and ID with the chart's values, URL-encoding each
query value (`:` becomes `%3A`; an ID's `&` must be `%26`, not another query
parameter). Do not substitute a hostname or strip a provider prefix to guess
an ID. The helper saves each response, including an error body, in a new
owner-only file and prints only the HTTP status and file location. Open that
file privately. Do not print or post it. HTTP 400, 401, 403 and server errors,
redirects, or incomplete transport are not an empty history or zero usage.
There is no automatic retry. Never put a token in a command, URL or report;
share only the relevant manually redacted error and bounded observations.

With `metric=cpu` (or another explicit metric), the response has a `points`
array. Omitting `metric` instead returns a `metrics` object keyed by metric
name, not the same single-series shape. Responses include resolved `start` and
`end` Unix-millisecond bounds, with `range` set to `"custom"` when queried with
`start` and `end`. Inspect timestamps and `source` too:
`store` is persisted history; `memory` or `live` fallback does not establish
durable historical coverage. An HTTP 200 with no points proves neither zero
usage nor successful collection, and a non-zero current value does not prove
every historical interval is present.

> **History range**: Any supported range is served on every plan; Pulse returns
> what storage retention still holds. See [retention and accessible range](#retention-and-accessible-range);
> stored retention is not proof of collected observations.
> **Older examples**: `container`, `dockerHost`, `dockerContainer`, `guest` and
> `docker` are not current `resourceType` query values. Use the chart's current
> type rather than a display label or internal storage name.

## Persistence Health and Stall Detection

Pulse bounds background SQLite writes and watches ingestion health independently of chart reads so a wedged storage volume or database failure cannot silently hide missing history:

- **Bounded write transactions**: background `metrics_batch`, `availability_batch`, and `availability_delete` writes use a 45-second per-transaction context deadline (above SQLite's 30-second busy timeout) so ordinary lock contention still retries cleanly while a stalled statement or commit is interrupted rather than holding SQLite's WAL write lock indefinitely. During server shutdown, in-flight writes are bounded by the 5-second shutdown timeout (4 seconds when no explicit shutdown deadline is set) and maintenance queries cancel immediately.
- **Primary-key ordered flush batches**: before inserting a coalesced `metrics_batch`, Pulse sorts the batch by the metrics table's primary key (`tier`, `time_block`, `resource_type`, `resource_id`, `timestamp`, `metric_type`) so readings saved together sit together and each SQLite page is finished before moving on rather than spilling and rewriting dirty WAL pages mid-transaction under the 2000 KiB page cache. This reduces WAL write amplification on busy estates without raising SQLite's resident page cache.
- **No-op alert checkpoint and fsync skipping**: periodic 1-minute active-alert checkpoints roll back read-only with zero SQLite WAL writes or revision churn when active alerts have not changed, and skip repeated alerts-directory `fsync` calls on unchanged recovery-mirror checkpoints while still retrying any failed post-rename sync. In JSON fallback mode, periodic 5-minute `alert-history.json` saves also skip full-file rewrites when the existing `0600` regular file already matches and no backup file remains, keeping idle disk writes low on SSDs and SD cards.
- **One-time reordering after an upgrade**: a `metrics.db` from an older version is reordered by time in the background after startup, in small steps that let new readings through. It needs free space of about three times the database's used size and continues after a restart. Without enough space, Pulse keeps using the existing order and tries again at the next start.
- **Incremental auto-vacuum and space reclamation**: brand-new `metrics.db` files are pre-initialized with `auto_vacuum=INCREMENTAL` and `journal_mode=WAL` before the pool opens, avoiding a full startup `VACUUM` on first boot. Existing stores created under SQLite's legacy `NONE` mode still run a one-time background `VACUUM` migration on startup (bounded to 30 minutes) so their header switches to `INCREMENTAL`. After retention pruning frees pages, Pulse reclaims up to 50,000 freelist pages per maintenance cycle via `PRAGMA incremental_vacuum` followed by `PRAGMA wal_checkpoint(TRUNCATE)`, skipping both when `freelist_count` is `0`. Do not run manual `VACUUM` or `DROP INDEX` commands against an active `metrics.db`.
- **3-minute stall detection**: if an active ingestion write or an unbroken streak of write errors persists for 3 minutes (`DefaultIngestionStallAfter`), Pulse marks metrics ingestion stalled. One-time startup maintenance suppresses stall reporting for at most 35 minutes so a hung migration cannot mask an indefinite stall.
- **In-app `metrics-persistence` warning alert**: every 30 seconds, Pulse checks lock-free ingestion health independently of whether an external watchdog is configured. While stalled, it raises the `metrics-persistence` system alert (displayed as **Metrics Persistence** in **Alerts → Overview**, **History**, and **Delivery Log**, with a direct **Check metrics storage health** link to this section on its active **Alerts → Overview** card: **Metrics history is not being saved. Historical charts may have gaps until writes recover. Check server storage and the Pulse logs.**, including dropped-batch and queue counts when batches have been dropped). The alert clears automatically once `writeStalled` is false and `consecutiveWriteErrors` returns to `0`.
- **External watchdog `/fail`**: metrics-store ingestion stalls feed the external dead-man watchdog alongside poll-loop and agent-intake stalls, sending `/fail` until persistence recovers. See [Detect when Pulse cannot alert](AVAILABILITY.md#detect-when-pulse-cannot-alert).
- **Bounded stall watcher snapshot**: an independent 30-second stall watcher logs one bounded goroutine stack snapshot (up to 32 KiB) per stall episode to the Pulse logs so operators can inspect where persistence stopped without manual profiling.
- **SQLite panic fail-fast**: production SQLite stores open through Pulse's shared fatal-panic driver boundary (`pkg/db.OpenSQLite`). If a panic escapes the SQLite driver, Pulse writes diagnostics to `stderr` and exits nonzero (with a 2-second safety guard if `stderr` is blocked) instead of unwinding into a self-deadlock on SQLite's WAL write lock while appearing alive.

## Troubleshooting

- **Missing or stale history**: retain the affected panel, metric, range,
  collection time and current server/agent versions. Check the connection's
  last normal poll or agent report in **Settings → Infrastructure**, without
  running Diagnostics, a guest-agent probe or a restart during backup freeze/thaw.
  Compare the panel's actual request, HTTP result, point timestamps and source.
  A valid connection test, another resource's graph or the existence of
  `metrics.db` does not establish this metric's collection or display.
- **Access or query error**: keep it separate from an empty result. Check the
  selected organisation, `monitoring:read` access, exact query type/ID and the
  requested range. Metric history is free on every plan: on current releases an
  invalid or longer-than-`365d` range returns **HTTP 400** (not 402). If an
  older pre-v6.9.0 server returns **HTTP 402**, that is an old range limit, not
  evidence that storage is empty. Try a shorter range without buying another
  licence or resetting data.
- **Storage warning or `metrics-persistence` alert**: inspect `GET /api/metrics-store/stats`
  (`writeStalled`, `activeWritePhase`, `consecutiveWriteErrors`, `lastWriteError`,
  and `droppedBatches`), a bounded existing startup/runtime error and the
  deployment's persistent mount and service-account access privately.
  Follow the [safe troubleshooting guide](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth)
  for high writes or space pressure. Do not delete history, edit a database,
  shorten retention, move data to tmpfs or re-enrol a host as a diagnostic fix.
- **Report still needed**: share the affected metric/range, versions,
  whether normal collection advances, and a manually redacted error; keep
  resource identities, response files and databases private. Follow
  [Getting Help](TROUBLESHOOTING.md#-getting-help), not a full response dump.
