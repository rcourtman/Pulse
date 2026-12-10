# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse v6.11.0 brings the infrastructure map and standalone VM inventory to stable builds. It keeps the last readings visible when collection fails and gives you more detail when backup checks, notifications or Docker updates go wrong.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF branding, and a next-business-day support target.

## What's improved

- **Map keeps the diagram in view.** The docked inspector shows why a host is flagged and lets you inspect its workloads, networks and storage pools beside the map.
- **Map puts Docker workloads under the guests that run them.** Containers discovered inside a Proxmox VM or LXC appear under that guest without counting their traffic twice.
- **Old readings show their age.** Banners name affected sources, put those that have never reported first and update the time since each last reading.
- **Charts appear sooner.** Open a Proxmox, Docker or Storage row to find charts closer to the top, with time controls beside the tabs.
- **Workloads adds two view options.** Colour network and disk I/O by throughput or add a searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog checks for its recorded outcome without running it again.

## Alerts and notifications

- **Threshold edits stay staged.** Bulk edits survive refreshes, drafts carry across Thresholds, Notifications and Schedule, and invalid warning and critical pairs are flagged inline.
- **Incident details stay visible during refresh.** Alerts shows the last breach inline, and History updates the duration of ongoing incidents as you watch.
- **Delivery Activity explains what Pulse sent.** Filter by outcome, expand grouped alerts and see why a notification was held, retried or failed.
- **Manual SMTP catches setup mistakes.** The form defaults to STARTTLS on port 587 and offers quick fixes for common server, port and recipient errors.
- **Webhook and Apprise forms flag setup gaps.** Webhooks check templates and required secrets before saving, and PagerDuty has a dedicated routing-key field.
- **More destinations are ready to configure.** Telegram accepts public channel and supergroup usernames, and Webhooks adds HaloPSA and ConnectWise presets.

## Disks and storage

- **Storage separates collection failures from old readings.** Pools and Physical Disks keep the last known health visible, and pool details identify member disks with old readings.
- **Matching sensor labels stay separate.** The updated host agent keeps individual readings and history for drives, memory modules and fans that share a label.
- **Large NVMe counters preserve SMART readings.** The updated agent still reports drive health, temperature and wear when a lifetime counter reaches the reporting limit.
- **Older Synology HDDs report SMART again.** Update the host agent to restore health readings on older DSM systems without waking sleeping drives.

## Proxmox, PBS and backups

- **Proxmox Overview names affected clusters and nodes.** Failed polls leave the last readings visible, and fresh API readings stay current when only the linked agent falls behind.
- **Ceph and Mail Gateway explain gaps in health data.** Ceph flags unknown quorum, and Mail Gateway distinguishes failed polls and incomplete queue counts.
- **Backup Servers keeps the last readable PBS results.** Server headers flag unavailable capacity and incomplete backup history separately, even when PBS still answers.
- **Backup Coverage explains gaps.** See why a workload is unprotected, whether its history is incomplete and how its own freshness thresholds affect its status.
- **Replication keeps jobs visible after a failed refresh.** The table distinguishes a late run from an old schedule whose outcome Pulse cannot verify.
- **Backup settings take effect after an active scan.** Saving changes queues a follow-up scan, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS SCALE 27 shows Disk I/O and Thermals again.** The API connection restores live readings and History, and the Hardware card uses the logical CPU count reported by TrueNAS.
- **TrueNAS CORE counts whole disks once.** Live Disk I/O and History skip partition entries when their parent disk is present, so empty partition graphs no longer blank the host total.
- **TrueNAS distinguishes failed collection from old readings.** Overview, Storage and Protection keep the last known faults visible, and finished replication tasks leave Running.
- **vSphere keeps the last readable alarms.** Health offers Retry, and Hosts, Datastores, Networks and Activity name vCenters with failed collection or old readings.
- **Docker distinguishes running from healthy.** Applications uses container health checks to confirm health, and Containers can filter to rows with active alerts.
- **Docker checks in-place updates before changing containers.** Pulse blocks unsafe setups early, keeps the original until its replacement passes checks and reports logs and recovery status on failure.

## Install, updates and agents

- **Manual v5 server upgrades work again.** On systemd or Proxmox LXC, use the installer from the v6 release you want because the old v5 update helper ignores version pins.
- **Older agent upgrades preserve enrollment.** The installer served by this release can upgrade a v5 agent without hanging or losing its saved token and ID.
- **The update dialog shows where progress stopped.** It keeps the last step and elapsed time visible and points low-memory hosts to manual steps before starting.
- **Update checks can be retried from the banner.** Pro Docker instructions also show where to save the chosen image so future Compose runs keep using it.
- **Host agents send their first readings sooner.** Slow package checks run in the background, and agent logs show which steps delayed the first report.

## Pulse Pro, AI and hosted

- **Paid controls are easier to find.** Community Settings previews reports and access controls, and licensed users can open Switch to Pulse Pro from Patrol or Audit.
- **Pro enforces its three named seats.** Settings → Security → Users shows seats in use, and admins can free a seat by clearing a user’s roles.
- **Cloud Companion is available in Preview builds.** Pro and Business can set up off-site outage webhooks or revocable browser access in Settings → System → Cloud Companion.
- **Hosted MSP offers self-serve plans.** Pulse Account shows trial or renewal dates and client workspace usage, and eligible workspace owners can save their own branding.
- **Hosted Pulse can monitor Proxmox VE and PBS without a VPN.** A monitoring-only agent carries read-only API requests over its outbound connection.
- **Patrol setup works with scheduled scans off.** Check model readiness during setup, see what a run covered in the Inbox and choose models listed by custom OpenAI-compatible providers.

## Monitoring and service health

- **The dashboard says when live updates stop.** See the last update time and open Troubleshooting even while the workspace is still loading.
- **The external watchdog detects more stalls.** It can signal when due polls stop starting or agent reports stop going through, and its settings show the last heartbeat attempt.
- **Stalled metrics writes raise an alert.** Diagnostics shows database write health, and time limits keep a stalled write from holding up other work indefinitely.
- **Availability keeps the last check result visible.** Table and Fleet flag old readings alongside the last latency or failure, and failed history loads offer Retry.
- **Kubernetes shows where collection is failing.** Tabs name affected clusters, flag old readings separately and identify missing node readiness or quota data.
- **Prometheus shows where monitoring is stuck.** Metrics expose overdue polls, partial results and unfinished PBS scans, and Help includes a ready-to-use alert for polls that stop starting.

## Security

- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS through the proxy and shows which checks contribute to the security score.
- **Agent access stays tied to its host and workspace.** Pulse rechecks credentials so revoked or replaced tokens cannot read probe secrets or remove an agent.
- **Restoring access credentials requires instance-wide access.** A workspace admin can restore other settings while the destination’s API tokens and SSO settings stay in place.
- **Telemetry opt-out stops pending reports.** When enabled, Map usage telemetry counts days of API, CLI or MCP use without sending your infrastructure layout.
- **Update errors hide temporary download credentials.** The browser, update history and logs show download addresses with those credentials removed.

## Other improvements

- **What’s New can open the page it shows.** For releases with screenshots, browse thumbnails, compare Before and Now and jump directly to the featured page.
- **Empty filtered views offer a reset.** Workloads, Machines, Availability and platform tables let you clear filters when nothing matches.
- **More controls work with keyboards and screen readers.** Refresh buttons, access settings and platform headings have clearer labels and focus indicators.
- **Machines puts VM and agent controls in the host drawer.** Use View VMs to open the host’s guest list, and confirm before removing an agent.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart it solely to test this release or a beta.
- **Freeze-enabled backups need a monitoring pause on affected installs.** Stop Pulse, confirm polling stopped and resume only after independently verifying thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore a failed stop or unconfirmed thaw, and prevent Kubernetes from starting replacement pods while keeping Pulse storage.
- **Guests can freeze without a VM lock.** Replication, live cloning and disk imports can freeze guests, so avoid manual guest-agent probes during those operations or during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Check Machines or Windows itself, keeping existing agents in place and avoiding guest restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Keep host kernel and Pulse logs private, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with an access error on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer for a needed privileged helper fix, or install the ARMv6 build manually if an older ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- **Some TrueNAS installs still need a workaround.** Check CORE capacity or Disk I/O in TrueNAS itself, and use the API connection if SCALE blocks the agent installer at its URL check.
- **The dashboard can stall while the server still answers.** If readings stop advancing, use Troubleshooting to check polls, agent reports and alerts separately before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
