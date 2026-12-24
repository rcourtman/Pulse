# Pulse v6.12.0-beta.1 Release Notes

This beta opens the `v6.12.0` candidate line after stable `v6.11.0`, which remains the rollback target.

Pulse v6.12.0 brings ChatGPT Plus and Pro sign-in, zero-token everyday checks and scheduled Pro updates to Patrol, while moving Actions into Alerts and adding warning-only notification routing. Across the dashboard, Proxmox gains node filters and agent-only disk mode, TrueNAS and Docker fix key metric and update gaps, and in-app updates stage safely on disk.

## Highlights

- Patrol now supports ChatGPT Plus and Pro sign-in on self-hosted installs, runs zero-token everyday checks and schedules Pro updates.
- Alerts now includes Actions, adds warning-only destination routing and waits five minutes on CPU and critical temperature alerts.
- Settings → Infrastructure adds Proxmox node include/exclude filters, agent-only disk SMART mode and optional PBS backup verification.

## What's improved

- **Actions moves into Alerts, and Availability waits for a check.** Open Alerts → Actions for approvals and history, and add a first check in Settings → Availability checks to show the Availability tab.
- **Machines and Docker hosts accept custom display names.** Set a friendly name in Machines or Docker host Manage without losing history, while keeping reported hostnames visible and searchable.
- **Node and machine drawers group hardware sensors by chip.** Proxmox node and Machines drawers display native temperature and fan readings by chip, keeping duplicate chips and labels separate.
- **Install Pulse as a web app and keep your scroll position.** Add Pulse cleanly to your phone or desktop home screen, return to your place with Back and get warned before dropping unsaved Settings.
- **Stale metrics dim consistently and problems sort first.** Platform tables and drawers dim old readings, host rows show alert-severity edges, more tables sort by column and offline nodes sort first.
- **Error messages and guides explain what to do next.** Failed logins, pages and reports name the right Settings menus, and updated guides match current setup steps and common errors.

## Alerts and notifications

- **CPU and critical temperature alerts wait five minutes.** Short bursts no longer open noisy alerts, while custom delays still apply and critical memory alerts continue opening right away.
- **Destinations support warning-only severity routing.** Email, webhooks and Apprise can receive warnings without mirroring critical alerts, while resolutions still follow where each alert fired.
- **Inline checks catch Email, Apprise and Webhook mistakes.** Notifications flags blank SMTP servers, URL mismatches and ntfy header conflicts, and new Email setups default to STARTTLS on port 587.
- **Webhooks fit provider limits and split rejected batches.** Built-in templates show real units, fit Discord, Pushover, ntfy, Teams, Mattermost and Gotify caps, and split rejected groups so sibling alerts send.
- **Retries, SMTP headers and maintenance survive restarts.** Failed alerts retry for about 30 minutes across brief outages, SMTP sends valid FQDN headers and restarts honour active maintenance windows.
- **History, Delivery Activity and evaluation stay clean.** History keeps earlier firings of active alerts, Delivery adds destination filters, broken escalations offer fixes and retired RAID or lease runs clear.

## Disks and storage

- **Network-attached NVMe volumes stay out of SMART alerts.** Agents skip TCP, RDMA, Fibre Channel and loopback NVMe targets so zeroed remote health logs stop raising false wear alerts.
- **Linux software RAID no longer double-counts disk I/O.** Hosts with `md` arrays omit array totals when member disks are already reported, restoring accurate read and write rates.
- **Missing disk temperatures no longer plot as 0 °C.** Disk drawers now show no reading instead of a zero-degree line when a drive reports no temperature.
- **Proxmox storage labels disabled and unreadable pools cleanly.** Disabled storage shows as Disabled, unreadable pools stop logging 0 bytes used and LVM or btrfs pools stop inheriting ZFS faults.

## Proxmox, PBS and backups

- **Proxmox adds node filters, agent-only SMART and proxy controls.** Settings → Infrastructure lets you include or exclude cluster nodes, read SMART only from Pulse Agent and pick an agent API proxy.
- **Proxmox VE 9.3 storage types, tokens and setup choices work.** Pulse reads `vm-vol`, `ct-vol` and `nvmeof` storage, follows 9.3 token policy, keeps tokens working on re-run and applies all form options.
- **PBS adds optional verification, lower-access setup and exclusions.** Set per-guest backup freshness or Coverage exclusions, make S3 verification optional and omit storage admin rights when using PBS.
- **Backups, Replication and Ceph match real Proxmox state.** Backups show PBS push sync failures and disabled collectors, Replication names containers cleanly, Ceph handles extra services and DHCP containers show IPs.
- **Proxmox VMs support ignored metrics and TrueNAS ARC memory.** Hide display metrics on appliance VMs without disabling alerts, and use TrueNAS API memory for matched SCALE VMs without an agent.
- **API outage notices and 403 logs stay accurate and quiet.** Infrastructure labels unreachable Proxmox APIs separately from reporting agents, keeps guests listed on cluster hiccups and logs 403s hourly.

## TrueNAS, vSphere and Docker

- **TrueNAS fixes SCALE 25.04+ disk temps, memory units and rates.** Pulse discovers new SCALE temperature graphs, reads SCALE 23.10 to 24.10 memory and CORE or SCALE I/O rates accurately and strips alert HTML.
- **TrueNAS and vSphere surface faults and restore host history.** TrueNAS Overview flags stopped services, failed replications and read-only NFS shares, while vSphere keeps opening on activity errors and restores history.
- **Docker cgroup v1 memory and restart loop alerts are accurate.** Updated agents count shared memory on cgroup v1 (which may raise valid new alerts), catch post-restart and OOM loops and mark unhealthy containers.
- **Container state alerts use plainer wording.** Messages like "exited with code 137" replace older status strings, so update any external filter or automation that matches the previous text.
- **Docker updates roll back crashes and follow agent proxies.** Updates honour stop timeouts, entrypoints and trailing-slash mounts, roll back crash-looping replacements, follow proxy settings and keep operator backups.
- **Docker host re-enrollment and tables stay tidy.** Re-enrolling a unified agent supersedes stale duplicate hosts, Docker alerts use your agent's configured name, volume names fit phones and restarts stop shifting columns.

## Install, updates and agents

- **Software updates enters Preview with one-command APT checks.** Preview builds group pending package and image updates, and Settings → Infrastructure → Package update checks (APT) gives one copyable command per host.
- **In-app updates stage on disk and save results before restarting.** Updates prefer disk over RAM-backed `/tmp`, record completion before restart, mark interrupted runs Failed and show failure causes in Update History.
- **Agent upgrades keep opt-outs and fix Enable remote commands.** Updating with `install.sh` or `install.ps1` preserves `--disable-*` flags, and Enable remote commands on monitoring-only agents now works as admin.
- **Agent Doctor adds certificate options and keeps updates calm.** Agent Doctor matches installer URL and CA certificate controls, guides silent agents to their service and avoids early manual-update warnings.
- **Agents survive hung commands, `noexec` paths and Windows checks.** Stuck commands like `nvidia-smi` no longer stall host reports, TrueNAS SCALE installs work on `noexec` `/data` and Windows fixes an installer verification hang.

## Pulse Pro, AI and hosted

- **Self-hosted Pulse can sign in with a ChatGPT Plus or Pro plan.** Connect your existing ChatGPT plan in Settings → Pulse Intelligence to run Patrol and Assistant without a separate API key or paid API fallback.
- **Patrol adds everyday checks and plain-language alert requests.** With AI on, zero-token Everyday checks run every five minutes (toggle in Patrol settings), and "Tell me if" requests raise ordinary alerts alongside app checks.
- **Pulse Pro lets Patrol schedule host, Docker and LXC updates.** Hand updates on chosen days and hours to Patrol, including updating Debian, Devuan and Ubuntu LXCs from their Proxmox node agent, while Proxmox hosts stay protected.
- **Patrol reasoning effort controls tame thinking models.** Choose a reasoning effort level including `none` in Settings for OpenAI-compatible gateways, Ollama and OpenRouter so thinking models stay within budget.
- **Cloud Companion and hosted Pulse Account refine trials and triage.** Preview builds add a Cloud Companion trial countdown with org-isolated reads, while `/portal` adds active-alert links, pending badges and cleaner mobile Access.

## Monitoring and service health

- **Availability measures port speed accurately and retries with GET.** Port latency drops about 250 ms of Pulse wait time, web checks try GET before alerting, paused checks show Paused and ports stop showing as HTTP errors.
- **Kubernetes reports Job retries, pod reasons and event times.** Retried Jobs count as healthy, stuck pods show `kubectl` reasons, events show last-seen time, down cordoned nodes read NotReady and built-in roles stay tucked away.
- **Idle storage writes drop and stalled broadcasts log their owner.** Pulse skips unchanged SQLite alert checkpoints and idle directory fsyncs, preserves per-collector polling cadence and logs stalled WebSocket builds.
- **Infrastructure Map recognises numbered apps and skips exporters.** Map groups numbered app instances cleanly and stops mislabelling exporters and runners as the applications they serve.

## Security

- **Recovery sessions require reading a local token file.** Starting a recovery session or disabling auth from loopback now requires the owner-readable `.recovery_token` file in Pulse's data directory.
- **Changed passwords stay changed after systemd restarts.** First-time setup stops copying password hashes into a world-readable systemd override, and password changes remove old overrides once saved.
- **Chat alerts keep names plain and lock down the alert queue.** Built-in Slack, Discord, Mattermost and Teams alerts escape resource names against mentions or links, and the alert queue file is owner-readable only.
- **SAML upgrades to `crewjam/saml` v0.6.3 and SSO checks admin rules.** SAML tightens logout, artifact and `InResponseTo` checks, while SSO warns when no group maps to admin or an OIDC Groups Claim is blank.
- **Dependencies and build images include recent security fixes.** Pulse updates `go-jose/v4`, Go module patches and frontend packages alongside refreshed Go 1.26.12 and Node 24 container digests.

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
- The rollback target is stable `v6.11.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.11.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.11.0` and recreate the container.
