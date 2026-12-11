# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse v6.11.0 brings the infrastructure map and standalone VM inventory to stable builds. Across the dashboard, you can see which readings are old, which collections failed and what Pulse last received.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF report branding, and a next-business-day support target.

## What's improved

- **Map explains host warnings.** The side panel stays beside the diagram and shows storage pools and Docker workloads grouped under the Proxmox guest that runs them.
- **Map sharing follows your view.** Saved images respect active filters, and turning on Hide names clears open tooltips and removes resource links.
- **Charts are easier to reach.** Open a Proxmox, Docker or Storage row to find charts near the top, with time controls beside the tabs.
- **Workloads adds two View options.** Colour network and disk I/O by throughput or add a sortable, searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog checks for the outcome without running it again.

## Alerts and notifications

- **Threshold drafts survive refreshes.** Bulk edits stay staged as you move between alert settings tabs, and invalid warning and critical values are flagged before saving.
- **Alert investigations keep their context.** Incident timelines stay visible during refresh, the last breach appears inline and ongoing durations update in History.
- **Delivery Activity explains missed notifications.** See what Pulse sent, held or failed to send, and test destination fixes before retrying entries that keep their original settings.
- **Manual SMTP catches common setup errors.** Email setup defaults to STARTTLS on port 587 and suggests fixes for server, port and recipient settings.
- **Webhook and Apprise forms catch missing settings.** Webhooks check templates and required secrets before saving, and PagerDuty has a dedicated routing-key field.
- **More destinations are ready to configure.** Telegram accepts public channel and supergroup usernames, and Webhooks adds HaloPSA and ConnectWise presets.

## Disks and storage

- **Storage separates collection failures from old readings.** Pools and Physical Disks retain the last reported health, and pool details flag member disks with old readings.
- **Sleeping disks show Standby.** Physical Disks explains why SMART health is unavailable when the agent leaves a drive asleep.
- **Matching sensor labels stay separate.** Update the host agent to keep separate readings and history for drives, memory modules and fans that share a label.
- **Large NVMe counters preserve SMART readings.** The updated agent still reports health, temperature and wear when a lifetime counter reaches the reporting limit.
- **Older Synology HDDs report SMART again.** Update the host agent to restore health readings on older DSM systems while leaving sleeping drives asleep.

## Proxmox, PBS and backups

- **Proxmox Overview names affected clusters and nodes.** Failed polls leave the last readings visible, and fresh API readings stay current when a linked agent falls behind.
- **Ceph and Mail Gateway explain gaps in health data.** Ceph marks unknown quorum, and Mail Gateway distinguishes failed polls from incomplete queue counts.
- **Backup Servers explains gaps in PBS data.** Server headers distinguish unavailable capacity from incomplete history, and known job failures stay visible when history cannot be read.
- **Backup Coverage explains why a guest is unprotected.** It flags incomplete history and applies each guest’s freshness thresholds when showing backup status.
- **Replication keeps jobs visible after a failed refresh.** The table distinguishes late runs from older schedules whose completion Pulse cannot verify.
- **Backup settings survive scans and connection edits.** Changes queue a follow-up scan, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS SCALE 27 shows Disk I/O and Thermals again.** API connections restore live readings and history, and Hardware uses the reported logical CPU count.
- **TrueNAS CORE counts whole disks once.** Live Disk I/O and History skip partitions when the parent disk is present, so empty partition readings leave the host total intact.
- **TrueNAS names failed collections.** Overview, Storage and Protection keep the last reported faults visible, and completed replication tasks leave the Running list.
- **vSphere keeps the last readable alarms.** Health offers Retry, and Datastores, Networks and Activity flag collection failures separately from old readings.
- **Docker shows container health and alerts together.** Applications distinguishes running containers from those passing health checks, and Containers can filter to active alerts.
- **Docker checks in-place updates before changing containers.** Pulse blocks unsafe setups, keeps the original until its replacement passes checks and shows failure logs and recovery status.

## Install, updates and agents

- **Manual v5 server upgrades work again.** On systemd or Proxmox LXC, use the installer from the v6 release you want because the old v5 update helper ignores version pins.
- **v5 agent upgrades preserve enrollment.** Use the installer served by this release to upgrade without the previous hang and keep the agent’s saved token and ID.
- **The update dialog shows where progress stopped.** It keeps the last step and elapsed time visible and points low-memory hosts to manual update steps before starting.
- **Host agents report sooner.** Slow package checks run in the background, and the Agent column on Machines marks agents with an older version.
- **Remote Proxmox VE and PBS monitoring can work without a VPN.** When Pulse cannot reach those APIs directly, a monitoring-only agent carries read-only requests over its outbound connection.

## Pulse Pro, AI and hosted

- **Paid controls are easier to find.** Community Settings previews reports and access controls, and licensed users can open Switch to Pulse Pro from Patrol or Audit.
- **Pro shows and enforces its three named seats.** Settings → Security → Users shows seats in use and lets admins free one by clearing a user’s roles.
- **Cloud Companion is available in Preview builds.** Pro and Business can set up off-site outage webhooks and optional browser access with revocable links under Settings → System.
- **Hosted MSP offers self-serve plans.** Pulse Account shows trial or renewal dates and client workspace usage, and eligible workspace owners can save their own branding.
- **Patrol setup works with scheduled scans off.** Check model readiness during setup, then use the Inbox to see what the latest run covered or why it failed.
- **Compatible AI servers can list their own models.** OpenAI-compatible providers can use their own model IDs and report the context limits Pulse should use.

## Monitoring and service health

- **The dashboard explains missing live data.** It tells you when the first readings have yet to arrive or updates have stopped, with troubleshooting available while the workspace loads.
- **The external watchdog detects more stalls.** It can warn when due polls stop starting or agent reports get stuck, and settings show the last heartbeat attempt.
- **Stalled metrics writes raise an alert.** Diagnostics shows database write health, and time limits keep stuck writes from blocking other work indefinitely.
- **Availability keeps the last check result visible.** Table and Fleet show the last latency or failure alongside its age, and failed history loads offer Retry.
- **Kubernetes identifies collection failures.** Tabs and active alerts name affected clusters, and Nodes and Quotas explain missing readiness or usage data.
- **Prometheus shows where monitoring is stuck.** Metrics expose overdue polls, partial results and unfinished PBS scans, with a ready-to-use rule for polls that stop starting.

## Security

- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS through the proxy and shows which checks contribute to the security score.
- **Agent access stays tied to the right host and workspace.** Revoked or replaced tokens lose access to probe secrets and can no longer authorise agent removal.
- **Telemetry opt-out applies to pending reports.** Turning it off stops queued reports, and opted-in Map telemetry counts days of use without sending your layout.
- **Update errors hide temporary download credentials.** Update history, browser messages and logs show download addresses with those credentials removed.

## Other improvements

- **What’s New can open the page it shows.** When screenshots are available, browse thumbnails, compare Before and Now and jump to the featured page.
- **Empty filtered views offer a reset.** Clear filters directly from Workloads, Machines, Availability and platform tables when nothing matches.
- **Machines brings guest controls into the host drawer.** Open the host’s guest list with View VMs or review a confirmation before removing an agent.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart it solely to test this release or a beta.
- **Pause Pulse before freeze-enabled backups on affected setups.** Confirm polling stopped and resume only after independently verifying thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Restore only previously active services and timers.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks, and prevent replacement pods on Kubernetes while keeping Pulse storage.
- **Guests can freeze without a VM lock.** Avoid manual guest-agent probes during backups, replication, live cloning, disk imports, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Check Machines or Windows itself, keep existing agents in place and avoid restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Keep host kernel and Pulse logs private, leave paused agents or Patrol off and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with an access error on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer for a needed privileged helper fix, or manually install the ARMv6 build if an older ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- **Some TrueNAS installs still need a workaround.** Check missing CORE capacity or Disk I/O in TrueNAS itself, and use the API connection if SCALE blocks the agent installer from running.
- **The dashboard can stall while the server still answers.** Use Troubleshooting to check polls, agent reports and alert evaluations separately before relying on live readings again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
