# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings the infrastructure map and standalone VM monitoring to stable installs. Dashboards show which readings are old or failed, backup views explain gaps in protection, and notification and Docker update failures are easier to investigate.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on stable installs.
- Machines → VMs now lists Unraid, Libvirt/KVM and XCP-ng guests reported by Pulse Agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited team seats, custom app and report branding, and a next-business-day support target.

## What's improved

- **Map keeps your place.** The side inspector keeps the diagram in view, and Back restores your search, filters and scroll position after you open a resource.
- **Map shows Docker inside Proxmox guests.** Containers appear under the guest that runs them, with unhealthy containers still visible.
- **Map exports respect Hide names.** Saved images use your current filters and hide identifying details when Hide names is on.
- **Charts appear higher up.** Open a Proxmox, Docker or Storage row to see charts sooner, with time controls beside the tabs.
- **Workloads adds two View options.** Colour disk and network I/O by throughput or show a searchable, sortable QEMU guest-agent version column.
- **Action Review checks for late results.** When the connection drops after an action starts, the open dialog keeps checking for its outcome without running it again.

## Alerts and notifications

- Bulk threshold edits for Proxmox VMs, LXCs and Docker containers survive refreshes and flag invalid warning and critical values before you apply them.
- Alert investigations keep the timeline visible during refresh, show the last threshold breach and update active durations live in History.
- Delivery Activity filters by outcome, expands grouped notifications and explains what was held, retried, failed or confirmed received.
- Alert schedules show quiet days and escalation order more clearly and flag missing or disabled destinations before you save.
- SMTP, Webhook and Apprise forms catch setup errors earlier, and blocked local deliveries point to the allowlist in Webhook Security.
- Telegram accepts public channel and supergroup usernames, and Webhooks adds HaloPSA and ConnectWise presets and a dedicated PagerDuty routing key.

## Disks and storage

- Pools and Physical Disks distinguish failed collections from old readings, and pool details identify member disks that stopped reporting.
- Physical Disks labels sleeping drives as Standby, and the updated agent can read SMART on older Synology systems without waking those drives.
- Machines keeps separate readings and history for drives, memory modules and fan controllers that report the same sensor label.
- Oversized NVMe counters no longer hide SMART health, temperature or wear, and disk details flag counters that hit the reporting limit.

## Proxmox, PBS and backups

- Proxmox Overview separates failed polls from old readings and names the affected clusters and nodes with their last reading age.
- Ceph identifies who collected the last readings and flags unconfirmed quorum, while Mail Gateway distinguishes failed polls from incomplete queue counts.
- Backup Servers flags unavailable PBS datastore capacity and incomplete history while keeping previously observed job failures visible.
- Backup Coverage explains why a workload is unprotected, and Workloads colours each guest's backup status using its own freshness thresholds.
- Replication keeps the last readable jobs after a failed refresh and distinguishes overdue runs from older schedules whose outcome is unknown.
- Saving backup scan settings queues a follow-up if a scan is already running, and editing a PBS connection preserves disabled collectors.

## TrueNAS, vSphere and Docker

- TrueNAS SCALE 27 API connections read Disk I/O and Thermals in the new reporting format, including temperature history.
- TrueNAS CORE counts whole disks once, so empty partition readings no longer hide the host's Disk I/O total when whole-disk readings are available.
- TrueNAS Overview, Storage and Protection identify failed collections, and completed replication tasks clear from Running.
- vSphere identifies vCenters with failed collections, while Health keeps the last readable alarms visible and offers Retry.
- Docker Applications distinguishes running containers from passing health checks, and Containers can filter to rows with active alerts.
- Docker checks for unsafe updates before pulling or stopping containers, keeps the original until its replacement is healthy and shows recent failure logs.

## Install, updates and agents

- Manual v5 server upgrades work again on systemd and Proxmox LXC when you use the installer from the v6 release you want.
- The installer served by this release upgrades v5 Linux agents in place without hanging and keeps their agent ID and token.
- Updates shows the last completed step and elapsed time when progress stalls and offers Retry when the update check fails.
- Host agents send their first readings sooner by checking packages in the background, and the Machines Agent column marks reporting agents on older versions.

## Pulse Pro, AI and hosted

- Settings → Security → Users shows and enforces the three named seats on standard Pro plans and lets admins free a seat by removing a user's roles.
- Community Settings shows previews of paid controls, and licensed installs can open Switch to Pulse Pro directly from Patrol or Audit.
- Pulse Account shows hosted MSP trial or renewal dates and workspace usage, and an outbound agent provides read-only Proxmox VE and PBS monitoring without a VPN.
- Patrol lets you check model readiness with scheduled scans off, and its Inbox explains when a run failed, checked nothing or found a filesystem near capacity.
- Custom OpenAI-compatible providers can list their own models, and Patrol counts tokens from interrupted replies and retries against its budget.
- On preview builds, Settings → System → Cloud Companion offers off-site outage webhooks and optional browser access through revocable links.

## Monitoring and service health

- The dashboard warns when first readings never arrive or live updates stop and keeps the warning visible until updates resume.
- The external watchdog detects stalled polling and stuck agent reports and shows when Pulse last tried to send a heartbeat.
- Diagnostics shows stalled chart writes, which raise an in-app alert and time out so they can release the database.
- Availability Table and Fleet show the age of the last check beside its latency or failure, and History offers Retry if loading fails.
- Kubernetes names clusters with collection errors, explains node readiness and distinguishes missing quota readings from a measured zero.
- Prometheus and Scheduler Health show where monitoring is waiting, from overdue polls to unfinished PBS scans and agent reports waiting to be applied.

## Security

- The security banner recognises HTTPS through trusted reverse proxies and lists the checks behind its score.
- Pulse verifies that agent credentials still belong to the right host and workspace before allowing access to probe settings or agent removal.
- Turning off telemetry stops pending reports, and opted-in Map usage counts days of use without sending your infrastructure layout.
- Update errors hide temporary download credentials in the browser, update history and logs.

## Other improvements

- What's New offers page shortcuts and a Before and Now slider where comparison screenshots are available.
- Empty filtered views in Workloads, Machines, Availability and platform tables offer a way to clear filters and show rows again.
- Map navigation, refresh controls and access settings have clearer keyboard focus and screen reader labels.

## Known issues

- Guest freezes and unexpected Windows guest restarts remain unresolved, so leave monitoring stopped if you paused it after either event and do not restart it solely to test this release or a beta.
- On affected installs, stop Pulse before freeze-enabled backups, confirm polling stopped, and resume only after independent checks confirm thaw, fresh writes on every backed-up filesystem and normal workload operation, even if the backup says OK.
- Restore only previously active services and timers, avoid hooks that resume after a failed stop or an inconclusive thaw check, and prevent replacement Kubernetes pods while preserving Pulse storage.
- Replication, live cloning and disk imports can freeze guests without a VM lock, so avoid manual guest-agent probes during those operations or during backup, freeze or thaw.
- If Proxmox disk readings are missing for Windows guests, use Machines or check inside Windows while keeping existing agents in place and avoiding guest restarts or forced probes.
- High memory use and out-of-memory stops are still reported, so upgrade affected installs in stages and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- After an out-of-memory stop or host lockup, use existing host and Pulse logs privately, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce it.
- If an LXC update stalls during extraction, save the updater output, check free disk space and whether `/tmp` uses RAM, then back up and prepare the manual update before stopping Pulse.
- If a Windows agent update fails with a temporary-file access error, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- Use the installer if the privileged helper needs updating, and manually install the ARMv6 build if an ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- If capacity, Disk I/O or temperatures are still missing, check TrueNAS itself and keep using the API connection if SCALE blocks the agent installer.
- If the dashboard stops updating while Pulse still answers, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on it again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
