# Pulse v6.12.0-rc.3 Release Notes

This release candidate follows `v6.12.0-rc.2` on the way to stable `v6.12.0`. Stable `v6.11.1` remains the rollback target.

Pulse v6.12.0 cuts false alerts, makes it easier to spot failed backups and brings recent performance charts closer to the machines you monitor. Patrol can take care of routine checks and scheduled updates, while smaller downloads make Pulse easier to update on low-memory systems.

## Highlights

- Patrol checks all you monitor every five minutes at no AI cost once AI is on, signs in with ChatGPT and schedules Pro updates.
- Proxmox VMs no longer raise memory alerts just because Proxmox counts cached memory as used.
- Docker now shows recent performance charts when you hover over a host or container row.

## What's improved

- **Actions moves into Alerts.** Open Alerts → Actions to review pending approvals and see what Pulse has already done.
- **Give hosts familiar names.** Rename machines and Docker hosts without losing their history or the ability to search by hostname.
- **Hardware sensors are easier to identify.** Proxmox node and Machines details group temperature and fan readings by chip.
- **Choose how charts appear.** View → Row hover lets you control history previews across Proxmox, Docker and vSphere.
- **Availability appears when you need it.** Add your first check in Settings → Availability checks to bring the tab into view.

## Alerts and notifications

- **Brief spikes trigger fewer alerts.** CPU and critical temperature alerts now wait five minutes by default, with existing custom delays preserved.
- **Send warnings separately.** Email, webhook and Apprise destinations can receive warnings alone, leaving critical incidents to another channel.
- **Paused notifications catch up.** Alerts held during quiet hours, snoozes or delivery pauses reach you when notifications resume.
- **Escalations arrive promptly.** A warning that turns critical sends a new notification immediately, without waiting for the next reminder.
- **Find out why a notification is missing.** Delivery Activity filters by destination and explains delays, repeated state changes and timeouts.
- **Webhooks handle large batches better.** Pulse fits messages to provider limits and splits rejected batches so one failure affects fewer alerts.

## Disks and storage

- **Disk usage matches alert readings.** Filesystem tables include reserved space, so the percentage you see agrees with the alert.
- **Storage growth covers the full day.** Growth (24h) shows a dash until enough history is available, and outages leave gaps in charts.
- **Find troubled storage faster.** Attention includes storage with open alerts, and failing ZFS pools appear first.
- **Storage health reflects the right pool.** LVM and btrfs no longer inherit unrelated ZFS faults, and disabled Proxmox storage shows as Disabled.
- **Fewer false disk warnings.** Updated agents skip network-attached NVMe volumes and ignore spare capacity readings that a drive does not support.
- **Linux RAID readings are more accurate.** Pulse avoids counting disk activity twice and clears alerts for arrays you have removed.

## Proxmox, PBS and backups

- **Choose which cluster nodes to monitor.** Settings → Infrastructure lets you include or exclude individual nodes for each Proxmox connection.
- **Maintenance pauses node alerts.** Pulse follows Proxmox maintenance mode automatically while continuing to monitor the node’s VMs and containers.
- **Halted VMs raise critical incidents.** Pulse flags guests stopped by disk errors, internal QEMU errors or a guest operating system panic.
- **Backup failures are easier to spot.** Coverage flags failed backups and verification errors, and explains when Pulse lacks permission to read backup history.
- **PBS catches failed push sync jobs.** Pulse alerts you when a job fails to send backups to another server.
- **Set backup rules per guest.** Individual backup and snapshot alerts work even when the default is off, and you can customise freshness or exclude guests from Coverage.

## TrueNAS, vSphere and Docker

- **TrueNAS readings are more accurate.** Pulse finds disk temperatures on SCALE 25.04 and later and corrects memory, disk and network activity readings.
- **TrueNAS Overview flags service failures.** Stopped services and failed replications stand out, while deliberately read-only datasets stay healthy.
- **vSphere keeps host history and alarms.** Host charts work again, active alarms survive Pulse restarts and activity errors leave the page usable.
- **Docker memory includes shared memory.** Updated agents on older Linux and NAS hosts using cgroup v1 report usage closer to the container’s actual limit.
- **Docker catches more restart loops.** Pulse detects repeated crashes after manual restarts and when containers run out of memory.
- **Interrupted container updates can recover.** Updated agents restore containers left halfway through an update and undo replacements that repeatedly crash.

## Install, updates and agents

- **Community downloads are about one fifth the size.** Updates stage on disk, making in-app upgrades practical again in containers with 1 GB of RAM.
- **Update failures are easier to diagnose.** Pulse checks the new server before switching over and shows failure details in Update History.
- **Installers check that Pulse starts.** Server and agent installers verify startup and ask before reset or uninstall commands delete data.
- **Agent upgrades keep your settings.** Disabled features, custom credentials and Unraid startup commands survive upgrades.
- **TrueNAS SCALE and Windows installs are more reliable.** Agents can install when SCALE blocks execution on `/data`, and Windows verification no longer hangs.

## Pulse Pro, AI and hosted

- **Control Patrol updates more closely.** Update now starts a run immediately, and Patrol watches each target for 15 minutes before continuing or stopping on trouble.
- **Ask Patrol to watch for a problem.** Describe a condition with “Tell me if” and Patrol can raise an alert when it happens.
- **Critical fixes require approval.** Safe auto-fix asks before acting on critical findings, and Docker change locks survive container recreation.
- **More control over AI costs.** Pulse Intelligence adds OpenCode Go support, adjustable reasoning effort and more accurate Gemini usage totals.
- **Hosted accounts show active alerts.** The account portal links directly to open alerts, and Plans & Billing keeps subscription controls visible.

## Monitoring and service health

- **Recent metric history uses about half the RAM.** Pulse also writes less history data to disk, especially on larger installations.
- **Kubernetes explains stuck pods.** Pulse shows why pods are waiting or stuck terminating and stops flagging failed attempts after a Job succeeds.
- **Availability checks give clearer results.** Port timings exclude Pulse’s own delay, and web checks retry with GET before raising an alert.
- **KVM and Unraid stop showing stale memory use.** Machines shows only the VM’s configured size once its last usage reading is five minutes old.
- **Map handles larger installations better.** Host connections stay visible, numbered app instances group together and same-named storage stays separate across clusters.
- **Monitoring stalls are easier to trace.** Pulse logs stalled polls and detects broken dashboard connections more quickly after your computer wakes.

## Security

- **Browser sessions expire after 90 days.** OIDC sign-in must also finish in the same browser that started it.
- **Read-only access reveals fewer secrets.** Pulse masks notification URLs for read-only tokens and requires settings write access for configuration exports.
- **Connection changes require fresh credentials.** Editing a server address asks you to enter its secrets again before Pulse connects.
- **Privacy preferences apply from setup.** Usage reporting respects `DO_NOT_TRACK` and waits until first-run setup is complete.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart monitoring solely to test this release or a beta.
- **Pause Pulse before freeze-enabled backups on affected installations.** Confirm polling has stopped and resume only after checking guest thaw, fresh writes on every backed-up filesystem and normal workloads, even if the backup says OK.
- **Prevent automatic restarts during backup pauses.** Keep replacement Kubernetes pods from starting, preserve Pulse storage and restore only the services and timers that were previously active.
- **Guests can freeze without a VM lock.** Avoid manual guest-agent probes during backups, replication, live cloning, disk imports, freezes and thaws.
- **Some Windows VM disk readings remain unavailable.** Check Machines or Windows directly and avoid restarting guests or agents solely to recover a reading.
- **Elevated memory use and out-of-memory stops remain unresolved.** Upgrade affected systems in stages and compare LXC memory and swap at similar uptime, workload and limits.
- **Preserve logs after memory failures or host lockups.** Keep existing kernel and Pulse logs private, leave paused agents or Patrol off and avoid deliberately reproducing the failure.
- **Older LXC updaters can stall during extraction.** Check disk space and RAM-backed `/tmp`, save the output and prepare a backup and manual update before stopping Pulse.
- **Windows agent updates can still encounter access errors.** Use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some older agents need manual updates.** Use the installer for outdated privileged helpers and choose the ARMv6 build manually if an ARMv6 agent offers ARMv7.
- **Some TrueNAS readings may still be blank.** Check Storage or Reporting directly for missing CORE pool capacity, disk activity or SCALE temperature readings.
- **The dashboard can stall while Pulse still responds.** Use Troubleshooting to confirm fresh polls, agent readings and alert evaluations before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.11.1`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.11.1` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.11.1` and recreate the container.
