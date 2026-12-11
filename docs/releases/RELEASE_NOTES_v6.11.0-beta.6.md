# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings Map and standalone VM monitoring to the stable channel. Across the dashboard, you can see which systems stopped reporting, how old their last readings are and what went wrong with a backup, notification or Docker update.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF report branding, and a next-business-day support target.

## What's improved

- **Old readings show their age.** Dashboard banners name affected sources, put those that have never reported first and update ages while you watch.
- **Map shows where Docker apps run.** Apps appear under the Proxmox guests that host them, with stopped or unhealthy containers still visible.
- **Map exports follow your view.** Saved images respect active filters, and Hide names also clears open tooltips and removes resource links.
- **Charts are closer to the top.** Open a Proxmox, Docker or Storage row to find charts sooner, with time controls beside the tabs.
- **Workloads adds two View options.** Colour network and disk I/O by throughput or show a sortable, searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog keeps checking for its outcome without running it again.

## Alerts and notifications

- Bulk threshold edits stay staged across refreshes and tabs, and invalid warning or critical values are flagged before saving.
- Incident timelines stay visible during refresh, the last breach appears inline and ongoing durations update in Alert History.
- Delivery Activity lets you filter by outcome, expand grouped alerts and see why a notification was held, retried or failed.
- Manual SMTP setup defaults to STARTTLS on port 587 and suggests fixes for common server, port and recipient errors.
- Webhook and Apprise forms catch invalid settings before saving, and PagerDuty has a dedicated routing-key field.
- Telegram accepts public channel and supergroup usernames, and Webhooks adds presets for HaloPSA and ConnectWise Manage.

## Disks and storage

- Storage Pools and Physical Disks keep last-known health visible during collection failures, and pool details flag member disks with old readings.
- Physical Disks shows Standby when the agent skips a SMART check to leave a sleeping drive asleep.
- Update the host agent to keep separate readings and history for drives, memory modules and fans that share a sensor label.
- Large NVMe lifetime counters no longer hide SMART health, temperature or wear, and Disk Details flags counters at the reporting limit.
- The updated host agent restores SMART readings on older Synology DSM systems while leaving sleeping drives asleep.

## Proxmox, PBS and backups

- Proxmox Overview names affected clusters and nodes, and fresh API readings stay current if only the linked agent falls behind.
- Ceph marks unconfirmed quorum, and Mail Gateway distinguishes failed polls from incomplete queue counts.
- Backup Servers distinguishes unavailable PBS capacity from incomplete history and keeps known job failures visible when history cannot be read.
- Backup Coverage explains why a guest is unprotected, and Workloads uses each guest’s own backup freshness thresholds when colouring its status.
- Replication keeps jobs visible after failed refreshes and distinguishes late runs from old schedules whose completion Pulse cannot verify.
- Saving backup scan settings during a scan queues a follow-up, and editing a PBS connection preserves disabled collectors.

## TrueNAS, vSphere and Docker

- TrueNAS SCALE 27 API connections show live and historical Disk I/O and Thermals again, and Hardware uses the logical CPU count reported by TrueNAS.
- TrueNAS CORE skips partition entries when their parent disk is present, so empty partition readings no longer blank whole-host Disk I/O.
- TrueNAS Overview, Storage and Protection name failed collections while keeping known faults visible, and completed replication tasks leave the Running list.
- vSphere Health keeps the last readable alarms and offers Retry, while Datastores, Networks and Activity distinguish failed collection from old readings.
- Docker Applications shows which containers are running and which pass health checks, and Containers can filter to rows with active alerts.
- Docker blocks unsafe in-place updates before changing containers, keeps the original until its replacement passes checks and shows failure logs and recovery status.

## Install, updates and agents

- Manual v5 server upgrades work again on systemd and Proxmox LXC when you run the installer from the v6 release you want.
- The installer served by this release can upgrade a v5 agent without hanging and keeps its saved token and agent ID.
- The update dialog shows the last step and elapsed time when progress stalls, and points low-memory hosts to manual update steps before starting.
- Host agents send their first report without waiting for slow package checks, and the Machines Agent column marks older versions.

## Pulse Pro, AI and hosted

- Community Settings previews paid controls such as reports and roles, and licensed users can open Switch to Pulse Pro from Patrol or Audit.
- Settings → Security → Users shows usage for Pro’s three named seats and lets admins free a seat by clearing a user’s roles.
- Cloud Companion in Preview builds lets Pro and Business set up off-site outage webhooks and optional browser access under Settings → System.
- Hosted MSP adds self-serve plans in Pulse Account with trial or renewal dates and client workspace usage, plus branding for eligible workspace owners.
- Hosted Pulse can monitor Proxmox VE and PBS without a VPN by sending read-only API requests through a monitoring agent’s outbound connection.
- Patrol lets you check model readiness with scheduled scans off, and its Inbox shows what the latest run covered or why it failed.
- OpenAI-compatible servers can list their own model IDs and tell Pulse how much context each model supports.

## Monitoring and service health

- The dashboard says when the first readings have yet to arrive or live updates have stopped, with Troubleshooting available while the workspace loads.
- The external watchdog can warn when due polls stop starting or agent reports get stuck, and its settings show the last heartbeat attempt.
- Stalled metrics writes raise an alert, and Diagnostics shows database write health so you can spot problems before relying on charts.
- Availability Table and Fleet keep the last latency or failure visible alongside its age, and failed history loads offer Retry.
- Kubernetes names affected clusters in tabs and active alerts, and Nodes and Quotas explain missing readiness or usage data.
- Prometheus shows overdue polls, partial results and unfinished PBS backup scans, with an example alert for polls that stop starting.

## Security

- The security banner accounts for HTTPS through a trusted reverse proxy and shows which checks contribute to your security score.
- Revoked or replaced agent tokens lose access to probe secrets and can no longer authorise agent removal.
- Turning telemetry off stops queued reports, and opted-in Map telemetry counts days of API, CLI or MCP use without sending your topology.
- Update errors remove temporary download credentials from browser messages, update history and logs.

## Other improvements

- What’s New lets you browse available screenshots, compare Before and Now, and jump directly to the featured page.
- Workloads, Machines, Availability and platform tables let you clear filters directly when nothing matches.
- Platform headings, refresh controls and access settings are easier to navigate by keyboard or screen reader.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups on affected setups.** Confirm polling stopped, then resume only after independently verifying thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Resume only previously active services and timers.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks, and prevent replacement pods on Kubernetes while preserving Pulse storage.
- **Guests can freeze without a VM lock.** Avoid manual guest-agent probes during backups, replication, live cloning, disk imports, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Check Machines or Windows itself, keep existing agents in place and avoid guest restarts or forced probes just to recover a reading.
- **High memory use and out-of-memory stops are still reported.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Keep host kernel and Pulse logs private, leave paused agents or Patrol off and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with Access is denied on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need installer maintenance.** Use the installer for a needed privileged helper fix, or manually install the ARMv6 build if an older ARMv6 agent offers ARMv7, keeping its ID and enrollment.
- **Some TrueNAS installs still need a workaround.** Check missing CORE capacity or host Disk I/O in TrueNAS itself, and use the API connection if SCALE blocks the agent installer.
- **The dashboard can stall while the server still answers.** Use Troubleshooting to check polls, agent reports and alert evaluations separately before relying on live readings again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
