# Proxmox Backup Server (PBS) Integration

This guide explains how to connect Pulse to your Proxmox Backup Server for comprehensive backup monitoring.

## Two Ways to Monitor PBS Backups

Pulse can monitor PBS backups in two ways:

### 1. Direct PBS Connection (Recommended)

Connect to the PBS API with a dedicated read-only token. An agent is not
required for these API-backed readings:

**Benefits:**
- ✅ Deduplication factor and storage efficiency stats
- ✅ PBS server health monitoring (CPU, memory, uptime)
- ✅ Datastore usage and namespace hierarchy
- ✅ Sync, verify, prune, and GC job status
- ✅ Backup owner information
- ✅ Faster queries (no PVE proxy overhead)

### 2. PVE Passthrough (Automatic)

If your PVE cluster has PBS storage configured, Pulse asks the PVE API for
backup archives using the saved PVE connection.

A read-only PVE token can show storage usage and completed backup tasks without
listing the archives. An empty list in Pulse does not mean no backups exist.
If you chose that scope, keep it. Do not grant storage administration just to
fill the list.

**Limitations:**
- ❌ No deduplication stats
- ❌ No PBS server health data
- ❌ No job monitoring
- ❌ Can be slow for encrypted PBS storage
- ❌ Limited metadata per backup

**Recommendation:** Start with a direct API connection when you need PBS
datastore, job or server status beyond the PVE passthrough. It uses a separate
read-only PBS token, even when PBS and PVE are on the same host. It can show
snapshots on PBS but not archives on local PVE storage.
[Check the expected restore points in Coverage](#backups-are-visible-but-coverage-says-unprotected)
against the correct guest. Use the provider's own backup records for archives
that Pulse cannot read.

Add a host agent only for extra local telemetry such as SMART and temperatures.
See [Agent Security](AGENT_SECURITY.md#proxmox-deployment-choices).

#### Keep the PVE token read-only

Proxmox VE lists backup archives only to a token that may also allocate and
delete them, so assisted setup gives the Pulse token `PVEDatastoreAdmin` on
`/storage`. If a direct PBS connection already supplies your backups, you can
leave that role out. The token then keeps `PVEAuditor` and the guest monitoring
role.

| Setup | How to choose it |
|---|---|
| Proxmox VE connection dialog | Tick **Pulse reads my backups from a PBS connection** before copying the command. In **Manual Token Setup**, ticking it hides the storage command |
| Agent installer (`install.sh`) | Add `--proxmox-backups-from-pbs` |
| Agent run without the installer | `--proxmox-backups-from-pbs` or `PULSE_PROXMOX_BACKUPS_FROM_PBS=true` |
| Pulse server installer on a Proxmox VE host | Set `PULSE_AUTO_BACKUP_PERMS=false` |

It is off by default. Before you turn it on:

- Pulse then does not list archives kept on Proxmox VE storage, such as local
  `vzdump` files. It shows the backups held on PBS.
- Pulse does not check that a PBS connection exists. Add it first.
- Each agent changes only its own token. In a cluster, set the option on every
  Proxmox VE agent.
- An agent that is already registered drops the role the next time it starts
  with the option, if it runs as root. The `pulse-monitor@pve` user keeps its
  role, because another Pulse server or node may use it. The token cannot use a
  role that it does not hold itself.
- `install.sh --update` keeps the choice. A full reinstall must name it again.
- `--proxmox-backups-from-pbs=false` stops leaving the role out, but does not
  give it back to an agent that is already registered. To restore it on that
  node, run this as root with the token ID shown in Proxmox:

  ```bash
  pveum aclmod /storage -token 'pulse-monitor@pve!<token-name>' -role PVEDatastoreAdmin
  ```

---

## Setting Up Direct PBS Connection

### Method 1: API-Only Connection (Recommended)

The Pulse server must be able to reach the PBS HTTPS URL you save below. If
Pulse runs at another site, use a private network or VPN. Do not forward the
PBS API port to the public internet. A host-only agent without
`--enable-proxmox` sends only local host readings and does not carry PBS
datastore status or backup history to Pulse.

**Zero-VPN outbound agent proxy (NAT or hosted Pulse Cloud):** When Pulse cannot
reach PBS directly over a LAN or VPN, a monitoring-only agent installed on the
PBS host with `--enable-proxmox --proxmox-type pbs` can proxy strictly
read-only `GET /api2/json/...` PBS API queries
over `/api/agent/proxmox-proxy/ws` without enabling `--enable-commands`,
granting `agent:exec`, or opening inbound firewall ports. The agent keeps its
local read-only PBS API token on disk in `proxmox-pbs-proxy.json` (`0600`),
dials local loopback (`https://127.0.0.1:8007`) pinning
`/etc/proxmox-backup/proxy.pem` when readable, and needs no PBS credentials in
Pulse. From `v6.12.0`, you can
[choose the agent route in Settings](AGENT_SECURITY.md#choose-the-polling-route-in-settings).
API clients set the same route with `proxyAgentId`.
Direct API-only remains preferred whenever Pulse can reach PBS
directly. See
[Read-Only Outbound Proxmox and PBS API Proxy](AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy).

Use a dedicated PBS monitoring user and token, not a root password. On a new
setup, run these commands in an administrator shell **on the PBS server**:

```bash
proxmox-backup-manager user create pulse-monitor@pbs --comment "Pulse monitoring"
proxmox-backup-manager user generate-token pulse-monitor@pbs pulse-token
proxmox-backup-manager acl update / Audit --auth-id pulse-monitor@pbs
proxmox-backup-manager acl update / Audit --auth-id 'pulse-monitor@pbs!pulse-token'
```

PBS tokens have their own permissions, limited by their owning user's
permissions. Grant `Audit` to **both the user and the token**. If either already
exists, inspect and reuse it instead of deleting it or rerunning token creation.
Do not disable privilege separation or grant `Admin` to work around a missing
permission.

The token secret is shown once. Save it privately and enter it only in Pulse's
**Token Value** field; do not paste it into a shell command, URL, screenshot or
issue report. Keep any terminal recording containing that output private.

In Pulse:
1. Open **Settings → Infrastructure → Add infrastructure** and choose
   **Proxmox Backup Server**.
2. Enter the PBS HTTPS URL, normally `https://pbs.example.com:8007`.
3. Select **API Token** and **Manual Token Setup**.
4. Enter **Token ID** `pulse-monitor@pbs!pulse-token` and its secret in
   **Token Value**.
5. Keep certificate verification enabled. For a self-signed certificate, use
   an independently verified **SSL Fingerprint**; see the TLS guidance below.
6. Test and save the connection. Check that the expected datastores and backups
   are visible, not just that the connection test succeeds.

### Method 2: Optional Host Agent

Use this only when you also need host-local telemetry. The Linux agent normally
runs as root; it is not required to fix API authentication or missing backup
permissions. Review [Agent Security](AGENT_SECURITY.md) first.

Create a separate Pulse token in **API Access**, using the **Agent** preset
for reporting and configuration reads; it does not include agent lifecycle
management (`agent:manage`). This is a **Pulse**
token, not the **PBS** token used above. Do not enable command execution just
for monitoring.

On the PBS host, enter an administrator root shell before preparing the private
file below. In the editor, save only the Pulse agent token, with no header or
quotes; never put the secret in a command argument. The preparation preserves
an existing file and refuses symlinked or non-regular credential paths. Stop
if it fails; do not continue to the installer:

```bash
(
  set -eu
  umask 077
  config_dir="$HOME/.config/pulse"
  credential_file="$config_dir/pbs-agent-token"
  if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ -L "$credential_file" ]; then
    printf 'Refusing a symlinked credential path.\n' >&2
    exit 1
  fi
  if [ -e "$credential_file" ] && [ ! -f "$credential_file" ]; then
    printf 'Credential file must be a regular file.\n' >&2
    exit 1
  fi
  mkdir -p "$config_dir"
  chmod 700 "$config_dir"
  touch "$credential_file"
  chmod 600 "$credential_file"
  vi "$credential_file"
)
```

Download the agent installer from **your Pulse server's HTTPS address**, then
inspect the saved script before running it. Replace the example Pulse URL in
both commands. Stop if the download fails; run the next command only after a
successful HTTP **200** download and inspection. This ignores curl configuration
and saves only a successful download to the installer path. It refuses an
existing installer rather than overwriting it; review that file locally before
deciding whether a new download is needed. Do not substitute GitHub's top-level
`install.sh`: that installs the Pulse server, not the agent.

```bash
(
  set -eu
  umask 077
  config_dir="$HOME/.config/pulse"
  installer_file="$config_dir/pbs-agent-install.sh"
  if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ ! -d "$config_dir" ]; then
    printf 'Prepare the private token directory first.\n' >&2
    exit 1
  fi
  if [ -e "$installer_file" ] || [ -L "$installer_file" ]; then
    printf 'Refusing to replace an existing installer path.\n' >&2
    exit 1
  fi
  chmod 700 "$config_dir"
  download_file=$(mktemp "$config_dir/pbs-agent-download.XXXXXX")
  curl_exit=0
  status=$(curl --disable --fail --silent --show-error --proto '=https' \
    --connect-timeout 5 --max-time 60 --output "$download_file" \
    --write-out '%{http_code}' https://pulse.example.com/install.sh) || curl_exit=$?
  printf 'HTTP %s\n' "$status"
  [ "$curl_exit" -eq 0 ] || exit "$curl_exit"
  [ "$status" = 200 ]
  mv -n "$download_file" "$installer_file"
  [ ! -e "$download_file" ]
)
```

```bash
bash "$HOME/.config/pulse/pbs-agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/pbs-agent-token" \
  --enable-proxmox --proxmox-type pbs --enable-docker=false
```

Do not bypass certificate checks to fetch or run the installer. Use a trusted
Pulse certificate or add `--cacert` with a CA file you verified separately.
A failed or redirected download is not an installer: do not run its temporary
file. Keep `--disable` first in both curl examples on this page; it ignores
local settings that could enable tracing, bypass TLS or follow redirects. See
[Unified Agent Setup](UNIFIED_AGENT.md) for installer trust and other profiles.
After installation, check a fresh agent report and the host's
`pulse-agent --version`; installation or hardware capacity alone does not prove
that every CPU, memory or History reading is available. Keep the token file
private and remove the bootstrap copy when no longer needed; do not remove the
installed agent's runtime credential.

---

## PBS Permissions

The Pulse monitoring user needs minimal permissions:

| Role | Path | Purpose |
|------|------|---------|
| `Audit` | `/` | Read-only access to all datastores, backups, and server status |

The `Audit` role provides:
- List datastores and their usage
- View backup groups and snapshots
- Read server status (CPU, memory, uptime)
- View job history and status

It does **not** allow:
- Creating, modifying, or deleting backups
- Running backup/restore operations
- Changing server configuration

---

## Multiple PBS Servers

If you have multiple PBS servers, add each one separately in Settings. Pulse will:
- Monitor each server independently
- Show backups from all servers under **Proxmox → Backups** (`/proxmox/backups`)
- Deduplicate if the same backup appears via both PVE passthrough and direct PBS

For the **Backups** number beside each datastore, see
[backup server counts](#what-the-backup-server-count-means). It is not a
verified-recovery total.

---

## Troubleshooting

### PBS is Active but missing from monitoring

**Active** in **Settings → Infrastructure** describes the configured
connection's polling health. It does not establish that Pulse has a matching
PBS resource, every datastore or fresh readings. A direct PBS API connection
does not require a Pulse Agent; adding one does not prove that the API path
recovered.

Use the existing views to distinguish what is missing:

| Observation | Where to look next |
| --- | --- |
| The PBS server itself is missing | Open **Proxmox → Backups** and look for its **Backup server** row. Note any existing search or view filter. The PBS VM/LXC in **Overview** is a different resource. If Proxmox navigation is absent too, retain that fact. |
| The server row exists, but datastores or backups are missing | Compare the affected view with the connection's existing collection scope. PVE passthrough backups do not establish that direct PBS inventory is available. Do not widen permissions or change scope just to diagnose the gap. |
| Current readings exist, but a chart is empty | Use the [PBS History checks](#pbs-is-connected-but-history-stays-empty) for that server and time range. An empty chart is not the same as a missing server. |

When reporting a missing server, keep the Pulse server version separate from
the PBS version and whether a Pulse Agent is installed. Say which existing
views lack it, whether Infrastructure says Active, and whether it was visible
before. A last known working version is useful only if already known; unknown
is valid. Use consistent aliases for private server names. Existing error text
or screenshots are enough to start; do not run Diagnostics, enable Debug or
collect a full response just to fill the report.

Do not delete and re-add the connection, replace tokens, install an agent,
restart PBS or Pulse, clear History or run a backup to make the server appear.
These actions can lose evidence or change the affected path. Keep certificate
verification and existing access restrictions intact. If the original incident
also involved an unresponsive guest or uncertain freeze/thaw, follow
[Backup safety](VM_DISK_MONITORING.md#backup-safety) before any live checks.

### "Connection Failed" Error

Check from the Pulse host or container's network, if possible. A request from
another machine does not prove that Pulse can reach PBS.

- **Address/network:** use the PBS HTTPS URL and port `8007`; check DNS, routing
  and the firewall before changing credentials.
- **TLS:** keep verification enabled. Use a certificate trusted by the Pulse
  runtime, or set its **SSL Fingerprint** after verifying the SHA-256 value
  through the PBS console or another already-trusted administrative channel.
  Do not accept a fingerprint solely from the failed connection. For example,
  on the PBS server you can inspect its public certificate (not its private key):

  ```bash
  openssl x509 -in /etc/proxmox-backup/proxy.pem -noout -fingerprint -sha256
  ```

  For renewal, a fingerprint mismatch or contradictory saved pins, use the
  [certificate-trust checks](TROUBLESHOOTING.md#proxmox-or-pbs-certificate-validation-failed)
  before changing this connection. A saved leaf pin is a different trust
  method from CA validation; do not disable verification or clear it simply
  because a new certificate connects.

- **Authentication/permissions:** test a datastore request, not just `/version`.
  Prepare a private header file on the machine running curl. Stop if preparation
  fails; an existing file is preserved, and symlinked or non-regular credential
  paths are refused before opening the editor:

  ```bash
  (
    set -eu
    umask 077
    config_dir="$HOME/.config/pulse"
    credential_file="$config_dir/pbs-header"
    if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ -L "$credential_file" ]; then
      printf 'Refusing a symlinked credential path.\n' >&2
      exit 1
    fi
    if [ -e "$credential_file" ] && [ ! -f "$credential_file" ]; then
      printf 'Credential file must be a regular file.\n' >&2
      exit 1
    fi
    mkdir -p "$config_dir"
    chmod 700 "$config_dir"
    touch "$credential_file"
    chmod 600 "$credential_file"
    vi "$credential_file"
  )
  ```

  In the editor, save this line, replacing `<pbs-token-secret>` with the secret
  for the PBS token being tested:

  ```text
  Authorization: PBSAPIToken=pulse-monitor@pbs!pulse-token:<pbs-token-secret>
  ```

  Then use curl 7.76 or later, with your PBS hostname. The request prints only
  the HTTP status and a new private response-file path; inspect that file locally,
  not in a public terminal recording or thread:

  ```bash
  (
    set -eu
    umask 077
    config_dir="$HOME/.config/pulse"
    credential_file="$config_dir/pbs-header"
    if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ -L "$credential_file" ] || [ ! -f "$credential_file" ]; then
      printf 'Prepare the private header file first.\n' >&2
      exit 1
    fi
    chmod 700 "$config_dir"
    chmod 600 "$credential_file"
    result_file=$(mktemp "$config_dir/pbs-response.XXXXXX")
    printf 'Private response file: %s\n' "$result_file"
    curl_exit=0
    status=$(curl --disable --fail-with-body --silent --show-error --proto '=https' \
      --connect-timeout 5 --max-time 15 --header "@$credential_file" \
      --output "$result_file" --write-out '%{http_code}' \
      https://pbs.example.com:8007/api2/json/admin/datastore) || curl_exit=$?
    printf 'HTTP %s\n' "$status"
    [ "$curl_exit" -eq 0 ] || exit "$curl_exit"
    [ "$status" = 200 ]
  )
  ```

  For curl with a private CA or self-signed certificate, add
  `--cacert "$HOME/.config/pulse/pbs-ca.pem"` using a public certificate obtained
  and verified through a trusted channel. Its hostname must still match. Do not
  use `--insecure` or `-k`.

  `401` means authentication was rejected; `403` means the requested access was
  refused. Both return a non-zero curl exit while retaining the error body
  privately. A redirect or `000` is not successful access; this command neither
  follows redirects nor retries.
  Inspect the existing token and both `Audit` grants before replacing anything.
  A `200` response listing the expected datastore establishes access to that
  list, not successful collection of every backup, job or History graph. An
  empty list is not proof that all permissions are correct.

Keep the header file outside shared repositories and diagnostics. Do not share
verbose/trace curl output, full infrastructure responses, token values or
private keys. If help is needed, provide only the HTTP status, relevant redacted
error and which expected reading is missing. Do not clear History or recreate a
working connection to make missing data look resolved.

### Backup age colours for a longer backup cycle

The VM/LXC backup shield uses **hours**, separately from the backup-age alert
thresholds in **days**. An amber age badge does not by itself mean that a
backup failed or that a notification was sent.

Open **Alerts → Thresholds → Proxmox**, then expand **Recovery**. In
**Global Defaults**:

| Control | What it changes |
| --- | --- |
| **Fresh Hours** | How long the latest completed backup keeps a green shield. The default is 24 hours. |
| **Stale Hours** | The end of the next age band, after which the backup is classified as overdue. Keep it at least as large as Fresh Hours. |
| **Warning Days** / **Critical Days** | Backup-age alert thresholds, not the shield's freshness window. Leave these unchanged unless you intend to change alert policy. |

For a three-day cycle, **Fresh Hours = 72** keeps a completed backup fresh
through 72 hours. **Stale Hours = 96**, for example, leaves a further day in
the stale band. Choose any scheduling margin to match your existing backup
policy; these are global display settings, not a change to the backup schedule.
Review the alert-day values before saving, then check the same guest's badge.
The completed backup's time does not change, and missing or unknown backup
evidence is not made healthy by a longer freshness window.

**v6.5.0 caution:** if **Critical Days** is Off while **Warning Days** is
enabled, do not save threshold edits on that version: its editor can re-enable
critical alerts at the warning age. Cancel rather than changing alert policy
just to remove an amber badge.

#### Different backup cycles for different guests

When most guests are backed up daily and a few only weekly, one global pair of
hours cannot fit both. A guest's own backup override can carry its own
`freshHours` and `staleHours`. The shield, the Workloads **Backup** column, the
backup status dialog and the guest drawer then judge that guest by its own
hours. Any hour the override leaves unset falls back to **Global Defaults**,
and Stale Hours is never treated as lower than Fresh Hours. When the guest's own
value applied, the hover text and the dialog say "this guest's Fresh Hours
override" (or Stale Hours). Backup-age alerts still use the day values.

To set per-guest freshness hours in Pulse:

1. Open **Alerts → Thresholds → Proxmox**, then expand **Recovery**.
2. Under **Per-guest backup freshness**, choose the guest and click **Add guest**.
3. Enter **Fresh Hours** and/or **Stale Hours** for that guest's schedule (for
   example, `192` and `216` for a weekly VM). Leave a field blank to inherit
   **Global Defaults**, or click **Reset** to return the guest to Global
   Defaults.
4. Click **Save Changes**. Reload Workloads and hover the guest's backup shield
   to check which hours applied.

If you edit `alerts.json` directly instead (in `/etc/pulse/` for systemd and LXC
installs, `/data/` for Docker and Kubernetes), add the hours inside that guest's
`"backup"` object under `"overrides"`, and keep `"enabled"` and the day values
as they are. A `"backup"` object without `"enabled": true` switches that guest's
backup-age alerts off.

For a guest backed up weekly, for example:

```json
"backup": { "enabled": true, "warningDays": 0, "criticalDays": 0, "freshHours": 192, "staleHours": 216 }
```

Later edits to that guest's row in **Alerts → Thresholds** keep these hours.

If the problem is missing backups or conflicting protection evidence rather
than an expected longer cycle, use the [backup health checks](#backups-are-visible-but-coverage-says-unprotected)
instead. Do not run another backup, change retention, disable alerts or clear
History just to change a colour.

### Backups are visible but Coverage says Unprotected

For local PVE `vzdump` archives rather than PBS records, use the
[PVE Coverage comparison](RECOVERY.md#local-pve-backups-are-newer-than-coverage).
It does not require adding a PBS connection.

For a recent backup beside a failed or unknown **Task**, compare
[task results and backup age](RECOVERY.md#backup-task-results-and-backup-age)
separately. A task result, artifact verification and workload posture answer
different questions; use existing records rather than running another backup.

The **Backup health** strip and the backup list answer different questions.
If they disagree, use **PBS's own backup and verification records** for the
same guest while checking Pulse's assessment; do not assume either a failed
backup or working protection from the strip alone.

| Observation in Pulse | What it does not establish |
| --- | --- |
| **With PBS snapshots** or a matching backup row | That Pulse's protection assessment received the same subject-linked backup evidence. A similar name or guest ID alone is not identity proof. |
| **Verified** on a PBS backup | That every backup is current, every covered disk is included, or the guest recovered after the backup. Verification is evidence about that backup, not a successful restore. |
| **Kept** in a restore point's **State** | A verification result or the workload's protection assessment. This point is kept when pruning, but its verification was not reported. Expand its By date row for separate **Verification** and **Prune protection** details. |
| **Protected**, **Attention**, **Unprotected** or **Unknown** on the workload | An independent check that backups are restorable. These are Pulse's assessment from the backup evidence it can read, not instructions to change backups. |

Check one affected guest without changing its setup:

1. In **Proxmox → Backups → Coverage**, expand the guest and open **More details**.
   Read the protection explanation and **Provider evidence**: **Source**
   (inventory or retained points), **Reported outcome** (not a backup-job result),
   **History** and **Access** (permissions). With **Partial** or **Unavailable**
   history, a missing point does not prove deletion and a retained point
   may not have been read again. A collection limit can leave history
   **Partial** without an access refusal. If provider evidence is missing,
   record that. This is not the PBS host's metrics History chart.
2. Find the newest point with **PBS** as its **Source**, not a guest snapshot.
   If **Restore points** omits the point you expect, check **By date** and the
   existing PBS inventory. Match the server, datastore, namespace (including
   root), guest type/ID and owning PVE installation. IDs can repeat across
   installations. Open the point for its **State** and absolute **Created**
   time, not the relative age or refresh time. If the time is missing, keep it
   unknown. Compare the existing task and verification for that point in PBS.
3. If the records still disagree, report the Pulse version, one guest's
   protection explanation, PBS Source/Reported outcome/History/Access values and the matching
   point's Created time, State and PBS verification result. Use consistent
   placeholders for private server, datastore, namespace and guest identities.
   Do not share tokens, full API responses, HAR exports, or screenshots with secrets.

**If PBS says verified but Pulse disagrees:** an older or absent point in Pulse
is an inventory discrepancy, before comparing verification. **Unverified** on
the matching point means Pulse has no successful verification evidence for it;
it does not prove that PBS's verification job failed. **Verified** with a
workload still needing attention is a separate assessment disagreement: retain
its explanation and Provider evidence. A **Kept** point has no reported
verification result. **Prune protection** is shown separately in the By date
detail and never replaces a reported **Verified** or **Unverified** state.
Older Pulse versions may show **Protected** for the prune flag instead. That
point label alone does not establish verification. **Reported outcome: Success**
can describe an inventory read, not a backup job or an individual point's
verification result. Use the records already available,
without running Diagnostics or another verification just to compare them.

Do not delete backups, clear History, change retention or freshness settings,
recreate tokens/connections, restart or downgrade Pulse, or run a new backup,
verification or restore just to clear the strip. Missing or contradictory
Pulse evidence needs investigation, not a destructive diagnostic or an
assumed freshness-policy cause. Use your established backup checks meanwhile.

**An OK backup task or a Verified label does not prove the guest thawed.** If a
backup left a guest unresponsive or frozen, follow [Backup safety](VM_DISK_MONITORING.md#backup-safety)
and the platform's established recovery procedure, not this display check.
Keep affected Pulse monitoring stopped until independent post-backup checks
confirm thaw, fresh successful writes to every filesystem covered by the
backup and workload liveness; restore only services and timers active before
the pause. Monitoring and alerts are unavailable while Pulse is stopped.

**Not verified recently, but backups are arriving:** Coverage expects a
verified backup point no more than seven days old from a direct PBS connection,
even if the datastore has no verify job. The verification window is not
configurable. **Fresh Hours** and backup-age alert settings don't change it.
If you choose not to run verify jobs, for example on an S3-backed datastore,
`v6.12.0` and later let you turn this check off. Open
**Settings → Infrastructure**, edit the PBS connection and untick
**Expect backup verification**. It is on by default and applies to the whole
connection, not to one datastore. Turning it off doesn't verify anything:
Coverage only stops asking for a recent verification from that connection.
Use **By date** to check when backups arrived and expand a point for its
**Verification**. Pulse does not see the results of independent restore checks.

### PBS is connected but History stays empty

Open **Proxmox → Backups**, choose the **Backup Server** row, then use the
drawer's **Overview** charts and **History range** selector. If your installed
version still has a separate **History** tab, use that tab instead; no upgrade
or restart is needed just to find the chart. This is not a datastore chart,
**Alerts → History**, or the PBS virtual machine's row in Proxmox **Overview**.
Record which route fails. A working VM chart can use a different metrics target
from the PBS host chart; it does not establish that the PBS chart can read the
same series. Current CPU and memory values, a green connection badge, and an
**API+Agent** label also do not prove that stored host history is available.

Use the chart's selected stored range, not a current summary card or table
sparkline. For observation times, missing samples and aggregated low–high bands,
see [reading a History panel](METRICS_HISTORY.md#read-a-history-panel). On a
phone, secondary panels may be collapsed behind **Show …** below the charts;
reveal them before treating a panel as missing. This changes the layout, not
the selected range or collection. CPU and memory are in **Utilization**, which
is already visible when the charts are shown; the button is not a fix for an
empty CPU or memory chart.

Start with one affected PBS and a recent, unlocked time range:

1. In the drawer's identity details, note **Metrics Target**. Compare it locally
   with that PBS agent's **Connection** in **Settings → Infrastructure → Agent
   Doctor**. Record whether they agree and whether the target changes during a
   normal refresh; do not rename an agent or edit its ID to make them match.
   An `agent:` prefix alone does not prove that the target is the reporting
   agent. A hostname-based target is evidence to check, not proof of the cause.
2. If the target is already known, inspect the chart's request instead of
   collecting the identities again. In your signed-in browser, open developer
   tools → **Network**, filter for `metrics-store/history`, then open the
   affected drawer's **Overview** charts (or **History** tab on older versions).
   Do not refresh or restart the server. Inspect one
   completed request for the drawer's `resourceType`, `resourceId` and `range`.
   The drawer normally fetches all chart metrics together: a request **without
   `metric`** is expected, so do not wait for a separate `metric=cpu` request.
   Do not edit or replay the request.
3. Check its HTTP status and **Response** locally. The query determines which
   response field to inspect:
   - **No `metric` query field:** inspect the `metrics` object. An empty
     `metrics: {}` means this request returned no series. If it has a `cpu`
     entry, note whether the `metrics.cpu` array is empty or non-empty; other
     metrics can be present even when CPU is absent.
   - **`metric=cpu`:** inspect the `points` array for that single metric.
     An empty array means this request returned no CPU samples.
   A successful empty result applies only to this target and range; it does
   not prove there is no data under another target. Non-empty samples with an
   empty chart point to a different display problem. A measured zero is a
   sample, not an empty result. An error, a cancelled request, or an HTML
   sign-in page is not an empty series. Record a redacted error if present
   rather than changing permissions.

If no matching request appears, record that fact and the visible chart message;
do not paste scripts into the browser console to force one. If opening the
page makes the browser unresponsive, stop and retain the observations already
available. No repeated reproduction is needed.

When reporting this, share only the failing route, time range, whether the
request target agrees with the drawer, HTTP status, and the response shape:
`metrics` empty, CPU absent, CPU empty/non-empty, or single-metric `points`
empty/non-empty. Use consistent placeholders for private hostnames and IDs.
Do not share a HAR export, **Copy as cURL** output, request headers, cookies,
tokens, or a full response. These checks use the existing browser session;
they need no new API token or command-execution permission.

Do not delete and re-add connections, re-enrol agents, clear History, or enable
Debug logging for this check. A Proxmox log saying **Guest agent returned no
filesystem info** refers to its QEMU guest-agent filesystem probe, not the
Pulse Agent's stored History request. Restarting that guest is not a diagnosis
of an empty PBS chart. See [VM Disk Monitoring](VM_DISK_MONITORING.md) if the
separate symptom is missing filesystem information in a PVE VM row.

### What the backup server count means

In **Proxmox → Backups**, each **Backup server** datastore row has a
**Backups** count. It counts the loaded direct PBS inventory entries for that
exact configured connection and datastore, across its namespaces. It is not a
count of guests, completed or verified restore points, or physical files.
An in-progress or unverified entry can count too.

| Backups cell | What it establishes |
| --- | --- |
| A number, such as **0 listed** | The number of matching entries in the loaded inventory. **0** does not prove that the datastore is empty or that every expected backup was collected. |
| **History gap** | Pulse has evidence that collection for this PBS connection was incomplete. The number still describes the entries Pulse lists, which can include older observations. It is not a datastore total. |
| **Loading** | The PBS inventory has not loaded yet; this is not a zero count. |
| **Unavailable** | The PBS inventory read failed; this is not a zero count. Server reachability and datastore capacity can still be shown independently. |
| **—** | This server row has no reported datastore to count, not an empty backup repository. |

The table can hide **Backups** on a narrow screen. Open the datastore row
to see **Backup entries** and any known history gap. A hidden column is not
missing inventory. These counts are separate from the filtered **By date**
list and its completed-point charts; see
[why backup counts differ](RECOVERY.md#why-proxmox-backup-counts-differ).

Compare existing records for the same connection, datastore and namespace.
Shared hostnames, display labels or guest IDs do not establish the same reader;
an entry without reader or datastore identity cannot fill a named row's count.
Keep private names consistent when redacting a discrepancy. Do not share full
inventories or credentials, rename connections, widen permissions, clear History
or run another backup to make counts agree. Use the
[loading guidance](#slow-backup-loading) for an existing read error, not repeated
retries. Older versions may attribute counts differently; preserve the existing
native records rather than changing the setup to match Pulse.

A count is not protection, verification, restore readiness or guest thaw. If a
guest is unresponsive or freeze/thaw is uncertain, stop the display comparison
and follow [Backup safety](VM_DISK_MONITORING.md#backup-safety).

### PBS status and jobs work, but no backups are listed

If a direct PBS connection shows server status, datastores, or jobs, yet lists
**0** backups and PBS logs show no group or snapshot requests, check Pulse's
backup-collection gates before changing PBS permissions or recreating tokens:

1. **Global backup polling:** Open **Settings → System → Recovery** and check
   that **Enable backup polling** is turned on (and that
   `ENABLE_BACKUP_POLLING` is not set to `false` in the server environment).
   When global backup polling is off, Pulse skips backup collection for every
   PVE and PBS connection without logging an error.
2. **Datastore scope and exclusions:** Open **Settings → Infrastructure →
   Manage**, edit the PBS connection, and check that **Datastores** is enabled
   and the affected datastore is not listed in **Excluded datastores**.
3. **Per-connection backup scope (`scope.backups`):** Pulse also stores a
   per-connection backup-collection flag (`monitorBackups`). If a saved PBS
   connection has it set to `false`, Pulse skips PBS backup collection.
   - In the PBS edit dialog under **Settings → Infrastructure → Manage**, check
     that **Backup snapshots** is enabled alongside **Datastores** (backup
     snapshots are collected only while **Datastores** is on) and save the
     connection. Saving from the edit dialog keeps the saved PBS token secret
     intact. On the next eligible scan, look for `PBS backups fetched` for that
     connection and check that its inventory appears.
   - On Pulse releases before the **Backup snapshots** toggle was added to the
     PBS edit dialog, open `/api/connections` on your Pulse server in a
     signed-in administrator browser tab and find the matching PBS entry
     (`"type": "pbs"`). Inspect `scope.backups` and `scope.datastores` locally.
     Do not paste the full response, cookies, or headers into a report. If
     `scope.backups` is `false`, update the existing connection with
     `PUT /api/config/nodes/<id>` sending `{"monitorBackups": true}` (using
     its `pbs-<index>` id from `GET /api/config/nodes` and omitting credential
     fields). That keeps the saved PBS token secret intact. Only consider
     removing and re-adding the PBS connection if you already have the PBS
     token secret or password on hand, because Pulse does not reveal saved
     token secrets. Record any **Excluded datastores** entries first so you can
     re-enter them.
   - If `scope.backups`, `scope.datastores`, and global **Enable backup
     polling** are all enabled and the datastore is not excluded, report the
     Pulse version, whether the datastore appears under **Backup servers**, and
     whether PBS access logs show any group or snapshot requests.

**Proxmox → Backups** surfaces these disabled gates directly on the page so a
reachable PBS server does not look active while backup collection is off. An
amber banner names disabled global polling (**Backup polling is turned off.**,
with **Open General settings** when permitted) or affected connections
(`(Backup snapshots off)` or `(Datastore monitoring off)`, with **Open
Infrastructure settings** when permitted). **Backup health** switches a green
protected indicator to amber with `· Polling off` or `· Collection off`, and
affected **Backup servers** rows add **Backup polling off**, **Backup snapshots
off**, or **Datastore monitoring off** to the server header, show **Polling
off**, **Snapshots off**, or **Collection off** in the **Backups** cell instead
of a bare `0 listed`, and include a **Backup collection** row in expanded
datastore details while keeping capacity, jobs, and non-zero counts visible. See
[Partial reads, unread sources and undated entries](RECOVERY.md#partial-reads-unread-sources-and-undated-entries).

To see why Pulse did not start a scan, temporarily select **Debug** in
**Settings → Support → System Logs** and filter for `Skipping PBS backup polling
this cycle`. Match the `instance` and read the `reason`:

- **Disabled scope or global polling:** `backup collection disabled for this
  connection`, `datastore monitoring disabled for this connection`, or `backup
  polling globally disabled`.
- **Normal cadence or an active scan:** `next run scheduled for ...`, `a backup
  scan is already in progress`, or `backup polling schedule changed`. None of
  these is a collection failure.
- **Connection reload or shutdown:** `PBS client is no longer current` or
  `monitoring runtime has stopped`.

Return the log level to its previous setting once you have the reason.

### Stale PBS readings and unread datastore capacity

In **Proxmox → Backups**, the **Backup servers** table separates fresh PBS
polls from retained snapshots and unread datastores:

- **PBS data stale** means direct PBS polling went quiet. **PBS collection
  failed** means Pulse recorded a collection failure. Both can appear even
  if a linked host agent still updates the host's last-seen time. Never-polled
  `pending` or `unknown` PBS sources without an error stay quiet.
  The server header and expanded datastore header append the age when known,
  for example `PBS data stale · <age>` or `PBS collection failed · <age>`.
  For a failed collection, only PBS's own last reading supplies the age. If
  that time is missing, the badge has no age and the collection banner says
  **no reading time reported**. The age ticks live in the header and open
  details. Other connection or job outcomes remain in the status indicator
  as **Last status** without repeating **Stale**.
  Datastore capacity cells label retained figures as **Last reading** (or **Last
  reading & forecast**, and **Last forecast** in compact narrow layouts).
  Retained datastore job results are labelled **Last report** in the desktop
  **Jobs** and narrow **State** columns, keeping the recorded result and
  severity until fresh polls resume. The expanded datastore details say that
  capacity, forecasts and jobs are last reported values, with `Last error: ...`
  when recorded. Existing capacity figures, deduplication ratios, fill
  forecasts, job findings, backup counts, and connection errors stay visible
  rather than being hidden or replaced with zeros.
- **Service connection health in the detail drawer:** The PBS detail drawer
  shows green **Healthy** only for an explicit `healthy` or `online` state. An
  `unhealthy` connection renders red **Unhealthy** (distinct from **Offline**),
  and unrecognised or qualified states stay neutral rather than being certified
  healthy.
- **Unavailable or Unknown capacity:** A reachable PBS server can still fail to
  read an individual datastore. When a datastore read fails or lacks valid
  capacity bytes, Pulse shows **Unavailable** or **Unknown** with the note
  **This does not mean the datastore is empty.** instead of rendering zero bytes
  as `0%` used, and suppresses fill forecasts until a valid capacity read
  returns.
- **Paused connections and mid-poll timeouts:** Pausing a PBS connection skips
  polling without recording a synthetic poll success or clearing a prior
  failure. If a poll times out or is cancelled after version discovery succeeds,
  Pulse stops remaining reads, records the poll failure without publishing a
  truncated datastore list and keeps the last accepted unified storage entries
  until a complete poll succeeds. While a PBS poll is running, Prometheus keeps
  `pulse_monitor_poll_inflight{instance_type="pbs"}` incremented until scheduler
  accounting, freshness accounting, and PBS publication return, so a poll
  waiting in finalization does not appear idle.
- **Partial PBS collection in Prometheus:** In Prometheus
  (`docs/monitoring/PROMETHEUS_METRICS.md`), a foreground poll that reaches PBS
  but hits a read failure in node metrics, datastore discovery or status,
  namespace discovery, or enabled job health collection increments
  `pulse_monitor_poll_total{instance_type="pbs", result="partial"}` once for
  that poll instead of `result="success"` or `result="error"`, and does not
  increment `pulse_monitor_poll_errors_total`. Because PBS was reachable,
  `pulse_monitor_poll_last_success_timestamp` still advances. A readable empty
  datastore list, expected optional endpoint limits (such as node metrics
  unavailable to an API token), or a failed PBS job reported cleanly as job
  evidence do not by themselves make the poll partial. Count `success` and
  `partial` together for reachability. Neither measures the separate background
  backup snapshot scan or proves a backup job passed.
- **A job failure that stays while task history can't be read:** Some sync,
  verify, prune and garbage-collection results come only from the PBS task
  history (**Tasks** in the PBS web interface) rather than from a configured job.
  If Pulse can't read that history, it treats it as incomplete rather than
  empty, so a failed run it already saw there stays failed, including after a
  Pulse restart. The failure clears once a readable history shows a later
  successful or warning run of the same job, or no run of it at all. Unreadable
  history alone does not keep a configured job you have removed from PBS in a
  failed state. If a failure you have fixed in PBS stays in Pulse, check that the
  Pulse token can still read tasks on that server.
- **When Scheduler Health advances but PBS data does not:** A newer
  [Scheduler Health](API.md#scheduler-health) `lastSuccess` with no
  `lastError` can mean Pulse reached PBS even though some reads failed.
  If you scrape Pulse, compare the affected server's `success` and `partial`
  poll counts over the same interval. The metric has no workspace label, so
  same-named connections can share a series. If you can't isolate the
  connection, or your version doesn't report partial polls, check whether
  the affected reading actually updates in **Proxmox → Backups**. For missing
  restore points, check [whether a backup scan ran](#pbs-status-and-jobs-work-but-no-backups-are-listed)
  on that connection. Foreground poll counts do not tell you that.
- **Removed or excluded datastores:** When datastore discovery completes
  normally with no matching datastores (for example after all datastores are
  removed or excluded), Pulse clears the removed entries from unified storage
  instead of leaving stale datastores behind. A failed datastore read still
  preserves the last known storage entries.
- **Page-wide Proxmox Backups cues:** **Backup servers** shares its PBS
  poll-staleness check with the rest of **Proxmox → Backups** (`/proxmox/backups`),
  so stale PBS or PVE backup polling surfaces the structured amber warning
  banner (**Some Proxmox backup readings are stale.** `Protection status, job
  counts, and restore points show the last values received before polling
  stopped.`) above the page, while explicit PVE or PBS collection failures
  (`error`, `failed`, or `unauthorized`) surface a separate structured warning
  banner (**Some Proxmox backup collections failed.** `Protection status, job
  counts, and restore points for affected sources show the last values received
  before polling failed. Check the affected Proxmox VE or PBS connections in
  Settings.`) that clears independently from stale readings, including while
  **Backup servers** stay mounted during inventory loading or failure. Beneath
  each summary, a live-ticking `Last backup reading:` line names up to three
  stale PVE nodes or PBS servers longest silence first (or up to three failed
  sources on the collection-failure banner, ranking sources that have never
  delivered a reading since startup first, disambiguating namesakes with their
  instance name or `(PBS)`/`(PVE)`, and summarising any remainder as
  `and <N> more source` / `and <N> more sources`). On the collection-failure
  banner, each source takes its age only from the provider's own `lastSeen`
  timestamp, never from a linked host agent, and shows
  `(no reading time reported)` when no provider timestamp is present. On the
  stale-readings banner, a source without a provider delivery timestamp falls
  back to `(no report for <age>)` or `(no reading time reported)`, and a stale
  source with a longer reported telemetry gap than its recent provider reading
  keeps `(reported stale age: <age>)` visible alongside the provider reading
  (and can name one extra source when its longer gap would otherwise be hidden)
  until the provider clock catches up.
  The page also keeps `· Poll failed` (for collection failures) or `· Stale
  data` header cues on **Backup health** and **Backup jobs** whose tooltips
  tick live in lockstep with the banner, and scoped live-ticking stale cues
  (`Stale · <age>`, `Stale data`, or compact `Stale` on phones for quiet
  sources, and `Poll failed · <age>` or `Poll failed`, including on phones, for
  explicit collection failures) and drawer notices (`Poll failed.` for
  collection failures, or `Readings are stale.` / `Source telemetry is stale.`
  for quiet staleness, with `aria-live="off"` inside `role="status"`) on
  affected **Coverage** and **By date** rows derived from validated
  `sourceStatus.{proxmox,pbs}.lastSeen` timestamps (sorting multi-source
  notices never-read and longest-silence first, ignoring unset pre-2000 zero
  timestamps, and keeping healthy tables unsubscribed from the clock) while
  leaving unaffected fresh sources intact. See
  [Stale Proxmox backup telemetry](RECOVERY.md#stale-proxmox-backup-telemetry).
- **Server-anchored relative and staleness ages:** Backup-age shields,
  `PBS data stale · <age>`, `PBS collection failed · <age>`, `Last backup
  reading:` banner ages, and storage refresh ages anchor to live Pulse server
  wall time (derived from same-origin non-cached HTTP `Date` headers and live
  WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps), so a
  skewed workstation clock (such as daylight saving drift) neither marks live
  PBS backups or polls falsely stale nor hides real staleness. Published
  releases through v6.10.0 do not yet include this server-clock anchoring and
  still compare timestamps against the raw browser clock.

### PBS CPU and memory alerts

PBS CPU and memory alerts evaluate strictly from native PBS node-status
readings collected over the PBS API. Pulse records those alert samples in a
separate native `pbs` series rather than reusing a linked host agent, a
namesake host, or the drawer's compatibility chart target. Installing a host
agent on the PBS host does not supply or mask native PBS CPU or memory alert
evidence.

PBS CPU alert thresholds compare against percentage points (`0` to `100%`),
matching the resource view and History charts. If the PBS node-status read
fails while the server remains reachable, Pulse treats that poll as a missing
observation rather than zero usage and does not clear or alter an open alert's
trusted evidence. When PBS itself is offline or unhealthy, Pulse clears stale
PBS CPU and memory alerts immediately and keeps connectivity alerting separate.

### Un-muting an API-only PBS server

If you choose **Mute all attention** on an active alert card for an API-only
PBS server, you do not need to delete or recreate the PBS API connection to
resume alerts.

1. Open **Proxmox → Backups** (`/proxmox/backups`).
2. Under **Backup servers**, a muted or expected-offline PBS server shows an
   **Alerts muted** or **Expected offline** badge in its server header (a
   retired server shows **Retired**). Choose **Resume monitoring** beside the
   badge to restore **Normal monitoring** while keeping unrelated operator
   overrides (such as maintenance windows, criticality, or notes).
3. To inspect or edit all overrides, or to restore a **Retired** server's
   **Active** lifecycle, click one of the server's datastore rows (whose
   collapsed **Server** disclosure summary also shows the monitoring badge) or
   the server row itself if it has no datastores, choose **Show server**, and
   switch to the **Manage** tab.
4. Under **Operator overrides**, set **Monitoring** back to **Normal
   monitoring** and choose **Save overrides** (or choose **Clear all overrides**
   and confirm **Clear overrides** to remove all operator overrides on that PBS
   server). If operator overrides fail to load, the panel shows **Operator
   overrides unavailable** with **Retry overrides** and pauses editing so saved
   maintenance windows and locks are not overwritten.

You can also restore **Normal monitoring** from **Alerts → Thresholds → Alert
delays and exceptions → Configure policies → Per-resource override and preview**: when
you select the PBS server, its **Resource monitoring mode:** banner offers
**Resume normal monitoring** for **Alerts muted** and **Expected offline**
states. **Maintenance and muting** above that banner only chooses whether
alert policy evaluation honours or ignores a resource's muted state for that
signal. It does not change the PBS server's own monitoring mode. See
[Control reminders and handle an incident](ALERTING.md#control-reminders-and-handle-an-incident).

### Slow Backup Loading

A slow backup list does not establish an encrypted-datastore or PVE-proxy
cause. First distinguish the affected reading, without changing the setup:

- **Slow Proxmox → Backups list:** note the source indicator on an existing
  affected row. **PBS** means direct PBS inventory. **PVE file** means PVE
  storage inventory, which can include a PBS-backed target; that badge alone
  does not identify the storage type or prove a direct PBS connection exists.
  See [Data Source Indicator](#data-source-indicator). A loaded row does not
  prove that every backup, job or History reading is current.
- **“Backup-age alerts were not evaluated” warning:** this is a failed monitoring
  check, not evidence that a backup failed. Follow the
  [evaluation warning checks](TROUBLESHOOTING.md#backup-age-alerts-were-not-evaluated).
  Adding a connection or making the list load does not establish that this
  separate evaluation recovered.
- **PVE or PBS inventory “loading”/“unavailable” notice:** the list and counts
  are incomplete even if the other inventory loaded. Missing rows do not mean
  no backups exist. Record which source is affected and its existing error;
  do not repeatedly press Retry to test recovery.
- **Wrong installation, overlapping guest IDs or conflicting Coverage:** use
  the [backup health checks](#backups-are-visible-but-coverage-says-unprotected)
  and [cross-installation identity checks](TROUBLESHOOTING.md#monitoring-is-mixed-between-proxmox-installations).
  Keep the existing connections and records while comparing their origin.

For a report, retain the Pulse version, affected view, source indicator,
observed loading duration and relevant existing redacted error. Use consistent
placeholders for private server, datastore, namespace and guest identities;
do not share full responses, HAR exports or credentials. If loading makes
Pulse unresponsive, stop and retain the observations already available, rather
than repeatedly refreshing or running diagnostics.

A direct PBS connection is an optional planned setup change when backups are
currently available only through PVE passthrough and you need the additional
API-backed readings described above. It bypasses PVE's proxy listing for those
direct observations; it is **not a guaranteed performance or evaluation fix**.
Check for an existing direct connection first and verify the owning PBS server
before adding anything. Keep certificate verification and privilege separation
enabled, and confirm the expected datastores and readings after normal polling.
Do not add or recreate connections, install an agent, restart Pulse, clear
History, change retention/polling limits, or run a backup, verification or restore
just to diagnose slow loading. Use the existing native backup records meanwhile;
a loaded list or an OK task is not proof of restore readiness or guest thaw.

### Duplicate Backups

Check the source, datastore, namespace, guest type/ID and backup time on each
entry. Independent PVE installations can reuse a guest ID; matching VMIDs alone
are not proof of a duplicate. Keep both records while checking their origin.
If the same backup remains listed twice, report those redacted distinctions and
whether each entry came from direct PBS or PVE passthrough. Do not delete backups
or change retention to hide a display problem.

If overlapping VMIDs also coincide with wrong-node errors or lost agent-backed
Docker monitoring after adding another Proxmox connection, use the
[cross-installation identity checks](TROUBLESHOOTING.md#monitoring-is-mixed-between-proxmox-installations).
A duplicate-backup check alone does not resolve those other symptoms.

---

## Data Source Indicator

Under **Proxmox → Backups** (`/proxmox/backups`), PBS backups show a data source
indicator. There is no current top-level Recovery page:

The **By date** view's **Source** labels describe the collection origin:

| Source | What it means |
| --- | --- |
| **PBS** | Direct snapshot inventory from Proxmox Backup Server. It does not prove that every backup, job or History reading is current. |
| **PVE file** | A backup file or volume reported by Proxmox VE storage. This can include a PBS-backed storage target; the label alone does not identify the storage type or establish a direct PBS connection. Compare the row's location with the existing PVE storage configuration. |
| **Snapshot** | A Proxmox VE guest snapshot, not a separate backup. It does not count as independent backup coverage. |

Do not look for an old **PBS via PVE** badge in this table. For a PBS-backed
PVE file, the source explanation identifies a backup volume reported by PVE
from a PBS-backed storage target. If that explanation is unavailable, keep the
origin unknown rather than inferring it from a matching guest ID or name.

A source label is not a protection, verification, restore or thaw result.
Keep the backup repository separate from
[guest placement and Node filters](RECOVERY.md#backup-location-and-guest-placement),
especially when a PBS backup has no reported PVE owner or node.
**PVE/PBS inventory loading or unavailable** notices mean counts are incomplete,
not that missing backups do not exist. Existing PBS and PVE observations can
refer to the same backup; compare their owning installation, storage,
namespace, guest type/ID and time before treating records as duplicates. See
[Duplicate Backups](#duplicate-backups) and the
[backup health checks](#backups-are-visible-but-coverage-says-unprotected).

---

## Related Documentation

- [Unified Agent Setup](UNIFIED_AGENT.md) - Installing agents on PBS/PVE/PMG hosts
- [Configuration Reference](CONFIGURATION.md) - Environment variables including PBS settings
- [Troubleshooting](TROUBLESHOOTING.md) - General troubleshooting guide
