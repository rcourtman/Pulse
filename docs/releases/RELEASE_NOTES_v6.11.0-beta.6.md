# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings the infrastructure map and standalone VM inventory to stable builds. The dashboard keeps the last readings visible when collection stops, and backup views, notification logs and Docker updates give clearer reasons when something goes wrong.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF branding, and a next-business-day support target.

## What's improved

- **Map details stay beside the diagram.** The inspector explains host warnings, shows storage pools and groups Docker workloads under the Proxmox guest that runs them.
- **Map sharing respects Hide names.** Hiding names clears resource links and open tooltips, and saved images follow the filters you applied.
- **Old readings show their age.** Dashboard banners name affected sources, put those with no reading time first and update the time since the last reading.
- **Charts appear sooner in resource details.** Open a Proxmox, Docker or Storage row to find charts near the top, with time controls beside the tabs.
- **Workloads adds two options under View.** Colour network and disk I/O by throughput or turn on a sortable, searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog checks for the recorded outcome without running it again.

## Alerts and notifications

- **Threshold edits stay staged.** Bulk changes survive refreshes, drafts carry across alert settings tabs and invalid warning and critical pairs are flagged inline.
- **Alert investigations keep their context.** Timelines stay visible during refresh, the last breach appears inline and ongoing durations update in History.
- **Delivery Activity explains missed notifications.** See what was sent, held or failed, and test destination fixes before retrying entries that keep their original settings.
- **Manual SMTP catches setup mistakes.** The email form defaults to STARTTLS on port 587 and offers quick fixes for common server, port and recipient errors.
- **Webhook and Apprise forms flag setup gaps.** Webhooks check templates and required secrets before saving, and PagerDuty has a dedicated routing-key field.
- **More destinations are ready to configure.** Telegram accepts public channel and supergroup usernames, and Webhooks adds HaloPSA and ConnectWise presets.

## Disks and storage

- **Storage separates collection errors from old readings.** Pools and Physical Disks keep last-known health visible, and pool details flag member disks with old readings.
- **Sleeping disks show Standby.** Physical Disks explains why SMART health is unavailable when the agent leaves a drive asleep.
- **Matching sensor labels stay separate.** Update the host agent to keep individual readings and history for drives, memory modules and fans that share a label.
- **Large NVMe counters preserve SMART readings.** The updated agent still reports drive health, temperature and wear when a lifetime counter reaches the reporting limit.
- **Older Synology HDDs report SMART again.** Update the host agent to restore health readings on older DSM systems while leaving sleeping drives asleep.

## Proxmox, PBS and backups

- **Proxmox Overview names affected clusters and nodes.** Failed polls leave the last readings visible, and fresh API readings stay current when a linked agent falls behind.
- **Ceph and Mail Gateway explain gaps in health data.** Ceph flags unknown quorum, and Mail Gateway distinguishes failed polls from incomplete queue counts.
- **Backup Servers flags gaps in PBS data.** Headers distinguish unavailable capacity from incomplete history, and known job failures stay visible if task history cannot be read.
- **Backup Coverage explains gaps in protection.** See why a workload is unprotected, whether its history is incomplete and how its freshness thresholds affect its status.
- **Replication keeps jobs visible after a failed refresh.** The table distinguishes late runs from older schedules whose completion Pulse cannot verify.
- **Backup settings take effect after an active scan.** Saving changes queues a follow-up scan, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS SCALE 27 restores Disk I/O and Thermals.** The API connection shows live readings and history again, and Hardware uses the reported logical CPU count.
- **TrueNAS CORE counts whole disks once.** Live Disk I/O and History skip partitions when their parent disk is present, so empty partition readings leave the host total intact.
- **TrueNAS shows collection errors on affected rows.** Overview, Storage and Protection retain last-known faults, and completed replication tasks leave the Running list.
- **vSphere keeps the last readable alarms.** Health offers Retry, and Datastores, Networks and Activity flag collection errors separately from old readings.
- **Docker shows health and alerts together.** Applications distinguishes running containers from those passing health checks, and Containers can filter to active alerts.
- **Docker checks in-place updates before changing containers.** Pulse blocks unsafe setups, keeps the original until its replacement passes checks and shows failure logs and recovery status.

## Install, updates and agents

- **Manual v5 server upgrades work again.** On systemd or Proxmox LXC, use the installer from the v6 release you want because the old v5 update helper ignores version pins.
- **Older agent upgrades preserve enrollment.** Use the installer served by this release to upgrade a v5 agent without hanging or losing its saved token and ID.
- **The update dialog shows where progress stopped.** It keeps the last step and elapsed time visible and points low-memory hosts to manual update steps before starting.
- **Update checks can be retried from the banner.** Pro Docker instructions show where to save the chosen image so future Compose runs keep using it.
- **Host agents send their first readings sooner.** Slow package checks run in the background, and logs show which steps delayed the first report.
- **Remote Proxmox and PBS monitoring works without a VPN.** When Pulse cannot reach their APIs directly, a monitoring-only agent carries read-only polls over its outbound connection.

## Pulse Pro, AI and hosted

- **Paid controls are easier to find.** Community Settings previews reports and access controls, and licensed users can open Switch to Pulse Pro from Patrol or Audit.
- **Pro shows and enforces its three named seats.** Settings → Security → Users shows seats in use, and admins can free a seat by clearing a user's roles.
- **Cloud Companion is available in preview builds.** Settings → System → Cloud Companion offers off-site outage webhooks and optional browser access with revocable links.
- **Hosted MSP offers self-serve plans.** Pulse Account shows trial or renewal dates and client workspace usage, and eligible workspace owners can save their own branding.
- **Patrol setup works with scheduled scans off.** Check model readiness during setup, then open the Inbox to see what the latest run covered or why it failed.
- **Custom OpenAI-compatible servers list their own models.** Model setup accepts provider-specific IDs and uses local context limits when the server reports them.

## Monitoring and service health

- **The dashboard says when live updates stop.** See the last update time and open Troubleshooting even while the workspace is still loading.
- **The external watchdog detects more stalls.** It can signal when due polls stop starting or agent reports get stuck, and settings show the last heartbeat attempt.
- **Stalled metrics writes raise an alert.** Diagnostics shows database write health, and time limits keep stuck writes from blocking other work indefinitely.
- **Availability keeps the last check result visible.** Table and Fleet flag old readings alongside the last latency or failure, and failed history loads offer Retry.
- **Kubernetes shows where collection is failing.** Tabs name affected clusters, flag old readings separately and identify missing node readiness or quota data.
- **Prometheus shows where monitoring is stuck.** Metrics expose overdue polls, partial results and unfinished PBS scans, with a ready-to-use rule for polls that stop starting.

## Security

- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS through the proxy and shows which checks contribute to the security score.
- **Agent access stays tied to its host and workspace.** Revoked or replaced tokens lose access to probe secrets and can no longer authorize agent removal.
- **Restoring credentials requires instance-wide access.** Workspace admins can restore other settings while the destination's API tokens and SSO settings stay in place.
- **Telemetry follows your privacy setting.** Opting out stops pending reports, and opt-in Map telemetry counts days of API, CLI or MCP use without sending your layout.
- **Update errors hide temporary download credentials.** Update history, browser messages and logs show download addresses with those credentials removed.

## Other improvements

- **What's New can open the page it shows.** When screenshots are included, browse thumbnails, compare Before and Now and jump to the featured page.
- **Empty filtered views offer a reset.** Workloads, Machines, Availability and platform tables let you clear filters when nothing matches.
- **Machines puts VM and agent controls in the host drawer.** Use View VMs to open the host's guest list, or review a confirmation before removing an agent.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart it solely to test this release or a beta.
- **Pause Pulse before freeze-enabled backups on affected setups.** Confirm polling stopped and resume only after independently verifying thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Restore only previously active services and timers.** Avoid hooks that ignore failed stops or unconfirmed thaw, and prevent replacement pods on Kubernetes while keeping Pulse storage.
- **Guests can freeze without a VM lock.** Avoid manual guest-agent probes during replication, live cloning, disk imports, backups, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Check Machines or Windows itself, keep existing agents in place and avoid restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Keep host kernel and Pulse logs private, leave paused agents or Patrol off and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with an access error on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer for a needed privileged helper fix, or install the ARMv6 build manually if an older ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- **Some TrueNAS installs still need a workaround.** Check missing CORE capacity or Disk I/O in TrueNAS itself, and use the API connection if SCALE blocks the agent installer at its URL check.
- **The dashboard can stall while the server still answers.** Use Troubleshooting to check polls, agent reports and alerts separately before relying on live readings again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
