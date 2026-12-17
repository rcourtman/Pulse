# Pulse v6.11.0-beta.7 Release Notes

This beta follows `v6.11.0-beta.6` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Map and Machines → VMs graduate to the stable channel in Pulse v6.11.0, alongside the new Pulse Business plan. Across the dashboard, failed polls stand out from quiet stale readings, relative times follow server time, charts open closer to the top, alerts and Docker updates explain failures clearly, and upgraded Linux agents require local opt-in for APT checks.

## Highlights

- Map now shows hosts, workloads, networks, storage and backups and how they connect on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng virtual machines reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF branding, and next-business-day support.

## What's improved

- **Map adds a docked inspector and live expiry cues.** Inspect beside the diagram, group guest Docker apps, clear silent healthy dots after two minutes and flag failed polls.
- **Map opens guests faster and keeps labels clear.** Large installs open guest details sooner, link captions stay clear of tiles, and guest-to-host focus survives refreshes.
- **Relative times stay accurate when browser clocks drift.** Staleness banners, Map, alert snoozes, drawers, watchdog checks and Patrol all follow server time.
- **Charts open closer to the top of resource details.** Expanding a Proxmox, Docker or Storage row puts charts near the top with time controls beside the tabs.
- **Workloads adds I/O rate colours and a QEMU agent column.** Open View to colour disk and network rates, show a searchable QEMU guest-agent column and spot failing nodes.
- **What's New leads with visual previews and page shortcuts.** Browse screenshots in a spotlight filmstrip or Before/Now slider and jump straight to the updated page.
- **The dashboard loads less upfront.** Pulse pre-compresses frontend assets, gzips cached state responses and loads resource detail drawers on demand.

## Alerts and notifications

- **Alerts saves validate across every tab.** Saving checks enabled Email, Apprise and quiet-hours fields, jumps to invalid inputs and flags partial saves.
- **Bulk threshold edits and intent overrides stay in place.** Staged Proxmox and Docker edits survive refreshes, invalid pairs flag inline and saved overrides edit directly.
- **Overrides and maintenance windows protect saved settings.** Failed loads offer Retry, clears confirm, host maintenance suppresses startup alerts and muted PBS servers unmute.
- **Active alerts use plain labels and direct recovery links.** Overview links system alerts to watchdog, backup or storage checks and keeps incident timelines live.
- **Delivery Activity and History explain held and muted alerts.** Filter by failure cause, read suppression reasons, spot Not retried rows, retry rate-limited email and distinguish muted closures.
- **More alert destinations and setup checks work out of the box.** SMTP offers quick fixes, Telegram accepts public usernames, HaloPSA and ConnectWise presets ship and PagerDuty exposes its routing key.

## Disks and storage

- **Storage separates failed polls from stale disk readings.** Pools and Physical Disks keep last-known health visible, mark failed checks and name pool member disks that stopped reporting.
- **Sleeping drives show as Standby without waking.** Physical Disks labels spun-down agent disks as Standby, and updated agents restore no-wake SMART checks on older Synology systems.
- **Matching hardware sensors stay separate.** Updating Pulse and the host agent keeps readings and history distinct for NVMe drives, memory modules and fans sharing a label.
- **Large NVMe counters preserve SMART readings.** Updated agents keep health, temperature and wear visible while flagging counters that reach the reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview separates failed polls from stale nodes.** Banners name affected clusters and nodes, keep last readings visible and keep fresh Proxmox stats current if a linked agent lags.
- **Ceph and Mail Gateway show collection gaps clearly.** Ceph names the node behind retained health and marks unknown quorum, while Mail Gateway flags failed connections and incomplete queues.
- **Backup Servers keeps PBS job failures and capacity gaps visible.** Headers flag unreadable capacity or task history while retaining prior failures, and edits keep disabled collectors off.
- **Backup Coverage explains unprotected workloads and failed polls.** Rows show why guests are unprotected, flag failed checks and colour freshness with each guest's own thresholds.
- **Replication preserves jobs across failed refreshes.** The table keeps the last job list visible and separates failed polls from failed jobs, late runs and old schedules.
- **Cluster temperature checks try every root SSH key within budget.** Peer sensor reads offer both Ed25519 and RSA root keys and stay within the 10-second poll budget.

## TrueNAS, vSphere and Docker

- **TrueNAS restores SCALE 27 metrics and fixes CORE disk totals.** SCALE 27 reads disk I/O and temperatures again, CORE counts each whole disk once and hosts report logical CPU counts.
- **TrueNAS views separate failed polls from stale systems.** Overview, Storage, Services, Apps, VMs, Shares, Protection and Health Alerts name affected systems, and finished replications clear from Running.
- **vSphere flags failed vCenter polls while keeping alarms readable.** Hosts, Datastores, Networks, Activity and Health Signals name affected vCenters, and Health keeps alarms with Retry.
- **Docker keeps inventory whole when registry lookups stall.** Image checks share a time budget so slow registries cannot drop containers, while views separate collection errors, health and alerts.
- **Docker blocks unsafe updates and explains failures.** Pulse stops risky volume or network updates early, keeps the original until its replacement is healthy and shows failure logs or lost agent links.

## Install, updates and agents

- **Upgraded Linux agents require local opt-in for APT checks.** Upgrading turns APT checks off by default until you set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` and restart the agent, with status in Settings → Infrastructure.
- **Manual v5 server upgrades work again.** On systemd and Proxmox LXC, use the Pulse server installer for your target v6 release because the old v5 updater ignores version pins.
- **Agent upgrades preserve enrollment and name token conflicts.** The Linux installer upgrades v5 agents without hanging or losing their ID and token, and reinstall errors name superseded tokens.
- **Windows agent updates handle transient launch blocks.** Updated agents stage `.exe` files and retry brief pre-start access denials while still refusing replacement on persistent blocks.
- **Updates warns low-memory hosts and shows stalls.** The dialog flags low-memory risks upfront, keeps the last step and elapsed time visible on stalls and lets you retry checks from the banner.
- **Host agents report sooner and flag outdated versions.** Opted-in package checks run in the background so first reports arrive faster, logs show slow startup stages and Machines flags older agent versions.

## Pulse Pro, AI and hosted

- **Pro seat limits, billing notices and upgrade paths are clearer.** Settings → Security → Users tracks three Pro seats, billing alerts show payment grace and Community previews paid tabs.
- **Cloud Companion enters Preview builds with a 14-day trial.** Preview installs can try off-site outage webhooks and remote browser access in Settings → System → Cloud Companion via a standalone tier, Pro or Business.
- **Hosted MSP adds self-serve plans and server-synced portal health.** Eligible workspace owners save branding in Settings, while Pulse Account tracks renewals, client usage and server-timed staleness.
- **Hosted Pulse monitors Proxmox VE and PBS without a VPN.** A monitoring-only agent carries read-only Proxmox VE and PBS API requests over its outbound connection.
- **Patrol runs readiness checks while off and lists custom models.** Check providers before scheduling, inspect incomplete scans and disk pressure in Inbox and fetch custom OpenAI-compatible models.

## Monitoring and service health

- **The dashboard warns clearly when live updates stop.** It separates waiting for the first snapshot from stalled updates, keeps the banner visible until recovery and links to Troubleshooting.
- **The external watchdog catches more monitoring stalls.** It reports stalled poll dispatch and wedged agent reports, validates URLs while masking secrets and shows the last heartbeat attempt.
- **Metrics storage cuts database disk writes and flags stalled flushes.** Batches write in key order, new databases use incremental auto-vacuum and stalled writes time out and raise an alert.
- **Live updates, charts and host reports cut server overhead.** Cached projections, lighter WebSocket diffs, direct chart reads and skipping unnecessary host-report lookups reduce allocation churn on larger installs.
- **Availability keeps check freshness and failures in view.** Table and Fleet show each check's age beside its latency or error, and History offers Retry if loading fails.
- **Kubernetes surfaces collection errors across every tab.** Banners name affected clusters, explain node readiness problems and distinguish missing quota readings from measured zero.
- **Scheduler Health and Prometheus pinpoint stuck polling.** Metrics and diagnostics separate overdue polls, stalled dispatch, unfinished PBS scans and queued agent reports without blocking scrapes.

## Security

- **Runtime and web dependencies include recent security fixes.** Pulse builds with Go 1.26.12 and `golang.org/x/net` v0.64.0 alongside updated frontend sanitizers.
- **SSO adds same-host opt-in, timeouts and clear login errors.** Set `PULSE_SSO_TRUSTED_ORIGINS` for HTTPS loopback or Podman providers, time out OIDC calls at 15 seconds and map all OIDC and SAML error codes.
- **Outbound checks block cloud metadata and unsafe imports.** Webhooks, External watchdog, audit webhooks and AI URL fetches refuse metadata addresses and pin IPs, and hosted backup imports check watchdog URLs.
- **Licence, ledger and scheduler routes enforce read scopes.** API tokens now need `settings:read` or `monitoring:read` for billing status, the monitored-system ledger and Scheduler Health.
- **Alerts and theme settings match your session scopes.** Policy editors update Thresholds and Schedule without destination access, read-only sessions inspect them safely and non-admins keep theme and layout local.
- **Patrol, banners and operator controls match session permissions.** Scoped and read-only sessions skip blocked org and Patrol calls, inspect actions read-only and hide unusable Settings, update and remediation links.
- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS terminated at a trusted proxy and lists the individual checks behind your security score.
- **Agent access and update logs keep credentials scoped.** Pulse checks credentials against the requested host and workspace for probe or removal calls, and update errors strip temporary download credentials.
- **Telemetry honours privacy changes immediately.** Turning telemetry off stops pending reports, and optional Map usage counts never send your infrastructure layout.

## Other improvements

- **Machines separates failed agent checks from quiet staleness.** A dedicated banner, row badges and Agent column errors flag collection failures, and searching collection error filters straight to them.
- **Machines puts VM and agent controls within reach.** Host drawers offer a View VMs shortcut and ask for confirmation before removing an agent.
- **Action Review checks for late outcomes automatically.** If the connection drops after an action starts, the open dialog keeps checking for the recorded result instead of repeating it.
- **Empty filtered views offer a one-click reset.** Workloads, Machines, Availability and platform tables let you clear active filters whenever nothing matches.
- **Keyboard and screen-reader navigation covers more controls.** Page headings, zoomed Map focus, refresh buttons, access settings and dialogs have clearer labels, contrast and focus indicators.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped and do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups on affected installs.** Confirm polling stopped (monitoring pauses) and resume only after verifying thaw, fresh writes on every backed-up filesystem and normal workloads, even after an OK backup.
- **Restore only what was active before the backup.** Resume only previously active services and timers, avoid hooks that ignore failed stops or inconclusive thaw checks, and prevent replacement Kubernetes pods while keeping Pulse storage.
- **Guests can freeze without a VM lock.** Replication, live cloning and disk imports can freeze guests, so avoid manual guest-agent probes during these operations, backups, freezes and thaws.
- **Some Windows guests still lack Proxmox disk readings.** Use Machines or check inside Windows directly, keeping existing agents in place and avoiding guest or agent restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops remain unresolved.** Stage upgrades on affected installs and compare LXC memory and swap at similar uptime, workload and limits, keeping samples separate across restarts.
- **Use existing logs after memory stops or host lockups.** Preserve host kernel and Pulse logs privately, leave paused agents or Patrol off, and avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the updater output, check free disk space and whether `/tmp` is RAM-backed, and back up and prepare the manual update before stopping Pulse.
- **Windows agent updates can still fail with an access error.** For a `.tmp` or `.exe` launch denial, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer to update an outdated privileged helper, and manually install the ARMv6 build if an older ARMv6 agent offers ARMv7, preserving its ID and enrollment.
- **TrueNAS may still have missing readings.** Check TrueNAS Storage or Reporting if CORE lacks pool capacity or host Disk I/O, or if SCALE 27 still leaves Disk I/O or Thermals blank.
- **The dashboard can stall while the server still responds.** If readings stop advancing, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
