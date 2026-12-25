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

The web UI anchors relative ages and client-side freshness checks to live
Pulse server wall time, so a wrong clock on your computer can't make a live
check look stale or a stale one look live. It avoids anchoring to monitoring
snapshot `lastUpdate` timestamps, because a stalled monitoring loop would then
hide real staleness. Earlier releases, including v6.10.0, use the browser's own
clock: correct the time on the viewing machine there.

On **Machines**, a failed collection by the Pulse agent shows an **Agent
collection failed** banner and a `Collection error · <age>` cue. That is
different from a quiet **Stale** cue, which only means that no new report has
arrived. **Remove from Pulse** asks you to confirm. Read-only and kiosk
sessions hide the **Actions** column and **Remove from Pulse** controls.
Non-admin browser viewers and API tokens without `settings:write` (or `*`)
likewise hide the **Actions** column and **Remove from Pulse** controls, while
keeping read-only machine facts visible. A removed host comes back when you
enrol it again with the same host ID.

## Patrol workflow

To go through active alerts with Patrol:

1. With AI turned on, open **Patrol → Overview** and choose **Review alerts
   with Patrol**. The link appears while there are active alerts.
2. Select an item for its impact, next step, resource, evidence, protection and
   lifecycle detail. The most urgent item comes first.
3. Acknowledge it, or temporarily suppress it with a reason and expiry.
4. If an eligible Pulse Pro action is offered, review the server-owned plan,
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

If something can't be read, Patrol says so and offers **Retry**, and it keeps
what it had already loaded. `Could not load investigation history.`, `Could not
load the proposed action.` and `Could not load tool calls.` mean that the read
failed, not that there was no investigation, action or tool call. You can start
**Re-investigate** again after 60 seconds.

### Reading action outcomes and pending receipts

Open an action in **Alerts → Actions**. Once it has a result, the review shows
**Recorded outcome** above **Action plan**:

| Message | What it means |
| :--- | :--- |
| `Action completed and was verified.` | The change ran, and a separate check confirmed the expected state. |
| `Updates installed.` | The packages are installed and the package system is healthy. This says nothing about whether your services still work. |
| `Action stopped before making changes.` | A safety check refused it. Nothing was changed. |
| `Action failed, and Pulse confirmed the previous state was restored.` | The change was rolled back, and the rollback was checked. |
| `Action failed. The agent reported rolling back, but restoration was not verified.` | Check the workload yourself. |
| `Action failed and automatic recovery did not complete.` | The workload can be down or half changed. Check it now. |
| `Action ran, but the resource is not in the expected state.` | The command ran, but a check found a different state. |
| `Action finished, but the outcome could not be fully verified.` | Pulse doesn't know whether it worked. Check the workload yourself. |

The agent's own report is under **Agent details**.

While Pulse waits for the agent's durable answer (`receipt_pending`), the open
dialog polls `GET /api/actions/{id}` every 4 seconds. That only reads the
recorded state and never dispatches the action a second time. If your browser
loses its connection after the action was sent, wait for the recorded outcome
and don't send the action again.

### Governed Docker container updates

An update of a single container runs safety checks before it pulls an image or
stops anything. It ends with **Action stopped before making changes.** when:

- `AutoRemove` (`--rm`) is enabled, because stopping the container would remove
  it before Pulse can keep a backup.
- The container uses anonymous volumes, because recreating it would orphan that
  data in a new volume.
- Sibling containers share its network namespace
  (`network_mode: container:<id|name>`), because recreating it would disconnect
  them, or sibling containers cannot be inspected.

If the new container crashes or fails its health check, the agent saves
bounded, secret-redacted crash logs or health-check details, removes the failed
replacement and restores the old container. The rollback runs in an isolated
60-second context, so an expired update deadline cannot cancel it. Pulse records
`update_failed_rolled_back`, or `update_failed_rollback_failed` when automatic
recovery did not complete.

After a successful update, delayed backup cleanup waits 5 minutes. It removes
the renamed old container only if the replacement is verified running and
healthy. Otherwise the old container stays on the host.

- The agent forwards resolved host Docker or Podman registry credentials to the
  local image pull in Docker's `X-Registry-Auth` format, unless local registry
  credential reads are disabled.
- The agent strips defaults inherited verbatim from that image it replaces, such
  as `Env`, `Entrypoint` and `Healthcheck`, so the replacement gets the new
  image's defaults. Your overrides, host port bindings and custom labels stay.

The Docker agent checks image registries every 6 hours by default. In between it
shows the last answer, preserving the original registry lookup timestamp on
cache hits: `Checked <age> ago` in the badge tells you how old it is.
Digest-pinned (**Pinned**) and host-built (**Local**) images have no registry
tag to check, so they are not errors. Lookups share a 2-minute budget per
report. When it runs out, the rest are deferred to the next report with an
unknown update status.

If an update is available but the **Update** badge is locked:

- `Update available. Command channel to <host> is offline. Open Help for the connection checks.`
  Remote commands are on, but the agent is not connected
  (`command_agent_disconnected`). Follow
  [Command agent is not connected](DOCKER.md#command-agent-is-not-connected).
  Don't reinstall the agent first. If a reinstall with a new token is still
  refused because an older token is bound to the same agent ID, the server
  warning names it (`bound_by_token_ids`, `bound_by_token_names`): revoke the
  superseded token in **Settings → Security → API Access** so the running agent
  is admitted on its next reconnect without reinstalling again.
- `Update available. Click to enable remote commands on <host>.` Commands are
  off, and you may turn them on. Other sessions see
  `Update available. Remote commands are off on <host>.`
- Any other refusal is a passive locked **Update** badge displaying the refusal
  reason.

## Alert incident timelines, snooze, and history

**Alerts → Overview** and **Alerts → History** read the same incident records.

- **What happened:** expand an incident for its timeline. It shows the 6 most
  recent matching events. **Show all `<n>` events** opens the rest.
- **How often:** in **Alerts → History**, select a bar in the **Alert frequency**
  chart to see that period. **Show all periods** and **Clear filters** bring the
  full list back.
- **Closed without recovery:** alerts that close without their
  underlying condition clearing never display as `resolved`. They say **moved to
  agent** (`moved_to_agent`), **runtime muted** (`container_runtime_muted`) or
  **closed**, so a muted or handed-over alert is never mistaken for a recovery.
- **Snooze:** each duration shows the calculated local expiry time.
- **Clear All History** deletes every past alert record for good. It requires
  alert-policy write authority and asks you to choose **Confirm Clear All
  History**.

Pulse also raises alerts about itself. Each has a link to what to check:

| Alert | What to do |
| :--- | :--- |
| **Monitoring stalled** | Choose **Check monitoring progress** |
| **Notification Delivery** | Choose **Review delivery activity** |
| **Watchdog Delivery** | Choose **Open external watchdog** |
| **Monitoring Interruption**, **Watchdog State** | Choose **Open external watchdog**, then follow **check monitoring recovery steps** |
| **Backup Evaluation** | Choose **Open Proxmox Backups** |
| **Metrics Persistence** | Choose **Check metrics storage health** |
| **Availability Check** | Open the check it names |

## External watchdog status

Pulse cannot send an alert if its own host, process or monitoring loop stops.
The **External watchdog** card in **Alerts → Notifications** pings a
Healthchecks-compatible service on another machine or network every minute. It
sends `/fail` when the monitoring loop stalls, a poll stays wedged past its stall
threshold with no sibling progress, or `metrics.db` persistence writes stay
stalled for 3 minutes (see [Metrics History](METRICS_HISTORY.md)). Configure a
3-minute grace period at the remote watchdog. Clearing the field in Pulse
removes the saved URL but does not pause the remote check. For setup, see
[Detect when Pulse cannot alert](AVAILABILITY.md#detect-when-pulse-cannot-alert).

- **Dispatch stalls and per-attempt freshness:** when due scheduled polls sit
  unclaimed past the poll stall budget, Pulse withholds a healthy heartbeat and
  sends `/fail`. An empty or future-only queue stays healthy. Pulse also re-reads
  monitoring progress before every watchdog HTTP attempt, including retries, so
  an expired healthy sample never renews the external heartbeat.
- **Credential-safe URL storage and destination bounds:** once saved,
  `GET /api/alerts/deadman/config` returns `***REDACTED***` rather than the
  secret-bearing ping URL. Outbound pings include only Pulse health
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

The card reads `GET /api/alerts/deadman/status` every 30 seconds and shows one of
these states:

| State | What it means |
| :--- | :--- |
| **Not configured** | No ping URL is saved. |
| **Starting** | Pulse has not sent its first heartbeat yet. |
| **Heartbeat healthy** | The last ping arrived and monitoring is moving. |
| **Delivery failing** | Pulse can't reach the watchdog. **Consecutive failures** counts the tries. |
| **Monitoring stalled** | Pulse's own monitoring has stopped making progress. |
| **Configuration invalid**, **Configuration unavailable** | The saved URL is refused or can't be read. Enter it again. |
| **Status unavailable**, **Status read overdue** | Your browser can't read the current state. **Last known status** is the older answer. |
| **No recent heartbeat** | The last success is older than the grace period. Don't treat it as healthy. |

**Last interruption** reports a monitoring gap of two minutes or longer after a
restart, also recorded in alert history, and tells a **clean restart** from an
**unexpected stop**. See [Alerts API](API.md#-alerts) for the
`/api/alerts/deadman/*` routes.

## Alert intent policies and bulk threshold editing

These controls are in **Alerts → Thresholds** and work alongside per-resource
thresholds:

- **Wait before alerting:** open **Alert delays and exceptions** and select
  **Configure policies**. Waits are whole seconds, up to 30 days (`2,592,000`
  seconds). `Using the built-in delays` means that nothing was changed.
- **Try a policy first:** **Preview current policy** evaluates the **saved**
  policy and changes no alert, so select **Save override** first. It answers
  **Would activate alert**, **Would wait before alerting**, **Held back as
  expected**, or **Condition clear**. It covers listed resources, not machine
  disks or sensors. **Remove override** asks you to confirm.
- **A resource that never alerts:** a **Resource monitoring mode:** banner says
  why: **Alerts muted**, **Expected offline** or **Retired**.
  **Maintenance and muting** only chooses whether this signal honours that mode.
  It does not change the mode. **Resume normal monitoring** does, and keeps the
  resource's other saved overrides. For Proxmox Backup Server,
  **Resume monitoring** is under **Proxmox → Backups → Backup servers**.
  **Retired** resources require restoring **Active** lifecycle in the
  resource's **Manage** tab.
- **Many at once:** select rows in a Thresholds table and open **Bulk Edit
  Settings**. A metric that a resource doesn't have is left out, and untouched
  fields stay **Unchanged**. Percentages accept `1`–`100`, temperatures such as
  `Disk Temp °C` `20`–`120`, and MB/s limits `0.01`–`10000`. A value outside
  the range shows `Enter a value between <min> and <max>.` Save the page
  afterwards to keep the changes.
- **Nothing in the list:** a filter that matches nothing hides every row.
  Select **Reset filters**.

**Who can change what:** the **Notifications** tab and destination links require
an organization-manager or instance-administrator browser session (or an API
token with `settings:read` or `*`) and are hidden in read-only sessions. The
**Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on delivery**,
and **Clear All History** follow alert-policy write authority
(`settingsCapabilities.alertPolicyWrite`): instance administrators, organization
owners and admins, users with an explicit RBAC `write` grant on `alerts` (such
as the built-in `operator` role), and API tokens with `monitoring:write` (plus
`settings:read` for scoped API tokens on configuration tabs). Those non-admin
RBAC alert operators edit thresholds and schedules through
`PUT /api/alerts/config` without reading `/api/notifications/*`. Queue-level
**Retry retained deliveries** and **Dismiss retained failures** controls require
an instance administrator (or an API token with `settings:write` or `*`) rather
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

In **Alerts → Actions** (`/actions`), browser sessions without action approval access (non-admin viewers without custom RBAC action grants) and API tokens without `actions:approve`, `ai:execute`, or `*` see **Action review requires approval access**. Ask an administrator for that access if you need it.

What you can do in Patrol and in a resource's **Manage** tab depends on the same permissions. A control you may not use is hidden, and existing findings, notes and objectives stay readable:

| To do this | You need |
| :--- | :--- |
| Read AI settings (`/api/settings/ai`) | `settings:read` and permission to read settings |
| Change Patrol's settings or mode, test a provider, or use **Check Patrol model** | An instance administrator with `settings:read` and `settings:write` |
| Start an AI check (`POST /api/ai/patrol/run`) | An instance administrator with `ai:execute` |
| Acknowledge, resolve, snooze, dismiss without a note, or reopen a finding | `ai:execute` for API tokens. Otherwise **Copy summary** replaces **Finding options** |
| Add or edit a finding note, dismiss with a note, use **Investigate** or **Re-investigate**, or change Patrol objectives (`/api/ai/patrol/objectives`) | Permission to run actions, plus `ai:execute` for API tokens |
| Create (**Create rule from this**) or remove a suppression rule (`POST /api/ai/patrol/suppressions`, `DELETE /api/ai/patrol/suppressions/{id}`) | An instance administrator or organization manager with `ai:execute` |
| Decide on a proposed action | Action approval access. Otherwise **View action** replaces **Review and approve** or **Review and run** |
| Change **Lifecycle**, **Never auto-remediate**, or **Automatic action limits**, or use **Clear all overrides** while one of them is set (`PUT`/`DELETE /api/resources/{id}/operator-state`) | Action approval access as well as monitoring write access. API tokens need `monitoring:write` or `*`. Others can still update monitoring mode, priority, notes, and maintenance windows |

[RBAC](RBAC.md) lists what each role hides in the web UI.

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
