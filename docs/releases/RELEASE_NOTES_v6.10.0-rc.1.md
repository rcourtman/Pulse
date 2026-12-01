# Pulse v6.10.0-rc.1 Release Notes

This release candidate opens the `v6.10.0` candidate line after stable `v6.9.0`, which remains the rollback target.

Pulse gives service checks their own page, lets you zoom into resource history, and marks old readings across more of the dashboard. Proxmox keeps readable backup results when a source fails, and the dashboard warns when live updates stall.

## Highlights

- Availability now has its own page in the main navigation to add, edit, test and pause service checks, including DNS checks.
- Resource drawer History now lets you drag to zoom across charts or choose a custom time window.
- Proxmox Workloads now preserves guest chart history through live migration on VE 9.3 and separates guests that reuse a VM ID.

## What's improved

- **History legends let you pick what to compare.** Click a metric to show it on its own, or use Compare to select several. I/O and temperature charts rescale to the visible lines, while usage charts keep their 0–100% scale.
- **Availability charts outages and response times.** Open a check’s Overview for a status timeline and latency chart from 24 hours to one year. Pulse remembers Table or Fleet view, redirects old Machines links and opens Availability with G then C.
- **Workloads and Machines flag old readings.** Rows, search, filters and drawers show last known readings, and stale workloads move to Attention. Grouped views distinguish stale nodes from offline nodes, and fresh agent disk readings can still update.
- **Resource drawers make status easier to scan.** The time range sits beside the tabs, passing checks are summarized and repeated messages are trimmed. Viewers can read saved Manage settings and open or copy configured web links.
- **What’s New is easier to scan and reopen.** Expand longer sections or reopen the notes from the footer version or Settings → System → Updates.
- **Infrastructure Map has more ways to explore in Preview builds.** Open the first desktop tab, switch between host and role layouts, search collapsed groups and inspect resources or networks in the bottom panel.
- **The Preview Map shows live traffic and resource usage.** See top talkers, network speed and saturation, down links, disk I/O, CPU, memory, temperatures, physical disks and pool warnings. Old rates drop out.
- **The Preview Map shows how services connect.** Published & routed lists exposed ports and proxy routes, including Caddy and Kubernetes Ingress. The map also shows shared Docker mounts and accelerator badges.
- **The Preview Map remembers your view.** Layout, density and traffic settings persist. Use keyboard shortcuts to search or zoom, and use Hide names to clear identifying filters and conceal names before exporting an image.
- **Machines → VMs is available in Preview builds.** Browse reported Libvirt/KVM and XCP-ng guests by host, state or name. Live updates preserve guest state and vCPU counts.
- **Live topology is available to scripts and tools.** Use `pulse topology`, the read-only API or MCP to filter relationships by resource, platform or network. Results label observed, configured and inferred links and offer anonymized output.

## Alerts and notifications

- **Alerts Overview adds search and severity filters.** System-wide alert cards explain why resource-specific controls are unavailable.
- **Threshold edits stay in reach.** Thresholds shows a loading state, keeps Save Changes and Discard visible, opens bulk-edit dialogs reliably and disables sliders for metrics set to Off.
- **Schedule checks Quiet Hours before saving.** Missing or invalid times and days are flagged, saved timezones stay intact, and cooldown and hourly limits stay within the supported range.
- **Maintenance and automatic-action windows validate times.** Resource controls reject invalid times and require days and a timezone for recurring maintenance.
- **PBS CPU alerts use the displayed percentage.** Rolling thresholds use the backup server’s own samples, keeping readings from linked agents and same-named servers out of the calculation.
- **Slow connection checks apply alerts in order.** Notification health checks can run while collection continues.
- **Successful sends can recover eligible missed notifications.** Recent failures for the same saved destination can return to the queue, including after Pulse restarts.
- **Resolved notifications keep the severity each destination received.** A quiet drop from critical to warning no longer changes the severity of the resolution sent to that destination. Match by alert ID for older deliveries.
- **Certificate failures stop retrying.** Email and Webhook tests identify trust problems and show what to check for the affected destination.
- **Delivery health shows failure causes and live queue counts.** See suggested fixes, match tests and retries by queue ID, and find recorded reasons in the delivery log and failed notification list.
- **Alert controls have clearer feedback.** Destinations, SMART rules and banners have better contrast and keyboard focus. Apprise test controls follow the same disabled states as Email.
- **Active alerts can recover from oversized saved state.** After a storage failure, Pulse can restore active alerts from its database if the recovery file is too large or incomplete.

## Disks and storage

- **Slow Proxmox storage uses your configured timeout.** Backup listings can wait beyond the old 10-second cutoff. Pulse distinguishes timeouts from permission denials.
- **Small capacity readings keep their scale.** Proxmox and PBS disk and memory percentages stay accurate in Resources and AI responses. Proxmox Nodes bars and Trends show small values to two decimal places.
- **Nearly full filesystems stay visible.** The compact disk bar in Proxmox Nodes shows the fullest reported filesystem.
- **Ceph distinguishes unknown and stale readings.** Unknown or stale clusters stay out of Healthy. The table shows quorum, running services and last known capacity.
- **Physical Disks uses recognizable host names.** Search by the matched node name and hover for a different reported name. Pool, array and filesystem usage have separate labels.
- **Physical Disks flags old readings.** Stale disks rise above healthy ones, retained temperature and life readings are labeled, and old readings stay out of live history. Known faults remain visible.
- **Storage Pools flags stale capacity and health.** Tables, filters and drawers label old readings, including merged records and linked disk temperatures, while keeping known faults visible.
- **Storage Pools separates same-named Proxmox pools.** Pools on different connections get their own rows and count toward capacity. A shared pool reported by multiple nodes on one connection counts once.
- **Unraid array faults show on collapsed Machines rows.** The row shows the severity and a short reason. The tooltip and expanded details give the full explanation.
- **Monitoring values are easier to read in both themes.** Temperature labels, usage bars, chart tooltips, I/O cells and connection badges have clearer contrast.

## Proxmox, PBS and backups

- **Backups keeps the restore points it could read.** Retry just the failed source without leaving the selected inspection. Guest matching stays unchecked when inventory is unavailable, and a source with zero results leaves other results visible.
- **Backups names the reader that needs attention.** Warnings identify the saved Proxmox or direct PBS connection, distinguish denied access from connection failures and show when the list is still being checked.
- **Coverage shows which workloads count.** Checking and Not evaluated stay outside the rated total. Clear exception filters, see the age of the newest listed point and retry protection status separately from inventory.
- **Backup Jobs keeps warnings with the selected day.** By date explains how to find undated entries, and running backups show In progress. Coverage Help explains the fixed seven-day verification window for direct PBS.
- **Backup Servers explains its counts and failures.** Totals show entries Pulse could list, unread counts show as unavailable and failed datastore jobs affect server status.
- **PBS removes datastores after a complete empty read.** Deleted or excluded stores leave Storage. Timed-out reads cannot publish a partial list as healthy, and paused PBS and Mail Gateway connections stop recording poll successes.
- **Backup views flag old source readings.** Coverage, restore points, PBS capacity and forecasts identify stale VE or PBS connections while keeping known protection failures and verification errors visible.
- **Proxmox Nodes explains reading problems.** Stale data, API errors and degraded connections have separate labels. Trends uses the recorded node history when another resource shares its name or ID.
- **Replication keeps job identity and freshness visible.** Search stays broad until you select a job by guest and connection. Stale jobs leave Healthy while last-polled details and reported failures stay visible.
- **Cluster refreshes respect saved connections.** VE 9.3 keeps same-named clusters and standalone nodes separate. Refreshes show the address tested, preserve edits, report failures and stop discovery when canceled or paused.
- **Proxmox connections recover independently after startup outages.** VE, PBS and Mail Gateway can retry without holding up their peers. Startup errors stay visible, and connections need a successful first poll to show as healthy.
- **Mail Gateway reconciles mail and queue readings.** The Mail tab loads in place, draws the spam histogram and explains quarantine counts and degraded status. Stale gateways leave Healthy while known queue faults stay visible.

## TrueNAS, vSphere and Docker

- **TrueNAS Storage counts matching rows.** Health and storage-type totals include matching datasets beneath a degraded pool.
- **TrueNAS labels old readings across its views.** Systems, storage, apps, services, shares, VMs and Protection retain known faults alongside stale labels. Old protection records leave Healthy and Running until readings resume.
- **TrueNAS refreshes respect timeouts and edits.** Valid edits can keep cached readings until a fresh poll, and repaired or re-enabled connections poll promptly.
- **vSphere distinguishes stale and missing readings.** Datastores, hosts, networks and activity flag old data. Fresh vCenter readings take priority, missing capacity stays unavailable and known alarms remain visible.
- **Removed connections stay removed.** TrueNAS and vSphere discard late results from paused, deleted or replaced connections. Canceling a poll does not create a false failure.
- **Partial workload inventory stays visible.** Proxmox and vSphere keep readable workloads and search results alongside a warning that names the connection with missing inventory.
- **Docker Applications adds search and health filters.** Find Compose apps, open their details and spot failed HTTP checks. Host names, image labels, Compose links and action columns are clearer.
- **Docker filters match each tab.** Images can show updates, Storage can show active or reclaimable items and Networks can show networks in use. Container readiness lists reuse inventory on larger installations.
- **Docker labels old inventory.** Compose apps, Swarm, Images, Storage and Networks retain last known counts and failures with stale warnings. Affected networks move into Attention.
- **Platform alerts show when the source is stale.** Docker, Kubernetes, TrueNAS and vSphere retain the last reported alert severity while warning that collection has fallen behind.
- **Early-access vSphere support is being phased out.** Existing vSphere connections remain available in this release.

## Install, updates and agents

- **Upgrade checks appear before installation.** The banner and confirmation dialog show warnings and blockers, including for manual Docker updates. Blocking checks disable in-app installation until resolved.
- **Community installations can opt into automatic Preview updates.** Use Settings → System → Updates on supported systemd and Proxmox hosts. Switching to Preview turns the toggle off until you opt in. Older host updaters need installer maintenance.
- **Activated Pulse Pro can update overnight.** Opt in from Updates on supported systemd or Proxmox hosts for Stable or Preview. The built-in updater restarts Pulse between 02:00 and 06:00 local time and skips failed versions until a newer one is available.
- **Updates explains when automation is unavailable.** The toggle shows why a host cannot update automatically, such as a disabled timer or a read-only Pro binary directory. Docker and source builds still use manual updates.
- **Windows agent updates avoid a file-in-use error.** The updater finishes saving without reopening the download. Agent Doctor repairs use a Pulse HTTPS address whose certificate Windows trusts.
- **Manual agent updates preserve the selected Proxmox setup.** If you deliberately opted out, pass `--disable-proxmox` again with `--update`.
- **Agent Doctor shows details for the affected install.** Check reported and target versions, OS and profile. Generate a token and copy the repair command from that agent’s details.
- **Agent installation controls are easier to find.** Standalone management opens the installer for the detected profile, keeps the token and command steps in view and shows uninstall commands for the detected OS.
- **Locked Docker actions offer Enable remote commands.** Admins can open it from Update, Start, Stop or Restart and continue after the agent reconnects. Least-privilege hosts are directed to Agent Doctor.
- **Unraid checks its boot configuration before updating the agent.** An unsupported startup entry or unreadable boot file leaves the existing agent running and shows the reason.
- **Pulse detects memory caps in more Linux containers.** It can read limits from delegated or inherited cgroup mounts, including in Proxmox LXCs.
- **Install and Upgrade Help gives sizing and recovery checks.** Start with 1–2 vCPUs, 1 GiB RAM and 4 GiB disk, with 1.2 GiB free for an in-place upgrade. After an update, check for fresh polls and readings as well as advancing agent Last seen times.

## Pulse Pro, AI and hosted

- **Background Patrol proposals stay open for 24 hours.** New and refreshed plans give you more time to review them. Pulse checks current conditions and permissions again before running a fix.
- **Patrol gives slower providers time to finish.** Final responses from local and OpenAI-compatible providers use the investigation’s timeout. Overdue runs are marked timed out.
- **Patrol Inbox loads beyond the first 50 findings.** Counts agree with pagination, weekly digests reflect the active automation mode and Watch only describes reviewing issues.
- **Patrol Help explains digest delivery.** See what Retry scheduled and Delivery unconfirmed mean, when to check for a duplicate and when to use Run / Retry.
- **Assistant and Patrol enforce current access.** Sessions, findings, actions and raw tool output follow user permissions. File, URL, query and command tools have tighter read-only limits.
- **AI provider keys stay with their saved server.** Changing the address requires credentials for the new destination. Provider errors and tool results expose less sensitive data.
- **Hosted access follows workspace membership.** Promotions, demotions and removals sync to workspaces. An old sign-in link cannot restore access after removal.
- **Hosted audit events use the signed-in identity.** Entries have size limits, and callers cannot substitute another actor.
- **Cloud Help clarifies MSP hosting and branding.** Providers host their own client workspaces, with up to 40 on MSP Scale. Provider-hosted MSP leases include white-label reports.

## Monitoring and service health

- **DNS checks can verify the answer.** Query Pi-hole, AdGuard or another resolver and optionally require a specific result. Pulse Pro can run the check from a remote agent and distinguish an unexpected answer from an unreachable resolver.
- **HTTPS checks offer certificate controls.** Pin a fingerprint or explicitly allow an unverified certificate. A failed test can show the fingerprint presented by the server.
- **Availability respects paused, edited and deleted checks.** Canceled probes cannot create false outages or restore old results. Deleted checks leave the poll queue, and resumed remote checks get fresh time to report.
- **A Proxmox lock conflict no longer stalls collection.** The conflict could stop polling and pile up agent reports while the dashboard still answered.
- **Slow logging no longer holds up routine collection.** Polls, agent reports and History reads and writes can continue while cleanup, connection or alert setup messages are delayed.
- **Scheduled polls keep their turn.** Earlier work wakes idle workers, due work stays eligible and workers recover after a poll crashes. Retries respect backoff, and a successful poll clears the old terminal failure.
- **Retired poll work frees slots for other connections.** Removing or replacing a monitor stops it from planning new work or leaving reservations behind.
- **Scheduler Health explains overdue work by connection.** See queued time, unfinished planning, partial results, errors and retry details. Same-named connections no longer hide each other’s results.
- **Prometheus separates waiting, running and failed polls.** Overdue and retry metrics age between results, retired work drops out and agent request metrics show whether reports, including Docker’s, are completing.
- **External watchdog status stays current.** Heartbeats continue while local alerts are blocked. Delivery errors have a separate status, replacement endpoints start with fresh timestamps and recovery clears queued stall alerts.
- **The dashboard distinguishes loading from stalled updates.** Waiting for data stays until the first snapshot. Updates stalled can appear while the live connection is open and stays until a health check confirms recovery.
- **Large installations need fewer temporary copies.** Guest and backup polls, PBS matching, alert history, agent checks and live broadcasts use less temporary memory. History reuses expired space and batches guest samples.

## Security

- **Proxmox VE 9+ setup omits guest file-read permission.** Setup Doctor can remove the old grant. Pulse skips disabled Linux file commands without pausing other guest reads. Use ballooning or an existing in-guest agent for memory detail.
- **Saved Proxmox and PBS connections keep their trust settings.** Discovery honors certificate pins and credential scope, cluster merges check both endpoints and a changed Proxmox address requires credentials for the new destination.
- **Configuration imports respect workspace access.** Scoped imports cannot replace protected credentials or tokens. Imported destinations receive the same checks as saved settings, and SSO changes reload safely.
- **Monitoring-only agents keep their command limits.** Windows startup, Docker updates and agent settings enforce the profile. Host, Docker, Kubernetes and Ceph reports stay tied to their owning tokens and workspaces.
- **Remote actions stay on the authorized resource.** Command sessions verify agent ownership, offline agents cannot redirect commands to a same-named host, and automatic log reads stay within allowed paths.
- **Sensitive changes recheck access.** Credential rotation ends old admin sessions, alert changes require alert management or write access, SSH setup requires admin settings access and workspace and token limits are enforced.
- **SSO identities stay bound to their provider.** Changes to group mappings remove old role grants. An unverified OIDC email cannot satisfy an email or domain restriction.
- **Long browser sessions refresh request protection.** Pulse renews expired protection cookies during ordinary reads, avoiding errors on actions such as Generate command. Login lockout and credential checks are stricter.
- **Oversized requests and invalid readings are bounded.** Reports, alert rules, inventories, downloads and live requests have tighter limits. History, backup alerts and Recovery stay scoped to the right resources and workspaces.
- **Notification secrets stay with saved destinations.** SMTP, Webhook and Apprise validate destination changes, and redirects cannot carry saved credentials or alert content outside the original destination.
- **Installers protect pinned certificates and local files.** Pins apply throughout downloads. Least-privilege Linux installs keep the executable root-owned, give the service account its state directory and stage downloads in protected locations.
- **Topology uses existing inventory and passive Linux agent readings.** Agents filter public and loopback peers before sending, and Pulse links only identifiable monitored resources. Topology reads follow workspace access.

## Other improvements

- **Kubernetes flags stale inventory.** Clusters, nodes, workloads, autoscalers, services, networking, storage, configuration, policy and events label old readings while retaining known failures and event severity.
- **Kubernetes Review opens the affected workloads.** Cluster and namespace filters carry over, degraded autoscalers are included and Workloads adds a Kind filter. Workloads, Services and Configuration hide empty filtered tables.
- **Kubernetes filters fit each table.** Events, Services, Storage and Configuration use relevant categories. Routine metadata-only ConfigMaps and Secrets collapse, and event messages have more room.
- **Infrastructure makes connected systems easier to find.** Search below Discovery, see Docker, Kubernetes and cluster host telemetry in Coverage, and open Machines from standalone agent rows. Profiles are grouped by OS.
- **Proxmox editing puts saved settings first.** Rename clusters directly, expand healthy members and setup scripts as needed, and find Pulse Agent options above Save changes.
- **Settings and logs are easier to navigate.** Search recognizes more terms, tabs open at the top, Diagnostics shows readable uptime and System Logs can filter and wrap long lines.
- **The built-in Docs reader is easier to browse.** Filter the index, use the table of contents or Back to Pulse, and open `.md` links in the reader. Updated guides cover access rules, Telegram failures, Ceph alerts and gaps in collection.
- **The command palette reaches more controls.** Cmd/Ctrl+K opens or closes it, with Actions, Docs, themes and kiosk mode. G shortcuts still work with type-to-search, and forms and tables have clearer keyboard focus.
- **Sign-in keeps your username after a failed attempt.** Failed session checks link to Help, unconfirmed SSO returns explain the problem and Authentication explains how to reveal the local sign-in form.
- **SSO setup keeps registration details available.** Copy saved OIDC callbacks and disabled SAML provider URLs. Tests flag unreadable certificates, and group rules preserve punctuation while flagging invalid mappings or missing scopes.
- **Access dialogs explain what changes.** API Access shows last token use and lets you select the token if copy fails. Audit Log separates outcomes from integrity checks, Sharing names its audience and invite declines ask for confirmation.
- **Workspace and role controls give more context.** The picker shows the full workspace name, and the role deletion dialog explains which grants or denials will be removed.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after a guest froze or restarted unexpectedly, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling stopped.** Monitoring and alerts pause. Resume only after independently confirming thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse’s persistent storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM or importing disks can freeze a guest, and a read already in progress can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Keep upgrades staged if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep readings separate across restarts or counter resets.
- **Use existing logs after memory stops or host lockups.** Check the Proxmox host kernel and Pulse logs privately. Keep affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **An LXC update hang with high CPU remains under investigation.** If affected, keep the updater’s last output and existing logs. Avoid repeating the hanging update solely to reproduce it.
- **Agent auto-updates can leave the privileged helper on an older version.** Use installer maintenance if you need a helper fix. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its agent ID and enrollment.
- **Earlier Alert History gaps cannot be recreated.** Keep existing logs and delivery records after a storage failure, even after history storage recovers.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check pool capacity in TrueNAS Storage and whole-host Disk I/O in TrueNAS Reporting. Keep the current API key and permissions.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.9.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.9.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.9.0` and recreate the container.
