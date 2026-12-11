# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse now shows which systems stopped reporting, how old their last readings are and when a collection failed. The stable channel adds Map and standalone VM monitoring, while backup views and delivery logs explain missing results.

## Highlights

- Map now shows hosts, workloads and their network, storage and backup connections on the stable channel.
- Machines → VMs now lists Unraid, Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited team seats, custom app and PDF branding, and a next-business-day support target.

## What's improved

- **Old readings show their age.** Dashboard banners name the affected sources, put those that have never reported first and update ages live.
- **Map keeps details beside the diagram.** The docked inspector shows the selected resource without covering the map, and Hide names also hides names in exports.
- **Charts appear sooner.** Open a Proxmox, Docker or Storage row to find charts closer to the top, with time controls beside the tabs.
- **Workloads adds two View options.** Colour network and disk I/O by throughput or add a searchable QEMU guest-agent version column.
- **Action Review checks for late results.** If the connection drops after an action starts, the open dialog keeps checking for the result without running it again.
- **What’s New adds interactive comparisons.** Releases with screenshots let you switch between highlights, compare before and after, and open the relevant page when a shortcut is available.

## Alerts and notifications

- **Bulk threshold edits stay staged** across refreshes, with invalid warning and critical values flagged before you apply them to VMs, LXCs or Docker containers.
- **Incident timelines stay visible** during refresh, with the last breach shown inline and active durations updating in Alert History.
- **Delivery Activity explains missed notifications** with outcome filters, expandable groups and reasons a message was held, retried or failed.
- **Manual SMTP setup suggests fixes** for common server, port, encryption and recipient errors, with guidance for providers that require an app password.
- **Webhook and Apprise settings catch errors before saving**, and the PagerDuty preset gives its routing key a dedicated field.
- **More destinations are ready to configure**, with public Telegram channel and supergroup usernames and webhook presets for HaloPSA and ConnectWise Manage.

## Disks and storage

- **Storage keeps the last known disk health visible** when collection fails, and pool details flag individual member disks that stopped reporting.
- **Physical Disks shows Standby** when the agent skips a SMART check to leave a sleeping drive asleep, and the updated agent restores SMART support on older Synology systems.
- **Matching sensor labels stay separate** in Machines after an agent update, so drives, memory modules and fans with the same label have their own readings and history.
- **Large NVMe counters preserve SMART readings**, with health, temperature and wear still visible and a label when a counter reaches the reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview names stale clusters and nodes** without marking fresh Proxmox readings stale just because a linked agent stopped reporting.
- **Ceph flags unconfirmed quorum**, and Mail Gateway distinguishes connection failures from incomplete queue counts.
- **Backup Servers keeps the last PBS results** visible and flags unavailable datastore capacity or incomplete history without clearing known job failures.
- **Backup Coverage explains why a guest is unprotected**, and Workloads uses each guest’s own freshness thresholds for its backup status.
- **Replication keeps jobs visible after a failed refresh** and distinguishes a late run from an old schedule whose completion Pulse cannot confirm.
- **Backup settings take effect after an active scan** through a queued follow-up, and editing a PBS connection keeps disabled collectors off.

## TrueNAS, vSphere and Docker

- **TrueNAS SCALE 27 API connections restore Disk I/O and Thermals** for the affected live readings and history.
- **TrueNAS CORE counts whole disks once** and skips their partitions, so empty partition readings no longer blank the host’s Disk I/O total.
- **TrueNAS marks collection errors on affected rows** in Overview, Storage and Protection, and completed replication tasks clear from Running.
- **vSphere names failed vCenter collections** in Overview and the affected tabs, while Health keeps the last readable alarms and offers Retry.
- **Docker shows health and alerts together**, with Applications distinguishing running containers from healthy ones and an Active alerts filter in Containers.
- **Docker checks updates before pulling or stopping containers**, keeps the original until the replacement is healthy and shows failure logs and recovery status when an update fails.

## Install, updates and agents

- **Manual v5 server upgrades work again** on systemd and Proxmox LXC when you use the installer from the v6 release you want, since the old v5 helper ignores version pins.
- **Older Linux agents can upgrade in place** using the installer served by this release, which keeps the saved token and agent ID without hanging on the old binary.
- **The update dialog shows where progress stopped** with the last step and elapsed time, and points low-memory hosts to manual update steps before starting.
- **Update checks can be retried from the banner**, and Pro Docker instructions show where to save the chosen image so future Compose runs keep using it.
- **Host agents report sooner** because slow package checks run in the background, and the Machines Agent column marks reporting agents that have an update available.

## Pulse Pro, AI and hosted

- **Pro shows and enforces its three named seats** under Settings → Security → Users, where admins can clear roles to free a seat.
- **Community Settings shows locked previews** of reports and access controls, and licensed users can open Switch to Pulse Pro from Patrol or Audit.
- **Cloud Companion is available in Preview builds** under Settings → System for Pro and Business users setting up off-site outage webhooks or revocable browser access.
- **Hosted MSP adds self-serve plans in Pulse Account**, and Hosted Pulse can read Proxmox VE and PBS metrics through an outbound monitoring agent without a VPN.
- **Patrol can check model readiness with scheduled scans off**, and the Inbox shows what each run checked, including full filesystems, or why it failed.
- **Custom OpenAI-compatible servers can list their models** with provider-specific IDs and report how much context each model supports.

## Monitoring and service health

- **The dashboard warns when live updates stop** or the first readings never arrive, with Troubleshooting available before the workspace loads.
- **The external watchdog detects more stalls**, including when due polls stop starting or agent reports get stuck, and shows the last heartbeat attempt.
- **Stalled metrics writes raise an alert**, and Diagnostics shows database write health so you can check whether chart data is still being saved.
- **Availability keeps the last check result visible** with its age in Table and Fleet, and offers Retry if history fails to load.
- **Kubernetes names affected clusters** in tabs and active alerts, and makes clear when node readiness or quota usage is unknown.
- **Prometheus shows where monitoring is stuck**, distinguishing overdue polls, timeouts, partial results and unfinished agent reports or notification checks.

## Security

- **The security banner recognises HTTPS through trusted reverse proxies** and shows which checks contribute to the security score.
- **Revoked or replaced agent tokens lose access** to probe secrets and agent removal, with access checked against the host and workspace.
- **Telemetry follows your current privacy setting**, stopping pending reports when you opt out and counting days of Map use without sending your topology when you opt in.
- **Update errors hide temporary download credentials** in the browser, update history and logs.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved**, so leave monitoring stopped if you paused it after either event and do not restart it solely to test this release or a beta.
- **On affected installs, stop Pulse before freeze-enabled backups** and confirm polling has stopped, then independently verify thaw, fresh writes on every covered filesystem and normal workload operation before resuming, even after an OK backup.
- **Restore only Pulse services and timers that were active before the backup**, keep Kubernetes from replacing stopped pods while preserving Pulse storage, and avoid hooks that ignore a failed stop or a failed or unanswered thaw check.
- **Guests can freeze without a VM lock**, so avoid manual guest-agent probes during backups, replication, live cloning, disk imports, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings**, so check Machines or Windows itself, leave existing agents in place and avoid guest restarts or forced probes to recover a reading.
- **High memory use and out-of-memory stops are still reported**, so stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **After an out-of-memory stop or host lockup**, use existing host and Pulse logs, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce it.
- **LXC updates can still stall during extraction**, so save updater output, check disk space and whether `/tmp` is RAM-backed, and back up and stop Pulse before a manual update.
- **Windows agent updates can fail with an access error on a temporary file**, so use Agent Doctor with a Pulse HTTPS address Windows trusts if an update is needed, and keep endpoint protection enabled.
- **Some agents still need manual maintenance**, so run the installer if you need a privileged helper fix, or manually install the ARMv6 build if offered ARMv7, keeping the existing agent ID and enrollment.
- **Some TrueNAS readings can still be missing**, so check capacity or Disk I/O in TrueNAS itself and use the API connection if SCALE blocks the agent installer.
- **If dashboard readings stop advancing while the server still answers**, use Troubleshooting to check polls, agent reports and alerts separately before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
