# Pulse v6.11.0-beta.3 Release Notes

This beta follows `v6.11.0-beta.2` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse v6.11.0 brings the infrastructure map and standalone VM inventory to stable installs. When collection falls behind, the dashboard keeps the last readings visible and tells you which sources went quiet. This release also improves how Pulse detects monitoring stalls and handles container updates.

## Highlights

- Map is now available on stable installs and shows hosts, workloads and their connections.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited team seats, custom app and PDF branding, and next-business-day support.

## What's improved

- **Map distinguishes old readings from current faults.** The banner shows whether collection is stale across the estate or just in the current view. Affected tiles lose their green status and keep known faults visible.
- **Map places nested Docker workloads on the right Proxmox host.** A guest and its matching single app can share one tile with ports and routes intact. An unhealthy or stopped app still gets its own tile.
- **Map is easier to use on busy installs and short screens.** Short host cards stack beside tall ones, connection lines are simpler, and the page can scroll. Compact mode names up to eight checks, and live refreshes preserve hover and click targets.
- **Machines labels old agent readings.** Stale VMs last seen shut down move to Attention, and drawers mark old metrics and temperatures as last known. A stalled Docker or Availability source leaves current agent readings intact.
- **Workloads can colour I/O by throughput.** Open View → I/O values → By rate to colour network and disk values by their own speed. The Outliers option is still available.
- **Workloads can show QEMU guest-agent versions.** Enable QEMU agent under View → Table on a wide screen when a VM reports a version. You can sort and search versions using readings Pulse already has.
- **Backup colours follow each guest's settings.** Workloads and guest details use the guest's own Fresh Hours and Stale Hours where set, so a guest backed up weekly can have a different colour from one backed up daily.
- **The dashboard tells you when live updates stop.** The page shows the last update time when available. Connecting to Pulse also checks whether the server answers while dashboard data is stalled and offers Troubleshooting before the workspace loads.
- **Action Review shows the recorded outcome first.** It distinguishes confirmed results from uncertain ones and checks automatically for pending agent replies, even after the browser request drops. Checking the result never runs the action again.

## Alerts and notifications

- **The External watchdog detects blocked polling.** It signals failure if all active polls stop progressing or both regular poll cycles stay blocked past their time limit and grace period. One slow poll leaves it healthy while others keep completing.
- **Skipped or removed polls cannot hide a stall.** A poll waiting for its next retry or a late reply from a removed target cannot make the watchdog report progress. The stalled status clears as soon as monitoring progress resumes.
- **The watchdog detects blocked agent reports.** It signals failure after a host, Docker or Kubernetes report stays stuck for three minutes without another report finishing in that window. An idle intake stays healthy.
- **Watchdog status keeps the last confirmed heartbeat.** An incomplete refresh leaves the heartbeat and overdue warning visible. Last interruption shows when Pulse stopped or last made progress and when it restarted, in UTC.
- **Slow storage leaves watchdog signals running.** Pulse sends heartbeats and failure signals while saving restart records. A failed write raises a local alert because the next restart may show an incomplete gap.
- **Local webhooks work with dual-stack localhost.** Allowlisting `127.0.0.1` lets a `localhost` webhook deliver over IPv4 even when DNS also returns `::1`. For an IPv6-only receiver, allowlist `::1`.
- **Telegram accepts public channel and supergroup usernames.** Enter an `@username` or a numeric chat ID. Webhooks Help explains built-in message escaping, long-message splitting and custom template limits.
- **Alerting Help explains when to retry failed deliveries.** It distinguishes automatic retries from failures that need your attention. For TLS errors, fix certificate trust or the hostname before retrying the retained delivery.
- **Alert checks and history are less likely to wait on slow logs.** Routine checks skip repeated messages about acknowledged or resolved alerts. Saved alert state skips changing live readings, and recent resolutions take fewer copies to publish.

## Disks and storage

- **Storage names sources with old pool or disk readings.** Pools and Physical Disks show affected sources and hosts under the current filters. Last-known SMART readings, temperatures and faults stay visible.
- **Pool details flag stale member disks.** Worth checking names linked disks with old readings, even when the pool itself is current. Each affected disk shows its last-known status.
- **Long node names fit in the Storage Pools filter.** The dropdown and selected value wrap while keeping the clear button visible.
- **Matching sensor labels stay separate in Machines.** Update the server and host agent to track new readings by chip address for separate NVMe drives, memory modules and fan controllers. Older samples may still be mixed.
- **Large NVMe counters no longer discard SMART readings.** The updated host agent keeps health, temperature, wear and media-error warnings. Disk details mark capped counters as At or above reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview names affected clusters and nodes.** Stale or failed collection leaves node and guest readings visible with a warning. A stale linked agent leaves current VE readings intact.
- **Mail Gateway names gateways with old readings.** The table and drawer retain uptime, mail and queue data alongside health and collection errors. Search again finds agent and identity hostnames.
- **Ceph clarifies health and monitor counts.** Filter for Unknown or search for stale data. The Monitors column distinguishes reported or running monitors from confirmed quorum.
- **Backup Servers keeps readable PBS details during collection failures.** Capacity, deduplication, fill forecasts and jobs remain visible with their age and the poll error. Retained jobs say Last report, and unread datastores say Unavailable.
- **Replication keeps jobs and open details visible after a failed refresh.** The banner names affected nodes. Old schedules show the last reported time with completion unconfirmed. Current schedules say how late a job is.
- **Backup Coverage explains gaps.** Unprotected workloads show a reason such as Only guest snapshots. Old totals say Protected at last read and keep known exceptions visible.
- **Backup Jobs distinguishes empty from incomplete history.** A complete read with zero jobs says No jobs recorded. An incomplete read with no results says No outcomes observed.
- **Backup setting changes get a catch-up scan.** If a Proxmox or PBS scan is already running when you save, the next scan stays due. Backup discovery and archive work hold up less unrelated monitoring.
- **Proxmox and PBS polling use less temporary memory.** VE reuses storage and guest network data. PBS decodes node status once and closes each datastore response before fetching the next. Missing CPU or memory still produces an error.
- **Proxmox temperatures work on more clusters.** The host agent tries both existing root SSH keys for peer reads and logs failures. Optional SSH reads stay within the remaining poll time, up to 10 seconds.
- **PBS edits preserve disabled collectors and saved credentials.** Editing a connection keeps disabled backup, datastore and job collectors off. PBS Help shows how to enable backup collection through the API while keeping the saved token.
- **PBS explains why a scan was skipped.** In Settings → Support → System Logs, Debug shows the connection and reason, such as disabled backup collection, a scan already running or one scheduled for later.

## TrueNAS, vSphere and Docker

- **TrueNAS tabs name stale systems.** Overview shows the age of each named system's last TrueNAS reading or counts affected alerts. Storage, Protection and drawers retain old values and known faults. A linked agent can still supply fresh host readings.
- **TrueNAS CORE explains blank host Disk I/O.** The detail drawer says when disks have missing readings or were sampled at different times, and names missing devices where possible.
- **vSphere Health explains missing or old alarms.** Overview stays available if alarms fail to load. You can retry Health in place, see the last readable alarms and tell when an empty list comes from degraded collection.
- **vSphere names sources with old readings.** Hosts show last-reported power and collection errors. Datastores, Networks and Activity name affected vCenters, and Networks counts same-named VMs separately.
- **Docker tabs name hosts with old readings.** Look in Applications, Images, Networks and unified Storage. Compose shows Running when every container reports running and Healthy when health checks confirm it.
- **Docker application checks flag uncertain results.** Old, degraded or unconfirmed checks lose their green status. The last measured latency and known failures stay visible.
- **Docker Containers shows active alerts alongside health.** Each affected row shows the highest severity and alert type. Use Active alerts to see only affected containers.
- **The Docker host drawer labels retained readings.** Overview and Manage flag stale or failed collection and keep known faults visible. Unreported network rates show as unavailable.
- **Docker checks whether an in-place update is safe before making changes.** It stops before pulling or stopping anything if the container auto-removes, uses anonymous volumes, shares its network with other containers or dependencies cannot be checked.
- **Failed Docker updates give clearer recovery details.** Pulse captures crash or health-check output with secrets removed, reports whether restoration was confirmed, and keeps the backup until the replacement is verified running and healthy.
- **Recreated containers pick up new image defaults.** Updates preserve explicit container settings and use saved registry credentials when pulling private images.
- **Docker update badges show how old the registry check is.** Update, Current and Check failed tooltips show the check age. Cached comparisons keep the original time. Pinned and locally built images show a neutral status.

## Install, updates and agents

- **The v6 server installer recognises existing v5 servers.** For a manual v5 upgrade on systemd or LXC, use the installer from the v6 release you're installing. The old v5 `/bin/update` helper ignores version pins.
- **The agent installer upgrades v5 agents without hanging on the old binary.** Use the installer served by this release to keep the saved token and ID. The v6 Upgrade Guide lists affected older servers and recovery steps if their installer stalls.
- **Updates explain slow or stalled extraction.** Before starting, the dialog points low-memory hosts to manual update steps. If progress stops, it shows the last step, percentage and time, and explains how to check the running version.
- **Update logs explain how long a retained backup lasts.** The default systemd update unit removes its private temporary directory when it exits. A temporary backup from a manual run can also disappear during cleanup or reboot.
- **Host agents report metrics sooner when package checks are slow.** Package update and cleanup checks run in the background. Package status shows as unknown until a result arrives.
- **Agent health only lists registered modules.** Status updates from an unregistered module no longer add it to the health report.
- **Issue forms ask for evidence you already have.** Missing LXC filesystems reports request the agent profile and helper status. You can report a stalled upgrade without retrying, and general prerelease feedback goes to Discussions.

## Pulse Pro, AI and hosted

- **Community Settings shows locked workplace features.** Authorized users can find Data & Reports, Roles, Users, Audit Log, Audit Webhooks and Agent Profiles before choosing a plan.
- **Pro shows and enforces its three named seats.** Settings → Security → Users shows usage and an upgrade option. At the cap, admins can edit existing users' roles or clear roles to free a seat. Lifetime and grandfathered plans have unlimited seats.
- **Admins see failed Pro payments.** A dashboard banner and Plans & Billing show the grace deadline when available and offer a way to update the payment method before paid features lapse.
- **Plans Help explains pre-v6 renewals.** If a renewal email contains a new key, apply it within the seven-day grace period. On Pulse 6, use Manual key recovery once to move to automatic renewal.
- **Cloud Companion is available in Preview builds.** In Settings → System, Pro and Business can configure off-site outage and recovery alerts or opt into remote browser access with revocable links and their usual Pulse login.
- **Patrol setup works with scheduled scans off.** Configure a provider and check the model before enabling scans. Alert-backed items still appear in the Inbox.
- **An empty Patrol Inbox explains what was checked.** It distinguishes disabled scans, setup, pending or failed runs and stale coverage. A healthy verdict requires a fresh run that checked resources. Older zero-resource verdicts are corrected in history.
- **Patrol reports nearly full host filesystems.** The Inbox and run history show the mount and usage against its alert threshold, even when the check finishes without opening a finding.
- **Patrol uses tools and probes relevant to the check.** It selects tools using configured integrations and observed resources. A scoped check only probes guests within its scope.
- **Patrol tracks AI spend during each run.** Budget checks include tokens from interrupted Anthropic streams and context retries without double counting. Estimates use model-specific prompt cache rates where available.
- **Custom OpenAI-compatible providers can list their own models.** Pulse accepts unfamiliar IDs, valid buffered replies and reported context limits. Connection and readiness checks use the standard model list and send no custom gateway headers.
- **Patrol keeps investigation details manageable.** Findings show protection status where available. Saved investigation sessions retain the latest 200 messages whether a run succeeds or fails.

## Monitoring and service health

- **Availability Table and Fleet explain what needs attention.** They flag stale readings, unknown freshness and unresolved or ambiguous matches. The last latency or failure stays visible alongside the number of locations reporting.
- **Kubernetes names stale or degraded clusters across tabs.** Tables, drawers and search show collection errors. Cluster totals separate confirmed healthy nodes, pods and deployments from those needing attention or with unknown health.
- **Kubernetes explains node and quota gaps.** Node rows show readiness reasons and active alert readings. ResourceQuota marks missing usage or limits and displays zero when it was measured.
- **Availability changes hold up less unrelated work.** A slow check list leaves Proxmox polling and platform alerts free to progress. Saving a check touches only its queued work, and remote probe alerts look up less inventory.
- **Poll workers keep due work available.** Cancelled workers leave unstarted polls due. Removing a target frees its waiting slot, and workers skip obsolete polls before contacting the provider.
- **Slow diagnostics and inventory reads block fewer updates.** Agent reports, Docker commands and dashboard broadcasts can proceed while other work logs a message. TrueNAS and vSphere inventory copies hold up fewer new poll results.
- **System Logs keeps live connection events concise.** Routine details move to Debug, normal closes stop generating warnings, and rejected browser connections include the origin and host.
- **Prometheus shows where polling is held up.** New gauges distinguish ordinary planning, work after planning and separate Availability planning. Worker counts show waiting, running and overdue polls, including work still in panic recovery.
- **Prometheus separates deadlines from cancellations.** Poll error metrics distinguish a timeout from work cancelled during shutdown or replacement.
- **Prometheus shows unfinished monitoring checks.** New gauges show how long agent reports, connection-alert checks and notification-delivery health checks have been in progress.
- **Prometheus Help separates scrape gaps from outages.** Updated rules cover missing scrapes, HTTP 5xx errors, overdue polls and open retry breakers. They check scrape freshness and keep alert labels stable when a series disappears.
- **Scheduler Health and Recovery Help explain how to confirm progress.** Compare fresh polls, agent readings and alert evaluations in the affected workspace. Check for missing connections, current retry delays and newly parked failures.

## Security

- **Agent credentials stay with the authorized host and workspace.** Enrollment, host binding and command-runner rotation recheck current access and reject ambiguous or withdrawn credentials.
- **Agent configuration and self-uninstall verify the current token.** Replaced or revoked credentials cannot read probe secrets or remove the agent.
- **Proxmox auto-registration preserves concurrent edits.** Saving rechecks token access, endpoint and TLS settings. Failed attempts preserve the saved connection, and simultaneous PBS registrations avoid duplicates.
- **Credential changes survive reloads and interrupted restores.** Login changes preserve other settings, and superseded tokens stay blocked while the restored token list loads.
- **Settings reject unsafe or oversized files.** Pulse rejects files that could hang a read and preserves the previous configuration when a save exceeds the limit.
- **Assistant and Patrol stay in the requested workspace.** Pulse stops the request if that workspace cannot be resolved.
- **Telemetry opt-out stops pending failure reports.** The choice applies across settings changes, imports and reloads. Opting back in excludes activity from the opted-out period.
- **Telemetry preview leaves saved state alone.** Settings → System → General shows counts from loaded workspaces without creating an install ID. Opted-in reports count days of topology use through the API, CLI and MCP without sending topology contents.
- **Rendered Markdown and chat use an updated HTML sanitizer.** DOMPurify 3.5.0 addresses two security advisories.
- **SSO Help explains same-host connection failures.** For OIDC or SAML, use a reachable LAN or container-network address and the final HTTPS URL. Loopback and link-local addresses are blocked.

## Other improvements

- **Screen readers can find the main platform headings.** Proxmox, Docker, Kubernetes, TrueNAS, vSphere, Machines and Availability have named headings even in empty and error states.
- **Dashboard refreshes do less work on large inventories.** Pulse patches changed rows without rebuilding unaffected rows.
- **Read-only resource history leaves the database untouched.** Pulse can query existing SQLite history, including older formats, before the first write.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling stopped.** Monitoring and alerts pause. Even after an OK backup, resume only after independently confirming thaw, fresh writes on every backed-up filesystem and normal workload operation.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse's persistent storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM and importing disks can freeze guests. A read already in progress can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Stage upgrades if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep samples separate across restarts or counter resets.
- **Use existing logs after memory stops or host lockups.** Keep Proxmox host kernel and Pulse logs private. Leave affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Keep the last updater output, check free disk space and see whether `/tmp` is RAM-backed. If a manual update is needed, back up and stop Pulse first. Avoid retrying solely to reproduce the stall.
- **Windows agent updates can fail with Access is denied on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts. Keep endpoint protection enabled and preserve enrollment.
- **Agent updates can leave the privileged helper behind.** Use installer maintenance if you need a helper fix. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its ID and enrollment.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check pool capacity in TrueNAS Storage and whole-host Disk I/O in TrueNAS Reporting. Keep the current API key and permissions.
- **A stalled dashboard can still coincide with a healthy server response.** If readings stop advancing, check polling, agent readings and alerts separately using Troubleshooting before relying on the dashboard again.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
