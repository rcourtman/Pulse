# Pulse v6.11.0-beta.6 Release Notes

This beta follows `v6.11.0-beta.5` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Map and the Machines VMs tab are out of preview. You can explore how your systems connect, check whether an outage coincided with a backup and see when dashboard readings are out of date. Pulse also makes it easier to find out why an alert never reached you.

## Highlights

- Map now shows how hosts, workloads, networks, storage and backups connect without enabling preview features.
- Proxmox Backup Coverage now compares availability checks before, during and after a guest backup.
- Machines now lists VMs reported by Unraid, Linux libvirt/KVM and XCP-ng agents in the VMs tab.

## What's improved

- **Map remembers your place.** Inspect a resource beside the diagram, then use Back to return to your search, filters and scroll position.
- **Docker containers appear under their hosts.** Map shows containers inside Proxmox guests, including stopped and unhealthy containers.
- **Map exports respect your privacy settings.** Saved images follow your filters and conceal identifying details when Hide names is on.
- **Charts are easier to reach.** Proxmox, Docker and Storage details put charts near the top, with time controls beside the tabs.
- **Workloads has new display options.** Open View to colour disk and network I/O by throughput or add a searchable, sortable QEMU guest agent version column.
- **The dashboard loads less upfront.** Pulse compresses dashboard files and downloads resource details when you open them.

## Alerts and notifications

- Maintenance windows covering a host and its guests now suppress guest and Docker alerts even in the first minutes after Pulse starts.
- Backups and Alerts → Thresholds show muted PBS servers and let you resume normal monitoring, including for servers connected only through the API.
- Alert Thresholds keeps bulk edits across refreshes, flags invalid values and shows which delay applies when you leave a field blank.
- Incident timelines stay visible during refresh, show the last threshold breach and keep active alert durations current in History.
- Delivery Activity lets you filter by outcome, expand grouped notifications and see why Pulse stopped retrying a failed delivery.
- Alert schedules show quiet days and escalation order, and flag missing or disabled notification destinations before you save.
- Telegram accepts public channel and supergroup usernames, while Webhooks adds HaloPSA and ConnectWise presets and a PagerDuty routing key field.

## Disks and storage

- Pools and Physical Disks distinguish failed checks from old readings, and pool details identify member disks that stopped reporting.
- Physical Disks labels sleeping drives as Standby, and updated agents can collect SMART readings on older Synology systems without waking drives.
- Updating Pulse and the host agent keeps readings and history separate for drives, memory modules and fans that share a sensor name.
- Large NVMe error counters no longer hide SMART health, temperature or wear, and disk details flag counters that exceed the reporting limit.

## Proxmox, PBS and backups

- Proxmox Overview names affected clusters and nodes, distinguishes failed checks from stale readings and shows when each source last reported.
- Ceph identifies the node behind the last health reading, its age and whether Pulse can confirm quorum after a failed check.
- Backups flags failed checks on affected rows and in server details, so you can tell when the displayed backup history may be incomplete.
- Backup Servers flags missing PBS capacity and keeps previously reported job failures visible when Pulse cannot read the latest task history.
- Backup Coverage explains why each workload is unprotected, and Workloads colours backup status using each guest’s own freshness thresholds.
- Replication keeps jobs visible after a failed refresh and distinguishes failed checks from failed jobs and overdue runs.
- Mail Gateway flags connection failures and incomplete queue counts so you can tell when the displayed totals are missing data.

## TrueNAS, vSphere and Docker

- TrueNAS SCALE 27 connections can read disk activity and temperatures again, while CORE counts each whole disk once in I/O totals.
- TrueNAS Overview, Storage and Protection identify systems with failed checks, and completed replication tasks clear from Running.
- vSphere identifies vCenters with failed checks, while Health keeps the last available alarms visible and offers Retry.
- Docker Applications distinguishes running apps from those passing health checks, and Containers can filter to rows with active alerts.
- Docker blocks updates that could orphan volume data or disconnect other containers and keeps the original until its replacement passes health checks.
- Docker Containers shows recent logs after a failed update and explains when a lost agent connection prevents updates.

## Install, updates and agents

- Manual upgrades from v5 work again on systemd and Proxmox LXC using the Pulse server installer for your chosen v6 release.
- The Linux agent installer upgrades v5 agents in place without hanging and preserves their existing agent ID and token.
- Settings → System → Updates warns about low memory, shows the last step and elapsed time if progress stalls and lets you retry failed checks.
- Host agents send their first readings sooner by checking packages in the background, and Machines flags agents running older versions.

## Pulse Pro, AI and hosted

- Plans & Billing adds Pulse Business with unlimited seats, custom branding and a next-business-day support target.
- Settings → Security → Users shows and enforces the three named seats on standard Pro plans, and admins can free a seat by removing a user’s roles.
- Cloud Companion enters preview with optional remote browser access to your self-hosted dashboard through an outbound connection.
- Hosted MSP can monitor Proxmox VE and PBS through a read-only outbound Pulse agent connection without requiring a VPN.
- Patrol can check model readiness with scheduled scans off, and its Inbox explains incomplete scans and flags filesystems nearing capacity.
- Custom OpenAI-compatible providers can list their own models, and Patrol counts interrupted replies and retries against its usage budget.

## Monitoring and service health

- The dashboard warns when initial readings never arrive or live updates stop and keeps the warning visible until updates resume.
- The external watchdog can detect stalled polling and stuck agent reports, and its status shows the last heartbeat attempt.
- Stalled metrics writes raise an in-app alert, appear in Diagnostics and time out so other database work can continue.
- Availability Table and Fleet show the age of each check alongside its latency or failure, and History offers Retry if loading fails.
- Kubernetes names clusters with collection errors, explains node readiness problems and distinguishes missing quota readings from zero.
- Scheduler Health and Prometheus show overdue polls, unfinished PBS backup scans and agent reports waiting to be processed.

## Security

- The security banner recognises HTTPS through trusted reverse proxies and lists the individual checks behind your security score.
- Pulse checks that agent credentials belong to the requested host and workspace before allowing access to probe settings or agent removal.
- Turning off telemetry stops pending reports, and optional Map usage statistics exclude the layout of your infrastructure.
- Update errors conceal temporary download credentials in the browser, update history and server logs.

## Known issues

- Guest freezes and unexpected Windows guest restarts remain unresolved, so leave monitoring paused after either event and do not restart it solely to test this beta or release.
- On affected installations, stop Pulse before freeze-enabled backups and confirm polling has stopped, allowing for the loss of monitoring and alerts during the pause.
- Even after a successful backup, keep Pulse stopped until independent checks confirm the guest has thawed, fresh writes work on every backed-up filesystem and workloads run normally.
- Restore only previously active services and timers, avoid automatic restarts after failed stops or inconclusive thaw checks, and prevent replacement Kubernetes pods while preserving Pulse storage.
- Replication, live cloning and disk imports can freeze guests without a VM lock, so avoid manual guest-agent probes during these operations, backups, freezes and thaws.
- If Proxmox lacks Windows guest disk readings, check Machines or Windows directly and avoid restarting guests or agents or forcing probes to recover a reading.
- Elevated memory use and out-of-memory stops remain unresolved, so stage upgrades and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- After a memory-related stop or host lockup, preserve existing kernel and Pulse logs privately, leave paused agents or Patrol off and avoid restarts, heap dumps or GPU load changes to reproduce it.
- If an LXC update stalls during extraction, save the updater output, check free space and whether `/tmp` uses RAM, then back up and prepare the manual update before stopping Pulse.
- If a Windows agent update fails with a temporary-file access error, use Agent Doctor with a trusted Pulse HTTPS address and keep endpoint protection enabled.
- Use the installer to update an outdated privileged helper, and manually install the ARMv6 build if an ARMv6 agent offers ARMv7, preserving its ID and enrollment.
- If the dashboard stalls while the server still responds, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on monitoring again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
