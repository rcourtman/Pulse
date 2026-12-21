# Pulse v6.11.0-beta.5 Release Notes

This beta follows `v6.11.0-beta.4` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse shows when readings are out of date, which systems stopped reporting and what they last sent. You can open charts sooner from resource rows, spot gaps in backup coverage and see why a notification or Docker update failed.

## Highlights

- Map now shows hosts, workloads and their connections on stable installs.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF branding, and next-business-day support.

## What's improved

- **Stale readings show their age.** Tables, details and banners update ages live, and banners put sources that have never reported first.
- **Map shows where Docker apps run.** Apps appear inside the Proxmox guests that host them, and you can filter to resources that stopped reporting.
- **Charts appear sooner.** Opening a Proxmox, Docker or Storage row brings charts closer to the top and puts time controls beside the tabs.
- **Workloads offers two new view options.** Colour network and disk I/O by throughput or add a searchable QEMU guest-agent version column.
- **Action Review checks for late replies.** If the connection drops, Pulse keeps checking for the recorded result without running the action again.

## Alerts and notifications

- **Threshold edits survive refreshes.** Bulk edits stay staged for VMs, LXCs and Docker containers, with per-metric controls, saved notes and checks for invalid values.
- **Incidents keep their context.** Alerts Overview retains the timeline and last breach during refreshes, and History updates ongoing alert durations live.
- **Delivery Activity explains missed notifications.** Filter by outcome, expand batches and see what was held, retried or failed before deciding whether to retry.
- **Email setup catches common mistakes.** Manual SMTP defaults to STARTTLS on port 587 and offers fixes for mismatched encryption, with recipient and app password guidance.
- **Webhook and Apprise forms check settings before saving.** Webhooks flag invalid templates and missing secrets, and PagerDuty exposes its routing key.
- **Telegram accepts public usernames.** Use an `@username` for a public channel or supergroup alongside the existing option to enter a numeric chat ID.

## Disks and storage

- **Storage keeps last-known disk health visible.** Pools and Physical Disks name stale sources, and pool details flag member disks that stopped reporting.
- **Matching sensor labels stay separate.** Update the host agent to distinguish readings from NVMe drives, memory modules and fan controllers with the same label.
- **Large NVMe counters preserve SMART readings.** The updated agent keeps health, temperature and wear visible and labels counters that hit the reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview names stale clusters and nodes.** Failed polls leave the last readings visible, and an overdue linked agent leaves fresh VE readings current.
- **Ceph and Mail Gateway explain uncertain health.** Ceph identifies unknown quorum, and Mail Gateway shows service faults alongside the last mail and queue readings.
- **Backup Servers keeps the last PBS results.** Capacity, deduplication and job results stay visible during failures, with labels for old reports and unread datastores.
- **Backup Coverage explains gaps.** See why a workload is unprotected, whether job history is incomplete and which guests use their own freshness thresholds.
- **Replication keeps jobs visible during failed refreshes.** Details distinguish a late run from an old schedule whose completion Pulse cannot confirm.
- **Backup settings take effect after an active scan.** Saving changes queues a follow-up scan, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS keeps known faults visible.** Overview, Storage and Protection name stale systems, and completed replication tasks clear from Running.
- **TrueNAS CORE counts whole disks once.** Live Disk I/O and History skip duplicate partition readings, and details explain why a host total is unavailable.
- **vSphere keeps the last readable alarms.** Health marks stale alarms and offers Retry, while Hosts, Datastores, Networks and Activity name affected vCenters.
- **Docker shows confirmed health and active alerts.** Applications distinguishes running containers from healthy ones, and Containers can filter to active alerts.
- **Docker blocks unsafe in-place updates early.** Auto-remove, anonymous volumes and shared container networking can stop an update before it pulls or stops anything.
- **Failed Docker updates show what happened to the original.** Pulse keeps it until the replacement is healthy and shows recent logs and whether recovery succeeded.

## Install, updates and agents

- **Manual v5 server upgrades work again.** For systemd or Proxmox LXC, use the installer from the v6 release you’re installing because the old v5 helper ignores version pins.
- **Older agent upgrades preserve enrollment.** Use the installer served by this release to upgrade older agents without hanging or losing their saved token and ID.
- **The update dialog shows where progress stopped.** It keeps the last step and elapsed time visible and points low-memory hosts to manual update steps before starting.
- **Update checks can be retried from the banner.** Pro Docker instructions show where to save the chosen image in Compose so later runs use it too.
- **Host agents report sooner.** Slow package checks run in the background, while agent logs identify which steps delayed the first report.

## Pulse Pro, AI and hosted

- **Paid settings are easier to find.** Community shows locked previews, and licensed installs can open Switch to Pulse Pro from Patrol or Audit.
- **Pro shows its three named seats.** Settings → Security → Users shows usage and lets admins free a seat, while lifetime and grandfathered plans keep unlimited seats.
- **Cloud Companion is available in Preview.** Pro and Business users can set up off-site outage alerts or revocable remote access under Settings → System → Cloud Companion.
- **Hosted MSP plans are available through self-serve checkout.** The Pulse Account portal shows the chosen tier, trial or renewal date and client workspace usage.
- **Hosted Pulse can monitor Proxmox VE and PBS without a VPN.** A monitoring-only agent can carry read-only API requests over its outbound connection.
- **Patrol setup works with scheduled scans off.** Configure a provider and check model readiness first, then use the Inbox to see what a run checked or why it failed.
- **Custom OpenAI-compatible providers can list their own models.** Pulse accepts provider-specific model IDs and uses reported context limits when available.

## Monitoring and service health

- **The dashboard says when live updates stop.** It shows the last update time, and Troubleshooting is available even while the workspace is loading.
- **The external watchdog catches more stalls.** It can flag stuck polling and agent reports, and its setup checks the URL and masks the saved address.
- **Stalled metrics writes raise an alert.** Diagnostics shows database write health, and writes time out so a stuck operation holds up less work.
- **Availability keeps the last check result visible.** Table and Fleet show stale checks with their last latency or failure, and failed history loads offer Retry.
- **Kubernetes names clusters with collection problems.** Tabs show which nodes, pods and deployments are confirmed healthy and where readiness or quota data is missing.
- **Prometheus shows where collection is stuck.** Metrics distinguish waiting polls, timeouts, partial results and unfinished agent or notification work.

## Security

- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS through the proxy and shows which checks contribute to the security score.
- **Agent credentials stay tied to the right host and workspace.** Revoked or replaced credentials cannot read probe secrets or remove an agent.
- **Telemetry opt-out stops pending failure reports.** The choice survives imports and reloads, and opting back in leaves out activity from the opted-out period.
- **Update errors hide temporary download credentials.** The browser, update history and logs show the download address with those credentials removed.

## Other improvements

- **Empty views offer a reset.** Workloads, Machines, Availability and platform tables let you clear filters when nothing matches.
- **More controls work with a keyboard or screen reader.** Refresh buttons, access settings and platform headings have clearer labels and focus indicators.
- **Machines makes agent controls easier to find.** The host drawer offers View VMs and asks for confirmation before removing an agent.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart it solely to test this release or a beta.
- **Pause Pulse before freeze-enabled backups on affected installs.** Confirm polling has stopped, then resume only after independently checking thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Restore only what was running before the backup.** Resume only previously active services and timers, avoid hooks that ignore failed stops or unanswered thaw checks, and prevent replacement pods without removing Pulse storage on Kubernetes.
- **Guests can freeze without a VM lock.** Replication, live cloning and disk imports can freeze guests, so avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use Machines or check inside Windows, keeping existing agents in place and avoiding guest restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades if pressure rises or readings stop, and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Keep host and Pulse logs private, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the last updater output, check disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with Access is denied on a `.tmp` file.** If you need to update, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer if you need a privileged helper fix, or if an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its ID and enrollment.
- **TrueNAS CORE can still have missing readings.** If Pulse shows unavailable capacity or whole-host I/O, check TrueNAS Storage or Reporting using your existing connection and permissions.
- **A dashboard can stall while the server still answers.** If readings stop advancing, check polls, agent readings and alerts separately in Troubleshooting before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
