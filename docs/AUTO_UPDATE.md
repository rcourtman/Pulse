# Pulse Server Automatic Updates

Pulse supports one-click server updates for supported deployment types. This
document describes the Pulse server runtime, not installed Pulse Agents.

See [Releases and update channels](RELEASE_PROCESS.md) for Stable and Preview
expectations, beta and RC testing stages, and the checks required before a release
becomes stable.

Eligible agents update asynchronously through their own update client. A
server update changes their target version but does not prove fleet convergence.
For PVE, legacy, disabled, or failed agent updates, use **Agent Doctor** at
`/settings/infrastructure/agent-doctor` or the installer in **Settings → Infrastructure → Install on a host**. See
[Unified Agent](UNIFIED_AGENT.md#auto-update).

## Supported Deployment Types

| Deployment | Auto-Update | Method |
|------------|-------------|--------|
| **ProxmoxVE LXC** | ✅ Yes | In-app update button |
| **Systemd Service** | ✅ Yes | In-app update button |
| **Docker** | ❌ Manual | Pull new image |
| **Source Build** | ❌ Manual | Build, then install through the existing deployment procedure |

## Using One-Click Updates

### When an Update is Available

1. Navigate to **Settings → System → Updates** (or use the global update banner at the top of the page)
2. If an update is available and no readiness check is blocked, you'll see an **"Install Update"** button in Settings (or **"Apply Update"** in the banner)
3. Click the button to open the **Confirm Update** dialog
4. Review the update details:
   - Current version → New version
   - Major-version or pre-release warning, when the update carries one
   - **Upgrade checks** (`Blocked`, `Warning`, and `Pass`), when readiness data is loaded
   - Estimated time and prerequisites, when listed
   - Low-memory host notice, when Pulse can apply the update itself: warns that on a host or LXC with about 1 GiB of memory the update can stall because Pulse keeps running while it is extracted, and links directly to the [low-memory update steps](#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host)
   - Root-access notice, when the update requires root
   - Automatic backup notice, when rollback is supported
5. Acknowledge the temporary unavailability notice and click **"Start Update"** to begin. When any readiness check is blocked, acknowledgement is disabled and the button shows **"Install blocked"** until the blocked check is resolved.

### Upgrade checks

When an update is available, **Settings → System → Updates**, the global update
banner, and the **Confirm Update** dialog load upgrade readiness checks from
`GET /api/updates/plan` (`ready`, `attention`, or `blocked`):

- **Server update path** (`server-update-path`): whether automatic install and
  rollback support are available or manual steps are required.
- **Agent continuity** (`agent-continuity`): whether registered Pulse agents
  have recent heartbeats and reported versions before the server restarts.
- **Agent migration security** (`agent-migration-security`): warns when legacy
  v5 agents remain connected so you can keep first-hop updates on HTTPS or a
  trusted local network, or reinstall through the signed v6 installer.
- **Agent token scopes** (`agent-token-scopes`): warns on expired or expiring
  `agent:report` tokens and blocks the update when registered agents have no
  valid `agent:report` token loaded.
- **Container data persistence** (`container-data-persistence`): appears on
  Docker installs when Pulse's runtime data directory (`/data` or
  `PULSE_DATA_DIR`) is on the container's writable layer or a memory mount
  such as `tmpfs`. Pulse blocks the update plan and shows how to move
  and verify your data before you replace the container.

In the collapsed update banner, a blocked readiness check replaces **Apply
Update** with an **Update blocked** badge and a **Review checks** button.
Non-blocking warnings show an upgrade-warning button (`1 upgrade warning`,
`N upgrade warnings`, or `Upgrade checks need review`) that expands the banner.
Both the expanded banner and the **Confirm Update** dialog show the **Upgrade
checks** panel ordered **Blocked**, **Warning**, then **Pass** with each
check's summary and remediation details. When any check is blocked, the
expanded banner disables **Apply Update Automatically** as **Install blocked**,
and **Confirm Update** disables the acknowledgement checkbox and **Start
Update** as **Install blocked**.

If `GET /api/updates/plan` cannot be loaded, the collapsed banner shows an
**Update check incomplete** badge with an inline **Retry** button, and the
expanded banner shows a **Could not load update instructions or upgrade checks**
alert with **Retry** so you can re-fetch the readiness plan without reloading
the page.

The global update banner and `GET /api/updates/plan` checks are shown only to
sessions that can read instance system settings (instance administrators or
scoped API tokens with `settings:read` on self-hosted installs): non-admin
users, organization-only managers, and hosted Pulse Cloud sessions do not see a
cached update banner from `localStorage`. In-app **Apply Update** / **Apply
Update Automatically** controls require a writable instance-administrator
session (or API token) with `settings:write`. Read-only sessions and sessions
without `settings:write` still see the available version and readiness checks
in the expanded banner with a notice explaining that applying updates is
unavailable in read-only mode or requires `settings:write`.

Resolve any **blocked** checks before installing an update. Review **warning**
checks before proceeding, even though they do not disable installation.

### Update Process

1. **Prepare space**: Before staging, Pulse removes stale `pulse-update-*` temporary directories older than one hour and prunes retained `backup-*` snapshots down to the three most recent, clearing pruned paths from `update-history.jsonl`. What an update left when Pulse was stopped part way is removed as soon as Pulse starts again. It picks the staging root (`PULSE_DATA_DIR`, `/tmp`, or the working directory) with the most free space (at least 128 MiB free), preferring disk over a RAM-backed `tmpfs` or `ramfs` such as a Proxmox LXC's `/tmp` whatever free space it reports, and uses RAM-backed storage only when no disk location has room and enough memory is available to leave 256 MiB for Pulse. It rejects target versions at or below the running version. Use **Update History** rollback rather than an in-app update to return to an earlier version.
2. **Download**: The new version is downloaded (up to 512 MiB), retrying transient network errors, retryable HTTP responses, a connection that sends nothing for a minute, and mid-stream disconnects or truncated transfers up to three attempts with partial-file cleanup between attempts. Its SSHSIG signature and SHA-256 checksum are verified before extraction.
3. **Extract and validate**: If the download directory lacks enough free space (`extracted size + 32 MiB`), Pulse falls back to an alternate temporary root with enough headroom. Immediately after extraction, Pulse deletes the downloaded archive to preserve free space for backup creation on small disks and LXCs, then executes the new binary with `--version` to prove it runs on this host and reports the expected version before anything is touched.
4. **Backup**: Current installation is backed up (requiring estimated backup size plus 32 MiB free, preferring `PULSE_DATA_DIR` before `/tmp`).
5. **Apply**: Each file is written completely beside the installed one and then swapped in, with the Pulse server itself last. If Pulse is stopped or the disk fills up during this step, the previous version stays installed and the update can be started again.
6. **Restart**: Service restarts automatically.
7. **Verify**: Pulse checks that the updated server responds. That does not
   check that monitoring has resumed. [Check for fresh readings](#check-that-monitoring-resumed)
   after the restart.

### Progress Tracking

A real-time progress modal shows:
- Current step
- Download progress
- Any warnings or errors
- A **No progress reported for a while** warning after two minutes without a new step or percentage, showing the last reported step, percentage, and local time it last changed alongside a live elapsed age (measured on local elapsed time matching that recorded movement timestamp so workstation clock skew neither inflates a short stall nor hides a real one), with a **Reload to check** button (reloading the page does not stop the update) and, when stuck on extraction, a link to the [low-memory update steps](#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host)
- Closing the modal while an update is still running hides the progress window without stopping the server-side update
- When an update fails, **Reload Page** (reloading checks which version is running rather than starting another update) and **Close** stay available. **View History** appears beside them when your session can open the system update settings, which needs instance-administrator access with `settings:read` (`systemSettingsRead`) outside a read-only session. Other sessions see the result without that link
- Automatic page reload when the update completes

### Check that monitoring resumed

Check the same resources you relied on before the update. Allow for the next
scheduled poll or agent report, including normal retry delays.

- **Polled systems:** Check [History](METRICS_HISTORY.md#read-a-history-panel)
  for a sample dated after Pulse restarted. Check a resource from each connection
  you rely on. A fresh Proxmox guest reading does not show that PBS was polled.
  If the chart shows native provider history, check the live reading separately.
  Watch for explicit **Collection error** or **Poll failed** banners and badges
  separately from quiet **Stale** or **Stale data** notices: a collection failure points
  to credentials, reachability, or a provider error rather than a poll still
  waiting to run.
- **Agents:** Open the host in **Machines**. Check that **Last seen** advances
  and that the agent reading you need has a new sample. A new check-in alone
  does not prove that reading arrived. Server updates do not update the agent.
- **Alerts:** In **Alerts → Overview**, look for the live summary on an open
  threshold alert to change after restart, for example to **now, recovering**.
  **Last reading:** marks a stale value. A saved alert message, an unchanged
  summary or an empty list does not confirm a new evaluation. If a notification
  was due, [check delivery separately](ALERTING.md#choose-where-notifications-go).
  Don't trigger an alert or send a Test just to check the update.

#### If an agent or container looks wrong

- **An agent looks stale but you know it is reporting.** Your own computer's clock
  is not the cause. Ages in **Machines**, **Settings → Infrastructure → Connections**,
  **Agent Doctor** and live WebSocket auto-registration notifications are
  anchored to live server wall time from non-cached HTTP `Date` headers and
  WebSocket `pong` heartbeats, so a skewed workstation clock does not change them.
- **Commands or re-registration fail after you reinstalled an agent.** An older
  bound token may still own the host. The server warning names the conflicting
  tokens (`bound_by_token_ids` and `bound_by_token_names`). Revoke the old one in
  **Settings → Security → API Access** instead of reinstalling again. See
  [Commands enabled, but remote control is blocked](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked).
- **A Docker host stops updating.** On Docker hosts with a current agent, image-update
  registry lookups share a two-minute per-cycle budget (at most 60 seconds per
  lookup). An incomplete cycle fails rather than sending a partial container list,
  so a slow registry does not make containers disappear.
- **The pending APT package count is missing.** This means unknown, not zero. After
  an upgrade from an older Linux agent, these checks are off until you opt in on
  each machine (`PULSE_ENABLE_APT_UPDATE_CHECKS=true`). Open **Settings →
  Infrastructure → Package update checks (APT)** for each agent's status and the
  steps to turn checks on or off.
- **A Windows agent did not update.** The agent stages the new version as
  `pulse-agent-*.exe` and retries brief access or file-in-use errors. A persistent
  refusal leaves the old agent running. See
  [Auto-update](UNIFIED_AGENT.md#auto-update).

#### If alerts look wrong

- **An alert is about Pulse itself.** These labels name the part to check, and each
  alert links to the next step:

  | Alert label | Link to follow |
  |---|---|
  | **Monitoring stalled** | **Check monitoring progress** |
  | **Notification Delivery** | **Review delivery activity** |
  | **Watchdog Delivery** | **Open external watchdog** |
  | **Monitoring Interruption**, **Watchdog State** | **Open external watchdog** or **check monitoring recovery steps** |
  | **Backup Evaluation** | **Open Proxmox Backups** |
  | **Metrics Persistence** | **Check metrics storage health** |

  An **Availability Check** alert is about a target you monitor, not Pulse.
- **A resource you expect to alert stays quiet.** Check that it is not in
  **Alerts muted**, **Expected offline**, or **Retired** mode. Use **Resume
  monitoring** / **Resume normal monitoring** in Backups or Alerts to undo that.
  An active `resource_and_descendants` maintenance window also keeps suppressing
  alerts across the restart.
- **An alert closed but is not marked resolved.** In **Alerts → History**, **moved
  to agent**, **runtime muted** and **closed** mean the alert ended without a
  recovery.
- **Operator overrides do not load.** Pulse pauses edits and shows **Retry
  overrides** instead of empty defaults. Use that first. **Clear all overrides**
  removes the saved ones, after a confirmation.
- **A notification did not arrive.** Look in **Alerts → Notifications**
  (`/alerts/notifications`). **Not retried** marks a failure that Pulse will not
  attempt again. Emails held back by Pulse's local email per-minute rate limit are
  retried after the one-minute window resets.
- **A webhook to an internal address is refused.** Pulse applies its cloud metadata
  and credential endpoint floor ahead of any private-CIDR allowlist, so
  **Settings → System → Network → Webhook Security → Allowed Private IP Ranges for
  Webhooks** cannot open those endpoints. See [Webhooks](WEBHOOKS.md).

#### On a memory-limited Proxmox LXC

Check that the same guests and
any backup datastores you already monitor report again. Before widening the
rollout, [compare memory and polling at the same limit and workload](PRODUCTION_SECURITY.md#production-rollout-checklist).
If Pulse stops, use the [memory-stop checks](TROUBLESHOOTING.md#after-a-memory-cgroup-kill).
Do not restart again or raise the limit just to check the update.

## Switching from Community to the Pulse Pro Runtime

Activating a paid licence on the public Community build unlocks only the licence-gated features compiled into that build. Private runtime capabilities (`ai_alerts`, `ai_autofix`, `kubernetes_ai`, `agent_profiles`, `rbac`, and `audit_logging`, covering Pro Patrol modes, alert analysis, Kubernetes AI, centralized agent profiles, RBAC, and Audit Log/Webhooks, along with Pro reporting extensions) require the separately compiled Pulse Pro runtime and report `paid_runtime_required` in `GET /api/license/runtime-capabilities` until you switch.

Open **Settings → System → Plans & Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab) to check whether this installation can switch through the license server download broker (`GET /api/updates/pro-runtime`, requires admin `settings:read`):

- **Systemd and Proxmox VE LXC (in place):** When eligible, the **Switch this install to Pulse Pro** card offers **Switch to Pulse Pro** (`POST /api/updates/pro-runtime/apply`, requires admin `settings:write`). It runs the same readiness gate, signed broker download, SHA-256 and signature verification, pre-install self-test, rollback backup, and service restart as an in-app update, keeping your monitoring data and configuration intact and recording `Switch to Pulse Pro` in **Update History**. Switching to the Pro build of your current version is allowed.
- **Docker:** Containers are not replaced in place. When eligible, the **Switch this container to Pulse Pro** card provides the broker's digest-pinned private image commands in four steps on your Docker host in your compose directory: (1) sign in to the Pulse Pro registry first (entering your activation key at Docker's hidden Password prompt, because a Community container has not signed in yet and the pull is refused until you do), (2) save the pinned `PULSE_IMAGE=<image>@sha256:...` line in the `.env` file beside your compose file (or update any hardcoded `image:` line) so a later plain `docker compose up -d` does not put the container back on the Community image, (3) pull the digest-pinned Pulse Pro image, and (4) recreate the container with the same mounted data volume.
- **Preview builds:** A Community install already running a preview build (`rc` or beta) automatically checks and switches through the preview (`rc`) broker channel even while **Update Channel** stays on its `stable` default, so it can switch to its matching Pulse Pro preview build instead of being refused as `older_release`. An explicitly requested channel still takes precedence, and stable installs remain on the `stable` channel.
- **When a switch is not offered:** The check returns a typed `reason` instead of starting an unsafe install: `already_pro`, `not_activated`, `not_eligible`, `source_build`, `unsupported_deployment`, `older_release` (refuses a silent downgrade when the published Pro runtime is older than your current Community install), `prerelease_only` (stable channel will not switch to a preview Pro build), or `unavailable` (download broker unreachable). Do not buy a second licence or clear data to clear a refusal.

After switching, confirm the running edition and [check that monitoring resumed](#check-that-monitoring-resumed).

## Configuration

### Update Preferences

In **Settings → System → Updates**:

| Setting | Description |
|---------|-------------|
| **Update Channel** | Stable (recommended for production) or Preview (`rc`, opt-in alpha/beta/release-candidate builds and newer stable releases) |
| **Automatic Updates** | Allow unattended overnight updates on supported systemd and Proxmox VE host installations |

Unattended updates use one of two host mechanisms, detected automatically and reported by `GET /api/system/settings` under `autoUpdateCapability`:

- **Community systemd / Proxmox VE hosts (`mechanism: "systemd_timer"`):** uses the installed systemd timer (`pulse-update.timer`, daily at `02:00` plus up to 4 hours of random delay) and host helper `/usr/local/bin/pulse-auto-update.sh` (or `<service>-auto-update.sh`). Saving the UI preference does not provision or start a missing timer. Check the existing deployment rather than editing `system.json` or creating another update service to make the preference take effect. Current helpers declare `PULSE_AUTO_UPDATE_CHANNELS="stable rc"` and support both **Stable** and opt-in **Preview** (`rc`) runs. Older helpers report `previewReason: "helper_outdated"` and remain stable-only until refreshed by the server installer.
- **Activated Pulse Pro systemd / Proxmox VE hosts (`mechanism: "in_app"`):** uses Pulse Pro's built-in in-process overnight updater through the authenticated license download broker rather than `pulse-update.timer` or `pulse-auto-update.sh`. It requires an activated Pro license and a writable binary directory (`pro_not_activated` or `binary_not_writable` otherwise). Once per day inside a deterministic per-install slot between `02:00` and `06:00` local time (persisted in `pro-auto-update-state.json` under `PULSE_DATA_DIR`), it checks the selected channel (`stable` or opt-in `rc`), skips major upgrades automatically, verifies the Pro edition binary, signature, and checksum, drains active work before replacing the binary, and suppresses a release that fails its edition, signature, checksum or pre-install checks, or does not come up after the restart (`suppressedVersion`), until a newer release ships. Other failures, such as a full disk, are tried again the next night.

#### Automatic Updates is unavailable

Settings disables **Automatic Updates** and shows why. The API reports the same
cause as a `reason` in `autoUpdateCapability`.

| Message in Settings | API reason | What to do |
|---|---|---|
| Automatic updates require the Pulse systemd update timer. | `timer_not_installed` | On a server that the Pulse installer set up, run the [signed server installer](INSTALL.md#2-bare-metal--systemd) for your version with `--enable-auto-updates` added. |
| The host pulse-update.timer systemd unit is disabled. | `timer_disabled` | If you did not [pause it on purpose](#pause-further-unattended-attempts-without-stopping-pulse), run `sudo systemctl enable --now pulse-update.timer` on the server. |
| The host auto-update helper script is missing. | `helper_missing` | Re-run the signed server installer for your version to restore it. |
| This host has an older auto-update script that only installs stable releases. | `helper_outdated` (as `previewReason`) | Only Preview updates are affected. Run the signed server installer once to refresh the script. |
| Activate your Pulse Pro license before enabling automatic updates. | `pro_not_activated` | Activate the licence in **Settings → System → Plans & Billing**. |
| The Pulse binary directory is not writable by the service user. | `binary_not_writable` | Update manually, or correct the ownership of the installation directory. |
| Automatic updates are disabled by the PULSE_DISABLE_AUTO_UPDATE environment variable on this host. | `env_disabled` | An administrator turned them off for this host. Remove the variable from the server's service environment and restart Pulse to allow them. |
| Automatic updates are managed by your container deployment. | `docker` | [Update the image](DOCKER.md#-updates) instead. |
| Automatic updates are unavailable for source builds. | `source_build` | [Build and install](#source-build) the new version yourself. |
| Automatic updates are only supported on systemd and Proxmox VE host installations. | `unsupported_deployment` | Use the update method for your deployment. |

Do not use the public installer to repair a private Pro server. It carries the
Community build, and current installers refuse to put that over Pro.

Setting `PULSE_DISABLE_AUTO_UPDATE=true` (also accepts `1` or `yes`) on the Pulse service, or in `.env` in its configuration directory, disables unattended updates for both Community and Pulse Pro installations and makes `POST /api/system/settings/update` reject enabling `autoUpdateEnabled` with HTTP `409` (`env_locked`). Restart Pulse afterwards. In v6.12.0 and earlier the Community overnight timer ignores this variable, so switch **Automatic Updates** off before you set it there.

For a failed or uncertain unattended update, use
[timer-only containment](#pause-further-unattended-attempts-without-stopping-pulse)
to pause further scheduled attempts without stopping Pulse.

### Stored Settings (system.json)

Auto-update preferences are stored in `system.json` and edited via the UI:

```json
{
  "autoUpdateEnabled": false,
  "autoUpdatePreviewConsent": false,
  "autoUpdateProConsent": false,
  "updateChannel": "stable"
}
```

**Note:** Switching from **Stable** to **Preview** (`rc`) resets **Automatic Updates** to off so dormant `rc` configurations never self-activate. Explicit opt-in saves `autoUpdatePreviewConsent: true` for Preview runs and `autoUpdateProConsent: true` for Pulse Pro's built-in updater alongside `autoUpdateEnabled: true`. The schedule itself is not configurable in `system.json` (Community uses the systemd timer `pulse-update.timer`, and Pulse Pro uses its deterministic `02:00`–`06:00` local overnight slot). The legacy `autoUpdateCheckInterval` and `autoUpdateTime` fields are ignored if present in older files.

**Channel policy note:** `stable` is the default and only recommended channel for paid or production environments. `rc` remains the internal channel key for the **Preview** channel. Keep Preview installs on test or staging environments.

## Manual Update Methods

Before updating, record the running server version and edition, preserve the
existing deployment definition privately, and keep a consistent
[full-state backup](MIGRATION.md#full-state-recovery) with its matching keys.
An update interrupts monitoring and alert delivery. Follow
[update preparation and recovery limits](DEPLOYMENT_MODELS.md#updates-by-model);
do not update during a backup, freeze/thaw or an unresponsive-guest incident.

### Docker

**Check where Pulse writes its data before replacing the container.** Look
for a persistent mount covering the active directory (`PULSE_DATA_DIR`,
default `/data`). If Pulse finds the data on the container's writable
layer or a memory mount, it shows a **Container data persistence** warning
in the update banner and under **Upgrade checks** in **Settings → System → Updates**.
Pulse blocks the update plan and shows **Move data first**. It cannot
prevent Docker or another tool from replacing your container.

**If the mount uses memory (`tmpfs` or `ramfs`), leave the container
running.** Stopping or restarting it can erase the data. Preserve the
contents of the live mount, including hidden files, keys and database
journals, in a consistent backup on persistent storage. An image or a
snapshot of only the container's writable layer omits this mount. Verify
the backup with the same Pulse version in isolation. If you cannot do
that, postpone the upgrade. Skip the stopped-container copy below.

**If the only copy is inside the container, keep it.** An empty volume
hides the old files. The **Settings → System → Recovery** configuration
export leaves out history and agent enrolment.

1. Check whether Docker removes it on exit (`--rm`) or a manager replaces
   stopped containers. In either case, leave Pulse running until you
   have a verified, consistent platform snapshot that includes the
   writable layer. Use an isolated restore for the move. If you cannot
   preserve the original, stop the upgrade here.
2. Keep the container and prevent automatic replacement. Stop Pulse on
   the retained copy, then copy the entire data directory to a private,
   empty persistent volume. Include hidden files, keys and database
   journals. Preserve file ownership and permissions. Keep any external
   stores and keys together with the matching
   [full-state backup](MIGRATION.md#full-state-recovery).
3. Verify the files against the stopped source. Mount the copy at the
   original path. For example, `-v pulse-data:/data` assumes the volume
   named `pulse-data` already holds the verified copy for `/data`.
4. With the old instance offline, start the same Pulse version with the
   populated volume. Check your login, settings, history, alerts and
   connected agents. If first-time setup appears, stop and check the
   mount and keys. Keep the original until you verify the upgrade.

Use `PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING=true` only for intentionally
temporary storage.

Use [Docker server updates](DOCKER.md#-updates). Change the configured image to
the exact release first, then pull and recreate only the Pulse service with the
same mounted data. Pulling another tag alone does not change the image in your
Compose file. Do not run `docker compose down` for a Pulse-only update or remove
its data volume.

Private Pro installs must keep the private image supplied by the
[download page](https://pulserelay.pro/download.html); replacing it with
`rcourtman/pulse` changes the runtime edition. When an update is available for
a Pulse Pro container, the expanded update banner (**Pulse Pro update**) and
**Settings → System → Updates** also provide copyable digest-pinned pull and
restart commands for the Docker host (preserved across page reloads), starting
with saving the new `PULSE_IMAGE=<image>@sha256:...` line in the `.env` file
beside your compose file so a later plain `docker compose up -d` does not
revert to the previous release, alongside **Open Private Release Access →**.
Server updates and monitored container updates are separate operations.

### ProxmoxVE LXC (Manual)

Work **inside the existing Pulse LXC**, not on the Proxmox host or a monitored
guest. Follow the [existing-installation update procedure](INSTALL.md#-updates).
On a community-scripts installation, `/bin/update` can be a different updater,
so [check who owns it](INSTALL.md#check-who-owns-the-update-command) first.

After the update, [check that monitoring resumed](#check-that-monitoring-resumed).

### Systemd Service (Manual)

Follow the [existing-installation update procedure](INSTALL.md#-updates) using
the actual installed server service, paths and update helper. Do not run a
helper whose owner is unknown or apply default installation paths over a
custom deployment. Server updates do not install or update `pulse-agent`;
agent installation commands come from **Settings → Infrastructure → Install
on a host**.

### A helper selects a Helm-chart release

An update or install can stop with a message such as
`No asset matching 'pulse-v*-linux-amd64.tar.gz' found`, or name a
`helm-chart-*` release. The helper picked the wrong download: that release
contains a Kubernetes chart, not the Linux server archive. Pulse server
releases use tags such as `vX.Y.Z`.

1. Do not give the helper a GitHub personal access token or bypass signatures.
   Community downloads are public and need no token. If you already entered
   one, revoke it in GitHub.
2. Inside the Pulse LXC, check the running version and service health. Do not
   recreate the LXC or install a second server: your configuration, keys and
   history are in the existing one. If this was a first install, check
   `pct list` on the Proxmox host for a partly created container.
3. [Check who owns the update command](INSTALL.md#check-who-owns-the-update-command).
   An unknown helper may ignore `--version`, so adding it may not change which
   release is picked.
4. On a Community server, use the signed installer with an exact `PULSE_VERSION`,
   as described in the [update procedure](INSTALL.md#-updates), after checking
   the installed service and paths. Private Pro installations must retain their
   private runtime.

If you cannot tell whether the attempt changed anything, use the
[update failure checks](#update-failed). If you report the problem, include the
release tag the helper picked and its error message.

### Source Build

`make build` writes a `pulse` binary in the source checkout. It does not install
that binary into the running service's executable path. Restarting the service
after a build can therefore restart the old installed binary; if the service
runs directly from the checkout, building there can instead overwrite its live
executable. Do not build in the active installation directory.

For a production update, prefer the exact signed release and the
[existing-installation update procedure](INSTALL.md#-updates).
Keep private Pro installations on their private runtime; a public source build
is not a replacement for it.

If you intentionally maintain a source-built deployment:

1. Select the intended source tag or commit explicitly in a separate build
   checkout, preserving local changes. A moving `main` branch is development
   source, not the latest published stable release.
2. Use that checkout's declared toolchain and locked dependencies. Build and
   check the resulting binary's version before stopping the running service;
   a successful build alone is not an installed update.
3. Install through your existing deployment procedure, preserving its service
   identity, executable path, configuration, credentials and data. Stage the
   replacement separately; do not copy onto a running executable or remove
   the previous binary and recovery snapshots first. If the active executable
   path or recovery procedure is unknown, stop before changing the service.
4. Restore only a service that was active before the update, then confirm the
   running version, ordinary collection and notification delivery. Retain the
   previous binary and state backup until recovery is verified; a restart or
   version check alone does not establish healthy monitoring.

Do not pull, rebuild or restart just to reproduce an update failure. Follow
[update preparation and recovery limits](DEPLOYMENT_MODELS.md#updates-by-model) before another attempt.

## Rollback

An update error or a stuck progress modal does not prove that the old version
is still running. Check the running version and service health before retrying
or restoring anything; preserve the update error, logs and history. Do not run
another update just to reproduce a failure.

Before any rollback, take a consistent private backup of the current state and
check the proposed backup's scope. Keep the failed installation and update
snapshots until recovery is verified. Returning to an older binary is not a
full-state recovery. Restoring a matching data snapshot can discard settings,
alert changes and history written since that snapshot.

### Automatic Rollback

The in-app updater creates an installation snapshot before applying files, and
replaces the Pulse server last. If applying files fails, the previous server
stays installed and running, so nothing is restored from the snapshot. Pulse
does not go back by itself if the new version starts and then fails. Confirm
the running version, connections and service health afterwards. A progress
message alone is not recovery evidence.

The Community overnight updater does go back. If the new version fails to
install, start or stay running, it tries to put the previous server binary
back and restart it. It does not restore data.

### Roll back from Update History

Open **Settings → System → Updates → Update History**. For a successful
in-app update with a compatible retained backup, **Roll back** names the
version before that update. Check the version and the actual backup contents
before confirming. Pulse restarts with the restored binary.

If the earlier version is v5, follow the [recovery instructions](#manual-rollback).
Pulse v5 cannot read the migrated agent tokens or metric history. From
v6.12.0, Update History explains why that installation needs its matching
data and keys. Earlier builds may still offer the button. Do not use it
to return to v5.

**Update History is not a full-state recovery tool.** Its restore scope depends
on the installed updater. Older updaters may replace `data/`, `config/` and
`.env` under the installation directory, but omit active data stored elsewhere.
Do not assume later settings and alert changes will be reverted, even if the
confirmation says so. If active data shares those installation paths, do not
restore it while Pulse is running; use the stopped-service procedure in
[Manual Rollback](#manual-rollback).

From v6.12.0, a rollback leaves a `data/` or `config/` directory alone when the
active data directory is inside it, so newer settings and history are kept.
Earlier versions delete that directory during a rollback, including the
snapshot stored in it: do not use **Roll back** there with active data under the
installation directory.

Older versions may not have this control. An absent button or backup does not
justify deleting data or creating an empty configuration. Docker server installs
use their previous image and matching data backup, not this in-app rollback.

### What an update snapshot contains

In-app snapshots normally live at `backup-<timestamp>/` under the runtime data
directory (usually `/etc/pulse`), with `/tmp/pulse-backup-<timestamp>` as a
low-space fallback. Use the `backup_path` recorded for the actual update in
`update-history.jsonl`, rather than guessing a timestamp. The updater retains
the most recent three snapshots; a `/tmp` snapshot may also be lost on reboot.

The in-app updater makes the limited installation snapshot described below. Snapshot
scope is version-specific: do not assume a backup made by another updater
version has the same contents or restore behaviour.

The limited snapshot copies the running server binary, available `VERSION` and
`.env` files, the agent install scripts, and available `data/` and `config/`
directories under `PULSE_INSTALL_DIR` (default `/opt/pulse`). It is not necessarily
a complete backup of the active `PULSE_DATA_DIR`, external metrics/audit stores, service
units, bundled agents or update helpers. Copy errors can leave a partial
snapshot: a recorded path is not proof that every file was saved. From v6.12.0
an update stops if the server binary cannot be saved, and a rollback checks that
the saved binary runs and is the expected version before it changes anything.

A backup's existence, or the presence of a database file, does not establish
completeness, consistency or that Update History will restore it. A snapshot
that includes active data still needs a verified, stopped-service recovery
procedure; its presence is not permission to rewind live runtime stores.

Verify the backup against your effective service paths and update logs. Preserve
the active data directory, matching `.encryption.key`, audit history and its
signing key together, including custom paths and organisation directories. Use
a stopped, consistent filesystem/volume backup; copying a live `.db` file alone
can omit SQLite sidecar files. Keep these backups private, not in an issue or
diagnostic attachment. See [configuration paths](CONFIGURATION.md) and
[audit storage and safe recovery](AUDIT_LOGGING.md#storage).

### Installer configuration snapshots

The Linux installer and its updater helper make a different copy from the
in-app `backup-<timestamp>` snapshot above. **A configuration snapshot is not a
full-state backup, and Update History does not list or restore these installer
copies.** Check which updater ran and its original logs before choosing a copy.
Do not rerun an update or reinstall just to create or locate one.

The installer copies its effective `PULSE_CONFIG_DIR` (default `/etc/pulse`).
For the default paths, look privately in these locations:

| When the installer took the copy | Configuration snapshot location |
| --- | --- |
| The configuration directory's parent was writable | `/etc/pulse.backup.<timestamp>…/` |
| The parent was read-only, as in the hardened updater service | `/opt/pulse/config-backups/pulse.backup.<timestamp>…/` |

Custom service names and `PULSE_CONFIG_DIR` or `PULSE_INSTALL_DIR` overrides
change these paths. The timestamp suffix also varies by installer version;
use the effective paths and existing logs, not a guessed name. An in-app
`backup_path` is not the location of an installer copy.

The copy includes hidden entries and preserves symbolic links, **not the
contents of targets outside the copied tree**. A separately located runtime
data directory, metrics or audit store, or organisation directory is therefore
not automatically included. Nor does this configuration copy include the
server executable, service units or update helpers stored elsewhere. Retain
matching encryption and signing keys with the stores they protect; a copied
key without its data, or encrypted data without its key, is not recovery.

This is a file copy, not a consistent filesystem snapshot: Pulse may still be
writing while it is made. A database file's presence does not establish a
consistent database backup. Keep the copies private; they can contain secrets,
sessions and monitoring data, even if their names say only “configuration”.

The installer normally retains five completed copies for that configuration
name, ordered by their timestamped names, not by verified restore readiness.
New installers rotate only copies with a matching `.pulse-snapshot` ownership
sidecar beside the directory. Older copies without a sidecar, unrecognised
records and replaced directories are left unchanged and reported; they do not
count towards that limit and can still occupy disk space. You can
[remove them yourself](#free-up-space-for-an-update). Do not create or
copy a sidecar to make a directory eligible for deletion. The record identifies
an installer copy; it does not establish that the copy can be restored.
An update that aborts before replacing files can remove the verified copy it
just made. Later runs can rotate older verified copies away, so these are not
a durable archive.
An absent copy does not prove that the update completed or that data was lost.
Preserve the current state and original evidence; do not delete another
instance's snapshots, change retention or reset keys to make recovery fit.
Use the [stopped-service recovery procedure](#manual-rollback) and
[full-state recovery guidance](MIGRATION.md#full-state-recovery) to assess a
matching, consistent backup before restoring anything.

### Manual Rollback

**Returning to v5 requires a complete pre-upgrade backup.** Keep the current
installation and data intact. If your platform provides a snapshot or backup
manager, restore the earlier machine or volume into an isolated environment
with its original Pulse version, data and keys. An image tag, a Helm revision
or a saved executable alone cannot undo the migration. Verify the login,
agent credentials, alert rules and historical readings before switching over.
Keep only one copy connected to your systems. Restoring an earlier snapshot
will leave out changes made since it was taken.

If Pulse cannot start, work inside the Pulse host or LXC, not on the Proxmox host
itself. Start with read-only service discovery:

```bash
systemctl is-active pulse
systemctl show pulse --property=FragmentPath --property=DropInPaths
```

An inactive service makes `is-active` return non-zero; that is useful evidence,
not a reason to reset it. Inspect the named unit and drop-ins locally for the
effective executable, `PULSE_INSTALL_DIR` and `PULSE_DATA_DIR`. Do not post full
service environments or `.env` contents; they may contain credentials.

1. Stop Pulse before taking the failed-state backup or replacing files. Preserve
   the actual executable, distribution files, unit/drop-ins and every active
   data path, not just a guessed `/opt/pulse/data` directory.
2. Match the retained backup to the intended pre-update version. Check its
   files and the update log for missing/copy-failed entries. If the backup is
   missing, partial or has the wrong scope, stop here; do not delete live
   directories to make a restore fit.
3. Prefer restoring a verified pre-update filesystem/volume snapshot with your
   host backup tooling. Check it in an isolated recovery instance first, with
   no access to monitored systems or notification destinations. Do not start a
   second connected copy with the same agent identities.
4. For a file-level repair, stage verified replacements and keep reversible
   copies of the failed state. Restore only the confirmed paths, ownership and
   permissions for this deployment. Do not merge unrelated snapshots, delete
   data/configuration directories, or regenerate encryption or signing keys.
5. Start Pulse and verify the running version and edition, service health,
   saved connections, agent identities and retained history. If any check fails,
   preserve the error and backups rather than retrying the update blindly.

For Docker, change the configured image back to the recorded previous tag or
digest and recreate only Pulse with its existing volume. An older image may not
understand data migrated by the newer version; use a verified matching data
backup when required. Never remove the volume or initialise a fresh one as a
rollback shortcut. An image change alone is not a data rollback.

## Update History

For successful updates with a retained backup that predates the current
data format, both history endpoints return `rollback_blocked_reason` along
with the recorded backup path. The rollback endpoint returns HTTP `409`
without changing the installation. The same restriction applies to an
explicit downgrade through `/api/updates/apply`, even with `allowDowngrade`.

History entries are stored in `update-history.jsonl` under the Pulse data directory (`/etc/pulse` or `/data`), and exposed via `GET /api/updates/history` and `GET /api/updates/history/entry?id=<event_id>` (admin `settings:read`). In-app rollback from a retained managed backup calls `POST /api/updates/rollback` (admin `settings:write`, JSON `{"eventId": "<event_id>"}`), rejecting unknown event IDs with HTTP `404` and rejecting Docker installs, missing, incomplete or unmanaged backups, or concurrent updates with HTTP `409`.

In **Settings → System → Updates → Update History**, failed or interrupted entries show their recorded failure cause inline directly beneath the entry row (without requiring hover), including a stage/cause badge when classifiable (`Interrupted`, `Disk space`, `Download`, `Signature check`, `Checksum check`, `Extraction`, `Pre-install check`, `Backup`, `Install`, `Staging`, or `Restart`), the full recorded message, and any extra diagnostic details. An update that installed but lost its result when Pulse restarted is listed as `Succeeded` once the version that ran next confirms it, and keeps **Roll back** while its backup is retained.

On systemd and LXC, in-app updates log to the Pulse service journal (`journalctl -u pulse`). Community overnight runs log to `journalctl -u pulse-update.service`. A manual update prints to your terminal.

### Update API access and server-side checks

All server update and Pro runtime switch routes require **instance administrator** authority because they inspect or change the shared Pulse server runtime. Non-default organization owners or admins, non-admin proxy users, and organization-bound API tokens are refused regardless of token scope:

- **Instance admin with `settings:read`:** `GET /api/updates/check`, `GET /api/updates/plan`, `GET /api/updates/status`, `GET /api/updates/stream`, `GET /api/updates/pro-runtime`, `GET /api/updates/history`, and `GET /api/updates/history/entry`.
- **Instance admin with `settings:write`:** `POST /api/updates/apply`, `POST /api/updates/rollback`, and `POST /api/updates/pro-runtime/apply`.
- **Any authenticated user with `monitoring:read`:** `GET /api/updates/release-notes` and `GET /api/updates/release-notes/assets/{version}/{asset}`, which serve release notes for the running build so non-admins can view the post-update **What's New** card (returning HTTP `404` on development or source builds).

`POST /api/updates/apply` and `POST /api/updates/pro-runtime/apply` re-run the `GET /api/updates/plan` readiness checks server-side and reject blocked readiness, concurrent updates, Docker installs, prereleases requested on the `stable` channel, or target versions that are not newer than the running version (unless `allowDowngrade: true` is supplied on `/api/updates/apply`) with HTTP `409`. `GET /api/updates/status` returns a cached status snapshot (`X-Cache: HIT`) when polled more often than once every 5 seconds per client IP. `GET /api/updates/stream` retains API token authority across the stream lifetime and sets `Cache-Control: no-cache, no-transform` and `X-Accel-Buffering: no` so reverse proxies do not buffer progress events.

## Troubleshooting

### Update button not showing
1. Check that your deployment [supports in-app updates](#supported-deployment-types).
2. Sign in as an instance administrator. Other sessions cannot install updates.
3. In **Settings → System → Updates**, select **Check Now** and confirm that an
   update is available. An **Update blocked** badge means an
   [upgrade check](#upgrade-checks) needs attention first.
4. Reload the page with a hard refresh.

### Update failed

First identify what was updated: this guide covers the **Pulse server**.
An installed agent has its [own update path](UNIFIED_AGENT.md#auto-update).
For a monitored Docker workload, use the [failed or pending workload checks](DOCKER.md#check-a-failed-or-pending-workload-update)
on that workload's host, not inside Pulse.

Keep the original target version, attempt time, last displayed step and redacted
error from the progress modal or updater log. If Pulse still opens, check
**Settings → System → Updates** for its running version and retain the existing
**Update History** entry when available. Check the ordinary UI and monitoring
freshness too. A failed updater exit, disconnected progress stream or stuck
modal does not establish which version is running or whether rollback succeeded.
Do not rerun an update, restart or reinstall merely to obtain evidence.

For server logs, use the [bounded Pulse log readers](TROUBLESHOOTING.md#inspect-notification-logs)
for the actual deployment. Run them on the Pulse host, or inside the Pulse LXC,
not on a monitored guest. They have a deadline as well as time and record limits;
do not substitute a log-follow command or an unbounded reader if they fail.
For a Community overnight update, read the `pulse-update.service` journal too. A
server journal alone may not contain the installer failure, and a manual update
prints its errors only to the terminal. Missing logs are unavailable evidence, not
proof that no change occurred. Do not enable Debug or repeat the failing action.

If the error names disk space, [free up space](#free-up-space-for-an-update)
before planning another attempt. The updater already prunes
stale `pulse-update-*` temporary directories older than one hour and excess
retained `backup-*` snapshots beyond three, reclaims the downloaded archive
immediately after extraction, and falls back to an alternate temporary root when
extraction needs more space, yet the release payload and rollback snapshot still
need headroom.

A download error surfaces only after up to three automatic attempts on
transient transport or mid-stream failures, and needs its original HTTP,
connectivity or certificate evidence, so do not disable TLS verification or switch a
paid Pro installation to the public Community runtime as a workaround.

Share only the relevant times, versions, failed step and redacted error. Keep
full logs, service environments, configuration, credentials and private backup
paths out of public reports.

### Free up space for an update

These steps are for a systemd or LXC server with the default paths. An update
needs about 1.2 GiB free, plus room for a copy of your configuration.

1. **See what is using the space.** Run this inside the Pulse host or LXC. It
   only reads:

   ```bash
   sudo sh -c 'df -h /etc /opt/pulse; du -shc /etc/pulse.backup.* /opt/pulse/config-backups/*'
   ```

   A `cannot access` line means there are no copies in that place.
2. **Find the copies Pulse will never remove.** Installers before v6.7.0 left
   a copy of your configuration at each upgrade, without a matching
   `.pulse-snapshot` file beside it. Later installers leave those copies alone
   and say `Left N unrecognised configuration backup directories unchanged`.
   Copies that do have the file are cleaned up for you, down to the newest five.
3. **Make sure you don't need them.** Pulse should be running normally, and you
   should have a [current backup](MIGRATION.md#full-state-recovery) kept
   somewhere else. If you might go back to v5, move its copy to another disk
   instead of deleting it. The copies contain passwords and keys, so keep them
   private.
4. **Delete the old copies one at a time,** using the full name from step 1:

   ```bash
   sudo rm -r /etc/pulse.backup.YYYYMMDD-HHMMSS
   ```

   Don't use a wildcard. Never delete `/etc/pulse` itself or its `backup-*`
   folders, which **Roll back** uses.

If that isn't enough, `journalctl --disk-usage` shows how much the system logs
take. Otherwise, give the disk more room. Do not delete keys or history to
clear the error.

### In-app update stalls during extraction on a low-memory LXC or small host

On a memory-constrained Proxmox LXC or small systemd host (for example 1 GiB RAM
with limited swap), an in-app update can stall immediately after
`Checksum verification passed` (at **Extracting update...**, before the
pre-install self-test), pinning a CPU core and making console filesystem
commands unresponsive until the process or container is stopped.

The update window shows this as **No progress reported for a while**, with
**Last step: Extracting update** and the time that step last changed. The
warning appears once no new step has been reported for two minutes. It cannot
tell a slow extraction from a stuck one, and reloading the page does not stop
the update. If that time keeps getting older and console commands on the host
or LXC hang, treat it as this stall and use the steps below.

The in-app updater sizes and extracts the release archive while the Pulse server
is still running, so live server memory plus extraction can exhaust container
memory and swap. Earlier Pulse versions could also stage and extract the
update in a RAM-backed `/tmp` (`tmpfs`). The version this guide ships with stages on
disk whenever a disk location has room. The updater that runs is the one in
the version you are updating from, so an update started from an earlier
version can still use `/tmp`.

Community archives from v6.12.0 on, and Pulse Pro archives from v6.13.0 on, are about
a fifth of their earlier size, because they carry the agent for the server's own
platform only. That makes this stall much less likely, also when an older version
starts the update.

1. **Check running state first.** After stopping the stalled attempt and
   regaining shell access, check `systemctl is-active pulse` and the running
   version in **Settings → System → Updates**. An `In progress` row in
   **Update History** while the attempt is stalled does not prove an updater
   is still running. Once Pulse starts again, it lists that interrupted attempt
   as `Failed` and shows an `Interrupted` badge inline beneath the row with
   *Pulse stopped before this update finished, so no result was recorded.* Do
   not delete configuration, data, or encryption keys to clear that entry.
2. **Check filesystem headroom and `tmpfs`.** Run a read-only check inside the
   Pulse LXC or host before trying again:

   ```bash
   df -hT / /tmp /etc/pulse
   ```

   Substitute your effective `PULSE_DATA_DIR` if customised. Confirm free disk
   space and note whether `/tmp` is mounted as `tmpfs`.
3. **Get the manual update ready before stopping Pulse.** For a Community
   installation, read the [ProxmoxVE LXC (Manual)](#proxmoxve-lxc-manual) or
   [Systemd Service (Manual)](#systemd-service-manual) instructions and check
   which update helper you have. Keep private Pro installations on their private runtime.
   For those, use [Private Downloads](https://pulserelay.pro/download.html).
   Check free space on disk in the download folder, the install directory and
   its `bin` directory, which may be on a separate filesystem. Keep the private
   archive and its signature together on disk, not in a RAM-backed `/tmp`.
   Run the Downloads page's SHA-256 checks for both the installer and archive
   while Pulse is still running. If the files or checks are missing, or a
   check fails, leave your current installation running and do not install.
4. **Stop Pulse only when you're ready to install.** Take a consistent backup
   first. Stop the installed Pulse service (for the default unit,
   `sudo systemctl stop pulse`) to free its memory, then follow the matching
   manual update instructions. Do not retry the in-app update just because
   the manual files aren't ready.
5. **Verify monitoring after restart.** Once the service is running again,
   [check that monitoring resumed](#check-that-monitoring-resumed).

### Pause further unattended attempts without stopping Pulse

If an automatic server update failed or its result is uncertain, you can pause
the existing update timer while keeping Pulse's monitoring service running.
This is containment, not rollback or a fix. It does not cancel an updater
already running, prevent a manual or in-app update, or recover a stopped LXC.
Do not stop the updater midway through replacement merely to collect evidence.

Work on the **Pulse server**, inside its LXC when applicable, not on the Proxmox
host or a monitored guest. First identify the timer from the existing
deployment. The default signed installation uses `pulse-update.timer`;
legacy installations may use `pulse-backend-update.timer`, and custom names
can differ. A name alone does not establish ownership. If the timer's identity
is unknown, stop here; do not try every matching unit or run the installer to
create one.

For the confirmed default timer, privately record its state before changing it:

```bash
timeout --signal=TERM --kill-after=1s 5s systemctl show pulse-update.timer \
  --property=LoadState --property=ActiveState --property=UnitFileState \
  --property=Triggers
```

Use the actual known timer name in both commands on a legacy or custom install.
This read prints only unit state and trigger names, not service environments.
`LoadState=not-found`, a failed read or a timeout is not an inactive timer:
stop rather than guessing. If `timeout` is unavailable, do not substitute an
unbounded reader. Keep a masked timer masked; an inactive or disabled timer
must not be enabled just to follow these instructions. Enabled state and
current active state are separate; preserve both for later recovery. If the
timer is runtime-enabled or managed by another scheduler, use that deployment's
pause procedure instead of assuming the default command applies.

To pause that confirmed timer, use your authorised administrative account:

```bash
sudo systemctl disable --now pulse-update.timer
```

This stops and disables **only the timer**, not `pulse.service`,
`pulse-backend.service` or `pulse-update.service`. Re-read its bounded state
above: it should be inactive and disabled, or remain masked. If the command
fails or its result is uncertain, retain the error and current state; do not
assume the schedule was paused or issue broader stop/reset commands. Keep
independent monitoring and notifications available if Pulse itself is down.

Retain the original update's starting and intended versions, last recorded
result, time and timezone, and any recovery already performed. Today's running
version is not proof of the version at failure. A verified signature is not a
completed install or rollback; `Broken pipe` does not explain a host stop, and
a later boot does not supply its time or cause. If the whole LXC or host stopped,
use only an already available, relevant Proxmox task or host event to distinguish
that from a Pulse-service failure; keep unknowns unknown. Do not repeat the
update, reboot, run Diagnostics or delete rollback backups to fill these gaps.

When the unattended updater logs `backup retained at /tmp/pulse-backup.…`, that
copy of the previous executable and `VERSION` is in the update unit's private
`/tmp` (`PrivateTmp=yes`), which systemd deletes when the run ends. Newer
updaters add a warning saying so and naming the previous release. Do not search
for that directory later or treat it as a rollback source. Verify the installed
and running release and service health first, then use
[Manual Rollback](#manual-rollback) with the recorded previous release if
recovery is needed.

After the incident is understood and recovery is verified, restore the
separately recorded enabled and active states through the existing deployment:
enable only if previously enabled, and start only if previously active. Do not
unmask a unit, enable a previously disabled timer or create a second schedule.
A paused timer does not undo the saved
**Automatic Updates** preference, so restoring the schedule may allow the
next stable update (or opted-in Preview update). On **Pulse Pro** systemd or
Proxmox VE installations, which run Pulse Pro's built-in overnight updater
instead of `pulse-update.timer`, pause further unattended attempts by switching
**Automatic Updates** off in **Settings → System → Updates** or setting
`PULSE_DISABLE_AUTO_UPDATE=true` in the server service environment (the Community
timer obeys it after v6.12.0). Keep
configuration, keys, history and backups private and preserved until recovery is verified.

### Service won't restart after update

Distinguish the **Pulse service** from the separate updater service: a failed
`pulse-update.service` is not proof that `pulse` is stopped. Use the read-only
service discovery in [Manual Rollback](#manual-rollback), substituting the actual
service name (`pulse-backend` on some older installs), and the bounded log readers
above. For Docker, use the [current container-state and image checks](DOCKER.md#check-a-failed-or-pending-workload-update)
with the Pulse server's container name. A running process or container alone is
not proof that the UI, saved connections and history are healthy.

If recovery is needed, follow [Manual Rollback](#manual-rollback): preserve the
failed state, verify the intended backup's version and complete scope, and use
the stopped-service recovery procedure. An absent or partial backup is a reason
to stop, not to overwrite live data, create an empty data directory or retry the
update. Do not restore a guessed snapshot just because the progress modal failed.
