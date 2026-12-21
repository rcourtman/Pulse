# Pulse v6.11.0-beta.1 Release Notes

This beta opens the `v6.11.0` candidate line after stable `v6.10.0`, which remains the rollback target.

Pulse brings Infrastructure Map and standalone VM monitoring to stable builds. It makes old or missing readings easier to spot across the dashboard and helps you tell which parts of monitoring have recovered after a stall.

## Highlights

- Infrastructure Map is now available in stable builds from the Map tab, with hosts, workloads and their connections in one view.
- Machines → VMs is now available in stable builds for guest inventory reported by standalone agents, including Libvirt/KVM and XCP-ng.
- Plans & Billing now lists Pulse Business with unlimited seats, app and report branding, and a next-business-day support target.

## What's improved

- **Map marks old readings.** A banner distinguishes an estate-wide stall from stale readings in the current view. Tiles with old readings lose their healthy status while known faults stay visible.
- **Machines → VMs separates old shutdowns from confirmed stops.** When its agent stops reporting, a VM last seen shut down moves to Attention and keeps its last reported state.
- **Community Settings shows paid features as locked previews.** Authorized users can find Data & Reports, Roles, Users, Audit Log, Audit Webhooks and Agent Profiles before choosing a plan.

## Alerts and notifications

- **External watchdog keeps the last confirmed status.** Failed or incomplete refreshes preserve the last heartbeat and overdue warning. Interruption details show the stop or last known progress and the restart in UTC.
- **Alert evaluation can continue when logging is slow.** Cleanup, history, policy changes and status updates hold shared locks for less time. Routine polling also skips repeated debug messages about acknowledged and resolved alerts.
- **Active alert recovery writes less data.** Saved recovery state skips changing live metric details, and publishing recently resolved alerts makes fewer copies.

## Disks and storage

- **Storage warns when displayed readings are old.** Pools and Physical Disks show a banner above affected capacity, health, SMART and temperature readings. The banner follows the active filters.
- **Long node names stay readable.** Storage Pools wraps long names in the node menu and selected filter while keeping the clear button visible.
- **Machines keeps same-type sensors separate.** NVMe drives, memory modules and fan controllers with matching sensor labels keep their own readings and history. Use the chip address to tell them apart.

## Proxmox, PBS and backups

- **Proxmox Overview and Mail Gateway flag old readings.** Overview warns about cached VE node and guest data. Mail Gateway warns about old uptime, mail and queue readings.
- **Backup Servers and Mail Gateway show unhealthy connections.** The status beside the server name and in its drawer reflects the reported service health. Backup Servers labels old datastore job results Last report.
- **Ceph clarifies health and monitor counts.** Filter for Unknown and see a warning when displayed readings are stale. The Monitors column shows reported or running monitor counts, with quorum left unconfirmed.
- **Replication keeps jobs visible after a refresh failure.** The table retains the last readable jobs and open details. Stale schedules show the last reported time with completion unconfirmed. Live overdue jobs show how late they are.
- **Backup Coverage explains gaps.** Unprotected workloads show a reason such as Only guest snapshots. The protection totals say Protected at last read when source readings are stale, and known exceptions stay visible.
- **Backup Jobs labels empty history.** A completed read with zero jobs says No jobs recorded. An incomplete read with no results says No outcomes observed.
- **PBS reads node status with less work.** Complete responses are decoded once, and missing CPU or memory measurements still produce an error.

## TrueNAS, vSphere and Docker

- **TrueNAS flags old storage and protection readings.** Overview, Storage and Protection show warnings when TrueNAS collection falls behind, even if a linked agent is online. Previously reported faults stay visible.
- **vSphere health warns about missing or old alarms.** Overview stays available if the separate Health read fails. Retry that read in place and continue to see the alarms from the last readable snapshot.
- **vSphere labels retained inventory.** Hosts show stale power as Last reported. Datastores, Networks and Activity flag old readings, and Networks counts attached VMs separately even when their names match.
- **Docker Applications reports health from containers.** Every container must report running to count as Running normally, and passing health checks are required for Healthy. A banner flags old Compose readings.
- **Docker Containers shows active alerts next to health.** See the highest severity and alert type while keeping the container's health visible. Use Active alerts to filter to affected containers.

## Install, updates and agents

- **Bug reports ask for the existing LXC agent setup.** For missing filesystem readings, include the install profile and whether the privileged helper was already enabled if you know.
- **Agent health stays tied to registered modules.** Status updates for unknown module names stay out of the health report.

## Pulse Pro, AI and hosted

- **Settings → System → Cloud Companion is available in Preview builds.** Pro and Business can use an off-site webhook for outage and recovery alerts, and opt into browser access with revocable links and their normal Pulse login.
- **Patrol setup works while scans are off.** Configure the provider and check model readiness before enabling scheduled scans. Alert-backed items remain visible in the Inbox.
- **An empty Patrol Inbox shows what was checked.** It reports setup, disabled, pending, failed, stale or incomplete coverage. The healthy message requires a fresh check with resource coverage.
- **Patrol uses fewer irrelevant tools and probes.** Tool lists reflect configured integrations and observed resources. A scoped check probes only the guests within its scope.
- **Patrol tracks AI spend during a run.** Budget checks include tokens from interrupted Anthropic streams and context retries, without counting the same usage twice. Estimates use model-specific prompt cache rates where available.
- **Custom OpenAI-compatible servers list their own models.** Pulse accepts unfamiliar model IDs, supports valid buffered replies and uses local context limits where reported. Discovery requires a standard model list and sends no custom gateway headers.
- **Patrol details reflect available evidence.** Findings show protection status when supplied, and saved investigation sessions keep the latest 200 messages after success or failure.

## Monitoring and service health

- **Availability explains which checks need attention.** Table and Fleet label stale results, unknown freshness, and unresolved or ambiguous matches. They keep the last latency or failure and show how many locations are reporting.
- **Kubernetes shows stale readings across all tabs.** Cluster counts separate confirmed healthy nodes, pods and deployments from those needing attention or with unknown health.
- **Kubernetes explains node and quota gaps.** Nodes show why they need attention alongside readiness. Quotas distinguish unreported usage or limits from a measured zero.
- **Proxmox polling and platform alerts can continue during a slow Availability catalog read.** Availability plans its checks separately, and platform alert inputs no longer wait for the scheduler's full connection list.
- **Canceled workers leave due polls queued.** Another worker can pick them up. Routine rescheduling and polling freshness checks also spend less time waiting for shared state.
- **Slow diagnostics hold up less monitoring work.** Agent reports, Docker commands and acknowledgements, dashboard updates, and Proxmox, PBS, Ceph, TrueNAS and vSphere collection can proceed while other work logs a message.
- **Prometheus shows stalls after planning.** A new gauge tracks the oldest cycle still doing work after planning, and planning age includes an Availability planner held up during recovery.
- **Prometheus examples distinguish different outages.** Alerting Help covers missing scrapes, Pulse HTTP 5xx errors, overdue polls and open retry breakers. The rules check scrape freshness so missing data is less likely to look like recovery.
- **Scheduler Health Help makes comparisons safer.** Compare captures within the affected workspace, catch missing connections or unusable snapshots, and distinguish new results and terminal failures from retained entries.
- **Recovery Help checks each affected path.** Compare fresh poll results, agent readings and alert evaluations in the same time window. Machines explains why Last seen can advance as queued reports arrive.
- **Backup scans spend less time holding up other polls.** Proxmox archive writer scans and PBS backup discovery leave more room for unrelated monitoring work.

## Security

- **Pro shows and enforces its three named seats.** Settings → Security → Users shows usage and an upgrade option at the cap. Admins can still edit roles for seated users or remove roles to free a seat.
- **Agent credentials stay with the right host and workspace.** Enrollment, host binding and command-runner rotation recheck current access, reject ambiguous credentials and keep withdrawn credentials from taking over existing sessions.
- **Agent configuration and self-uninstall check current access.** Replaced or revoked tokens cannot read probe secrets or remove an agent using an old session.
- **Proxmox auto-registration preserves concurrent edits.** It rechecks token access, endpoint and TLS settings before saving. Failed attempts preserve the saved connection, and simultaneous PBS registrations avoid duplicates.
- **Credential changes survive reloads and interrupted restores.** Pulse preserves other settings when saving login changes and blocks old tokens when a restored token list is still waiting to load.
- **Settings reject unsafe or oversized files.** Reads reject files that could hang while being opened, and oversized saves preserve the previous configuration.
- **AI requests stay in their own workspace.** If Pulse cannot resolve the requested workspace, Assistant and Patrol stop the request instead of using the default workspace.
- **Telemetry opt-out also stops pending failure reports.** Pulse applies consent through settings changes, imports and reloads. Re-enabling it keeps activity from the opted-out period out of usage totals.
- **Telemetry preview reads without initializing saved state.** It uses an illustrative install ID if needed and counts loaded workspaces and license state. Opted-in telemetry adds aggregate days of topology use via API, CLI or MCP.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling stopped.** Monitoring and alerts pause. Even after an OK backup, resume only after independently confirming thaw, fresh writes on every backed-up filesystem and normal workload operation.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse's persistent storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM or importing disks can freeze a guest. An in-progress read can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Stage upgrades if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep readings separate across restarts or counter resets.
- **Use existing logs after memory stops or host lockups.** Check Proxmox host kernel and Pulse logs privately. Keep affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can stall during extraction.** Keep the last updater output and check free disk space and whether /tmp is RAM-backed. If updating manually, back up first and stop Pulse to free memory. Avoid retrying solely to reproduce the stall.
- **Windows agent updates can fail with Access is denied on a .tmp file.** If an update is needed, use the Agent Doctor command with an HTTPS address Windows trusts. Keep endpoint protection enabled and preserve the agent's enrollment.
- **Agent updates can leave the privileged helper behind.** Use installer maintenance if you need a helper fix. If an old ARMv6 agent offers ARMv7, update manually for ARMv6 and preserve the agent ID and enrollment.
- **Earlier Alert History gaps cannot be recreated.** Keep existing logs and delivery records after a storage failure.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check pool capacity in TrueNAS Storage and whole-host Disk I/O in TrueNAS Reporting. Keep the current API key and permissions.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
