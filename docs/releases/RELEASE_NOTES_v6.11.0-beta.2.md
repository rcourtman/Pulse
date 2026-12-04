# Pulse v6.11.0-beta.2 Release Notes

This beta follows `v6.11.0-beta.1` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

The Infrastructure Map and standalone VM inventory are now available on the stable channel. Across the dashboard, Pulse keeps last-known readings visible and makes it clearer when collection has fallen behind. Polling, alerts and agent reports are also less likely to hold each other up.

## Highlights

- Map now shows hosts, workloads and their connections on the stable channel.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on the stable channel.
- Plans & Billing now lists Pulse Business with unlimited seats, branded dashboards and reports, and next-business-day support.

## What's improved

- **Map distinguishes stale readings from current faults.** A banner says whether the stall affects the whole estate or just what you’re viewing. Stale tiles lose their healthy status, and known faults stay visible.
- **Map shows where Docker workloads actually run.** Docker detected inside a Proxmox guest appears on that guest’s node. A matching single app can share the guest’s tile, with ports and routes retained. Unhealthy or stopped containers still get their own tile.
- **Map is easier to read in short windows.** Short host cards stack beside tall ones, connection lines are simpler, and the page can scroll to keep labels readable. Compact names up to eight checks, and the traffic summary names the busiest resource.
- **Map responds faster on busy installs.** Layout and filter controls redraw less, live refreshes preserve hover and click targets, and only the twelve busiest tiles pulse. The legend and tile details stay in view on larger screens.
- **Machines keeps last-known agent readings in context.** Stale VMs last seen shut down move to Attention. Drawers label old metrics and temperatures as last known, while a stalled Docker or Availability source leaves a healthy agent reading current.
- **Workloads can colour I/O values by rate.** Open View → I/O values → By rate to colour each network and disk throughput value by its own speed. Outliers is still available.

## Alerts and notifications

- **The external watchdog detects stalled polling.** It can signal failure when all active polling stops making progress. One stuck target leaves the watchdog healthy when other targets are still completing polls, even on a slow schedule.
- **Watchdog status survives an incomplete refresh.** The last confirmed heartbeat and overdue warning stay visible. The interruption shows when Pulse stopped or last made progress, and when it restarted, in UTC.
- **Local webhooks deliver to allowlisted loopback addresses.** A `localhost` URL can reach `127.0.0.1` even when DNS also returns `::1`. Add `::1` under Webhook Security for an IPv6-only receiver.
- **Alerting Help explains delivery failures.** See which causes retry automatically and what to check before retrying retained deliveries. Webhooks Help also explains built-in Telegram formatting and the limits for custom templates.
- **Slow logging holds up less alert work.** Evaluation and history reads can carry on during cleanup, policy changes and recovery logging. Routine checks also skip repeated debug messages about acknowledged or resolved alerts.
- **Alert recovery writes less data.** Checkpoints skip changing live metric details, and publishing recent resolutions makes fewer copies. Earlier Alert History gaps remain unrecoverable, so keep existing logs and delivery records after a storage failure.

## Disks and storage

- **Storage flags old pool and disk readings.** Pools and Physical Disks show a warning for affected rows under the current filters. Disk warnings identify stale collection while keeping last-known SMART and temperature values and known faults visible.
- **Pool details flag stale member disks.** Worth checking names linked disks with old readings even when the pool itself is current. Each affected disk also shows its last-known status.
- **Long node names fit in the Storage Pools filter.** The dropdown and selected value wrap while keeping the clear button visible.
- **Matching sensor labels stay separate in Machines.** Update the server and host agent to distinguish sensors by chip address. New readings from separate NVMe drives, memory modules or fan controllers get separate history. Earlier samples can still be mixed.
- **Large NVMe counters no longer wipe out SMART readings.** The updated agent keeps health, temperature, wear and media-error warnings. Disk details mark capped counters as At or above reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview flags stalled or failed collection.** Node and guest readings stay visible with a warning. Pulse checks which source fell behind so a stale linked agent does not make a current VE connection look stale.
- **Mail Gateway shows health and collection errors.** The table and drawer flag retained uptime, mail and queue readings and show error details. Search again finds agent and identity hostnames alongside stale and error terms.
- **Ceph clarifies health and monitor counts.** Filter for Unknown or search for stale data. Old cluster and service readings are marked, and the Monitors column distinguishes reported or running monitors from confirmed quorum.
- **Backup Servers keeps readable PBS details during collection failures.** Capacity, deduplication, fill forecasts and job results stay visible with their age and the poll error. Retained jobs say Last report, and failed datastore reads stay Unavailable.
- **Replication keeps jobs visible after a failed refresh.** Open details stay open, and stale schedules show the last reported time with completion unconfirmed. Jobs with current readings show how late they are.
- **Backup Coverage explains gaps.** Unprotected workloads show a reason such as Only guest snapshots. Stale totals say Protected at last read, and known exceptions stay visible.
- **Backup Jobs distinguishes two kinds of empty history.** A complete read with zero jobs says No jobs recorded. An incomplete read with no results says No outcomes observed.
- **Saved backup changes get their catch-up scan.** If a Proxmox or PBS scan is already in progress when you save settings, the next scan stays due. Backup discovery and archive scans also hold up less unrelated monitoring.
- **Proxmox and PBS polling use fewer temporary copies.** Proxmox reuses retained storage and guest network data. PBS decodes node status once and closes each datastore response before asking for the next. Missing CPU or memory still produces an error.
- **Proxmox temperature reads recover on more clusters.** The host agent tries both existing root SSH keys for peers and logs why a peer read failed. Optional SSH temperature reads respect the remaining poll time, up to 10 seconds.

## TrueNAS, vSphere and Docker

- **TrueNAS flags stale or failed collection.** Overview, Storage, Protection and detail drawers keep last-known values and known faults visible. Storage search finds stale readings and errors, and a linked agent can still supply fresh host metrics.
- **vSphere Health explains missing or old alarms.** Overview stays available when the alarm read fails. Retry Health in place, see alarms from the last readable snapshot, and get a warning when an empty alarm list comes from degraded collection.
- **vSphere inventory labels retained readings.** Hosts show last-reported power and collection errors. Datastores, Networks and Activity flag old readings, inventory search finds error text, and same-named VMs count separately on Networks.
- **TrueNAS and vSphere collection hold up fewer updates.** Inventory and cache reads make their copies without holding up publication of new poll results.
- **Docker Applications bases Compose health on container reports.** Running normally requires every container to report running, and Healthy requires passing health checks. A banner identifies old Compose readings.
- **Docker application service checks flag uncertain results.** Old, degraded or unconfirmed checks lose their green status. Last measured latency and known failures stay visible.
- **Docker Containers shows active alerts alongside health.** See the highest severity and alert type in the row, and use Active alerts to filter to affected containers.
- **The Docker host drawer labels old readings.** Overview and Manage flag stale or failed collection, keep known faults visible, and stop presenting old metrics as live. Unreported network rates are shown as unavailable.

## Install, updates and agents

- **Host agents report sooner when package checks are slow.** Package update and cleanup inspections run in the background. Regular metrics can arrive first, with package status marked unknown until a result is available.
- **Agent health reports stay tied to installed modules.** A status update for an unregistered module no longer adds it to the health report.
- **Issue forms ask for details you already have.** Missing LXC filesystem reports ask for the agent profile and helper status. Stalled upgrades can be reported without another attempt, and general prerelease feedback goes to Discussions.

## Pulse Pro, AI and hosted

- **Community Settings shows locked previews.** Authorized users can find Data & Reports, Roles, Users, Audit Log, Audit Webhooks and Agent Profiles before choosing a plan.
- **Cloud Companion is available in Preview builds.** Under Settings → System, Pro and Business can send off-site outage and recovery alerts and opt into remote browser access with revocable links and their usual Pulse login.
- **Patrol setup works with scheduled scans off.** Set up the provider and check the model first. Alert-backed items stay visible in the Inbox.
- **An empty Patrol Inbox explains what was checked.** It distinguishes setup, disabled scans, pending or failed runs, and stale or incomplete coverage. A healthy result requires a fresh run that covered resources.
- **Patrol reports nearly full host filesystems.** The Inbox and run history show the mount and its usage, including when a check completes without opening a finding. Patrol uses the host alert threshold for that mount.
- **Patrol uses tools and probes relevant to the check.** It selects tools using configured integrations and observed resources. A scoped check only probes guests within its scope.
- **Patrol tracks AI spend during each run.** Budget checks include tokens from interrupted Anthropic streams and context retries without double-counting. Estimates use model-specific prompt cache rates where available.
- **Custom OpenAI-compatible providers can list their own models.** Pulse accepts unfamiliar IDs, valid buffered replies and reported context limits. Connection and readiness checks still require a standard model list and send no custom gateway headers.
- **Patrol keeps investigation details manageable.** Findings show protection status where available. Saved investigation sessions keep the latest 200 messages whether a run succeeds or fails.

## Monitoring and service health

- **Availability Table and Fleet explain what needs attention.** Both views label stale results, unknown freshness, and unresolved or ambiguous matches. They keep the last latency or failure visible and show how many locations are reporting.
- **Kubernetes flags stale or failed collection across tabs.** Banners, tables, drawers and search surface collection errors. Cluster totals count confirmed healthy nodes, pods and deployments separately from those needing attention or with unknown health.
- **Kubernetes explains node and quota gaps.** Node rows show reasons and active alert readings alongside readiness. ResourceQuota shows when usage or limits were unreported and displays zero when it was measured.
- **Availability changes interfere less with other polling.** A slow check catalog read leaves Proxmox polling and platform alerts free to progress. Saving checks touches only their queued work, and remote probe alerts use less host inventory.
- **Canceled workers leave unstarted polls due.** Another worker can pick up the original slot. Routine rescheduling and freshness checks spend less time waiting for shared state.
- **Slow diagnostics hold up less collection.** Agent reports, Docker commands and replies, and dashboard broadcasts can continue while other work logs a message. Docker also skips container inventory reads when there are no alerts to clean up.
- **Connecting to Pulse explains a long wait.** A health check distinguishes an unreachable server from one that answers while dashboard updates are stalled. Troubleshooting opens even before the dashboard loads.
- **System Logs keeps live connection events concise.** Routine connection details move to Debug, normal closes stop generating warnings, and rejected connections include the browser origin and host.
- **Prometheus exposes unfinished poll cycles.** A new gauge tracks work still running after planning. Planning age also accounts for an Availability planner stuck during recovery.
- **Prometheus examples separate scrape gaps from outages.** Alerting Help covers missing scrapes, HTTP 5xx errors, overdue polls and open retry breakers. Updated rules check scrape freshness and keep alert labels stable when a series disappears.
- **Scheduler Health Help shows how to compare captures.** Check the affected workspace for missing connections, new completions, current retry delays and newly parked failures. Late or incomplete captures can obscure the time of recovery.
- **Recovery Help checks each affected path.** Compare fresh polls, agent readings and alert evaluations in the same window. Queued reports can advance Last seen before live readings recover.

## Security

- **Pro shows and enforces its three named seats.** Settings → Security → Users shows seat usage and an upgrade option. At the cap, admins can still edit roles for seated users or remove roles to free a seat.
- **Agent credentials stay with the authorized host and workspace.** Enrollment, host binding and command-runner rotation recheck current access and reject ambiguous or withdrawn credentials.
- **Agent configuration and self-uninstall verify the current token.** An old session with a replaced or revoked token cannot read probe secrets or remove the agent.
- **Proxmox auto-registration preserves concurrent edits.** Saving rechecks token access, endpoint and TLS settings. Failed attempts preserve the saved connection, and simultaneous PBS registrations avoid duplicates.
- **Credential changes survive reloads and interrupted restores.** Login changes preserve other settings, and superseded tokens stay blocked while the restored token list loads.
- **Settings reject unsafe or oversized files.** Pulse rejects config files that could hang a read and preserves the previous configuration if a save exceeds the limit.
- **Assistant and Patrol stay in the requested workspace.** Pulse stops the request if that workspace cannot be resolved.
- **Telemetry opt-out stops pending failure reports.** The choice applies across settings changes, imports and reloads. Re-enabling telemetry leaves activity from the opted-out period out of usage totals.
- **Telemetry preview leaves saved state alone.** It shows counts from loaded workspaces and uses an illustrative install ID when needed. Opted-in reports now include aggregate days of topology use through the API, CLI and MCP.
- **Rendered Markdown and chat use an updated sanitizer.** DOMPurify 3.5.0 addresses two security advisories in the browser component that cleans rendered HTML.
- **SSO Help explains same-host connection failures.** For OIDC or SAML, use a reachable LAN or container-network address and the final HTTPS URL. Loopback and link-local addresses have no SSO opt-in.

## Other improvements

- **Screen readers can find the main platform headings.** Proxmox, Docker, Kubernetes, TrueNAS, vSphere, Machines and Availability have named headings, with empty and error states underneath.
- **Read-only resource history leaves the database untouched.** Existing SQLite history can be queried before its first write, including older database formats.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling stopped.** Monitoring and alerts pause. Even after an OK backup, resume only after independently confirming thaw, fresh writes on every backed-up filesystem and normal workload operation.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse’s persistent storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM or importing disks can freeze a guest. A read already in progress can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Stage upgrades if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep readings separate across restarts or counter resets.
- **Use existing logs after memory stops or host lockups.** Check Proxmox host kernel and Pulse logs privately. Keep affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can stall during extraction.** Keep the last updater output and check free disk space and whether `/tmp` is RAM-backed. If updating manually, back up first and stop Pulse to free memory. Avoid retrying solely to reproduce the stall.
- **Windows agent updates can fail with Access is denied on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts. Keep endpoint protection enabled and preserve the agent’s enrollment.
- **Upgrading a v5 agent can hang or reject its old token.** If blocked, back up the existing agent and its settings. A fresh v6 install with a new token has worked after stopping the old agent and moving its binary aside.
- **Agent updates can leave the privileged helper behind.** Use installer maintenance if you need a helper fix. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 and preserve its ID and enrollment.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check pool capacity in TrueNAS Storage and whole-host Disk I/O in TrueNAS Reporting. Keep the current API key and permissions.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
