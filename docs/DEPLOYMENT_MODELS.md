# Deployment Models

Pulse supports multiple deployment models. This page clarifies what differs between them and where “truth” lives (paths, updates, and operational constraints).

## Summary

| Model | Recommended for | Default data/config path | Updates |
| --- | --- | --- | --- |
| Proxmox VE LXC (installer) | Proxmox-first deployments | `/etc/pulse` | In-app updates supported |
| systemd (bare metal / VM) | Traditional Linux hosts | `/etc/pulse` | In-app updates supported |
| Docker | Quick evaluation and container stacks | `/data` (bind mount / volume) | [Pull + recreate](#docker) |
| Kubernetes (Helm) | Cluster operators | `/data` (PVC) | Helm upgrade |
| Provider-hosted MSP | Managed service providers (self-serve 60-day evaluation and paid plans) | Provider control plane data plus one tenant data directory per client runtime | Provider control plane rollout plus per-client runtime rollout |
| Pulse Cloud hosted MSP | Managed service providers wanting Pulse-managed hosting (14-day free trial) | Managed at `cloud.pulserelay.pro` (isolated container per client workspace) | Managed by Pulse Cloud |

## Common Ports

- UI/API: `7655/tcp`
- Optional split-port agent ingest: `PULSE_AGENT_INGEST_PORT` (for example `7656/tcp`, see [Split-Port Agent Ingest](CONFIGURATION.md#split-port-agent-ingest-network-isolation))
- Prometheus metrics: `9091/tcp` (`/metrics` on a separate listener, bound to `127.0.0.1` by default)

Docker and Kubernetes do not publish `9091` unless you explicitly expose it.

## Where Configuration Lives

Pulse uses a split config model:

- **Local auth and secrets**: `.env` (written by first-time setup or set through environment overrides, not shown in the UI)
- **Encryption key**: `.encryption.key` (required to decrypt `.enc` files)
- **Audit signing key**: `audit/.audit-signing.key` (default store, encrypted; preserve with its matching encryption key and history)
- **System settings**: `system.json` (editable in the UI unless locked by env)
- **Nodes and credentials**: `nodes.enc` (encrypted)
- **TrueNAS connections**: `truenas.enc` (encrypted)
- **VMware vSphere connections**: `vmware.enc` (encrypted)
- **Availability check targets**: `availability_targets.enc` (encrypted)
- **Alert configuration and overrides**: `alerts.json`
- **Alert intent policies**: `alert_intent_policies.json`
- **Notification config**: `email.enc`, `webhooks.enc`, `apprise.enc` (encrypted)
- **External watchdog (dead-man switch)**: `deadman.enc` (encrypted)
- **Report schedules**: `report_schedules.json`
- **OIDC config**: `oidc.enc` (encrypted)
- **SSO config**: `sso.enc` (encrypted)
- **API tokens**: `api_tokens.json`
- **AI config**: `ai.enc` (encrypted)
- **AI patrol data**: `ai_findings.json`, `ai_patrol_runs.json`, `ai_usage_history.json`
- **AI chat sessions**: `ai_chat_sessions.json` (legacy UI sync)
- **AI baseline data**: `baselines.json`
- **AI correlation data**: `ai_correlations.json`
- **AI pattern data**: `ai_patterns.json`
- **AI remediation data**: `ai_remediations.json`
- **AI incident tracking**: `ai_incidents.json`
- **Audit log database**: `audit/audit.db` (default store; persistent capture on all plans, licensed query/export)
- **Relay/Pro/Business/legacy Pro+/Cloud license**: `license.enc` (encrypted)
- **Host metadata**: `host_metadata.json`
- **Docker metadata**: `docker_metadata.json`
- **Guest metadata**: `guest_metadata.json`
- **Agent profiles**: `agent_profiles.json`
- **Agent profile assignments**: `agent_profile_assignments.json`
- **Agent profile versions**: `profile-versions.json`
- **Agent profile deployments**: `profile-deployments.json`
- **Agent profile changelog**: `profile-changelog.json`
- **Sessions**: `sessions.json` (persistent sessions, sensitive)
- **Recovery tokens**: `recovery_tokens.json`
- **Update history**: `update-history.jsonl`
- **Pulse Pro unattended auto-update state**: `pro-auto-update-state.json` (overnight `in_app` updater slot, last attempt, and failed-version suppression under `PULSE_DATA_DIR`)
- **Metrics history**: `metrics.db` (SQLite)
- **Alert event history**: `alerts/events.db` (SQLite, sensitive)
- **Notification queue and recent deliveries**: `notification_queue.db` (SQLite, sensitive)
- **Resource inventory and change history**: `resources/unified_resources.db` (SQLite, sensitive)
- **Backup and snapshot history**: `recovery/recovery.db` (SQLite, sensitive)
- **Organization metadata**: `org.json` (Enterprise/internal multi-org)
- **Relay config**: `relay.enc` (encrypted, existing paired Pulse Mobile devices until retirement on 31 March 2027)
- **RBAC roles and assignments**: `rbac/rbac.db` (Pro/Business/legacy Pro+/Cloud)

Default path mapping:

- systemd/LXC: `/etc/pulse/*`
- Docker/Helm: `/data/*`

These are defaults, not a backup inventory. Check the active deployment's
`PULSE_DATA_DIR`, mounts and any external stores before copying or restoring
files. Metrics can use a separate `PULSE_METRICS_DB_PATH`; see
[Metrics storage](METRICS_HISTORY.md#storage-location).

The audit paths above are the default store, not a licence-dependent guarantee
that storage initialised successfully. Runtime-specific storage can differ;
see [Audit storage and safe recovery](AUDIT_LOGGING.md#storage) before restoring
history or keys. Do not replace keys in a live instance to clear a verification
failure.

Enterprise/internal multi-org layout:
- Default org uses the root data dir for backward compatibility.
- Non-default orgs use `orgs/<org-id>/` inside the data dir, for example `/etc/pulse/orgs/<org-id>/`.
- Migration may create `orgs/default/` there and symlinks in the root data dir.

Provider-hosted MSP layout:
- The MSP runs a Stripe-free provider control plane.
- A signed MSP license is the activation source and sets the provider plan plus client workspace cap.
- Each client workspace runs as its own isolated Pulse runtime/container with its own data, metrics, alerts, webhooks, report settings, users, and audit history.
- Pulse Account is the provider control plane for creating client workspaces and handing operators into the correct tenant-local Pulse runtime.
- Ordinary self-hosted Pulse deployments do not use this model unless the operator deliberately enters the MSP path.

## Updates by Model

Before changing the server binary or image, record its running version and
edition, keep the saved deployment configuration, and take a consistent private
backup of the actual data and external stores. Preserve encrypted files with
their matching `.encryption.key` and audit signing key. Use a stopped, consistent
filesystem/volume backup or supported backup tooling; copying a live `.db` file
alone can omit SQLite sidecar files. Do not post configuration files, environment
dumps or Helm secret values in an issue.

An update snapshot is not necessarily a complete data backup, and reverting a
binary or image does not undo data migrations. Check
[rollback and backup scope](AUTO_UPDATE.md#rollback) before updating or reverting;
keep the previous binary/image and matching data backup until recovery is checked.

### systemd and Proxmox LXC

For a planned rollout on a memory-limited LXC, save a baseline on the current
version **before** starting the update:

- Note the Pulse version and uptime, the LXC memory limit and swap allowance,
  and the start and end of a window that includes your usual busy polls.
- Keep the container's peak memory for that window and any recorded swap use,
  pressure counters, kernel kills or unexpected restarts. Keep Pulse's process
  RSS separate. A peak from before the window is not a measurement of it.
- Save a recent guest History timestamp and, if you monitor backups, the
  archive count and date at an existing backup location. Check the same guests
  and backup location after the update.

Compare windows of the same length at similar uptime and at the same limit,
swap allowance and workload. Without that comparison, leave memory headroom
unverified. Fresh readings still matter, but they are not enough to widen the
rollout. Do not change limits, reset counters or start another backup to fill
in missing evidence.

Use **Settings → System → Updates**. Follow
[server update guidance](AUTO_UPDATE.md) for the deployment's update controls and
Update History. Pulse attempts snapshot and rollback operations; a recorded
backup path alone does not establish that all active data was copied or that
recovery succeeded.

On a memory-constrained Proxmox LXC (for example, 1 GiB RAM), check
`df -hT / /tmp /etc/pulse` before starting an in-app update.

If `GET /api/updates/plan` cannot be loaded, the update banner shows **Update
check incomplete** and **Could not load update instructions or upgrade checks**
with an inline **Retry** button so you can re-fetch readiness checks without
reloading the page.

Before an in-app update starts, the confirmation window
notes that hosts with about 1 GiB of memory can stall because Pulse keeps
running while it is extracted, and if no progress is reported for two minutes
the progress window shows **No progress reported for a while** with the last
reported step, percentage, and local time alongside a live elapsed age,
**Reload to check** (reloading the page does not stop the update), and a link
to the
[low-memory update steps](AUTO_UPDATE.md#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host)
when extraction stalls.

Closing the progress modal while an update is still
running hides the window without stopping the server-side update, and when an
update fails, **Reload Page** and **Close** stay available, with **View History** for
administrators who can open update settings
([details](AUTO_UPDATE.md#progress-tracking)).

The in-app updater stages and
unpacks the archive on disk rather than in a `/tmp` that is a `tmpfs` backed by
host RAM, unless no disk location has room. An update started from an earlier
Pulse version can still pick that `/tmp` and unpack the archive into container
RAM alongside the running Pulse process.

If an update stalls after checksum verification or shows an `In progress` row in
Update History while stalled, that row does not prove an updater is still
running, and once Pulse starts again the interrupted attempt is listed as
`Failed` because Pulse stopped before it finished. Do not retry from the UI:
check `systemctl is-active pulse` and follow
[low-memory LXC extraction-stall recovery](AUTO_UPDATE.md#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host)
to stop Pulse first (`sudo systemctl stop pulse`) and run a signed manual update
on disk.

For LXC, Pulse's service and data are inside the container, not on the Proxmox
host. Keep the failed state and check the running version and service health
before retrying a failed update.

### Docker

Follow [Docker server updates](DOCKER.md#-updates) from the original Compose
project or saved container deployment. Before recreating the container, check
**Settings → System → Updates** for a `container-data-persistence` warning and
confirm `PULSE_DATA_DIR` (default `/data`) is on a mounted volume or bind mount.
Persist the exact target in its `image:` line, or in `PULSE_IMAGE` when that
line uses the variable, because pulling a different tag alone does not change
the configured image. Paid Pro and Business installs must keep their private image,
not replace it with the Community image. When an update is available for a
Pulse Pro container, the expanded update banner (**Pulse Pro update**) and
**Settings → System → Updates** provide copyable digest-pinned pull and restart
commands for the Docker host (preserved across page reloads), alongside
**Open Private Release Access →**.

Pull and recreate only the Pulse service, stopping if the pull fails. Preserve
its data volume, ports and settings, and check the running image and server
version afterwards. This updates the Pulse server, not its agents or the
containers it monitors; there is no need to restart unrelated Compose services.

### Kubernetes (Helm)

Use the existing Helm release and namespace, the chosen chart version and your
saved deployment values. Review changes to persistence, Secret references and
image edition before rollout; keep the current PVC, keys and settings. Do not
let a default Community image replace a paid Pro or Business runtime.

Review [Kubernetes deployment settings](KUBERNETES.md) and follow the
[Helm upgrade and recovery steps](KUBERNETES.md#upgrade-and-recover-an-existing-helm-release).
Save a revision with the current image and `Recreate` before changing the
image. A Helm rollback restores the saved deployment strategy and does not
guarantee restoration of Pulse data changed by a newer binary.

### Provider-hosted MSP

Provider-hosted MSP is not the same as enabling shared-process organizations in a normal Pulse install. The provider-hosted path runs a control plane that creates an isolated Pulse runtime for each client workspace. Alerts, webhook destinations, branded report settings, users, audit history, and metrics stay inside the client runtime. Duplicate hostnames across clients do not collide because they never share the same runtime namespace.

The deployable model is backed by a signed MSP licence (Solo 3, Starter 5, Growth 15, or Scale 40 client workspaces). The 60-day, two-workspace evaluation and paid provider-hosted plans are self-serve through the provider bundle and **Plan** in the provider portal. MSPs who prefer not to self-host the control plane can also run **Pulse Cloud hosted MSP** with a 14-day free trial at [cloud.pulserelay.pro/cloud/msp/signup](https://cloud.pulserelay.pro/cloud/msp/signup) using the same isolated container-per-client architecture and Solo/Starter/Growth/Scale workspace limits. Scale, at 40 client workspaces, is the largest MSP plan today, with no larger MSP plan today. See [MSP.md](MSP.md) for hosted and provider-hosted setup, portal sign-in, and licensing.

In **Pulse Cloud hosted MSP**, tenant workspaces enforce a strict outbound network boundary: outbound requests to private, loopback, link-local, shared/special-use internal ranges (`100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`), and cloud metadata/credential endpoints are refused so client runtimes cannot reach hosting-provider internals, and `PULSE_SSO_TRUSTED_ORIGINS` is ignored. Self-hosted Pulse deployments may still reach local infrastructure where configured and can opt in exact `https://` same-host SSO origins over loopback or link-local gateways with `PULSE_SSO_TRUSTED_ORIGINS`, while continuing to refuse every cloud metadata and credential endpoint ahead of all outbound allow options. Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce that same shared cloud metadata floor ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time, and Cloud Companion off-site webhooks also refuse private, loopback, link-local, and shared/special-use internal ranges. External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`) apply tenant outbound policy for non-instance organization administrators (returning HTTP `403` without saving for private or special-use targets on Pulse Cloud, while self-hosted LAN watchdogs and instance administrators keep working) and refuse cloud metadata, credential, and same-host targets (including IPv6 transition forms) at both save and dial time on every deployment. Organization backup imports (`POST /api/config/import`) hold `deadMan.pingUrl` to that same tenant outbound policy and refuse the entire archive with HTTP `403` (`Backup not imported.`) before staging anything when it targets a blocked address, while AI `fetch_url` enforces the unconditional cloud metadata floor ahead of `PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS` with pre-connect pinned-IP dialing. In `/portal`, active client workspaces whose `last_health_check` is older than 5 minutes are flagged `Stale · <age>` and moved into **Review** / **clients to review** rather than showing false-green `Healthy`, alongside reporting-agent recency (`last_agent_seen_at`).
