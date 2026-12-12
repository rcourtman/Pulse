# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings the infrastructure map and standalone VM monitoring to stable installs. When a system stops reporting, the dashboard keeps its last readings visible and shows how old they are. Backup views explain gaps in protection, and failed notifications and Docker updates show more detail about what happened.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on stable installs.
- Machines → VMs now shows Unraid, Libvirt/KVM and XCP-ng guests reported by Pulse agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited seats, app and PDF branding, and a next-business-day support target.

## What's improved

- **Map keeps your place.** The side inspector keeps the diagram in view, and Back restores your search, filters and scroll position after you open a resource.
- **Map shows where Docker runs.** Containers discovered inside a Proxmox guest appear with that guest, and stopped or unhealthy containers stay visible.
- **Map images respect Hide names.** Saved images reflect your current filters and hide identifying details when Hide names is on.
- **Charts are easier to reach.** Open a Proxmox, Docker or Storage row to find charts higher in the drawer, with time controls beside the tabs.
- **Workloads adds two View options.** Colour disk and network I/O by throughput or show a searchable, sortable QEMU guest-agent version column.
- **Action Review checks for late results.** After a connection drops, the dialog keeps checking for the action's outcome without running it again.

## Alerts and notifications

- Bulk threshold edits for Proxmox VMs, LXCs and Docker containers survive refreshes and flag invalid warning or critical values before you apply them.
- Incident timelines stay visible during refresh, show the last threshold breach and update the duration of active alerts in History.
- Delivery Activity filters by outcome, expands grouped notifications and shows which deliveries were held, retried, failed, sent or confirmed received.
- Alert schedules show quiet days and escalation order, and flag disabled or missing destinations before you save.
- SMTP, Webhook and Apprise forms catch setup errors before saving, and blocked local webhooks point to the allowlist in Webhook Security.
- Telegram accepts public channel and supergroup usernames, while Webhooks adds HaloPSA and ConnectWise presets and a dedicated PagerDuty routing key.

## Disks and storage

- Pools and Physical Disks distinguish failed collections from old readings, and pool details identify member disks that stopped reporting.
- Physical Disks shows sleeping drives as Standby, and the updated agent can read SMART on older Synology systems while respecting standby.
- With an updated server and host agent, Machines keeps separate readings and history for drives, memory modules and fans that share a sensor label.
- Large NVMe counters no longer hide SMART health, temperature or wear, and disk details flag counters that hit the reporting limit.

## Proxmox, PBS and backups

- Proxmox Overview shows failed polls separately from old readings and names the affected clusters and nodes with the age of their last readings.
- Ceph identifies the source of the last readings and flags unconfirmed quorum, while Mail Gateway shows failed polls and labels incomplete queue counts.
- Backup Servers flags missing PBS datastore capacity and incomplete job history while keeping previously observed job failures visible.
- Backup Coverage explains why a workload is unprotected, and Workloads colours each guest's backup status using its own freshness thresholds.
- Replication keeps the last readable jobs after a failed refresh and shows whether a run is overdue or the last reported schedule is too old to tell.
- Saving backup scan settings queues another scan if one is running, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- TrueNAS SCALE 27 API connections now read Disk I/O and temperatures in the new reporting format, including temperature history.
- TrueNAS CORE uses whole-disk readings for host Disk I/O, so empty partition readings no longer hide the total when whole-disk readings are available.
- TrueNAS Overview, Storage and Protection name systems with failed collections, and completed replication tasks clear from Running.
- vSphere names vCenters with failed collections, while Health keeps the last readable alarms visible and offers Retry.
- Docker Applications shows which apps are running and which pass health checks, and Docker Containers can filter to rows with active alerts.
- Docker blocks unsafe updates before pulling images or stopping containers, keeps the original until its replacement is healthy and shows recent failure logs.

## Install, updates and agents

- Manual v5 server upgrades work again on systemd and Proxmox LXC when you use the installer for the v6 release you want.
- The agent installer served by this release upgrades v5 Linux agents in place without hanging and keeps their agent ID and token.
- Settings → System → Updates shows the last completed step and elapsed time when progress stalls, and offers Retry if the update check fails.
- Host agents send their first readings sooner by checking packages in the background, and the Machines Agent column marks reporting agents on older versions.

## Pulse Pro, AI and hosted

- Settings → Security → Users shows and enforces the three named seats on standard Pro plans, and admins can free a seat by removing a user's roles.
- Community Settings previews paid controls, and licensed installs can open Switch to Pulse Pro directly from Patrol or Audit.
- Pulse Account shows hosted MSP plan dates and client workspace usage, and eligible workspace owners can save branding in Settings.
- Hosted MSP can monitor Proxmox VE and PBS over a read-only outbound Pulse agent connection without a VPN.
- Patrol lets you check model readiness with scheduled scans off, and the Inbox shows when a scan failed, checked nothing or found a filesystem near capacity.
- Custom OpenAI-compatible providers can list their own models, and Patrol counts interrupted replies and retries against its usage budget.
- On preview builds, Settings → System → Cloud Companion offers off-site outage webhooks and optional browser access through revocable links.

## Monitoring and service health

- The dashboard warns when first readings never arrive or live updates stop, and keeps the warning visible until updates resume.
- The external watchdog detects stalled polling and stuck agent reports, shows the last heartbeat attempt and hides its saved URL.
- Diagnostics shows stalled history writes, which raise an in-app alert and time out so other database work can continue.
- Availability Table and Fleet show the age of the last check beside its latency or failure, and History offers Retry if loading fails.
- Kubernetes names clusters with collection errors, explains node readiness and distinguishes missing quota readings from a measured zero.
- Prometheus and Scheduler Health show where monitoring is waiting, including overdue polls, unfinished PBS scans and agent reports still waiting to be processed.

## Security

- The security banner recognises HTTPS through trusted reverse proxies and lists the checks behind its score.
- Pulse rechecks which host and workspace agent credentials belong to before allowing access to probe settings or agent removal.
- Turning off telemetry stops pending reports, and with telemetry enabled Pulse counts days of Map use via the API, CLI or MCP without sending the layout.
- Update errors hide temporary download credentials in the browser, update history and logs.

## Other improvements

- What's New offers page shortcuts and a Before and Now slider where comparison screenshots are available.
- Empty filtered views in Workloads, Machines, Availability and platform tables offer a way to clear filters and show rows again.
- Map navigation, refresh controls and access settings have clearer keyboard focus and screen reader labels.
- Slow log output is less likely to hold up polling, incoming agent reports and alerts.

## Known issues

- Guest freezes and unexpected Windows guest restarts remain unresolved, so leave monitoring stopped if you paused it after either event and do not restart it solely to test this release or a beta.
- On affected installs, stop Pulse before freeze-enabled backups, confirm polling stopped, and resume only after independent checks confirm thaw, fresh writes on every backed-up filesystem and normal workload operation, even if the backup says OK.
- Restore only previously active services and timers, avoid hooks that resume after a failed stop or an inconclusive thaw check, and prevent replacement Kubernetes pods while preserving Pulse storage.
- Replication, live cloning and disk imports can freeze guests without a VM lock, so avoid manual guest-agent probes during those operations or during backup, freeze or thaw.
- If Windows guests still lack Proxmox disk readings, use Machines or check inside Windows, keeping existing agents and avoiding guest restarts or forced probes just to recover a reading.
- High memory use and out-of-memory stops are still reported, so stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- After an out-of-memory stop or host lockup, use existing host and Pulse logs privately, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes just to reproduce it.
- If an LXC update stalls during extraction, save the updater output, check free disk space and whether `/tmp` uses RAM, and back up and prepare the manual update before stopping Pulse.
- If a Windows agent update fails with a temporary-file access error, use Agent Doctor with a Pulse HTTPS address Windows trusts, keep endpoint protection on and preserve enrollment.
- Use the installer if the privileged helper needs an update, and manually install the ARMv6 build if an ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- If TrueNAS capacity, Disk I/O or temperatures are still missing, check Storage or Reporting on TrueNAS, and keep the API connection if SCALE blocks the agent installer.
- If the dashboard stalls while Pulse still answers, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on it again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
