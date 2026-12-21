# Pulse v6.11.0-beta.9 Release Notes

This beta follows `v6.11.0-beta.8` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse v6.11.0 brings Map and Machines → VMs to the stable channel alongside the new Pulse Business plan. Across the dashboard, failed polls stand out from quiet stale readings, relative times follow server time, charts open closer to the top, alerts validate destinations and fit provider limits, updates stage on disk, and upgraded Linux agents require local opt-in for APT checks.

## Highlights

- Map now shows hosts, workloads, networks, storage and backups and how they connect on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng virtual machines reported by standalone agents on the stable channel.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF branding, and next-business-day support.

## What's improved

- **Map adds a docked inspector and live expiry cues.** Inspect beside the diagram, group guest Docker apps, clear expired healthy dots after two minutes and flag failed polls.
- **Map opens guests faster and stays steady on busy setups.** Large installs open guest details sooner, link captions clear tiles and guest connections hold steady across refreshes.
- **Relative times stay accurate when browser clocks drift.** Staleness banners, Map, alert snoozes, drawers, watchdog checks and Patrol all follow server time.
- **Charts open closer to the top of resource details.** Expanding a Proxmox, Docker or Storage row places charts near the top with time controls beside the tabs.
- **Workloads adds I/O rate colours and a QEMU agent column.** Open View to colour disk and network rates by throughput or add a searchable QEMU guest-agent column.
- **What's New leads with visual previews and page shortcuts.** Browse screenshots in a spotlight filmstrip or Before/Now slider and jump straight to the updated page.
- **Install Pulse to your home screen as a web app.** Pulse now serves a web app manifest and icons so phones and desktops install it cleanly instead of saving a plain bookmark.
- **The dashboard loads less upfront.** Pulse pre-compresses frontend assets, gzips cached state responses and loads resource detail drawers on demand.

## Alerts and notifications

- **Inline checks catch Email, Apprise and Webhook setup mistakes.** Alerts → Notifications flags blank SMTP servers, URL mismatches, overwritten ntfy headers and credential re-entry with quick fixes.
- **Webhook templates show real units and fit provider limits.** Built-in templates render alert-type units instead of `%`, and Discord, Slack, PagerDuty, Pushover and ntfy payloads fit size and field limits.
- **SMTP identity and new alert destinations work out of the box.** SMTP sends an FQDN in `EHLO` and `Message-ID` with legacy `AUTH=` support, alongside HaloPSA, ConnectWise, Telegram usernames and PagerDuty routing keys.
- **Delivery logs, rehearsals and schedules speed up triage.** Filter by destination or cause, see Disabled, Removed and Not retried badges, open settings directly and fix broken escalation targets in one click.
- **Bulk threshold edits, overrides and maintenance stay safe.** Staged Proxmox and Docker edits survive refreshes, clears confirm, host maintenance suppresses startup alerts and muted PBS servers unmute.
- **Active alerts use plain labels and direct recovery links.** Overview links system alerts to watchdog, backup or storage checks, respects disk alert pauses and clears retired Linux md RAID alerts.

## Disks and storage

- **Storage separates failed polls from stale disk readings.** Pools and Physical Disks keep last-known health visible, mark failed checks and name pool member disks that stopped reporting.
- **Sleeping drives show as Standby without waking.** Physical Disks labels spun-down agent disks as Standby, and updated agents restore no-wake SMART checks on older Synology systems.
- **Matching hardware sensors stay separate.** Updating Pulse and the host agent keeps readings and history distinct for NVMe drives, memory modules and fans sharing a label.
- **Large NVMe counters preserve SMART readings.** Updated agents keep health, temperature and wear visible while flagging counters that reach the reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview separates failed polls and quiets 403 logs.** Banners name failing clusters and nodes, keep VE stats current if an agent lags, hold bar labels steady and log partial-access node 403s hourly.
- **Ceph and Mail Gateway show collection gaps clearly.** Ceph names the node behind retained health and marks unknown quorum, while Mail Gateway flags failed connections and incomplete queues.
- **Backup Servers adds a snapshot toggle and keeps failures visible.** The PBS editor adds a Backup snapshots checkbox beside Datastores, keeps disabled collectors off on edit and flags unreadable capacity or task history.
- **Backup Coverage adds per-guest freshness controls and failure reasons.** Set per-guest Fresh and Stale Hours in Alerts → Thresholds → Proxmox → Recovery, see why guests are unprotected and flag failed backup checks.
- **Replication preserves jobs across failed refreshes.** The table keeps the last job list visible and separates failed polls from failed jobs, late runs and old schedules.
- **Cluster temperature checks try every root SSH key within budget.** Peer sensor reads offer both Ed25519 and RSA root keys and stay within the 10-second poll budget.

## TrueNAS, vSphere and Docker

- **TrueNAS restores SCALE 27 metrics and fixes CORE disk totals.** SCALE 27 reads disk I/O and temperatures again, CORE counts each whole disk once and hosts report logical CPU counts.
- **TrueNAS views separate failed polls from stale systems.** Overview, Storage, Services, Apps, VMs, Shares, Protection and Health Alerts name affected systems, and finished replications clear from Running.
- **vSphere restores host history and flags failed vCenter polls.** Expanded vSphere hosts load change history again, views name affected vCenters and Health keeps alarms readable with Retry.
- **Docker keeps inventory whole when registry lookups stall.** Image checks share a time budget so slow registries cannot drop containers, views flag collection errors and phone storage tables keep units readable.
- **Docker blocks unsafe updates and explains failures.** Pulse stops risky volume or network updates early, keeps the original until its replacement is healthy and shows failure logs or lost agent links.

## Install, updates and agents

- **Upgraded Linux agents require local opt-in for APT checks.** Upgrading turns APT checks off until you set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` and restart the agent, with status in Settings → Infrastructure.
- **In-app updates stage on disk and show failure causes inline.** Updates prefer disk over a RAM-backed `/tmp`, mark interrupted attempts Failed, warn low-memory hosts and show causes inline in Update History.
- **TrueNAS SCALE agent installs work on noexec systems and survive reboots.** The installer runs its URL check via `/root/bin` when `/tmp` and `/data` are `noexec`, and self-updates sync the stored binary across reboots.
- **Manual v5 server upgrades work again.** On systemd and Proxmox LXC, use the Pulse server installer for your target v6 release because the old v5 updater ignores version pins.
- **Agent upgrades preserve enrollment and name token conflicts.** The Linux installer upgrades v5 agents without hanging or losing their ID and token, and reinstall errors name superseded tokens.
- **Windows agent installs and updates handle verification and launch blocks.** The installer avoids a signature verification hang, and updated agents stage `.exe` files and retry brief pre-start access denials.
- **Host agents report sooner and flag outdated versions.** Opted-in package checks run in the background so first reports arrive faster, logs show slow startup stages and Machines flags older agent versions.

## Pulse Pro, AI and hosted

- **Pro seat limits, billing notices and upgrade paths are clearer.** Settings → Security → Users tracks three Pro seats, billing alerts show payment grace and Community previews paid tabs.
- **Cloud Companion enters Preview builds with a 14-day trial.** Try off-site outage webhooks and remote browser access in Settings → System → Cloud Companion with a trial countdown and org-isolated status reads.
- **Hosted MSP adds self-serve plans, portal alert links and mobile fixes.** Eligible owners save branding in Settings, while Pulse Account adds Active alerts tiles, Open alerts links, Pending badges and a cleaner mobile Access roster.
- **Hosted Pulse monitors Proxmox VE and PBS without a VPN.** A monitoring-only agent carries read-only Proxmox VE and PBS API requests over its outbound connection.
- **Patrol runs readiness checks while off and lists custom models.** Check providers before scheduling, inspect incomplete scans and disk pressure in Inbox and fetch custom OpenAI-compatible models.

## Monitoring and service health

- **The dashboard warns clearly when live updates stop.** It separates waiting for the first snapshot from stalled updates, keeps the banner visible until recovery, logs stalled state builds for diagnosis and links to Troubleshooting.
- **The external watchdog catches more monitoring stalls.** It reports stalled poll dispatch and wedged agent reports, validates URLs while masking secrets and shows the last heartbeat attempt.
- **Metrics and alert storage cut idle disk writes and flag stalled flushes.** Batches write in key order, new databases use incremental auto-vacuum, unchanged alert checkpoints and idle fsyncs are skipped and stalled writes raise an alert.
- **Live updates, charts, host reports and Docker checks cut server overhead.** Cached projections, smaller WebSocket diffs, direct chart reads and lighter agent and Docker checks reduce memory churn on busy installs.
- **Availability keeps check freshness and failures in view.** Table and Fleet show each check's age beside its latency or error, and History offers Retry if loading fails.
- **Kubernetes surfaces collection errors across every tab.** Banners name affected clusters, explain node readiness problems and distinguish missing quota readings from measured zero.
- **Scheduler Health and Prometheus pinpoint stuck polling.** Metrics and diagnostics separate overdue polls, stalled dispatch, unfinished PBS scans and queued agent reports without blocking scrapes.

## Security

- **Runtime and web dependencies include recent security fixes.** Pulse builds with Go 1.26.12 and `golang.org/x/net` v0.64.0 alongside updated frontend sanitizers.
- **SSO adds same-host opt-in, timeouts and clear login errors.** Set `PULSE_SSO_TRUSTED_ORIGINS` for HTTPS loopback or Podman providers, time out OIDC calls at 15 seconds and map all OIDC and SAML error codes.
- **Outbound checks block cloud metadata and unsafe imports.** Webhooks, External watchdog, audit webhooks and AI URL fetches refuse metadata addresses and pin IPs, and hosted backup imports check watchdog URLs.
- **Licence, ledger and scheduler routes enforce read scopes.** API tokens now need `settings:read` or `monitoring:read` for billing status, the monitored-system ledger and Scheduler Health.
- **Alerts, Patrol and dashboard controls match your session scopes.** Policy editors manage thresholds without destination access, scoped sessions hide blocked actions and settings links, and non-admins keep theme and layout local.
- **The security banner recognises trusted reverse proxies.** It accounts for HTTPS terminated at a trusted proxy and lists the individual checks behind your security score.
- **Agent access and update logs keep credentials scoped.** Pulse checks credentials against the requested host and workspace for probe or removal calls, and update errors strip temporary download credentials.
- **Telemetry honours privacy changes immediately.** Turning telemetry off stops pending reports, and optional Map usage counts never send your infrastructure layout.

## Other improvements

- **Machines separates failed agent checks from quiet staleness.** A dedicated banner, row badges and Agent column errors flag collection failures, and searching collection error filters straight to them.
- **Machines puts VM and agent controls within reach.** Host drawers offer a View VMs shortcut, confirm before removing an agent and keep collapsed Unraid rows tidy.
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
- **LXC updates can still stall during extraction.** Upgrades from older versions still use their own updater, so save output, check free disk space and RAM-backed `/tmp`, and back up and prepare the manual update before stopping Pulse.
- **Windows agent updates can still fail with an access error.** For a `.tmp` or `.exe` launch denial, use Agent Doctor with a Pulse HTTPS address Windows trusts and keep endpoint protection enabled.
- **Some agents still need manual maintenance.** Use the installer to update an outdated privileged helper, and manually install the ARMv6 build if an older ARMv6 agent offers ARMv7, preserving its ID and enrollment.
- **TrueNAS may still have missing readings.** Check TrueNAS Storage or Reporting if CORE lacks pool capacity or host Disk I/O, or if SCALE 27 still leaves Disk I/O or Thermals blank.
- **The dashboard can stall while the server still responds.** If readings stop advancing, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
