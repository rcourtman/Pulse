# Pulse v6.11.0-rc.2 Release Notes

This release candidate follows `v6.11.0-rc.1` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse makes it easier to see which systems stopped reporting and what they last sent. Charts open closer to the top of resource details, backup views explain gaps in coverage, and failed notifications and Docker updates show more detail about what went wrong.

## Highlights

- Map now shows hosts, workloads and their connections on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, app and PDF branding, and a next-business-day support target.

## What's improved

- **Stale readings show their age.** Dashboard banners name the sources that stopped reporting, put sources that have never reported first and update ages live.
- **Map shows where Docker apps run.** When Pulse discovers Docker inside a Proxmox guest, the Map groups its containers under that guest and keeps unhealthy containers visible.
- **Charts appear sooner.** Open a Proxmox, Docker or Storage row to see charts closer to the top, with time controls beside the tabs.
- **Workloads has two new view options.** Colour network and disk I/O by throughput or add a searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog keeps checking for the recorded outcome without running it again.

## Alerts and notifications

- **Bulk threshold edits stay staged.** Edits for Proxmox VMs, LXCs and Docker containers survive refreshes, and invalid values are flagged before you apply them.
- **Alert investigations keep their context.** Refresh an incident timeline without losing what’s already on screen, see the last breach inline and watch active durations update in History.
- **Delivery Activity explains missed notifications.** Filter by outcome, expand grouped alerts and see why a delivery was held, retried or failed.
- **Email setup catches common mistakes.** Manual SMTP offers quick fixes for server, port, encryption and recipient settings, with guidance on app passwords.
- **Webhook and Apprise forms validate settings before saving.** Webhooks flag invalid templates and missing secrets, and the PagerDuty preset exposes its routing key.
- **More destinations are ready to configure.** Telegram accepts public channel and supergroup usernames, and webhook presets cover HaloPSA and ConnectWise.

## Disks and storage

- **Storage keeps last-known disk health visible.** Pools and Physical Disks flag stale readings, and pool details identify member disks that stopped reporting.
- **Matching sensor labels stay separate.** Update the host agent to keep separate readings and history for NVMe drives, memory modules and fan controllers with the same label.
- **Large NVMe counters preserve SMART readings.** The updated agent keeps health, temperature and wear visible and flags counters that reach the reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview names stale clusters and nodes.** Failed polls leave the last readings visible, while fresh Proxmox readings stay current if only the linked agent falls behind.
- **Ceph and Mail Gateway show what’s known.** Ceph marks unknown quorum, and Mail Gateway shows connection faults alongside the last mail and queue readings.
- **Backup Servers keeps the last PBS results.** Capacity, deduplication and job results remain visible during collection failures, with labels for old reports and unread datastores.
- **Backup Coverage explains gaps.** See why a workload is unprotected, whether backup history is incomplete and how each guest’s freshness thresholds affect its backup status.
- **Replication keeps jobs visible after a failed refresh.** The table preserves the last jobs and distinguishes a late run from an old schedule whose completion is unknown.
- **Backup settings survive active scans and connection edits.** Saving scan settings queues a follow-up scan, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS keeps known faults visible.** Overview, Storage and Protection name stale systems, and finished replication tasks clear from the Running list.
- **TrueNAS CORE counts whole disks once.** Live Disk I/O and History skip partition entries when their parent disk is listed, so empty partition graphs no longer blank the host total.
- **vSphere keeps the last readable alarms.** Health flags old alarms and offers Retry, while Hosts, Datastores, Networks and Activity identify affected vCenters.
- **Docker shows health and alerts together.** Applications distinguishes running containers from healthy ones, and Containers can filter to rows with active alerts.
- **Docker blocks unsafe in-place updates early.** Auto-remove, anonymous volumes and shared container networking can stop an update before Pulse pulls an image or stops a container.
- **Failed Docker updates show what happened to the original.** Pulse keeps it until the replacement is healthy and reports recent failure logs and whether recovery succeeded.

## Install, updates and agents

- **Manual v5 server upgrades work again.** On systemd or Proxmox LXC, use the installer from the v6 release you want because the old v5 update helper ignores version pins.
- **Older agent upgrades preserve enrollment.** Use the installer served by this release to upgrade older agents without hanging or losing their saved token and ID.
- **The update dialog shows where progress stopped.** It keeps the last step and elapsed time visible and points low-memory hosts to manual update steps before starting.
- **Update checks can be retried from the banner.** Pro Docker instructions also show where to save the chosen image so future Compose runs keep using it.
- **Host agents report sooner.** Slow package checks run in the background, and agent logs show which steps delayed the first report.

## Pulse Pro, AI and hosted

- **Paid controls are easier to find.** Community Settings shows locked previews for reports and access controls, and licensed users can open Switch to Pulse Pro from Patrol or Audit.
- **Pro shows and enforces its three named seats.** Settings → Security → Users shows usage and lets admins free seats, while lifetime and grandfathered plans keep unlimited seats.
- **Cloud Companion is available in Preview builds.** Pro and Business can set up off-site outage webhooks or revocable browser access in Settings → System → Cloud Companion.
- **Hosted MSP has self-serve plans.** Pulse Account shows the trial or renewal date and client workspace usage, and eligible workspace owners can save branding in Settings.
- **Hosted Pulse can monitor Proxmox VE and PBS without a VPN.** A monitoring-only agent can carry read-only API requests over its outbound connection.
- **Patrol setup works with scheduled scans off.** Configure a provider and check model readiness first, then use the Inbox to see what a run covered or why it failed.
- **Custom OpenAI-compatible providers can list their own models.** Pulse accepts provider-specific model IDs and uses reported context limits when available.

## Monitoring and service health

- **The dashboard says when live updates stop.** It shows the last update time and offers Troubleshooting even if the workspace is still loading.
- **The external watchdog detects more stalls.** It can flag stalled polling or stuck agent reports, and setup validates the URL and hides its saved value.
- **Stalled metrics writes raise an alert.** Diagnostics shows database write health, and time limits keep a stuck write from holding up other work indefinitely.
- **Availability keeps the last check result visible.** Table and Fleet flag stale checks alongside the last latency or failure, and failed history loads offer Retry.
- **Kubernetes names clusters with collection problems.** Tabs distinguish confirmed health from unknown status and show where node readiness or quota data is missing.
- **Prometheus shows where monitoring is stuck.** Metrics distinguish overdue polls, timeouts, partial results and unfinished agent reports or notification checks.

## Security

- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS through the proxy and shows which checks contribute to the security score.
- **Agent access stays tied to the right host and workspace.** Pulse rechecks credentials so revoked or replaced tokens cannot read probe secrets or remove an agent.
- **Telemetry follows your current privacy setting.** Opting out stops pending reports, and opted-in telemetry counts days of Map use via the API, CLI or MCP without sending topology.
- **Update errors hide temporary download credentials.** The browser, update history and logs show the download address with those credentials removed.

## Other improvements

- **Empty filtered views offer a reset.** Workloads, Machines, Availability and platform tables let you clear filters when nothing matches.
- **More controls work with keyboards and screen readers.** Refresh buttons, access settings and platform headings have clearer labels and focus indicators.
- **Machines makes VM and agent controls easier to find.** The host drawer offers View VMs and asks for confirmation before removing an agent.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart it solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups on affected installs.** Confirm polling stopped and resume only after independently verifying thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Restore only what was active before the backup.** Resume only previously active services and timers, avoid hooks that ignore failed stops or failed or unanswered thaw checks, and prevent replacement pods on Kubernetes while keeping Pulse storage.
- **Guests can freeze without a VM lock.** Replication, live cloning and disk imports can freeze guests, so avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use Machines or check inside Windows, keeping existing agents in place and avoiding guest restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Keep host kernel and Pulse logs private, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with an access error on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer for a needed privileged helper fix, or if an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its ID and enrollment.
- **TrueNAS may still have missing readings.** Check TrueNAS Storage or Reporting if CORE lacks capacity or host Disk I/O, or if SCALE 27 leaves Disk I/O and Thermals blank.
- **The dashboard can stall while the server still answers.** If readings stop advancing, use Troubleshooting to check polls, agent readings and alerts separately before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
