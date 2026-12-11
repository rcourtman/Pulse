# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings the infrastructure map and standalone VM monitoring to stable installs. Dashboards identify which systems stopped reporting, how old their readings are, and which collections failed. Backup views explain gaps in protection, and failed notifications and Docker updates show what went wrong.

## Highlights

- Map now shows hosts, workloads, and their network, storage, and backup connections on stable installs.
- Machines → VMs now lists Unraid, Libvirt/KVM, and XCP-ng guests reported by Pulse Agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited team seats, app and report branding, and a next-business-day support target.

## What's improved

- **Map keeps the diagram in view.** On wide screens, the side inspector shows what runs on each host, including Docker workloads inside Proxmox guests.
- **Map exports respect Hide names.** Saved images use the current filters and hide identifying details when Hide names is on.
- **Charts are easier to reach.** Proxmox, Docker, and Storage details place charts higher up, with time controls beside the tabs.
- **Workloads adds two View options.** Colour disk and network I/O by throughput or show a searchable, sortable QEMU guest-agent version column.
- **Action Review keeps checking for results.** If the connection drops after an action starts, the open dialog checks for its outcome without running it again.
- **What's New lets you compare changes.** Where screenshots are available, drag the Before and Now slider and use the shortcut to open the relevant page.

## Alerts and notifications

- Bulk threshold edits for Proxmox VMs, LXCs, and Docker containers survive refreshes and flag invalid warning and critical values before you apply them.
- Alert investigations keep the timeline visible during refresh, show the last threshold breach inline, and update active durations live in History.
- Delivery Activity filters by outcome, expands grouped messages, and explains why a notification was held, retried, or failed.
- Alert schedules show quiet days and escalation timing more clearly and flag missing or disabled destinations before you save.
- SMTP, Webhook, and Apprise forms catch common setup errors earlier, and blocked local deliveries point to the allowlist in Webhook Security.
- Telegram accepts public channel and supergroup usernames, and Webhooks adds HaloPSA and ConnectWise PSA presets and a dedicated PagerDuty routing key.

## Disks and storage

- Pools and Physical Disks flag old or failed readings under the current filters, and pool details name member disks that stopped reporting.
- Physical Disks shows sleeping drives as Standby, and the updated agent can read SMART data on older Synology systems without waking sleeping disks.
- Machines keeps separate readings and history for drives, memory modules, and fan controllers that report the same sensor label.
- Large NVMe counters no longer hide SMART health, temperature, or wear readings, and disk details label counters that reach the reporting limit.

## Proxmox, PBS and backups

- Proxmox Overview names affected clusters and nodes, shows the last reading age, and separates failed VE polls from stale data.
- Ceph identifies who collected the last readings and flags unconfirmed quorum, while Mail Gateway distinguishes connection failures from incomplete queue counts.
- Backup Servers flags missing datastore capacity and incomplete PBS history while keeping previously observed job failures visible.
- Backup Coverage explains why a workload is unprotected, and Workloads uses each guest's own freshness thresholds to colour its backup status.
- Replication keeps the last readable jobs after a failed refresh and separates genuinely overdue runs from old schedules whose completion is unknown.
- Saving backup scan settings queues a follow-up if a scan is already running, and editing a PBS connection preserves disabled collectors.

## TrueNAS, vSphere and Docker

- TrueNAS SCALE 27 API connections read the new reporting format for Disk I/O and Thermals, including temperature history.
- TrueNAS CORE counts whole disks once, so empty partition readings no longer hide the host's Disk I/O total when the whole-disk readings are available.
- TrueNAS Overview, Storage, and Protection name failed collections on affected rows, and completed replication tasks clear from Running.
- vSphere identifies vCenters with failed collections, while Health keeps the last readable alarms visible and offers Retry.
- Docker Applications distinguishes running containers from passing health checks, and Containers can filter to rows with active alerts.
- Docker checks for unsafe updates before pulling or stopping containers, keeps the original until its replacement is healthy, and shows failure logs.

## Install, updates and agents

- Manual upgrades from Pulse v5 work again on systemd and Proxmox LXC when you use the installer from the v6 release you want.
- The agent installer served by this release upgrades v5 Linux agents in place without hanging and preserves their agent ID and token.
- Updates shows the last completed step and elapsed time when progress stalls, and offers Retry when the update check fails.
- Host agents send first readings sooner by checking packages in the background, and the Machines Agent column marks reporting agents on older versions.

## Pulse Pro, AI and hosted

- Settings → Security → Users shows and enforces Pro's three named seats, with the option to free a seat by removing a user's roles.
- Community Settings shows locked previews of paid controls, and licensed installs can open Switch to Pulse Pro directly from Patrol or Audit.
- Pulse Account shows hosted MSP trial or renewal dates and workspace usage, and an outbound agent can collect read-only Proxmox VE and PBS metrics without a VPN.
- Patrol lets you check model readiness with scheduled scans off, and its Inbox explains when a run failed, checked nothing, or found a filesystem near capacity.
- Custom OpenAI-compatible providers can list their own model IDs, and Patrol counts tokens from interrupted replies and context retries against its budget.
- In preview builds, Cloud Companion under Settings → System adds off-site outage webhooks and optional browser access through revocable links.

## Monitoring and service health

- The dashboard warns when first readings never arrive or live updates stop, and keeps the warning visible until updates resume.
- The external watchdog detects stalled polling and stuck agent reports, and shows when Pulse last tried to send a heartbeat.
- Diagnostics shows stalled chart writes, which now raise an in-app alert and have a time limit so they can release the database.
- Availability Table and Fleet show the age of the last check beside its latency or failure, and History offers Retry if loading fails.
- Kubernetes names clusters with collection errors, explains node readiness, and distinguishes missing quota readings from a measured zero.
- Prometheus and Scheduler Health show where monitoring is waiting, from overdue polls to unfinished PBS scans and agent reports waiting to be applied.

## Security

- The security banner recognises HTTPS through trusted reverse proxies and lists the checks behind its score.
- Pulse checks that agent credentials still belong to the right host and workspace before granting access to probe settings or agent removal.
- Turning off telemetry stops pending reports, and opted-in Map usage counts days of use without sending your infrastructure layout.
- Update errors hide temporary download credentials in the browser, update history, and logs.

## Known issues

- Guest freezes and unexpected Windows guest restarts remain unresolved, so leave monitoring stopped if you paused it after either event and do not restart it solely to test this release or a beta.
- On affected installs, stop Pulse and confirm polling has stopped before freeze-enabled backups, then resume only after independent checks confirm thaw, fresh writes on every backed-up filesystem, and normal workload operation, even after an OK backup.
- Restore only previously active services and timers, avoid hooks that resume after a failed stop or an unanswered thaw check, and prevent replacement Kubernetes pods while preserving Pulse storage.
- Replication, live cloning, and disk imports can freeze guests without a VM lock, so avoid manual guest-agent probes during these operations or during backup, freeze, or thaw.
- Some Windows guests still lack Proxmox disk readings, so use current readings in Machines or Windows itself, keep existing agents in place, and avoid restarts or forced probes just to recover a reading.
- High memory use and out-of-memory stops are still reported, so stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload, and limits, separately across restarts.
- After an out-of-memory stop or host lockup, use existing host and Pulse logs privately, leave paused agents or Patrol off, and avoid restarts, heap dumps, or GPU load changes solely to reproduce it.
- If an LXC update stalls during extraction, save the updater output, check free space and whether `/tmp` uses RAM, and back up and prepare the manual update before stopping Pulse.
- If a Windows agent update fails with a temporary-file access error, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- Use the installer if the privileged helper needs updating, and manually install the ARMv6 build if an ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- If capacity, Disk I/O, or temperatures are still missing, check TrueNAS itself, and keep using the API connection if SCALE blocks the agent installer.
- If the dashboard stops updating while Pulse still answers, use Troubleshooting to verify fresh polls, agent readings, and alert evaluations before relying on it again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
