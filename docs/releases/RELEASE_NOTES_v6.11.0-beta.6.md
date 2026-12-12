# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse makes it easier to see how your systems connect and tell which ones have stopped reporting. The dashboard keeps the last readings visible and shows their age, backup views explain gaps in protection, and failed notifications and Docker updates give you more detail about what went wrong.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on the stable channel.
- Machines → VMs now lists Unraid, Libvirt/KVM and XCP-ng guests reported by Pulse agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, app and PDF branding, and a next-business-day support target.

## What's improved

- **Map keeps your place.** The side inspector leaves the diagram visible, and Back restores your search, filters and scroll position.
- **Map shows where Docker runs.** Containers discovered inside a Proxmox guest appear with that guest, with stopped or unhealthy containers still visible.
- **Map exports respect Hide names.** Saved images follow your filters and hide identifying details when Hide names is on.
- **Charts appear sooner.** Open a Proxmox, Docker or Storage row to find charts higher in the details panel, with time controls beside the tabs.
- **Workloads adds two View options.** Colour disk and network I/O by throughput or show a searchable, sortable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the dialog keeps checking for the outcome without running it again.

## Alerts and notifications

- Bulk threshold edits for Proxmox VMs, LXCs and Docker containers survive refreshes and flag invalid warning or critical values before you apply them.
- Incident timelines stay visible during refresh, show the last threshold breach and update the duration of active alerts in History.
- Delivery Activity filters by outcome, expands grouped notifications and distinguishes held, retried, failed and sent messages from confirmed receipts.
- Alert schedules show quiet days and escalation order and flag disabled or missing destinations before you save.
- SMTP, Webhook and Apprise forms catch setup errors before saving, and blocked local webhooks point to the allowlist in Webhook Security.
- Telegram accepts public channel and supergroup usernames, and Webhooks adds HaloPSA and ConnectWise presets and a PagerDuty routing key field.

## Disks and storage

- Pools and Physical Disks distinguish failed collections from old readings, and pool details identify member disks that stopped reporting.
- Physical Disks labels sleeping drives Standby, and updated agents can read SMART on older Synology systems while respecting standby.
- With an updated server and agent, Machines keeps separate readings and history for drives, memory modules and fans that share a sensor label.
- Large NVMe counters no longer hide SMART health, temperature or wear, and disk details flag counters that reach the reporting limit.

## Proxmox, PBS and backups

- Proxmox Overview names affected clusters and nodes and separates failed polls from old readings, with ages based on the source that reported them.
- Ceph identifies the source of retained readings and flags unconfirmed quorum, while Mail Gateway shows poll failures and labels incomplete queue counts.
- Backup Servers flags missing PBS capacity and incomplete job history while keeping previously observed job failures visible.
- Backup Coverage explains why workloads are unprotected, and Workloads colours each guest's backup status using its own freshness thresholds.
- Replication keeps jobs visible after a failed refresh and distinguishes overdue runs from old schedules whose completion is unknown.
- Saving backup scan settings queues a follow-up if a scan is running, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- TrueNAS SCALE 27 API connections read Disk I/O and temperature history in the new reporting format, and CORE uses whole-disk readings for host I/O totals.
- TrueNAS Overview, Storage and Protection name systems with failed collections, and completed replication tasks clear from Running.
- vSphere names vCenters with failed collections, while Health keeps the last readable alarms visible and offers Retry.
- Docker Applications distinguishes running apps from apps that pass health checks, and Docker Containers can filter to rows with active alerts.
- Docker blocks unsafe updates before pulling images or stopping containers, keeps the original until its replacement is healthy and shows recent failure logs.
- In Docker Containers, a locked Update button opens Help with connection checks when the agent's command connection is offline.

## Install, updates and agents

- Manual v5 server upgrades work again on systemd and Proxmox LXC when you use the installer for the v6 release you want.
- The agent installer served by this release upgrades v5 Linux agents in place without hanging and keeps their agent ID and token.
- Settings → System → Updates shows the last step and elapsed time when progress stalls and offers Retry when an update check fails.
- Host agents send their first readings sooner by checking packages in the background, and the Machines Agent column marks reporting agents on older versions.

## Pulse Pro, AI and hosted

- Settings → Security → Users shows and enforces the three named seats on standard Pro plans, and admins can free a seat by removing a user's roles.
- Community Settings previews paid controls, and licensed users can open Switch to Pulse Pro directly from Patrol or Audit.
- Pulse Account shows hosted MSP trial or renewal dates and client workspace usage, and eligible workspace owners can save branding in Settings.
- Hosted MSP can monitor Proxmox VE and PBS over a read-only outbound Pulse agent connection without a VPN.
- Patrol can check model readiness with scheduled scans off, and the Inbox explains failed or incomplete scans and flags filesystems nearing capacity.
- Custom OpenAI-compatible providers can list their own models, and Patrol counts interrupted replies and retries against its usage budget.

## Monitoring and service health

- The dashboard warns when the first readings never arrive or live updates stop and keeps the warning visible until updates resume.
- The external watchdog detects stalled polling and stuck agent reports, shows the last heartbeat attempt and hides its saved URL.
- Diagnostics shows stalled metrics writes, which raise an in-app alert and time out so other database work can continue.
- Availability Table and Fleet show the age of the last check beside its latency or failure, and History offers Retry if loading fails.
- Kubernetes names clusters with collection errors, explains node readiness and distinguishes missing quota readings from a measured zero.
- Prometheus and Scheduler Health show where work is waiting, including overdue polls, unfinished PBS scans and agent reports awaiting processing.

## Security

- The security banner recognises HTTPS through trusted reverse proxies and lists the checks behind its score.
- Pulse rechecks which host and workspace an agent credential belongs to before allowing access to probe settings or agent removal.
- Turning off telemetry stops pending reports, and opted-in telemetry counts days of Map use via the API, CLI or MCP without sending the layout.
- Update errors hide temporary download credentials in the browser, update history and logs.

## Other improvements

- What's New offers page shortcuts and a Before and Now slider where comparison screenshots are available.
- Empty filtered views in Workloads, Machines, Availability and platform tables offer a way to clear filters and show rows again.
- Map navigation, refresh controls and access settings have clearer keyboard focus and screen reader labels.

## Known issues

- Guest freezes and unexpected Windows guest restarts remain unresolved, so leave monitoring stopped if you paused it after either event and do not restart it solely to test this release or a beta.
- On affected installs, stop Pulse before freeze-enabled backups, confirm polling stopped, and resume only after independent checks verify thaw, fresh writes on every backed-up filesystem and normal workload operation, even if the backup says OK.
- Restore only previously active services and timers, avoid hooks that resume after a failed stop or inconclusive thaw check, and prevent replacement Kubernetes pods while preserving Pulse storage.
- Replication, live cloning and disk imports can freeze guests without a VM lock, so avoid manual guest-agent probes during those operations or during backup, freeze or thaw.
- If a Windows guest still lacks Proxmox disk readings, use Machines or check inside Windows, keeping existing agents and avoiding restarts or forced probes just to recover a reading.
- High memory use and out-of-memory stops are still reported, so stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- After an out-of-memory stop or host lockup, use existing host kernel and Pulse logs privately, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes just to reproduce it.
- If an LXC update stalls during extraction, save the updater output, check free disk space and whether `/tmp` uses RAM, and back up and prepare the manual update before stopping Pulse.
- If a Windows agent update fails with a temporary-file access error, use Agent Doctor with a Pulse HTTPS address Windows trusts, keep endpoint protection on and preserve enrollment.
- Use the installer if the privileged helper needs an update, and manually install the ARMv6 build if an ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- If TrueNAS capacity, Disk I/O or temperatures are still missing, check Storage or Reporting on TrueNAS and keep the API connection if SCALE blocks the agent installer.
- If the dashboard stalls while Pulse still answers, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on it again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
