# Operational Trust

Operational Trust is Pulse v6's shared model for answering five operator
questions:

1. What needs attention now?
2. What evidence supports that conclusion?
3. Is the affected resource protected by usable recovery history?
4. What changed in the issue lifecycle?
5. Can Pulse offer a narrow action, and did fresh evidence verify its result?

Alerts, the Patrol attention queue, navigation counts, attached availability
checks, notifications, protection posture, and governed actions project the
same canonical records. None of those views owns a second writable lifecycle.

## Lifecycle states

| State | Operator meaning |
| :--- | :--- |
| `observing` | Evidence is being confirmed. This is not yet active work. |
| `open` | Current evidence supports an operational issue. |
| `acknowledged` | An operator has seen the issue. The issue is not resolved. |
| `suppressed` | The issue is temporarily removed from active attention with an actor, reason, and bounded expiry. |
| `resolving` | Recovery evidence exists, but the detector has not yet confirmed normal health. |
| `resolved` | Fresh detector evidence confirms that the issue no longer applies. |
| `stale` | The prior issue remains relevant, but its collection evidence is no longer current. |
| `unknown` | Permissions, completeness, provider state, or identity prevent a stronger conclusion. |

Missing observations never resolve an open record. Collector disconnects move
existing work to `stale`; permission or provider uncertainty moves it to
`unknown`. A successful action result also does not close a record. Only fresh
detector evidence can confirm recovery.

Acknowledgement is reversible and does not reduce the active issue truth.
Suppression requires a non-empty reason of at most 240 characters and an expiry
no more than 30 days in the future. The Patrol UI offers shorter 1-hour,
24-hour, and 7-day choices by default.

## Evidence

Every evidence envelope records:

- a stable opaque evidence ID;
- provider, collector, and optional provider instance;
- one canonical resource ID or one unresolved provider-scoped reference;
- observation, ingestion, and optional validity times;
- completeness, confidence, and permission state;
- an optional bounded payload reference and identity-correlation proof.

`fresh`, `complete`, and `confirmed` are independent dimensions. Partial,
denied, unavailable, stale, inferred, ambiguous, and unknown evidence is
represented explicitly and never upgraded to healthy by a client.

The attention detail response contains the retained envelopes needed for the
normal operator journey. An authorized client can request one exact envelope
through the evidence endpoint. If the record still links the evidence ID but
its bounded detail has expired, the endpoint returns `410
attention_evidence_detail_expired`; it does not pretend the evidence never
existed.

## Protection posture

Protection posture is evaluated server-side per canonical subject resource:

- `protected`: current usable protection satisfies policy;
- `attention`: protection exists but freshness, verification, or provider
  outcome needs attention;
- `unprotected`: sufficient evidence confirms that required protection is
  absent;
- `unknown`: identity, history, permissions, or collection coverage cannot
  support a stronger claim.

The response explains the conclusion, preserves provider-specific state, and
links the recovery and repository resources involved. Platform tables fetch
posture in batches of at most 200 resource IDs. They must not issue one network
request per row.

## Availability

An availability check attaches to an existing unified resource only when an
explicit link resolves or identity correlation yields exactly one candidate.
The relationship carries a stable relationship ID and the evidence ID that
supports it. Every configured check remains a source-owned inventory resource,
including an attached check. Correlation additionally projects its bounded
facet onto the matched platform row and detail; it never replaces the check
identity or copies the check's incident and service identity into the machine.
Ambiguous and unresolved checks remain visible with their typed correlation
state.

Availability success is time-bounded. A stale successful observation is
`stale`, not healthy. A failure enters the same alert lifecycle and Patrol
attention queue as other detectors.

To keep browser clock skew (such as a workstation whose daylight saving time or
UTC clock sits an hour off from the Pulse server) from marking live checks
falsely stale or hiding genuinely stale checks, the web UI anchors relative
ages and client-side freshness checks to live Pulse server wall time derived
from same-origin non-cached HTTP `Date` response headers and live WebSocket
`pong` timestamps. It deliberately avoids anchoring to monitoring snapshot
`lastUpdate` timestamps so a stalled monitoring loop cannot mask real
staleness. A hysteresis deadband (engaging above 2.5 seconds of measured skew
and releasing below 1.5 seconds) keeps NTP-synced browsers at an exact `0 ms`
offset. On earlier releases before server-clock anchoring (including v6.10.0),
the browser compares timestamps against raw local browser time, so syncing the
viewing machine's UTC clock and DST settings clears false staleness on those
releases.

Across **Machines** (`/standalone/machines`), **Machines → VMs**
(`/standalone/vms`), and **Availability** (`/availability`), pressing `Escape`
closes the expanded inline detail drawer while leaving open dialogs or external
form inputs undisturbed. On **Machines**, read-only and kiosk sessions hide the **Actions** column and
**Remove from Pulse** controls, agentless rows omit the row actions menu, and
the expanded machine drawer exposes a **View N VMs** link (or **View 1 VM**)
when standalone VMs exist alongside a two-step **Remove from Pulse**
confirmation (**Confirm remove** / **Cancel**) for agent-backed hosts. Non-admin
browser viewers and API tokens without `settings:write` (or `*`) likewise hide
the **Actions** column and **Remove from Pulse** controls while keeping
read-only machine facts visible.
Explicit Pulse Agent collection failures (`error`, `failed`, or `unauthorized`,
or an error before a status is established on a non-stale host) appear in a
separate **Agent collection failed** banner with **Collection error**
(`Collection error · <age>`) row cues and `(error)` in the **Agent** column,
distinct from quiet **Stale** (`Telemetry is stale`) rows.
Once the server drops a removed host, re-enrolling the same host ID brings it
back without a page reload. On **Machines → VMs**, **Reset filters** clears
active search, status, and host-scope filters, and on **Availability** the
**No checks match current filters** empty state exposes **Reset filters**
directly.

## Patrol workflow

The normal operator path is:

1. Open Patrol from the monitor shell.
2. Review the urgency-ordered active queue.
3. Select an item for impact, next step, resource, evidence, protection, and
   lifecycle detail.
4. Acknowledge it, or temporarily suppress it with a reason and expiry.
5. If an eligible Pulse Pro action is offered, review the server-owned plan,
   approve it, run it, and inspect execution and verification separately.

A calm state appears only when the lifecycle evaluation succeeded, coverage is
current, and no active item exists. A failed read or partial coverage never
becomes a calm claim.

The first governed action is a Docker container restart. It is offered only
for a uniquely identified container with fresh confirmed unhealthy evidence,
declared executor readiness, the required authorization scope, and the
`ai_autofix` entitlement. The action framework owns plan hashing, approval,
idempotent execution, durable audit, restart reconciliation, and verification.

Background Patrol action plans, including refreshed Patrol plans, stay open for
approval for 24 hours before expiring. Direct API and interactive action plans
keep the 5-minute default expiry. Live freshness, policy, and emergency-stop
checks still run when an approved plan executes.

Patrol views keep read failures explicit rather than turning them into empty or
healthy states. If loading an investigation (`Could not load investigation
history.`), a proposed action (`Could not load the proposed action.`), a run's
tool-call trace (`Could not load tool calls.`), the weekly digest, or verified
outcomes fails, Pulse displays an inline alert notice with a **Retry** button
and preserves any previously loaded evidence (noting it may be out of date)
instead of claiming no investigation, action, or tool call exists. Patrol
refresh-error, not-ready, paused, and stream-error banners announce failures
explicitly while keeping live token counters out of screen-reader status
regions. Completed run ages, last-check times, and verified receipt ages tick
live from the shared clock. After starting a re-investigation, **Re-investigate**
reappears automatically once its 60-second cooldown elapses without reloading
the page, and deleting a Patrol objective uses inline **Confirm delete** /
**Cancel** controls instead of a blocking browser confirmation dialog.

### Reading action outcomes and pending receipts

While the **Actions** inbox is loading its initial list, Pulse shows a status
notice (`Loading open actions…` or `Loading action history…`) instead of an
empty queue. Each action row's last-updated age ticks live while the page is
open and shows the full timestamp on hover. When no valid timestamp is
recorded, the age is omitted rather than shown as a zero time.

Once an action records a result, the action review dialog shows **Recorded
outcome** and a plain-spoken summary banner above **Action plan** so the final
state is visible without scrolling. The banner distinguishes five cases from the
recorded execution, compensation, and verification fields:

- completed and verified (`Action completed and was verified.`)
- stopped before making changes (`Action stopped before making changes.`)
- failed, with rollback verified (`Action failed, and Pulse confirmed the previous state was restored.`), rollback reported but unverified (`Action failed. The agent reported rolling back, but restoration was not verified.`), or automatic recovery incomplete (`Action failed and automatic recovery did not complete.`)
- ran, but post-action verification contradicted the expected state (`Action ran, but the resource is not in the expected state.`)
- finished, but the outcome could not be fully verified (`Action finished, but the outcome could not be fully verified.`)

Execution, compensation, and verification details remain separate below the
banner, with any raw agent report kept inside **Agent details**.

While an executed action is waiting for its durable agent receipt
(`receipt_pending`), the open dialog polls `GET /api/actions/{id}` every 4
seconds (pausing while busy or while the browser tab is hidden, and stopping
once the action reaches a terminal state). Polling only re-reads the recorded
action state and never dispatches the action a second time. If the execute HTTP
request loses its connection after Pulse has already dispatched the action once,
the dialog shows a waiting note inside the pending banner rather than a
contradictory red execution error, and clears stale request errors once a
terminal recorded outcome arrives.

### Governed Docker container updates

Direct in-place container updates run safety checks before pulling a new image
or stopping the container, and stop with **Action stopped before making
changes.** when:

- `AutoRemove` (`--rm`) is enabled, because stopping the container would remove
  it before Pulse can keep a backup.
- The container uses anonymous volumes, because recreating it would orphan that
  data in a new volume.
- Sibling containers share its network namespace
  (`network_mode: container:<id|name>`), because recreating it would disconnect
  them, or sibling containers cannot be inspected.

If a replacement container crashes or fails startup health checks, the agent
captures bounded, secret-redacted crash logs or health-check failure details
before deleting the failed replacement and runs rollback under an isolated
60-second context so an expired update deadline cannot cancel recovery. Pulse
records the outcome as `update_failed_rolled_back` (or
`update_failed_rollback_failed` when automatic recovery did not complete). After
a successful update, delayed backup cleanup waits 5 minutes and removes the
renamed backup container only if the replacement is verified running and
healthy. Otherwise the backup container stays on the host.

When pulling and recreating a container during an update:

- The agent forwards resolved host Docker or Podman registry credentials
  (username/password or OAuth `identitytoken`) to `ImagePull` in Docker's
  `X-Registry-Auth` format, unless local registry credential reads are disabled.
- Before creating the replacement container, the agent inspects the previous
  image and strips defaults inherited verbatim from that image (`Env`,
  `Labels`, `Entrypoint`, `Cmd`, `WorkingDir`, `User`, `StopSignal`,
  `Healthcheck`, unbound `ExposedPorts`, and `Volumes`) so the replacement
  adopts the new image's defaults while keeping your overrides, host port
  bindings, and custom or orchestrator labels.

The Docker agent checks image registries every 6 hours by default and serves the
cached verdict in between, preserving the original registry lookup timestamp on
cache hits rather than advancing it to the current time. Registry update
lookups share a 2-minute per-cycle budget (capped at 60 seconds per lookup) so
a slow or stalled registry or proxy cannot starve container, image, volume, or
network collection. Once that budget is spent, remaining lookups are deferred
to the next report: those containers stay in the inventory with an unknown
update status rather than being dropped, and manual **Check updates** results
count them separately from skipped containers (`<N> deferred to the next
report`). If a collection cycle's deadline still expires before all containers,
images, volumes, and networks are gathered, the agent fails the cycle instead
of sending a partial report so Pulse keeps the last complete Docker inventory.
Container **Update**, **Current**, and **Check failed** tooltips and accessible
labels end with `Checked <age> ago` from the reported check time and tick live
while open so you can tell whether a cached verdict is fresh or hours old.
Digest-pinned (**Pinned**) and host-built (**Local**) images have no registry
tag to check and appear as neutral states rather than **Check failed**. All
container update verdict badges, including read-only **Update**, **Current**,
**Check failed**, **Pinned**, and **Local** badges, are keyboard-focusable and
show their details on hover, keyboard focus, tap, `Enter`, or `Space`
(dismissible with `Escape` or blur) without expanding the parent table row.

When an image update is available but server-evaluated readiness marks `update`
unavailable, the locked amber **Update** pill reflects why:

- When the refusal is `command_agent_disconnected` because remote commands are
  enabled on the host but its command channel is offline, the locked **Update**
  pill links directly to
  [Command agent is not connected](DOCKER.md#command-agent-is-not-connected)
  with tooltip and accessible label
  `Update available. Command channel to <host> is offline. Open Help for the connection checks.`
  so you can check the connection state instead of reinstalling the agent or
  retrying blindly. If a reinstall with a new token is still refused on
  reconnect because an older unexpired token remains bound to the same agent
  ID, check the server warning (`bound_by_token_ids`, `bound_by_token_names`)
  and revoke the superseded token in **Settings → Security → API Access** so
  the running agent is admitted on its next reconnect without reinstalling
  again.
- When remote commands are disabled on the host (`command_agent_disconnected`
  with commands off), operators with infrastructure settings access in an
  interactive session see `Update available. Click to enable remote commands on <host>.`
  and open the inline enable-commands dialog directly, while read-only or
  non-admin sessions see `Update available. Remote commands are off on <host>.`
- Other refusals, including when command access on the host is unknown, stay on
  the passive locked **Update** badge displaying the refusal reason.

In the Docker host drawer, container-update commands show failure reasons
visibly in an inline alert notice when a command ends in `failed`, `error`,
`timed_out`, `timeout`, or `expired` (instead of hiding them in a hover
tooltip), ignore unset or zero-time last-checked timestamps, and label
**Check updates** as **Queuing check…** while queueing. For Docker Compose
applications, **Deployments** and **Recent activity** show deployment state
badges (including **Outcome unknown** when a failed record carries
`operator_force_failed`), post-deploy image digest and linked HTTP check
observations, and live relative ages. **Live container logs** streams the
latest 30 masked lines (`Following <container>` once connected), explains when
no containers report live log IDs, and surfaces fetch failures in an inline
alert notice.

## Alert incident timelines, snooze, and history

Operators investigating active or past alerts in **Alerts → Overview**
(`/alerts/overview`) and **Alerts → History** (`/alerts/history`) read the same
canonical incident records:

- **Incident timelines** display one status badge per incident (showing open
  acknowledged incidents as acknowledged rather than duplicating badges), omit
  unset or zero-time (`0001-01-01T00:00:00Z`) `closedAt` timestamps rather than
  rendering invalid dates, and keep loaded evidence on screen while **Refresh**
  (`Refresh timeline`) fetches updates. **All** and **None** quick filters
  select or clear all event types, and saving an incident note blocks duplicate
  overlapping submissions.
- **Resource incidents** show readable alert-type and severity labels, omit
  unset or zero-time `closedAt` timestamps, surface live last-breach details
  inline for open occurrences without requiring hover, and provide an inline
  **Retry** control if loading fails. Expanding an incident shows the 6 most
  recent matching events by default. When more events match, use **Show all
  `<n>` events** and **Show last 6 events** to toggle the full list.
- **Alert History durations, Alert frequency chart, and empty-state recovery:**
  in **Alerts → History**, ongoing active alert rows and mobile cards tick their
  duration live from the shared clock while resolved rows keep their recorded
  duration. The **Alert frequency** chart makes each full-height period bucket
  selectable via mouse, keyboard focus, or touch (dismissing tooltips on
  `Escape` or blur), highlights the selected period even for 0-alert quiet
  periods, and displays the selected period count and severity breakdown inside
  the **Filtered Range** chip. When active filters or a quiet selected period
  match zero alerts, **Show all periods** and **Clear filters** restore the
  unfiltered history in one click.
- **Non-recovery alert closures in History:** alerts that close without their
  underlying condition clearing never display as `resolved`. They keep distinct
  neutral-blue badges (**moved to agent** for `moved_to_agent`, **runtime
  muted** for `container_runtime_muted`, and **closed** for other non-recovery
  closures) alongside their non-recovery explanation so an agent handoff or
  muted container runtime is never mistaken for a recovery.
- **Plain-language system alert labels, recovery links, and resource routing:**
  across **Alerts → Overview**, **History**, **Delivery Log**, **Snooze**, and
  **Resource Incidents**, Pulse maps canonical system and availability alert
  types to plain-language labels (**Monitoring stalled**, **Watchdog Delivery**,
  **Monitoring Interruption**, **Watchdog State**, **Notification Delivery**,
  **Backup Evaluation**, **Metrics Persistence**, and **Availability Check**).
  Active Pulse system alert cards in **Alerts → Overview** include direct
  recovery links (**Check monitoring progress**, **Review delivery activity** to
  `/alerts/notifications#notification-delivery-activity`, **Open external
  watchdog** to `/alerts/notifications#external-watchdog`, **check monitoring
  recovery steps**, **Open Proxmox Backups**, and **Check metrics storage
  health**). Resource links on active alert cards route straight to their owning
  platform tab or resource (including PBS, PMG, Ceph, Proxmox disks, TrueNAS
  storage/apps/VMs/shares, VMware datastores/networks/VMs, Docker and Kubernetes
  sub-tabs, and standalone `agent-*` alerts on **Machines**).
- **Per-alert snooze** in **Alerts → Overview** displays the target alert
  subject (resource name and alert type) and the calculated local expiry time
  beside each duration preset. The action tracks the live clock so **Resume**
  returns to **Snooze** automatically once the snooze expires.
- **Clearing alert history** under **Administrative Actions** in
  **Alerts → History** via **Clear All History** (requiring alert-policy write
  authority, `settingsCapabilities.alertPolicyWrite`, and hidden in read-only
  sessions) opens an inline confirmation
  panel (**Confirm Clear All History** / **Cancel**) warning that all historical
  alert records will be permanently deleted, instead of a blocking browser
  confirmation dialog, and prevents duplicate clear requests while clearing is
  in progress.

## External watchdog status

Because Pulse cannot send an in-app alert if its own host, process, or
monitoring loop stops, **Alerts → Notifications** (`/alerts/notifications`)
includes an **External watchdog** card that pings a Healthchecks-compatible
service on another machine or network every minute and sends `/fail` when the
monitoring loop stalls, a poll stays wedged past its stall threshold with no
sibling progress, or `metrics.db` persistence writes stay stalled for 3 minutes
(bounded 45-second write transactions, accompanied independently by the in-app
`metrics-persistence` warning alert evaluated every 30 seconds). See
[Metrics History](METRICS_HISTORY.md) and
[Detect when Pulse cannot alert](AVAILABILITY.md#detect-when-pulse-cannot-alert).
Configure a 3-minute grace period at the remote watchdog. Clearing the field in
Pulse removes the saved URL but does not pause the remote check.

- **Dispatch stalls and per-attempt freshness:** when due scheduled polls sit
  unclaimed past the poll stall budget without a worker dequeueing or returning
  work, Pulse withholds a healthy heartbeat and sends `/fail` (aged from the
  continuous due backlog rather than the heap head, while an empty or
  future-only queue stays healthy). Pulse also re-reads monitoring progress
  before every watchdog HTTP attempt, including retries after a transient
  delivery failure, so an expired healthy sample never renews the external
  heartbeat and a recovered monitor stops sending `/fail`.
- **Credential-safe URL storage and destination bounds:** once saved,
  `GET /api/alerts/deadman/config` returns `***REDACTED***` rather than the
  secret-bearing ping URL, and the form shows **Remove** (or **Show** /
  **Hide** while entering a new URL). Outbound pings include only Pulse health
  and UTC timestamps, never infrastructure names, alert contents, or
  credentials. To keep the watchdog independent and block SSRF, Pulse rejects
  same-host, loopback, unspecified, link-local, and cloud metadata, credential,
  or platform service hosts and addresses (including IPv4 destinations embedded
  in NAT64, 6to4, Teredo, or ISATAP IPv6 addresses) at save time and dial time.
  On hosted Pulse Cloud, organization administrators also receive HTTP `403`
  without persisting the URL when saving a private-network or LAN watchdog
  destination, while self-hosted LAN watchdogs remain allowed. Configuration
  backup imports (`POST /api/config/import`) enforce the same hosted-tenant
  outbound policy on `deadMan.pingUrl`, rejecting the archive with HTTP `403`
  before staging anything if it targets a blocked private-network or LAN
  address.
- **Live polling and status badges:** the card polls
  `GET /api/alerts/deadman/status` every 30 seconds while open and provides a
  manual **Refresh** button (`Refreshing…` while loading, releasing itself if a
  pending refresh stalls for a full poll interval). Watchdog states report as
  **Not configured**, **Starting**, **Heartbeat healthy**, **Delivery failing**,
  **Monitoring stalled**, **Configuration invalid**, or **Configuration
  unavailable**.
- **Client-side truthfulness guards:** if a status read fails, the badge shows
  **Status unavailable** while keeping the last confirmed snapshot visible with
  a **Last known status** line. If no fresh read settles within 60 seconds, the
  badge shows **Status read overdue**. If a `healthy` snapshot's last
  successful heartbeat is older than the recommended grace window, the badge
  switches to **No recent heartbeat** so a fresh status read is never mistaken
  for a live heartbeat.
- **Heartbeat and interruption evidence:** **Last success** and **Monitor
  progress** tick live in relative time, show exact UTC timestamps on hover,
  and display `Never` or `Waiting` when unset or zero-time. **Consecutive
  failures** tracks failed outbound pings. **Last interruption** reports any
  post-restart monitoring gap of two minutes or longer (also recorded in alert
  history), formatting multi-hour and multi-day gaps as `Xh Ym` or `Xd Yh` and
  distinguishing **clean restart** (`Stopped:`) from **unexpected stop**
  (`Last known progress:`) alongside `Restarted:` in UTC. See
  [Alerts API](API.md#-alerts) for the exact `/api/alerts/deadman/*` routes.

## Alert intent policies and bulk threshold editing

Operators tuning alert sensitivity on **Alerts → Thresholds**
(`/alerts/thresholds`) have two guardrails that work alongside per-resource
thresholds:

- **Alert intent & grace:** the collapsible **Alert intent & grace** card
  (**Configure policies** / **Hide policies**) shows a summary line while
  collapsed listing active guest offline grace, availability grace,
  operator-state honoring, backup-aware deferral, and resource override counts
  (or `Using inherited alert behavior`). If loading fails, an inline **Retry**
  action reloads the policy without reloading the page. Grace, post-backup
  grace, and maximum backup deferral inputs take whole seconds (up to 30 days /
  `2,592,000` seconds).
- **Safe policy preview and override removal:** **Preview current policy**
  evaluates the **saved** policy without mutating live alerts. An inline notice
  warns to click **Save override** first when you have unsaved edits, and
  preview applies to listed resources rather than child machine disks or
  sensors. Preview results report **Would activate alert**, **Waiting in grace
  period**, **Suppressed as expected transient**, or **Condition clear** with
  effective grace and remaining durations, active operator-state or backup
  contexts (with exact UTC timestamps on hover), and any backend warnings.
  Deleting a saved per-resource override via **Remove override** requires inline
  confirmation (**Confirm remove** / **Cancel**). See
  [Alerts API](API.md#-alerts) for `/api/alerts/intent-policies` and
  `/api/alerts/intent-policies/preview`.
- **Resource monitoring mode and direct restore:** in **Alerts → Thresholds →
  Alert intent & grace → Configure policies → Per-resource override and
  preview**, selecting a resource whose monitoring mode is not normal shows a
  **Resource monitoring mode:** banner (**Alerts muted**, **Expected offline**,
  or **Retired**). **Operator state override** above that banner only chooses
  whether the selected signal honors or ignores the resource's monitoring mode.
  It does not change the resource's own mode. For **Alerts muted** or **Expected
  offline**, operators with monitoring-metadata write access can choose
  **Resume normal monitoring** to restore **Normal monitoring** while keeping
  unrelated saved overrides (such as maintenance windows, criticality, notes, or
  remediation policy) and automatically refreshing an active preview. Under
  **Proxmox → Backups → Backup servers**, non-normal Proxmox Backup Server
  headers show the same **Alerts muted**, **Expected offline**, or **Retired**
  badge, with an inline **Resume monitoring** button for **Alerts muted** and
  **Expected offline**. **Retired** resources require restoring **Active**
  lifecycle in the resource's **Manage** tab.
- **Bulk Edit Settings:** selecting rows in a Thresholds table and opening
  **Bulk Edit Settings** stages overrides across Proxmox nodes/VMs/LXCs, Docker
  containers, Agent hosts, Agent disks, and PBS servers while filtering each
  staged metric to what the target resource supports (for example, `Disk %` on
  Agent Disks, `Disk Temp °C` on Agent Hosts, and `CPU %` / `Memory %` on Docker
  Containers and PBS Servers). Zero-column tables such as Kubernetes Namespaces
  and vSphere Networks omit bulk edit. Untouched fields remain **Unchanged**.
  **Apply to `<n>` item(s)** stays disabled until at least one threshold is
  staged and every numeric input is within range (`1`–`100` for percentage
  metrics, `20`–`120` for temperature sliders including **Disk Temp °C**,
  `0.01`–`10000` for MB/s throughput metrics), displaying an inline range error
  (`Enter a value between <min> and <max>.`) and per-metric **Clear** buttons.
  Applying bulk edits marks the page dirty immediately so background refreshes
  cannot overwrite your staged changes before you save.
- **Card controls, Docker defaults, and saved override notes:** at compact
  widths (below `1728px` for Proxmox VMs & Containers, or narrow viewports),
  Thresholds renders cards with the same **Select all** toolbar, per-card
  checkboxes, floating **Bulk Edit** bar, expandable per-metric **Alert Delay
  (s)** controls, and **Global Defaults** **Reset to factory defaults** action
  as the table view. **Container Runtimes** includes a **Global Defaults**
  offline-alerts toggle that marks unsaved changes on both desktop and mobile.
  Overridden rows and cards display the **Custom** badge and keep saved
  override notes visible across subsequent edits on Proxmox guests, guest
  disks, Docker containers, agent hosts, agent disks, PBS, PMG, and Proxmox
  storage, with a non-empty note counting as a saved override.
- **Filter recovery and empty states:** searching or filtering on **Alerts →
  Thresholds** keeps platform, host, and guest sections mounted with
  filter-specific empty messages (instead of misleading unconfigured-resource
  copy) and surfaces an inline **Reset filters** button in both the page-level
  filtered empty state and individual desktop or mobile card sections so
  zero-match filters clear in one click.
- **Configuration tabs, delivery health, and queue recovery access:** The
  **Notifications** tab and destination links (**Review delivery activity**,
  **Set up where alerts go**, **Manage destinations**) require an
  organization-manager or instance-administrator browser session (or an API
  token with `settings:read` or `*`) and are hidden in read-only sessions. The
  **Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on
  delivery**, and **Clear All History** follow alert-policy write authority
  (`settingsCapabilities.alertPolicyWrite`), admitting instance administrators,
  organization owners/admins, browser/proxy users with an explicit RBAC `write`
  grant on `alerts` (such as the built-in `operator` role), and API tokens with
  `monitoring:write` (plus `settings:read` for scoped API tokens on
  configuration tabs), so non-admin RBAC alert operators edit thresholds and
  schedules through `PUT /api/alerts/config` without reading
  `/api/notifications/*` while existing escalation targets remain preserved.
  **Alerts → Overview** skips `GET /api/notifications/health` probes for
  sessions without notification-health access (`settings:read`,
  `settings:write`, or org-manager/admin authority), and queue-level **Retry
  retained deliveries** and **Dismiss retained failures** controls require an
  instance administrator (or an API token with `settings:write` or `*`) rather
  than an organization-scoped manager.

## API and authorization

Read routes require `monitoring:read` (or legacy `ai:execute`):

- `GET /api/ai/patrol/attention`
- `GET /api/ai/patrol/attention/summary`
- `GET /api/ai/patrol/attention/receipts`
- `GET /api/ai/patrol/attention/{id}`
- `GET /api/ai/patrol/attention/{id}/evidence/{evidenceId}`

Lifecycle mutations require `monitoring:write` (or legacy `ai:execute`):

- `POST /api/ai/patrol/attention/{id}/acknowledge`
- `POST /api/ai/patrol/attention/{id}/unacknowledge`
- `POST /api/ai/patrol/attention/{id}/suppress`
- `POST /api/ai/patrol/attention/{id}/unsuppress`

Suppression body (maximum 4 KiB):

```json
{
  "reason": "Planned host maintenance",
  "expiresAt": "2026-07-20T08:00:00Z"
}
```

Offering and planning a Docker container restart through Patrol attention requires all three action capabilities (`plan`, `approve`, and `execute`) and an active `ai_autofix` entitlement, and is refused in mock mode with HTTP `403` (`attention_action_mock_mode`):

```text
POST /api/ai/patrol/attention/{id}/actions/restart/plan
```

Action decision, execution, detail, and audit use `/api/actions`, with separate scope and role checks per stage:

| Endpoint | Token scopes | Session / RBAC capability |
| :--- | :--- | :--- |
| `POST /api/actions/plan`, `POST /api/actions/{id}/refresh` | `actions:plan` or `ai:execute` | `plan` on `actions` (or `write` on `ai`) |
| `GET /api/actions`, `GET /api/actions/pending`, `GET /api/actions/{id}`, `POST /api/actions/{id}/decision` | `actions:approve` or `ai:execute` | `approve` on `actions` (or `admin` on `ai`) |
| `POST /api/actions/{id}/execute` | `actions:execute` or `ai:execute` | `execute` on `actions` (or `admin` on `ai`) |
| `POST /api/actions/{id}/force-fail` | `settings:write` (instance-wide, non-org-bound) | Instance administrator plus `execute` on `actions` |

Under the default authorizer (without custom RBAC grants), browser and proxy sessions require administrator privileges for every action capability. Action decisions, execution, and live agent pre-dispatch checks require a human-bound API token (tokens minted by callers without action review or execution authority have action capabilities withheld and return HTTP `403` `action_capability_denied`). Long-running action admission revalidates live session or token revocation and scope changes before execution.

`POST /api/actions/{id}/force-fail` is a local administrator escape hatch for an action wedged in `executing` when its agent never returned durable completion evidence. It only terminalizes the audit record (never sending, resending, or cancelling anything on the agent transport), refuses already-final actions, and is excluded from external agent capabilities and Relay mobile routes.

In the **Actions** (`/actions`) UI, browser sessions without action approval access (non-admin viewers without custom RBAC action grants) and scoped API tokens without `actions:approve`, `ai:execute`, or `*` see an **Action review requires approval access** notice instead of firing `/api/actions` requests. Patrol watch-only autonomy checks (`/api/ai/patrol/autonomy`) additionally require administrator `settings:write` authority so viewer and scoped sessions do not trigger HTTP `403` requests.

Across **Patrol** (`/patrol`, `/patrol/protection`, and `/patrol/activity`), UI polling, controls, and Settings links mirror those same session capabilities so non-admin viewers, organization managers, read-only demo sessions, and scoped tokens keep truthful status readback without firing guaranteed-403 requests or showing false refresh-error banners:

- Reading `/api/settings/ai` requires `settings:read` and `settingsCapabilities.pulseIntelligenceRead`, and Patrol links to **Settings** (`/settings/system-ai-*`, including **Check Patrol model**) are hidden in read-only sessions or when AI settings are unreadable.
- Changing Patrol configuration (`POST /api/settings/ai/update`, `PUT /api/ai/patrol/autonomy`, autonomy acknowledgements, provider tests, and readiness checks) requires an editable instance-administrator session with `settings:read` and `settings:write` (while read-only demo sessions with auth disabled still read autonomy truthfully).
- Starting a Patrol run (`POST /api/ai/patrol/run`) requires an editable session with `settingsCapabilities.patrolRun` (`RequireAdmin` and `ai:execute`).
- Triaging Patrol findings (acknowledge, resolve, snooze, dismiss without a free-text note, and reopen dismissed `finding_` entries) requires an editable session with `ai:execute` (when token-authenticated). When triage is withheld in read-only sessions or for API tokens without `ai:execute`, the row **Finding options** menu is replaced by a direct **Copy summary** button while existing findings and notes stay readable.
- Adding or editing finding notes (**Add Note**, **Edit note**, and the optional dismissal note field), starting or re-running investigations (**Investigate**, **Re-investigate**), and creating, editing, or deleting Patrol objectives (`/api/ai/patrol/objectives`) require an editable session with `ai:execute` and `settingsCapabilities.actionApprove` (mirroring backend `ActionExecute`/`ActionPlan` prompt-context and investigation authority). Non-admin viewers without action authority can still read existing notes, read objectives, and dismiss findings without a note.
- Creating (**Create rule from this**) or removing manual Patrol suppression rules (`POST /api/ai/patrol/suppressions`, `DELETE /api/ai/patrol/suppressions/{id}`) requires an editable instance-administrator or organization-manager session (`settingsCapabilities.infrastructureRead`) with `ai:execute`, while non-admin viewers, tokens without `ai:execute`, and read-only sessions keep read-only rule visibility.
- In an expanded finding's proposed-action card, the review button shows **View action** instead of **Review and approve** or **Review and run** when the session can inspect the proposed action but cannot act on it (read-only sessions, tokens without `ai:execute`, or sessions without `settingsCapabilities.actionApprove`), keeping action-review inspection accessible.
- Infrastructure links (`/settings/infrastructure`) from Patrol (including the install-command link in Patrol's commands-off diagnosis notice) and shared platform health notices (outdated agent, outdated sensor setup, and APT upgrade notices) are shown only to editable sessions with `settingsCapabilities.infrastructureRead`, while the diagnosis and health notices themselves remain visible to every viewer.

In a resource's **Manage** tab (`PUT`/`DELETE /api/resources/{id}/operator-state`), browser and proxy sessions require `settingsCapabilities.actionApprove` in addition to monitoring-metadata write access to change **Lifecycle**, **Never auto-remediate**, or **Automatic action limits**, or to use **Clear all overrides** while any of those remediation fields is non-default (API tokens keep the documented `monitoring:write` or `*` scope). Non-admin sessions without action-review access keep truthful readback of those fields and can still update monitoring mode, priority, notes, and maintenance windows cleanly.

All IDs are opaque. Clients must path-escape operational-record and evidence
IDs because canonical IDs can contain `/`, `:`, and provider-specific
segments.

## Metrics

The `/metrics` listener exposes ten Operational Trust counters and histograms
under `pulse_operational_trust_*` (`internal/operationaltrust/metrics.go`).
Labels use closed, low-cardinality vocabularies. Resource IDs, evidence IDs,
provider-instance names, actors, and destination IDs never appear as labels:

| Metric | Type | Labels / bounded values |
| :--- | :--- | :--- |
| `pulse_operational_trust_observation_to_open_seconds` | Histogram | None (elapsed seconds from first observation to open record) |
| `pulse_operational_trust_open_to_notification_enqueue_seconds` | Histogram | None (elapsed seconds from open transition to notification enqueue) |
| `pulse_operational_trust_evidence_observations_total` | Counter | `source` (bounded provider or `other`), `state` (`current`, `stale`, `unknown`, `partial`, `unavailable`, `partial_permission`, `denied`) |
| `pulse_operational_trust_identity_correlations_total` | Counter | `outcome` (`attached`, `standalone`, `ambiguous`, `unresolved`, `other`) |
| `pulse_operational_trust_protection_posture_evaluations_total` | Counter | `state` (`protected`, `attention`, `unprotected`, `unknown`, `other`) |
| `pulse_operational_trust_protection_posture_evaluation_failures_total` | Counter | `reason` (`invalid_policy`, `invalid_posture`, `store`, `provider`, `other`) |
| `pulse_operational_trust_notification_delivery_total` | Counter | `outcome` (`queued`, `retry`, `sent`, `failed`, `dead_letter`, `cancelled`, `other`) |
| `pulse_operational_trust_active_count_mismatch_total` | Counter | None (canonical active count vs attention projection mismatches) |
| `pulse_operational_trust_action_offers_total` | Counter | `eligibility` (`eligible`, `ineligible`, `unknown`, `other`) |
| `pulse_operational_trust_action_verification_total` | Counter | `outcome` (`pending`, `confirmed`, `contradicted`, `inconclusive`, `timed_out`, `not_attempted`, `other`) |

Useful alerts include:

- sustained growth in `pulse_operational_trust_active_count_mismatch_total`
- `pulse_operational_trust_notification_delivery_total` with `outcome` `failed` or `dead_letter`
- growing `stale`, `unavailable`, `denied`, `partial_permission`, or `partial` counts in `pulse_operational_trust_evidence_observations_total`
- `ambiguous` or `unresolved` outcomes in `pulse_operational_trust_identity_correlations_total`
- `contradicted`, `inconclusive`, or `timed_out` outcomes in `pulse_operational_trust_action_verification_total`

## Upgrade and compatibility

Operational Trust migrations are additive. Existing alert, notification,
recovery, relationship, availability, and action records are normalized on
read or migrated in their owning stores. Read-side compatibility fields remain
supported where older clients need them, but new writes go only through the
canonical lifecycle, recovery, unified-resource, notification, and action
owners.

The Pulse Mobile primary backlog uses `/api/ai/patrol/attention` and preserves
operational record, evidence, and action-verification identity until Pulse
Mobile retires on 31 March 2027. Its old finding shape is now a local display
adapter, not a writable source of truth.

Before upgrading:

1. Record the running version, edition and deployment configuration. Keep a
   consistent private backup of the actual data directory, matching encryption
   and audit signing keys, and any external stores; use the
   [full-state recovery guidance](MIGRATION.md#full-state-recovery), not a copy
   of a live database file or a configuration-only export.
2. Check the existing service account and persistent mounts through the normal
   deployment configuration. Do not broaden permissions or replace keys to
   make an upgrade check pass.
3. Keep independent monitoring and alert coverage available during the update.
   For affected freeze-enabled Proxmox backups, preserve the separate
   [guest-safety precaution](VM_DISK_MONITORING.md#backup-safety).
4. Keep the previous binary or image and its matching data backup until
   recovery is checked. Reverting a binary does not reverse data migrations;
   follow the deployment's [update and rollback guidance](AUTO_UPDATE.md#rollback).

### Read-only checks after upgrading

Use an existing authenticated browser session and ordinary collection. These
checks inspect existing evidence; they do not require a new incident or a
change to a workload, notification queue or alert lifecycle.

1. Check the running server version and edition, then the normal connection
   health and observation times. Compare the same connection, resource and time
   range before and after the upgrade; reused names or VMIDs are not identity.
2. Compare the Patrol navigation count with the active queue using the same
   organisation, access scope and filters. Open an existing item, if present,
   and inspect its resource, lifecycle, evidence and protection detail. An
   empty queue does not establish complete or healthy collection.
3. Confirm that retained evidence still shows its observation time and any
   stale, denied, partial or unknown state. Distinguish explicit **Collection
   error** or **Poll failed** cues (shown on Machines, Proxmox VE, PBS, Ceph,
   Storage, Replication, Physical Disks, PMG, Docker, Kubernetes, TrueNAS
   Health Alerts, VMware/vSphere Health Signals, Infrastructure Map, `/portal`,
   and Workload rows, headers, and drawers when collection fails) from quiet
   **Stale** or **Stale data** cues, with each impaired surface deriving its
   last-reading age from its own provider's `lastSeen` rather than borrowing an
   unrelated impaired source's staleness age. Do not disconnect a collector or
   induce a fault to obtain a test case. A successful task or action is not
   fresh detector evidence of recovery, guest thaw or a tested restore.
4. Inspect **Recent delivery activity** in **Alerts → Notifications**
   (`/alerts/notifications`) and existing failed delivery details, if any
   (completed deliveries show a **Sent** badge, non-retryable failure causes
   are tagged **Not retried** with a shared explanation rather than queued for
   retry, and locally rate-limited email deliveries are deferred until the
   one-minute rate window resets rather than dead-lettered immediately), while
   using **Alerts → History** (`/alerts/history`) for fired and resolved
   alert timelines. Non-retryable failed delivery rows also carry a per-row
   **Not retried** badge, **Failure causes (last 7 days)** and the synchronized
   **Cause (recent list)** filter chips narrow matching attempts, and **Retry
   retained deliveries** warns when active non-retryable failures still use the
   settings saved when queued. Compare the original alert, queued attempt and
   recipient's actual message separately: Test success does not establish
   ordinary, grouped or resolved delivery. Use the
   [notification checks](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing)
   for the actual symptom.
5. If using Pro actions, inspect existing execution and verification records
   separately. A successful execution does not establish verified recovery;
   an unavailable action offer is not by itself a monitoring failure.

**Do not acknowledge, suppress, retry, dismiss or clear records, send a Test,
or approve or run an action merely to validate an upgrade.** Retry can send a
real notification, suppression changes active attention, and an offered Docker
restart changes a workload. These controls remain available for intentional
operator work, not passive diagnostics. If a check needs an event that has not
occurred, record it as unverified rather than manufacture one. Exercise those
paths only in an isolated non-production fixture with synthetic destinations
and disposable workloads, never against live resources.

Keep any existing metrics listener private; reading through an already
protected scraper is optional, not a reason to expose a new listener or widen
network access. Keep authentication, TLS verification and least-privilege
collection unchanged. Preserve errors and existing delivery/action records;
share only the affected view, version, time and locally redacted explanation,
not credentials, full inventories, notification payloads or Debug exports. See
[safe issue reporting](TROUBLESHOOTING.md#-getting-help).

If a migration fails, stop the upgraded process, preserve the data directory
and private logs, and use the deployment's recovery procedure with the prior
release and its matching consistent pre-upgrade data backup. A failed read or
an empty queue alone is not a reason to restore data. Do not delete lifecycle,
evidence, notification, recovery or action records to force startup.
