# ❓ Frequently Asked Questions

## 🛠️ Installation & Setup

### What's the easiest way to install?
On Proxmox VE, use the [LXC installer](INSTALL.md#proxmox-ve-lxc-installer).
With Docker, copy the [`docker run` command](INSTALL.md#docker). It uses a pinned
image tag rather than `:latest`, so updates happen when you choose.

See [INSTALL.md](INSTALL.md) for all options (Docker Compose, Kubernetes, systemd).

### How do I add a node?
Go to **Settings → Infrastructure → Install on a host** for systems that should
run the unified agent directly.

- **Agent setup**: use the generated command on the target host, entering the
  token only at its private prompt, never in the command itself. Alternatively,
  follow the [private-file preparation](UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas).
- **Manual/API-backed platforms**: use **Settings → Infrastructure** (**Add infrastructure**) for systems such as Proxmox, PBS, PMG, or TrueNAS that connect over an API instead of running the agent locally.

If you want Pulse to find servers automatically, open **Settings → Infrastructure**, select **Configure discovery** (it reads **Settings** once discovery is on), turn on **Automatic scanning** in the Discovery settings dialog, and then review discovered servers in the same section.

### Why does the copied agent command say no installation was attempted?

That message describes a stopped preparation step, not the health of an agent
already installed. If it follows `stty: command not found`, the private token
prompt cannot prepare the terminal; having an interactive shell does not supply
the missing tool. Do not remove the privacy check, put a token in the command,
generate another token or uninstall the existing agent to get past it.

Use the [agent command failure guide](UNIFIED_AGENT.md#copied-agent-command-fails-before-installation)
to distinguish the prompt, preflight and removal paths. Keep the original error
and existing state; a failed new command does not explain an earlier outage or
automatic-update failure.

### How do I change the port?

To move Pulse to port 8080:

- **Docker run or Compose**: publish `8080:7655` instead of `7655:7655`, then
  recreate the container.
- **Systemd or Proxmox LXC**: run `sudo systemctl edit pulse`, add these two
  lines between the comment lines at the top, save, and run
  `sudo systemctl restart pulse`.

  ```ini
  [Service]
  Environment=FRONTEND_PORT=8080
  ```

Distinguish Pulse's web listener from a container's published host port.
`FRONTEND_PORT` controls the listener (default **7655**); the separate
`PULSE_AGENT_INGEST_PORT` is not the web UI port.

- **Systemd / Proxmox LXC**: change the active Pulse service's managed port
  setting. For LXC, work inside the Pulse container, not on the Proxmox host.
  A unit or drop-in change needs a service-manager reload and a restart of that
  service during a suitable maintenance window.
- **Docker / Compose**: with the default listener, `8080:7655` publishes the UI
  on host port **8080**; it does not require changing `FRONTEND_PORT`. The
  repository's Compose file uses `PULSE_PORT` for this host-side mapping.
  Apply the change through your existing container manager's recreate/redeploy
  operation, preserving the same image, data mount and other settings.
  `docker restart` does not apply a new port mapping. Do not delete a data volume
  or replace your existing deployment with a fresh `docker run` command.

Update the reverse proxy's upstream port separately if needed; do not expose
Pulse directly or broadly open the firewall to bypass it. Follow the
[deployment-specific port checks](TROUBLESHOOTING.md#port-change-didnt-take-effect)
and keep full service environments and container inspections private.

### Does updating the Pulse server update every agent immediately?

No. The server and agent have separate update lifecycles. Eligible agents
check for and apply the server's target version asynchronously. PVE host agents,
legacy agents, agents with auto-update disabled, and agents with failed or
missing update prerequisites need a manual command.

Open an outdated-agent notice or **Agent Doctor** at
`/settings/infrastructure/agent-doctor` (legacy
`/settings/infrastructure?agentDoctor=1` links still open the same page) and
copy the correct per-host command. The surface does not remotely execute the
update. Use **Settings → Infrastructure → Install on a host** for first installs
and in-place agent reinstalls. If a commands-enabled reinstall is refused because
an older unexpired token is still bound to that host's agent ID, check the
`Agent exec token refused` server warning (`bound_by_token_ids` and
`bound_by_token_names`) and revoke the superseded token in **Settings → Security
→ API Access** so the running agent connects on its next reconnect without
another reinstall. See [Unified Agent](UNIFIED_AGENT.md#auto-update) and
[Agent Security](AGENT_SECURITY.md).

### Why did Linux APT package update counts stop after an agent upgrade?

Earlier Linux agents checked for pending APT packages automatically. Upgrading
the agent turns APT checks off by default until you allow them on each machine,
and the server, remote profiles, or command access cannot turn them on for you.
Other monitoring continues as normal, and a missing package count means the
pending count is unknown rather than zero (independent Proxmox checks can still
report updates).

Open **Settings → Infrastructure → Package update checks (APT)** to see the
last reported state by agent (`Off after upgrade`, `Off`, `On`, `Automatic on
older agent`, `Unsupported`, `Check failed`, `Waiting for a report`, `No
report`, or `Agent stopped reporting`) and the local instructions. Other monitoring
continues with checks off. To resume checks on a machine, set
`PULSE_ENABLE_APT_UPDATE_CHECKS=true` in the agent service environment (or pass
`--enable-apt-update-checks`) and restart the agent. Set it to `false` and
restart to revoke permission (an explicit denial takes precedence). Remove any
systemd APT drop-in override before applying or rolling back the safe service
profile, then restore it and restart afterwards. See
[Unified Agent](UNIFIED_AGENT.md#features) for the systemd override steps and
what each report includes.

### Why can't I change settings in the UI?

A warning that names an environment variable means that deployment setting
manages the value, rather than the UI. If it is intentional, keep it and ask
the deployment administrator to change that setting; do not remove unrelated
authentication or security overrides.

To hand that particular setting back to the UI, remove only its override from
the active deployment source. Apply through the same deployment: environment
changes for Docker require recreation/redeployment, not `docker restart`; a
systemd unit or drop-in change needs a service-manager reload and restart.
Preserve the image, data mount, credentials and other settings. Merely editing
a file does not change the running process's environment.

Re-open Settings afterwards and check both the warning and effective value.
Removing an override does not necessarily erase the saved value underneath it
or turn the setting off. For example, a saved CORS allowlist can remain after
`ALLOWED_ORIGINS` is removed. See
[environment precedence](CONFIGURATION.md#common-overrides-environment-variables) and
[CORS checks](TROUBLESHOOTING.md#cors-errors). If no environment warning is
shown, retain the displayed error rather than assuming an override is the cause.
Do not post full environment, Compose or configuration dumps; they can contain
passwords and tokens.

---

## 🔍 Monitoring & Metrics

### What do Pro, Business, and Cloud unlock?
Pro ($79/yr or $8.99/mo, 3 named seats) and Cloud unlock **hands-on Patrol modes, issue investigation, governed fixes, and verified outcomes** along with the broader operations feature set (RBAC, audit logging, reporting, and centralized agent profiles). Business ($399/yr) adds unlimited team seats, custom application header and PDF report branding (`white_label`), and a next-business-day commercial support target on top of all Pro capabilities. Existing legacy Pro+ holders keep their current continuity, but self-hosted pricing no longer sells more monitoring volume. Pulse Patrol is available to everyone on Community with BYOK and provides scheduled, cross-system analysis that correlates real-time state, recent metrics history, and diagnostics to surface actionable findings. On Community installs, **Settings → System → Plans & Billing** lists both **Pro** and **Business** under **Available plans**, and workplace Settings tabs (**Data & Reports**, **Roles**, **Users**, **Audit Log**, **Audit Webhooks**) remain visible in Settings as locked previews.

Example output includes trend-based capacity warnings, backup regressions, Kubernetes cluster analysis, and correlated container failures that simple threshold alerts miss.
See [Pulse Intelligence](AI.md), [Plans and entitlements](PULSE_PRO.md), and <https://pulserelay.pro>.

An accepted licence does not install the private Pro runtime. On eligible
systemd and Proxmox VE LXC installs, open **Settings → System → Plans &
Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab) to use
**Switch this install to Pulse Pro**, or **Switch this container to Pulse
Pro** on Docker (see
[Switching from Community to the Pulse Pro Runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime)).
If a paid plan is active but its features remain unavailable, use the
[licence recovery distinctions](PULSE_PRO.md#activation-succeeds-but-pro-features-are-unavailable)
before applying the key again, clearing it or changing the installation.

### What happens to Pulse Mobile and Relay?

Pulse Mobile and Relay retire on **31 March 2027**. Existing paired phones keep
working until then. Relay is no longer sold; existing Relay subscribers receive
Pro features at their current price for as long as their subscription continues.
Those Pro features do not end with the app's retirement.

Relay connects the app, not the web UI. To reach Pulse away from home, use your
own VPN or tunnel. For alerts on your phone afterwards, add an ntfy, Gotify or
Pushover destination under **Alerts** and open Pulse in your phone's browser.
See [Relay / Pulse Mobile](RELAY.md) for the existing pairing and security details.

### Why do VMs show "-" for disk usage?

A dash means filesystem usage is unavailable, **not zero**. Allocated virtual-disk
size is not used space inside the guest. Pulse can read that usage through a
supported QEMU Guest Agent, but a failed read does not establish that the agent
is absent or stopped. Read the explanation and observation time; use the guest's
own filesystem readings rather than treating a retained Pulse value as current.

Do not install, enable or restart an agent solely to clear a disk dash. During a
backup, freeze/thaw or an unresponsive-guest incident, defer setup and live probes.
Follow [Backup safety](VM_DISK_MONITORING.md#backup-safety); an OK backup does not
prove thaw. Keep the monitoring-outage precaution until independent checks confirm
thaw, fresh writes to every covered filesystem and workload liveness. Restore only
services and timers that were previously active.

Outside those conditions, review the existing configuration and supported setup
for the guest OS. The Linux package name is not a Windows or Android installation
instruction; if no supported agent is available, use guest-local filesystem tools.
See [Missing-reading and setup guidance](VM_DISK_MONITORING.md#a-missing-reading-is-not-an-installation-diagnosis).

### Does Pulse monitor Ceph?
Yes. When Pulse detects Ceph storage on Proxmox, **Proxmox → Ceph** shows cluster
health, monitor counts, OSDs, pools, and capacity automatically. **Monitors**
shows how many reported daemons are running when service details are available,
a topology count when that is all Pulse received, or **Not reported** when
neither is available. These counts do not establish quorum membership.
On a phone, open the cluster row for monitor and service details. If a cluster reports
topology or capacity without a recognised health verdict, Pulse shows **Unknown**
in both the table and cluster drawer, keeps that row out of the **Healthy**
filter (visible under **All**), and lets you isolate unrecognised-health clusters
with the **Unknown** status filter.

When Ceph readings stop updating, **Proxmox → Ceph** shows **Some Ceph cluster
readings are stale.** (`Health, monitors, OSDs, pools and capacity are last
known, not current.`). A reported collection error gets a separate **Some Ceph
cluster collections failed.** banner: `Health, monitors, OSDs, pools and
capacity are last known. Check the VE connection in Settings or the host agent.`
Both banners can show at once. Each names the affected clusters and shows
**Last Ceph reading** ages without assuming they came from the Proxmox VE API.
They hide when active filters narrow to current-only clusters or live readings recover.
On the cluster rows themselves, Pulse marks failed polls **Poll failed** (or
`Poll failed · <age>` when the last reading age is known) and quiet clusters
**Stale data** (`Stale · <age>`) beneath the cluster name on both desktop and
phones, switches affected **Healthy** or **Unknown** rows and drawer headers to
amber **Poll failed** or **Stale** and moves them out of **Healthy** into
**Warning** while keeping worse **Warning** and **Critical** verdicts visible.
Retained monitor, OSD, pool and capacity figures stay on screen. See
[No data showing?](#no-data-showing) for the drawer warning and withheld live
chart readings.

### Does Pulse monitor TrueNAS?
Yes. Pulse includes first-class TrueNAS SCALE/CORE integration. Add your
TrueNAS server under **Settings → Infrastructure** (**Add infrastructure**) with
the URL and API key. Pulse monitors the appliance, native VMs, apps, pools,
datasets, disks, ZFS snapshots, replication tasks, and alerts. Those resources
appear on the dedicated TrueNAS page.

When a TrueNAS connection hits a collection error, stops reporting fresh
telemetry, or goes offline in Pulse, **TrueNAS → Overview** (`/truenas/overview`)
separates **TrueNAS collection failed** (`error`, `failed`, or `unauthorized`,
with **Collection error** on affected **Systems** rows) from **Some TrueNAS
readings are stale** without treating a stale linked agent as stale TrueNAS
collection, and links **How to check TrueNAS polling** to
[Stale TrueNAS data](TRUENAS.md#stale-truenas-data). **TrueNAS → Storage** (`/truenas/storage`)
shows a filter-aware warning banner whenever any displayed pool, dataset, or
physical disk is affected: **Some TrueNAS storage collections failed.** when the
TrueNAS source reports a failed collection, or **Some TrueNAS storage readings
are stale.** when its readings have stopped updating. Both say that capacity,
health, and temperature figures reflect the last successful TrueNAS poll, and
each hides when active filters narrow to current-only items or live polling
recovers. **TrueNAS → Storage** marks failed-collection rows **Collection
error**, while **Storage → Physical Disks** uses **Poll failed** (`Poll failed ·
<age>` when the last reading age is known) and leads expanded disk drawers with
**Poll failed.**. **TrueNAS → Protection** (`/truenas/protection`) marks cached
snapshots and replication tasks **Stale data** (**Stale** on phones for stale
**Healthy** rows), or **Collection error** when the TrueNAS source reports a
failed collection, excludes stale **Healthy** and **Running** events from those
filters, includes them in **Attention** and the dynamic amber **Stale** filter
chip, and shows an inline warning notice with **Status** and **Last reported**
in expanded row details. See [No data showing?](#no-data-showing),
[Stale TrueNAS data](TRUENAS.md#stale-truenas-data), and
[Read TrueNAS protection evidence](TRUENAS.md#read-truenas-protection-evidence).

### How is navigation organised in Pulse v6?
Pulse uses platform-shaped top-level pages:

- **Proxmox**, **Docker**, **Kubernetes**, **TrueNAS**, **vSphere**, and
  **Machines** (including a **VMs** tab at `/standalone/vms` when standalone
  hosts report virtual machines) keep platform-specific inventory and workflows
  together.
- **Map** (`/map`) draws your monitored estate, networks, storage, backups, and
  checks on one interactive topology view. See
  [See everything on one map](MAP.md).
- **Availability** (`/availability`) shows your website, service, device, and
  TLS certificate checks. It appears once you have a check. Add the first one in
  **Settings → Monitoring → Availability checks**.
- Storage, snapshots, backups, and replication appear inside the platform page
  they belong to.
- **Alerts** and **Patrol** provide cross-platform operational views. Changes
  waiting for approval, and what past ones did, are in **Alerts → Actions**.

The short-lived unified `/workloads`, `/storage`, and `/recovery` top-level
navigation was retired during the v6 prerelease cycle. See the
[historical migration note](MIGRATION_UNIFIED_NAV.md) if you are comparing an
older release candidate.

### Can I disable alerts for specific metrics?

Yes, for the controls offered in **Alerts → Thresholds**. Edit the relevant
default or resource row, use its **On/Off** toggle, save, then reopen the editor
to check the saved setting. The available resource overrides differ by platform;
not every default has a per-resource control. Use the editor rather than treating
`-1` as a universal value or hand-editing `alerts.json`.

**Off applies to that alert check, not all monitoring:**

- A metric's Off toggle does not hide its readings, stop collection or disable
  unrelated checks. Memory alerts, connectivity alerts and backup-age alerts
  are separate controls. Check warning and critical levels separately too.
- Check both the default and any override on the affected resource. A resource's
  explicit threshold can remain active even when its default is Off.
- Disabling a notification destination is different from disabling alert
  evaluation. Already queued notifications can reflect earlier settings; a
  message alone does not prove a new alert was evaluated after the save.
- **Patrol findings are separate from threshold alerts.** For CPU, memory,
  guest-disk and storage usage, Patrol currently uses its built-in threshold
  when the corresponding alert default is Off. Turning these alerts Off does
  not suppress a Patrol finding. See [how Patrol works](AI.md#how-patrol-works).

Use the existing alert entry or Patrol finding to identify which path produced
the warning. For missing messages, use the
[ordinary notification checks](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).
Do not induce an alert, send another Test or retry the queue merely to check Off.

For Docker or Podman, [runtime, container and machine alert scopes](DOCKER.md#runtime-and-container-alert-scopes)
are separate: runtime Offline Alerts does not mute its containers, and machine
maintenance is not a container-only mute.

For planned host reboots, set a **This resource and descendants** maintenance
window under **Operator overrides** in the resource's detail drawer so alerts
on child Proxmox VMs, containers, PBS datastores, and linked Docker containers
stay silenced while monitoring continues. Starting in `v6.11.0` (including
`v6.11.0-rc.3`), Pulse preserves descendant maintenance suppression across
startup polls even when rebooting a host restarts Pulse itself (`v6.10.0` and
`v6.11.0-rc.2` do not include this startup fix). See
[maintenance windows and per-resource monitoring modes](ALERTING.md#control-reminders-and-handle-an-incident).

### How do I un-mute a resource or resume normal monitoring?

If you muted an entire resource with **Mute all attention** or marked it
**Expected offline** (for example from an active alert card) and want alerts
back, you can restore **Normal monitoring** without clearing other saved
operator overrides:

- Open **Alerts → Thresholds → Alert delays and exceptions → Configure policies →
  Per-resource override and preview**, select the resource, and choose **Resume
  normal monitoring** in the **Resource monitoring mode:** banner (**Alerts
  muted** or **Expected offline**). **Maintenance and muting** above that
  banner only controls whether alert policy evaluation honours or ignores a
  muted state for that signal. It does not change the resource's own mode.
- For a Proxmox Backup Server under **Proxmox → Backups → Backup servers**,
  select **Resume monitoring** beside the **Alerts muted** or **Expected
  offline** badge on the server header.
- For a **Retired** resource (or to inspect or clear all overrides), open the
  resource's detail drawer (or **Show server** from a PBS datastore row),
  switch to **Manage**, restore **Normal monitoring** or **Active** lifecycle,
  and save. See
  [per-resource monitoring modes](ALERTING.md#control-reminders-and-handle-an-incident).

### How do I monitor temperature?

Check the affected host's active agent version, sensor and observation time
before changing its setup. A current Pulse server does not update every agent.
Compare the same host and sensor at the same time; CPU/SoC temperature is not
physical-disk SMART temperature. A missing reading is unavailable, **not zero**.

On Linux, the agent reads existing `sensors -j` output and recognised CPU/SoC
thermal sysfs sources. `lm-sensors` is not required for the CPU/SoC fallback.
Start with the [bounded, private local reading check](TEMPERATURE_MONITORING.md#check-existing-linux-readings-safely)
on the monitored host, not inside the Pulse container.

Do not run hardware detection, bus scans, load drivers or reboot the host merely
to fill a temperature row. Necessary sensor setup belongs in that host's normal
maintenance window. During backups, freeze/thaw or an unresponsive-host incident,
defer setup and diagnostics.

For a new Proxmox agent installation, follow the
[verified HTTPS and token-file setup](TEMPERATURE_MONITORING.md#recommended-pulse-agent-proxmox).
Recent usable agent temperature data does not also require SSH for that host;
do not mount root SSH keys into Pulse or loosen an existing restricted key to
repair a missing reading. Other platforms have different providers and limits:
see [Temperature Monitoring](TEMPERATURE_MONITORING.md).

---

## 🔐 Security & Access

### Does Pulse need root access on every Proxmox host?

No. Start with a dedicated read-only or narrowly scoped Proxmox API token; that
provides normal inventory, status, utilization, guest, and storage monitoring
without installing Pulse on the hypervisor. The optional Linux agent runs as
`root` by default when you need host-local telemetry such as SMART,
temperatures, mdadm, or full mount details. Agent commands and network
discovery are disabled by default. See
[Production Deployment and Security](PRODUCTION_SECURITY.md) for the full
trust boundary and rollout checklist.

### I forgot my password. How do I reset it?
Put a temporary password in Pulse's `.env` file, restart Pulse, sign in, and
change it in **Settings → Security**. The guide has the exact commands.

Use the [password recovery guide](TROUBLESHOOTING.md#i-forgot-my-password).
For the local administrator, update only the password in its active credential
source, preserving the username, tokens, configuration and data; deleting `.env`
is not a universal reset. The guide covers Docker, systemd and Proxmox LXC,
including deployment overrides, private backups and verification. SSO login,
temporary lockouts and a fresh install's missed bootstrap token need different
steps; do not reset a working installation to retrieve that token.

### How do I enable HTTPS?
Set `HTTPS_ENABLED=true` and provide `TLS_CERT_FILE` and `TLS_KEY_FILE` environment variables. See [Configuration](CONFIGURATION.md#-https--tls).

### Can I use Single Sign-On (SSO)?

Yes. You can keep more than one **OIDC** or **SAML** provider active in
**Settings → Security → Single Sign-On**. Follow the [OIDC setup guide](OIDC.md#-quick-start)
for OIDC. If your reverse proxy handles sign-in instead, see the
[Proxy Auth Guide](PROXY_AUTH.md) for Authentik, Authelia and Cloudflare.

**Keep an independent administrator login and leave its session open.**
For SAML, use your identity provider's metadata URL or XML, or enter its SSO URL
and certificate manually. When both are present, **Test** checks metadata first.
**URL format OK** applies only to manual SSO URL checks, and a passed **Metadata
read** still reports **Sign-in not tested**. Resolve **No signing cert read** or
**Expired cert found** warnings before relying on the provider. A new SAML draft
defaults the email attribute to `email`, while editing a saved provider keeps an
unset email attribute blank.

You can register Pulse in your identity provider before turning SAML sign-in on:
open **Edit** on a saved disabled provider (or use the card once enabled) to copy
its **SP Metadata** and **ACS URL**. If either URL is unavailable, check
**Settings → System** public URL and the saved provider settings rather than
inventing a URL. Sign in with the new provider in a separate browser profile or
private window and check that the account has the expected Pulse permissions.
Keep your independent administrator login available.

If OIDC discovery, token exchange, JWKS, or SAML metadata fetches fail against a
same-host or reverse-proxied identity provider, check
[Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches):
Pulse blocks loopback and link-local addresses by default for server-side SSO
requests, always blocks cloud metadata and credential endpoints
(`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`,
`100.100.100.200`, `192.0.0.192`, `168.63.129.16`, `metadata.google.internal`,
and `metadata.goog`, with or without a trailing dot) ahead of every allow
option, and only follows same-origin redirects. On self-hosted servers where a
same-host provider is reachable only on loopback or a link-local host gateway
(such as rootless Podman `169.254.1.1`), you can opt in its exact `https://`
origin(s) with `PULSE_SSO_TRUSTED_ORIGINS` and restart Pulse while keeping TLS
verification and same-origin redirects on (add the host to `NO_PROXY` if an
HTTP proxy is set, and hosted Pulse Cloud ignores it). On hosted Pulse Cloud, tenant
outbound requests also refuse private and shared/special-use internal ranges
(`100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`). OIDC
discovery, JWKS key refresh, token exchange, and token refresh requests enforce
a 15-second HTTP client timeout on both default and custom CA bundle clients, so
a stalled `jwks_uri` or token endpoint fails cleanly and the next sign-in
retries without restarting Pulse.

---

## ⚠️ Troubleshooting

### No data showing?

Start with whether the dashboard has received any readings in this session.

**Waiting for data?** The live connection is open, but the first dashboard
snapshot has not arrived. After about 30 seconds the page itself warns about
the wait, even when the header is hidden. A blank table at this point does not
mean there are no monitored systems, and the wait alone does not mean Pulse
detected a stall. If it persists, compare with another signed-in browser on
the same Pulse server. If that browser has current readings, start with the
affected session. If both are waiting, use the [dashboard delivery checks](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled)
before changing source connections.

**Several independent sources stopped together?** Note the latest stored time
in **History** for a resource Pulse polls through its platform API and the
**Seen** time in **Machines** for a host that uses a Pulse agent. Compare them
over the same period, allowing for their usual poll and report intervals and
any retry delays.

If neither time advances while the monitored systems still respond, note when
the gap began and use the [stalled-dashboard checks](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled)
before changing a connection. A green Health check or a watchdog heartbeat
does not tell you whether alert rules ran.

On standalone installs, the dashboard header connection badge also checks
`/api/health` periodically while signed in (every 30 seconds once connected with
initial state, every 15 seconds while waiting for the first snapshot or while
disconnected with a reachable backend, and every 5 seconds while reconnecting).
If `/api/health` reports `websocketStateStalled: true` because a shared
WebSocket state build has been held for at least 30 seconds while the socket is
connected or the backend is reachable, the header badge switches to an amber
**Updates stalled** warning (`Backend is reachable, but live dashboard state
updates are stalled.`) and clears automatically once live updates resume. If the
backend itself is unreachable or unhealthy while the socket is down,
**Reconnecting...** or **Disconnected** still takes precedence. A green
**Connected** badge only means live updates are connected (`Live updates are
connected. Source readings may be older.`), and hosted or multi-tenant servers
omit `websocketStateStalled` from public `/api/health`. On phones the
header shows only the badge's coloured dot, and the page itself warns when a
connection problem lasts.

| Missing item | Check existing evidence first |
| --- | --- |
| Whole page or resource | Open its platform page, not just Machines. Follow the [current navigation guide](TROUBLESHOOTING.md#old-bookmarks-dont-work) for moved pages and bookmarks. |
| Current readings | Check the affected connection in **Settings → Infrastructure**: is it enabled, and does its last activity advance during ordinary polling? For an agent, compare **Last seen** with the particular missing reading. |
| History only | Check the selected resource and time range. A current value does not prove that samples were stored for that chart; use [History troubleshooting](METRICS_HISTORY.md#troubleshooting). |

A green connection badge, recent **Last seen** or successful **Test Connection**
does not prove that every reading is fresh. Missing or unavailable is not zero.

- **Proxmox nodes** show reading status beside the node name on both desktop and
  phones, withholding live metrics and uptime when readings are not current:
  **Offline** (a failed Proxmox read does not prove the host is powered off),
  **Stale · API error** (a linked agent is online while the Proxmox connection
  failed), **Stale · Degraded** (the Proxmox provider is degraded), **Stale**
  (Pulse has no recent Proxmox readings), and **Degraded** (a node warning with
  current Proxmox readings). On **Proxmox → Overview**, **Some Proxmox VE
  collections failed.** means affected node and guest readings may be missing
  or out of date, even if a separate linked agent is current, and adds a detail
  line (`Last Proxmox VE reading: ...`) naming up to three failing nodes longest
  silence first with each node's own Proxmox VE reading age (counting additional
  nodes as `and N more node(s)`, marking unset timestamps `(no reading time
  reported)`, distinguishing same-named nodes by connection, cluster, or node
  ID, or showing `Affected: N guest(s).` when only guests fail).
  **Some Proxmox VE readings are stale.** means affected readings are
  historical, not current, and adds a detail line (`Last Proxmox VE reading: ...`)
  naming up to three stale nodes longest silence first with each node's own
  Proxmox VE reading age (counting additional nodes as `and N more node(s)`,
  marking unset timestamps `(no reading time reported)`, distinguishing
  same-named nodes by connection or cluster, or showing `Affected: N guest(s).`
  when only guests are stale). Both warnings can appear together without hiding
  node or guest details. Pending discovery without an error and agent-only
  staleness do not trigger either warning.
- **Workloads (VMs and containers)** across Proxmox, VMware vSphere, Docker, and
  Kubernetes surface stale primary provider telemetry without falsely flagging
  fresh hypervisor readings when only an optional linked Pulse agent goes quiet.
  Stale running and stopped workloads leave **Running** and join **Attention**
  (while explicit **Offline**, **Error**, and **Failed** states stay ahead of
  staleness), stale parent nodes show an amber **Stale data** badge in the node
  group header (`Node telemetry is stale. Workload readings below reflect the
  last poll received.`) without dimming guests as **Node offline**, affected
  workload rows show an inline amber cue (`Stale · <age>` or `Stale data`) while
  preserving last-known values, workload search matches stale labels, details,
  and recorded source errors, and expanded workload drawers switch the header
  indicator to amber, display an inline **Readings are stale** notice, defer
  stale primary-provider metrics in inline History as last-known
  (`Last value received <age> ago.` or `Last value received before polling
  stopped.`) while keeping live linked-agent disk readings current when the
  agent supplies disk usage, and show static total disk capacity
  (`<total> disk`) in the facts strip instead of stale used bytes until live
  telemetry recovers. When the primary provider reports an explicit `error`,
  `failed`, or `unauthorized` status (or an error before status is established),
  affected workload rows instead show `Collection error · <age>` / `Collection
  error` (without borrowing an unrelated impaired source's age),
  collection-errored parent nodes show an amber **Collection error** badge
  (`Proxmox collection failed for this node. Workload readings below reflect
  the last poll received.`) without dimming guests as **Node offline** when
  retained host state is present, workload search matches both `collection
  error` and `stale data`, expanded drawers show a **Collection error** notice,
  and deferred History shows `Collection error. Last value received <age> ago.`
  when an age is known while deferred History without an age shows `Last value
  received before collection failed.`, while an explicit `stale` status keeps
  quiet staleness even if an older error lingers.
- **Machines** (`/standalone/machines`) keep last-known metrics visible when a
  Pulse Agent stops reporting (when `agent.stale` is true, `lastSeen` is older
  than 5 minutes, the agent source records an error or an impaired status, or
  backend `health.verdict` is `stale` for the agent itself), moving the host
  out of **Healthy** into **Attention** with an amber **Stale** status indicator
  while keeping explicit **Offline** and awaiting-first-report states distinct.
  A host whose agent is still reporting is not marked **Stale** when only
  another source on it, such as an availability check or Docker, stalls. The
  **Temp** column shows a stale host's reading as last known without
  threshold colour.
  A table banner lists affected hosts and ages (`Telemetry is stale for <host>
  (<age>). CPU, memory, disk, and sensor readings shown are last known values
  until their agents report again.`), each affected row shows an always-visible
  compact amber cue (`Stale · <age>` or `Stale data` on desktop, and `Stale` on
  phones) beneath the machine name, machine search matches stale labels,
  details, and recorded source errors, retained RAID summaries are labelled
  `RAID Arrays (last known)`, and expanded machine details display an amber
  warning notice (`Agent has stopped reporting.`, `Showing last known
  readings.`, and `Last error:` when recorded). When the agent source reports
  an explicit `error`, `failed`, or `unauthorized` status (or an error before
  a status is established on a non-stale host), a separate table banner lists
  those hosts (`Agent collection failed for <host> (<age>). CPU, memory, disk,
  and sensor readings shown are last known values until collection recovers.`),
  affected rows and open drawer headers switch to an amber **Collection
  error** indicator, the inline cue reads `Collection error · <age>` (or
  `Collection error` when no report age is known) on desktop and phones without
  clipping, the **Agent** column marks the version `(error)`, expanded details
  and deferred History read `Agent collection failed.` (or `Agent
  authentication failed.` for `unauthorized`), and machine search matches both
  `collection error` and `stale data` (while `collection error` excludes
  merely quiet stale hosts). Explicit `stale` status stays under quiet
  staleness even if an older error lingers.
- **Proxmox Ceph clusters** (`/proxmox/ceph`) show a filter-aware warning banner
  above the table (**Some Ceph cluster readings are stale.**: `Health, monitors,
  OSDs, pools and capacity are last known, not current.`) when any displayed
  cluster has stopped reporting. A separate **Some Ceph cluster collections
  failed.** banner flags collection errors, so a quiet cluster cannot hide a
  failed one. Each banner lists affected clusters and their **Last Ceph
  reading**, when known. When the displayed Ceph observation carries its own
  timestamp, the warning banner, row, and drawer all date **Last Ceph reading**
  from that observation rather than a separate Proxmox source timestamp. Both
  banners appear independently, hiding when
  filters narrow to current-only clusters or live readings recover.
  Affected rows show **Poll failed** (`Poll failed · <age>`) for failed polls
  and **Stale data** (`Stale · <age>`) for quiet clusters beneath the cluster
  name on desktop and phones, moving affected **Healthy** or **Unknown**
  clusters out of **Healthy** into **Warning** with an amber **Poll failed** or
  **Stale** indicator (repeated in the open drawer header) while keeping worse
  **Warning** and **Critical** verdicts ahead of staleness. Retained monitor,
  OSD, pool and capacity figures remain visible. When there is no Ceph health
  message, **Detail** shows the readings warning, such as `Ceph collection
  error` or `No recent Ceph report`. An error without supplied detail shows
  `Ceph collection failed` or `Ceph authentication failed`.
  Open the cluster and look for **Readings** under **Worth checking**
  (`Shown figures are last reported values.`). **Last collector** identifies
  **Proxmox VE** or **Host agent** when known: check that VE connection in
  Settings or check that the reporting agent is running. That label names the
  source of the retained readings, not necessarily the cause of a failure.
  Inline History withholds stale snapshot values as live chart readings until
  fresh Ceph readings arrive.
- **Proxmox Backups** (`/proxmox/backups`) surfaces backend PVE and PBS poll
  staleness without hiding retained protection records or treating an optional
  stale host agent as a backup failure when provider polling is healthy. Two
  independent page-level warning banners separate explicit collection failures
  (**Some Proxmox backup collections failed.**: `Protection status, job counts,
  and restore points for affected sources show the last values received before
  polling failed. Check the affected Proxmox VE or PBS connections in Settings.`)
  from silent staleness (**Some Proxmox backup readings are stale.**:
  `Protection status, job counts, and restore points show the last values
  received before polling stopped.`). Each banner lists affected sources under
  `Last backup reading:`. Failed collections take their age only from the
  provider's own reading timestamp (never from a linked host agent, showing
  `(no reading time reported)` when absent). Stale sources with a longer
  reported telemetry gap keep `(reported stale age: <age>)` visible alongside a
  newer provider reading until the provider clock catches up.
  **Backup health** downgrades a green protected dot to amber with a
  `· Poll failed` (for collection failures) or `· Stale data` header cue while
  keeping counts and bars visible, **Backup jobs** adds `· Poll failed` or
  `· Stale data` while preserving **Last 24h** pills and 14-day bars, and only
  affected **Coverage** and **By date** rows show compact amber cues (`Poll
  failed · <age>` or `Poll failed`, including on phones, for explicit
  collection failures, and `Stale · <age>` or `Stale data`, or `Stale` on
  phones, for quiet sources) and expanded drawer notices (`Poll failed.` for
  collection failures, or `Readings are stale.` in **Coverage** and `Source
  telemetry is stale.` in **By date** for quiet sources), while search matches
  `poll failed` and `collection error` for failed polls alongside stale labels,
  details, and source errors. See
  [Stale Proxmox backup telemetry](RECOVERY.md#stale-proxmox-backup-telemetry)
  and [Stale PBS readings](PBS.md#stale-pbs-readings-and-unread-datastore-capacity).
- **Proxmox Replication** (`/proxmox/replication`) shows a filter-aware warning
  banner above the table (**Some replication job readings are stale.**:
  `Affected status, sync times, duration, and failure counts reflect the last
  successful Proxmox poll, not current conditions.`) whenever any displayed
  replication job has stale Proxmox readings, and a separate **Some replication
  job collections failed.** banner (`Affected status, sync times, duration, and
  failure counts reflect the last values received before polling failed. Check
  the affected Proxmox VE connections in Settings.`) when the owning Proxmox VE
  source reports a collection error. Both banners appear independently,
  hiding automatically when active filters narrow to current-only jobs or live
  polling recovers. Stale **Healthy** jobs move into the amber **Stale** filter
  chip while **Failed**, **Pending**, **Unknown**, and **Disabled** rows keep
  their primary status with an inline amber **Stale** cue. When the owning
  Proxmox VE source reports an explicit collection error (`error`, `failed`, or
  `unauthorized`), those rows display **Poll failed · `<age>`** or **Poll
  failed** (**Poll failed** on phones) instead, expanded drawers lead with
  **Poll failed.** instead of **Stale data.**, and search matches both
  `poll failed` and `stale`. See
  [Proxmox replication freshness](RECOVERY.md#proxmox-replication-freshness).
- **Proxmox Mail Gateway** (`/proxmox/mail`) shows a filter-aware warning banner
  above the table (**Some Mail Gateway readings are stale.**: `Affected uptime,
  mail-flow, quarantine, and queue figures reflect the last successful Mail
  Gateway poll, not current conditions.`) whenever any displayed Mail Gateway
  instance has stale PMG source readings, and a separate **Some Mail Gateway
  collections failed.** banner (`Affected uptime, mail-flow, quarantine, and
  queue figures may be missing or out of date. Check the affected Mail Gateway
  connections in Settings.`) when Pulse could not connect to the gateway or a
  displayed gateway's PMG poll reported `error`, `failed`, or `unauthorized`, so
  a quiet gateway cannot hide a failed one. Start with that connection's
  credentials and reachability in Settings. Both banners can appear together,
  each hiding automatically when active status or search filters narrow to
  current-only instances or live polling recovers. Two gateways with the same
  name are told apart by PMG host, such as `mx (mx.east.example)`. When the
  connection fails, the row shows **Poll failed** instead of **Readings stale**,
  the banner says **no reading time reported** (the failed attempt is not
  treated as a successful reading), the expanded drawer shows **Poll failed.
  This poll did not return readings.** with any reported error (`PMG API
  connection failed`), and search matches `poll failed` alongside
  `readings stale` and `stale data`. For other stale or failed readings, the
  expanded drawer shows **Readings stale. Showing the last poll.** and says
  `PMG API authentication failed` or `PMG collection failed` when PMG reported
  a failure without error text. Existing columns, row cues, and expanded drawer
  notices remain intact. See
  [When readings are stale](MAIL_GATEWAY.md#when-readings-are-stale).
- **TrueNAS Storage** (`/truenas/storage`) shows a filter-aware warning banner
  above the table (**Some TrueNAS storage readings are stale.**: `Affected pool,
  dataset, and disk capacity, health, and temperature figures reflect the last
  successful TrueNAS poll, not current conditions.`) whenever any displayed
  pool, dataset, or physical disk has stale TrueNAS readings, and a separate
  filter-aware warning banner (**Some TrueNAS storage collections failed.**:
  `Affected pool, dataset, and disk capacity, health, and temperature figures
  reflect the last successful TrueNAS poll because Pulse could not refresh
  TrueNAS storage data. Check the affected TrueNAS connections in Settings.`)
  whenever any displayed item reports an explicit collection failure (`error`,
  `failed`, or `unauthorized`). Both banners can appear together for different
  appliances, each hiding automatically when active status, storage type, or
  search filters narrow to current-only items or live polling recovers.
  Affected **TrueNAS → Storage** rows mark failed collections **Collection
  error**, while **Storage → Physical Disks** marks failed polls **Poll failed**
  (`Poll failed · <age>` when the last reading age is known), leads expanded
  disk drawers with **Poll failed.** and any reported poll error, and matches
  `poll failed` and `collection failed` in disk search. Existing columns, row
  cues, and expanded drawers remain intact.
- **TrueNAS protection** (`/truenas/protection`) matches cached ZFS snapshots
  and replication tasks to their owning TrueNAS system (by connection ID or
  provider scope first, then unambiguous hostname) when TrueNAS polling hits a
  collection error, goes stale, or the system goes offline in Pulse, separating
  **Some TrueNAS protection collections failed.** (`error`, `failed`, or
  `unauthorized`) from **Some TrueNAS protection readings are stale.** with
  independent filter-aware table banners. Stale
  **Healthy** and **Running** events leave those filters, join **Attention**
  and the dynamic amber **Stale** filter chip, and rank above fresh events
  behind **Failed** and **Warning**. Stale **Healthy** rows show an amber
  **Stale data** badge (**Stale** on phones), while stale **Failed**,
  **Warning**, muted non-pulsing **Running**, and **Unknown** rows keep their
  outcome badge with an amber **Stale data** cue beneath the dataset name.
  A failed collection (`error`, `failed`, or `unauthorized`) shows **Collection
  error** in place of **Stale data**, on phones too. Expanded drawers show `Readings from <system> may be out of date.` and
  `Showing the last reported protection event. Newer snapshots, replication
  runs, or failures may be missing.` alongside **Status** (`Stale data`) and
  **Last reported**, clearing automatically when live polling recovers.
- **vSphere datastores** keep their last reported capacity, active alarms,
  maintenance state and **Last reported inaccessible** status visible while
  marking stale rows **Stale data** beside the name, or **Collection error**
  when their vCenter connection reports a collection error, each with the last
  reading age (and noting `vCenter has not updated this datastore recently.` on
  inline Capacity History). Missing or
  unreadable capacity displays as a dash (`—`), not `0%`.
- **vSphere ESXi hosts and networks** also show **Stale data** beneath stale
  names on desktop and phones (and **Collection error** on affected ESXi host
  rows when vCenter collection fails, while keeping pending or unknown sightings
  without an error quiet) while preserving severe failure states (including
  **Last reported offline** for offline networks with stale vCenter reads) and
  retained metrics, uptime and counts. Network rows from a vCenter connection
  that reports a collection error show **Collection error** with the last
  reading age instead of **Stale data**. vSphere host, datastore, network, and VM
  search indexes stale labels and recorded vCenter collection-error messages.
  Expanded vSphere drawers surface the stale or collection-error detail under
  **Worth checking** (**Readings**), and inline host History defers live metrics
  with `vCenter has not updated this host recently.` while keeping last-known
  values visible until live polling recovers.
- **vSphere Activity** (`/vmware/activity`) and **platform alert tables**
  (**Health Signals** on **VMware → Overview** and **VMware → Health**,
  **Health Alerts** on **TrueNAS → Overview**, and **Active Alerts** on
  **Docker → Overview** and **Kubernetes → Overview**) surface an amber
  **Stale data** cue beneath affected resource names when their provider or
  agent stops reporting fresh data or hits a collection error (vSphere Activity
  rows from a vCenter connection with a collection error read **Collection
  error** instead, matching the collection-failure banner, VMware **Health
  Signals** and TrueNAS **Health Alerts** rows from a source reporting an
  explicit `error`, `failed`, or `unauthorized` collection failure likewise
  read **Collection error** with the live last-reading age when known rather
  than borrowing an unrelated impaired source's staleness age, Docker **Active
  Alerts** rows from a Docker source reporting an explicit `error`, `failed`, or
  `unauthorized` collection failure likewise read **Collection error** with the
  live last-reading age from the Docker source's own `lastSeen` timestamp when
  valid rather than borrowing unrelated agent or resource-wide staleness ages,
  and Kubernetes **Active Alerts** rows from a Kubernetes source reporting an
  explicit collection failure or degraded status read **Collection error** or
  **Collection degraded** with the live last-reading age derived strictly from
  the Kubernetes source's own `lastSeen` timestamp when valid rather than
  borrowing unrelated host-agent or resource-wide staleness ages), while
  preserving
  **Critical**, **Warning**, **Info**, **Success**, **Running**, and **Failed**
  severity or state indicators. Expanded alert drawers show an amber inline
  notice (`This alert reflects the last report received and may no longer be
  current.`), expanded vSphere activity drawers show `Activity records reflect
  the last report received and newer vCenter tasks or events may be missing.`,
  search matches stale labels and collection errors on vSphere, TrueNAS and
  Docker alert/activity tables, and stale notices clear automatically when live
  updates resume. On **VMware → Overview** and **VMware → Health**, the banner
  distinguishes **Some vSphere collections failed** (a collection error, failed
  poll, or rejected authorization), **Some vSphere collection sources are
  degraded**, and **Some vSphere health readings are stale**, without treating
  unknown or pending sightings as stale. Different warnings can appear
  together, each naming affected resources and their last vCenter reading age
  when known. `New alarms may be missing, and older alarms may still be listed.
  Check collection status for your vCenter connections in Settings.` The
  warnings clear independently as reporting recovers, preserving existing alarm
  severity, age, and detail. While readings are uncertain, an empty Health list
  is qualified rather than claiming no active issues.
  On **TrueNAS → Overview**, when TrueNAS has stopped updating
  readings used by the visible **Systems** or **Health Alerts** tables, a
  page-level banner (**Some TrueNAS readings are stale**: `An online Pulse
  agent does not confirm that TrueNAS is still updating. Health alerts may be
  missing or still reflect an earlier poll.`) appears without treating a stale
  linked agent as stale TrueNAS collection. When a visible TrueNAS source
  explicitly reports `error`, `failed`, or `unauthorized`, a separate
  **TrueNAS collection failed** warning (`Health alerts may be missing or out
  of date. Check the affected TrueNAS connections in Settings, even if the
  Pulse agent is online.`) appears independently alongside it until each
  recovers, and affected **Systems** and **Health Alerts** rows show
  **Collection error** (with live last-reading age when known) instead of
  **Stale data**. Each warning names
  affected systems using TrueNAS's own last reading time (or counts affected
  alerts when only **Health Alerts** rows are affected) and links **How to
  check TrueNAS polling** to
  [Stale TrueNAS data](TRUENAS.md#stale-truenas-data).
- **Kubernetes clusters, nodes, pods, Deployments and controllers**, together
  with the remaining Kubernetes inventory tables (**Autoscaling**, **Services**,
  **Networking**, **Storage**, **Configuration**, **Policy** and **Events**),
  show **Stale data** (or **Collection error** / **Collection degraded** when
  collection fails, adding the live last-reading age from the Kubernetes
  source's own last report without borrowing an unrelated host-agent or
  health-telemetry age, with `Last error` in expanded drawers while keeping
  pending or unknown sightings quiet) when Kubernetes reporting goes quiet or
  hits a collection error, even if a merged host agent or attached availability
  check keeps the host online. Across all Kubernetes tabs (**Overview**,
  **Nodes**, **Workloads**, **Services**, **Storage**, **Configuration**, and
  **Events**, including direct bookmarks), when any Kubernetes resource source
  has explicitly aged out, a page-level banner (**Some Kubernetes readings are
  stale**: `Readiness and alerts may reflect an older report. Check that the
  Pulse agent is still reporting Kubernetes data.`) appears above the tab
  content without labelling a pending or unrelated source stale, and clears
  automatically when live reporting recovers. When Kubernetes collection sources
  are impaired without an aged-out reading, the banner instead reads **Some
  Kubernetes collection sources are degraded** (`Readiness and alerts may
  reflect an older report because Pulse could not refresh Kubernetes data. Check
  the Pulse agent and cluster API connection.`). Worse states such as
  **Offline**, **NotReady**, **Unschedulable**, **Failed**,
  **CrashLoopBackOff**, **Pending** and replica shortfalls stay ahead of
  staleness alongside a compact inline **Stale data**, **Collection error**, or
  **Collection degraded** cue (without duplicating an existing **Stale data**,
  **Collection error**, or **Collection degraded** status label), and **Events**
  rows keep their **Warning** and **Normal** severity dots alongside the **Stale
  data** cue. Stale resources move out of **Healthy** into **Attention** and
  **Nodes needing attention**, inventory search matches **Stale data** and
  recorded source errors, and expanded object and record drawers (including
  ConfigMaps, Secrets, ServiceAccounts, RBAC, Policy and Events) show
  `Showing the last Kubernetes report — no fresh update received recently.` (or
  `Kubernetes collection error — showing the last report received.` /
  `Kubernetes collection is degraded — showing the last report received.`,
  appending `Last Kubernetes report: <age> ago.` when the Kubernetes source has
  a recorded report time) without hiding retained metrics or counts.
- **Docker Compose applications and Swarm** (`/docker/applications` and
  `/docker/swarm`, covering Services, Tasks, Nodes, Configs and Secrets) show
  **Stale data** when Docker reporting goes quiet, or **Collection error**
  (`Collection error · <age>` when a valid Docker `lastSeen` timestamp is
  present, ticking live without adopting unrelated agent or resource-wide
  staleness ages) when a Docker source reports an explicit `error`, `failed`, or
  `unauthorized` collection failure, turning stale or errored healthy or muted
  snapshots amber instead of green while keeping worse states (**Failed**,
  **Rejected**, **Orphaned**, **Manager unreachable**, **Down**, **Drained**,
  **Update paused**, **Rolling back**, **Rollback paused**, and `0 / N running`)
  ahead of staleness. On **Docker → Applications** (`/docker/applications`),
  whenever any displayed Compose application has stale readings, a filter-aware
  warning banner (**Some Compose application readings are stale.**: `Affected
  service, container, and status figures reflect the last successful Docker
  report, not current conditions.`) appears above the table and hides
  automatically when active status or search filters narrow to current-only
  applications or when live readings recover. Displayed Compose applications
  with an explicit Docker collection failure show a separate filter-aware
  warning banner (**Some Compose application collections failed.**) with its own
  live-ticking `Last Docker reading:` detail line, and **Docker → Swarm**
  similarly separates **Some Docker Swarm collections failed.** from **Some
  Docker Swarm readings are stale.** with independent `Last Docker reading:`
  detail lines so a quiet stale host cannot hide a collection failure. On narrow
  phone viewports, the inline **Stale data** or **Collection error** cue stacks
  below the row name so long names remain readable. Stale Compose applications
  move out of **Healthy** into **Attention**, stale Swarm resources move out of
  **Healthy** into **Attention**, and expanded detail panels show an inline
  warning notice
  (`Showing the last Docker report — no fresh update received recently.`,
  `No Docker report for <age> — showing the last values received.`, or
  `Docker collection error — showing the last report received.`, plus
  `Last error:` and `Last Docker report: <age> ago` when reported) without
  hiding retained counts, states or metadata.
- **Docker images, storage and networks** (`/docker/images`, `/docker/storage`
  covering **Volumes** and **Engine Storage Usage**, and `/docker/networks`)
  also show an amber **Stale data** status indicator and inline **Stale data**
  cue beside the row name when Docker or Podman reporting goes quiet (or
  **Collection error**, with `Collection error · <age>` when a valid Docker
  `lastSeen` timestamp is present, when a Docker source reports an explicit
  `error`, `failed`, or `unauthorized` collection failure), keeping
  last-reported counts, sizes, update checks and network metadata visible. Each
  tab separates explicit collection failures into its own banner (**Some Docker
  image collections failed.**, **Some Docker storage collections failed.**, and
  **Some Docker network collections failed.**) with an independent live-ticking
  `Last Docker reading:` detail line rather than collapsing into the
  stale-readings banner, and on narrow phone viewports the inline cue stacks
  below the row name so long names stay readable. On `/docker/images`, stale
  **Current** update badges switch from green to muted while worse update states
  stay visible. On `/docker/networks`, stale networks move out of **In use** and
  **Unused** into **Attention**, keep last-reported container counts without
  painting **State** green, and apply source freshness to attached containers
  while keeping worse states (such as **Offline** or **Unhealthy**) ahead of
  staleness. Expanded drawers across images, volumes, engine storage usage,
  networks and **Host Overview** display the same inline Docker stale-readings
  notice and freshness-aware status indicator (showing **Collection error** on
  explicit collection failures) until live reporting recovers. On the agent
  side, registry image-update lookups share a 2-minute per-cycle budget (at
  most 60 seconds per lookup) and defer remaining lookups to the next report
  with unknown update status rather than stalling container collection, and an
  expired collection cycle fails instead of sending a partial report so
  containers, volumes, and networks stay on their last complete inventory
  rather than disappearing.
- **Physical disks** (on Storage disk tables, linked storage-pool disk rows, and
  **Physical Disks & SMART** cards in guest, machine, and host drawers) surface
  source staleness when a host agent, Proxmox poller, or TrueNAS source stops
  updating or hits a collection error. Clear stale disks switch from **Healthy**
  or **Online** to amber **Stale**, leave the **Healthy** filter, join
  **Attention** and **Warning**, and sort ahead of fresh healthy disks. Worse
  verdicts (**Replace Now** and **Needs Attention**) stay visible with an inline
  amber **Stale data** cue beneath the disk name (or beside the health label in
  guest, machine, and host drawers). Stale temperatures and SSD **Life
  remaining** percentages render in muted dotted-underline last-known styling
  and never trigger a live **Running Hot** verdict. Physical disk search matches
  `stale`, `stale data`, refresh age, and recorded source error text, and
  expanding a stale disk shows an amber inline notice (`Stale data. Retained
  last-known disk readings.` with the last refresh age and source error when
  present, plus `Health, temperature, and SMART readings reflect the last report
  received and may no longer be current.`), labels the health card **Last known
  temperature**, and defers temperature and SMART history charts as last-known
  values until live reporting recovers. On the **Storage** Physical Disks view,
  when any visible physical disk has stale readings, a filter-aware warning
  banner (**Some physical disk readings are stale.**: `SMART health,
  temperature, and wear for affected disks show the last successful poll, not
  current conditions.`) appears above the table and hides when filters narrow to
  current-only disks or live readings recover. Visible disks reporting an
  explicit collection failure (`error`, `failed`, or `unauthorized`) show a
  separate filter-aware warning banner (**Some physical disk collections
  failed.**: `SMART health, temperature, and wear for affected disks show the
  last successful poll because Pulse could not refresh disk data.`), so a stale
  source cannot hide a collection failure. Both banners can appear together with
  independent live-ticking detail lines and clear independently when filtered
  out or when live updates recover. For an explicit collection failure, the
  affected disk row shows **Poll failed** instead of **Stale** or **Stale data**
  (alongside any worse verdict such as **Replace Now** or **Needs Attention**
  and the last reading age when known), and the expanded disk drawer leads with
  **Poll failed.** and the reported poll error. Separately, when an NVMe drive
  reports a 128-bit SMART counter (`media_errors`, `power_on_hours`,
  `power_cycles`, or `unsafe_shutdowns`) above the 64-bit reporting limit, the
  agent keeps the drive's health, temperature, wear, and remaining SMART
  readings instead of dropping the record, Disk Details shows any capped counter
  as **At or above reporting limit**, and capped media errors still raise
  `Media errors detected (count at or above reporting limit)`. See
  [S.M.A.R.T. Disk Health](UNIFIED_AGENT.md#smart-disk-health).
- **Storage pools** (Proxmox storage pools, Ceph storage pools, and TrueNAS ZFS
  pools on **Storage** tables) surface source staleness when polling goes quiet
  or hits a collection error, even when an unrelated availability check stays
  healthy. Stale clear pools switch to amber **Stale** (leaving **Status:
  Healthy**, joining **Status: Needs attention** and **Status: Warning**,
  sorting ahead of fresh healthy pools, and grouping under `stale` when grouped
  by status). Explicit severe pool states (**Faulted**, **Offline**,
  **Critical**, **Failed**, **Unavailable**, **Degraded**, and **Warning**) keep
  their state label and tone, and open alert headlines remain visible. Both show
  an inline amber **Stale data** cue beneath them on desktop and phones while
  keeping retained usage bars visible. Storage search matches `stale`,
  `stale data`, refresh age, and source error text. Expanding a stale pool
  drawer lists the stale **State** reason under **Worth checking**, frames
  inline Capacity History as last known
  (`Retained last-known storage values, not a current reading.`) instead of live
  readings, and shows total pool capacity rather than a live used figure in the
  facts strip until live updates resume. On the **Storage** Pools view, when any
  visible storage pool has stale readings, a filter-aware warning banner (**Some
  storage pool readings are stale.**: `Capacity, usage, and health for affected
  pools show the last successful poll, not current conditions.`) appears above
  the table and hides when filters narrow to current-only pools or live readings
  recover. Visible pools reporting an explicit collection failure (`error`,
  `failed`, or `unauthorized`) show a separate filter-aware warning banner
  (**Some storage pool collections failed.**: `Capacity, usage, and health for
  affected pools show the last successful poll because Pulse could not refresh
  storage data.`), keeping collection-failure precedence across merged records
  and Ceph pool consolidation so a stale source cannot hide a collection
  failure. The affected row shows **Poll failed** instead of **Stale** or
  **Stale data**, alongside any pool fault or alert and the last reading age
  when known. **Worth checking** in the expanded row shows the poll error when
  one was reported. Both banners can appear together, with independent
  live-ticking detail lines. Each clears when filtered out or when live updates
  recover.
- **Infrastructure Map** (`/map`) separates explicit collection and polling
  failures from quiet staleness across **By host** and **By role** views so
  affected tiles never show a green **Healthy** dot. A filter-aware warning
  banner above the map reads **Some map collections failed.** (when visible
  resources report collection errors), **Some map collections failed and other
  readings are stale.** (when both collection errors and quiet stale resources
  are visible), **Some map readings are stale.** (when visible resources have
  stopped reporting), or **Map readings are stale.** / **Map readings are stale
  and some collections failed.** (when no fresh telemetry has arrived recently
  across the estate), noting that `Shown status and metrics reflect the last
  received report, not current conditions.` Quiet stale tiles switch to
  **not reporting**, while explicit collection failures switch to **needs
  attention** (keeping stronger **critical** verdicts ahead of both and keeping
  collection-error resources visible under the **Critical & warning** filter),
  display a **POLL ERR** badge on host headers, and show **Collection error**
  badges with failure detail on host inspector drawers and storage pools. The
  banner hides when active search or filters narrow to current-only resources
  or zero matches, avoids naming resources and redacts raw error details when
  **Hide names** is enabled, and clears automatically when live telemetry
  recovers. See [Read the map](MAP.md#read-the-map).
- **Server-anchored staleness and relative-time clocks:** Across Proxmox,
  Backups, Storage, Ceph, Replication, Mail Gateway, TrueNAS, VMware vSphere,
  Workloads, Machines, Docker, Kubernetes, Availability, Infrastructure Map,
  Alert History, snooze presets, held notification lookbacks, and Docker
  container-update timers, relative ages, staleness banners, and running
  `vzdump` checks anchor to live Pulse server wall time rather than raw
  workstation browser time. Pulse derives that offset from same-origin
  non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never
  snapshot `lastUpdate` timestamps, using a 2.5 s engage / 1.5 s release
  deadband so synced browsers stay at 0 ms offset while a skewed browser clock
  (such as a one-hour DST or timezone mismatch) cannot mark fresh readings
  stale or drop recent backups and alerts. Published releases through v6.10.0
  do not yet include this server-clock anchoring.

Use the relevant checks for [stale TrueNAS data](TRUENAS.md#stale-truenas-data),
[stale Kubernetes readings](KUBERNETES.md#stale-kubernetes-readings),
[stale Proxmox backup telemetry](RECOVERY.md#stale-proxmox-backup-telemetry),
[empty PBS History](PBS.md#pbs-is-connected-but-history-stays-empty),
[missing or stale PVE replication jobs](TROUBLESHOOTING.md#replication-jobs-are-pending-stale-or-missing) or
[missing VM disk usage](VM_DISK_MONITORING.md#a-missing-reading-is-not-an-installation-diagnosis). Check Proxmox
[effective permissions](TROUBLESHOOTING.md#check-permissions-proxmox) only when
the affected operation reports an access error, not on a missing chart alone.

Keep the original time and displayed error. Do not replace credentials, delete
connections or re-enrol agents just to populate a chart. During a backup,
freeze/thaw or an unresponsive-host incident, defer setup, live tests and
**Run Diagnostics**; follow [safe evidence collection](TROUBLESHOOTING.md#collect-diagnostics-safely).
If logs are needed, use a bounded excerpt from the original incident and review
it locally before sharing, as described in [Getting Help](TROUBLESHOOTING.md#-getting-help).

### Alert notifications not arriving or showing Not retried or Rate limited?

Open **Alerts → Notifications** (`/alerts/notifications`) and check **Recent
delivery activity** alongside **Failure causes (last 7 days)** when a
**Notification delivery needs attention** banner is shown. A passing **Test**
uses your current saved destination settings and bypasses notification pauses,
so it does not prove that live alerts or previously queued deliveries succeeded.

- **Not retried and cause filtering:** Pulse stops retrying immediately for four
  deterministic causes (**Authentication failure**, **Configuration problem**,
  **Rejected by destination**, and **TLS failure**) and tags them **Not
  retried** next to their count in **Failure causes (last 7 days)** and on each
  matching row in **Recent delivery activity**. Select any cause in **Failure
  causes (last 7 days)** to filter **Recent delivery activity** to that cause,
  and select it again to clear the filter. Fix the underlying credentials,
  recipient, TLS certificate, or private-network allowlist (**Allowed Private IP
  Ranges for Webhooks** under **Settings → System → Network → Webhook
  Security**) before retrying. Cloud metadata and platform credential endpoints
  (and literal link-local URLs) stay refused ahead of **Allowed Private IP
  Ranges for Webhooks** whatever the list contains.
- **Automatic retries and email bursts (`Rate limited`):** **Connectivity
  failure**, **Rate limited**, **Destination server error**, and **Unclassified
  failure** stay untagged and retry automatically. Email delivery enforces a
  local SMTP send cap defaulting to **60 emails per minute** when unset. When a
  burst hits that local cap, Pulse returns `rate_limited`
  (`local rate limit exceeded`) immediately and hands the queue the one-minute
  window reset (rounded up to a whole second) as its retry delay, rather than
  sleeping in the transport loop or dead-lettering the burst before the window
  reopens. When an external provider returns a rate limit, avoid repeated
  manual tests and retries.
- **Held and deferred alerts:** Active alert cards in **Alerts → Overview** and
  **Held & deferred** rows in **Alerts → Notifications → Recent delivery
  activity** show plain-language suppression reasons rather than raw internal
  tokens, including **Snoozed**, **Grouped under primary alert**, **Awaiting
  backup check**, **Maintenance window**, **Resource muted**, **Resource
  retired**, **Expected offline**, **Container runtime muted**, and **Flapping**
  (with the pause end time when available). A held or deferred alert is
  intentionally suppressed by policy or operator state rather than a failed
  destination.
- **Recovering or clearing retained failures:** After editing a destination,
  save it and send one **Test** to confirm it arrives. **Retry retained
  deliveries** resends using the settings saved when those deliveries were
  originally queued and can send duplicates if a destination already accepted a
  message. Causes marked **Not retried** will fail again on retry unless the
  problem was fixed outside Pulse, so use **Dismiss retained failures** to clear
  the banner after updating destination settings without resending or deleting
  delivery history.

See [delivery health and status banners](ALERTING.md#read-delivery-health-and-status-banners),
[Webhooks](WEBHOOKS.md), and
[notification troubleshooting](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).

### Connection refused?

Distinguish your browser's connection to Pulse from Pulse's connection to a
monitored platform. If the browser cannot reach Pulse, check the actual service,
listening port and proxy using the [connection guide](TROUBLESHOOTING.md#connection-refused).
If Pulse opens but a platform request is refused, preserve that request's
redacted error and use its platform guide above; changing Pulse's listening
port does not repair the platform connection.

### CORS errors?

Keep the default same-origin policy when Pulse and its API use the same public
origin, including behind a reverse proxy. If a separate trusted browser app
needs cross-origin API access, allow only its exact origin (scheme, host and
port); `*` is not a login or proxy repair. Follow the
[CORS checks](TROUBLESHOOTING.md#cors-errors) before broadening browser access.

### High memory usage?
If Pulse stopped and you suspect it ran out of memory, start with
[the checks after a memory-cgroup kill](TROUBLESHOOTING.md#after-a-memory-cgroup-kill).
Use the evidence you already have. Once Pulse is running again, check that a
resource you already monitor is receiving new readings before taking any more
memory samples.

For a monitored VM, first check [guest memory, cache and available memory](TROUBLESHOOTING.md#guest-memory-is-high-but-available-memory-is-plentiful).
A high hypervisor footprint and one application's RSS measure different things;
compare existing readings from the same guest and time, not the Proxmox node.

First distinguish container usage from Pulse's resident memory (RSS); a high
LXC or Docker chart alone does not establish a leak. Use the
[read-only memory checks](TROUBLESHOOTING.md#memory-use-keeps-growing) for your
deployment while it is responsive.

If memory climbs while normal polling keeps working on a server with many
Proxmox or PBS agents, check whether agent short hostnames are failing DNS
lookup during `/api/auto-register`. Starting in `v6.11.0` (including
`v6.11.0-rc.3`), Pulse resolves hostnames before taking the registration gate
with a 2-second per-lookup timeout, bounded concurrency, and immediate
cancellation for timed-out callers (see [Auto-Register](API.md#auto-register-public)).
`v6.10.0` and `v6.11.0-rc.2` do not include that fix, so adding unresolvable agent
hostnames to `/etc/hosts` or fixing their DNS resolution drains the queued
requests without restarting Pulse.

A higher steady baseline is worth reporting even without continuing growth.
A lower reading ten minutes into a new process is not a like-for-like comparison
with a week-old run, or proof of recovery. Keep already available readings,
versions, uptime and workload context; do not restart to create a comparison.

Do not shorten retention, slow polling, restart Pulse or drop caches just to
lower the reading. Shorter retention removes history, and slower polling can
delay monitoring; neither establishes the cause. If the container is near its
memory limit or the host is unresponsive, stop sampling and prioritise safe
recovery.

### Can Pulse monitor 50 or more Proxmox hosts?

Pulse has automated API and metrics-store load coverage for a simulated
500-node estate, including 2,500 VMs and concurrent readers and writers. That
is regression evidence rather than a universal production certification:
retention, polling, storage latency, integrations, and guest count all affect
real capacity. Stage a large rollout and measure it using the checklist in
[Production Deployment and Security](PRODUCTION_SECURITY.md#production-rollout-checklist).

---

## 🧑‍💻 The Project

### Is Pulse developed with AI?
Yes. Pulse uses coding agents and other automation across development and triage. The maintainer sets product direction, controls releases, and remains responsible for the result. See [Development and Automation Transparency](AI_TRANSPARENCY.md) for the standing policy.
