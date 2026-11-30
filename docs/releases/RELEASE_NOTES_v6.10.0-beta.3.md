# Pulse v6.10.0-beta.3 Release Notes

This beta follows `v6.10.0-beta.2` on the way to stable `v6.10.0`. Stable `v6.9.0` remains the rollback target.

Pulse gives service checks their own page and adds DNS checks for resolvers like Pi-hole and AdGuard. You can zoom in on incidents in resource charts, see when readings are stale, and keep using backup results when one source fails. This release also fixes stalls that could stop polling and delay agent reports.

## Highlights

- Availability now has its own page in the main navigation to add, edit, test and pause service checks.
- Resource drawer History now lets you drag to zoom into an incident or select a custom time window.
- Proxmox Workloads now keeps guest chart history through live migration on VE 9.3 and separates guests that reuse a VM ID.

## What's improved

- **Availability charts outages and response times.** A check’s Overview shows a status timeline and latency for 24 hours, 7 days, 30 days or 1 year. Table and Fleet choices persist, old Machines links redirect, and G then C opens the page.
- **Workloads and Machines flag stale readings.** Tables, search, filters and drawers show affected hosts and guests. Stale workloads move to Attention, old metrics are marked as last known, and fresh agent disk readings can still update.
- **Grouped workloads distinguish stale from offline.** A stale node shows a warning beside its name, and its guests retain their last known status and readings.
- **Resource drawers make status easier to read.** The time range sits beside the tabs, passing checks are summarized, and repeated messages are trimmed. Viewers can read saved Manage settings and open or copy web links.
- **What’s New is easier to scan and reopen.** Expand longer sections or reopen it from the footer version or Settings → System → Updates.
- **Map advances to preview builds.** It appears first in their navigation, with host and role layouts, search across folded resources, problem filters, and group and network details in a bottom inspector.
- **The preview Map shows live network and disk activity.** Find the busiest resources and see link speed, saturation, down links, CPU, memory, temperature, physical disks and pool warnings. Old rates drop out.
- **The preview Map shows service connections.** Published & routed lists ports and proxy routes, including Caddy and Kubernetes Ingress. The map highlights shared Docker mounts and observed internal connections, and shows accelerator badges.
- **The preview Map remembers your view.** Layout, density and traffic settings persist. Use keyboard shortcuts to search and zoom, export either layout as an image, or use Hide names to conceal names and clear identifying filters.
- **Machines → VMs advances to preview builds.** Browse reported Libvirt/KVM and XCP-ng guests by host, state or name. Live updates preserve guest state and vCPU counts.

## Alerts and notifications

- **Alerts Overview adds search and severity filters.** System-wide alert cards explain why resource-specific controls are unavailable.
- **Thresholds makes edits easier to track.** A loading state appears while resources arrive, Save Changes and Discard stay in view, bulk-edit dialogs open reliably, and sliders are disabled for metrics set to Off.
- **Schedule validates Quiet Hours before saving.** Missing or invalid times and missing days are flagged. Saved timezones stay intact, and cooldown and hourly limits stay within supported bounds.
- **Maintenance and automatic-action windows validate times.** Resource controls flag invalid start or end times, require days and a timezone for recurring maintenance, and block incomplete saves.
- **PBS alerts use the right readings.** CPU thresholds use the displayed percentage, and rolling alerts use the backup server’s own history.
- **Slow connection checks apply alert results in order.** Notification health checks can run without holding up collection.
- **Successful sends recover eligible missed notifications.** Recent failures for the same saved destination can return to the queue, even after a Pulse restart.
- **Resolved notifications keep the severity sent to each destination.** An alert sent as critical can resolve as critical after a quiet drop to warning. Match automations by alert ID for compatibility with older deliveries.
- **Certificate failures stop retrying.** Email and Webhook tests identify trust problems and give guidance for the affected destination.
- **Delivery health shows all recent failure causes.** See suggested fixes and live queue counts. Queue IDs link delivery, retry and test records, and the delivery log and failed notification list retain failure details.
- **Alert controls are easier to see and use.** Destinations, SMART rules and banners have clearer contrast, focus and feedback. Apprise test buttons follow Email’s disabled states, and History opens at the latest period on narrow screens.
- **Alert recovery handles oversized saved state.** After a storage failure, Pulse can recover active alerts from its database when a recovery file is too large or incomplete.

## Disks and storage

- **Slow Proxmox storage gets the configured timeout.** Backup listings on slow mounts can wait beyond the old 10-second cutoff. Pulse distinguishes timeouts from permission denials.
- **Small capacity readings keep their scale.** Proxmox and PBS disk and memory percentages stay accurate in Resources and AI responses. Proxmox Nodes bars and Trends show small values to two decimal places.
- **Nearly full node disks stay visible.** The compact disk bar in Proxmox Nodes shows the fullest reported filesystem.
- **Ceph separates quorum, services and reading health.** Unknown or stale clusters leave Healthy. Quorum, running services and capacity remain visible as last known when collection falls behind.
- **Physical Disks uses recognizable host names.** Search by the matched node name and hover for a differing reported name. Pool, array and filesystem usage have clearer labels.
- **Physical Disks flags old readings.** Stale disks rise above healthy ones, retained temperature and life readings are labeled, and old readings stay out of live history. Existing failure warnings remain visible.
- **Storage Pools flags stale capacity and health.** Tables, filters and drawers identify old readings, including merged records and linked disk temperatures, while keeping known faults visible.
- **Storage Pools keeps same-named Proxmox pools separate.** Pools on different connections each get a row and count toward capacity. A shared pool reported by several nodes on one connection counts once.
- **Unraid faults show on collapsed Machines rows.** The row keeps the severity and a short reason, with the full explanation in the tooltip and expanded details.
- **Monitoring tables are easier to read in both themes.** Temperature labels, usage bars, metric tooltips, I/O cells and connection badges have clearer contrast.

## Proxmox, PBS and backups

- **Backups keeps readable restore points.** Retry only the failed source and keep the selected inspection open. With guest inventory unavailable, matching stays unchecked. A source with zero results leaves other results intact.
- **Backups identifies the connection that failed.** Warnings name the saved Proxmox or direct PBS reader, distinguish denied access from connection failures, and show when the list is still being checked.
- **Coverage explains which workloads count.** Checking and Not evaluated stay outside the rated total, exception filters can be cleared, and the newest backup age reflects the listed results. Retry protection status separately.
- **Backup Jobs preserves selected-day warnings.** By date shows that day’s restore points and explains undated entries. Running backups show In progress, and Coverage Help explains the fixed seven-day direct PBS verification window.
- **Backup Servers explains its counts.** Counts describe entries Pulse could list, unread counts show as unavailable, and failed datastore jobs affect server status.
- **PBS removes datastores after a complete empty read.** Deleted or excluded stores leave Storage. Timed-out reads cannot publish a partial list as healthy, and paused PBS and Mail Gateway connections stop recording poll successes.
- **Backup views flag old source readings.** Coverage, restore points, PBS capacity and forecasts identify stale VE or PBS connections while keeping known protection failures and verification errors visible.
- **Proxmox Nodes explains reading problems.** Stale data, API errors and degraded connections have distinct labels. Trends uses the recorded node history even when another resource shares its name or ID.
- **Replication keeps job identity and freshness visible.** Search stays broad until you pick a job by guest and connection. Stale jobs leave Healthy while last-polled details and reported failures stay visible.
- **Cluster identity and refreshes respect saved connections.** VE 9.3 keeps same-named clusters and standalone nodes separate. Refreshes show the address tested, preserve edits, report failures and stop discovery when canceled or paused.
- **Proxmox providers recover independently after startup outages.** VE and Mail Gateway retry without blocking peers. Infrastructure and Scheduler Health report startup errors, and connections need a successful first poll to show as healthy.
- **Mail Gateway reconciles mail and queue readings.** The Mail tab loads in place, draws the spam histogram and explains quarantine counts and degradation. Stale gateways leave Healthy while known queue faults stay visible.

## TrueNAS, vSphere and Docker

- **TrueNAS Storage counts matching rows.** Health and storage-type totals include matching datasets beneath a degraded pool.
- **TrueNAS flags old readings across its views.** Systems, storage, apps, shares and Protection retain faults alongside stale labels. Old protection records leave Healthy and Running until fresh readings arrive.
- **TrueNAS refreshes respect timeouts and edits.** Valid edits can keep cached readings until a fresh poll, invalid replacements stop the old connection, and repaired or re-enabled connections poll promptly.
- **vSphere distinguishes stale and missing readings.** Datastores, hosts, networks and activity flag old data. Fresh vCenter readings take priority, missing capacity stays unavailable, and known alarms remain visible.
- **Removed connections stay removed.** TrueNAS and vSphere discard late results from paused, deleted or replaced connections and avoid recording false errors when stopping.
- **Partial inventory stays useful.** Proxmox and vSphere keep readable workloads and search results visible while naming connections with missing inventory.
- **Docker Applications adds search and health filters.** Find Compose apps, open details and spot failed HTTP checks. Host names, image labels and action columns are clearer.
- **Docker filters match each tab.** Images filters updates, Storage filters active or reclaimable items, and Networks filters networks in use. Container readiness lists reuse inventory on larger installations.
- **Docker labels old inventory.** Compose apps, Swarm, Images, Storage and Networks retain counts and failures with stale warnings. Affected networks move into Attention.
- **Platform alerts show source freshness.** Docker, Kubernetes, TrueNAS and vSphere alert tables and details retain the last severity while warning when collection falls behind.
- **Early-access vSphere support is being phased out.** Existing vSphere connections remain available in this release.

## Install, updates and agents

- **Upgrade checks appear before installation.** The banner and confirmation dialog show warnings and blockers, including for manual Docker updates. Blocking checks disable in-app installation until resolved.
- **Windows agent updates avoid a file-in-use failure.** Downloads finish saving through the existing file handle. For Agent Doctor repair, use a Pulse HTTPS address with a certificate Windows trusts.
- **Manual updates preserve the selected agent’s Proxmox setup.** If you deliberately opted out, include `--disable-proxmox` again with `--update`.
- **Agent Doctor explains the affected installation.** See reported and target versions, OS and profile. After generating a token, copy the repair command from that agent’s details.
- **Agent installation controls are easier to find.** Standalone management opens the installer for the detected profile, keeps the token and command steps in view, and shows uninstall commands for the detected OS.
- **Locked Docker actions offer Enable remote commands.** Admins can open it from Update, Start, Stop or Restart and continue after the agent reconnects. Least-privilege hosts are directed to Agent Doctor.
- **Unraid updates check boot configuration before stopping the agent.** An unsupported startup entry or other boot-file problem leaves the existing agent running and shows the reason.
- **Pulse detects memory limits in more Linux containers.** Delegated and inherited cgroup mounts can supply the configured cap, including in Proxmox LXCs.
- **Install Help lists server resource needs.** Start with 1 to 2 vCPUs, 1 GiB of RAM and 4 GiB of disk. Keep at least 1.2 GiB free for an in-place upgrade.
- **Upgrade Help shows how to confirm collection resumed.** Check each connection for a new poll and look for new readings alongside advancing agent Last seen times. It also covers persistent storage and community-script updaters.

## Pulse Pro, AI and hosted

- **Background Patrol proposals stay open for 24 hours.** New and refreshed plans give you more time to review them. Pulse checks current conditions and permissions before running a fix.
- **Patrol allows slow summaries to finish.** Final responses from local and OpenAI-compatible providers use the investigation timeout. Overdue runs are recorded as timed out.
- **Patrol Inbox loads beyond the first 50 findings.** Counts agree with pagination, weekly digests reflect the active automation mode, and Watch only describes reviewing issues.
- **Assistant and Patrol enforce current access.** Sessions, findings, actions and raw tool output follow permissions. File, URL, query and command tools enforce tighter read-only limits.
- **AI provider keys stay with their saved server.** Changing the address requires credentials for the new destination. Errors and tool results expose less sensitive data.
- **Hosted access follows workspace membership.** Promotions, demotions and removals sync to workspaces. Old sign-in links cannot restore access after removal.
- **Hosted audit records use the signed-in actor.** Oversized entries are capped, and callers cannot substitute another identity.

## Monitoring and service health

- **Availability DNS checks query a resolver directly.** Test Pi-hole, AdGuard or another resolver and optionally require an expected answer. Pulse Pro can test from a remote agent and distinguish a wrong answer from an unreachable resolver.
- **HTTPS checks add certificate controls.** Pin a certificate fingerprint or explicitly allow an unverified certificate. A failed test can show the fingerprint the server presented.
- **Availability respects current check settings.** Canceled probes cannot create false outages or revive paused, edited or deleted checks. Resumed remote checks get a fresh reporting window.
- **A Proxmox lock conflict no longer stalls collection.** It could stop VE, PBS and Mail Gateway polls and pile up agent reports while Pulse still answered.
- **Slow logging leaves monitoring running.** Polls, agent reports and History reads and writes can continue while routine logs, cleanup messages or alert setup messages are delayed.
- **Scheduled polls keep their turn.** Earlier work wakes idle workers, due work stays eligible, and workers recover from a poll crash. Retries respect backoff, and a successful poll clears the old terminal failure.
- **Retired poll work releases workers promptly.** Removing or replacing a monitor stops it from planning more work and frees reserved slots for remaining connections.
- **Scheduler Health explains overdue work.** See queued and unfinished planning time, partial results, recent errors and retry context by connection. Same-named connections no longer hide each other’s results.
- **Prometheus separates waiting, running and failed polls.** Overdue and retry metrics age between results, retired queues and failures drop out, and agent request metrics show whether reports, including Docker’s, are completing.
- **External watchdog status stays current.** Heartbeats continue while local alerts block. Recovery clears old stall alerts, delivery errors have their own status, and a replacement endpoint starts with fresh timestamps.
- **Dashboard headers distinguish loading from stalled updates.** Waiting for data stays until the first snapshot. Updates stalled can show even with a live connection and clears on recovery, and older checks cannot overwrite the latest status.
- **Large installations use less temporary memory.** Guest and backup polling, PBS matching, Recovery, agent checks, live broadcasts and scheduler reads make fewer copies. History reuses expired space and batches guest samples.

## Security

- **Proxmox VE 9+ setup omits guest file-read permission.** Setup Doctor can remove the old grant. Pulse skips disabled Linux file commands without pausing other reads. Use ballooning or an existing in-guest agent for memory detail.
- **Saved Proxmox and PBS connections stay protected.** Discovery honors certificate pins and credential scope. Cluster merging checks both endpoints, and changed Proxmox addresses require credentials for the new destination.
- **Configuration imports respect workspace access.** Scoped imports cannot replace protected credentials or tokens. Imported destinations receive the same checks as saved settings, and SSO changes reload safely.
- **Monitoring-only agents keep their command limits.** Windows startup, Docker updates and agent settings enforce the profile. Host, Docker, Kubernetes and Ceph reports stay tied to their owning tokens and workspaces.
- **Remote actions stay on the authorized resource.** Sessions verify agent ownership, offline agents cannot redirect commands to a same-named host, and log reads stay inside allowed paths.
- **Sensitive changes recheck access.** Credential rotation ends admin sessions. Alert changes require management or alert-write access, SSH setup requires admin settings access, and workspace and token limits are enforced.
- **SSO identities stay bound to their provider.** Group mapping changes remove outdated grants. Unverified OIDC emails cannot satisfy email or domain restrictions.
- **Browser session protections recover safely.** Expired CSRF cookies refresh on page reads, cookie lifetimes are bounded, and login lockout and credential checks are stricter.
- **Pulse limits oversized requests and keeps data in scope.** Reports, alert rules, inventories, downloads and live requests have tighter limits. History, backup alerts and Recovery stay with the correct resources and workspaces.
- **Notification secrets stay with saved destinations.** SMTP, Webhook and Apprise validate destination changes. Redirects cannot send saved credentials or alert content outside the original destination.
- **Installers protect certificates and local privileges.** Certificate pins apply throughout downloads. Linux agent executables remain root-owned while service accounts own their state, and installers stage files more safely.

## Other improvements

- **Kubernetes marks stale objects throughout inventory.** Clusters, nodes, workloads, autoscalers, services, networking, storage, configuration, policy and events flag old readings while preserving failures and event severity.
- **Kubernetes Review opens affected workloads.** Cluster and namespace filters carry over, degraded autoscalers are included, and Workloads adds Kind. Filtered Workloads, Services and Configuration views hide empty tables.
- **Kubernetes filters fit each table.** Events, Services, Storage and Configuration use relevant categories. Metadata-only ConfigMaps and Secrets collapse, and event messages have more room.
- **Platform tables fit narrow screens better.** Docker and Kubernetes columns and status labels stay readable, host metric columns line up across platforms, and Proxmox scroll arrows leave tab labels visible.
- **Infrastructure is easier to search.** Search connected systems below Discovery. Coverage includes Docker, Kubernetes and cluster host readings, standalone rows link to Machines, and profiles are grouped by OS.
- **Proxmox editing puts saved settings first.** Rename clusters directly, expand healthy members and setup scripts as needed, and find Pulse Agent options above Save changes.
- **Settings and logs are easier to navigate.** Search recognizes more terms, tabs open at the top, Diagnostics shows readable uptime, and System Logs can filter and wrap long lines.
- **Docs is easier to browse.** Filter the index, use the contents or Back to Pulse, and open .md links in the reader. Broken links are repaired, and guides explain access rules, Telegram delivery failures, Ceph alerts and collection gaps.
- **The command palette reaches more controls.** Cmd/Ctrl+K opens or closes it, with Actions, Docs, themes and kiosk mode. G shortcuts work with type-to-search, and keyboard focus is clearer across forms and tables.
- **Sign-in preserves usernames after a failed attempt.** Failed session checks link to Help, unconfirmed SSO returns explain the problem, and Authentication shows how to reveal the hidden local form.
- **SSO setup keeps registration details available.** Copy saved OIDC callbacks and disabled SAML provider URLs. Tests flag unreadable certificates, and group rules keep punctuation while flagging invalid mappings or missing scopes.
- **Access dialogs explain consequences.** API Access shows token use and copy recovery, Audit Log separates outcomes from verification, Sharing and role deletion explain access changes, workspace names stay visible, and invite declines ask first.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after a guest froze or restarted unexpectedly, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling stopped.** Keep it stopped until you independently verify thaw, fresh writes on every backed-up filesystem and normal workload operation, even after an OK backup.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM or importing its disks can freeze a guest, and an in-flight read can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Stage upgrades if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits, keeping readings separate across restarts and counter resets.
- **Use existing logs after memory stops or host lockups.** Check Proxmox host kernel and Pulse logs privately. Leave affected agents or Patrol disabled if paused, and avoid restarts, heap dumps or changes in GPU load solely to reproduce the problem.
- **An LXC update hang with high CPU remains under investigation.** Keep the updater’s last output and existing logs if affected. Avoid repeating the hanging update solely to reproduce it.
- **Agent auto-updates can leave the privileged helper on an older version.** If you need a helper fix, use installer maintenance and keep the existing enrollment. If an old ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its agent ID.
- **Earlier Alert History gaps cannot be recreated.** Keep existing logs and delivery records after a storage failure, even after history storage recovers.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check pool capacity in TrueNAS Storage and whole-host Disk I/O in TrueNAS Reporting. Keep the current API key and permissions.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.9.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.9.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.9.0` and recreate the container.
