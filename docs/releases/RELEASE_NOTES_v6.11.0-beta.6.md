# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings Map and standalone VM monitoring to stable installs. When readings stop, affected pages name the source, show when it last reported and flag failed collections. Backup views explain gaps in coverage, and failed notifications and Docker updates show what went wrong.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on stable installs.
- Machines → VMs now lists Unraid, Libvirt/KVM and XCP-ng guests reported by standalone agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited team seats, app and PDF branding, and a next-business-day support target.

## What's improved

- **Map keeps details beside the diagram.** The docked inspector groups Docker containers under the Proxmox guest that runs them, and Hide names also applies to saved images.
- **Charts appear sooner.** Resource details in Proxmox, Docker and Storage put charts closer to the top and time controls beside the tabs.
- **Workloads adds two View options.** Colour network and disk I/O by throughput or show a sortable, searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog keeps checking for its outcome without running it again.
- **What’s New shows before-and-after views.** When release screenshots are available, use the slider to compare them and open the relevant page from its shortcut.
- **Empty filtered views offer a reset.** Clear filters directly from empty results in Workloads, Storage, Alert Thresholds and platform tables.

## Alerts and notifications

- **Bulk threshold edits stay staged.** Changes for Proxmox VMs, LXCs and Docker containers survive refreshes, and invalid warning or critical values are flagged before you apply them.
- **Alert investigations keep their context.** Incident timelines stay visible during refresh, the last breach appears inline, and active durations update live in History.
- **Delivery Activity explains missed notifications.** Filter by outcome, expand grouped deliveries and see why a message was held, retried or failed before deciding whether to retry.
- **Alert schedules spell out timing.** Quiet days, grouping and escalation delays are easier to check, and rules flag missing or disabled destinations before saving.
- **Notification setup catches common mistakes.** Manual SMTP suggests port and encryption fixes, while Webhook and Apprise forms flag missing fields and invalid settings.
- **More destinations are ready to configure.** Telegram accepts public channel and supergroup usernames, while webhooks add HaloPSA and ConnectWise Manage presets and a dedicated PagerDuty routing key.

## Disks and storage

- **Storage keeps last-known disk health visible.** Pools and Physical Disks flag old readings, and pool details name individual member disks that stopped reporting.
- **Sleeping disks show Standby.** Physical Disks explains when the agent skipped a SMART check to let a drive sleep, and the updated agent restores SMART readings on older Synology systems.
- **Matching sensor labels stay separate.** Update the host agent to keep distinct readings and history for drives, memory modules and fan controllers that share a label.
- **Large NVMe counters preserve SMART readings.** The updated agent keeps health, temperature and wear visible and labels counters that reach the reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview separates failed polls from stale readings.** It names affected clusters and nodes, and fresh VE readings stay current when a linked agent falls behind.
- **Ceph and Mail Gateway show what’s known.** Ceph flags unconfirmed quorum, while Mail Gateway distinguishes connection failures from incomplete queue counts.
- **Backup Servers keeps the last PBS results.** Collection warnings flag unavailable capacity and incomplete history while keeping previously observed job failures visible.
- **Backup Coverage explains protection gaps.** See why a guest is unprotected, and check its backup status in Workloads using that guest’s own freshness thresholds.
- **Replication keeps jobs visible after a failed refresh.** The table distinguishes an overdue run from an old schedule whose completion Pulse cannot confirm.
- **Backup settings survive active scans and connection edits.** Saving scan settings queues a follow-up scan, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS SCALE 27 restores Disk I/O and Thermals.** API connections now read the changed reporting format for the affected live readings and charts.
- **TrueNAS CORE counts whole disks once.** Disk I/O totals skip partitions when their parent disk is listed, so empty partition readings no longer hide the host total.
- **TrueNAS names failed collections on affected rows.** Overview, Storage and Protection flag collection errors, and finished replication tasks clear from Running.
- **vSphere names failed vCenter collections.** Overview and affected tabs identify the source, while Health keeps the last readable alarms and offers Retry.
- **Docker shows confirmed health and active alerts.** Applications distinguishes running containers from healthy ones, and Containers can filter to rows with active alerts.
- **Docker checks in-place updates before pulling or stopping containers.** Pulse keeps the original until the replacement is healthy and shows failure logs and recovery status.

## Install, updates and agents

- **Manual v5 server upgrades work again.** On systemd or Proxmox LXC, use the installer from the v6 release you want, since the old v5 update helper ignores version pins.
- **Older Linux agents can upgrade in place.** Use the agent installer served by this release to keep the existing token and agent ID without hanging on the old binary.
- **The update dialog shows where progress stopped.** It keeps the last step and elapsed time visible, points low-memory hosts to manual steps and offers Retry when update checks fail.
- **Pro Docker instructions keep your chosen image pinned.** Settings shows where to save the image in your Compose project so future runs use it.
- **Host agents send their first readings sooner.** Package checks run in the background, and the Machines Agent column marks reporting agents on older versions.

## Pulse Pro, AI and hosted

- **Pro shows and enforces its three named seats.** Settings → Security → Users shows seat usage and lets admins free seats by clearing roles, while lifetime and grandfathered plans keep unlimited seats.
- **Community Settings previews paid controls.** Find locked reports and access controls in Settings, or open Switch to Pulse Pro from Patrol or Audit when you already have a licence.
- **Cloud Companion is available in Preview builds.** Pro and Business users can set up off-site outage webhooks or revocable browser access under Settings → System.
- **Hosted MSP plans are self-serve.** Pulse Account shows trial or renewal dates and workspace usage, and Hosted Pulse can read Proxmox VE and PBS metrics through an outbound agent without a VPN.
- **Patrol can check model readiness with scheduled scans off.** The Inbox shows what each run covered, including disks nearing capacity, or why it failed.
- **Custom OpenAI-compatible providers can list their models.** Pulse accepts provider-specific model IDs and uses the reported context limits when available.

## Monitoring and service health

- **The dashboard warns when live updates stop or first readings never arrive.** Banners keep the warning visible until updates resume and link to Troubleshooting before the workspace loads.
- **The external watchdog catches more stalls.** It can flag polls that stop progressing or stuck agent reports, and its status shows the last heartbeat attempt.
- **Stalled chart writes raise an alert.** Diagnostics shows database write health, and time limits keep a stuck write from holding up other work indefinitely.
- **Availability keeps the last check result visible.** Table and Fleet show its age beside the last latency or failure, and history offers Retry if loading fails.
- **Kubernetes names clusters with collection problems.** Tabs and active alerts flag affected clusters, and node readiness and quota views distinguish missing readings from measured values.
- **Prometheus shows where monitoring is stuck.** New metrics distinguish overdue polls waiting to start, unfinished PBS backup scans and agent reports still waiting to be applied.

## Security

- **The security banner recognises HTTPS through trusted reverse proxies.** It lists the checks behind the security score so you can see which settings need attention.
- **Agent credentials stay tied to their host and workspace.** Revoked or replaced tokens can no longer retrieve probe secrets or remove an agent.
- **Telemetry stops when you opt out.** Pending reports stop too, and opted-in Map usage counts days of use without sending your infrastructure layout.
- **Update errors hide temporary download credentials.** The browser, update history and logs show the error with private access details removed.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either event, leave it stopped and do not restart it solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups on affected installs.** Confirm polling has stopped, then independently verify thaw, fresh writes on every backed-up filesystem and normal workload operation before resuming, even after an OK backup.
- **Resume only Pulse services and timers that were active before backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks, and prevent replacement Kubernetes pods while preserving Pulse storage.
- **Guests can freeze without a VM lock.** Avoid manual guest-agent probes during backups, replication, live cloning, disk imports, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Check Machines or Windows itself, leave existing agents in place and avoid guest restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after a memory stop or host lockup.** Keep host and Pulse logs private, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with a temporary-file access error.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer for a needed privileged helper fix, or manually install the ARMv6 build if offered ARMv7, keeping the existing agent ID and enrollment.
- **Some TrueNAS readings can still be missing.** Check capacity, Disk I/O or temperatures in TrueNAS itself if they remain blank, and use an API connection if SCALE blocks the agent installer.
- **The dashboard can stall while the server still answers.** If readings stop advancing, use Troubleshooting to check polls, agent readings and alerts separately before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
