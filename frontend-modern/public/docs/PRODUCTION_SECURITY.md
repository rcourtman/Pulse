# Production Deployment and Security

This guide answers the questions that matter before connecting Pulse to a
production or multi-cluster estate: whether it needs root, what it can change,
what it scans, how credentials and updates are handled, what Community includes,
and what scale has actually been tested.

The short version is: **start with API-only monitoring and add privileged agents
only where the extra telemetry is worth the additional trust**. Pulse does not
require an agent on every Proxmox host to monitor normal cluster inventory,
utilization, storage, guests, and status.

## Choose the least-privileged collection path

| Collection path and coverage | Privilege boundary |
| --- | --- |
| **Proxmox API only:** PVE, PBS, and PMG inventory; node and guest state; storage usage; and normal API metrics | No Pulse software runs on the Proxmox host. Use a dedicated read-only or narrowly scoped API token. |
| **Proxmox outbound agent proxy (NAT/firewall):** Read-only PVE and PBS API polls over `/api/agent/proxmox-proxy/ws` when Pulse cannot dial the Proxmox host directly | Monitoring-only `--enable-proxmox` agent (`proxyAgentId` on the node) with `agent:report` scope and local `0600` read-only tokens (`proxmox-pve-proxy.json` / `proxmox-pbs-proxy.json`), without `--enable-commands`, `agent:exec`, inbound firewall ports, or a VPN. Direct API-only stays preferred whenever reachable. See [Read-Only Outbound Proxmox and PBS API Proxy](AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy). |
| **Proxmox API plus host agent:** API coverage plus host-local telemetry; the available readings depend on the chosen agent profile | The full-telemetry Linux agent runs as `root` by default. Compare the [Linux agent profiles](#choose-a-linux-agent-profile) before granting host access. |
| **Guest-local agent:** Host metrics and optional Docker/Podman inventory inside a VM or LXC | The agent is trusted inside that guest only; it does not grant Pulse access to the hypervisor. |

For most Proxmox installations, begin with **Settings → Infrastructure**
(**Add infrastructure**). Add a host agent only after identifying a metric that
the Proxmox API cannot provide. The complete capability matrix is in
[Agent Security](AGENT_SECURITY.md#proxmox-deployment-choices).

**API-only does not mean no guest-agent commands.** Pulse can request VM
filesystem and memory readings through Proxmox's QEMU Guest Agent API without a
Pulse agent installed. Those reads share the channel used by freeze-enabled
backups. For an affected installation, follow the
[backup safety precaution](VM_DISK_MONITORING.md#backup-safety), including the
actual Pulse server and automatic updaters; stopping only a Pulse agent is not
enough. An OK backup task does not prove guest thaw or application recovery.
Do not run a backup or guest-agent probe just to test the monitoring setup.

Generated Proxmox API setup uses a separate `pulse-monitor` account and token
with monitoring ACLs. Review the generated script before running it, especially
if your organization maintains its own Proxmox roles. Do not reuse an
administrator's interactive account or a token that has unrelated write
permissions. On Proxmox VE 9+, Pulse setup intentionally omits
`VM.GuestAgent.FileRead` because Proxmox cannot restrict it to `/proc/meminfo`,
and granting it on `/` exposes arbitrary guest files to the API token. Prefer
QEMU memory ballooning or a guest-local Pulse agent for Linux cache-aware
memory, and see [Proxmox Deployment Choices](AGENT_SECURITY.md#proxmox-deployment-choices)
to tighten an older `PulseMonitor` role.

## What trusting a root agent means

Pulse's Linux/systemd agent runs as `root` by default because SMART devices,
temperature sensors, Docker or Podman sockets, host-local storage state, and
some platform integrations require root or equivalent access. That is a real
security boundary, not a cosmetic implementation detail.

The fresh-install posture limits that boundary:

- the service is marked `monitoring-only`, remote configuration cannot promote
  it, and its credential omits `agent:exec`;
- the health and Prometheus listener binds to `127.0.0.1:9191` by default;
- generated systemd units apply service hardening including
  `NoNewPrivileges=true`, private temporary storage, and kernel/control-group
  write protection;
- an agent reports to one authoritative Pulse server; additional observer
  connections are report-only;
- Proxmox guest Docker inventory through `pct exec` is disabled by default and
  requires an explicit server setting.
- On a Linux Proxmox VE cluster host running with `--enable-proxmox`, the agent
  also reads sibling node temperatures over Proxmox's inter-node root SSH keys
  (`/root/.ssh/id_ed25519` and `/root/.ssh/id_rsa`) unless disabled locally with
  `--disable-cluster-peer-sensors` or `PULSE_DISABLE_CLUSTER_PEER_SENSORS=true`.
- When `--enable-proxmox` is active, the agent also connects outbound to the
  dedicated read-only `/api/agent/proxmox-proxy/ws` channel using `agent:report`
  (not `agent:exec`). On the server, those sessions live in a separate
  `proxmoxProxyAgents` table that is never visible to `ExecuteCommand`,
  `ReadFile`, host updates, Docker actions, or guest lifecycle operations, while
  `/api/agent/ws` continues to reject `monitoring_collector` tokens unchanged.
  Local read-only PVE/PBS proxy tokens stay on disk (`0600` in
  `proxmox-pve-proxy.json` or `proxmox-pbs-proxy.json`), loopback requests dial
  only `https://127.0.0.1:8006` or `https://127.0.0.1:8007` with local TLS leaf
  certificate pinning when readable, and proxy schemas reject any non-GET
  operation or path outside `/api2/json/`.
- When Docker monitoring is enabled, the agent reads local Docker registry
  credentials (`config.json` / credential helpers) for private-registry update
  checks and forwards `X-Registry-Auth` only to the local Docker daemon (never
  to the Pulse server) unless disabled locally with
  `--disable-registry-credentials` or `PULSE_DISABLE_REGISTRY_CREDENTIALS=true`.
  Registry update lookups share a 2-minute per-cycle budget (at most 60 seconds
  per lookup), deferring unstarted lookups with an unknown update status, and a
  collection cycle whose context expires before inventory completes fails
  instead of sending a partial container list.

Both host-local opt-outs stay on the host and cannot be overridden by a
centralized agent profile.

The **Allow Pulse to run commands on this host** install option (the combined command
profile) is a separate trust decision.
It marks the root collector command-capable and gives its credential execution
scope so the same process can accept governed server requests. Existing
unmarked installations remain in a visible `legacy` compatibility state during
the migration. Agent Doctor reports both local authority and credential scope
so an over-scoped monitoring install is not mistaken for a safe default.

### Choose a Linux agent profile

If API data is sufficient, keep API-only monitoring: it needs no host agent.
For standard Linux systemd hosts that need local readings, there are **two
different least-privilege profiles**, not one interchangeable set of flags:

- **Typed-helper profile — `--least-privilege --enable-privileged-helper`.**
  The networked collector runs as `pulse-agent`, with root-owned binaries and
  no membership in the rootful Docker group. A separate root helper, isolated
  from the host network, handles bounded SMART, LXC filesystem and container
  summary reads, and signed collector-update transactions. This reduces the
  collector's authority; it does not remove all root code. Do not combine it
  with `--grant-smart` or `--grant-pct`, or remove the helper's `PrivateNetwork`
  isolation to recover a missing reading.
- **Legacy compatibility profile — `--least-privilege` alone.** The collector
  uses a non-root service account, but can join the `docker` group when Docker
  monitoring is enabled. Access to a rootful Docker socket is root-equivalent;
  a non-root username alone does not establish isolation. Optional
  `--grant-smart` and `--grant-pct` use scoped sudo wrappers, not the typed
  helper. An active sudo grant sets `NoNewPrivileges=false`; without those
  grants it stays enabled. These are deliberate privilege trade-offs, not
  fixes to apply automatically when telemetry is missing.

The typed-helper profile is **opt-in, not the default or full-telemetry parity**.
For rootful Docker or Podman it supplies container summaries, not container
stats, image-update checks or lifecycle actions. Full container monitoring
needs a supported collector-owned rootless socket; do not substitute a rootful
socket to fill the gap. The collector cannot enable the combined command
profile. A separately enabled action runner has its own credential and trust
boundary; choosing the helper does not enable it.

Both least-privilege choices are limited to standard Linux systemd hosts, not
NAS appliances or non-systemd platforms; an unsupported-profile refusal is not
a reason to bypass the installer. Check the
[profile details](AGENT_SECURITY.md#least-privilege-agent-profile) and
[support and qualification limits](AGENT_SECURITY.md#safe-profile-support-and-qualification-matrix)
against the version you intend to install. Ordinary `--update` preserves the
installed profile; it does not migrate a root collector to the typed helper.
Changing profile is a separate planned operation, not a diagnostic step.

See [Agent Security](AGENT_SECURITY.md) for the precise command, guest-access,
update, and service-hardening boundaries.

## Discovery and network access

Network discovery is **disabled by default** (`DISCOVERY_ENABLED=false`). Pulse
does not need discovery once you have configured known platform connections.

When enabled, discovery probes Proxmox service ports `8006` and `8007` across
the selected address range. It does not perform a general all-port scan. The
scan is bounded by configurable subnet allowlists and blocklists, a default
maximum of 1,024 hosts in each subnet, 50 concurrent probes, and one- and two-second
dial and HTTP timeouts. In a fixed production inventory, leave it off. If you
do use it, set an explicit allowlist rather than relying on automatic subnet
selection.

Normal network paths are:

- Pulse server → Proxmox API over HTTPS;
- Pulse server → OIDC/SAML identity provider over `https://` (or `http://` on a
  private LAN/VLAN)
- agent → Pulse server for enrollment, reports, configuration, updates, and
  (when `--enable-proxmox` proxies a NATted PVE/PBS host) strictly read-only
  `GET /api2/json/...` polling over `/api/agent/proxmox-proxy/ws`
- browser → Pulse web UI/API, preferably through HTTPS or a trusted reverse
  proxy.

Server-side OIDC discovery, JWKS, token, and userinfo fetches, SAML metadata
downloads, and SSO connection tests validate both the configured URL and its
resolved IP addresses before dialing. All cloud metadata endpoints
(`169.254.169.254`, `metadata.google.internal`, `metadata.goog`) and related
cloud platform and credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`,
AWS `fd00:ec2::/64`, GCP `fd20:ce::254`, Alibaba `100.100.100.200`, Oracle
`192.0.0.192`, and Azure `168.63.129.16`), including trailing-dot hostnames and
IPv4-mapped or transition IPv6 forms, are blocked **unconditionally ahead of
every outbound allow option**. Public and private LAN/VLAN addresses are
allowed by default for self-hosted instances, while loopback (`127.0.0.0/8`,
`::1`), other link-local (`169.254.0.0/16`, `fe80::/10`, including rootless
Podman `pasta` host gateways such as `169.254.1.1`), multicast, unspecified
addresses (`0.0.0.0`, `::`), and IPv6 transition addresses embedding any
blocked IPv4 destination are blocked by default. On self-hosted servers where a
same-host SSO provider is reachable only over loopback or a link-local host
gateway, `PULSE_SSO_TRUSTED_ORIGINS` can opt in exact `https://` origins for
server-side SSO fetches only while keeping TLS verification, same-origin
redirects, and the unconditional cloud-metadata block active (add the host to
`NO_PROXY` if an HTTP proxy is configured, and hosted Pulse Cloud ignores this
variable). OIDC IdP requests (discovery,
JWKS refresh, code exchange, and token refresh, on both default and custom CA
clients) enforce a 15-second HTTP client timeout so a stalled IdP cannot block
subsequent sign-ins until restart. Redirects must stay on the same scheme,
host, and effective port (`redirects must stay on the same origin`). In hosted
**Pulse Cloud**, tenant outbound checks (connections, availability checks,
address probes, and SMTP targets) also refuse private RFC 1918 / `fc00::/7`
networks and shared or special-use internal ranges (`100.64.0.0/10`,
`192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`), while self-hosted
organizations retain private LAN/VLAN access and public-only audit webhooks
keep their existing behaviour. Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks
enforce the same shared cloud metadata and platform credential floor ahead of
**Allowed Private IP Ranges for Webhooks** at both URL validation and dial time
(covering literals, IPv4-mapped and NAT64/6to4/Teredo transition forms,
trailing-dot metadata hostnames, and resolved DNS answers), and Cloud Companion
off-site webhooks also refuse private, loopback, link-local, and special-use
internal ranges. External watchdog ping URLs, audit webhooks, and AI `fetch_url`
calls enforce that same unconditional cloud metadata floor ahead of
`PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS` (including
NAT64/6to4/Teredo/ISATAP transition forms). AI `fetch_url` resolves and checks
every IP before any TCP connect and dials only the checked IPs, and External
watchdog saves in hosted **Pulse Cloud** enforce tenant outbound policy
(returning HTTP `403` without saving when refused, while self-hosted LAN
watchdogs keep working). Organization backup imports (`POST /api/config/import`)
enforce that same tenant outbound policy on `deadMan.pingUrl`, refusing the
whole archive with HTTP `403` (`Backup not imported.`) before staging anything
when it points at a blocked address, while instance administrators and
self-hosted tenant imports with private addresses keep working. See
[Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches).

For agents crossing an untrusted network, use HTTPS and consider the
[split-port agent ingest](CONFIGURATION.md#split-port-agent-ingest-network-isolation)
mode so the agent control plane can be firewalled separately from the web UI
and management API. Note that split-port agent ingest currently routes
`/api/agent/ws` and `/api/agents/*` rather than `/api/agent/proxmox-proxy/ws`.

## Credentials, authentication, and data

- Complete the bootstrap-token flow and keep authentication enabled. Do not
  expose an unfinished first-run setup to an untrusted network.
- Pulse encrypts stored platform credentials with AES-256-GCM. Back up the
  encryption key with the data directory; without it, encrypted configuration
  cannot be recovered.
- Use a separate API token for each platform or trust boundary. Grant only the
  permissions Pulse needs, and rotate a token before revoking the credential
  currently used by a live connection or agent. For a commands-enabled agent
  (`agent:exec`), token-to-agent ownership is exclusive: if an older unexpired
  token remains bound to the same agent ID after a reinstall or rotation, the
  server refuses the new command-channel registration and logs the conflicting
  token IDs and names (`bound_by_token_ids`, `bound_by_token_names`, never raw
  token secrets). Revoke the superseded token in **Settings → Security → API
  Access** instead of reinstalling again so the running agent is admitted on
  its next reconnect.
- Do not put host SSH private keys in a Pulse Docker or LXC container. Pulse
  logs a security warning when it collects temperatures over SSH from a
  container but still uses the key; use API-only monitoring or a host-local
  agent instead.
- Restrict the Pulse data directory and backups as secrets. They contain
  encrypted credentials as well as sessions, API-token state, and the key
  material needed by the installation.
- Browser session writes require the `X-CSRF-Token` header (query parameters
  and form fields are not accepted), and Pulse issues CSRF cookies only for
  validated live sessions. Server-side CSRF tokens expire after 4 hours, browser
  `pulse_csrf` cookies are capped at 3 hours 55 minutes (or the session duration
  when shorter), and `GET /api/*` traffic for live sessions refreshes missing,
  invalid, or expired cookies and proactively rotates valid cookies with less
  than 30 minutes remaining (coalesced over a 30-second window).
  Proxy-authenticated, Basic-authenticated and proxy-attached API-token browser
  writes also enforce exact-origin checks (see
  [Proxy Authentication](PROXY_AUTH.md#-header-trust-boundary)).
- Failed-login lockout is enforced atomically across login, Basic
  authentication, password changes and configuration transfer. Admitted
  sessions and API tokens are rechecked as request bodies arrive, and
  quick-setup credential rotation invalidates prior administrator sessions.
- SSO provider changes and RBAC administration require full-access instance
  authority rather than narrowly scoped or tenant-bound tokens. In hosted
  multi-organization deployments, credential-less loopback trust is disabled.
- When the active runtime carries the `white_label` entitlement (Business,
  Enterprise, or entitled MSP workspaces), organization owners and admins can
  save or clear their own organization's custom application header and PDF
  report branding narrowly through `PUT /api/runtime/branding` (requiring
  organization-admin authority, `settings:write`, and a 256 KiB payload cap)
  without gaining instance-administrator access to
  `/api/system/settings/update`, SSO, or RBAC administration. `GET /api/runtime/branding`
  exposes only presentation branding (`enabled`, `displayName`, `logoDataUrl`)
  to authenticated `monitoring:read` callers.
- Licence and monitored-system ledger endpoints follow least-privilege token
  scopes: `GET /api/license/status` requires administrator authority and
  `settings:read`, while `GET /api/license/monitored-system-ledger`,
  `POST /api/license/monitored-system-ledger/explain`, and
  `POST /api/license/monitored-system-ledger/preview` require
  `monitoring:read`. `GET /api/license/entitlements` stays readable to
  authenticated callers for plan, capability, and limit checks, but omits
  `licensed_email`, `expires_at`, `days_remaining`, `in_grace_period`,
  `grace_period_end`, and `payment_failed` for API tokens without
  `settings:read`. `GET /api/license/commercial-posture` remains readable by
  authenticated callers so the global payment-failed banner works on kiosk
  sessions, exposing `payment_failed`, `payment_grace_end`, subscription state,
  and trial end without licensee email, licence expiry, or capabilities.

The canonical disclosure, reporting process, and hardening checklist are in
the [Security Policy](../SECURITY.md). Data and optional telemetry behavior are
covered in [Privacy](PRIVACY.md).

## Installation and update integrity

For a controlled production installation:

1. Record the current server version, edition and deployment configuration.
   Choose an exact target release rather than `latest`, and retain a consistent
   private backup of the actual data, matching keys and any external stores.
   See [update and rollback boundaries](DEPLOYMENT_MODELS.md#updates-by-model):
   replacing a binary or image does not reverse data migrations.
2. Obtain the correct server edition. **Public GitHub release archives and the
   public Docker image are Community builds**, even with an activation key.
   Paid Pro, Business, continuing Relay and legacy customers must use their private Pro
   image or archive from the [existing download route](INSTALL.md). Eligible
   activated Community installs on systemd or Proxmox VE LXC can switch in
   place from **Settings → System → Plans & Billing** (**Switch this install to
   Pulse Pro**), which verifies the signed broker download, SHA-256 checksum,
   self-test and rollback backup before restarting. Running preview builds
   (`-beta` or `-rc`) automatically resolve the preview (`rc`) broker channel
   during a Pro runtime switch even when the Update Channel setting stays on
   `stable`. Eligible Docker installs receive four-step digest-pinned commands
   under **Switch this container to Pulse Pro** that sign in to the Pulse Pro
   registry first and save `PULSE_IMAGE=<image>@sha256:...` in `.env` before
   pulling and recreating so a later plain `docker compose up -d` does not
   silently revert to Community (see [Switching from Community to the Pulse Pro Runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime)).
   Short-lived signed Pro download URLs are stripped to `scheme://host/path`
   (removing query credentials, fragments, and userinfo) in update errors,
   update status responses, update history, and server logs.
   Do not replace an installed paid runtime with a public build during an update.
3. For a Community server installation, download `install.sh` and
   `install.sh.sshsig` from the exact release. Verify the installer with the
   published Ed25519 installer key and the `pulse-install` namespace before
   running it with that same pinned version. Follow the edition-appropriate
   [installation instructions](INSTALL.md), not a substitute installer.
4. Install or upgrade agents with the per-host command shown by your own Pulse
   server under **Settings → Infrastructure → Install on a host**.

The agent update path requires a server-provided SHA-256 checksum. Release
builds with embedded trusted update keys also require a valid Ed25519 signature
before replacing the running binary, then validate the executable and run its
self-test before the atomic swap.

Piping any network-fetched shell script into a root shell grants that script
root at that moment. The signature-verified, version-pinned flow exists so you
can verify the installer before execution. See [Installation](INSTALL.md) and
[Agent Security](AGENT_SECURITY.md#supply-chain-boundary) for the commands and
the documented v5-to-v6 first-update limitation.

## Community, Pro, and Business boundaries

Current self-hosted plans do not sell monitoring capacity by node, VM,
container, or other child-resource volume. Community includes core self-hosted
monitoring and 90 days of metric history. Pro ($79/yr or $8.99/mo, 3 named
seats) adds Patrol investigation and governed fixes, RBAC, audit logging,
reporting, and centralized agent profiles. Business ($399/yr) includes all Pro
capabilities plus unlimited team seats, custom application header and PDF
report branding (`white_label`), and a next-business-day commercial support
target. SSO is included with Community and higher tiers. On Community installs,
workplace Settings tabs (**Data & Reports**, **Roles**, **Users**, **Audit
Log**, **Audit Webhooks**) remain visible in Settings as locked previews until
a qualifying Pro or Business licence is active on the Pro runtime.

**Relay is no longer sold. Pulse Mobile and Relay retire on 31 March 2027.**
Existing paired phones keep working until then; continuing Relay subscribers
receive Pro features at their current price for as long as their subscription
continues, including after the app retires. Relay connects the app, **not the
web UI**. Use your own VPN or tunnel for remote web access. For alerts on your
phone afterwards, add an ntfy, Gotify or Pushover destination under **Alerts**
and open Pulse in your phone's browser. See [Relay / Pulse Mobile](RELAY.md)
for existing pairing and security details; do not plan a new deployment around
the retiring app.

**Pulse Cloud and MSP plans** are separate commercial paths for managed or
multi-client operations: **Cloud** runs hosted Pro-level workspaces, and
**MSP** (Solo 3, Starter 5, Growth 15, or Scale 40 client workspaces) is
available either self-hosted with a signed MSP license or managed via **Pulse
Cloud hosted MSP**. Both MSP options include `white_label` per-workspace
branding (editable by organization owners through `PUT /api/runtime/branding`),
and hosted control-plane isolation and portal access are documented separately
in [Pulse Cloud](CLOUD.md) and [MSP Management](MSP.md).

That means an estate with 50 Proxmox hosts does not need Pro merely to add the
fiftieth host. Review the current [Plans and Entitlements](PULSE_PRO.md) for the
runtime-aligned feature boundary.

## What the scale evidence proves

Pulse has repeatable automated performance coverage for a simulated 500-node
Proxmox estate. The API load suite builds 500 nodes plus 2,500 VMs (3,000
resources) and exercises concurrent resource, metrics-history, dashboard, and
mixed-endpoint workloads. The metrics-store suite separately exercises 500
nodes, 2,000 metric series, concurrent dashboard readers, continuous writes,
rollups, retention, and query-latency budgets.

Those tests are regression evidence, not a blanket certification of every
500-node topology. Real capacity also depends on guest count, polling interval,
history retention, storage latency, enabled integrations, alert rules, and the
resources assigned to Pulse. A 50-host operator should still stage the rollout
and measure their own workload.

## Production rollout checklist

- [ ] Put Pulse on a dedicated VM, container, Kubernetes deployment, or host
  with durable storage and tested backups.
- [ ] Pin and verify the server release before installation.
- [ ] Preserve the server edition, matching keys and deployment configuration
  when updating; a public Community build does not supply the private Pro runtime.
- [ ] Enable HTTPS and restrict web/API access at the firewall or reverse
  proxy.
- [ ] Start with a dedicated Proxmox API token and no host agents.
- [ ] Leave discovery disabled, or constrain it to an explicit subnet
  allowlist for a temporary discovery run.
- [ ] Confirm inventory, storage, backup, replication, and alert behavior on
  one cluster before adding the rest.
- [ ] Add host agents only for needed local telemetry. Compare the
  [agent profiles](#choose-a-linux-agent-profile), including Docker socket
  authority and reduced telemetry, before choosing root or sudo grants. Keep
  commands disabled unless there is a reviewed operational need.
- [ ] Check existing inventory and provider identity before adding another
  cluster; matching node names or VMIDs do not establish the same resource.
  See [multiple installations](CONFIGURATION.md#multiple-proxmox-installations).
- [ ] Exercise disruptive failure, upgrade and restore scenarios only on an
  isolated non-production fixture with independent monitoring and a recovery
  path. Do not induce node loss, a failed backup, a full disk or an alert storm
  on live workloads as a rollout check. Normal Test notification success does
  not establish ordinary, grouped or resolved alert delivery.
- [ ] For affected freeze-enabled Proxmox backups, follow the backup safety
  precaution above. Keep monitoring paused until independent checks confirm
  thaw, fresh successful writes to every covered filesystem and workload
  liveness; restore only services and timers active before the pause. Arrange
  independent outage coverage while Pulse monitoring and alerts are unavailable.
- [ ] Observe CPU, memory, database size, write rate, and dashboard latency
  during normal staged operation. Keep measurement windows and resource limits
  comparable; database size is not a write rate. Do not prune history or change
  polling to hide a fault; use [performance guidance](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth).
- [ ] Before widening a memory-limited Proxmox LXC rollout, compare ordinary
  polling before and after the update at the same LXC limit and workload.
  Use equal windows at comparable uptime with the same swap allowance.
  Compare peak **container memory**
  in each window with the limit. Keep Pulse's process RSS separate. Check for
  new kernel memory kills, unexpected Pulse restarts and gaps in fresh readings
  for the same guests and backup datastores. An open dashboard does not prove
  that polling continued. A lifetime peak from before the window does not
  measure it. [Check which readings establish a peak](#compare-lxc-memory-peaks).
  Treat missing evidence as unverified. If Pulse stops, use the
  [memory-stop checks](TROUBLESHOOTING.md#after-a-memory-cgroup-kill) instead.
  Do not change the limit, restart again or induce a kill just to collect proof.
- [ ] Record the Pulse version, enabled integrations, privileges, exposed
  ports, backup location, and rollback procedure in the site's runbook.

Pulse is intended to be the operational monitoring layer for the platforms it
supports. It is not a SIEM, a general log-ingestion platform, or a substitute
for an organization's incident escalation and change-control process.

### Compare LXC memory peaks

On cgroup v2, compare `memory.peak` at the start and end of each window
if you already have those readings from the same container cgroup. If it
rose, the new peak occurred in that window. If it stayed at an earlier
high-water mark, you only have an upper bound, not the peak for that window.
Periodic `memory.current` samples can show a change in steady usage, but
they can miss short spikes.

`memory.peak` does not count swapped-out pages. If swap is enabled and you
already have `memory.swap.current` readings for the same container cgroup,
compare them at similar points during busy polls. A lower memory peak with
more swap use is not enough to widen the rollout. Keep swap samples separate
from memory peaks. Do not change swap or add load just to compare.

**Check for pressure even if nothing was killed.** If you already have
`memory.events` for the container, compare how much `high` and `max` increased
in each window, not the totals since startup. `high` counts throttling and
direct reclaim after crossing the `memory.high` threshold. `max` counts
attempts to exceed `memory.max`, even when reclaim avoids a kill.

Use the same limits for both windows and the same cgroup instance for the
start and end of each window. If either counter starts rising, or rises
more in the new window, keep the rollout staged even if `oom_kill` did
not increase. These counters cover the whole group, not just Pulse. If
the readings aren't comparable, pressure is unknown.

If the cgroup was recreated, its peak and `oom_kill` counter start over.
Keep those observations separate and check the existing Proxmox kernel and
Pulse service logs for a kill or restart. Do not reset counters to make
the comparison.

Use windows that include your ordinary busy polls and dashboard use. A quiet
spell does not show that an intermittent stop has gone away. Keep the rollout
staged if you cannot verify the peaks or that collection stayed fresh.

## Independent review

Pulse does not currently claim an independent security certification. The
[Security Review Scope](SECURITY_REVIEW.md) maps the main trust
boundaries to source files, tests, reproducible baseline commands, and the
private disclosure channel so external reviewers can evaluate concrete
behavior rather than marketing claims.
