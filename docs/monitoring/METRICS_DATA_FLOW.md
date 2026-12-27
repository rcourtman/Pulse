# Metrics Data Flow (Bars, Trends and History)

A chart that is still visible does not tell you that new readings are arriving.
If a value stops updating or a chart is empty, identify the view before checking
polling or storage. Keep the same connection, resource and metric in each view.

| Where you see it | Where the readings come from |
| --- | --- |
| **Bars** and live status rows across platform tables | The latest resource state delivered to the page, not a query for stored points. **Stale data** means the values are last known. See [how stale readings appear on each platform](#stale-live-readings-by-platform). |
| **Trends** in a workload or Proxmox node table | A separate server chart read. Workload summaries use `/api/charts/workloads` and node summaries use `/api/charts/infrastructure`. Some row previews read history for just that resource. The browser can retain an earlier result for the same selection while it refreshes. |
| **Overview** charts in a resource drawer (or **History** on older layouts) | A read of `/api/metrics-store/history` for the selected resource and range. Check the chart's source label and observation time. A current or recent-only fallback is not stored coverage, and an empty range is not measured zero. |

If several views stopped updating, [check what is still moving](#check-what-is-still-moving).
If only one chart disagrees, [check that view first](#if-the-views-disagree).

The summary reads use recent server samples when they cover the requested
window. They can supplement shallow coverage with stored readings and, for
supported resources, native provider history. There is no fixed two-hour
boundary between recent and stored samples. The workload and node summary
sparklines do not build a browser history by sampling the live dashboard.
The resource drawer has its own range and coverage. No paid plan is needed
for metric history. See [how to read a History panel](../METRICS_HISTORY.md#read-a-history-panel)
and [what retention keeps](../METRICS_HISTORY.md#retention-and-accessible-range).

## If the views disagree

- **Bars change but Trends or the drawer do not.** Start with the affected
  history view. Compare the selected range, the most recent observation time
  if shown, and whether the chart says it could not refresh. This is not by
  itself evidence that the provider or agent stopped reporting. For example,
  a newly changed node disk bar and an older stored disk point can both be
  correct for their own times.
- **Several views stop together.** A visible line or a working Pulse Health
  response cannot settle this. [Check what is still moving](#check-what-is-still-moving)
  before treating a fresh reading as recovery.
- **The dashboard connection status changes.** **Waiting for data** means the
  live connection is open but the first dashboard snapshot has not arrived.
  Don't treat the empty view as an empty inventory. On standalone servers,
  **Updates stalled** means the health response reported
  `websocketStateStalled: true`. Hosted or multi-tenant deployments omit this
  field from public `/api/health`. **Reconnecting...** or **Disconnected**
  can replace the stall badge when the live connection drops and the backend
  is no longer reachable or healthy. A change of badge isn't recovery.
  The in-page warning, also visible in kiosk mode, appears immediately for a
  server-reported stall. Other new interruptions get 30 seconds. Once shown,
  the warning changes its message without disappearing during the same
  interruption. Its **last refresh** time, when shown, dates the dashboard
  refresh, not the affected source reading. Even after the dashboard returns
  to **Connected**, [check the affected connection or agent](#check-what-is-still-moving)
  for a newer reading before counting collection as recovered.

Use the readings already available. Do not restart Pulse, clear history or
change polling or retention just to make the views agree. If you report a
disagreement, keep the view, metric, range, last visible point time and any
source or error label together. Use consistent private aliases and don't
post raw API responses or network captures.

### When a platform still shows inventory

- **Proxmox → Replication:** **Could not refresh replication jobs** means
  Pulse is showing the last job list it read, not that a Proxmox
  poll or a replication job failed. **Next sync** is the last scheduled
  time Pulse read. If it has passed, the retained list can't tell you
  whether the sync ran. Use **Refresh** to try reading the list again.
  If you need to know whether the job ran before the list refreshes, check
  the replication task in Proxmox. If the separate stale Proxmox readings
  banner is also present, check the connection's poll results independently.
- **VMware → Overview or Health:** The two collection warnings can appear
  together and clear independently. **Some vSphere health readings are
  stale** means the affected readings are last known. **Some vSphere
  collection sources are degraded** identifies a separate collection
  problem, even if those readings are not yet marked stale. Check the
  affected hosts and their last vCenter reading times, when shown. Check
  each affected vCenter connection's collection status in Settings and look
  for a new reading from that source. One warning clearing does not clear
  the other.

  **Could not refresh vSphere health signals** is a separate failure to read
  the Health snapshot. Select **Retry health read** to retry that snapshot,
  not to poll vCenter or refresh the host inventory. The Overview can still
  show current hosts while the Health read fails. Listed alarms can be from
  the last successful read. When a warning remains, **No vSphere health
  signals in the available readings** does not mean vCenter reported no
  alarms. If you already have access, check vCenter directly for current
  alarms.
- **Proxmox → Backups:** **Protected at last read** in **Backup health**
  counts guests on a source that stopped reporting. It is a retained
  total, not proof that scheduled backups are still succeeding. Check
  which PVE or PBS source is stale in the page banner.
  Use **Coverage** for a workload's recorded protection and **By date**
  for the last recorded restore points. Keep any known exceptions with
  those counts. A fresh result from another source does not confirm
  recovery for the stale one.
- **Proxmox → Backups → Backup servers:** **Reachable · Capacity unavailable
  for …** means Pulse can reach the PBS server but could not read capacity
  for at least one datastore. Expand the affected datastore row and check
  **Capacity**. A readable sibling store, a listed restore point, or a
  recent connection success does not supply that missing capacity reading.
  Check the same datastore again after its next normal poll. If you are
  checking for a missing restore point instead, use the
  [backup scan checks](../PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed).
  The capacity warning does not tell you whether that scan completed.

## Check what is still moving

Record the observation window in UTC, on the same Pulse server and in the
affected workspace. Allow for the longest normal interval of the paths you
need to check, including registration checks if they were affected. Start a
new window if Pulse restarts. You do not need to restart Pulse, send test
traffic or change an alert.

Write down the start and end of the shared window separately from when you
receive each diagnostic response. For a reading that advances, compare the
time of the result itself with that window. A late response can contain a
result from before, during or after the window. If you only know when the
response arrived, or the clocks cannot be compared, leave the timing unknown.

1. **Platform polling:** Compare [recorded poll results](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
   for each affected connection. A newer success for Proxmox VE does not tell
   you whether Proxmox Backup Server also completed a poll. For PBS, a newer
   `lastSuccess` means contact; a `partial` error names a failed foreground
   reading. [Check PBS poll outcomes and the affected reading directly](../api/SCHEDULER_HEALTH.md#pbs-reachability-is-not-complete-collection)
   before treating collection as restored, especially on older builds that
   do not record partial PBS errors in Scheduler Health.
   The snapshot comparison's timing labels refer to the two request starts,
   not the shared window. Use the actual `lastSuccess` or error timestamp to
   place each result.

   For Proxmox VE, use the [Overview warning](#proxmox-ve-overview) to find
   the affected node, then check that node's reading as well as its
   connection's poll result. A newer result for another node with the same
   name, or a fresh report from the linked Pulse agent, does not show that
   this node's Proxmox VE readings advanced.

   If Scheduler Health or the readings still look stuck, compare
   `pulse_monitor_poll_inflight` on fresh scrapes of the same Pulse server.
   Keep the affected `instance_type` separate. A nonzero value means some
   work is still in progress, not that a particular connection is recovering.
   Zero does not show that a poll completed. If the series is absent, leave
   this check unobserved. Look for a new poll result and a new reading from
   the affected source before counting recovery.
   When the error counters rise, keep `error_type="timeout"` separate from
   `error_type="canceled"` so a shutdown or replacement does not look like a
   transport timeout. See [polling metrics](PROMETHEUS_METRICS.md#-polling--nodes)
   for the counters and [what counts as in-flight work](ADAPTIVE_POLLING.md#-metrics)
   for when Pulse starts and stops counting each provider's work.

   If poll results are not moving, [compare queued work and claimed poll
   stages](PROMETHEUS_METRICS.md#check-where-polls-are-waiting) on the same
   fresh scrapes. A poll that left the queue may still be waiting for a
   worker slot. An overdue running claim shows unfinished worker work, not
   necessarily a request stuck at the provider.

   **PBS backup inventory has its own scan.** If backup collection is enabled
   and you are also checking for missing restore points, note that result
   separately from the foreground poll. Check for an expected snapshot from
   the same PBS connection, datastore and namespace in Pulse after the next
   normal scan. Use the [backup history checks](../api/SCHEDULER_HEALTH.md#check-backup-history-separately)
   if it is still missing. New capacity or job readings, or a snapshot from a
   different PBS server, do not show that this scan recovered. If you saw a
   snapshot appear but cannot place the scan in the observation window, record
   the visibility separately and leave the scan timing unknown. A snapshot's
   backup time is not the time Pulse collected it.
2. **Agent collection:** Check the same machine or Docker host after any
   initial burst of reports. **Last seen** can advance as Pulse works through
   older readings. If you already scrape Pulse, [compare finished requests by route](PROMETHEUS_METRICS.md#check-whether-agent-requests-finished)
   and check `pulse_monitor_agent_report_apply_age_seconds` to spot a report
   still wedged inside apply before it increments a finished-request counter.
   A successful report request alone does not date the reading it carried.
3. **Proxmox registration:** If registration checks were also stalling,
   look for an ordinary check that got a response during the same window.
   The `/api/auto-register` line in the request graph includes both checks
   and registration requests. Movement there alone cannot tell you which
   finished. On builds with the check-specific series, compare these
   on fresh scrapes of the same Pulse server:

   | Series | What it tells you |
   | --- | --- |
   | `pulse_monitor_proxmox_registration_check_inflight` | Checks still in canonical handling, including pre-lock hostname resolution (bounded at 2 seconds per lookup across up to 32 workers per request, or 8 before `v6.12.0`) and those waiting for the registration lock. A sustained nonzero count means checks are present at each scrape, not necessarily the same check. Cancelled or timed-out client requests leave the gauge immediately without incrementing `pulse_monitor_proxmox_registration_check_responses_total`, so a brief rise in `inflight` with flat `responses_total` can reflect slow DNS lookups or client timeouts exiting early rather than a multi-minute lock pileup. |
   | `pulse_monitor_proxmox_registration_check_responses_total` | Check responses Pulse wrote without a write error, including `registered: false`. A rise separates checks from registration completion traffic; it does not show that the caller received the response. |

   Both series cover all workspaces in that process, split only by
   `instance_type="pve"` or `"pbs"`. They include installer checks as well as
   periodic agent checks, not enrollment requests. No series on an older
   build means unobserved, not zero. A nonzero check count alongside an
   in-flight poll is a sign to compare their timings; the scrape samples the
   two readings separately and cannot establish exact overlap or identify the
   source. A zero count between scrapes does not rule out short checks.

   Use an existing check result, if available: HTTP 200 with
   `registered: false` means the check returned but Pulse did not count the
   source as registered. That can happen even with a saved connection if
   Pulse knows it is disconnected. Neither result proves fresh readings.
   If only process counts are available, leave the affected source's check
   recovery unknown. Don't re-enrol an agent just to get a result.
   If registration and polling stalled together, one completed check proves
   only that the check finished. To see whether both can make progress at
   once, use the start and finish times of ordinary work already recorded
   on that server. For example, a poll running from 12:02:10 to 12:02:20 UTC
   and a check running from 12:02:14 to 12:02:16 UTC both completed, and their
   recorded intervals overlap. Two finish times in the same minute don't establish
   overlap. If start times are missing, keep the observed completions and
   record overlap as unknown. There is no need to force a check or poll.
4. **Alert evaluation:** If a threshold alert is already open, [compare its
   observation times](PROMETHEUS_METRICS.md#check-whether-an-open-threshold-alert-was-reevaluated).
   An advancing time shows that rule was evaluated again, even if it did
   not fire or clear. If you already scrape Pulse,
   `pulse_monitor_connection_alert_check_age_seconds` and
   `pulse_monitor_notification_delivery_health_check_age_seconds` (measured
   before monitor lock admission so a stalled lock shows up immediately) also
   expose unfinished connection-alert or notification delivery-health checks.
   A zero age alone can't tell an idle check from a finished one. Compare
   `pulse_monitor_connection_alert_observations_total` for the affected
   provider as well. It advances when the periodic connection-alert check
   returns for an enabled connection, but it doesn't show that a rule fired
   or a threshold was evaluated.
   If there is no suitable alert, mark this check as unknown rather than
   changing a threshold to create one.

Record which of these advanced in the same window and which you could not
check. For example, if Proxmox VE polls and an open rule advance but PBS
records only new errors, record failed PBS polls, not fresh PBS data. If a machine's **Last seen** jumps during a burst
of queued reports, note the drain separately and keep fresh agent collection
unknown until you can place a new reading in the window. If no registration
check was observed, leave it unknown. A green header badge doesn't fill any
of those gaps.

For example, if the shared window ends at 12:05 UTC and a Scheduler Health
response arrives at 12:07 UTC, a new PBS success at 12:06 UTC does not cover
that window. Record it as later progress. A new success at 12:04 UTC is
inside the window, even if it was recorded while the response was being
assembled. In either case, keep any partial error with the result.

That is evidence for the connections, agents, checks and rule you observed,
not for every source or for notification delivery. If readings advance in
Pulse but a chart does not, return to [the view that disagrees](#if-the-views-disagree)
instead of treating the chart as proof that collection stopped again.

## Stale live readings by platform

### How to read stale data

When a provider or agent stops updating, cached rows across Proxmox (including Ceph and replication), Docker (including images, storage, networks, Compose, Swarm, and Active Alerts),
TrueNAS (including protection and Health Alerts), Kubernetes (including inventory, record drawers, and Active Alerts), VMware (including Health Signals and Activity), and Physical Disks (Storage tables, **Physical Disks & SMART** cards, linked pool and guest physical disks, and disk drawers)
show an amber **Stale data** cue (or amber **Stale** verdict for clear stale disks) and expanded-drawer notice while preserving worse Offline, Degraded, Replace Now, Needs Attention, or alert severity states. Across Workloads, Proxmox Backups (Coverage, By date, and **Backup
servers**), Proxmox Replication, Proxmox Ceph, Proxmox Mail Gateway, TrueNAS (Systems, Storage, and
Protection), Kubernetes, vSphere (hosts, datastores, networks, Activity, and Health reasons), Docker
native surfaces (Applications, Images, Networks, Storage, Swarm, and host drawers), shared
resource-drawer deferred-metrics **LATEST READINGS** notes (TrueNAS, vSphere, and Standalone), and
platform Active Alerts tables, stale row cues (such as `Stale data · <age>`, or compact `Stale ·
<age>` on narrow phone Docker and TrueNAS tables), tooltips, and open-drawer notices tick their
silence ages live in lockstep with the top banners from validated provider
`sourceStatus.<provider>.lastSeen` timestamps (ignoring fresh linked-agent timestamps and unset pre-2000 zero timestamps, keeping healthy rows unsubscribed from the clock, and using
`aria-live="off"` on ticking drawer notices so screen readers are not re-announced).

### Proxmox VE Overview

On builds with the **Last Proxmox VE reading** detail, **Proxmox → Overview**
names up to three stale nodes and counts the rest. The age is the time since
the node's last reading from Proxmox VE, not the age of a linked Pulse
agent's report. If two nodes share a name, use the connection or cluster shown
in brackets to find the right node. Pulse shows the node ID if those labels
do not distinguish it. **No reading time reported** means Pulse has no usable
timestamp for that node. If only guest readings are stale, the notice counts
the affected guests instead.

**Some Proxmox VE collections failed** means Pulse recorded a collection
error, not just that a reading got old. It shows its own live-ticking
**Last Proxmox VE reading** detail naming up to three failing nodes
(disambiguated by installation or cluster, ordered by longest silence first,
plus an overflow count, or counting affected guests when only guests failed).
Both warnings can appear together.
Use the matching connection in [Scheduler Health](../api/SCHEDULER_HEALTH.md#compare-two-poll-snapshots)
to check the recorded result. A missing warning is not a substitute for
checking that [the affected readings advanced](#check-what-is-still-moving).

### Mail Gateway, TrueNAS and Kubernetes

- **Proxmox → Mail Gateway** (`/proxmox/mail`: **Some Mail Gateway readings are stale.** `Affected uptime, mail-flow, quarantine, and queue figures reflect the last successful Mail Gateway poll, not current conditions.`)
  for silent gateways, alongside a separate structured warning banner
  (**Some Mail Gateway collections failed.** `Affected uptime, mail-flow, quarantine, and queue figures may be missing or out of date. Check the affected Mail Gateway connections in Settings.`)
  for failed connections and explicit PMG `error`/`failed`/`unauthorized`
  collection failures. A failed connection's latest attempt is not a reading.
  Each banner clears independently and namesake gateways are told apart by host.
- **TrueNAS → Storage** (`/truenas/storage`: **Some TrueNAS storage readings are stale.** `Affected pool, dataset, and disk capacity, health, and temperature figures reflect the last successful TrueNAS poll, not current conditions.`)

Those two banners clear when live polling recovers or the filters leave only
current readings. Their detail lines (`Last Mail Gateway reading: ...` and
`Last TrueNAS reading: ...`) name up to three affected sources, ranking sources that have never delivered
a reading since startup first, then longest silence first across provider
timestamps and backend staleness ages.
The rest are counted as `more gateway` / `more gateways` or `more system` /
`more systems`.

In **TrueNAS → Health Alerts** and **VMware / vSphere → Health Signals**,
explicit provider collection failures (`error`, `failed`, or `unauthorized`)
label affected rows **Collection error** (`Collection error · <age>` when a
valid provider `lastSeen` timestamp is present, without borrowing an unrelated
impaired source's aggregate `telemetry_stale` age when `lastSeen` is absent)
instead of **Stale data**. Both `collection error` and `stale data` match
affected alert rows in search, while quiet staleness continues to show **Stale
data**.

**Kubernetes** (`/kubernetes/*`) shows its page-level warning across all seven
tabs, including direct bookmarks. Check which warning you see:

| Warning | Where to look |
| --- | --- |
| **Some Kubernetes readings are stale** | The Kubernetes readings have aged out. Check whether the Pulse agent is still sending Kubernetes reports. |
| **Some Kubernetes collection sources are degraded** | Pulse recorded a Kubernetes collection problem. Check the agent and its connection to the cluster API, even if the last report was recent. |

Both warnings can appear together. Each clears when its affected sources
recover, so one clearing does not establish recovery for the other. Neither
warning is triggered by a pending Kubernetes source or stale readings from
an unrelated host agent alone. Each warning has its own
`Last Kubernetes reading: ...` detail for up to three affected clusters
(`more cluster` / `more clusters` for the rest). Clusters with no reading
time or age come first, then those with the longest silence. The age is from the
Kubernetes report, not the linked host agent's last update. When no cluster
row is affected, look for the affected-resource count instead. See
[Stale Kubernetes readings](../KUBERNETES.md#stale-kubernetes-readings)
for how to check the affected rows.

### Docker

**Docker** tabs likewise show filter-aware stale-readings banners with a live-ticking `Last Docker reading: ...` detail line naming up to three quiet hosts or Swarm managers longest silence first and counting remaining hosts (`more host` / `more hosts`, without re-announcing the status region),
ranking sources that have never delivered a reading since startup first: **Docker → Applications** (`/docker/applications`: **Some Compose application readings are stale.** `Affected service, container, and status figures reflect the last successful Docker report, not current conditions.`),
**Docker → Images** (`/docker/images`: **Some Docker image readings are stale.** `Image inventory, container usage, and update-check figures reflect the last successful Docker report, not current conditions.`), **Docker → Networks** (`/docker/networks`: **Some Docker network readings are stale.** `Attached containers, subnets, and network state reflect the last successful Docker report, not current conditions.`), **Docker → Storage** (`/docker/storage`, unified across engine disk usage and volumes: **Some Docker storage readings are stale.** `Disk usage, reclaimable space, and volume figures reflect the last successful Docker report, not current conditions.`), and **Docker → Swarm**
(`/docker/swarm`, one unified banner across active Services, Tasks, Swarm Nodes, Secrets, and
Configs sections: **Some Docker Swarm readings are stale.** `Service replicas, task states, Swarm
nodes, and secret or config metadata reflect the last successful Docker report, not current
conditions.`).

When a Docker source reports an explicit `error`, `failed`, or `unauthorized` collection failure,
each Docker tab shows a separate collection-failure banner (**Some Compose application collections
failed.**, **Some Docker image collections failed.**, **Some Docker network collections failed.**,
**Some Docker storage collections failed.**, and **Some Docker Swarm collections failed.**) with its
own live-ticking `Last Docker reading: ...` detail line, and affected rows, Compose status pills,
network attachment cards, open drawers, host drawers, and Docker **Active Alerts** rows label the
fault **Collection error** (`Collection error · <age>` when a valid Docker `lastSeen` timestamp is
present, ticking live without adopting unrelated agent or resource-wide staleness ages) rather than
**Stale data**, while preserving worse container, Swarm, and alert verdicts.

During Docker collection, registry image-update lookups share a 2-minute
per-cycle budget (capped at 60 seconds per lookup). Lookups not started before
that budget ends are deferred to a later cycle and leave the container's update
status unknown while still reporting the container. If the collection cycle
deadline expires before inventory gathering completes, the agent fails the
cycle instead of sending a partial report so Pulse keeps the last complete
inventory rather than dropping late-collected containers, networks, or volumes.

### Disks and storage pools

Stale physical disk temperatures and SSD life stay muted as last known without triggering live **Running Hot**, and temperature or SMART history charts defer until live reporting recovers.
**Storage Pools** also switch clear stale pools to amber **Stale** (leaving **Healthy**, joining **Needs attention** and warning counts, and sorting ahead of fresh healthy pools), while preserving worse explicit pool states (Faulted, Suspended, Removed, Offline, Critical, Failed, Unavailable, Degraded, Warning) and alert headlines with an inline amber **Stale data** cue on both desktop and phones while keeping retained usage bars visible.
When a storage pool or physical disk source reports an explicit collection failure, **Storage Pools**, **Physical Disks**, **Physical Disks & SMART** cards, linked storage-pool disk summaries, and open pool or disk drawers label the fault **Poll failed** rather than quiet **Stale** or **Stale data**, while keeping the last-known reading age, pool or disk fault verdict, and failure reason visible.

### Proxmox Backups

**Proxmox Backups** (`/proxmox/backups`) shows a structured warning banner (**Some Proxmox backup readings are stale.** `Protection status, job counts, and restore points show the last values received before polling stopped.`) for silent sources alongside a separate structured warning banner (**Some Proxmox backup collections failed.** `Protection status, job counts, and restore points for affected sources show the last values received before polling failed. Check the affected Proxmox VE or PBS connections in Settings.`) for explicit PVE or PBS `error`/`failed`/`unauthorized` collection failures, each clearing independently with a live-ticking `Last backup reading: ...` detail line naming
up to three quiet or failed PVE or PBS sources (never-read sources first, then longest silence first) with
namesake disambiguation and overflow counts (`more source` / `more sources`, without re-announcing
the status region), staying visible while **Backup servers** remain mounted during inventory loading or failure, alongside amber **Stale data** header cues on **Backup health** and **Backup jobs** and
scoped stale cues and drawer notices on affected **Coverage** rows, **By date** restore points, and **Backup servers** while ignoring optional stale host agents when provider polling itself is
healthy.
When any affected backup source failed collection, **Backup health** and **Backup jobs** headers show **Poll failed** (downgrading to **Stale data** when only quiet sources remain), and affected **Coverage** and **By date** rows and open drawer headers show **Poll failed · <age>** or **Poll failed** (dated strictly from failed sources so a quiet sibling never invents an age for a never-read failure) and match `poll failed` and `collection error` in search.

### Infrastructure Map

**Infrastructure Map** (`/map`) separates explicit monitoring source and Proxmox VE, PBS, or PMG connection collection failures from quiet staleness so failed polls never render as healthy green tiles.
Filter-aware banners show **Some map collections failed.** (or **Some map collections failed and other readings are stale.** when both conditions are present), affected hosts show **POLL ERR** header pills, and the inspector drawer and storage pools show **Collection error** badges with the failure reason (redacted to **Collection error** under **Hide names**).
Collection-error resources remain visible under the **Critical & warning** filter and clear automatically on live recovery.

### Availability

**Availability** (`/availability`) shows a filter-aware warning banner above both **Table** and
**Fleet** views (**Some availability check readings are stale.** `Affected checks show the last result received before polling stopped. Newer outages or recoveries may be missing.`) with a
live-ticking `Last availability check reading: ...` detail line naming up to three quiet checks
(never-read sources first, then longest silence first) with remote probe-agent (`via <host>`),
partial multi-location (`<reporting>/<expected> locations`), and duplicate-name endpoint qualifiers
plus overflow counts (`more check` / `more checks`, without re-announcing the status region),
reacting dynamically to active search and status filters and clearing on live recovery.

### Machines and Workloads

**Machines** (`/standalone/machines`) surfaces amber **Stale data** (or `Stale · <age>`) cues and drawer notices when Pulse Agent telemetry stops updating while preserving offline, degraded, and
alert states. Both **Machines** (`/standalone/machines`) and **Machines → VMs** (`/standalone/vms`)
show table-level stale warning banners (`Telemetry is stale for ... CPU, memory, disk, and sensor readings shown are last known values until their agents report again.` and `Host agent telemetry is stale for ... VM states and metrics shown for affected guests are last known values.`) naming up to
three quiet hosts (`+N more`) with hosts that have never reported a reading time ranked first (`(no reading time reported)`), followed by timed stale hosts longest silence first (preferring
live-ticking timestamps over static backend ages, collapsing duplicate VM host entries by keeping
the longest silence, falling back to `sourceStatus.agent.lastSeen` on standalone VMs, and treating
unset pre-2000 zero timestamps as missing so never-reported hosts show `Stale data` / `stale` / `—`
rather than a multi-century age). **Workloads** (VMs and containers across the Proxmox, vSphere, Docker, and Kubernetes pages) routes stale running and stopped workloads out of **Running** into **Attention**, displays inline **Stale** cues in rows and node group headers while retaining
last-known readings, and shows an amber **Readings are stale** notice in the guest drawer without flagging fresh hypervisor telemetry when only an optional linked agent is stale. On shared Proxmox VE and vSphere workload rows, explicit primary-provider collection failures (`error`, `failed`, `unauthorized`, or an error on an unestablished status) display **Collection error · <age>** (or **Collection error** when unaged, searchable via `collection error`) instead of `Stale · <age>` or `Stale data`, while explicit `stale` sources remain quiet staleness. Keep any stale,
last-known, or unavailable indication with the value.
