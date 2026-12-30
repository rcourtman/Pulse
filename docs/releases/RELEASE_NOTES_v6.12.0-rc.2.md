# Pulse v6.12.0-rc.2 Release Notes

This release candidate follows `v6.12.0-rc.1` on the way to stable `v6.12.0`. Stable `v6.11.1` remains the rollback target.

Pulse v6.12.0 adds ChatGPT Plus and Pro sign-in, everyday Patrol checks once AI is on and scheduled Pro updates, stops false Proxmox VM cached-memory alerts and moves Actions into Alerts. Docker adds hover history, Proxmox gains node filters, TrueNAS and Docker fix key readings, recent metric history uses half the memory and Community updates shrink for smaller installs.

## Highlights

- Patrol checks all you monitor every five minutes at no AI cost once AI is on, signs in with ChatGPT and schedules Pro updates.
- Proxmox VMs no longer raise memory alerts on cached memory alone, with per-VM status and opt-in in Alerts under Thresholds.
- Alerts now includes Actions, adds warning-only destination routing and waits five minutes on CPU and critical temperature alerts.

## What's improved

- **Actions moves into Alerts, and Availability waits for a check.** Open Alerts → Actions for approvals and history, and add a first check in Settings → Availability checks to show the Availability tab.
- **Hovering a Docker row shows its recent history.** Docker hosts and containers display inline history charts on hover, with a View → Row hover option across Proxmox, Docker and vSphere.
- **Machines and Docker hosts accept custom display names.** Set friendly names in Machines or Docker host Manage without losing history, while keeping reported hostnames visible and searchable.
- **Node and machine drawers group hardware sensors by chip.** Proxmox node and Machines drawers show native temperature and fan readings by chip, and guest History shows memory amounts beside percentages.
- **Pulse runs lighter on large setups and fits phones cleanly.** Lower UI overhead speeds up Alerts, Patrol and live updates, while phones show full host and volume names, keep Save bars in reach and respect reduced motion.
- **Install Pulse as a web app with calmer navigation and clearer errors.** Add Pulse to home screens, keep scroll position on Back, catch unsaved Settings edits, find machines in Ctrl+K and read clearer next steps on errors.

## Alerts and notifications

- **CPU and critical temperature alerts wait five minutes by default.** Short bursts no longer open noisy alerts, while custom delays still apply and critical memory alerts continue opening right away.
- **Destinations support warning-only routing and clearer labels.** Email, webhooks and Apprise can receive warnings alone, while reminders and escalations now state that at the start of headings and subjects.
- **Quiet hours, snoozes, flapping and paused delivery stop dropping alerts.** Quiet hours support every time zone and stay on when saved, held alerts send on resume and recoveries reach ntfy and PagerDuty reliably.
- **Alerts fire once, escalate promptly and close when targets disappear.** Escalating warnings notify right away, per-VM backup overrides work when defaults are off and deleted guests, servers or pods close cleanly.
- **Webhooks fit provider limits, split rejected batches and honour mentions.** Built-in templates show real units, fit Discord, Pushover, ntfy, Teams, Mattermost and Gotify caps, split bad batches and send mentions.
- **Inline checks and Delivery Activity diagnose failures clearly.** Setup catches blank SMTP servers, URL mismatches and ntfy header conflicts, while Delivery Activity filters by destination and explains waits, flapping or timeouts.

## Disks and storage

- **Network-attached NVMe volumes and untracked spares stay out of SMART alerts.** Updated agents skip TCP, RDMA, Fibre Channel and loopback NVMe targets and stop alerting when a drive does not track spare capacity.
- **Linux software RAID stops double-counting I/O and clears retired alerts.** Hosts with `md` arrays omit array totals when member disks report, retired RAID alerts clear automatically and Diagnostics stops waking sleeping drives.
- **Disk usage matches alerts across Linux, macOS and read-only mounts.** Filesystem tables include reserved space to match alerts, macOS reports whole-disk usage again and deliberately read-only mounts stay out of capacity checks.
- **Storage charts and growth figures stay honest across outages.** Growth (24h) shows the full day's change, missing temperatures or offline pools leave gaps instead of 0 and storage with open alerts appears under Attention.
- **Proxmox storage and ZFS status stay distinct and sorted by fault.** Disabled pools show as Disabled, LVM and btrfs stop inheriting unrelated ZFS faults, collapsed groups show stale readings and failing ZFS pools sort first.

## Proxmox, PBS and backups

- **Proxmox VMs stop raising memory alerts on cached memory alone.** Cache-only Proxmox readings no longer alert or trigger Map warnings, with per-VM status and an opt-in switch in Alerts → Thresholds → Proxmox.
- **Settings adds Proxmox node filters, agent-only SMART and proxy controls.** Settings → Infrastructure lets you include or exclude cluster nodes, read SMART only from Pulse Agent and pick an agent API proxy.
- **Proxmox VE 9.3, maintenance mode and agent VM disk I/O work accurately.** Pulse reads `vm-vol`, `ct-vol` and `nvmeof` storage, pauses node alerts during maintenance and uses Pulse Agent disk I/O for VMs with passed-through disks.
- **Proxmox flags QEMU-halted VMs and tolerates brief bad guest counters.** VMs halted by disk I/O, internal or panic faults raise critical incidents, negative memory or uptime reads as zero instead of dropping lists and guest CPU caps at 100%.
- **PBS adds optional verification, fill forecasts and fixed password setup.** Set per-guest freshness or Coverage exclusions, make S3 verification optional, forecast fill times, see push sync failures, omit storage admin rights and finish token setup.
- **Backups, Replication, Ceph and Mail Gateway match real state.** Failed or hidden backups stop reading as Protected or missing, verification failures show clearly, Ceph handles extra services and Mail Gateway reads numeric spam scores.
- **API outages and same-named sites stay separated and quiet.** Unreachable Proxmox APIs report separately from live agents, guest details survive node outages, same-named sites stay distinct and 403 errors log hourly.

## TrueNAS, vSphere and Docker

- **TrueNAS fixes SCALE 25.04+ disk temps, memory and I/O rates.** Pulse finds new SCALE temperature graphs, fixes SCALE 23.10 to 24.10 memory and CORE or SCALE I/O rates, stops double-counting bridges or bonds and strips alert HTML.
- **TrueNAS surfaces real faults without flagging read-only datasets.** Overview flags stopped services, failed replications and read-only NFS shares, shows paused scrubs and disabled tasks clearly and leaves read-only datasets green.
- **vSphere restores host history and handles activity errors.** The vSphere page stays open when activity cannot be read, restores host history and preserves active alarms across Pulse restarts.
- **Docker fixes cgroup v1 memory, crash loops and exit wording.** Updated agents count shared memory on cgroup v1, catch manual-restart and OOM crash loops, show memory amounts beside percentages and use clearer exit messages.
- **Docker updates recover stalled runs and follow agent proxies.** Updated agents restore half-updated containers from older versions, revert crashing replacements, keep names visible while updating and follow agent proxy settings.
- **Docker hosts stay tidy across reinstalls, slow scans and Swarm.** Re-enrolled agents keep their host ID without duplicates, stalled storage scans stop blocking reports, Swarm alerts clear and untagged images still offer updates.

## Install, updates and agents

- **Community updates shrink to a fifth of their size and stage on disk.** Platform archives ship only the server's own agent so 1 GB containers update in-app again, while updates stage on disk and check the new server first.
- **Updates and restores protect data and keep agents connected.** Updates save completion before restarting, show failure causes inline in Update History, block older installs on migrated data and keep agents connected on v5 restores.
- **Installers verify startup and confirm before deleting data.** Server and agent installers check that Pulse actually starts, prompt before `--reset` or `--uninstall` removes data, show full TLS chains and explain install errors.
- **Agent upgrades preserve opt-outs, credentials and revert broken starts.** Upgrades keep `--disable-*` flags, custom v5 credentials, Unraid boot commands and QNAP setups, verify downloads and revert agents that fail to stay up.
- **TrueNAS, Windows, macOS and cloned agents stay reliable.** TrueNAS SCALE installs work on `noexec` `/data`, Windows fixes verification hangs, macOS uninstall stops relaunching, clones stay separate and hung tools stop stalling reports.
- **Agent Doctor and APT check controls are easier to manage.** Agent Doctor matches installer URL and CA options, Enable remote commands works on monitoring-only agents and Settings → Infrastructure offers one-command APT check toggles.

## Pulse Pro, AI and hosted

- **Self-hosted Pulse can sign in with a ChatGPT Plus or Pro plan.** Connect your existing ChatGPT plan in Settings → Pulse Intelligence to run Patrol and Assistant without a separate API key or paid API fallback.
- **Pulse Pro lets Patrol schedule host, LXC and Docker updates.** Choose targets and local hours or run Update now while Patrol updates one at a time, checks for 15 minutes, holds back bad or unbacked-up updates and adds a stop switch.
- **Patrol adds zero-token everyday checks and plain-language watches.** Once AI is on, Everyday checks run every five minutes for failed disks, degraded ZFS pools and unready Kubernetes nodes, while "Tell me if" requests raise alerts.
- **Patrol Safe auto-fix and change locks hold on critical issues and rebuilds.** Safe auto-fix now asks approval on critical findings instead of acting automatically, and container change locks carry over when Docker recreates a container.
- **AI adds OpenCode Go plans, reasoning limits and better cost tracking.** Pulse Intelligence supports OpenCode Go, adds reasoning-effort controls including `none` for thinking models and counts Gemini thinking tokens and cached inputs.
- **Hosted Pulse Account and billing clarify alerts and subscriptions.** The hosted `/portal` view adds active-alert links, pending badges and cleaner phone Access, while Plans & Billing always shows the manage or cancel link.

## Monitoring and service health

- **Recent metric history uses half the memory and writes less to disk.** Compact in-memory samples cut RAM and GC pauses on large estates, while time-clustered blocks, grouped recovery indexes and skipped checkpoints cut SQLite writes.
- **History charts and standalone VMs stop showing misleading readings.** Rollups survive slow-polling sources, Docker hosts chart GPU history, Machines lists hosts with open alerts under Attention and stale KVM or Unraid VM boot memory goes blank.
- **Availability reports true port speed and avoids false HTTP alarms.** Port latency drops about 250 ms of Pulse wait time, web checks retry with GET before alerting, open check alerts survive restarts and paused checks show Paused.
- **Kubernetes reports stuck pod reasons, Job retries and newest events.** Retried Jobs that succeeded no longer flag as failed, stuck or terminating pods show `kubectl` reasons, events sort newest first and down cordoned nodes read NotReady.
- **Map handles large estates cleanly and stops mislabelling exporters.** Infrastructure Map keeps host links visible on larger setups, groups numbered app instances, separates same-named cluster storage and stops mislabelling exporters or runners.
- **Stalled monitoring logs itself and wakes faster after sleep.** Pulse logs stalled polls and WebSocket state builds even without an external watchdog, keeps per-collector cadence and detects dropped browser links within seconds of waking.

## Security

- **Browser sessions cap at 90 days and OIDC stays bound to one browser.** Everyone signs in again at least every 90 days, OIDC finishes only in the browser that started it and OIDC reads groups and emails from userinfo.
- **Proxy roles, recovery sessions and saved passwords tighten access.** Pulse Pro enforces `PROXY_AUTH_ROLE_HEADER` non-admin limits, local recovery requires the `.recovery_token` file and password changes clear old systemd overrides.
- **API tokens and connection edits enforce stricter permissions.** Exports require `settings:write`, read-only tokens see masked alert URLs without audit webhooks, expiring tokens cannot edit SSO and address changes require re-entering secrets.
- **SAML, agent commands and chat alerts harden inputs and files.** SAML upgrades to `crewjam/saml` v0.6.3, commands with `$` outside single quotes ask approval, chat alerts escape names and tokens or alert queues stay private.
- **Privacy defaults respect Do Not Track and first-run setup.** Usage telemetry honours `DO_NOT_TRACK`, sends nothing before first-run setup finishes and Pulse refuses to hide the only remaining sign-in method.
- **Dependencies and container images ship with recent security patches.** Pulse updates `go-jose/v4`, Go modules and frontend packages alongside refreshed Go 1.26.12 and Node 24 container digests.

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
- **TrueNAS may still have missing readings.** Check TrueNAS Storage or Reporting if CORE lacks pool capacity or host Disk I/O, or if SCALE 25.04 or 27 still leaves Disk I/O or Thermals blank.
- **The dashboard can stall while the server still responds.** If readings stop advancing, use Troubleshooting to verify fresh polls, agent readings and alert evaluations before relying on the dashboard again.

## Before you upgrade

- Prerelease Windows Unified Agent binaries are not Authenticode-signed and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.11.1`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.11.1` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.11.1` and recreate the container.
