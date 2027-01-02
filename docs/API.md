# 🔌 Pulse API Reference

**Base URL**: your configured HTTPS origin followed by `/api`. For local
requests on the Pulse host only: `http://127.0.0.1:7655/api`.

## 🔐 Authentication

Most API requests require authentication via one of the following methods:

### API Token (Recommended)

Create an API token in Pulse's **API Access** settings with only the scopes
needed for your task. The read-only example below requires `monitoring:read`.
Pass the token in the `X-API-Token` header, using a private header file so the
secret does not appear in shell history or process arguments.

On a trusted machine, as the account running curl, prepare the file and open
it in an editor. This preserves an existing file, restricts its directory and
stops before editing if preparation fails or a credential path is symlinked or
not a regular file:

```bash
(
  set -eu
  umask 077
  auth_dir="$HOME/.config/pulse"
  auth_file="$auth_dir/api-header"
  if [ -L "$HOME/.config" ] || [ -L "$auth_dir" ] || [ -L "$auth_file" ]; then
    printf 'Refusing a symlinked credential path.\n' >&2
    exit 1
  fi
  if [ -e "$auth_file" ] && [ ! -f "$auth_file" ]; then
    printf 'Credential file must be a regular file.\n' >&2
    exit 1
  fi
  mkdir -p "$auth_dir"
  chmod 700 "$auth_dir"
  touch "$auth_file"
  chmod 600 "$auth_file"
  vi "$auth_file"
)
```

In the editor, save just this line, replacing `<token>` with the API token:

```text
X-API-Token: <token>
```

Define this helper in the same Bash session (curl 7.76 or later). The examples
on this page use it to make **one request**, print only the HTTP status and save
each response to a new owner-only file. This keeps resource names, audit details
and credential-bearing error bodies out of terminal output and recordings.

```bash
pulse_api() (
  set -eu
  umask 077
  if [ "$#" -ne 2 ]; then
    printf 'Usage: pulse_api GET|POST|PUT|PATCH|DELETE /api/path\n' >&2
    exit 2
  fi
  method=$1
  api_path=$2
  case "$api_path" in
    /api/*) ;;
    *) printf 'Use an API path on this Pulse instance, not a full URL.\n' >&2; exit 2 ;;
  esac
  case "$method" in
    GET) set -- ;;
    POST|PUT|PATCH) set -- --header 'Content-Type: application/json' --request "$method" --data-binary @- ;;
    DELETE) set -- --request DELETE ;;
    *) printf 'This example helper accepts only GET, POST, PUT, PATCH and DELETE.\n' >&2; exit 2 ;;
  esac
  auth_dir="$HOME/.config/pulse"
  auth_file="$auth_dir/api-header"
  if [ -L "$HOME/.config" ] || [ -L "$auth_dir" ] || [ -L "$auth_file" ] || [ ! -f "$auth_file" ]; then
    printf 'Prepare a regular, private header file first.\n' >&2
    exit 1
  fi
  chmod 700 "$auth_dir" || exit "$?"
  chmod 600 "$auth_file" || exit "$?"
  result_file=$(mktemp "$auth_dir/api-response.XXXXXX") || exit "$?"
  curl_exit=0
  status=$(curl --disable --fail-with-body --silent --show-error --globoff \
    --proto '=http' --noproxy 127.0.0.1 --connect-timeout 5 --max-time 20 \
    --header "@$auth_file" --output "$result_file" --write-out '%{http_code}' \
    "$@" "http://127.0.0.1:7655$api_path") || curl_exit=$?
  printf 'HTTP %s\nPrivate response: %s\n' "$status" "$result_file"
  [ "$curl_exit" -eq 0 ] || exit "$curl_exit"
  case "$status" in
    2??) ;;
    *) exit 1 ;;
  esac
)
```

Then make a read-only request with a `monitoring:read` token:

```bash
pulse_api GET /api/state/summary
```

The default loopback origin applies only when curl runs on the Pulse host and
explicitly bypasses proxy environment settings. For remote access, replace
`http://127.0.0.1:7655` **in the helper** with your Pulse HTTPS origin, and replace
`--proto '=http' --noproxy 127.0.0.1` with `--proto '=https'`. Keep certificate
verification enabled; for a private CA, add `--cacert` with a CA file you
verified separately, never `--insecure`. Do not put credentials in the URL.

Open the reported response file privately to inspect it, including on failure;
share only the relevant redacted error, not the whole response or file. Each
call preserves earlier responses. HTTP 401 and 403 return curl's non-zero exit
and retain the error body; redirects are not followed and are not success.
The connection limit is five seconds and the whole request limit is twenty
seconds. A partial file after a transport error is not a complete result.
No request is retried automatically, especially a POST whose outcome is
uncertain: inspect the existing action and target before deciding what to do.
A 2xx response is only HTTP success, not proof that an action completed.

The helper also supports the existing [RBAC administration examples](RBAC.md#managing-roles).
POST, PUT and PATCH read their JSON body from standard input; GET and DELETE send no
body. A method being supported is not permission to change a resource. Choose
each administrative change separately and check its current state afterwards.
A timeout or incomplete response can occur **after a change was applied**;
do not replay a POST, PUT, PATCH or DELETE after a lost response.

Keep `--globoff`: shell quotes alone do not disable curl's URL globbing. Without
it, a path containing a brace list such as `{review,ops}` or a range such as
`[1-3]` can send several requests, including repeated writes. The helper treats these characters literally, not as a batch of
targets. Still quote the whole path in the shell, and URL-encode dynamic resource
IDs and query values; `--globoff` does not encode them for you.

Keep `--disable` first: it ignores local curl configuration that could enable
trace output, bypass TLS or follow redirects. On an authentication-enabled
instance, the protected summary checks token access; `/api/health` is public
and does not verify authentication. The helper is local example code, not an
installed Pulse command; define it again in a new shell before using these
examples. Dispose of response files under your normal private-data policy.

Do not paste tokens into command lines, URLs or issue reports. Keep the header
file private and outside shared repositories and diagnostics; do not use curl
verbose/trace output when sharing a result. Share only the relevant redacted
error, not the whole infrastructure response. Revoke tokens that are no longer
needed in Pulse's API Access settings.

### Private JSON request bodies

A private authentication header does **not** protect a secret copied into a
request body on the command line. Keep passwords, client secrets and tokens out
of shell arguments, `echo`, pasted here-documents and shared terminal recordings.
The JSON examples on this page describe fields; do not replace their placeholders
with real credentials in a shell command. Prefer the signed-in settings UI for
one-off credential changes.

If you deliberately need the existing [token validation endpoint](#validate-api-token-admin-session-or-settingswrite-token),
define `pulse_api` above in the same Bash session and use a **separate, already
authorised** `settings:write` header file. Put the token to check in a new private
JSON file using an editor, then redirect that file into the helper:

```bash
(
  set -eu
  umask 077
  body_dir="$HOME/.config/pulse"
  if [ -L "$HOME/.config" ] || [ -L "$body_dir" ]; then
    printf 'Refusing a symlinked request directory.\n' >&2
    exit 1
  fi
  mkdir -p "$body_dir"
  chmod 700 "$body_dir"
  body_file=$(mktemp "$body_dir/api-body.XXXXXX")
  printf 'Private request body: %s\n' "$body_file"
  vi "$body_file"
  if [ -L "$body_file" ] || [ ! -f "$body_file" ]; then
    printf 'Request body must remain a regular file.\n' >&2
    exit 1
  fi
  chmod 600 "$body_file"
  pulse_api POST /api/security/validate-token < "$body_file"
)
```

In the editor, save this JSON with the token you intend to check:

```json
{ "token": "<token-to-check>" }
```

The token being checked is **not** the header credential authorising validation.
Do not widen a monitoring token merely to run this example; an ordinary protected
read with that token checks its own access. Validation returns HTTP 200 for both
`valid: true` and `valid: false`; inspect the saved private response, not just the
status. A valid result updates last-used time but does not prove permission for
another endpoint, an agent's connection or a completed operation.

Preparation or editor failure stops before sending; the request is not retried.
The body and response files remain private even after failure, and each new body
gets a fresh filename rather than overwriting an earlier one. Keep them and any
editor swap/backup files outside shared repositories and diagnostics, and dispose
of them under your normal secret-retention policy. Do not print or attach them.

### Bearer Token

The same API token can use a Bearer header instead. Replace the header file's
line in the editor with the following, then use the same helper above;
do not send both authentication headers:

```text
Authorization: Bearer <token>
```

### Session Cookie

For one-off read-only diagnostics, use your signed-in Pulse browser to open
the API path on that same instance. Do not extract or paste its session cookie
into a command or report. Use the scoped token-file method above for automation.
State-changing session requests require the CSRF token in the `X-CSRF-Token`
header (query parameters and form fields are ignored), which the UI handles,
and replacement `pulse_csrf` cookies are issued only for live sessions.
Server-side CSRF tokens expire after 4 hours (up to 8 active tokens per
session), and `pulse_csrf` cookies are bounded to 3 hours 55 minutes (or the
session duration when shorter) so idle tabs drop stale cookies before server
expiry. On `GET /api/*` requests for live sessions, Pulse automatically
refreshes missing, empty, invalid, or expired `pulse_csrf` cookies and
proactively rotates valid cookies with less than 30 minutes remaining
(coalesced over a 30-second window so parallel page-load requests mint at most
one replacement token).
Admitted local sessions and API tokens are also rechecked while reading
request bodies, so a logged-out session or revoked token fails with HTTP 401
instead of finishing an in-flight upload.

Session endpoints:
- `POST /api/login` (sets the session cookie, `pulse_session` over plain HTTP or `__Host-pulse_session` over HTTPS, plus `pulse_csrf`)
- `POST /api/logout` (clears session)

Login body:
```json
{ "username": "admin", "password": "secret", "rememberMe": true }
```

Public endpoints include:
- `GET /api/health`
- `GET /api/version`
- `GET /api/server/info` (minimal version and development flag for installers)
- `GET /api/agent/version` (agent update checks)
- `GET /api/setup-script` (public; the generated script prompts for its setup token at runtime and skips auto-registration if none is supplied)

## 🔏 Scopes and Admin Access

Some endpoints require admin privileges and/or scopes. Common scopes include:
- `monitoring:read`
- `monitoring:write`
- `settings:read`
- `settings:write`
- `ai:chat`
- `ai:execute`
- `agent:config:read`
- `agent:manage`
- `actions:plan`, `actions:approve`, `actions:execute`
- `audit:read`
- `setup:assist` ([setup keys](#setup-keys) only)

Endpoints that require admin access are noted below.

Admin endpoints are instance administration unless they act only on the
request organization. On instance administration an API token must not be
bound to any organization other than the default one: a token bound to a
tenant organization gets `403` whatever its scopes, as that organization's
owner does. Endpoints that serve only the request organization, such as nodes
and platform connections, agents, install commands, configuration transfer and
reports, accept tokens bound to that organization with the listed scope.

## Rate Limits

Pulse counts requests per client IP address. A request over the limit gets
`429` with a `Retry-After` header in seconds.

| Requests | Limit |
| --- | --- |
| Most `/api` endpoints | 500 per minute |
| `GET` under `/api/config/`, and `/api/health` and `/api/version` | 1000 per minute |
| Changes and tests under `/api/config/nodes` | 30 per minute |
| `/api/updates` | 60 per minute |
| Sign-in, sign-out, password change and token validation | 10 per minute |
| Configuration export and import, counted together | 5 per 5 minutes |

`/api/state`, `/api/state/summary`, `/api/guests/metadata` and requests made
directly on the Pulse host over loopback do not count towards these limits.

---

## 📡 Core Endpoints

### System Health
`GET /api/health` (also accepts `HEAD`)

Public server liveness: `200` when healthy, `503` otherwise. Dashboard stuck
or stale? See the [stalled-dashboard guidance](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled).
Example GET response:

```json
{
  "status": "healthy",
  "timestamp": 1700000000,
  "uptime": 3600,
  "proxyInstallScriptAvailable": true,
  "dependencies": {
    "monitor": true,
    "scheduler": true,
    "websocket": true
  }
}
```

**Liveness is not readiness.** Green health, including a container health
badge based on this check, does not prove login, current polling, dashboard
updates or notification delivery. `websocket: true`, an upgrade or a welcome
message do not prove initial state arrived.

On standalone servers, `websocketStateStalled: true` means a state build held
the shared WebSocket slot for at least 30 seconds. It clears when the slot is
released. Hosted and multi-workspace modes omit it. An absent flag does not
prove readiness. Preserve evidence; do not repeat state requests or auto-restart.

Starting in `v6.12.0` builds (not in `v6.10.0` or `v6.11.0`), Pulse also watches
the shared slot every 5 seconds and writes one `Error` log entry per stalled
owner (`action: "state_build_stalled"`, message `WebSocket state build stalled`,
with `held_for` and `goroutine_count`). The first stall entry in any hour
includes a grouped `debug=1` goroutine profile in `goroutines` (without argument
values), capped at 256 KiB with a `[truncated]` marker when longer. Later stalls
in the same hour set `stacks_omitted: true` instead of repeating the profile.
When the stalled owner releases the slot, Pulse writes one `Warn` entry
(`action: "state_build_stall_cleared"`, message `WebSocket state build stall
cleared`, with `held_for_at_least`). Check your Pulse server logs for those
entries before restarting when reporting a stalled dashboard.

Signed-in browser sessions poll `GET /api/health` (`cache: 'no-store'`) every
30 seconds while connected with initial data (15 seconds while waiting for the
first snapshot or disconnected, 5 seconds while reconnecting). While
`websocketStateStalled: true` holds and the backend is reachable or the
WebSocket is connected, the dashboard header replaces **Connected** (or
**Waiting for data**, **Sync reconnecting**, or **Backend healthy**) with an
amber **Updates stalled** badge (`Backend is reachable, but live dashboard
state updates are stalled.`), clearing automatically once the flag clears. An
absent flag or green **Connected** badge (`Live updates are connected. Source
readings may be older.`) still does not prove fresh polling, applied agent
reports, or alert evaluation.

The page also shows a warning notice under the header, in a status live region,
whenever the dashboard is not live. A server-reported stall shows at once:
`Live updates have stalled. The Pulse server is responding, but preparing new
dashboard data has been stuck for at least 30 seconds.` A new interruption
otherwise gets 30 seconds to recover before a warning appears. Once shown, the
warning stays visible and updates as the reason changes. **Backend healthy** or
**Sync reconnecting** shows `Live updates are disconnected. The Pulse server
answers its health check, but this page is not receiving new data.`
**Reconnecting...** or
**Disconnected** shows `Pulse is not answering. The server may be stopped,
restarting or unreachable from this browser.` Each adds the time of the last
refresh. The first two link **What to check** to the stalled-dashboard section
of Troubleshooting. The notice also shows in kiosk mode, where the header is
hidden.

Before the workspace loads, if the **Connecting to Pulse** screen stays open
for more than 10 seconds, the browser checks `GET /api/health`
(`cache: 'no-store'`, 8-second timeout, rechecked every 30 seconds while still
waiting). When `websocketStateStalled: true`, the screen says `The Pulse server
is responding, but preparing dashboard data has been stalled for at least 30
seconds.` When `/api/health` returns an error status or does not answer, it
says `Pulse did not answer its health check. The server may be stopped, still
starting or unreachable from this browser.` In each slow-start state, **Open
troubleshooting guide** links the static `/docs/TROUBLESHOOTING.md` file so it
opens even while the in-app Help viewer is still waiting to load.

### System State
`GET /api/state`
Returns the complete state of your infrastructure (Nodes, VMs, Containers, Storage, Alerts). Requires `monitoring:read`. The dashboard gets the same state over its WebSocket and uses this endpoint to fill in or recover it.

`GET /api/state/summary`
Returns a lightweight integration summary for external dashboards and checks. Requires `monitoring:read`.

```json
{
  "activeAlerts": 1,
  "nodes": 2,
  "vms": 8,
  "containers": 12,
  "dockerHosts": [
    {
      "name": "Docker Host",
      "containers": 5,
      "uptimeSeconds": 86400,
      "cpuUsagePercent": 12.5
    }
  ],
  "verdicts": {
    "ok": 17,
    "attention": 1,
    "critical": 1,
    "stale": 1,
    "off": 2,
    "unknown": 0
  },
  "attention": [
    {
      "id": "node-1",
      "name": "PVE Node 1",
      "type": "agent",
      "platformType": "proxmox",
      "verdict": "critical",
      "topReason": { "code": "offline" }
    }
  ],
  "lastUpdate": "2026-05-24T10:11:12Z"
}
```

`lastUpdate` dates a change to Pulse's shared monitoring state. A Docker
report can move it forward while Proxmox readings stay unchanged. Do not use
it to decide whether a particular connection is still polling or an alert rule
has run. To check a connection, compare its own `pollStatus.lastSuccess` and
`lastError` in [Scheduler Health](#scheduler-health) across its normal poll
interval. For an agent or a missing reading, see the
[missing-data checks](FAQ.md#no-data-showing).

`verdicts` uses the canonical `ok`, `attention`, `critical`, `stale`, `off`,
and `unknown` fleet-health vocabulary. `attention` is severity ordered and
capped at 30 entries. Powered-off workloads are neutral (`off`), and stale or
missing telemetry is never reported as `ok`. An active warning or critical alert
counts against the resource it is about, including a Docker service or
container, a filesystem, a pool or a disk. A guest whose last backup is more
than seven days old keeps its verdict: `GET /api/resources` adds the reason
`backup_stale` to its `health.reasons`, so an `ok` guest can carry one.

### Simple Stats (HTML)
`GET /simple-stats` (authenticated)
Lightweight HTML status page for quick checks. Requires an authenticated session or API token.

### Unified Resources
`GET /api/resources`
Returns the unified resource list with pagination + aggregations. Requires `monitoring:read`.
For small memory or disk readings, see
[Proxmox and PBS capacity percentages](#proxmox-and-pbs-capacity-percentages).

Query params:
- `type`: comma-separated list (e.g., `agent`, `docker-host`, `vm`, `system-container`, `app-container`, `docker-service`, `storage`, `pbs`, `pmg`, `network-endpoint`, `network-share`, `k8s-cluster`, `k8s-node`, `pod`, `k8s-deployment`, `physical_disk`, `ceph`). An unsupported type returns `400`.
- `source`: comma-separated list (e.g., `proxmox`, `agent`, `docker`, `pbs`, `pmg`, `kubernetes`, `truenas`, `vmware` or `vmware-vsphere`, `availability`)
- `excludeSource`: comma-separated list of sources that must not be present on a matching resource
- `status`: comma-separated list (`online`, `offline`, `warning`, `unknown`)
- `parent`: parent resource ID
- `cluster`: cluster name
- `namespace`: Kubernetes namespace (filters Kubernetes resources only)
- `q`: name search (contains match)
- `tags`: comma-separated tags
- `page`: page number (default `1`)
- `limit`: page size (default `50`, max `100`)
- `sort`: `name` (default), `status`, `type`, `lastSeen`
- `order`: `asc` (default) or `desc`

The response holds the page in `data`, paging in `meta` (`page`, `limit`, `total`, `totalPages`), and counts in `aggregations` and `facets`. Request further pages until `page` reaches `totalPages`.

Note: `GET /api/resources` is optimized for list views. Some large, platform-specific fields may be omitted from the list response and are only returned by `GET /api/resources/{id}`.

Each list resource can include a backend-owned `health` envelope with a
canonical `verdict` and stable `reasons` (`code` plus optional compact
`detail`). Consumers should use this envelope for cross-platform posture
instead of deriving health from provider-specific status strings.

Per-source collection status is reported separately in `sourceStatus`
(`status`, `lastSeen`, and `error`). An explicit provider collection failure
(`error`, `failed`, or `unauthorized`) is surfaced in the UI as **Collection
error** (or **Poll failed** on Proxmox Backups) across Proxmox VE/PBS,
Workloads, Docker, Kubernetes, Infrastructure Map, TrueNAS **Health Alerts**,
and VMware/vSphere **Health Signals**, distinct from quiet **Stale data**
staleness. Consumers should read each source's own `lastSeen` timestamp rather
than borrowing an unrelated aggregate `health.reasons` (`telemetry_stale`) age
onto a source that has no valid `lastSeen`.

#### Proxmox and PBS capacity percentages

For Proxmox and PBS memory and disk metrics with `unit: "bytes"`, `percent`
is already a percentage. A value of `0.49` means 0.49%, not 49%.

Older releases before v6.10.0 (such as v6.8.0 and v6.9.0) can report a
percentage 100 times too high when the actual usage is above zero and at most
1%. To check, calculate `100 × used / total` from the two byte values in the
**same metric**, with a positive `total`. For example, 49 of 10,000 bytes is
0.49%.

A measured zero can omit `percent` while still reporting `used: 0` and a
positive `total`. A missing metric or missing bytes do not establish zero.
For guest memory, [check the source and age](#guest-readings-availability-and-age)
before treating the numbers as current.

#### Guest readings: availability and age

In legacy VM payloads, `disk.usage: -1` means unavailable, not negative usage.
In `GET /api/resources` and `GET /api/resources/{id}`, an unavailable disk
reading is omitted as `metrics.disk`. **Do not replace an absent metric with
zero**; a genuinely observed zero is valid. Allocated virtual-disk capacity
alone does not establish used space inside the guest.

Read `proxmox.diskStatusReason` alongside the value. A `prev-` reason means
retained disk evidence, not a fresh reading. `agent-not-running` can also
represent a general guest-agent HTTP 500 error: it does not establish that the
guest's service is absent or stopped. `agent-command-unsupported` means the agent
answered but does not provide the filesystem command. An absent reason alone does
not prove freshness either.

With a `prev-` reason, `proxmox.diskObservedAt` gives the time the guest supplied
the retained reading. It is omitted when that time is unknown, and for current
readings.

For memory, use `metrics.memory.observation` for the **selected metric's**
source and age, not a different source's retained `proxmox.memory` facet:

| Observation `state` | Meaning for the consumer |
| --- | --- |
| `current` | Accepted source observation; a normal cache hit can keep the original `observedAt`. Check its age for your use. |
| `last-known` | Retained evidence, not a new measurement. Keep its original age visible; do not record it as a fresh sample. |
| `unavailable` | No usable usage observation; do not treat retained numbers or zero-valued fields as a measurement. |
| Missing or unrecognised | Freshness is unknown, including older payloads without an observation. Do not infer `current`. |

`observedAt` belongs to that source observation. If it is absent or in the
future, its age is unknown; do not substitute the resource's `lastSeen` or
`updatedAt`. In the raw `proxmox.memory` facet, `usageUnavailable: true` can
preserve known capacity without measured usage. An absent `metrics.memory`
is not 0% usage. Conversely, an independently observed PVE or Pulse-agent
memory reading can remain current while QEMU disk collection is deferred;
disk state is not memory provenance.

A running VM, an advancing row timestamp or an OK backup does not prove fresh
guest readings or successful thaw. Do not install or restart an agent or send
live guest-agent probes merely to fill these gaps, especially during a backup,
freeze/thaw or an unresponsive-guest incident. Follow [Backup safety](VM_DISK_MONITORING.md#backup-safety)
and [missing-reading guidance](VM_DISK_MONITORING.md#a-missing-reading-is-not-an-installation-diagnosis).
Recovery needs independent thaw, fresh successful writes to every covered
filesystem and workload liveness; retained API values cannot establish it.

Availability is an additive resource facet. `availability` is the compatibility
summary used by existing clients; `availabilityChecks` contains every check
attached to the resource. Each check can include `correlationState`
(`attached`, `standalone`, `ambiguous`, or `unresolved`), its correlation
rule/reason/candidate count, and an `evidence` envelope with observation and
validity timestamps. Attached targets also add a `checks` relationship and do
not appear as separate `network-endpoint` rows.

`GET /api/resources/stats`
Returns the total and the counts by type, status and source (`total`, `byType`, `byStatus`, `bySource`), without the resources themselves.

`GET /api/resources/storage-summary` (`monitoring:read`)
Returns storage health rollups across storage-bearing resources (`storage`, `physical-disk`, `pbs`, TrueNAS agents, Unraid agents, and agents with `storageRisk`). Accepts the same list query filters as `GET /api/resources`. Response fields include `generatedAt`, `totalResources`, `riskyResources`, `criticalResources`, `warningResources`, `protectionReducedCount`, `rebuildInProgressCount`, `dependentResourceCount`, `protectedWorkloadCount`, `affectedDatastoreCount`, `byPlatform`, `byResourceType`, `byIncidentCategory`, and `topIncidents`.

`GET /api/resources/storage-incidents` (`monitoring:read`)
Returns storage-bearing resources with `incidentCount > 0`, accepting the same list query filters as `GET /api/resources`. Response fields include `generatedAt`, `totalResources`, `criticalResources`, `warningResources`, `byCategory`, `byUrgency`, and grouped `sections` (`category`, `label`, `resourceCount`, `criticalResources`, `warningResources`, `primaryUrgency`, `resources`).

`GET /api/resources/timeline` (`monitoring:read`)
Returns fleet-wide resource timeline changes across the organisation as `{ "resourceId": "", "recentChanges": [...], "count": <n> }`. Optional query parameters: `since` (RFC 3339 timestamp), `limit` (positive integer, default `100`), plus repeated or comma-separated `kind` (`state_transition`, `activity`, `restart`, `config_update`, `metric_anomaly`, `relationship_change`, `capability_change`, `alert_fired`, `alert_acknowledged`, `alert_unacknowledged`, `alert_snoozed`, `alert_unsnoozed`, `alert_resolved`, `command_executed`, `runbook_executed`), `sourceType` (`platform_event`, `pulse_diff`, `heuristic`, `user_action`, `agent_action`), and `sourceAdapter` (`docker_adapter`, `proxmox_adapter`, `truenas_adapter`, `vmware_adapter`, `agent:ops-helper`). `count` is the number of matching changes, which can be higher than the number returned. Invalid filter, `since`, or `limit` values return HTTP `400`.

`GET /api/resources/k8s/namespaces?cluster=<clusterName>`
Returns namespace-level rollups (pods + deployments) for a Kubernetes cluster. Requires `monitoring:read`.
```json
{
  "cluster": "prod-k8s",
  "data": [
    {
      "namespace": "default",
      "pods": { "total": 12, "online": 10, "warning": 2, "offline": 0, "unknown": 0 },
      "deployments": { "total": 3, "online": 3, "warning": 0, "offline": 0, "unknown": 0 }
    }
  ]
}
```

`GET /api/resources/{id}`
Fetch a single resource by ID.

`GET /api/resources/{id}/children`
Returns child resources for the parent ID.

`GET /api/resources/{id}/metrics`
Returns the resource metrics payload.

`GET /api/resources/{id}/timeline` (`monitoring:read`)
Returns recent changes for one canonical resource ID (including related changes) as `{ "resourceId": "<id>", "recentChanges": [...], "count": <n> }`. Accepts the same `since`, `limit` (default `100`), `kind`, `sourceType`, and `sourceAdapter` query parameters as `GET /api/resources/timeline`.

`GET /api/resources/{id}/facets` (`monitoring:read`)
Returns the facet bundle for one canonical resource ID (`resourceId`, `capabilities`, `relationships`, `recentChanges`, and `counts` with `recentChanges`, `recentChangeKinds`, `recentChangeSourceTypes`, and `recentChangeSourceAdapters`), or HTTP `404` when the resource is not found. Accepts the same `since`, `limit` (default `25`), `kind`, `sourceType`, and `sourceAdapter` query parameters as `GET /api/resources/timeline`.

`POST /api/resources/{id}/link` (`monitoring:write`)
Manually link two resources. A signed-in user must be an
administrator of the organization.
```json
{ "targetId": "resource-id", "reason": "optional note" }
```

`POST /api/resources/{id}/unlink` (`monitoring:write`)
Manually unlink two resources. A signed-in user must be an
administrator of the organization.
```json
{ "targetId": "resource-id", "reason": "optional note" }
```

`POST /api/resources/{id}/report-merge` (`monitoring:write`)
Report an incorrect merge (creates exclusions). A signed-in user must be an
administrator of the organization.
```json
{ "sources": ["proxmox", "agent"], "notes": "optional note" }
```

### Resource Maintenance and Operator State

Use a timed maintenance window to suppress alerts during planned work on a
resource. This API, including descendant scope, is available in stable v6.4.1.
Choose the resource's `id` from `GET /api/resources` and URL-encode it in the
request path. Do not substitute a display name or a Proxmox VM number.

| Endpoint | Required scope | Result |
| --- | --- | --- |
| `GET /api/resources/{id}/operator-state` | `monitoring:read` | Returns the saved state, or HTTP 404 with `operator_state_not_set` when no state is saved. Add `?view=lookup` to receive HTTP 200 with `{"configured": false}` or `{"configured": true, "state": ...}` instead of HTTP 404 when unset. |
| `PUT /api/resources/{id}/operator-state` | `monitoring:write` | Replaces the entire state and returns the saved record. |
| `DELETE /api/resources/{id}/operator-state` | `monitoring:write` | Removes the entire state, returning HTTP 204 even if it was already absent. |

Scopes apply to API tokens. A signed-in browser or proxy user needs the same
authority as reviewing actions (an administrator, or an explicit action approval
grant) to change `neverAutoRemediate`, `lifecycleState` or
`autoRemediationPolicy`, because Pulse obeys them when it approves and runs
actions. Without it, a `PUT` must carry those three settings as saved, and a
`DELETE` is refused with HTTP 403 while any of them differs from the default.
Monitoring mode, maintenance windows, criticality and notes stay open to every
signed-in user, as does reading.

**PUT replaces the whole record, not just the fields supplied.** Read the current
state first and preserve unrelated settings, such as monitoring mode, lifecycle,
remediation policy, criticality and notes. Treat only `operator_state_not_set`
as an empty record, and stop on other read errors. Coordinate concurrent writers
so a read followed by a PUT does not overwrite someone else's changes.

For a one-time window, merge these fields into that record, replacing the example
times with your intended start and end:

```json
{
  "maintenanceStartAt": "2026-10-15T20:00:00Z",
  "maintenanceEndAt": "2026-10-15T20:30:00Z",
  "maintenanceScope": "resource_and_descendants",
  "maintenanceReason": "Proxmox node maintenance"
}
```

This is a set of fields to merge, not a complete replacement for an existing
record. Remove any `maintenanceRecurrence` when replacing a recurring schedule
with this one-time window. The API rejects a record containing both.

| Field | Meaning |
| --- | --- |
| `monitoringMode` | Per-resource alerting posture: `normal` (default), `expected_offline` (suppresses availability alerts for intentionally offline resources), or `muted` (stops alerts and Patrol attention). |
| `lifecycleState` | Operational lifecycle: `active` (default) or `retired` (removes the resource from alert attention and refuses automated remediation while keeping provider inventory discoverable). Changing `lifecycleState` requires action-approval authority. |
| `maintenanceStartAt`, `maintenanceEndAt` | RFC3339 timestamps. Supply both, with the end strictly after the start. The window is active from the start, inclusive, until the end, exclusive. |
| `maintenanceScope` | `resource` applies only to that exact resource and is never inherited by descendants (the default). `resource_and_descendants` covers the resource and its descendants in Pulse's resource hierarchy, including Proxmox VMs and containers under a node, PBS datastores, and Docker containers running on a covered host or linked Proxmox VM/node. |
| `maintenanceReason` | Optional explanation of the planned work. |
| `maintenanceRecurrence` | Weekly alternative to the start and end times: `{"timezone": "Europe/London", "weekdays": ["sunday"], "startMinute": 120, "endMinute": 180}`. Use an IANA timezone and full English day names. Minutes count from midnight (`0` to `1439`). An end earlier than the start runs into the next day. |
| `neverAutoRemediate` | `true` blocks Pulse from running actions on this resource. Changing it requires action-approval authority. |
| `criticality` | `high`, `medium`, `low` or empty (default). |
| `note` | Optional text shown with the resource. |

Invalid values return HTTP `400` with `operator_state_invalid`.

To restore normal monitoring on a muted or expected-offline resource without
clearing unrelated overrides (such as maintenance windows, criticality, notes,
or remediation policy), read the latest record first, set
`"monitoringMode": "normal"` and `"intentionallyOffline": false`, and `PUT` the
full record back. Do not `DELETE` the record unless you intend to remove all
saved operator settings for that resource, and do not delete or recreate a
Proxmox or PBS connection to un-mute it. Starting in `v6.11.0` (including
`v6.11.0-rc.3`, not in `v6.10.0` or `v6.11.0-rc.2`), the UI also surfaces **Alerts muted**,
**Expected offline**, and **Retired** badges alongside direct **Resume
monitoring** and **Resume normal monitoring** controls in **Proxmox → Backups →
Backup servers** and **Alerts → Thresholds** that perform this same
override-preserving `PUT`.

The response includes `maintenanceWindowActive` and, while active,
`maintenanceActiveStartAt` and `maintenanceActiveEndAt`. The server sets the
record's `setAt` and `setBy` fields from the request, ignoring client values.

During an active window, matching new alerts and firing/recovery notifications
are suppressed. Applying an active window also clears matching existing alerts
from the active list, retaining history. This is broader than pausing delivery
for an existing incident. Resources outside the scope remain monitored normally.
Starting in `v6.11.0` (including `v6.11.0-rc.3`), Pulse publishes missing Proxmox/PBS poll resources
before alert evaluation and resolves linked Docker container ancestry across
host continuity and linked Proxmox VMs/nodes so `resource_and_descendants`
suppression holds across the first polls after a host reboot restarts Pulse
itself, without inheriting `resource`-only windows to descendants (`v6.10.0`
and `v6.11.0-rc.2` do not include this startup and linked-Docker
continuity fix).

The window expires automatically, with no re-enable request needed. Subsequent
observations can raise alerts again, subject to normal alert policy and any other
active maintenance window. Previously cleared alerts are not automatically
restored, and expiry does not replay a backlog of maintenance notifications.

To end maintenance early, read the latest record, remove its maintenance fields
and PUT the remaining state back. Do not DELETE the record unless you also intend
to remove its other operator settings. An inherited window must be changed on
the ancestor that owns it.

### Maintenance Verification Reports
- `GET /api/resources/{id}/maintenance-verifications` (`monitoring:read`): lists the most recent maintenance verification reports for a resource (`data` array and `meta` with `resourceId`, `limit`, and `total`). Optional `limit` defaults to `25` and is capped at `200`.
- `POST /api/resources/{id}/maintenance-verifications/rerun` (`monitoring:write`): runs the deterministic maintenance-verification evaluator immediately for the most recently ended window and persists a new report (with a `-rerun-N` suffix on `id` when that window already has one) so earlier review history stays intact. Returns `400` (`maintenance_window_missing`) unless a maintenance window saved on this resource itself ended in the last 7 days, or `503` (`maintenance_sentinel_unavailable`) when the sentinel is not running.
- `GET /api/maintenance-verifications/{reportId}` (`monitoring:read`): returns one maintenance verification report, or `404` (`maintenance_verification_not_found`) for an unknown ID.
- `POST /api/maintenance-verifications/{reportId}/review` (`monitoring:write`): records an operator `reviewed` verdict on a report with an optional JSON body up to 64 KiB (`{ "note": "..." }`). Status and evidence remain immutable, and only review metadata updates.

### Fleet Connections
`GET /api/connections`
Returns the canonical fleet connections ledger with per-row fleet-governance state. Requires admin access with `settings:read`.

The payload is the source of truth for enrollment, liveness, version drift, adapter health, config rollout, credential posture, update posture, and remote-control posture. Consumers must not rebuild those states from provider-specific config stores or display labels.

Newly created or recreated Proxmox VE clients stay `pending` with no `lastError` until their first connectivity poll completes rather than reporting healthy before polling. Proxmox VE startup and reconnect failures record `lastError` immediately and classify transport or TLS errors as `unreachable` rather than `unauthorized`. Paused connections report `paused` with no error.

Define the private-response helper in [Authentication](#-authentication),
with `settings:read` on the token:

```bash
pulse_api GET /api/connections
```

#### Connection Address Probe
`POST /api/connections/probe` (organization admin, `settings:write`)

Stateless HTTPS product fingerprinting before credential entry across Proxmox VE (`8006`, `/`), Proxmox Backup Server (`8007`, `/`), Proxmox Mail Gateway (`8006`, `/`), VMware vCenter (`443`, `/sdk/vimServiceVersions.xml`), and TrueNAS (`443`, `/api/v2.0/system/product_name`). No configuration is persisted.

- Accepts a JSON body up to 4 KiB (`{ "address": "host[:port]" }`, with `address` up to 512 bytes accepting `host`, `host:port`, `ip`, `ip:port`, or `scheme://host[:port]`). Omitting the port probes all five default targets concurrently, while an explicit default port narrows probing to the products that use it. Any other explicit port is tried for all five.
- Enforces tight probe bounds (2-second dial timeout, 3-second total request budget, at most 5 concurrent probes, and a 64 KiB response read cap per target) plus outbound host validation and tenant outbound destination policy (`400` `invalid_request` / `invalid_address` for malformed input, `403` for tenant-blocked addresses, `503` `connections_unavailable` when the connections service is unavailable, `405` for non-POST).
- Returns `{ "candidates": [{ "type", "host", "port", "hints": { "product", "fingerprint" } }], "probedMs": <int> }`, capturing each matching server's leaf TLS certificate SHA-256 fingerprint (`SHA256:<hex>`) for trust verification without trusting unverified certificates.
- Adds `"unreachable": true` when nothing at the address accepted a connection. An address that answers but matches no supported product returns an empty `candidates` list without it.

#### Runtime Workload Inventory Sources
`GET /api/runtime/inventory-sources` (authenticated, `monitoring:read`)

Returns cached workload-inventory health issues (`{ "sources": [...] }`) so non-admin viewers and `monitoring:read` tokens can see blocked workload sources without admin `settings:read` access to `GET /api/connections`.

- Projects only enabled workload connections (`pve`, `vmware`, `docker`, `kubernetes`) with workload surfaces (`containers`, `docker`, `kubernetes`, `pods`, `vms`) that are either in a blocking state (`paused`, `pending`, `stale`, `unauthorized`, `unreachable`, where invalid or expired cached credentials normalize to `unauthorized`) or reporting degraded collection `completeness` (`state`, `issueCount`, `issues` with `stage`, `category`, `occurrences`).
- Exposes an explicit whitelist (`type`, `name`, `state`, `surfaces`, optional `completeness`) and omits healthy, disabled, and non-workload connections. No connection ID, URL, raw error, timestamp, agent identity, or credential crosses this endpoint.
- Performs no live probing or persistence and fails closed with `503` (`inventory_sources_unavailable`) if handler dependencies are unavailable (`405` `method_not_allowed` for non-GET).

### Unified Action Planning

The existing action API separates planning, approval and execution. Run these
steps separately, inspecting each response before moving on; do not paste the
whole sequence as an unattended recovery script. Use the private header file
and `pulse_api` helper from [Authentication](#-authentication), not a token in a
command or environment assignment. Inspect each reported private response file
before proceeding. For remote access, change the helper as described there,
using your Pulse HTTPS origin with certificate verification enabled.

| Endpoint | Token scope and access |
| --- | --- |
| `GET /api/agent/resource-capabilities/{id}` | `monitoring:read`; lists the resource's advertised capabilities and parameter schemas. |
| `POST /api/actions/plan` | `actions:plan` and permission to plan actions; creates a plan but does not approve or execute it. |
| `GET /api/actions` | `actions:approve` and permission to approve actions. Lists actions for `view=pending` (default: `planned`, `pending`, `approved`, `executing`), `view=settled` (`rejected`, `expired`, `completed`, `failed`), or `view=compose` (requires exact `runtime` up to 512 bytes and `project` up to 128 bytes, attaching `composeObservation`). `limit` is `1`–`500` (default `100`). |
| `GET /api/actions/pending` | `actions:approve` and permission to approve actions. Returns the pending decision queue (up to 100 actions) without requiring Enterprise audit-log entitlement. |
| `GET /api/actions/{id}` | `actions:approve` and permission to approve actions. Returns authoritative lifecycle `audit`, `events`, `attempt`, `receipt`, and current `readiness`. |
| `POST /api/actions/{id}/refresh` | `actions:plan` and permission to plan actions. Replaces an expired or drifted immutable plan with a fresh plan (strict JSON body up to 64 KiB `{ "planHash": "sha256:..." }`, returning `409` if `planHash` changed or the plan is neither expired nor drifted). |
| `POST /api/actions/{id}/decision` | `actions:approve` and permission to approve actions; records an explicit `approved` or `rejected` decision for a pending action, without executing it. |
| `POST /api/actions/{id}/execute` | `actions:execute` and permission to execute actions; dispatches only an approved action or an approval-free executable plan. Dry-run-only plans cannot execute. |
| `POST /api/actions/{id}/force-fail` | Administrator, `settings:write`, and permission to execute actions. Local admin override for an action wedged in `executing` without durable agent completion evidence (optional strict JSON body up to 64 KiB `{ "reason": "..." }`). Terminalizes only the audit row without sending, resending, or cancelling anything on the agent transport, and refuses actions that are already final. |
| `GET /api/audit/actions` | `audit:read`, audit-log read permission and licensed audit logging. |
| `GET /api/audit/actions/{id}/events` | The same audit access; returns the action's lifecycle evidence. |

The legacy `ai:execute` scope also permits planning, approval and execution,
but use the narrower action scopes when possible. Approval and execution tokens
must be bound to an authorised user; a scope alone does not bypass approval
policy, separation of duties or step-up requirements. Audit reads through a
browser session additionally require admin access. A `monitoring:read` token is
not an action-control or audit token.

1. **Inspect capabilities.** Choose the canonical resource `id` from
   `GET /api/resources`, not a display name or a VM number. Replace `vm:42`
   throughout these examples and URL-encode it in request paths (`vm%3A42` here).
   An empty capabilities list means there is nothing to plan for that resource.

```bash
pulse_api GET /api/agent/resource-capabilities/vm%3A42
```

2. **Plan only.** Use an advertised capability and its actual parameter schema;
   `restart` and `mode=graceful` are examples, not universal capabilities. Choose
   a request ID for this specific intent. Pulse derives the actor from the
   authenticated credential, not a caller-supplied `requestedBy` value.

```bash
pulse_api POST /api/actions/plan <<'JSON'
{
  "requestId": "manual-recovery-123",
  "resourceId": "vm:42",
  "capabilityName": "restart",
  "params": { "mode": "graceful" },
  "reason": "Recover after confirmed outage"
}
JSON
```

Inspect the returned approval policy, blast radius, expiry and preflight checks.
Direct API and interactive plans expire after 5 minutes by default, while
background and refreshed Patrol plans stay open for approval for 24 hours.
Keep its `actionId` and reviewed `planHash`. Replace `act_...` and `sha256:...`
below with those returned values. Planning is not proof that execution is safe
or currently available. Pulse asks the agent to check the plan (for example a
simulated package upgrade) only when the caller may also execute actions;
otherwise the agent checks it when the action runs.

3. **Decide only if approval is required.** Use an authorised approver's private
   header file. Approve only the reviewed plan; stop on a refusal or stale-plan
   response rather than weakening the policy or creating another recovery action.

```bash
pulse_api POST /api/actions/act_.../decision <<'JSON'
{
  "outcome": "approved",
  "reason": "Inside maintenance window",
  "planHash": "sha256:..."
}
JSON
```

4. **Execute separately.** Only after reviewing a successful decision, or an
   approval-free executable plan, use the executor's authorised header file:

```bash
pulse_api POST /api/actions/act_.../execute <<'JSON'
{
  "reason": "Execute approved recovery",
  "planHash": "sha256:..."
}
JSON
```

If the response is lost or times out, inspect the existing action and target
before retrying: losing the connection does not prove that execution stopped.
An HTTP success is not a substitute for checking the terminal result and the
resource's observed state.

5. **Read the audit and events**, using a private header file with audit access:

```bash
pulse_api GET '/api/audit/actions?resourceId=vm%3A42&limit=10'
```

```bash
pulse_api GET /api/audit/actions/act_.../events
```

When audit logging is unavailable, use Pulse's action detail in the signed-in
UI to inspect the existing action; do not infer success or repeat execution
from an unavailable audit response.

Example response to the plan request in step 2:
```json
{
  "actionId": "act_...",
  "requestId": "manual-recovery-123",
  "allowed": true,
  "requiresApproval": true,
  "approvalPolicy": "admin",
  "predictedBlastRadius": ["vm:42", "node-1"],
  "rollbackAvailable": false,
  "message": "Plan created for restart on web-42. Execution requires admin approval and is not performed by this endpoint.",
  "plannedAt": "2026-05-03T10:00:00Z",
  "expiresAt": "2026-05-03T10:05:00Z",
  "resourceVersion": "resource:sha256:...",
  "policyVersion": "policy:sha256:...",
  "planHash": "sha256:...",
  "preflight": {
    "target": "vm:42",
    "targetName": "web-42",
    "currentState": "web-42 is warning",
    "intendedChange": "Restart the VM",
    "dryRunAvailable": false,
    "dryRunSummary": "No provider-supported dry run is advertised for this capability.",
    "safetyChecks": [
      "Resource was resolved from the unified resource registry.",
      "Capability is advertised by the resource contract.",
      "This endpoint plans only; it does not approve or execute the action.",
      "Execution requires admin approval."
    ],
    "verificationSteps": [
      "Refresh the resource and confirm the expected state after execution.",
      "Review /api/audit/actions/{actionId}/events for lifecycle evidence."
    ],
    "generatedAt": "2026-05-03T10:00:00Z"
  }
}
```

### Resource Metadata
User notes, tags, and custom URLs for resources.

These routes do not require admin access. Any authenticated browser session can call them, and API tokens need the scope shown.

`PUT` changes only the fields you send and returns the saved record. All four
kinds accept `customUrl` (an `http://` or `https://` address) and `notes` (a
list of strings). Agents, guests and Docker containers also accept `description`
and `tags`. The body can be up to 16 KiB. `DELETE` returns `204`. For a Proxmox
VM or container, `{guestId}` is `<connection name>:<node name>:<VMID>`, built
from `proxmox.instance`, `proxmox.nodeName` and `proxmox.vmid` in
`GET /api/resources`.

- `GET /api/agents/metadata` (`monitoring:read`)
- `GET /api/agents/metadata/{agentId}` (`monitoring:read`)
- `PUT /api/agents/metadata/{agentId}` (`monitoring:write`)
- `DELETE /api/agents/metadata/{agentId}` (`monitoring:write`)

  `PUT` accepts `customDisplayName`, the name shown on the Machines page: one line of at most 100 characters. An empty value restores the reported hostname. It never changes the agent's identity, hostname, alerts or history.

  The agent record also returns `commandsEnabled`, the administrator's command-execution override. These routes never change it: `PUT` ignores the field and `DELETE` keeps it. Use `PATCH /api/agents/agent/{agent_id}/config`.

- `GET /api/guests/metadata` (`monitoring:read`)
- `GET /api/guests/metadata/{guestId}` (`monitoring:read`)
- `PUT /api/guests/metadata/{guestId}` (`monitoring:write`)
- `DELETE /api/guests/metadata/{guestId}` (`monitoring:write`)

- `GET /api/docker/metadata` (`monitoring:read`)
- `GET /api/docker/metadata/{containerId}` (`monitoring:read`)
- `PUT /api/docker/metadata/{containerId}` (`monitoring:write`)
- `DELETE /api/docker/metadata/{containerId}` (`monitoring:write`)

- `GET /api/docker/runtimes/metadata` (`monitoring:read`)
- `GET /api/docker/runtimes/metadata/{runtimeId}` (`monitoring:read`)
- `PUT /api/docker/runtimes/metadata/{runtimeId}` (`monitoring:write`)
- `DELETE /api/docker/runtimes/metadata/{runtimeId}` (`monitoring:write`)

### Version Info
`GET /api/version`
Returns version, build type, and update status. Despite its name, `buildTime` is
the build type (`release`, `source` or `development`), not a date.
Example response:
```json
{
  "version": "6.0.0",
  "buildTime": "release",
  "channel": "stable",
  "deploymentType": "systemd",
  "updateAvailable": false,
  "latestVersion": "6.0.0"
}
```
Version fields are returned as plain semantic versions (no leading `v`).

---

## 🖥️ Nodes & Config

### Runtime Config
`GET /api/config` (authenticated, `monitoring:read`)
Returns a small runtime config payload (`autoUpdateEnabled`, `updateChannel`, and `csrfProtection`). Requires authentication with `monitoring:read`. Non-GET methods return `405`.

### List Nodes
`GET /api/config/nodes` (admin, `settings:read`)

This administrative inventory covers saved **PVE, PBS and PMG connections**,
not individual VMs or agents. Keep its response private. Use the returned
connection `id` for updates, deletion and tests; a display name, VMID or another
installation's node name is not that ID. Re-read the inventory before a change
rather than guessing an ID from a list position. IDs such as `pve-0` follow the
saved order, so deleting one connection can change the IDs of others. Listing saved nodes returns
retained configuration for paused Proxmox VE connections without running
passive cluster discovery probes, while explicit tests and active discovery
stay unchanged.

PBS entries report their saved `monitorBackups`, `monitorDatastores`,
`monitorSyncJobs`, `monitorVerifyJobs`, `monitorPruneJobs`, and
`monitorGarbageJobs` booleans explicitly (including `false`), so inspecting or
editing a PBS connection preserves disabled collectors and reflects its real
backup-collection setting. PVE and PBS entries configured for outbound agent
proxying also expose `proxyAgentId`.

### Add Node
`POST /api/config/nodes` (admin, `settings:write`)

Adding a connection saves credentials and enables collection; it is not a
passive validation step. Use an existing dedicated, least-privilege platform
token. The **Pulse API token** in the private header file authorises this
configuration request; the **Proxmox token** in the JSON body authorises reads
from the monitored platform. They are different credentials. Do not use a root
password or widen a department-scoped token to make denied peer reads succeed;
follow the [scoped-access checks](TROUBLESHOOTING.md#check-permissions-proxmox).
For PBS and PMG, use their [PBS](PBS.md#method-1-api-only-connection-recommended)
and [PMG](MAIL_GATEWAY.md) token guidance. PBS password-based onboarding can
also try to create a token and ACLs on the PBS server; it is not read-only.

Prepare the request in a private editor, not a credential-bearing shell
assignment, here-document or command argument. Use the same Bash session as
the [private-response helper](#api-token-recommended):

```bash
node_request_dir=$(umask 077; mktemp -d "${TMPDIR:-/tmp}/pulse-node.XXXXXX") &&
node_request_file="$node_request_dir/node.json" &&
(umask 077; set -C; : > "$node_request_file") &&
vi "$node_request_file"
```

If preparation or the editor fails, stop. In that editor, enter the following
JSON, replacing the example hostname, connection name, full platform token ID
(`user@realm!token`) and token-secret placeholder with your intended values:

```json
{
  "type": "pve",
  "name": "PVE connection A",
  "host": "https://pve.example.net:8006",
  "tokenName": "pulse-monitor@pve!pulse-readonly",
  "tokenValue": "<platform-token-secret>",
  "verifySSL": true
}
```

Set `verifySSL` explicitly to `true`: omission on these new-connection and
test request paths does **not** enable certificate verification. The example
requires a certificate trusted by the Pulse server for that hostname. For a
self-signed/private certificate, also supply `fingerprint` with the SHA-256
certificate fingerprint verified through an independent trusted channel.
A fingerprint merely fetched from the endpoint is not established trust.
Do not clear an existing pin, set `verifySSL` to `false`, or change to HTTP to
work around a certificate failure.

After reviewing this one intended configuration change, send the file:

```bash
pulse_api POST /api/config/nodes < "$node_request_file"
```

A new connection returns `201`. A `host` that is already saved for that type
returns `409`. A Proxmox VE node that belongs to a cluster Pulse already monitors
joins the existing connection instead, and the response has `"merged": true`.

The helper retains the response privately and makes one bounded request,
without retries. A lost response can follow a successful save: re-read the
saved inventory before deciding whether another request is needed. HTTP success
does not establish fresh readings for every node, guest, backup or History view.
Keep both request and response files out of reports and shared repositories;
remove the temporary request under your credential policy when no longer needed.

### Test Connection
`POST /api/config/nodes/test-connection` (admin, `settings:write`)

Tests supplied credentials with live platform requests without saving the
connection. Use the same private JSON-file transport and explicit TLS settings,
only when a live connection test is appropriate; it is not a required precursor
to filing a report. Success covers the reads performed by that test, not all
collection permissions, guest recovery or sustained monitoring.

For `pve` and `pbs`, an optional `proxyAgentId` (up to 128 characters, no NUL,
CR, or LF, with invalid values returning `400`) tests read-only connectivity
through that connected agent's outbound proxy transport without requiring
inline Proxmox credentials in the request body, returning `proxyAgentId` on
success or `502` when the agent proxy transport is unavailable.

### Test Node Config (No Save, Live Request)
`POST /api/config/nodes/test-config` (admin, `settings:write`)

This also contacts the platform using the supplied credentials; **no save**
does not mean offline schema validation. Do not run either test merely to
collect new evidence during a freeze/thaw, backup or unresponsive-host incident.
Use existing observations and the [safe diagnostic guidance](TROUBLESHOOTING.md#collect-diagnostics-safely).

### Update Node
`PUT /api/config/nodes/{id}` (admin, `settings:write`)

Review the current connection and submit only the intended supported changes
from a private JSON file. Omitted fields keep their saved values, and
`"enabled": false` pauses the connection. Do not copy masked credentials from a GET response
back as new secrets. Credential rotation and trust changes are separate
decisions; preserve the existing credential and fingerprint when not changing
them. A response failure does not prove the update was unapplied.

For `pve` and `pbs`, an optional `proxyAgentId` (up to 128 characters, no NUL,
CR, or LF, with invalid values returning `400`) updates the outbound proxy agent
binding. Omitting `proxyAgentId` preserves the saved binding, while sending
`""` clears it and re-enables direct outbound checks on `host`.

Renaming a connection to the name of another one of the same type returns `409`.

A saved password or token value is never sent to a new address. A request that
changes the scheme, host or port of `host`, or sets a cluster member's
connection address, must include `password` or `tokenValue` again. Otherwise
the request is refused with `400` and the saved connection is left unchanged.

### Delete Node
`DELETE /api/config/nodes/{id}` (admin, `settings:write`)

Removes the Pulse connection, not the platform workloads or the upstream token.
Collection and related alert coverage can stop. Check the exact connection and
arrange any needed independent coverage before an intentional removal; do not
delete and re-add a connection to diagnose missing readings or identity mixing.

### Test Node (Legacy)
`POST /api/config/nodes/{id}/test` (admin, `settings:write`)

Uses the saved connection for a live test. It is not a passive read of its
last result or a guarantee that ordinary collection recovered.

An optional JSON body can override `verifySSL` and `fingerprint` for this test
without changing the saved connection or credentials. Omitted fields keep their
saved values. Send `false` to disable CA verification or `""` to clear the saved
fingerprint for the test. A nonempty fingerprint remains enforced regardless of
`verifySSL`. Empty-body requests keep the saved TLS settings. For example,
`{"verifySSL":true,"fingerprint":"<SHA-256 fingerprint>"}` tests an edited pin.

### Refresh Cluster Nodes
`POST /api/config/nodes/{id}/refresh-cluster` (admin, `settings:write`)

Actively rediscovers a saved PVE connection's cluster membership. It does not
select authorised nodes, grant missing permissions or repair an unrelated
standalone installation. Keep intentional token restrictions intact.

Use the saved PVE connection `id` from [List Nodes](#list-nodes), not the
cluster or member name. The refresh changes Pulse, not Proxmox. If you renamed
the cluster, back up your Pulse data and check that the saved credential can
still see the same members before refreshing.

**If the refresh times out or you cancel it**, don't send it again just to
get a reply. Pulse can save the new name and membership before it replies.
Use [List Nodes](#list-nodes) to check `clusterName` for the same `id`.
Keep the response private. If the new name appears, check that all expected
members still update during their normal polls. The name alone doesn't show
that polling resumed. If the old name remains or you can't read the row,
leave the connection in place. Don't delete and re-add it to force the rename.

### Export Configuration
`POST /api/config/export` (instance admin for the default organization, tenant
manager for a selected tenant, or an API token bound to the selected
organization with both `settings:read` and `settings:write`)
Request body:
```json
{ "passphrase": "use-a-strong-passphrase" }
```
Returns an encrypted export bundle in `data`. Passphrases must be at least 12 characters.
The archive can contain provider and SSO secrets, so a token that only has
`settings:read` gets HTTP 403 with `requiredScope` `settings:write`. Keep the
archive private. Follow the [installation, organisation and access
checks](MIGRATION.md#confirm-organisation-and-access) before exporting or importing.

### Import Configuration
`POST /api/config/import` (instance admin for the default organization, tenant
manager for a selected tenant, or an API token bound to the selected
organization with `settings:write`)
Request body:
```json
{
  "data": "<exported-bundle>",
  "passphrase": "use-a-strong-passphrase"
}
```

Import replaces the included settings. It is not an idempotent merge. The
archive's API tokens and SSO configuration are restored only for an instance
administrator sign-in or a full-access (`*`) API token that has no expiry and is not
bound to a non-default organization. A tenant manager who is not an instance administrator
and any other API token restore the remaining sections, keep the destination's
own tokens and SSO configuration, and receive
`"accessCredentialsRestored": false`. The request body can be up to 1 MiB.
HTTP 400 (for example a wrong passphrase) and HTTP 507 (Pulse could not write its
data folder) mean nothing was saved. HTTP 500
can follow a **saved** archive when live apply fails. In particular,
`Configuration saved, but live reload failed:` names the affected live
components, not a rejected file or rollback. Other components may already have
applied. Do not automatically retry this POST after an error or lost response.

HTTP 403 with `Backup not imported.` means nothing was saved. A tenant manager
or organization-bound token cannot import a backup that connects Pulse to an
address [organization admins cannot use](MULTI_TENANT.md) (including an
External watchdog `deadMan.pingUrl` excluded by tenant outbound policy), or
that adds Apprise command-line targets. An instance administrator can import it.

HTTP 409 can mean an import is still running or the same backup was submitted
recently. It does not establish the original attempt's outcome. The duplicate
guard is temporary and process-local; waiting or restarting does not make a
retry safe. Follow the [saved-or-uncertain import checks](MIGRATION.md#when-an-import-fails-or-times-out)
before another submission or migration cutover. Preserve the redacted error,
not the archive, passphrase or raw configuration, in a report.

---

## 🧭 Setup & Discovery

### Setup Script (Public)
`GET /api/setup-script`
Returns the Proxmox/PBS setup script as a shell-script download. Accepts an
optional legacy `setup_token` query for compatibility. Current downloads
contain no token: paste the separately revealed token only at the silent
terminal prompt, or supply `PULSE_SETUP_TOKEN_FILE` pointing to a mode-0600
regular file in a mode-0700 directory owned by the script's user. Never put a
token in a copied command or URL.

Query params:
- `type` (required): `pve` or `pbs`. Other values are rejected.
- `host` (required): the node address, starting with `http://` or `https://`. Pulse adds the default port if it is missing.
- `pulse_url` (required): the address of this Pulse server, starting with `http://` or `https://`.
- `backup_perms=true` (optional): only for `type=pve`.

### Setup Script URL
`POST /api/setup-script-url` (admin, `settings:write`)
Generates a one-time setup token and URL for `/api/setup-script`.
The JSON body needs a `type` of `pve` or `pbs` and a non-empty `host`.
`backupPerms:true` is supported only for `type:"pve"`. An optional `name` sets the
name of the new connection, and an optional `settings` object carries its
collection choices, such as `monitorBackups` or `excludeNodes`. Unknown fields and
trailing JSON are rejected. A setup token does not authorize this request.

The response contains these fields, with `host` normalized:
`type`, `host`, `url`, `downloadURL`, `scriptFileName`, `command`, `commandWithEnv`,
`commandWithoutEnv`, `setupToken`, `tokenHint`, and `expires`. The Proxmox monitor token the script
creates is named `pulse-<canonical-scope-slug>`, the same for every node added
from one Pulse instance.
The `command`, `commandWithEnv`, and `commandWithoutEnv` fields contain
identical credential-free commands: canonical root-or-sudo `curl -fsSL` bootstrap commands. They download the complete script before
running it and prompt silently in the root-or-sudo process. The token crosses
the installer boundary through a private file, not process arguments or an
exported secret. `downloadURL` equals the tokenless `url`, so a manual download
also needs the separately revealed token at runtime. `setupToken` is used for
`/api/auto-register`; `tokenHint` remains masked on the setup page. Settings
reveals the token in a separate dialog: run the command first, then copy and
paste the token only at its prompt. The artifact is reused only for the same
host and options while its five-minute expiry is live, and discarded when the
setup modal closes.
Non-frontend consumers must validate the complete artifact, including the
canonical host, type, URLs, filename, masked hint and live expiry. Current
Unified Agents and the shell installer also accept the coherent older-server
artifact during upgrades, but never execute its command text. For new
Proxmox agent enrolment against a newer server, use its current installer;
already enrolled agents keep reporting normally.

### Auto-Register (Public)
`POST /api/auto-register`
Registers a node using a temporary setup token carried in the JSON `authToken`
field. The request needs:
- `type`: `pve` or `pbs`
- `source`: `agent` or `script`
- `host` and `serverName`
- `tokenId`, in the form `pulse-monitor@{pve|pbs}!pulse-<canonical-scope-slug>`
  for the same type, together with `tokenValue`

| Error | What to do |
| --- | --- |
| `Pulse setup token required` | Send a current setup token in `authToken`. |
| `Invalid or expired setup token` | Generate a new one. Each token registers one node of its `type` and lasts five minutes. |
| `tokenId and tokenValue must be provided together` | Send both fields. |
| `Missing required canonical auto-register fields: ...` | Add the fields that the message names. |

A success response returns the stored node identity:
`{"status":"success","action":"use_token","type":"pve|pbs","source":"agent|script","host":"https://...","nodeId":"<stored-name>","nodeName":"<stored-name>",...}`.

Starting in `v6.11.0` (including `v6.11.0-rc.3`), `/api/auto-register` resolves configured Proxmox
hostnames and incoming candidate addresses before taking the registration
serialization gate, bounding each DNS lookup to 2 seconds across up to 8
concurrent workers per request and reusing both positive and negative results
within that request. Cancelled or timed-out callers leave the wait immediately
instead of queuing behind an unresolvable hostname, and Pulse rechecks the
configured hostname set after admission so concurrent registrations are
included. `v6.10.0` and `v6.11.0-rc.2` do not include this
change. Starting in `v6.12.0`, a request runs up to 32 lookups at once, shares
lookups with requests open at the same time, and contacts candidate and
existing Proxmox addresses without holding up other agents. If the configured
hostnames do not resolve within 10 seconds, the answer is HTTP `503` and
nothing changes. Agents try again later. On `v6.10.0` and `v6.11.0-rc.2`,
unresolvable agent short hostnames can queue registration requests behind DNS
lookups unless the hostnames resolve locally (for example via `/etc/hosts`).

In the web UI starting in `v6.11.0` (including `v6.11.0-rc.3`, not in `v6.10.0` or
`v6.11.0-rc.2`), the WebSocket store also compares server-issued
`node_auto_registered` timestamps against live server-anchored wall time and
the server-offset-adjusted session open time (and anchors missing state
`lastUpdate` fallbacks to live server wall time), so workstation browser clock
skew such as a one-hour DST offset does not drop live auto-registration
notifications or skew fallback timestamps.

### Auto-Unregister (Public)
`POST /api/auto-unregister`
Removes a Proxmox VE or PBS node during setup-script teardown using the
temporary setup token carried in the JSON `authToken` field (64 KiB body
limit). Requires `source` set to `"script"`, `type` (`pve` or `pbs`), `host`,
and `serverName`, and accepts an optional canonical Pulse-managed `tokenId`.
Missing `authToken` returns `401` (`Pulse setup token required`) and invalid or
expired tokens return `401` (`Invalid or expired setup token`).

### Agent Capabilities Manifest (Public)
`GET /api/agent/capabilities`
Returns the cacheable JSON discovery manifest (`Cache-Control: public, max-age=300`)
listing Pulse's agent-accessible API capabilities. The manifest itself requires
no credentials so agents can inspect available operations before enrolling,
while every underlying endpoint enforces its own authentication and scopes.

### Agent Context, History & Live Events
These read-only endpoints expose Pulse's fleet context, change history, metric history, live topology, Patrol control readiness, and Server-Sent Events stream for external agents and automation. All require `monitoring:read`. For `monitoring:read` API tokens without `ai:execute`, command text, output, and free-text execution metadata are redacted.

- `GET /api/agent/fleet-context` (`monitoring:read`): returns thin per-resource triage rollups across the organization (`resources`, `generatedAt`). Supports optional additive query filters `hasFindings=true|1`, `severity` (`critical`, `warning`, or `info`), `technology`, and `resourceType`. Unknown filter values return an empty `resources` array rather than `400`.
- `GET /api/agent/resource-context/{id}` (`monitoring:read`): returns the bundled situated picture of one canonical resource (`canonicalId`, `resourceType`, `resourceName`, `activeFindings`, `pendingApprovals`, `recentActions`, `contextSections`, `generatedAt`), or `404` for an unknown ID.
- `GET /api/agent/topology` (`monitoring:read`): returns the live infrastructure topology and dependency graph (`generatedAt`, `summary`, `networks`, `nodes`, `edges`, `exposed`), capped at 4 MiB (`413` `topology_response_too_large`). Accepts strict query parameters `resourceId`, `platform`, `network`, `relationshipType`, `anonymize=true|false`, `summaryOnly=true|false`, and positive integer `limit` (unknown parameters return `400`).
- `GET /api/agent/changes` (`monitoring:read`): returns observed fleet change history newest first (`changes`, `count`, `truncated`, `since`, `before`, `limit`, `generatedAt`). Optional query parameters: `since` (RFC 3339, defaults to 24 hours ago), `before` (RFC 3339, must be later than `since`), `limit` (defaults to `50`, capped at `200`), `resourceId` (includes related changes), `kind`, and `sourceType`. Malformed values return `400`. Redacted command or runbook entries set `commandRedacted: true`.
- `GET /api/agent/metric-history` (`monitoring:read`): returns metric history for one canonical resource using the same store tiers and downsampling as the charts. Requires `resourceId` (`400` if missing, `404` if unknown or unrecorded). Optional query parameters: `metric`, `range` (`30m`, `1h`, `6h`, `12h`, `24h`, `7d`, `30d`, `90d`, defaulting to `24h`), and `maxPoints` (defaults to `60`, capped at `200`).
- `GET /api/agent/patrol-control/status` (`monitoring:read`, compatibility alias `GET /api/agent/operations-loop/status`): returns a content-safe Patrol, Assistant, governed action, verification, and external-agent readiness summary (`steps`, `externalAgentReady`, `windowStart`, `generatedAt`) containing counts and stage state only (no finding IDs, action IDs, commands, prompts, output, or resource names).
- `GET /api/agent/events` (`monitoring:read`): Server-Sent Events stream (`text/event-stream`, `X-Accel-Buffering: no`) delivering an initial `stream.connected` frame, periodic `heartbeat` frames, and org-scoped live events. Live token authority is revalidated before each frame, closing the stream on revocation or expiry.

### Agent Install Command
`POST /api/agent-install-command` (admin, `settings:write`)
Mints an install token for an agent. `type` is `host`, `pve` or `pbs`.

- `{"type":"host","name":"docker-host"}` returns `token` for the unified agent
  on any host (host metrics, Docker, Kubernetes). `command` is empty: pass the
  token to `/install.sh` with `--token-file`, as in
  [Scripted setup](INSTALL.md#scripted-setup-no-browser).
- `{"type":"pve"}` or `{"type":"pbs"}` returns `token` and the Proxmox install
  `command`.

Add `"enableCommands": true` only when the agent should accept commands. An API
token must itself hold `agent:exec` to ask for it, otherwise the request fails
with HTTP 403 `missing_scope`.

Add `"backupsFromPBS": true` with `type` `pve` when a PBS connection supplies your
backups. The command then carries `--proxmox-backups-from-pbs`, which leaves
`PVEDatastoreAdmin` off the agent's Proxmox VE token. Other types return HTTP 400.
See [Keep the PVE token read-only](PBS.md#keep-the-pve-token-read-only).

Add `"repairAgentId": "<agent ID>"` with `type` `host` to replace the token of an
agent that is already in Pulse, starting in `v6.12.0`. The machine keeps its
record and history even if its old agent reported until the replacement. The token can do this
only for that agent, and only on the machine with the same machine ID and
hostname. Other types return HTTP 400.

### Discovery
`GET /api/discover` (admin, `settings:write`)
Returns the last cached network discovery result from the background discovery service. It does not scan.

`POST /api/discover` (admin, `settings:write`)
Runs a manual network scan. JSON body: `{"subnet": "...", "use_cache": false}`. `subnet` defaults to `auto`; `use_cache: true` returns the cached result instead of scanning.

### Test Notification
`POST /api/test-notification` (admin, `settings:write`)
Broadcasts a WebSocket test event.

---

## 📊 Metrics & Charts

### Chart Data
`GET /api/charts?range=1h` (`monitoring:read`)
Returns time-series data for CPU, memory, storage, disk I/O and network.
**Ranges**: `5m`, `15m`, `30m`, `1h`, `4h`, `8h`, `12h`, `24h`, `7d`, `30d`. Any other value is treated as `1h`.

- `GET /api/charts/workloads` (`monitoring:read`, also accepts `HEAD`): workload-only chart series for sparklines, excluding infrastructure and storage payloads to keep responses small on large fleets. Accepts `range` (defaults to `1h`), optional `node` (node ID filter), and `maxPoints` (defaults to `180`, limited to `30`-`500`).
- `GET /api/charts/infrastructure` (`monitoring:read`, also accepts `HEAD`): narrower infrastructure summary chart series for summary cards. Accepts `range` (defaults to `1h`) and optional comma-separated `metrics` filter (unknown metric names return `400`).

### Storage Charts
`GET /api/storage-charts` (`monitoring:read`, also accepts `HEAD`)

`GET` returns `pools` and `disks` keyed by metric resource ID, plus `stats`.
Pool series include `usage`, `used` and `avail`. Disk series include `temperature`.
The optional `range` is in minutes (default `60`).

Omit `node` or leave it blank for all storage in the current tenant. Supply a
unified resource ID or provider node ID to select a host. Pools and disks
must match the node name and, when both sides have one, the instance.
Proxmox uses the native node name, never the display label.

If a nonblank ID is unknown, was removed, belongs to a non-host resource or
cannot resolve to a node name, `GET` returns `200` with `"pools": {}`,
`"disks": {}` and `stats`. `HEAD` returns the corresponding headers without a body.

### Storage Stats
`GET /api/storage/{storageId}` (`monitoring:read`)
Returns one storage resource by its `id`, wrapped as `{"data": {...}, "timestamp": 1700000000}`. The `data` object includes `id`, `name`, `node`, `instance`, `type`, `status`, `total`, `used`, `free`, `usage`, `content`, `shared`, `enabled` and `active`. Returns HTTP 404 with code `storage_not_found` for an unknown ID, and HTTP 405 for methods other than GET. A request without an ID (`GET /api/storage/`) returns HTTP 400 with code `missing_storage_id`.

### Recovery (formerly Backups / Snapshots)
Pulse v6 uses the recovery API to provide a platform-agnostic view of backup and snapshot artifacts.
The endpoints below carry the provider-neutral contract covering subjects,
points, rollups, posture, and filter semantics. API tokens need `monitoring:read`.

- `GET /api/recovery/points`
  - Query params:
    - Core filters: `provider`, `kind`, `mode`, `outcome`, `itemType`, `subjectResourceId`, `rollupId`
    - Time window: `from` (RFC3339), `to` (RFC3339)
    - Paging: `page`, `limit`
    - Normalized filters: `q`, `cluster`, `node`, `namespace`, `scope=workload`, `verification` (`verified` | `unverified` | `unknown`)
- `GET /api/recovery/rollups`
  - Query params: same filters and paging as `/api/recovery/points`
- `GET /api/recovery/postures`
  - Returns server-derived per-resource protection posture and provider evidence quality.
  - Query params: repeated `resourceId` values (maximum 200), `state` (`protected` | `attention` | `unprotected` | `unknown` | `excluded`), `page`, `limit` (maximum 200)
  - Clients must batch resource ids, never one request per table row. Keep the whole URL under 8 KB, the default request-line limit in Nginx and Apache. Pulse sends 100 ids at a time.
  - Unknown identity, permission, history, or collection completeness remains `unknown`; clients must not infer a healthier state from raw backup or snapshot artifacts.
- `GET /api/recovery/series`
  - Returns per-day counts for the activity chart.
  - Query params: same filters as `/api/recovery/points` (except paging), plus `tzOffsetMinutes` (integer; UTC offset minutes for day bucketing)
- `GET /api/recovery/facets`
  - Returns distinct filter values (clusters/nodes/namespaces/item types) and capability flags (size/verification/entity id present).
  - Query params: same filters as `/api/recovery/points` (except paging)

### Proxmox VE and PBS Backups
These source-specific read endpoints require `monitoring:read` and return HTTP 405 (`method_not_allowed`) for methods other than `GET`.

- `GET /api/backups/pve` (`monitoring:read`)
  - Returns the three Proxmox VE backup classes from the current monitor snapshot as `{"data": {"backupTasks": [...], "storageBackups": [...], "guestSnapshots": [...]}, "meta": {"totalBackupTasks": 0, "totalStorageBackups": 0, "totalGuestSnapshots": 0, "collection": {"pollingEnabled": true, "disabledConnections": [...]}}}`: recent `vzdump` tasks, `vzdump` files on storage, and `qm`/`pct` guest snapshots. When a monitor configuration is attached, `meta.collection` reports the effective global `pollingEnabled` flag and any configured Proxmox VE connections with `monitorBackups` disabled (`reason: "backups_disabled"`), scoped to `instance` when that query param is supplied.
  - Optional query params: `instance` (case-insensitive Proxmox VE connection name), `node` (case-insensitive node name), and `vmid` (exact numeric guest VMID).
- `GET /api/backups/pbs` (`monitoring:read`)
  - Returns server-attributed Proxmox Backup Server snapshots as `{"data": {"backups": [...]}, "meta": {"totalBackups": 0, "collection": {"pollingEnabled": true, "disabledConnections": [...]}}}`. When a monitor configuration is attached, `meta.collection` reports the effective global `pollingEnabled` flag and any configured PBS connections whose backup snapshot collection is skipped (`reason: "backups_disabled"` when `monitorBackups` is off, or `"datastores_disabled"` when `monitorDatastores` is off), scoped to `instance` when that query param is supplied.
  - Optional query params: `instance` (case-insensitive PBS connection name), `datastore` (case-insensitive datastore name), `namespace` (case-insensitive namespace), `type` (case-insensitive `vm`, `ct`, or `host`), and `vmid` (exact guest ID string).
  - Each backup carries `guestInstance` (the owning Proxmox VE connection) only when server-side attribution settles which guest owns that snapshot, and omits it when ambiguous or when no matching guest exists. Clients must not match snapshots by bare `vmid` across connections.
- `GET /api/backups/jobs` (`monitoring:read`)
  - Summarizes Proxmox VE backup job outcomes over the last 24 hours and the last 14 local days from retained recovery task history as `{"data": {"historyState": "...", "timezone": "...", "last24h": {...}, "days": [...]}}` (whereas `/api/backups/pve` covers only the latest collection window).
  - Optional query param: `timezone` (IANA timezone name for local day boundaries). Omitted or unrecognized values fall back to `UTC`.
  - `historyState` on the top-level payload, `last24h`, and each entry in `days` is `complete`, `partial`, `not_observed`, or `unavailable`. When every rated Proxmox VE instance was observed within the 30-minute collection grace window, windows end at the oldest latest observation. Staler sources keep the request time and report `partial`. If retained history cannot be read, every `historyState` is `unavailable` and no successful backups are assumed.
  - Each window and day includes `counts` (`success`, `failed`, `warning`, `running`, `unknown`) and `failures` (`workloadId`, `workloadName`, `instance`, `at`, `outcome`). Each day keeps only the latest failure per guest and outcome, while `last24h` lists every one. Provider error text stays in task drill-downs.

### Proxmox Replication Jobs
`GET /api/replication/jobs` (`monitoring:read`)
Returns scheduled ZFS replication jobs between Proxmox VE nodes from the current monitor snapshot as `{"data": [...], "meta": {"total": 0}}`.
- Optional query params:
  - `platform`: `proxmox`, `proxmox-pve`, or `pve` (an unknown platform token returns an empty `data` list rather than the full dataset)
  - `instance`: case-insensitive Proxmox VE connection name
  - `guest`: numeric `guestId` or case-insensitive `guestName` / `guest` label
- Each job includes `id`, `instance`, `jobId`, `guestId`/`guestName`, `sourceNode`/`targetNode`, `schedule`, `enabled`, `lastSyncStatus`, `lastSyncTime`/`nextSyncTime`, `failCount`, `error`, and `lastPolled` (RFC3339 timestamp of the monitor snapshot poll). Because this endpoint carries no per-job source-health envelope, freshness in **Proxmox → Replication** follows the owning Proxmox VE node or connection in `/api/resources` (`source=proxmox`). Returns HTTP 405 for methods other than GET.

---

## 🔔 Notifications

### Send Test Notification
`POST /api/notifications/test` (admin, `settings:write`)
Sends one test notification through a single channel per request, not all configured channels. The JSON body `method` (or `type`) selects `email`, `webhook`, or `apprise` and uses the saved configuration. `webhookId` targets one specific saved webhook. `config` tests unsaved email or Apprise settings. If alert delivery is paused, the response includes `deliveryPaused: true`. Delivery failures return `400` with JSON `error`, optional `detail`, and the queue classifier's `failureClass`.

For a connection problem, the test may also return `connectionIssue`
with `failureClass` set to `connectivity`. See
[delivery activity](#queue-and-dead-letter-tools) for the values.
For a refused email test, `emailRefusal` identifies which step failed.
When only some email addresses are accepted, the test returns `400`
with `code` set to `some_recipients_refused`. Check `detail` for the addresses.

### Email, Apprise, and Webhooks
- `GET /api/notifications/email` (admin, `settings:read`; `settings:write` also accepted)
  - Returns the saved SMTP configuration with `password` blanked (`""`) and
    `hasPassword` showing whether a password is stored.
- `PUT /api/notifications/email` (admin, `settings:write`)
  - Accepts up to 32 KiB. Sending an empty `password` keeps the saved password
    only when the SMTP host, effective port, and encrypted transport stay the
    same. Changing `server`, `port`, or turning off `tls`/`startTLS`
    encryption on an encrypted destination requires entering `password` again
    (`400`). Manual SMTP on port `587` uses STARTTLS (`tls: false`,
    `startTLS: true`) rather than direct TLS (`tls: true`, used on port `465`).
    Omitted `rateLimit`, `tagFilter`, `tagFilterMode`, `minimumSeverity`,
    `subjectPrefix`, `brandName`, and `footerNote` fields are preserved.
    Omitting `enabled` turns email delivery off, so send it every time.
    Organization administrators without instance authority receive `403` for
    SMTP hosts excluded by tenant outbound policy.
- `GET /api/notifications/apprise` (admin, `settings:read`; `settings:write` also accepted)
  - Returns the saved Apprise configuration with `apiKey` blanked (`""`) and
    `hasApiKey` showing whether a key is stored. For a token without
    `settings:write`, `targets`, `serverUrl` and `configKey` are masked too.
- `PUT /api/notifications/apprise` (admin, `settings:write`)
  - Accepts up to 64 KiB. Sending an empty `apiKey` keeps the saved key only
    when `serverUrl` keeps the same HTTP origin and `skipTlsVerify` is not newly
    enabled. Changing the server or turning off certificate verification
    requires entering `apiKey` again (`400`). Omitted `minimumSeverity` is
    preserved, but omitting `enabled` turns Apprise off. Adding or changing Apprise command-line targets (`mode: "cli"`)
    requires an instance administrator (`403` otherwise).
- `GET /api/notifications/webhooks` (admin, `settings:read`; `settings:write` also accepted)
  - Masks stored `headers`, `customFields`, and `signingSecret` values as
    `***REDACTED***` in list, create, and update responses. For a token without
    `settings:write`, `url` keeps only its scheme and host, and `template` is
    masked. An address that contains the mask is refused with `400` when saved.
- `POST /api/notifications/webhooks` (admin, `settings:write`)
- `PUT /api/notifications/webhooks/<id>` (admin, `settings:write`)
  - Send `"enabled": true` when creating or updating a webhook. Without it, the
    webhook is saved turned off.
  - Sending `***REDACTED***` keeps a saved header, custom field, or signing
    secret value. Keeping saved `headers` or `customFields` requires the webhook
    URL to keep the same HTTP origin (`400` otherwise). `signingSecret` only
    signs the payload and never leaves the server.
- `DELETE /api/notifications/webhooks/<id>` (admin, `settings:write`)
- `POST /api/notifications/webhooks/test` (admin, `settings:write`)
  - Tests the webhook configuration sent in the body (the same fields as
    create: `name`, `url`, `service` and so on), saved or not. Include the saved
    webhook's `id` to have `***REDACTED***` values filled in from it. To test a saved webhook, send
    `{"method":"webhook","webhookId":"<id>"}` to `POST /api/notifications/test`.
    Delivery errors and non-2xx webhook responses return `400` with JSON
    `error`, optional `detail`, and the queue classifier's `failureClass`.
    Webhook tests use the same optional `connectionIssue` as a saved destination test.
- `GET /api/notifications/webhook-templates` (admin, `settings:read`; `settings:write` also accepted)
- `GET /api/notifications/webhook-history` (admin, `settings:read` or `settings:write`). Lists the last 100 attempts to send alerts to webhooks since Pulse started, one entry for each attempt. Tests are not listed. A token without `settings:write` sees only the scheme and host of each address, including inside `errorMessage`.
- `GET /api/notifications/email-providers` (admin, `settings:read`; `settings:write` also accepted)

Email and webhook configurations accept optional `tagFilter` (an array of
resource-tag strings) and `tagFilterMode` (`"all"` or `"any"`). An omitted
field is preserved on update; an empty `tagFilter` clears routing and restores
delivery for all resources.

- `GET /api/notifications/health` (admin, `settings:read`; `settings:write` also accepted)
  - Queue health is `healthy` when no terminal failure or unsettled obligation
    exists, `degraded` whenever any retained `failed` or `dlq` delivery exists
    or a delivery is still being retried after four failed attempts,
    and `unavailable` when queue state, saved notification configuration
    (`notification_configuration_unavailable`), storage bootstrap
    (`notification_storage_bootstrap_unavailable`), unsettled storage writes
    (`notification_storage_unsettled`), or alert occurrence state
    (`occurrence_lifecycle_unavailable`) cannot be verified. The first three
    failed attempts of a delivery do not degrade health.
  - `queue.retrying` counts the `pending` and `sending` deliveries that already
    failed at least four times (reason code `deliveries_retrying`).
  - `queue.attention_required` counts retained `failed`, `dlq`, `retrying`,
    `settlement_pending`, and `occurrence_pending` obligations. `reason_codes`
    identifies those states without exposing notification content. Counts are
    retention-bounded (`completed_retention_days`: 7 for sent, failed, and
    cancelled rows, and `dead_letter_retention_days`: 30 for dead-letter rows).
  - Includes `failure_classes_7d`, `failure_classes_available`, and
    `failure_class_window_days` (7 days) covering `authentication`,
    `rate_limited`, `connectivity`, `tls`, `configuration`, `rejected`,
    `server_error`, and `unknown`. When saved notification configuration is
    unavailable, `email`, `webhooks`, and `apprise` report
    `{"status": "unavailable"}` instead of appearing empty or disabled.

### Audit Webhooks (Pro)
Requires the `audit_logging` capability (included in Pulse Pro, Business, and Enterprise).
- `GET /api/admin/webhooks/audit` (admin, `settings:read` and `settings:write`)
- `POST /api/admin/webhooks/audit` (admin, `settings:write`)
  - Body: `{ "urls": ["https://..."] }`
  - Strict JSON contract: unknown fields and trailing payload are rejected.
  - Maximum `20` webhook URLs per update request.
  - URLs are normalized (trimmed) and duplicate entries are ignored.
  - Endpoint fails closed if URL validation runtime is unavailable.

### Advanced Reporting (Pro)

Requires the `advanced_reporting` capability (included in Pulse Pro, Business, and Enterprise; custom report branding uses `white_label` on Business, Enterprise, or explicitly entitled MSP runtimes). Report generation uses `settings:read`. For single-resource and fleet PDF
narration, an API token also needs `ai:execute` (or full access). Without it,
the report still succeeds with a deterministic summary and no AI provider call;
a single-resource PDF also explains the missing scope. Browser sessions and
server-run schedules keep their existing narration behaviour. AI budgets still
apply. GET and CSV never use AI narration.

- `GET /api/admin/reports/catalog` (admin, `settings:read`)
  - Returns the canonical reporting catalog for the settings surface, including locked-state teaser copy, enabled-surface guidance copy, performance-report options, canonical single-report filename subject, canonical fallback filename date style, and the nested VM inventory export definition.
  - Metadata route: readable without the `advanced_reporting` feature so locked admin surfaces can render the same reporting definition before upsell.
- `POST /api/admin/reports/generate` (admin, `settings:read`)
  - Body fields: `format` (pdf/csv, default `pdf`), `resourceType`, `resourceId`, `metricType` (optional), `start`/`end` (RFC3339, optional; defaults to last 24h), `title` (optional)
  - If `title` is omitted, the backend applies the canonical default title for that resource report.
  - When narration is permitted and Pulse Assistant is configured, the configured AI provider narrates a PDF's executive summary; each narration counts against the AI budget and appears in AI usage. If the call fails, times out or the budget is spent, the PDF falls back to the deterministic summary. CSV output is never narrated. The settings UI uses this method.
  - API-token callers also need the `ai:execute` scope for AI narration. With only `settings:read` the report is still produced, with the deterministic summary and a note saying why.
- `GET /api/admin/reports/generate` (admin, `settings:read`)
  - Takes the same fields as query params and returns the same report, except that it never calls an AI provider: a PDF carries the deterministic summary and a note saying AI narration needs `POST`. Other methods return `405` with `Allow: GET, POST`.
- `POST /api/admin/reports/generate-multi` (admin, `settings:read`)
  - Body fields: `resources` (1-50 entries of `{resourceType,resourceId}`), `format`, `metricType` (optional), `start`/`end` (RFC3339, optional; defaults to last 24h), `title` (optional)
  - If `title` is omitted, the backend applies the canonical default fleet report title.
  - AI narration of the fleet summary follows the same rule as single reports: API-token callers need `ai:execute`, otherwise the deterministic summary is used. CSV output is never narrated.
- `GET /api/admin/reports/inventory/vms/export` (admin, `settings:read`)
  - Query params: `format` (`csv` only; optional and defaults to `csv`)
  - Exports the current fleet-wide VM inventory as spreadsheet-friendly CSV using the canonical runtime model.
- `GET /api/admin/reports/schedules` (org admin, `settings:read`, `advanced_reporting`)
  - Lists saved report schedules for the active organization along with `delivery_checks` (`ready`, `message`) for each schedule.
- `POST /api/admin/reports/schedules` (org admin, `settings:write`, `advanced_reporting`)
  - Creates a report schedule in the active organization and returns `201`. Enabled email schedules require enabled, valid SMTP configuration and at least one recipient (`400 email_not_ready` otherwise).
- `PUT /api/admin/reports/schedules/{id}` (org admin, `settings:write`, `advanced_reporting`)
  - Updates a report schedule while preserving server-owned run state (`last_run_status`, `last_error`, `last_report_path`, `last_success_at`) and cancelling any pending automatic retry.
- `DELETE /api/admin/reports/schedules/{id}` (org admin, `settings:write`, `advanced_reporting`)
  - Deletes the named report schedule.
- `POST /api/admin/reports/schedules/{id}/run` (org admin, `settings:write`, `advanced_reporting`)
  - Runs the schedule immediately. Pass `?retry=true` to retry the saved window of a `failed`, `retrying`, or `unconfirmed` run.
  - Returns `409 schedule_running` if a run is already in progress, `409 retry_unavailable` if `?retry=true` has no retryable saved window, `200` on `ok`, `202` on `retrying`, `502` on `unconfirmed`, or `500` on `failed`.

Schedule kinds and delivery rules:
- `kind` must be `resources` (default, PDF or CSV for 1-50 explicit resources or tags), `vm_inventory` (CSV only for all VMs in the organization, with no resource or tag filters), `backup_health` (PDF or CSV for VMs and system containers over completed calendar periods, with optional resource/tag filters, explicit `complete`, `incomplete`, `not_observed`, or `unavailable` history coverage, and a Pulse Pro runtime for rendering), or `patrol_digest` (weekly, email-only, format `email`, fleet-wide summary with no file written to disk).
- `cadence.type` must be `monthly` (`day_of_month` 1-28) or `weekly` (`weekday`), with `HH:MM` `time` and a valid IANA `timezone`. Missed occurrences within `24h` run automatically while older missed runs are skipped.
- File-backed schedules save under `reports/generated/` (default retention `12` files per schedule) and support `email` or `disk` delivery. Email attachments are capped at `15 MiB` (disable `attach` to send a saved-path notice instead). Running an email schedule checks SMTP before generating or saving a file.
- Transient email delivery failures retry automatically up to `3` attempts (`1m`, then `5m`). Uncertain SMTP acceptance sets `last_run_status` to `unconfirmed` (`last_delivery_status: "unconfirmed"`) so an operator can check the recipient before retrying.

Validation and limits:
- `start` and `end` must be RFC3339 when provided.
- Malformed `start`/`end` values, `end` not strictly after `start`, or report windows over 366 days return `400 invalid_time_range`.
- `metricType` must match `[a-zA-Z0-9._:-]+` and be <= 64 chars, otherwise `400 invalid_metric_type`.
- `title` must be <= 256 chars, otherwise `400 invalid_title`.
- Report body max size is 1MB; oversized payloads return `400 body_too_large`.
- Report bodies reject trailing payload and unknown JSON fields with `400 invalid_body`.
- VM inventory export only accepts `csv`.
- Schedule names are required and must be <= 80 chars (`400 invalid_name`).

Common reporting error codes:
- `invalid_format`, `missing_params`, `invalid_resource_type`, `invalid_resource_id`, `invalid_tag`, `resource_not_found`, `inventory_unavailable`
- `invalid_metric_type`, `invalid_title`, `invalid_time_range`
- `no_resources`, `too_many_resources`, `body_too_large`, `invalid_body`
- `invalid_schedule_id`, `invalid_name`, `invalid_kind`, `invalid_scope`, `empty_scope`, `scope_unavailable`
- `invalid_cadence`, `invalid_day_of_month`, `invalid_weekday`, `invalid_time`, `invalid_timezone`
- `invalid_delivery`, `email_not_ready`, `email_configuration_unavailable`, `schedule_not_found`, `schedule_running`, `retry_unavailable`

### Queue and Dead-Letter Tools
- `GET /api/notifications/delivery-log?limit=200` (admin, `settings:read`)
  - Returns recent per-attempt delivery evidence with destination identifiers,
    alert identifiers, outcomes, timestamps, failure classes, and redacted error
    text. Completed attempts are retained for 7 days; dead-letter attempts are
    retained for 30 days, so the response reports both windows explicitly.
  - For a failed attempt with `failureClass` set to `connectivity`, the optional
    `connectionIssue` identifies a name lookup (`dns`), refused connection
    (`refused`), timeout (`timeout`) or interrupted connection (`interrupted`).
  - For a failed email with `failureClass: rejected`, the optional
    `emailRefusal` is `sender`, `recipient` or `message`. Older attempts
    may lack this field. The reply text alone cannot identify the step.
    A recipient refusal followed by a disconnect before the message body
    can include both `emailRefusal: recipient` and `failureClass: connectivity`.
    The retry skips the refused addresses.
  - For `email` and `email_resolved`, `success: true` and `outcome: sent`
    with `failureClass: rejected` mean that only some recipients were
    accepted. Pulse keeps the delivery receipt and won’t retry that message.
  - `limit` defaults to 50 and is capped at 200.
- `GET /api/notifications/queue/stats` (admin, `settings:read` and `monitoring:read`)
  - Returns counts for all rows still retained by the queue. Status counts have
    different retention windows and are not a delivery rate or lifetime total.
- `GET /api/notifications/dlq` (admin, `settings:read` and `monitoring:read`)
  - Returns diagnostic summaries of dead-letter notifications. Optional `limit` is `1` to `1000`. Any other value uses the default of `100`.
- `POST /api/notifications/dlq/retry` (admin, `settings:write`)
  - Body: `{ "id": "<notification id>" }`. Queues that notification to be sent
    again straight away.
- `POST /api/notifications/dlq/delete` (admin, `settings:write`; `DELETE` also accepted)
  - Body: `{ "id": "<notification id>" }`. Marks that queue row `cancelled`
    with the note "Manually deleted from DLQ"; the row is not removed and is
    retained for 7 days like other cancelled rows. The endpoint does not check
    that the row is in the dead-letter queue.
  - Returns `{ "success": true, "message": "Notification deleted from DLQ",
    "id": "<notification id>" }`. An empty or missing `id`, or an invalid JSON
    body, returns `400`. An unknown `id` returns `500`.
- `POST /api/notifications/terminal-failures/retry` (admin, `settings:write`)
  - Returns every retained `failed` or `dlq` delivery to `pending` with a fresh
    retry budget. Existing per-attempt delivery history is preserved.
- `POST /api/notifications/terminal-failures/dismiss` (admin, `settings:write`)
  - Marks every retained terminal delivery `cancelled`, clearing the active
    queue-health warning without deleting delivery history.

### Delivery Rehearsals
- `GET /api/notifications/rehearsals` (org manager or admin, `settings:read` or `settings:write`)
  - Lists recent notification delivery rehearsals for the active organization.
- `POST /api/notifications/rehearsals` (org manager or admin, `settings:write`)
  - Starts a delivery rehearsal against the active organization's saved destinations only. Ad-hoc URLs and credentials are not accepted.
  - Strict JSON body up to 4 KiB: `id` (36-byte unique identifier), `level` (`info`, `warning`, or `critical`), and optional `tags` (up to 32 entries of at most 64 bytes each).
- `GET /api/notifications/rehearsals/{id}` (org manager or admin, `settings:read` or `settings:write`)
  - Returns one delivery rehearsal and its per-destination outcomes.
    A failed attempt can include `connectionIssue` even after a retry is cancelled.
    A rejected email can include the same `emailRefusal` as the delivery log.
    An email check that fails with `reason` set to `some_recipients_refused`
    still allows recovery for the accepted delivery.
- `POST /api/notifications/rehearsals/{id}/recover` (org manager or admin, `settings:write`)
  - Stops pending alerts and sends recovery only to destinations that accepted the alert.

---

## 🚨 Alerts

Alert configuration and history (requires `monitoring:read`/`monitoring:write`).

Scopes apply to API tokens. In a browser or proxy session, every signed-in user
can read these routes and acknowledge, snooze or clear single alerts. Saving
the alert configuration (`PUT /api/alerts/config`), the intent policies
(`PUT /api/alerts/intent-policies`) or the external watchdog
(`PUT /api/alerts/deadman/config`), activating delivery (`POST /api/alerts/activate`)
and deleting alert history (`DELETE /api/alerts/history`) also need an administrator,
with multiple organizations a manager of the organization, or, where RBAC roles are
enforced, a role that grants `write` on `alerts` such as the built-in `operator`
(`403` otherwise). `GET /api/security/status` exposes that exact policy-write check as
`settingsCapabilities.alertPolicyWrite`, separate from notification-destination
management (`/api/notifications/*`, which follows `settingsCapabilities.infrastructureRead`
and `settings:read`/`settings:write`, with queue retry/dismiss requiring instance-admin
`settings:write`).

For planned downtime, use [Resource Maintenance and Operator State](#resource-maintenance-and-operator-state).
For an existing incident whose notifications should be paused without clearing
it, use the snooze and unsnooze endpoints below.

- `GET /api/alerts/config`
- `PUT /api/alerts/config` — replaces only the top-level keys the body
  carries; a key left out keeps its stored value, and the merged config is
  normalized as before. The body must be a JSON object. Groups such as
  `guestDefaults`, `backupDefaults` and `schedule` work the same way inside, so
  `{"guestDefaults": {"cpu": {"trigger": 90, "clear": 85}}}` leaves the memory
  and disk thresholds alone. Send `null` to remove a threshold, or a `trigger`
  of `0` to turn it off. `overrides`, other maps and all lists are replaced
  whole, so send every entry you want to keep. A name Pulse does not know, such
  as `guestDefaults.memroy`, returns `400` and saves nothing.
  Request bodies are limited to 1 MiB, and updates carrying more than 500
  `customRules`, more than 100 `filterConditions.filters` on a custom rule, or
  more than 100 `schedule.escalation.levels` are rejected with `400`.
  To leave guests out of backup alerts only, list their VMIDs in
  `backupDefaults.ignoreVMIDs`, such as `["101"]`. For one resource, set
  `overrides["<metricsTarget.resourceId>"]`, with the ID from `/api/resources`:
  `{"disableConnectivity": true}` stops its powered-off and offline alerts, and
  `{"disabled": true}` stops all its alerts.
- `GET /api/alerts/intent-policies` (`monitoring:read`) - returns the current alert intent-policy document (see [Alert intent policies](#alert-intent-policies))
- `PUT /api/alerts/intent-policies` (`monitoring:write`) - replaces the alert intent-policy document with strict JSON validation (1 MiB limit, unknown fields rejected) and optimistic-concurrency `revision` checks (`409` on conflict)
- `POST /api/alerts/intent-policies/preview` (`monitoring:read`) - previews how the saved intent policy evaluates a signal without mutating live alert state (64 KiB strict JSON body)
- `POST /api/alerts/backup-preview` (`monitoring:read`) - counts the backup and snapshot alerts that saving the given `backupDefaults` and `snapshotDefaults` (plus optional draft `overrides`, `ignoredGuestPrefixes`, `guestTagWhitelist`, and `guestTagBlacklist`) would raise straight away, as `{ "newAlerts": 24 }`. Already-open alerts and resources suppressed by active maintenance windows or operator monitoring policy are not counted. Omitted optional fields use the saved alert configuration. It saves and sends nothing (1 MiB limit)
- `GET /api/alerts/deadman/config` — returns only whether an external watchdog
  is configured; `pingUrl` is `***REDACTED***` when present and never returns
  the credential-bearing URL
- `PUT /api/alerts/deadman/config` — body `{ "pingUrl": "..." }`; accepts a
  healthchecks-compatible base success URL, `***REDACTED***` to preserve the
  saved value, or an empty string to remove it. Rejects cloud metadata,
  credential, and platform service hosts and addresses (including embedded
  IPv4 transition addresses) and same-host targets with `400`. On hosted
  Pulse Cloud, organization administrators are also held to the tenant
  outbound policy and receive `403` without persisting when saving a
  private-network ping URL. Organization backup imports (`POST /api/config/import`)
  enforce that same tenant outbound policy on `deadMan.pingUrl` and refuse the
  archive with `403` (`Backup not imported.`) before staging anything when it
  targets a blocked address.
- `GET /api/alerts/deadman/status` — live watchdog health, monitor-loop
  progress (or the last poll or agent-intake progress while stalled), sanitized
  delivery failure state, and the most recent restart interruption, never
  including the URL or endpoint fingerprint. `monitor_stalled` also triggers
  (and Pulse sends `/fail`) when a Host, Docker, or Kubernetes agent report
  apply has been running for three minutes with no other apply completing within
  the last three minutes since it started (an older sibling completion expires
  after three minutes so it cannot hide a still-wedged apply indefinitely, while
  an idle intake with no applies in flight is never stalled), whereas one stuck
  agent does not trip it if other agent reports keep completing. It also
  triggers when both ordinary poll cycle slots stay continuously occupied past
  the poll timeout plus the two-minute grace period (even before either cycle
  claims a target or while held in post-planning work), whereas one slow cycle
  or a detached Availability plan alone does not trip it. If an ordinary poll
  cycle panics, it keeps its slot and progress markers occupied until
  synchronous panic-recovery logging returns, so excess ticks skip once both
  slots are full and the same dual-cycle rule still applies. A scheduled poll deferred before execution by a circuit breaker's
  retry deadline keeps its protected retry slot without counting as poll
  progress toward clearing or preventing `monitor_stalled`, while a later
  admitted poll that runs and returns still counts. Removing a claimed target
  also forgets its earlier poll returns immediately, and its retired worker
  cannot vouch for remaining targets or a replacement under the same scheduler
  key when it eventually returns. When monitoring progress recovers after a stall,
  `monitor_stalled` clears immediately and reports `starting` or
  `delivery_failed` if the recovery heartbeat fails. Restart-state checkpoints
  (`alerts/deadman-state.json`) write off the heartbeat sender path so a slow or
  blocked data volume can delay restart-gap bookkeeping (a failed write raises
  a local persistence warning alert) without blocking external heartbeats or
  `/fail` signals, while shutdown drains any pending checkpoint before releasing alert
  projection. Replacing, removing, or
  saving an invalid watchdog URL clears stale `lastSuccessAt` and
  `lastAttemptAt` timestamps immediately while re-saving the same configured URL
  preserves `lastSuccessAt`, and shutdown or configuration changes fence
  superseded cycles from overwriting clean shutdown records or the new
  destination's status.
- `POST /api/alerts/activate` enables notification delivery and sends the open alerts that were never sent, plus every open critical one. Acknowledged alerts are left out. Turning delivery on through `PUT /api/alerts/config` does the same. It is not a maintenance toggle, and there is no matching `/api/alerts/deactivate` endpoint.
- `GET /api/alerts/active` (see [Active alerts](#active-alerts) for live `metricStatus` evaluation fields)
- `GET /api/alerts/delivery-diagnosis?alertIdentifier=<alert-id>` (omit `alertIdentifier` to get the diagnosis array for every active alert)
- `GET /api/alerts/events?alertIdentifier=<alert-id>&type=<event-type,...>&since=<RFC3339>&limit=<n>` - append-only alert event log covering lifecycle transitions and notification decisions, including suppressions with reasons. All parameters are optional, newest first. Responses include `X-Pulse-History-Complete` and `X-Pulse-History-Gap-Revision` headers alongside the event array.
- `GET /api/alerts/history/durability` (`monitoring:read`) - reports alert event-history completeness separately from retained rows (`healthy` and `durability`). Read access never acknowledges a gap.
- `POST /api/alerts/history/durability/acknowledgement` (`monitoring:write`) - strict JSON body up to 4 KiB (`{ "revision": <uint64>, "reason": "<1-1024 bytes>" }`) for the exact inspected gap revision. Records acceptance of missing history facts without claiming recovery or reconstructing events, and returns `409` if history changed or obligations remain unsettled.
- `GET /api/alerts/history` — each entry carries at most one `evidence` envelope, the newest; `operationalRecord.evidenceIds` keeps the full list, and `GET /api/alerts/active` returns an open alert's full evidence
  - Optional parameters: `limit` (defaults to `100`, up to `10000`, and `0` returns everything), `offset`, `startTime` and `endTime` (RFC3339), `severity` (`info`, `warning` or `critical`) and `resourceId`.
- `DELETE /api/alerts/history`
- `GET /api/alerts/incidents?alertIdentifier=<alert-id>` returns the incident for one alert (optional `started_at`, RFC3339, picks an earlier one). `GET /api/alerts/incidents?resource_id=<id>` lists the incidents for a resource (optional `limit`). Without either parameter the request returns `400`.
- `POST /api/alerts/incidents/note` (up to 8 KiB JSON body: `{ "alertIdentifier": "alert-id", "incident_id": "incident-id", "note": "..." }`, requiring `alertIdentifier` or `incident_id` and a non-empty `note`). Signs the note with the authenticated caller and ignores any client-supplied `user` field.
- `POST /api/alerts/bulk/acknowledge` (up to 1 MiB JSON body: `{ "alertIdentifiers": ["alert-id-1", ...] }`, up to 16,384 identifiers). Returns `400` if empty or over the cap. Uses the authenticated caller and ignores any client-supplied `user` field. Unknown identifiers fail per item with `"alert not found"` without repeating unknown IDs in the error text.
- `POST /api/alerts/bulk/clear` (up to 1 MiB JSON body: `{ "alertIdentifiers": ["alert-id-1", ...] }`, up to 16,384 identifiers). Returns `400` if empty or over the cap. Unknown identifiers fail per item with `"alert not found"`.
- `POST /api/alerts/acknowledge` (body: `{ "alertIdentifier": "alert-id" }`)
- `POST /api/alerts/unacknowledge` (body: `{ "alertIdentifier": "alert-id" }`)
- `POST /api/alerts/snooze` (body: `{ "alertIdentifier": "alert-id", "until": "RFC3339 timestamp" }`; pauses delivery and escalation for up to 30 days while monitoring continues)
- `POST /api/alerts/unsnooze` (body: `{ "alertIdentifier": "alert-id" }`; resumes normal policy without resolving the incident)
- `POST /api/alerts/clear` (body: `{ "alertIdentifier": "alert-id" }`)

### Active alerts
`GET /api/alerts/active`

Returns the JSON array of currently open alerts for the active workspace,
including each alert's full `evidence` array. Requires a signed-in session or
an API token with `monitoring:read` sent from a private header file as in
[Authentication](#-authentication), never in a command line or URL. Keep saved
responses private because they contain resource names, node identifiers, and
alert messages.

For an already-open threshold alert, live reevaluation fields help separate
rule evaluation from polling and notification delivery:

- **`id` and `startTime`**: match both fields when comparing two snapshots,
  because a later firing of the same rule can reuse `id`.
- **`lastSeen`**: timestamp of the latest reading that met the alert trigger.
- **`metricStatus`**: live in-memory evaluation state for an open threshold
  alert (`phase` is `breaching`, `latched`, or `recovering`, with `value`,
  `observedAt`, `trigger`, `recovery`, and `lastBreachAt`). Advancing
  `metricStatus.observedAt` across two readings shows Pulse evaluated that rule
  again even when `value` stayed between `trigger` and `recovery` and
  `lastSeen` did not move.

`metricStatus` is volatile and stripped from durable alert snapshots, so it is
absent right after a Pulse restart until the next evaluation runs. Non-threshold
alerts and older builds also omit it. An absent field or failed request is not
an empty alert list and does not establish whether rules ran or notifications
were delivered. See
[checking alert reevaluation](ALERTING.md#check-whether-an-open-threshold-alert-was-reevaluated)
for the read-only comparison procedure.

### Alert intent policies
`GET /api/alerts/intent-policies`, `PUT /api/alerts/intent-policies`, and `POST /api/alerts/intent-policies/preview`

Alert intent policies control grace windows, operator-state suppression
(maintenance, retired, muted, expected offline), and backup-aware offline
deferral across **Alerts → Thresholds**.

- **Document fields (`GET` / `PUT /api/alerts/intent-policies`):**
  - `schemaVersion` (currently `1`), `revision` (non-negative integer),
    `updatedAt`, `defaults`, `resourceTypes`, and `resources`.
  - Each scope maps signal keys to a rule: `*` (default, with `default` and
    `_default` normalized to `*`), `state.offline`, `incident.availability`, or
    `metric.<name>`.
  - Each rule accepts optional `graceSeconds` (`0` to `2592000`, i.e., 30 days),
    `honorOperatorState` (boolean, factory default `true`), and `backupOffline`
    (allowed only on `state.offline` or `*`: `enabled`, `postGraceSeconds` `0`
    to `2592000`, and `maxDeferralSeconds` `1` to `2592000` when `enabled` is
    `true`).
  - Precedence resolves from `defaults` → `resourceTypes` → `resources`, with an
    exact signal overriding `*` at each level (falling back to legacy per-metric
    time thresholds for `metric.*` grace when no explicit intent rule sets it).
  - `PUT` requires matching the server's current `revision` (returning `409` on
    a stale revision), increments `revision` on save, rejects bodies over 1 MiB
    or unknown JSON fields (`400`), and rolls back the in-memory policy if
    persistence fails (`500`).
- **Preview (`POST /api/alerts/intent-policies/preview`):**
  - Evaluates the **saved** policy without mutating live alert state (unsaved
    edits in **Alerts → Thresholds** are not reflected until saved) and rejects
    bodies over 64 KiB or unknown JSON fields (`400`).
  - Request body: required `resourceId`, `resourceType`, `signal`, and
    `conditionActive` (boolean), plus optional `firstMatchedAt`, `backupActive`,
    and `backupObservedAt`.
  - Response body: `status` (`clear`, `expected_transient`, `pending_grace`, or
    `would_activate`), `reason` (such as `condition_clear`,
    `operator_maintenance`, `operator_retired`, `operator_muted`,
    `operator_expected_offline`, `backup_active`, `backup_grace_cap_exceeded`,
    `grace_period`, or `eligible`), `effective` (`graceSeconds`,
    `honorOperatorState`, `backupOffline`, `sources`, `explicit`), optional
    timing fields (`firstMatchedAt`, `eligibleAt`, `hardCapAt`,
    `remainingSeconds`), active `contexts` (`operator_state`, `backup`), and
    `warnings` (for example, `incident.availability` warns that availability
    probe failure thresholds are evaluated before alert grace).

---

## 🛡️ Security

### Security Status
`GET /api/security/status`
Returns authentication status and posture in three tiered `detailLevel` views:
- `public` (unauthenticated): returns only login-discovery fields (`hasAuthentication`, `requiresAuth`, `ssoEnabled`, `hideLocalLogin`, `ssoProviders`, and `presentationPolicy`). `Authorization: Bearer` and query-string tokens are intentionally ignored here. Only a browser session cookie, proxy authentication, or `X-API-Token` elevates detail.
- `authenticated` (signed-in non-admin or token without admin and `settings:read`): adds `currentUsername`, proxy and SSO session fields, `tokenScopes`, `sessionCapabilities`, and `settingsCapabilities`, while omitting deployment and security posture flags.
- `privileged` (admin with `settings:read`): adds security posture flags (`apiTokenConfigured`, `apiTokenHint`, `exportProtected`, `unprotectedExportAllowed`, `configuredButPendingRestart`, `hasAuditLogging`, `credentialsEncrypted`, `hasHTTPS`, `clientIP`, `isPrivateNetwork`, `isTrustedNetwork`, `publicAccess`, `authUsername`, `authLastModified`, and `agentUrl`).

`settingsCapabilities` mirrors the backend route guards so UI and API clients can discover what the active session or token is allowed to reach without probing protected routes:
- **Org-bound settings (`infrastructureRead`, `availabilityRead`, `reportingRead`):** true for an instance administrator (or API token) with `settings:read`, or for an organization owner/admin in an org-scoped session (`reportingRead` also requires `read` on `nodes`).
- **Instance administration (`diagnosticsRead`, `systemLogsRead`, `systemSettingsRead`, `pulseIntelligenceRead`, `discoveryRead`, `billingAdmin`):** restricted to instance administrators with the matching token scopes (`settings:read` for read surfaces, `read` on `settings` for `pulseIntelligenceRead`, `settings:read` + `settings:write` for `discoveryRead` on `GET`/`POST /api/discover`, and an instance-admin session or proxy admin for `billingAdmin`).
- **Alert-policy writes (`alertPolicyWrite`):** mirrors `requireAlertPolicyManager` + `monitoring:write` on `PUT /api/alerts/config`, `PUT /api/alerts/deadman/config`, `PUT /api/alerts/intent-policies`, `POST /api/alerts/activate`, and `DELETE /api/alerts/history`. It admits instance administrators, organization owners/admins, browser/proxy users with an explicit RBAC `write` grant on `alerts` (such as the built-in `operator` role), and API tokens with `monitoring:write` (separately from `/api/notifications/*`).
- **Delegated operational actions (`patrolRun`, `actionApprove`):** `patrolRun` mirrors instance-admin + `ai:execute` on `POST /api/ai/patrol/run` (rejecting org-bound tokens). `actionApprove` mirrors `actions:approve` / RBAC `approve` on `actions` for `/api/ai/approvals` and `/api/actions/pending`.

### Change Password
`POST /api/security/change-password`
```json
{ "currentPassword": "old-pass", "newPassword": "new-pass" }
```
The new password works immediately, and that user's browser sessions are signed
out. The response includes a restart notice.

Token management is instance administration, so a token bound to a tenant
organization gets `403` on these routes. Among the tokens that remain,
API-token callers manage only the tokens in their own organizations: every
organization a target token is bound to must be one the caller is bound to.
Tokens from other organizations are left out of the list and answer `404` on
read, edit, delete and rotate. Only an instance-wide token (full access, bound
only to the default organization) can create, edit, rotate or delete another
instance-wide token. Browser sessions are not limited this way.

### Token lifetime

For temporary access, add `"expiresIn": "24h"` to the create request below.
The value is a duration such as `1h` or `24h`, with a minimum of `1m`.
Use hours for days (`168h`), not `7d`. Invalid or shorter durations return `400`.

Omitting `expiresIn`, sending `null` or an empty string creates a token
with **no expiry**. Choose a lifetime to suit the job. Editing a token does not
change its expiry, and rotation keeps the original [expiry](#checking-a-saved-tokens-expiry) rather than starting
a new lifetime.

An API token cannot create a token that outlives it. When the caller expires,
the new token expires no later, and `record.expiresAt` shows the time. An expiring
token gets `403` when it rotates, or adds scopes to, a token that outlives it, and
when it calls `regenerate-token`. Tokens in agent install commands keep working
after the token that requested them expires.

### List API Tokens
`GET /api/security/tokens` (admin, `settings:read`)

### Get API Token
`GET /api/security/tokens/<id>` (admin, `settings:read`)
Returns metadata for a single configured API token without its raw secret, or `404` when the token does not exist or falls outside the caller's organization bindings.

### Create API Token
`POST /api/security/tokens` — Missing/`null` `scopes` requests full access (`*`). `[]` returns `400`. [Optional expiry](#token-lifetime).
```json
{ "name": "ansible-script", "scopes": ["monitoring:read"] }
```

### Setup Keys
From v6.13.0, a setup key lets an AI assistant or a script set Pulse up without
full access. Earlier versions refuse the scope with `400`. The key has
`setup:assist` as its only scope, and must expire within 24 hours:
```json
{ "name": "AI setup", "scopes": ["setup:assist"], "expiresIn": "24h" }
```

It can read what Pulse monitors and its settings, connect new systems, make
agent install commands, add availability checks and webhooks, send test
notifications, change alert settings and activate alerts. In system settings it
can change only `webhookAllowedPrivateCIDRs`.

Start with these reads: `/api/resources` and `/api/agent/fleet-context` for what
Pulse monitors, `/api/connections` for how it is connected,
`/api/recovery/postures` for backups, `/api/agent/metric-history` for past
readings, `/api/alerts/config` and
`/api/alerts/active` for alerts, and `/api/notifications/webhooks`,
`/api/notifications/email` and `/api/notifications/apprise` for where they go.

Connect Proxmox with `POST /api/config/nodes` and an API token made on Proxmox
for Pulse. An agent installed with a setup key reports its machine, but does not
connect Proxmox by itself. Adding a cluster member that Pulse already monitors
returns `409`.

Every other request returns `403` with code `setup_key_not_allowed`. That
includes changing or deleting a connection, check or webhook, making a Proxmox
setup script, creating other tokens, exporting the configuration, updating Pulse, changing AI settings and
enabling agent commands. A setup key can be renamed, but its scope can't change.
Systems and agents it connected keep working after it expires.

### Edit API Token
`PATCH /api/security/tokens/<id>`
```json
{ "scopes": ["monitoring:read", "settings:read"] }
```

Send `name`, `scopes` or both. Sending neither returns `400`. A rename keeps
scopes when `scopes` is omitted or `null`. Blank names, empty or unknown scopes,
or mixing `*` with other scopes return `400`. API-token callers
must hold every existing scope, also for a rename, and every requested scope. Changes apply on the token's next
request. ID, secret, expiry and organization bindings stay unchanged.

### Rotate API Token
`POST /api/security/tokens/<id>/rotate`

Replaces one token with a new one and returns `{ "token": "raw-token", "record": { ... } }`
(the raw token is [shown once](#when-a-token-change-times-out)). The new token keeps the old one's name, scopes,
organization bindings, metadata and expiry, and the old token stops working.
API-token callers must hold every scope on the target token.

### Revoke Token
`DELETE /api/security/tokens/<id>`

Revokes an API token immediately and returns `204`. API-token callers must hold
every scope on the target token. When a commands-enabled agent reinstall is
refused because an older unexpired token is still bound to the same agent ID
under exclusive ownership, the server warning logs `bound_by_token_ids` and
`bound_by_token_names` (never raw secrets). Revoke the superseded token with
`DELETE /api/security/tokens/<id>` (or in **Settings → Security → API Access**)
instead of reinstalling again so the running agent is admitted on its next
reconnect.

### Validate API Token (admin session or `settings:write` token)
`POST /api/security/validate-token`

The request body contains a secret. Use the [private JSON body recipe](#private-json-request-bodies)
above; do not paste the token into a shell command.

Returns `{ "valid": true, "message": "Token is valid" }` for a known, unexpired token. An unknown or expired token returns HTTP 200 with `"valid": false` and `"message": "Token is invalid"`. An empty `token` returns HTTP 400 with `"valid": false` and `"message": "Token is required"`. When no API tokens are configured, the response is HTTP 200 with `"valid": false` and `"message": "API token authentication is not configured"`. API-token callers need the `settings:write` scope; a token without it gets HTTP 403. Non-admin proxy-auth callers get HTTP 403. Requests over the rate limit get HTTP 429. A successful validation updates the token's last-used time. This endpoint is not gated by the Pro audit licence.

### Recovery sessions (direct loopback)

`GET /api/security/recovery` and `POST /api/security/recovery` are advanced
recovery operations, not password reset or a server-wide authentication switch.
For a forgotten password, use [local administrator recovery](TROUBLESHOOTING.md#i-forgot-my-password);
for a temporary lockout, use the separate reset-lockout operation below.

Direct loopback requests are admitted; forwarded requests do not count as
direct loopback. Being on loopback is not enough to recover access: the token
is written to the Pulse data directory, so only someone who can read that
directory can use it. The endpoint also accepts a single-use `X-Recovery-Token`
bound to the IP that generated it. Token admission does **not** make the
resulting recovery session usable remotely or through a reverse proxy.

For POST, send the chosen `action` in the JSON body:

| Action | Effect |
|---|---|
| `generate_token` | Direct loopback only. Writes a token to `.recovery_token` in the Pulse data directory, readable by its owner only, and never returns it in the response. The token is valid for 15 minutes by default. An integer `duration` from 1 to 60 selects its lifetime in minutes. It does not create a browser session. |
| `disable_auth` | Despite its legacy name, creates a recovery session for the requesting client, using its session cookie. Requires the token as `X-Recovery-Token`, including from loopback. It does not remove configured authentication or unlock other clients. The session is usable only on matching direct loopback requests. |
| `enable_auth` | Clears the requesting client's session. It does not reset a password, revoke other clients' sessions or change IdP access. |

GET returns `recovery_mode` for the requesting client's matching recovery
session, not a global authentication state. **A valid supplied recovery token
is consumed at admission**, including by GET or a request that later fails
validation. Do not use one as a status probe or blindly repeat an uncertain POST.

A successful curl request does not unlock a separate browser. Do not transfer
session cookies between clients or paste recovery tokens into command arguments,
URLs or reports. See [Recovery Mode](TROUBLESHOOTING.md#recovery-mode) for the
boundary and safer login-recovery path; keep any working administrator session.

### Reset Account Lockout (Admin or settings:write token)
`POST /api/security/reset-lockout` (admin, `settings:write`)
```json
{ "identifier": "admin" }
```
Callers need an admin session, or an API token with the `settings:write` scope; a token without that scope gets `403` with `error: "missing_scope"`. Identifier can be a username or IP address. An empty identifier returns `400 missing_identifier`. Success returns `{ "success": true, "message": "Lockout reset for admin" }`.

### Regenerate API Token (Admin)
`POST /api/security/regenerate-token` (admin, `settings:write`)

Replaces every stored API token with one new full-access token. All other
tokens stop working. An API token may call this only if it has full-access
scope (`*`), has no expiry and is not bound to a non-default organization. Any other token
gets `403`, and should use `POST /api/security/tokens/{id}/rotate` to replace
just itself.

Returns the new raw token (shown once) and updates stored hashes:
```json
{
  "success": true,
  "token": "raw-token",
  "deploymentType": "systemd",
  "requiresRestart": false,
  "message": "New API token generated and active immediately! Save this token - it won't be shown again."
}
```

---

## 🧾 Audit Log (Pro)

These endpoints require admin access, audit-log read permission, the `audit:read` scope, and the `audit_logging` capability (included in Pulse Pro, Business, and Enterprise). On Community (no `audit_logging` license), these endpoints return HTTP 402 Payment Required with `error: "license_required"` and `feature: "audit_logging"` before any events are read.

### List Audit Events
`GET /api/audit?limit=100&event=login&user=admin&success=true&startTime=2024-01-01T00:00:00Z&endTime=2024-01-31T23:59:59Z`

Query parameters: `limit` (positive integer, default `100`, capped at `1000`), `offset` (non-negative integer, default `0`), `event`, `user`, `success` (`true` or `false`), and RFC3339 `startTime`/`endTime` (`startTime` must be strictly before `endTime`). Malformed query encoding returns HTTP 400 (`invalid_query`), and repeating any query parameter returns HTTP 400 (`ambiguous_query`). When SQLite storage is busy after internal retries, this endpoint returns HTTP 503 (`audit_store_busy`) with `Retry-After: 2`. When persistent audit storage is unavailable, it returns HTTP 503 (`audit_store_unavailable`).

Response:
```json
{
  "events": [
    {
      "id": "6b3c9c3c-9a2f-4b3c-9a3b-3d0e8c5c5d45",
      "timestamp": "2024-01-12T10:15:30Z",
      "event": "login",
      "user": "admin",
      "ip": "198.51.100.10",
      "path": "/api/login",
      "success": true,
      "details": "Successful login",
      "signature": "..."
    }
  ],
  "total": 1,
  "persistentLogging": true
}
```

### Verify Audit Event Signature
`GET /api/audit/<id>/verify`

Event IDs must match `[a-zA-Z0-9_-]` and be at most 64 characters (otherwise HTTP 400 `invalid_id`). Returns HTTP 404 (`not_found`) when the event ID does not exist, HTTP 200 with `"available": false` if persistent audit storage is not active, and HTTP 503 (`audit_store_busy` with `Retry-After: 2` or `audit_store_unavailable`) on storage contention or failure.

Response:
```json
{
  "available": true,
  "verified": true,
  "message": "Event signature verified"
}
```

### Export Audit Events
`GET /api/audit/export?format=json&verify=true&event=login&startTime=2024-01-01T00:00:00Z&endTime=2024-01-31T23:59:59Z`

Accepts `event`, `user`, `success`, `startTime`, `endTime`, `format` (`json` default or `csv`), and `verify=true`. Ignores list pagination (`limit`/`offset`). Rejects malformed query encoding (`invalid_query`), repeated query parameters (`ambiguous_query`), invalid filters, or selections above `10000` events (`400 export_too_large`). Returns `Content-Disposition: attachment; filename=audit-log-<timestamp>.<ext>` and `X-Event-Count`. JSON is lossless, while CSV prefixes text fields starting with leading spreadsheet formula or control characters with `'`. Returns HTTP 501 (`export_unavailable`) when persistent audit storage is unavailable.

### Audit Summary
`GET /api/audit/summary?verify=true&event=login&startTime=2024-01-01T00:00:00Z&endTime=2024-01-31T23:59:59Z`

Accepts `event`, `user`, `startTime`, `endTime`, and `verify=true` (adds `invalid_signature_count` for signed events whose signature fails verification). Ignores `success` and list pagination, enforces the same `10000`-event cap (`400 export_too_large`), and returns HTTP 501 (`summary_unavailable`) when persistent audit storage is unavailable.

### Unified Resource Audit History
- `GET /api/audit/actions` (optional `resourceId`, `since`/`startTime` RFC3339, `limit` default `100`, cap `1000`): lists canonical unified-resource action audits.
- `GET /api/audit/actions/{id}/events` (`id` matching `[a-zA-Z0-9_-]`, max 64 chars, optional `since`/`startTime`, `limit` default `100`, cap `1000`): lists lifecycle events for one action.
- `GET /api/audit/exports` (optional `since`/`startTime`, `limit` default `100`, cap `1000`): lists unified-resource export audit records.

These routes return HTTP 503 (`audit_unavailable`) when the unified resource audit store is unavailable. See [Audit Logging](AUDIT_LOGGING.md) for safe querying, storage paths, and signature recovery.

### Bootstrap Token Validation (Public)
`POST /api/security/validate-bootstrap-token`

Provide the token via header `X-Setup-Token` or JSON body:
```json
{ "token": "bootstrap-token" }
```

Returns `204 No Content` on success, `400` without a token, `401` for a wrong
token and `409` when no bootstrap token is available, for example after setup.

### Quick Security Setup (Public, bootstrap token required)
`POST /api/security/quick-setup`

Requires a valid bootstrap token (header `X-Setup-Token`) or an authenticated session.
When authentication is already configured, a request that would change credentials
(`force: true`) from an API token needs an instance-wide full-access token without an
expiry, and any other token gets `403`. Rotating administrator credentials invalidates existing
administrator sessions immediately.

```json
{
  "username": "admin",
  "password": "StrongPass!1",
  "apiToken": "<48 hex characters>",
  "enableNotifications": false,
  "darkMode": false,
  "force": false,
  "setupToken": "optional-bootstrap-token"
}
```

`apiToken` is the secret itself, not a name: it becomes a full-access API token.
Generate it (`openssl rand -hex 24`). A token shorter than 32 characters gets
`400`. [Scripted setup](INSTALL.md#scripted-setup-no-browser) shows the whole
first run.

When password sign-in is already configured and `force` is not `true`, nothing
changes and the response is `200` with `"skipped": true`. Otherwise, setup
replaces every existing API token with the one you send.

### Apply Security Restart (Systemd Only)
`POST /api/security/apply-restart`
Applies auth changes by restarting the service on systemd deployments (non-systemd deployments return HTTP 200 with `"success": false` instead of restarting). When authentication is configured, requires admin access and `settings:write` (non-admin proxy-auth callers get `403`). Before authentication is configured, requires a valid bootstrap token in `X-Setup-Token` (rate-limited with `429` and `Retry-After`, returning `503` if no bootstrap token is available and `401` if invalid).

---

## ⚙️ System Settings

### Get Settings
`GET /api/system/settings` (instance admin, `settings:read`)
Retrieves current system settings alongside `envOverrides` (a map of settings locked by environment variables, including `autoUpdateEnabled` and `PULSE_DISABLE_AUTO_UPDATE` when `PULSE_DISABLE_AUTO_UPDATE` is active) and `autoUpdateCapability`:
- `supported` (boolean) and `previewSupported` (boolean): whether this installation can perform unattended host updates on `stable` and `rc` (Preview) channels.
- `mechanism`: `"systemd_timer"` on Community systemd/Proxmox VE installs or `"in_app"` on compiled Pulse Pro systemd/Proxmox VE installs. It is also present when `supported` is `false` for `"binary_not_writable"`, `"pro_not_activated"`, `"timer_not_installed"`, `"timer_disabled"`, or `"helper_missing"`, and omitted for `"env_disabled"`, `"source_build"`, `"docker"`, and `"unsupported_deployment"`.
- `reason` (when `supported` is `false`): `"env_disabled"` (`PULSE_DISABLE_AUTO_UPDATE`), `"source_build"`, `"docker"`, `"pro_not_activated"`, `"binary_not_writable"`, `"unsupported_deployment"`, `"timer_not_installed"`, `"timer_disabled"`, or `"helper_missing"`.
- `previewReason` (when `supported` is `true` and `previewSupported` is `false`): `"helper_outdated"` (the installed `pulse-auto-update.sh` helper lacks `PULSE_AUTO_UPDATE_CHANNELS="stable rc"`).

Auto-update consent fields returned on `GET` (the two consent fields are omitted when `false`) and accepted on `POST` are normalized on read and write so dormant configurations never self-activate:
- `autoUpdateEnabled` (boolean): effective unattended-update state. Forced `false` whenever `PULSE_DISABLE_AUTO_UPDATE` is set (`1`, `true`, or `yes`).
- `autoUpdatePreviewConsent` (boolean): `true` only when `updateChannel` is `"rc"`, `autoUpdateEnabled` is `true`, and Preview opt-in was explicitly supplied (also forced `false` on Pulse Pro unless `autoUpdateProConsent` is `true`).
- `autoUpdateProConsent` (boolean): `true` only on compiled Pulse Pro builds when `autoUpdateEnabled` is `true`, explicit Pro opt-in was supplied, and `PULSE_DISABLE_AUTO_UPDATE` is not set.

### Update Settings
`POST /api/system/settings/update` (instance admin, `settings:write`)
Updates provided system settings fields (partial JSON patch). Requires instance admin + `settings:write`.
- `discoveryConfig` uses camelCase names here (`environmentOverride`, `subnetBlocklist`), not the snake_case names that `GET` returns. A snake_case name returns HTTP `400`.
- An unknown setting name returns HTTP `400` (`validation_error`) and saves nothing. `envOverrides` and `autoUpdateCapability` from `GET /api/system/settings` are ignored.
- Environment-locked fields return HTTP `409` with error code `env_locked` before any part of the patch is persisted:
  - `autoUpdateEnabled: true` when `PULSE_DISABLE_AUTO_UPDATE` (or `envOverrides.autoUpdateEnabled`) is active.
  - `telemetryEnabled` when `PULSE_TELEMETRY` or `DO_NOT_TRACK` locks it.
  - `allowedOrigins` when changed while `ALLOWED_ORIGINS` locks it (unchanged values are accepted without copying into `system.json`).
- Including `enableProxmoxGuestDockerInventory` (with any value) while `PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY` locks it returns HTTP `400` (`env_override`).
- `addedPages` (object) takes `patrol` and `summary`, each `true` to show that page in the navigation or `false` to leave it out. Pages it does not name keep their value, and an unknown page returns HTTP `400`.
- Sending `autoUpdateEnabled: true` on `updateChannel: "rc"` without `autoUpdatePreviewConsent: true` (or on Pulse Pro without `autoUpdateProConsent: true`) normalizes `autoUpdateEnabled` back to `false`.

### Legacy System Settings (Read Only)
`GET /api/config/system` (instance admin, `settings:read`)
Legacy system settings endpoint (read-only, `GET` only).

### Runtime Display Defaults
`GET /api/runtime/display` (authenticated, `monitoring:read`)

Returns a narrow presentation-only whitelist of effective display defaults (`theme`, `fullWidthMode`, `disableDockerUpdateActions`, `telemetryEnabled`, `reduceProUpsellNoise`, `pvePollingInterval` in seconds, `awaitingFirstSystem`, which is `true` on a new install until it has something to monitor, and `addedPages`, which says for each optional page of an install that started simple whether it has been added, and is empty where every page shows) so non-admin viewers and `monitoring:read` tokens can render the authenticated shell and read-only polling cadence without instance-admin `settings:read` access to `GET /api/system/settings`. Effective environment overrides (`PULSE_DISABLE_DOCKER_UPDATE_ACTIONS`, `PVE_POLLING_INTERVAL`, and telemetry overrides) win over persisted values. Methods other than `GET` return `405` (`method_not_allowed`).

### Telemetry Preview & Install ID Reset
- `GET /api/system/settings/telemetry-preview` (instance admin, `settings:read`): returns `{ "enabled": <bool>, "payload": <heartbeat> }` with the exact pseudonymous heartbeat payload Pulse would send under the current runtime telemetry configuration (`503` `telemetry_unavailable` when telemetry preview is unavailable, `500` `telemetry_preview_failed` on error, `405` `method_not_allowed` for non-GET).
- `POST /api/system/settings/telemetry-reset-id` (instance admin, `settings:write`): rotates the local telemetry install ID immediately and returns the refreshed `{ "enabled": <bool>, "payload": <heartbeat> }` preview (`503` `telemetry_unavailable` when telemetry reset is unavailable, `500` `telemetry_reset_failed` on error, `405` `method_not_allowed` for non-POST).

### Toggle Mock Mode
- `GET /api/system/mock-mode` (instance admin, `settings:read`)
- `POST /api/system/mock-mode` (instance admin, `settings:write`)
- `PUT /api/system/mock-mode` (instance admin, `settings:write`)

Enable or disable mock data generation (dev/demo only).

### SSH Config (Temperature Monitoring)
`POST /api/system/ssh-config`
Writes the SSH config used for temperature collection. Requires admin + `settings:write`. Setup tokens are not accepted. Only `Host`, `HostName`, `ProxyJump`, `User`, `IdentityFile` and `StrictHostKeyChecking` are allowed, with plain host, user and path values.

### Verify Temperature SSH
`POST /api/system/verify-temperature-ssh`
Tests SSH connectivity for temperature collection. Requires admin + `settings:write`. Setup tokens are not accepted.

### Scheduler Health
`GET /api/monitoring/scheduler/health` (also accepts `HEAD`)

Returns a read-only snapshot of scheduled polling for the active workspace,
including queue backlog, circuit breakers, dead-letter tasks and per-connection
poll outcomes. Requires a signed-in browser session or an API token with
`monitoring:read`. Other tokens receive HTTP `403`. For automated requests, send the token
from a private header file as in [Authentication](#-authentication), never in a
command line or URL, and keep the saved JSON private because it contains
infrastructure names, addresses and error messages.

Key fields to compare across two snapshots separated by the connection's normal
poll interval:

- **`updatedAt` and `enabled`**: `updatedAt` is when the snapshot was captured,
  not when a poll last succeeded. `enabled: false` means adaptive timing is off.
  Configured connections still poll at fixed intervals, and their queue and
  outcomes still appear here. Neither `enabled` nor `queue.depth` is a health
  verdict.
- **`queue`**: `depth` and `perType` count tasks currently waiting in the active
  queue. `dueWithinSeconds` is a **task count** (tasks due now or within 12
  seconds), not a duration. `oldestOverdueSeconds` is how many seconds past its
  scheduled time the oldest timestamped queued poll was at capture. Zero means
  no queued task was past its scheduled time, and older builds omit the field.
  It excludes future retries, claimed work already held by a worker and
  dead-letter entries. Deleting a saved availability check removes its queued
  poll when Pulse reads the updated catalogue without disturbing other
  providers, while a catalogue read failure leaves queued work unchanged.
- **`instances[].pollStatus`**: Compare `lastSuccess`, `lastError` (`at`,
  `category`, `message`) and `consecutiveFailures` for the same connection
  `key`. A complete success clears `lastError`. A `partial` read can advance
  `lastSuccess` while leaving `lastError` with `category: "partial"` and
  `consecutiveFailures: 0`, meaning Pulse reached the target but some readings
  were unavailable. Proxmox VE startup and reconnect construction failures
  populate `pollStatus.lastError`, breaker state, and staleness tracking
  immediately rather than waiting for a later poll. TrueNAS and VMware pollers
  drop explicit shutdown cancellations (`context.Canceled`) without recording
  fabricated poll failures while still reporting genuine poll timeouts, and
  fence in-flight completions against active provider ownership so deleted,
  paused, or unreadable-config fail-closed connections cannot resurrect cached
  state or overwrite a replacement provider. Having no error rows does not
  prove polling ran.
- **`instances[].breaker` and `breakers`**: `state` is `closed`, `open` or
  `half_open`, and `retryAt` is the earliest time the breaker will allow the
  next probe. Passing `retryAt` does not prove a poll ran, and the state can
  stay `open` until scheduled work reaches it. Top-level `breakers` lists only
  breakers outside the default `closed`/zero-failure state.
- **`instances[].deadLetter` and `deadLetter`**: `deadLetter.count` and up to
  25 `tasks` summarise terminal poll entries. Each instance entry exposes
  `present`, `reason`, `firstAttempt`, `lastAttempt`, `retryCount` and
  `nextRetry`. `nextRetry` does not schedule a poll. Compare `lastAttempt` and
  `retryCount` across two snapshots so a retained parked entry is not mistaken
  for a new terminal failure. A later successful scheduled poll clears the
  dead-letter entry on current builds, though older builds may retain it after
  recovery. A partial read can clear that entry while still leaving
  `pollStatus.lastError` with category `partial`.
- **`staleness`**: Per-connection freshness entries (`instance`, `type`,
  `score`, `lastSuccess`, and optional `lastError`) computed locally inside
  this monitor. Each `score` ages from `0` right after a successful poll up to
  `1` at the maximum staleness window, or `1` after a recorded error with no
  success. A success from a same-named connection monitored elsewhere does not
  change this monitor's score.

This endpoint covers scheduled polling only. Zero overdue queued tasks or
advancing `lastSuccess` does not prove that poll planning finished, that
post-planning work (client count, statistics or alert state sync) returned,
that a poll claimed by a worker finished, that host or Docker agent reports
arrived, that WebSocket state reached the browser or that alert rules ran.

When Prometheus scraping is enabled, these metrics cover the rest. The
Prometheus metrics reference (`docs/monitoring/PROMETHEUS_METRICS.md`)
describes each one.

- `pulse_scheduler_poll_planning_age_seconds` for unfinished planning passes
- `pulse_scheduler_poll_post_plan_age_seconds` across fresh scrapes for cycles
  still held in post-planning work after planning returns to zero
- `pulse_scheduler_poll_phase_age_seconds` and
  `pulse_scheduler_poll_phase_active` (`planning`, `post_plan`,
  `availability_planning`) to separate occupied ordinary poll cycle slots from
  a detached Availability plan
- `pulse_scheduler_availability_roster_reads_total` (`result="error"`,
  `"empty"`, or `"targets"`, process-wide with no workspace or target labels)
  when local Availability readings stop and the phase gauge returns to zero
  (rising `error` means Pulse could not read the saved Availability catalog
  during planning, `empty` means no enabled local checks including agent-only
  setups, `targets` means at least one enabled local check was found, and a
  read does not prove a task was queued or a check ran)
- `pulse_scheduler_claimed_poll_overdue_seconds` (`waiting_for_slot` and
  `running`, which stays active while a worker is occupied in panic recovery
  logging after releasing its queue claim) and
  `pulse_scheduler_claimed_poll_count` (`stage` × `budget="within"` /
  `budget="overdue"`) for held workers and worker-slot occupancy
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

If an ordinary poll cycle panics, it retains its cycle slot and both progress
markers until synchronous panic-recovery logging returns, so excess ticks skip
once both ordinary slots are occupied and the phase gauges stay active until
recovery finishes.

Under `POLL_TASK_WORKERS`, a confirmed removal releases a claim still waiting
in `waiting_for_slot` without starting provider setup or changing the
concurrency limit so another due target can proceed, preserving any explicit
replacement's due time while an already-admitted `running` poll keeps its
claim until it returns. Both local per-monitor workers and the process
dispatcher also re-check claim retirement at the execution boundary before
provider setup, so a target removed or replaced after dequeue or slot
admission skips starting an obsolete poll while preserving any explicit
replacement's own due time.

For per-target freshness, queue pressure, circuit-breaker state, and attempt
totals in Prometheus, check `pulse_monitor_poll_staleness_seconds`
(`instance_type`, `instance`) and `pulse_monitor_node_poll_staleness_seconds`
(`instance_type`, `instance`, `node`), which report seconds since the last
successful poll (`-1` when no success has been recorded yet) alongside
`pulse_monitor_poll_last_success_timestamp` and
`pulse_monitor_node_poll_last_success_timestamp` at scrape time without taking
monitor or provider locks.

Check `pulse_scheduler_queued_poll_overdue_seconds` for the most overdue
timestamped poll still waiting in running scheduler queues (`0` when none),
paired with `pulse_scheduler_queue_depth` (`instance_type`),
`pulse_scheduler_queue_due_soon`, and `pulse_scheduler_dead_letter_depth`
(`instance_type`, `instance`).

Circuit-breaker state is exported as `pulse_scheduler_breaker_state`
(`instance_type`, `instance`, encoded as `0` closed, `1` half-open, `2` open,
and `-1` unknown), `pulse_scheduler_breaker_failure_count`, and
`pulse_scheduler_breaker_retry_seconds` (seconds remaining at scrape time
until the last recorded retry deadline, or `0` when reached or unset, without
advancing the breaker or admitting a retry).

Completed poll totals are counted by `pulse_monitor_poll_total`
(`instance_type`, `instance`, `result` = `success`, `partial`, or `error`) and
`pulse_monitor_node_poll_total` (`instance_type`, `instance`, `node`, `result`
= `success` or `error`).

For Proxmox Mail Gateway (`instance_type="pmg"`) and Proxmox Backup Server
(`instance_type="pbs"`), `result="partial"` counts a reachable poll that hit
downstream read failures (for `pbs`, failures in node metrics, datastore
discovery or status, namespace discovery, or enabled job health collection,
whereas a readable empty datastore list, missing optional readings, or a
cleanly reported failed job does not make a poll partial): it advances
`pulse_monitor_poll_last_success_timestamp` and
`pulse_monitor_poll_staleness_seconds` without counting as `success` or
`error` or incrementing `pulse_monitor_poll_errors_total`. Check Scheduler
Health for a `lastError` with category `partial` alongside `lastSuccess`.

For PBS, Settings → Infrastructure shows the connection as **Degraded** and
names the missing reading. A clean foreground poll clears that read error.
Count `success` and `partial` together when measuring reachability (for `pbs`,
neither measures background backup snapshot scans or whether a backup job
passed), and do not treat an absent `partial` series (including on older
exporters) as recovery evidence.

Check the other paths separately with
[System Health](#system-health), [Active alerts](#active-alerts),
[missing-data checks](FAQ.md#no-data-showing) and
[outage detection](ALERTING.md#detect-an-outage-of-pulse-itself). Do not
reset breakers, toggle adaptive polling or restart Pulse just to gather a
reading.

### Updates (Admin)
- `GET /api/updates/check` (`settings:read`): checks available server releases
  (`Cache-Control: no-store`). Accepts optional `channel` (`stable` or `rc`)
  and boolean `force` query parameters. Pulse Pro withholds the
  `dockerUpdate` commands when replacing the container would erase its
  data. Read the update plan for recovery steps.
- `POST /api/updates/apply` (`settings:write`): starts an in-app server update
  using a strict JSON body up to 8 KiB (`{"downloadUrl": "...", "allowDowngrade": false}`)
  and optional `?channel=stable|rc`. Runs the readiness checks first and
  returns `409` when readiness is `blocked`, an update is already in progress,
  or the target cannot be applied for the current channel, version, or
  deployment. Setting `allowDowngrade` cannot override the data format check.
- `POST /api/updates/rollback` (`settings:write`): restores the retained
  managed backup recorded on an update history entry using a strict JSON body
  up to 8 KiB (`{"eventId": "<event_id>"}`). Returns `400` on missing or
  invalid `eventId`, `404` when the history entry does not exist, and `409`
  when an update is in progress, no retained managed backup exists, the
  server runs in Docker or the older version cannot read the migrated data.
- `GET /api/updates/status` (`settings:read`): returns current update progress,
  rate-limited per client IP with a 5-second cache (`X-Cache: HIT` or `MISS`).
- `GET /api/updates/stream` (`settings:read`): Server-Sent Events stream of
  update progress (`text/event-stream`, `Cache-Control: no-cache, no-transform`,
  `X-Accel-Buffering: no`) retaining token stream authority.
- `GET /api/updates/plan?version=X.Y.Z` (`settings:read`, optional `channel`, accepts `v` prefix):
  returns the deployment update plan and `readiness` (`ready`, `attention`, or
  `blocked`) with per-check results (`server-update-path`, `agent-continuity`,
  `agent-migration-security`, `agent-token-scopes`, and
  `container-data-persistence` when a Docker server stores its data directory
  on the container's writable layer or on a memory mount such as `tmpfs`).
  A failed `container-data-persistence` check blocks the plan and replaces
  installation instructions with recovery steps. Preserve all data before
  replacing the container. A memory mount can
  disappear when the container stops. See [Docker recovery](AUTO_UPDATE.md#docker).
- `GET /api/updates/history` (`settings:read`): lists recorded update history
  entries (optional `limit`, default `50`, and `status` filter, returning `503`
  when update history is unavailable).
- `GET /api/updates/history/entry?id=<event_id>` (`settings:read`): returns one
  update history entry (`400` without `id`, `404` if not found, `503` if
  unavailable). Both history responses include `rollback_blocked_reason`
  for a successful update with a retained pre-v6 backup. Preserve the saved
  installation and restore its matching data and keys. See the
  [v5 recovery instructions](AUTO_UPDATE.md#manual-rollback).
- `GET /api/updates/pro-runtime` (`settings:read`): whether this community build
  can switch to the Pulse Pro runtime (used by eligible Pro, Business, and
  Enterprise licenses). The license server decides eligibility;
  `reason` explains a switch that is not offered (`not_activated`,
  `not_eligible`, `older_release`, `unavailable`, ...). Docker installs get the
  digest-pinned image commands in `docker`.
- `POST /api/updates/pro-runtime/apply` (`settings:write`): installs the Pulse
  Pro runtime in place through the same verified, backed-up apply as an update
  (systemd and Proxmox LXC installs only). Returns `409` when no in-place switch
  is offered.
- `GET /api/updates/release-notes` (authenticated, `monitoring:read`): returns
  the published GitHub release notes for the currently running release version
  (available to non-admin authenticated users for the What's New card, returning
  `404` on development or source builds).
- `GET /api/updates/release-notes/assets/{tag}/{name}` (authenticated, `monitoring:read`):
  serves a PNG release-note screenshot for the currently running release tag
  (`Cache-Control: private, max-age=86400, immutable`, returning `404` for
  development builds, source builds, or mismatched tags).

### Infrastructure Updates
- `GET /api/infra-updates` (requires `monitoring:read`, optional `agentId`)
- `GET /api/infra-updates/summary` (requires `monitoring:read`)
- `POST /api/infra-updates/check` (requires `monitoring:write` and permission to execute actions: the scan runs on the agent's host). Body: `{ "agentId": "<agent-id>" }` or `{ "resourceId": "<resource-id>" }`
- `GET /api/infra-updates/agent/{agentId}` (requires `monitoring:read`)
- `GET /api/infra-updates/{resourceId}` (requires `monitoring:read`)

### Diagnostics
- `GET /api/diagnostics` (instance admin, `settings:read`): returns diagnostic
  status cached per scope for 45 seconds (singleflight-deduped with a 30-second
  compute timeout and an `X-Diagnostics-Cached-At` RFC3339 response header).
  API-token callers see only the API tokens they are permitted to manage, while
  instance-wide tokens and browser sessions receive the full token section.
- `POST /api/diagnostics/docker/prepare-token` (org admin, `settings:write`)

The Docker migration token request accepts `agentId`, optional `tokenName`, and
optional `enableHost`. When `enableHost` is omitted, the generated token and
install command enable both host and Docker monitoring so the machine appears
in both Hosts and Docker. Set `enableHost` to `false` only for an intentional
workload-only agent; that mode receives Docker-report scope only.

### Logs (Admin)
All four log routes require instance-level administrator authority (`403` for
tenant-bound API tokens and non-admin proxy-auth callers):

- `GET /api/logs/stream` (instance admin, `settings:read`): Server-Sent Events
  stream (`text/event-stream`) that replays buffered log history and streams
  live lines. Rechecks the session, password sign-in or instance token before
  writes and every 15 seconds while idle, so logout, a changed password or token
  withdrawal closes the stream. Losing the administrator role closes it within
  about 25 seconds.
- `GET /api/logs/download` (instance admin, `settings:read`): downloads a
  private ZIP archive (`pulse-support-bundle-<timestamp>.zip`) containing
  `pulse.log` (when a log file is configured and readable, otherwise
  `pulse-tail.log` from the in-memory log buffer) and `system-info.json`,
  rechecking admitted session or token authority at ZIP writes.
  `system-info.json` includes only an allowlisted scalar configuration summary
  (never URLs, credentials, or arbitrary settings) plus validated `GOMAXPROCS`,
  `GOGC`, and `GOMEMLIMIT` values (invalid values become `[REDACTED]`), never
  the full process environment. Raw log files are **not** scrubbed, so treat
  the archive as private rather than an anonymised export or a configuration
  backup.
- `GET /api/logs/level` (instance admin, `settings:read`): returns
  `{"level": "..."}` for the active global log level.
- `POST /api/logs/level` (instance admin, `settings:write`): accepts a JSON
  body up to 4096 bytes (`{"level": "debug"|"info"|"warn"|"error"}`,
  case-insensitive, returning `400` on invalid levels), applies the level at
  runtime, and persists it to `system.json` so `debug` stays active across
  restarts until set back to `info`.

### Server Info (Public)
`GET /api/server/info` (also accepts `HEAD`)
Public endpoint returning minimal server info (`isDevelopment` and `version`) for installer scripts. Non-GET/HEAD methods return `405`.

---

## 🔑 OIDC / SSO

### Provider Login and SAML Flows
- `GET /api/oidc/{providerID}/login`
- `GET /api/oidc/{providerID}/callback`
- `GET /api/saml/{providerID}/metadata` (`GET` only, returns Service Provider metadata XML for IdP registration)
- `GET` or `POST /api/saml/{providerID}/login` (`GET` redirects `302` to the IdP, `POST` validates an optional JSON body up to 16 KiB with `returnTo` and returns `{"authorizationUrl": "..."}`, binding the AuthnRequest to a short-lived HTTP-only login cookie)
- `POST /api/saml/{providerID}/acs` (`POST` only, verifies the signed assertion against the current saved provider policy and browser login cookie)
- `POST /api/saml/{providerID}/logout` (`POST` only, requires an active authenticated browser session and returns `401` without one)
- `GET` or `POST /api/saml/{providerID}/slo` (accepts a signed `SAMLResponse` bound to an outstanding SP-initiated logout request, rejects missing payloads or unsupported IdP-initiated `SAMLRequest` calls with `400`, and rejects unbound or invalid responses with `403`)

OIDC and SAML configuration is managed via SSO providers.

### SSO Provider Management (Community)
- `GET /api/security/sso/providers` (admin, `settings:read`)
- `POST /api/security/sso/providers` (admin, `settings:write`)
- `GET /api/security/sso/providers/{id}` (admin, `settings:read`)
- `PUT /api/security/sso/providers/{id}` (admin, `settings:write`)
- `DELETE /api/security/sso/providers/{id}` (admin, `settings:write`)

A provider decides who can sign in and which roles its groups receive, so an
API token may create, update or delete one only if it has full-access scope
(`*`) and is not bound to a non-default organization. Any other token gets
`403`. Browser sessions are not limited this way. Updating or deleting a
provider managed by `OIDC_*` environment variables returns `409`
(`provider_managed_by_environment`).

Provider mutation request contract:
- Max request body: 1MB.
- Unknown JSON fields are ignored. A trailing payload after the JSON object is rejected with `invalid_json`.
- Provider IDs must match server validation.
- OIDC and SAML providers are included with the Community SSO entitlement.
- On update, a blank or omitted OIDC `clientSecret` keeps the saved one, but only for the same issuer. Changing `issuerUrl` without entering `clientSecret` again returns `400` (`validation_error`) and saves nothing.

### SSO Test and Metadata Preview (Community)
- `POST /api/security/sso/providers/test` (admin, `settings:write`)
- `POST /api/security/sso/providers/metadata/preview` (admin, `settings:read`)

Test/preview request contract:
- Max request body: 32KB.
- Unknown JSON fields are ignored. A trailing payload after the JSON object is rejected with `invalid_json`.
- Common errors include `invalid_json`, `validation_error`, `rate_limited`. A body over the 32KB limit is silently truncated, so it fails as `invalid_json` (these endpoints do not return `body_too_large`).
- Outbound OIDC IdP requests (discovery, JWKS, token, and userinfo) enforce a 15-second HTTP client timeout on both default and custom-CA clients.
- Outbound SSO requests block cloud metadata and credential endpoints, and block loopback and link-local addresses by default. On self-hosted deployments where an identity provider runs on the Pulse host (for example over loopback or rootless Podman host-gateway `169.254.1.1`), set `PULSE_SSO_TRUSTED_ORIGINS` to the exact `https://` origin(s). TLS verification and same-origin redirects stay enabled, cloud metadata remains blocked, `PULSE_SSO_TRUSTED_ORIGINS` is ignored in hosted Pulse Cloud, and `NO_PROXY` should cover the provider host if an outbound proxy is configured.

---

## 💳 License (Pro / Business / Enterprise / legacy Relay & Pro+ / Cloud)

### License Status (Admin, `settings:read`)
`GET /api/license/status`
Returns the current tenant's licence state, including `in_grace_period`, `grace_period_end`, and `payment_failed` (set only when the licence server declares a failed-payment grace period, `SubStateGrace`, distinct from local grace after an expired key or grant).

### License Features (Authenticated)
`GET /api/license/features`

### Runtime Capabilities (Authenticated)
`GET /api/license/runtime-capabilities`
Returns active `capabilities`, quantitative `limits`, `hosted_mode`, `runtime` build identity (`community` or `pro`), and `blocked_capabilities` for licensed Pro, Business, or Enterprise features that are unavailable in a Community binary.

### Runtime Branding
- `GET /api/runtime/branding` (authenticated, `monitoring:read`): Returns the narrow presentation-only application brand (`enabled`, `displayName`, `logoDataUrl`) so authenticated viewers can render the header without reading full system settings. Requires the `white_label` entitlement (included in Pulse Business, Enterprise, and explicitly entitled MSP runtimes). Returns `{"enabled":false,"displayName":"","logoDataUrl":""}` when the runtime lacks `white_label` or no custom brand is configured.
- `PUT /api/runtime/branding` (organization admin, `settings:write`): Persists only the application/report branding fields (`displayName`, `logoBase64`, and `logoFormat`: `png`, `jpg`, or `gif`) without granting full instance-admin access to `/api/system/settings/update`. Requires the `white_label` entitlement (`403` `white_label_required` otherwise), enforces a 256 KiB request body limit, clears the saved brand when both `displayName` and `logoBase64` are empty, and returns the updated `{enabled, displayName, logoDataUrl}` response.
- Methods other than `GET` and `PUT` return `405` (`method_not_allowed`).

### Entitlements and Commercial Posture (Authenticated)
- `GET /api/license/entitlements`: returns the normalized entitlement payload, plan version, usage limits, runtime identity, and `payment_failed` flag for the current tenant.
- API tokens without `settings:read` still receive the plan, capabilities, limits and trial state from `GET /api/license/entitlements`, but the licensee fields are omitted: `licensed_email`, `expires_at`, `days_remaining`, `in_grace_period`, `grace_period_end` and `payment_failed`. Browser sessions and `settings:read` tokens receive the full payload. `GET /api/license/commercial-posture` stays readable by every authenticated caller because the payment banner uses it, and it contains no licensee email.
- `GET /api/license/commercial-posture`: returns the non-billing commercial posture derived from the current tenant's entitlement state, including `payment_failed` and `payment_grace_end` (RFC 3339 timestamp when paid features stop if payment does not recover, with no payment amount, card, or invoice details).

### Monitored System Ledger (Authenticated, `monitoring:read`)
- `GET /api/license/monitored-system-ledger`: returns the canonical grouped monitored-system count ledger (`{ "systems": [...], "total": <int> }`), where each entry exposes `name`, `type`, `status` (`online`, `warning`, `offline`, `unknown`), `status_explanation`, `latest_included_signal`, `source`, and grouping `explanation` (`summary`, `reasons`, `surfaces`).
- `POST /api/license/monitored-system-ledger/preview`: projects how adding or replacing a prospective monitored system affects the grouped count. Accepts a JSON body up to 64 KiB with required `candidate` (`source` plus at least one canonical identifier or display field) and optional `replacement`, returning `current_count`, `projected_count`, `additional_count`, `effect` (`no_change`, `attaches_existing`, `creates_new`, `creates_multiple`, `mixed_existing_and_new`, `removes_existing`, `removes_multiple`, `replaces_existing`, `replaces_multiple`, or `splits_existing`), `current_systems`, `projected_systems`, and singular `current_system` / `projected_system` when one entry matches (`400` `invalid_request` / `validation_error` on invalid input).
- `POST /api/license/monitored-system-ledger/explain`: returns the current `ledger` together with an optional `preview` when `candidate` (and optional `replacement`) is supplied in a JSON body up to 64 KiB (an empty body returns `ledger` with `preview: null`, and supplying `replacement` without `candidate` returns `400` `validation_error`).
- API tokens need `monitoring:read` on all three routes. Report-only agent tokens receive `403`.
- All three routes return `503` (`monitored_system_usage_unavailable`) when monitored-system inventory is unavailable and `404` in public demo mode.

### Activate License (Admin, `settings:write`)
`POST /api/license/activate`
```json
{ "license_key": "PASTE_KEY_HERE" }
```

### Clear License (Admin, `settings:write`)
`POST /api/license/clear`

---

## 👥 RBAC / Role Management (Pro)

Role-based access control endpoints for managing roles and user assignments. Requires instance-level administrator access, the `rbac` license feature (included in Pulse Pro, Business, and Enterprise, with `402` when unlicensed), and for API-token callers full-access (`*`) scope not bound to a non-default organization. Narrower tokens (including `settings:write`) and organization-bound tokens get `403` because role changes can grant instance administrator access. A token that expires can read roles and assignments but not change them, because a role stays after the token has gone.

### List Roles
`GET /api/admin/roles`
Returns all defined roles.

### Create Role
`POST /api/admin/roles`
```json
{
  "id": "alert-manager",
  "name": "Alert Manager",
  "description": "Can view and manage alerts",
  "permissions": [
    { "action": "read", "resource": "alerts" },
    { "action": "write", "resource": "alerts" }
  ]
}
```

`id` and `name` are required. Returns `409` (`role_exists`) when the ID is already in use.

### Update Role
`PUT /api/admin/roles/{id}`
Full policy replacement. [Preserve saved fields](RBAC.md#before-using-the-api).

### Delete Role
`DELETE /api/admin/roles/{id}`

### List Users
`GET /api/admin/users`
Returns all users with their role assignments and, when available, mutable SSO presentation fields (`displayName`, `email`, `providerType`, `providerId`, and `lastLoginAt`). The opaque `username` remains the stable authorization principal.

### Set User Roles
`PUT /api/admin/users/{username}/roles` (also accepts `POST`)
```json
{ "roleIds": ["alert-manager", "viewer"] }
```

Every role in the list must exist, or the request returns `400`
(`unknown_role`) and changes nothing. An empty list removes all of the user's
roles.

When the active licence sets `max_users`, assigning roles to a previously
unseated user once the seat cap is reached returns HTTP `402`
(`feature: "max_users"`) and records `user_roles_seat_limit_denied` in the
audit log. Only users with at least one assigned role count as seated. Updating
an already-seated user's roles or clearing roles (`{"roleIds": []}`) stays
allowed, and store read errors fail closed. See
[License Seat Limits](RBAC.md#license-seat-limits).

### Remove User Access
`DELETE /api/admin/users/{username}`

Deletes the Pulse RBAC identity and all assignments and revokes its active sessions. Administrators cannot remove their own current identity. This does not disable the upstream IdP account; a later authorized SSO login recreates the Pulse user record.

### RBAC Integrity and Break-Glass Admin Reset
- `GET /api/admin/rbac/integrity` (optional `org_id` matching the request organization context, supplied at most once): returns RBAC data integrity status (`400 invalid_query` on malformed or repeated `org_id`, `400 invalid_org_id` on an invalid ID, `403 access_denied` on an organization mismatch, `501 rbac_unavailable` if RBAC management is unavailable).
- `POST /api/admin/rbac/reset-admin` (JSON body up to 4 KiB with `username`, single-use `recovery_token` issued by `/api/security/recovery` and read from `.recovery_token` in the data directory, and optional `org_id` matching the request organization context): performs break-glass administrator role recovery without reusing a consumed recovery token.

> **Note**: OIDC and SAML group-to-role mapping can automatically assign roles on login. See [OIDC.md](OIDC.md) for configuration.

---

## 🏢 Organizations (Enterprise)

Multi-tenant organization management. Requires `PULSE_MULTI_TENANT_ENABLED=true` and an Enterprise license with the `multi_tenant` feature. All endpoints require authentication.

See [MULTI_TENANT.md](MULTI_TENANT.md) for setup and architecture details.

### List Organizations
`GET /api/orgs` (requires `settings:read`)
Returns organizations accessible to the authenticated user.

### Create Organization
`POST /api/orgs` (requires `settings:write`, session auth only)
```json
{ "id": "acme-corp", "displayName": "Acme Corporation" }
```
The creator becomes the owner and first member. A user who is not an instance administrator can own at most 20 organizations. Past that the request returns `409` with `organization_limit_reached`. Organization IDs use letters, digits, periods, underscores or hyphens, 1–64 characters, but cannot be `.` or `..`. Prefer a simple lowercase/hyphen ID such as the example.

### Get Organization
`GET /api/orgs/{id}` (requires `settings:read`)
Returns organization details. User must be a member.

### Update Organization
`PUT /api/orgs/{id}` (requires `settings:write`, session auth only)
```json
{ "displayName": "Updated Name" }
```
Admin or owner role required. The default organization cannot be updated.

### Delete Organization
`DELETE /api/orgs/{id}` (requires `settings:write`, session auth only)
Admin or owner role required. The default organization cannot be deleted. On a hosted service, a suspended organization cannot be deleted either and returns `403 org_suspended`.

### List Members
`GET /api/orgs/{id}/members` (requires `settings:read`)
Returns all members with their roles. User must be a member of the org.

### Add or Update Member
`POST /api/orgs/{id}/members` (requires `settings:write`, session auth only)
```json
{ "userId": "jane", "role": "editor" }
```
Roles: `owner`, `admin`, `editor`, `viewer`. Admin or owner role required. A new user receives a pending invitation (`202`) and must accept it in Pulse before gaining membership. Posting an existing member's `userId` updates their role. There is no member PATCH endpoint. Setting role to `owner` transfers ownership only to an existing member, by the current owner after fresh sign-in. Unless either is an instance administrator, a new owner who already owns 20 organizations is refused with `409` `organization_limit_reached`. For the `default` organization, instance administrators grant explicit access with `POST /api/orgs/default/members`, which takes effect immediately with HTTP `200` and assigns only the `viewer` organization role (requesting any other role returns HTTP `400` `invalid_role`). Revoke `default` organization access with `DELETE /api/orgs/default/members/{userId}`.

### Remove Member
`DELETE /api/orgs/{id}/members/{userId}` (requires `settings:write`, session auth only)
Admin or owner role required (or instance administrator for `default`). The organization owner cannot be removed.

### Organization Invitations
- `GET /api/orgs/{id}/invitations` (requires `settings:read`, session auth only): lists pending invitations for an organization.
- `DELETE /api/orgs/{id}/invitations/{userId}` (requires `settings:write`, session auth only): revokes a pending organization invitation.
- `GET /api/org-invitations` (requires `settings:read`, session auth only): lists the signed-in user's pending invitations.
- `POST /api/org-invitations/{id}/accept` (requires `settings:write`, session auth only): accepts a pending invitation.
- `DELETE /api/org-invitations/{id}` (requires `settings:write`, session auth only): declines a pending invitation.

### List Outgoing Shares
`GET /api/orgs/{id}/shares` (requires `settings:read`)
Returns resources shared outbound from this organization to others.

### List Incoming Shares
`GET /api/orgs/{id}/shares/incoming` (requires `settings:read`)
Returns resources shared inbound to this organization from other organizations.

### Accept or Decline an Incoming Share
- `POST /api/orgs/{id}/shares/incoming/{shareId}/accept` (requires `settings:write`, session auth only): accepts a pending incoming resource share.
- `DELETE /api/orgs/{id}/shares/incoming/{shareId}` (requires `settings:write`, session auth only): declines a pending incoming resource share.

### Create Share
`POST /api/orgs/{id}/shares` (requires `settings:write`, session auth only)
```json
{
  "targetOrgId": "partner-org",
  "resourceType": "vm",
  "resourceId": "vm-101",
  "resourceName": "Web Server",
  "accessRole": "viewer"
}
```
Share a resource with another organization, using the resource type and ID returned by Pulse. Supported types include `vm`, `system-container`, `agent`, `node`, `docker-host`, `storage`, `pbs` and `pmg`; generic `host` and `container` types are not supported. Access roles: `viewer`, `editor`, `admin`. Admin or owner role required on the source org. The share is pending until a target-org admin or owner accepts it in Pulse; changing its access role requires acceptance again.

### Delete Share
`DELETE /api/orgs/{id}/shares/{shareId}` (requires `settings:write`, session auth only)
Revoke a resource share. Admin or owner role required.

---

## 🤖 Pulse Intelligence

**Paid gating:** endpoints labeled with a paid plan require the relevant Pro, Business, Enterprise, legacy Relay/Pro+, or Cloud capability and return `402 Payment Required` if the feature is not licensed.

### Get AI Settings
`GET /api/settings/ai`
Returns current AI configuration (providers, models, patrol status). Requires admin + `settings:read`.

### Update AI Settings
`PUT /api/settings/ai/update` (or `POST /api/settings/ai/update`)
Configure AI providers, API keys, and preferences. Requires admin + `settings:write`. Changing an OpenAI, Z.ai, or Ollama base URL to a different origin while retaining an existing stored API key or password returns `400` unless the credential is entered again or cleared, preventing a stored secret from being sent to a different server. Non-empty `ollama_base_url`, `openai_base_url`, and `zai_base_url` overrides are normalized at save time with trailing slashes removed. A non-HTTP(S) scheme, embedded credentials, query string, or fragment returns `400` naming the field and leaves the saved value untouched, and an empty value resets the override to its default.

### List Models
`GET /api/ai/models` (`ai:chat`)
Lists models available to the configured providers (queried live from provider APIs).

### Provider Tests (Admin)
- `POST /api/ai/test` (instance admin, `settings:write`, settings write permission)
- `POST /api/ai/test/{provider}` (instance admin, `settings:write`, settings write permission)

### Sign in with ChatGPT
Self-hosted Pulse only. Hosted Pulse answers `404` with `chatgpt_sign_in_unavailable`.
No response contains a token.
- `GET /api/ai/chatgpt` (instance admin, `settings:read`): returns `connected`, `needs_sign_in` and the account's `email`. A demo leaves `email` out
- `POST /api/ai/chatgpt/start` (instance admin, `settings:write`): returns the OpenAI `url` to open. It is valid for 15 minutes and replaces any earlier one
- `POST /api/ai/chatgpt/complete` (instance admin, `settings:write`): takes `{"address": "http://127.0.0.1:.../auth/callback?..."}`, the address the browser ended up on. Returns `400` with `chatgpt_sign_in_refused` and a message for the person when the sign-in can't be completed
- `POST /api/ai/chatgpt/sign-out` (instance admin, `settings:write`): removes the provider and its tokens. `revoked` is `false` when OpenAI didn't confirm

### Legacy Anthropic OAuth Cleanup
Anthropic subscription OAuth is unsupported. These routes remain only for
fail-closed compatibility and token cleanup:
- `POST /api/ai/oauth/start` (instance admin, `settings:write`): returns `501` with `unsupported_anthropic_oauth`
- `POST /api/ai/oauth/exchange` (instance admin, `settings:write`): returns `501` with `unsupported_anthropic_oauth`
- `GET /api/ai/oauth/callback` (public): redirects to settings with `ai_oauth_error=unsupported` unless the provider supplied a specific error
- `POST /api/ai/oauth/disconnect` (instance admin, `settings:write`): clears stored legacy OAuth tokens

### Execute (Chat + Tools)
`POST /api/ai/execute` (instance admin, `ai:execute`)
Runs an AI request which may return tool calls, findings, or suggested actions.

### Execute (Streaming)
`POST /api/ai/execute/stream` (instance admin, `ai:execute`)
Streaming variant of execute.

### Chat Sessions (Pulse Mobile)
The web chat window is retired; these routes serve Pulse Mobile chat until
the app retires on 31 March 2027. To ask about your infrastructure from an
agent, connect an MCP client through `pulse-mcp` instead.

API tokens need `ai:chat` or, except on `/api/ai/status`, `relay:mobile:access`.
- `GET /api/ai/status` reports whether the chat service is running
- `POST /api/ai/chat` (streaming). Every signed-in user can ask about Pulse data. Running a
  command on a host needs permission to execute actions, and planning an action needs
  permission to plan actions, as on the Actions routes.
- `GET /api/ai/sessions` returns session summaries; scoped handoffs may include a safe `handoff_summary` marker without model-only context text or command payloads.
- `POST /api/ai/sessions`
- `PATCH /api/ai/sessions/{id}` (rename)
- `DELETE /api/ai/sessions/{id}`
- `GET /api/ai/sessions/{id}/messages`
- `POST /api/ai/sessions/{id}/abort`

A session belongs to the user or API token that started it, and these routes list and open only
the caller's own sessions. Any other session ID answers `404`. Callers with permission to execute
actions see every session, including Patrol's background sessions and sessions saved before
ownership was recorded.

### Kubernetes AI Analysis (Compatibility)
`POST /api/ai/kubernetes/analyze` (instance admin, `ai:execute`)
```json
{ "cluster_id": "cluster-id" }
```
Requires Pro, Business, Enterprise, legacy Pro+, or Cloud with the `kubernetes_ai` feature enabled. This route remains
available for compatibility, but current v6 Pulse Pro marketing does not treat
Kubernetes-specific analysis as a standalone plan pillar.

### Alert Investigation (Pro)
`POST /api/ai/investigate-alert` (instance admin, `ai:execute`)
Runs a focused investigation for an alert payload (used by the UI).

### Patrol
- `GET /api/ai/patrol/digest`
  - Returns the "what Patrol did for you" rollup for the last `days` days
    (query `days`, 1–30, default 7): the window and whether retained run
    history covers it, the effective Patrol mode, runs (total, scheduled,
    event-triggered, manual, failed, checks, resources covered, last run),
    findings (new, still open by severity, resolved, auto-resolved,
    dismissed, suppressed), investigations by outcome, Patrol-origin actions
    (proposed, approved, rejected, executed, verified, failed, pending),
    alerts Patrol reviewed, and estimated model spend with a pricing-known
    flag.
  - Computed from records Pulse already retains (run history, the findings
    store, canonical action audits, and usage cost events), so nothing new is
    persisted. Requires the `ai:execute` scope. Backs the Patrol page's
    "This week" card. See [Weekly summary and email](AI.md#weekly-summary-and-email)
    (repository pointer: `docs/PATROL_WEEKLY_DIGEST.md`).
- `GET /api/ai/patrol/attention`
  - Returns the typed Patrol attention queue projected from canonical
    operational lifecycle records. This is the active-count and queue source
    used by both navigation and Patrol.
  - Query params: `filter` (`active` | `open` | `acknowledged` | `suppressed` |
    `stale_unknown` | `resolved` | `all`), `page` (minimum 1), and `limit`
    (1–200).
  - The response includes `data`, a lifecycle-wide `summary`, and bounded
    pagination `meta`. Protection context is joined in one bounded batch, not
    fetched per item.
- `GET /api/ai/patrol/attention/summary`
  - Returns the canonical active, open, acknowledged, suppressed,
    stale/unknown, and recent-resolved counts plus `calm`, `coverageState`, and
    `evaluatedAt`.
  - A lifecycle-read failure returns a typed unavailable error. It never
    returns a synthetic zero or healthy state.
- `GET /api/ai/patrol/attention/{id}`
  - Returns one attention item with its operational record, lifecycle
    timeline, typed evidence, recommended next step, relationships, and
    protection posture.
- `GET /api/ai/patrol/attention/{id}/evidence/{evidenceId}`
  - Returns one exact retained evidence envelope with its current freshness.
  - Returns `410 attention_evidence_detail_expired` when the operational
    record still links the ID but the bounded detail has expired.
- `POST /api/ai/patrol/attention/{id}/acknowledge`
- `POST /api/ai/patrol/attention/{id}/unacknowledge`
- `POST /api/ai/patrol/attention/{id}/suppress`
  - Body: `{ "reason": "...", "expiresAt": "<RFC3339>" }`.
  - The reason is required and is at most 240 characters.
  - The expiry must be in the future and no more than 30 days away.
- `POST /api/ai/patrol/attention/{id}/unsuppress`
- `POST /api/ai/patrol/attention/{id}/actions/restart/plan`
  - Creates or replays the one server-owned Docker restart plan attached to
    this operational record and its exact evidence IDs.
  - Requires the canonical action authorization, an eligible server-side
    offer, and the Pulse Pro `ai_autofix` entitlement. Clients cannot supply
    command authority or override the target.
- Attention reads require `monitoring:read`; lifecycle mutations require
  `monitoring:write`. Action decision and execution use `/api/actions` and
  retain their existing action-specific scopes.
- Attention IDs and evidence IDs are opaque and can contain slashes. Clients
  must path-escape each ID.
- `GET /api/ai/patrol/autonomy` (instance admin, `settings:write`)
- `PUT /api/ai/patrol/autonomy` (instance admin, `settings:write`)
  - Body: `autonomy_level` (`monitor`, `approval`, `assisted` or `full`),
    `investigation_budget` (5 to 30) and `investigation_timeout_sec` (60 to
    1800). Send both numbers every time. On Community they fall to the minimum
    when omitted. Community accepts only `monitor` and returns `402` for the
    other levels. `full` also needs an `acknowledgement_id` from the route below.
- `POST /api/ai/patrol/autonomy/acknowledgements` (instance admin, `settings:write`)
- `DELETE /api/ai/patrol/autonomy/acknowledgements/{id}` (instance admin, `settings:write`)
- `POST /api/ai/patrol/preflight` (instance admin, `settings:write`, settings write permission): one-shot verification that the configured Patrol provider and model support tool calling.
- `POST /api/ai/patrol/readiness` (instance admin, `settings:write`, settings write permission): multi-scenario Patrol model readiness check.
- `GET /api/ai/patrol/status` (`ai:execute`)
- `GET /api/ai/patrol/findings` (`ai:execute`)
- `DELETE /api/ai/patrol/findings` (`ai:execute`, clears all findings, in a session an administrator or organization manager)
- `GET /api/ai/patrol/objectives` (add `?include_archived=true` to include archived ones)
- `POST /api/ai/patrol/objectives`
- `GET /api/ai/patrol/objectives/{id}`
- `PATCH /api/ai/patrol/objectives/{id}`
- `DELETE /api/ai/patrol/objectives/{id}?revision={revision}`
  - Objective writes accept an outcome-oriented `brief`, optional
    `optional_context`, and optional canonical `resource_ids`. `PATCH` also
    accepts `status` (`active`, `paused`, or `archived`) and requires the
    current `revision` in its JSON body.
  - Creating, changing and deleting an objective needs permission to execute
    actions: Patrol reads objective text on runs that can run commands on
    hosts. Reading objectives does not.
  - Responses include server-derived `coverage` (`covered`, `degraded`, or
    `uncovered`) and observer lifecycle state. Clients cannot submit either
    field or mark an objective covered. A saved objective remains uncovered
    until core records a validated, installed read-only observer with a live
    health lease.
  - Reads and writes require `ai:execute`. Stale writes return
    `409 patrol_objective_revision_conflict`.
  - An objective scoped to at least one resource, whose whole `brief` Pulse can
    read by itself, becomes a watch. Pulse checks it without an AI model and
    notifies you when it trips. Responses then carry `watch`: `kind`, `state`
    (`checking`, `ok`, `tripped`, or `unknown` when the data is missing),
    `summary`, `checked_at`, and `tripped_at` while a reported problem is open.
- `GET /api/ai/patrol/rounds` (`monitoring:read`)
  - Returns what Patrol found when it last looked at everything, without AI:
    `enabled`, `completed_at`, `next_at`, `interval_seconds`, `total`,
    `attention`, totals per check in `checks`, and `resources` with their
    `state` (`ok`, `note`, `attention` or `unknown`) and `issues`.
  - An entry of `checks` can carry `noted` and `gaps`: what is worth knowing, and
    why Patrol couldn't check, each as a `summary` with its `resource_ids`. The
    check `automatic_updates` exists where a person set an update schedule.
  - `?resource_id={resource_id}` returns every check of one resource instead, in
    `checks`. `?log` returns `log`, what Patrol noticed and did, newest first.
- `POST /api/ai/patrol/rounds` (`ai:execute`, and permission to execute actions)
  - Body: one of `{"now": true}` to look again now, `{"enabled": false}` to turn
    these checks off or on, or `{"resource_id": "...", "check": "...",
    "accepted": true}` to say a problem is fine. Returns the same as `GET`.
- `POST /api/ai/patrol/instructions/read` (`ai:execute`, and permission to
  execute actions)
  - Body: `{"text": "...", "resource_id": "..."}`. Explains how Patrol reads an
    instruction about one resource and saves nothing. Returns `parts`, each with
    `kind` (`watch`, `do`, or `unclear`), `text`, `detail`, `ready`, and the
    `brief` to save as an objective when there is one.
- `GET /api/ai/patrol/app?resource_id={resource_id}` (`settings:read`)
  - Returns the `apps` Patrol can ask, the `connection` this resource has
    (`app`, `url`, `username`, `has_secret`, `fingerprint`) and a
    `suggested_app` and `suggested_url`. The secret is never returned.
- `PUT /api/ai/patrol/app` (`settings:write`)
  - Body: `{"resource_id", "app", "url", "username", "secret", "fingerprint"}`.
    `app` is `pihole`, `radarr`, `sonarr` or `qbittorrent`. Pulse reads the app
    once and saves the connection only if that worked. Leave `secret` out to keep
    the stored one, which works only for the same app, address and user. Returns
    `422` with a `patrol_app_*` code when the app can't be read. For
    `patrol_app_certificate`, `details.fingerprint` is the certificate to send
    back as `fingerprint` if you trust it. Returns `403` with
    `destination_not_allowed` when an organization administrator names an
    address on the Pulse server itself.
- `DELETE /api/ai/patrol/app?resource_id={resource_id}` (`settings:write`)
  - Signed-in users need to be an administrator of Pulse or of the organization
    for all three. Everyone else gets `403`.
- `GET /api/ai/patrol/updates` (`ai:execute`)
  - Returns `resources`: the machines, VMs, LXC containers and Docker containers,
    each with `resource_id`, `name`, `type`, `status` and, when it has a schedule,
    `plan`. A scheduled resource that Pulse
    does not see now keeps its last known `name`, or an empty one without it.
- `GET /api/ai/patrol/updates?resource_id={resource_id}` (`ai:execute`)
  - Returns `status` (`waiting`, and when they apply `gap`, `blocked`,
    `needs_pro`, `reboot_required`, `guest`, `last_backup`) and the saved `plan`
    with its `last_run`. `installing` is set while Patrol installs. `due` is set
    while the window is open and Patrol still means to install in it. The `state` of
    a run is `installed`, `checked` (looked for new updates), `skipped`, `running` or
    `failed`. `packages` holds the name and version of each APT package a run
    installed or tried to install, or the image a container moved to.
  - `plan.watch` is set while Patrol looks whether an update broke something.
    `worked` lists what worked before it: `running`, `app` and `check:` followed by
    the ID of an availability check. `still_worked` is then set on the run, or the
    run becomes `failed` and `plan.stopped` is set. `plan.asked` says who asked for
    an update outside the schedule, and when.
  - `gap` says why Patrol can't install updates. When setup changes that, `fix` is
    `agent`, `commands` or `update_checks`, and `fix_host_id` is the machine whose
    Pulse agent needs it. `passing` is set when `gap` or `blocked` may clear up by
    itself, such as while an update replaces a container.
  - `stale_lists` is set when `waiting` is 0 only because the package lists are
    missing or over a month old.
- `PUT /api/ai/patrol/stop` (administrator, `settings:write`)
  - Body: `{"stopped": true}`. While it is set, no action starts in the organization,
    whether a person, a schedule or Patrol asks for it. It takes effect before it is
    saved, also for an action that is waiting for its agent. It does not cover
    `POST /api/updates/apply` or agent deployment. Returns `stopped`, and
    `until_restart` when the stop could not be saved. Allowing changes again answers
    `500` when it can't be saved, and the stop then stays on. An action that has begun is
    finished, and every **Update now** that has not started is cancelled. The list
    from `GET /api/ai/patrol/updates` repeats both, as `stopped` and
    `stopped_until_restart`. Settings that can't be read count as stopped.
- `PUT /api/ai/patrol/updates` (`ai:execute`, and permission to approve and
  execute actions, Pro only)
  - Body: `{"resource_id", "days", "start_minute", "end_minute", "timezone",
    "backup_days", "revision", "first", "carry_on"}`. `days` holds `mon` to `sun`, empty for every day.
    The minutes count from midnight in `timezone`. Lets Patrol install updates on
    this one resource in that window. Returns `402` without Pro, `409` when the
    schedule changed since `revision`, and `422` when Patrol can't update it, or
    when `backup_days` is set for something Proxmox doesn't back up. An API token
    must belong to a person who may approve and run actions. `plan.machine` records
    which guest the schedule is for. If another guest gets the same VMID, Patrol
    sets `changed` in `status` and stops. It also stops after a failed update, and
    sets `plan.stopped`. Send `carry_on` as `true` to let it go on, for the guest that
    is there now. Without it, a save changes only the schedule. Set `first` on the one
    resource that gets updates before the others with the same schedule. It is taken
    off the one that had it. `plan.held` says since when, and why, nothing is
    installed. Its `by_other` is set when the cause is a failed update elsewhere.
- `POST /api/ai/patrol/updates` (`ai:execute`, and permission to approve and
  execute actions, Pro only)
  - Body: `{"resource_id", "revision"}`. Installs what is waiting without waiting
    for the window, under the rules of the saved schedule. Patrol starts on its next
    round, so read `plan.last_run` for the result. Returns `402` without Pro, `409`
    when the schedule changed since `revision`, and `422` when there is no schedule
    or Patrol can't update it. Returns `409 patrol_changes_stopped` while all
    Patrol changes are stopped.
- `DELETE /api/ai/patrol/updates?resource_id={resource_id}` (`ai:execute`, and
  permission to approve and execute actions)
- `GET /api/ai/patrol/history` (`ai:execute`)
- `GET /api/ai/patrol/runs` (`ai:execute`, optional `limit`, default 30 and at most 100)
- `GET /api/ai/patrol/runs/{id}` (`ai:execute`)
  - Returns one retained Patrol run by the `id` from `GET /api/ai/patrol/runs`.
    Percent-encode the ID in the path. Tool-call arrays are omitted unless
    `?include=tool_calls`. Returns `400` when the ID is empty, `404`
    (`not_found`) when no retained run has that ID, and `503`
    (`service_unavailable`) when the Patrol service is unavailable.
  - Tool calls hold what Patrol read from monitored hosts (file contents, logs
    and command output). Both run routes return them only to a caller with
    permission to execute actions, as running a command on a host through the
    Assistant needs. Other callers get the run without `tool_calls`, even with
    `?include=tool_calls`.
- `GET /api/ai/patrol/stream` (`ai:execute`)
  - Server-sent events for live Patrol progress. Send `Last-Event-ID` (or the
    `last_event_id` query parameter) to resume after the last event `id`;
    replay is best-effort. `tool_end` events carry `tool_output` only for a
    caller with permission to execute actions.
- `POST /api/ai/patrol/run` (admin, `ai:execute`)
  - Community installs are limited to one successful full run per hour and
    get `429 patrol_rate_limited` until it has passed. Pro and Cloud have no
    cap.
- `POST /api/ai/patrol/acknowledge` (`ai:execute`)
- `POST /api/ai/patrol/dismiss` (`ai:execute`, optional `note` requires permission to execute actions)
- `POST /api/ai/patrol/findings/note` (`ai:execute`, and permission to execute actions: Patrol reads the note)
- `POST /api/ai/patrol/resolve` (`ai:execute`, optional `resolution_note` requires permission to execute actions)
- `POST /api/ai/patrol/snooze` (`ai:execute`)
- `POST /api/ai/patrol/suppress` (`ai:execute`, in a session an administrator or organization manager)
- `GET /api/ai/patrol/suppressions` (`ai:execute`)
- `POST /api/ai/patrol/suppressions` (`ai:execute`, in a session an administrator or organization manager)
- `DELETE /api/ai/patrol/suppressions/{id}` (`ai:execute`, in a session an administrator or organization
  manager, except a `finding_` row, which reopens a dismissed finding)
- `GET /api/ai/patrol/dismissed` (`ai:execute`)

`acknowledge`, `dismiss`, `findings/note`, `resolve`, `snooze` and `suppress` take a
JSON body with the `finding_id` to change:

- `snooze` also needs `duration_hours`. Anything over 168 (7 days) is saved as 168.
- `dismiss` also needs `reason`: `not_an_issue`, `expected_behavior` or `will_fix_later`.
- `findings/note` also takes `note`.

`POST /api/ai/patrol/suppressions` takes `description` (required), `resource_id`,
`resource_name` and `category` (`performance`, `capacity`, `reliability`, `backup`,
`security` or `general`). Leaving out the resource or the category makes the rule
match all of them, and is accepted only with `"allow_broad_scope": true`.

Patrol itself and managing its findings (acknowledge, snooze, suppress,
dismiss) are available on Community. Only the paid-labelled routes below
return `402`. Tokens issued for Pulse Mobile (`relay:mobile:access`) are also
accepted on the acknowledge, dismiss and snooze routes.

### Findings & Investigations
API tokens need `ai:execute`.
- `GET /api/ai/unified/findings`
- `GET /api/ai/findings/{id}/investigation`
- `GET /api/ai/findings/{id}/investigation/messages`
  - Tool outputs and tool result bodies are returned only to a caller with
    permission to execute actions. Other callers get the transcript without
    them.
- `POST /api/ai/findings/{id}/reinvestigate` (Pro, `ai:execute`, and permission to plan and execute actions)
  - Needs the `ai_autofix` entitlement (`402 license_required` otherwise) and a
    Patrol mode other than Watch only (`400 autonomy_disabled`). Returns
    `409 investigation_running` while one is already in progress.
- `POST /api/ai/findings/{id}/reapprove` (Pro, `ai:execute`; retired: it always
  returns `410 Gone` with error code `command_fix_retired`; approve typed
  actions through `POST /api/actions/{id}/decision` (`actions:approve`)
  instead)

### Approvals & Command Execution (Pro)
API tokens need `ai:execute`. A signed-in user needs permission to approve actions.
- `GET /api/ai/approvals`
- `GET /api/ai/approvals/{id}`
- `POST /api/ai/approvals/{id}/approve`
- `POST /api/ai/approvals/{id}/deny`
- `POST /api/ai/run-command` (instance admin, retired: always returns `410 Gone` with error code `raw_command_retired`. Use the typed resource actions that Pulse advertises instead)
- `GET /api/ai/agents` (`ai:execute`, connected agents via `/api/agent/ws`)

### Remediation Plans (Pro)
API tokens need `ai:execute`.
- `GET /api/ai/remediation/plans`
- `GET /api/ai/remediation/plan?plan_id=<id>`
- `POST /api/ai/remediation/approve` (`ai:execute`; retired: on Pro builds it always returns `410 Gone` with error code `command_remediation_retired` after the licence, method and scope checks, and community builds return a licence-required response; approve typed actions through `POST /api/actions/{id}/decision` (`actions:approve`) instead)
- `POST /api/ai/remediation/execute` (admin, `ai:execute`; retired: on Pro builds it always returns `410 Gone` with error code `command_remediation_retired` after the licence, method and scope checks, and community builds return a licence-required response)
- `POST /api/ai/remediation/rollback` (admin, `ai:execute`; retired: on Pro builds it always returns `410 Gone` with error code `command_remediation_retired` after the licence, method and scope checks, and community builds return a licence-required response; no rollback runs through this endpoint)

### Intelligence & Forecasting
API tokens need `ai:execute`.
- `GET /api/ai/intelligence`
- `GET /api/ai/intelligence/patterns`
- `GET /api/ai/intelligence/predictions`
- `GET /api/ai/intelligence/correlations`
- `GET /api/ai/intelligence/changes`
- `GET /api/ai/intelligence/baselines`
- `GET /api/ai/intelligence/remediations`
- `GET /api/ai/intelligence/anomalies`
- `GET /api/ai/intelligence/learning`
- `GET /api/ai/forecast` (params: `resource_id`, `metric`, optional `resource_name`, `horizon_hours` (default 24), `threshold` (default 90))
- `GET /api/ai/forecasts/overview` (optional `metric` (default `cpu`), `horizon_hours` (default 168), `threshold` (default 90))
- `GET /api/ai/learning/preferences` (optional `resource_id`)
- `GET /api/ai/proxmox/events`
- `GET /api/ai/proxmox/correlations`
- `GET /api/ai/incidents` (optional `resource_id`, `limit`)
- `GET /api/ai/incidents/{resourceId}` (optional `limit`)
- `GET /api/ai/circuit/status`

### Knowledge Base
- `GET /api/ai/knowledge?guest_id=<id>`
- `POST /api/ai/knowledge/save`: body `guest_id`, `category`, `title` and `content`.
- `POST /api/ai/knowledge/delete`: body `guest_id` and `note_id`.
- `GET /api/ai/knowledge/export?guest_id=<id>`
- `POST /api/ai/knowledge/import`: body `guest_id` and `notes`, each with `category`, `title` and `content`. **This replaces the guest's existing notes** unless the body sets `"merge": true`.
- `POST /api/ai/knowledge/clear`: body `guest_id` and `"confirm": true`. Deletes every note for that guest.

Patrol reads saved notes on runs that can run commands on hosts, so `save`,
`delete`, `import` and `clear` need `ai:execute` and permission to execute
actions, as on the Actions routes. Reading and exporting notes needs `ai:chat`.

### Debug
- `GET /api/ai/debug/context` (instance admin, `settings:read`)

### Cost Tracking
- `GET /api/ai/cost/summary` (instance admin, `settings:read`): optional `days`, default 30 and at most 365.
- `GET /api/ai/patrol/cost-preview` (`settings:read`): optional `model` as `provider:model` and `interval_minutes`. Projects Patrol's 30-day cost for a model and schedule from Pulse's price table and the install's run history, with the per-run token assumption, 30-day spend against budget, and a recommended schedule.
- `GET /api/ai/patrol/model-guidance` (`settings:read`): recommended, suggested, and caution markers for the Patrol model pickers, plus this install's cached readiness pass.
- `POST /api/ai/cost/reset` (instance admin, `settings:write`)
- `GET /api/ai/cost/export` (instance admin, `settings:read`)

## 📈 Metrics Store

Auth required: `monitoring:read`.

### Store Stats
`GET /api/metrics-store/stats`
Returns status, row counts, and write-pipeline health for the persistent SQLite metrics store: `enabled`, `dbSize`, `countsAvailable`, `rawCount`, `minuteCount`, `hourlyCount`, `dailyCount`, `totalWrites`, `bufferSize`, `writeQueueDepth`, `writeQueueCapacity`, `droppedBatches`, `writeStalled`, `writeStallDurationSeconds`, `activeWritePhase`, `consecutiveWriteErrors`, `lastWriteError`, `lastFlush`, `lastRollup`, and `lastRetention`. When persistent storage is not initialized, returns `{"enabled": false, "error": "Persistent metrics store not initialized"}`.

### History
`GET /api/metrics-store/history`
Returns historical metric series for a resource and time range.

Query params:
- `resourceType` (required): `node`, `storage`, `agent`, `disk`, `k8s` (or the Kubernetes kinds `pod`, `k8s-cluster`, `k8s-node`, `k8s-deployment`, which read the same history), `vm`, `system-container`, `oci-container`, `app-container`, `docker-host`
- `resourceId` (required)
- `metric` (optional): `cpu`, `memory`, `disk`, etc. Omit for all metrics
- `range` (optional): Positive whole days (for example `7d`, `90d`) or a duration like `30m` or `24h`. Omitted or blank defaults to `24h`. Maximum `365d` (`8760h`) per request. Invalid or longer ranges return `400`.
- `start`, `end` (optional, mutually exclusive with `range`): Positive integer Unix-millisecond timestamps for an exact custom window. Both must be provided once when either is supplied, `end` must be greater than `start`, the span must be between `1s` and `365d`, and `end` cannot be in the future. Conflicting or invalid values return `400`.
- `maxPoints` (optional): Downsample to a target number of points

> **Plans**: The same request limit applies on every plan. The answer includes only observations that storage retention still keeps.
Responses include resolved `start` and `end` Unix-millisecond bounds and set `range` to `"custom"` when queried with `start` and `end`.
An explicit `metric` returns a `points` array; omitting it returns a `metrics`
object keyed by metric name. Use the source ID and type from the affected
chart's request, not its display name or an internal store type. Older
`container`, `dockerHost`, `dockerContainer`, `guest` and `docker` query values
are unsupported. See [Metrics History](METRICS_HISTORY.md#api-access) for
private one-shot reads, response sources and empty-history troubleshooting.

---

## 🤖 Agent Endpoints

### Unified Agent (Recommended)
`GET /download/pulse-agent`
Downloads the unified agent binary. Without `arch`, Pulse serves the local binary on the server host.

Optional query:
- `?arch=linux-amd64` (supported: `linux-amd64`, `linux-arm64`, `linux-armv7`, `linux-armv6`, `linux-386`, `darwin-amd64`, `darwin-arm64`, `freebsd-amd64`, `freebsd-arm64`, `windows-amd64`, `windows-arm64`, `windows-386`)

The response includes `X-Checksum-Sha256` for verification.

The unified agent combines host, Docker, and Kubernetes monitoring. Use `--enable-docker` or `--enable-kubernetes` to enable additional metrics.

See [UNIFIED_AGENT.md](UNIFIED_AGENT.md) for installation instructions.

### Agent Version (Public)
`GET /api/agent/version` (also accepts `HEAD`)
Public, uncached (`Cache-Control: no-store`) endpoint returning the target agent binary version (including its `v` prefix matching `pulse-agent --version`) for agent update checks.

### Agent Fleet Diagnostics
`GET /api/agents/diagnostics` (admin, `settings:read`)
Returns read-only fleet triage for reported host, Docker / Podman, and Kubernetes agents, including liveness, version drift, profile deployment drift, identity-split evidence, and supported repair handoff hints. It does not enqueue remote actions.

### Unified Agent Installer Script
`GET /install.sh`
Serves the universal `install.sh` used to install `pulse-agent` on target machines.

### Unified Agent Installer (Windows)
`GET /install.ps1`
Serves the PowerShell installer for Windows.

### Submit Reports
- `POST /api/agents/agent/report` (`agent:report` token, or org admin session) - Agent metrics
- `POST /api/agents/docker/report` (`docker:report` token, or org admin session) - Docker container metrics
- `POST /api/agents/kubernetes/report` (`kubernetes:report` token, or org admin session) - Kubernetes cluster metrics

### Agent Management
`GET /api/agents/agent/lookup?id=<agent_id>`  
`GET /api/agents/agent/lookup?hostname=<hostname>`  
Looks up an agent by ID or hostname/display name. Requires `agent:report`.

`POST /api/agents/agent/uninstall` (`agent:report` token, or an admin session)  
Agent self-unregister during uninstall: a token holding `agent:report` removes the agent that token owns. Without a token, only an admin session can remove an agent this way.

`POST /api/agents/agent/unlink` (admin, `settings:write`)  
Unlinks an agent from a Proxmox node without uninstalling the agent or removing
the monitored node. Send the agent's exact canonical ID, not a display name,
resource ID or node ID:

```json
{ "agentId": "canonical-agent-id" }
```

The agent keeps reporting. The explicit unlink is saved so automatic matching
does not immediately reattach it, including after a server restart. This changes
monitoring attribution; confirm that the agent and node really represent
different machines before unlinking, and check their monitoring afterwards.
Do not delete, reinstall or re-enrol an agent as a substitute.

Older associations with unknown provenance are preserved rather than guessed to
be automatic: an inference repair does not necessarily clear an existing link.
See [a NAS shown as a Proxmox node](TROUBLESHOOTING.md#a-nas-is-shown-as-a-proxmox-node).
This endpoint is distinct from `POST /api/resources/{id}/unlink`, whose
`targetId` selects a resource pair, not an agent-to-node association. Keep the
existing authentication and CSRF protections; never put credentials in a URL,
command line or issue.

`DELETE /api/agents/agent/{agent_id}` (admin, `settings:write`)  
Removes an agent from state.

`POST /api/agents/agent/{agent_id}/allow-reenroll` (admin, `settings:write`)  
Clears the removal block left by `DELETE /api/agents/agent/{agent_id}` so the agent can report again. Returns `{"success": true, "agentId": "<agent_id>"}`. Other methods return `405`.

### Agent Linking (Admin)
- `POST /api/agents/agent/link` (admin, `settings:write`)
- `POST /api/agents/agent/unlink` (admin, `settings:write`)

### Agent Remote Config
`GET /api/agents/agent/{agent_id}/config`  
Returns the server-side config payload for an agent (used by remote config and debugging). Token callers need `agent:config:read` (or a compatible bound `agent:report` token) for their own agent, or `agent:manage` / `settings:write` for management reads. Browser and proxy sessions require organization administrator access. Among API tokens, assigned HTTP availability-check credentials and request bodies are returned only to the token that agent reports under (other tokens receive redacted targets, while organization administrator browser and proxy sessions also receive them).
The `config` object includes the merged desired settings, command enablement
decision, and desired-config metadata. When signing is configured, the
signature remains backward-compatible with legacy agents: it covers
`agentId`, `commandsEnabled`, `settings`, `issuedAt`, and `expiresAt`.
`desiredConfig` is computed from the signed command decision plus the
agent-applied settings keys and returned as tamper-evident metadata for newer
clients to recompute and compare.

```json
{
  "success": true,
  "agentId": "agent-123",
  "config": {
    "commandsEnabled": true,
    "settings": {
      "enable_docker": true
    },
    "desiredConfig": {
      "version": "host-agent-config/v1",
      "hash": "sha256:..."
    },
    "issuedAt": "2026-05-13T17:00:00Z",
    "expiresAt": "2026-05-13T17:15:00Z",
    "signature": "..."
  }
}
```

`PATCH /api/agents/agent/{agent_id}/config` (admin, `agent:manage`)  
Updates server-side config for an agent (e.g., `commandsEnabled`).

### Agent Enrollment and Cluster Deployment
- `POST /api/agents/agent/enroll` (`agent:enroll` bootstrap token): exchanges a single-use, job- and target-bound bootstrap deploy token for a long-lived, host-bound runtime token (`runtimeToken`, `runtimeTokenId`, `reportInterval`). Accepts up to 1 MiB JSON (`hostname` required, and `commandsEnabled: true` adds `agent:exec` alongside `agent:report`, `agent:config:read`, `docker:report`, and `kubernetes:report`). Validates expected node binding when set and returns `409 Conflict` if the target is not `enrolling`/`installing` or the bootstrap token was already consumed.
- `GET /api/clusters/{clusterId}/agent-deploy/candidates` (instance admin, `settings:read`): lists cluster nodes eligible for agent deployment together with connected-agent status.
- `POST /api/clusters/{clusterId}/agent-deploy/preflights` (instance admin, `settings:write`): starts a cluster agent-deployment preflight run from `sourceAgentId` (JSON body up to 1 MiB).
- `GET /api/agent-deploy/preflights/{preflightId}` (org admin, `settings:read`): returns the status and per-target results of a preflight run.
- `GET /api/agent-deploy/preflights/{preflightId}/events` (org admin, `settings:read`): streams Server-Sent Events (SSE) for a preflight run. Revoking or expiring the calling token closes the stream.
- `POST /api/clusters/{clusterId}/agent-deploy/jobs` (instance admin, `settings:write`): creates a cluster agent-deployment install job from a preflight (`sourceAgentId`, `preflightId`, `targetNodeIds`, `mode`, `maxParallel`, optional `retryPolicy`), returning `jobId`, `acceptedTargets`, `skippedTargets`, and `eventsUrl`.
- `GET /api/agent-deploy/jobs/{jobId}` (org admin, `settings:read`): returns the status and per-target state of a deploy job.
- `GET /api/agent-deploy/jobs/{jobId}/events` (org admin, `settings:read`): streams Server-Sent Events (SSE) for a deploy job. Revoking or expiring the calling token closes the stream.
- `POST /api/agent-deploy/jobs/{jobId}/cancel` (org admin, `settings:write`): cancels a running deploy job.
- `POST /api/agent-deploy/jobs/{jobId}/retry` (instance admin, `settings:write`): retries failed targets on a deploy job (an empty body retries all failed targets, or send an optional JSON body up to 1 MiB).

### Collector Authority Reduction and Action-Runner Credentials
- `POST /api/agents/collector/reduce-authority` (`agent:report` bearer token): irreversible self-service scope reduction for a bound host-agent collector token during safe-profile migration. Accepts a strict JSON body up to 16 KiB (`{ "agentId": "...", "hostname": "..." }`) matching the caller's exact organization, `bound_agent_id`, and `bound_hostname`, reduces scopes to the monitoring-collector allowlist, invalidates any active legacy exec session, and returns `204 No Content`. It can never add a scope or target another token.
- `POST /api/agents/action-runner/credential` (instance admin, `settings:write`, `actions:execute`): operator-only route that mints a host-bound, typed `pulse-agent-runner` credential for a monitored host (`{ "agentId": "...", "hostname": "...", "name": "..." }`, strict JSON up to 16 KiB). Returns `201 Created` (`Cache-Control: no-store`) with `token`, `tokenId`, `organizationId`, `agentId`, `hostname`, `runtimeRole`, `actionCapability`, `activationPending`, and optional `activationDeadline`. A monitoring collector credential cannot mint or upgrade itself into remediation authority.
- `PATCH /api/agents/action-runner/credential` (`agent:exec` bearer token): self-activation called by a replacement action runner after durably storing its pending credential (`{ "agentId": "...", "hostname": "..." }`, strict JSON up to 16 KiB). Promotes the pending runner session, revokes the predecessor credential, and returns `204 No Content` (`409 Conflict` if the session is unavailable or the credential hash is ambiguous).
- `DELETE /api/agents/action-runner/credential` (`agent:exec` bearer token): self-revocation called by an action runner to revoke only its own exact tenant/host binding (`{ "agentId": "...", "hostname": "..." }`, strict JSON up to 16 KiB). Returns `204 No Content`. Browser and session authentication is rejected (`403 Forbidden`).
- `DELETE /api/agents/action-runner/credential/activation` (`agent:exec` bearer token): rollback-safe cancellation of a still-pending replacement action-runner credential. Accepts no request body (`400 Bad Request` if any body bytes are sent), durably removes and tombstones the pending replacement, and returns `204 No Content` (`409 Conflict` once activation has already committed).

### Legacy `/api/agents/host/*` Compatibility Aliases
Pulse still serves compatibility aliases under `/api/agents/host/*` (`/api/agents/host/report`, `/api/agents/host/lookup`, `/api/agents/host/enroll`, `/api/agents/host/uninstall`, `/api/agents/host/link`, `/api/agents/host/unlink`, and `/api/agents/host/{agent_id}` for `/config`, `/allow-reenroll`, and `DELETE`) with the same authentication, scopes, and handler semantics as `/api/agents/agent/*`. New integrations should use `/api/agents/agent/*`.

### Docker / Podman Module Management (Admin)
These routes manage Docker / Podman telemetry and container actions reported by the Docker / Podman module inside the installed `pulse-agent` binary.

- `POST /api/agents/docker/commands/{commandId}/ack` (`docker:report`)
- `DELETE /api/agents/docker/runtimes/{agentId}` (`docker:manage`, supports `?hide=true` or `?force=true`). A removed host cannot report again until you allow it. With `?force=true` this also works for a host that stopped reporting before Pulse restarted and is no longer listed but still has open alerts.
- `POST /api/agents/docker/runtimes/{agentId}/allow-reenroll` (`docker:manage`)
- `PUT /api/agents/docker/runtimes/{agentId}/unhide` (`docker:manage`)
- `PUT /api/agents/docker/runtimes/{agentId}/pending-uninstall` (`docker:manage`)
- `PUT /api/agents/docker/runtimes/{agentId}/display-name` (`docker:manage`)
- `POST /api/agents/docker/runtimes/{agentId}/check-updates` (`docker:manage`)
- `POST /api/agents/docker/log-tail` (org admin, `docker:manage`): reads a bounded live container log tail (`Cache-Control: no-store`, JSON `{ "lines": [...], "truncated": false }`, with no history or persistence). Accepts up to 2 KiB JSON (`{ "hostId": "...", "containerId": "<64-char ID>" }`) and requires live logs enabled on the host with no identity conflict (`409` if unavailable, `429` if a log read is already in progress on that host or the 16 per-org / 128 global slot cap is reached, `504` after 90 seconds if the runtime does not respond, `403` if access expires while waiting).
- `POST /api/agents/docker/log-tail/result` (`docker:report` reporting token): agent callback delivering a bounded container log tail (up to 32 KiB JSON body, returning `204 No Content`, or `404` if the waiting log read expired).
- `POST /api/agents/docker/runtimes/{agentId}/update-all` (`docker:manage`) — retired, returns `410 Gone`; container updates run as reviewed per-container actions through `/api/actions`
- `POST /api/agents/docker/containers/update` (`docker:manage`) — retired, returns `410 Gone`; use the `/api/actions` plan/decision/execute flow instead

### Kubernetes Agent Management (Admin)
- `DELETE /api/agents/kubernetes/clusters/{clusterId}` (`kubernetes:manage`) — removes the cluster and blocks re-enrollment until `allow-reenroll`; takes no `hide` or `force` query parameters
- `POST /api/agents/kubernetes/clusters/{clusterId}/allow-reenroll` (`kubernetes:manage`)
- `PUT /api/agents/kubernetes/clusters/{clusterId}/unhide` (`kubernetes:manage`)
- `PUT /api/agents/kubernetes/clusters/{clusterId}/pending-uninstall` (`kubernetes:manage`)
- `PUT /api/agents/kubernetes/clusters/{clusterId}/display-name` (`kubernetes:manage`)

### Agent Profiles (Pro)
Requires the `agent_profiles` capability (included in Pulse Pro, Business, and Enterprise).
`GET /api/admin/profiles/` (admin, `settings:write`, Pro)
`POST /api/admin/profiles/` (admin, `settings:write`, Pro)
`GET /api/admin/profiles/{id}` (admin, `settings:write`, Pro)
`PUT /api/admin/profiles/{id}` (admin, `settings:write`, Pro)
`DELETE /api/admin/profiles/{id}` (admin, `settings:write`, Pro)
`GET /api/admin/profiles/schema` (admin, `settings:write`, Pro)
`POST /api/admin/profiles/validate` (admin, `settings:write`, Pro)
`POST /api/admin/profiles/suggestions` (admin, `settings:write`, Pro)
`GET /api/admin/profiles/changelog` (admin, `settings:write`, Pro)
`GET /api/admin/profiles/deployments` (admin, `settings:write`, Pro)
`POST /api/admin/profiles/deployments` (admin, `settings:write`, Pro)
`GET /api/admin/profiles/{id}/versions` (admin, `settings:write`, Pro)
`POST /api/admin/profiles/{id}/rollback/{version}` (admin, `settings:write`, Pro)
`GET /api/admin/profiles/assignments` (admin, `settings:write`, Pro)
`POST /api/admin/profiles/assignments` (admin, `settings:write`, Pro)
`DELETE /api/admin/profiles/assignments/{agent_id}` (admin, `settings:write`, Pro)

Every profile route requires admin access and the `agent_profiles` licence feature (HTTP 402 when unlicensed). Token callers also need `settings:write` on every profile route, including GET requests; session requests are not subject to the token scope check. Use the trailing slash on the collection path; the path without it is redirected, not served.

---

## Availability Checks

Agentless availability checks monitor endpoint-only devices and services with
ICMP ping, TCP port, UDP, DNS, HTTP, or HTTPS probes. They are managed from
**Settings → Monitoring → Availability checks** or, once a check exists, the
**Availability** page (`/availability`), and are also exposed through the API
for automation.

### Target Management

- `GET /api/availability-targets` (admin, `settings:read`) - List configured targets and latest probe status.
- `POST /api/availability-targets` (admin, `settings:write`) - Add a target.
- `PUT /api/availability-targets/{id}` (admin, `settings:write`) - Update a target.
- `DELETE /api/availability-targets/{id}` (admin, `settings:write`) - Remove a target.
- `POST /api/availability-targets/test` (admin, `settings:write`) - Test an unsaved target. If the body includes the `id` of a saved target, that target's stored HTTP credentials are reused, but only while the HTTP scheme, host and port are unchanged.
- `POST /api/availability-targets/{id}/test` (admin, `settings:write`) - Test a saved target.
- `GET /api/availability-targets/docker-suggestions` (admin, `settings:read`) - List published container ports that have no check. Ports Pulse cannot check carry a `skipReason`: `loopback_only`, `not_http` or `no_host_address`.
- `POST /api/availability-targets/docker-suggestions` (admin, `settings:write`) - Add an HTTPS or HTTP check for answering ports. Required: `ports` entries echo `{"hostId", "containerId", "containerName", "privatePort", "publicPort", "address"}` from GET. Empty/old input: `400`; changed ports: `409 docker_ports_changed`, no checks added. Refresh and review. Optional `hostId` narrows selection. Returns `created`, `unanswered` (probe errors), `skipped` and `remaining`.

Target payload fields:

- `name` - Display name.
- `targetKind` - what the check is on: `service`, `machine`, `router`, `switch`, `access_point`, or `device`, defaulting to `service`. The map draws a router, switch or access point as that device.
- `address` - Hostname, IP address, or URL.
- `protocol` - `icmp`, `tcp`, `udp`, `dns`, `http`, or `https`. The input alias `ping` is accepted and is stored/returned as canonical `icmp`.
- `port` - Required for `tcp`/`udp`, optional for `dns` (defaults to `53`) and `http`/`https`, and omitted for `icmp`.
- `dns` - Required for `dns` targets: `{ "queryName": "example.com", "recordType": "A", "transport": "udp", "expectedValue": "93.184.216.34" }`. Supported record types are `A`, `AAAA`, `CNAME`, `TXT`, `MX`, `NS`, `SRV`, and `PTR` (defaults to `A`). Supported transports are `udp` (default) and `tcp`. `expectedValue` is optional.
- `path` - Optional HTTP path.
- `udpMode` - For UDP, `response_required` (default) or `open_or_filtered`. The latter reports silence as indeterminate and fails only on an explicit rejection.
- `udpRequest` - UTF-8 request bytes, up to 512 bytes. Required by `response_required`; optional in `open_or_filtered` mode.
- `udpExpectedResponse` - Optional exact UTF-8 response, up to 4096 bytes.
- `enabled` - Whether the target is scheduled.
- `pollIntervalSeconds` - Minimum 10 seconds; defaults to 60.
- `timeoutMillis` - Minimum 250 milliseconds; defaults to 2000.
- `failureThreshold` - Number of consecutive failures before alerting, up to 10. Defaults to 2.
- `linkedResourceId` - Optional resource id hint for attaching the probe facet to an existing resource.
- `certificateMonitoringDisabled` - Explicit HTTPS-only opt-out; certificate validity monitoring is enabled by default.
- `certificateExpiryWarningDays` - HTTPS certificate expiry warning window; defaults to 30 days.
- `http.method` - `GET` (default), `HEAD` or `POST`. Without any `http` object, Pulse sends `HEAD` and falls back to `GET`.
- `http.expectedStatusMin` / `http.expectedStatusMax` - Status codes that count as up. Defaults to 200 through 399.
- `http.textContains`, or `http.jsonPath` with `http.jsonEquals` - Optional response content to require.
- `http.authentication` - `{"type": "basic", "username": "...", "password": "..."}` or `{"type": "bearer", "bearerToken": "..."}`. Leave it out for no authentication.
- `http.headers` - Up to 16 `{"name": "...", "value": "..."}` entries.
- `http.body` - Request body for `POST`, up to 8192 bytes. The body, passwords, tokens and header values are never returned. See [Availability checks](AVAILABILITY.md) for when an edit needs them entered again.
- `http.tlsFingerprintSha256` - Optional SHA-256 fingerprint of the HTTPS server's leaf certificate. An HTTPS check whose `http` contract sends authentication, header values or a body verifies the server's certificate chain and host name before sending them, and fails without sending them otherwise. Set this to pin a certificate that the host running the check (this server or the assigned agent) does not trust. The refused certificate is returned as `certificate.fingerprintSha256` by the test endpoints and in `status`. Colons and upper case are accepted.
- `http.insecureSkipVerify` - Explicit opt-out: send the request to the HTTPS server whatever certificate it presents. Ignored when a fingerprint is pinned.
- `observationLocationIds` - Observation locations for this one logical check: `pulse:local` for this Pulse server and `agent:<host-agent-id>` for a connected agent. Agent locations require the Pro `external_probe` entitlement. Include `pulse:local` only when a local observation is wanted; agent-only sets do not also run locally. Each location retains separate evidence rather than treating one path failure as a universal outage.
- `probeAgentId` - Compatibility field for single-location clients. A non-empty registered host-agent ID selects that agent; an explicit empty string selects local execution. When updating only this field, omit `observationLocationIds`. For multi-location updates, send the complete desired `observationLocationIds` set and clear `probeAgentId` to `""` so a legacy value cannot override a single-location edit.

External agents collect observations, but alert evaluation and notification
delivery still depend on the Pulse server. Missing reports are not proof of a
target outage. See [probe coverage and outage limits](CONFIGURATION.md#external-probes-pro).

An explicit `linkedResourceId` is authoritative and fails closed when it
cannot resolve. A link to a Docker container follows it when it is recreated under
the same name on the same host. `linkedContainer` holds what Pulse remembers for
that. It is read-only, and ignored in requests. Without it, Pulse correlates only on one exact normalized IP
or hostname match. Zero matches remain standalone and multiple matches remain
ambiguous; Pulse does not guess. Every configured target remains a distinct
`network-endpoint` in `/api/resources`, including correlated targets. A
correlated target also projects an additive `availability` /
`availabilityChecks` facet onto the matched resource and exposes an outgoing
`checks` relationship from the check resource. The check row remains the owner
of probe status, incidents, evidence, and history.

Example ping-only target:

```json
{
  "name": "Garage temperature sensor",
  "targetKind": "device",
  "address": "garage-sensor.local",
  "protocol": "ping",
  "enabled": true
}
```

The create response and subsequent reads return `"protocol": "icmp"`.

### History

- `POST /api/availability-history` (`monitoring:read`) - Recent state and latency history for up to 200 availability targets in one request. Body: `{"targetIds": ["<target-id>"], "range": "24h"}`. `targetIds` is required; blank and duplicate IDs are dropped, and at most 200 unique IDs are accepted. `range` is optional (default `24h`). Allowed ranges are `1h`, `6h`, `12h`, `24h`, `7d`, `14d`, `30d`, `90d`, and `365d`. Ranges are not plan-limited; the response holds what storage retention still keeps. Non-POST methods return `405`.

Response (`200`): `start` and `end` (UTC, end truncated to the minute) and `targets`. Each target has `targetId` and either `summary` (`reachableSeconds`, `unreachableSeconds`, `indeterminateSeconds`, `unknownSeconds`, `coveragePercent`, optional `availabilityPercent`, optional `reachableLatencyMillis`) with `buckets` (at most 120) and, only when present, `revisionBoundaries`; or an `error` with code `not_found` when the ID is not a configured target. An unknown ID does not fail the batch.

Errors: `400` with `invalid_request` (malformed JSON, unknown fields, or body over 32 KiB), `missing_target_ids`, `too_many_target_ids`, or `invalid_range`. Server-side failures return `500` or `503` with a typed error code.

---

## Proxmox Mail Gateway

- `GET /api/pmg/instances` (`monitoring:read`): current mail data for each [Proxmox Mail Gateway](MAIL_GATEWAY.md) connection, as `{"data": [...], "meta": {"total": 1}}`. Each instance has its `nodes` with queue counts (`queueStatus`), `mailStats`, hourly `mailCount`, `spamDistribution`, `quarantine` counts, `relayDomains`, `domainStats`, `connectionHealth` and `lastUpdated`. Optional `id` or `name` returns only the exact match, ignoring case.

---

## 🐟 TrueNAS

TrueNAS connection management endpoints for adding, testing, and removing TrueNAS SCALE/CORE instances.

### Connection Management (Admin)
- `GET /api/truenas/connections` (admin, `settings:read`): list configured TrueNAS connections with secrets redacted plus `poll`, `observed`, and `transport` runtime status summaries. When host Disk I/O totals are absent while individual disks report, `observed.telemetry` includes `diskTotalGap` (`member_without_reading` or `readings_not_simultaneous`), `diskTotalMissingCount`, and `diskTotalMissingDevices` (up to 16 disk names) without relaxing the host total to a partial sum. On TrueNAS CORE over legacy REST, FreeBSD GPT partition entries (`<disk>p<n>`) are excluded from the whole-disk total and `diskTotalMissingDevices` when their parent whole disk is listed in the same reporting catalogue, while missing parent readings remain unknown and unpaired members and TrueNAS SCALE are unchanged.
- `POST /api/truenas/connections` (admin, `settings:write`) — Add a new TrueNAS connection.
- `POST /api/truenas/connections/test` (admin, `settings:write`) — Test a TrueNAS connection before saving.
- `POST /api/truenas/connections/{id}/test` (admin, `settings:write`): Live-test a saved connection with its stored credentials. An optional JSON body overrides fields for this test only and is not saved. Overriding the host, port or scheme without entering `apiKey` or `password` again returns `400` (`validation_error`). Returns `404` (`truenas_not_found`) for an unknown ID and `400` (`truenas_invalid_config` or `truenas_connection_failed`) on failure. The probe does not clear poll errors or advance poll freshness, so check the `poll` field from `GET /api/truenas/connections` to see whether ordinary polling has recovered.
- `POST /api/truenas/connections/preview` and `POST /api/truenas/connections/{id}/preview` (admin, `settings:write`): project the canonical monitored-system impact of adding or editing a TrueNAS connection without persisting changes. Previewing a changed address of a saved connection needs its secret again, as saving does.
- `DELETE /api/truenas/connections/{id}` (admin, `settings:write`) — Remove a TrueNAS connection.
- `PUT /api/truenas/connections/{id}` (admin, `settings:write`): update a saved TrueNAS connection. Send only the fields to change in a private JSON file. Omitted fields keep their stored values. A masked `apiKey` or `password` returned by a GET response is kept from the stored record, so never send a masked value as a new secret. Stored secrets are only kept for the same address: changing the host, port or scheme without entering `apiKey` or `password` again returns `400` (`validation_error`), also for a disabled connection. If both are stored, enter both, or send the unused one as an empty string. Spelling the same address differently is not a change. Saving does not test the connection. Setting `monitorDatasets`, `monitorPools`, and `monitorReplication` all to `false` is preserved as all off, so Pulse skips dataset, snapshot, pool, and replication queries while keeping system, disk, and alert reads active (only legacy pre-provenance configs without a recorded scope default all-false to all enabled on load). Returns 200 with the redacted connection, 400 `validation_error`, 404 `truenas_not_found`, or 403 `mock_mode_enabled` in mock mode.

TrueNAS resources (pools, datasets, disks, ZFS snapshots, replication tasks, alerts) are surfaced through the unified `/api/resources` endpoint with `source=truenas`.

---

## VMware vSphere (Early Access)

VMware vCenter connection management endpoints for adding, testing, previewing, updating, and removing vCenter connections. When VMware integration is explicitly disabled via `PULSE_ENABLE_VMWARE=false`, these routes return `404` (`vmware_disabled`).

### Connection Management (Admin)
- `GET /api/vmware/connections` (admin, `settings:read`) - List configured vCenter connections with secrets redacted plus `poll` and `observed` runtime status summaries.
- `POST /api/vmware/connections` (admin, `settings:write`) - Add a new vCenter connection. Returns `201` with the redacted connection, `400` `validation_error`, or `403` `mock_mode_enabled` in mock mode.
- `PUT /api/vmware/connections/{id}` (admin, `settings:write`) - Update a saved vCenter connection using a private JSON file. Unchanged masked passwords are preserved from the stored record, so never send a masked placeholder as a new secret. The stored password is only kept for the same address: changing the host or port without entering `password` again returns `400` (`validation_error`), also for a disabled connection. Returns `200` with the redacted connection, `400` `validation_error`, `404` `vmware_not_found`, or `403` `mock_mode_enabled` in mock mode.
- `DELETE /api/vmware/connections/{id}` (admin, `settings:write`) - Remove a configured vCenter connection. Returns `404` `vmware_not_found` for an unknown ID or `403` `mock_mode_enabled` in mock mode.
- `POST /api/vmware/connections/test` (admin, `settings:write`) - Test a draft vCenter connection before saving. Returns host, VM, datastore, and network counts, `viRelease`, and any `degraded` or `issues` enrichment diagnostics, or `400` (`vmware_invalid_config` or `vmware_connection_failed`) on failure.
- `POST /api/vmware/connections/{id}/test` (admin, `settings:write`) - Live-test a saved vCenter connection with its stored credentials. An optional JSON body overrides fields for this test only without saving. Overriding the host or port without entering `password` again returns `400` (`validation_error`). When called without override fields, the test updates the connection's runtime test status summary on the VMware poller. Returns `404` (`vmware_not_found`) for an unknown ID and `400` (`vmware_invalid_config` or `vmware_connection_failed`) on failure.
- `POST /api/vmware/connections/preview` and `POST /api/vmware/connections/{id}/preview` (admin, `settings:write`) - Project the canonical monitored-system impact of adding or editing a vCenter connection without persisting changes. Previewing a changed address of a saved connection needs its password again, as saving does.

VMware vSphere resources (ESXi hosts, VMs, datastores, networks, health signals, and activity) are surfaced through the unified `/api/resources` endpoint with `source=vmware` (or its `source=vmware-vsphere` alias).

---

## 📱 Relay / Pulse Mobile (retiring 31 March 2027)

End-to-end encrypted relay protocol for mobile connectivity.

> Relay pairing endpoints generate the QR code and deep link used by supported Pulse Mobile clients.

### Relay Configuration (Relay and Above, admin session or instance token)
- `GET /api/settings/relay` (instance admin session or instance token with `settings:read`, Relay+): get current relay configuration.
- `PUT /api/settings/relay` (instance admin session or instance token with `settings:write`, Relay+): update relay configuration.
- `GET /api/settings/relay/status` (instance admin session or instance token with `settings:read`, Relay+): get relay connection status.

### Mobile Onboarding (Relay and Above, admin session or scoped token)
- `GET /api/onboarding/qr` (admin session, or token with `relay:mobile:access` or `settings:read`, Relay+): generate QR code for Pulse Mobile pairing.
- `POST /api/onboarding/validate` (admin session, or token with `relay:mobile:access` or `settings:read`, Relay+): validate a mobile onboarding connection.
- `GET /api/onboarding/deep-link` (admin session, or token with `relay:mobile:access` or `settings:read`, Relay+): generate deep-link URL for mobile app.

---

## 🔌 WebSocket Endpoints

- `GET /ws` (authenticated, `monitoring:read`) – Primary UI WebSocket. Requires authentication, `monitoring:read` scope for API tokens, and organization membership (rechecked every 10 seconds).
- `GET /api/agent/ws` – Agent WebSocket used for AI command execution.
- `GET /api/agent/proxmox-proxy/ws` – Dedicated read-only outbound WebSocket for zero-VPN Proxmox VE and PBS API proxying (`GET /api2/json/...` only, without `--enable-commands` or `agent:exec`). Authenticates via agent registration using a non-expired API token with `agent:report` scope. Multi-organization tokens are rejected and existing `bound_agent_id` bindings are enforced.

---

> **Note**: This page covers the most common endpoints, not every one.


## When a token change times out

A lost response can follow a saved token change. **Do not repeat the change**
or assume the old credential still works. Keep a working, independent
administrator session. Do not use the token being edited or rotated as your
only way to check the result.

Use the [private-header helper](#-authentication) with a separate, already
authorised administrator credential to read the saved inventory. This sends no
change and saves the response privately:

```bash
pulse_api GET /api/security/tokens
```

The list contains **metadata only**, not raw secrets or complete organisation
and agent bindings. **Names are not unique.** Compare exact record IDs with the
original response or, where available, an existing rotation audit event's old
and new IDs. Do not identify a replacement from its name alone.

A single-record `GET /api/security/tokens/<id>` also returns metadata only.
**404 can mean absent or hidden from this caller**, not proof that rotation or
revocation succeeded. A 401, 403, failed read or incomplete response leaves the
result unknown. Do not widen a token's scopes or organisation access to read it.
Coordinate with other administrators before another write. A snapshot does not
prove an earlier request cannot still finish.

- **Edit:** PATCH keeps the record ID and secret. Compare the saved name and
  complete scope list with the intended change before considering another edit.
  Do not rotate or recreate the token to resolve an unconfirmed edit.
- **Rotation:** the old token stops working when its replacement is saved.
  A complete response already saved in a private file may contain the new
  secret. Check its record ID against the saved inventory before using it.
  A partial response is not a complete result. GET cannot recover the raw secret.
  If the secret is lost, first identify the **exact successor** and settle the
  original attempt. Then choose a separate, intentional rotation of that record
  from the independent administrator session. Rotation preserves its existing
  scopes, bindings, metadata and expiry. Save the one-time result privately and
  update only its intended consumers. This is not a replay of the old request.

If the successor or original outcome cannot be established, stop and
[get help](TROUBLESHOOTING.md#-getting-help) rather than guess, grant full access
or re-enrol agents. Keep tokens, private response files and inventory or audit
exports out of reports. Give only the original action, time and relevant
locally redacted error that you already have.

## Checking a saved token’s expiry

Keep a working, independent administrator session. Use the
[private-header helper](#-authentication) with a separate, already authorised
administrator credential for this read-only request:

```bash
pulse_api GET /api/security/tokens
```

Open the saved response privately and find the intended token by its exact
record ID, not its name. In a complete successful record, `expiresAt` gives the
saved expiry as an RFC 3339 timestamp. A trailing `Z` means UTC. A date in the
past according to the Pulse server’s clock means the token no longer authenticates,
even if it still appears in API Access or the inventory. If `expiresAt` is
absent from that record, the token has no configured expiry. A failed, partial
or hidden record leaves expiry unknown, not unlimited. Do not widen access
to read it.

**Created** (`createdAt`) and **Last used** (`lastUsedAt`) are not expiry dates.
A future expiry does not prove that the token still has access. Checking it
needs no edit, rotation or test request with that token. Keep the response
file and token metadata out of reports.

Pulse-issued `action-runner:<host>` tokens can have a short activation deadline
that Pulse clears on activation. Leave those credentials unchanged.
