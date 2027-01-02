# Pulse Intelligence

Pulse Patrol is available to everyone on the Community plan with BYOK (your own AI provider). Its [regular checks](#what-patrol-checks-by-itself) use none of your AI budget. Pro and Business add hands-on Patrol modes, issue investigation, governed fixes, and verified outcomes, while hosted Cloud, MSP, and Enterprise plans carry those capabilities for hosted and multi-client environments. Learn more at <https://pulserelay.pro> or see [PULSE_PRO.md](PULSE_PRO.md).

---

## Overview

<!-- pulse-intelligence-overview:start -->
Pulse Intelligence is built around a shared **Pulse Intelligence Core**: Canonical context, governed actions, safety gates, approval state, action audit, and verification shared by Pulse Assistant, Pulse MCP, and Pulse Patrol.

That core is deliberately surfaced with Patrol as the primary built-in operator and Assistant plus MCP as access paths over the same governed capabilities:

1. **Pulse Patrol**: Patrol is the first-party operations surface: it checks infrastructure, investigates issues, follows the chosen Patrol mode before acting, verifies outcomes, and records what happened.
2. **Pulse Assistant**: The chat surface Pulse Mobile uses for operator questions over the same governed tools, approvals, and verification; the in-app web chat window is retired. Affordances: tools.
3. **Pulse MCP**: The external-agent adapter that projects canonical Pulse Intelligence capabilities as MCP tools. Affordances: tools, resources, prompts, and capability metadata.
<!-- pulse-intelligence-overview:end -->

These surfaces are built on the same action-driven architecture: the configured LLM owns diagnosis, prioritization, fix reasoning, and action choice; Pulse supplies context, capabilities, safety gates, approval state, and audit trails. Verification is part of the governed action lifecycle rather than a separate model-owned feature.

### Not Just Another Alerting System

Pulse Patrol is a **scheduled and event-triggered governed operator** that:

- **Assembles evidence** from metrics, storage, backups, alerts, and resource timelines
- **Provides statistical context** such as baselines, trend summaries, capacity estimates, and event relationships
- **Lets the configured LLM reason** over that evidence and decide whether to call tools or report findings
- **Routes governed actions** through approval, entitlement, policy, verification, and audit boundaries
- **Preserves operator feedback** as context for future model runs without converting it into Pulse-authored fixes

Pulse runs collection and orchestration on your server. **BYOK does not make
model processing local:** a hosted model receives provider-bound context. Read
[AI privacy](#privacy) before enabling Patrol or an investigation.

📖 **For a deep technical dive into the Patrol runtime, see [Patrol architecture](PATROL_ARCHITECTURE.md).**

🧪 **For independent live-fault qualification, safety gates, model comparison,
and release-claim rules, see [AI_PATROL_QUALIFICATION.md](AI_PATROL_QUALIFICATION.md).**

See [Assistant safety architecture](ASSISTANT_SAFETY.md) for the safety gates
the shared AI runtime enforces.

### Using Pulse from Claude Code, Codex, and other agents

Pulse has no in-app chat window. To ask about your infrastructure in plain
language, connect an MCP client such as Claude Code, Codex, or OpenCode to
`pulse-mcp`: open **Settings → Pulse Intelligence → External agents** and
choose **Show connector setup**. `pulse-mcp` fetches `/api/agent/capabilities`,
projects those canonical API capabilities as MCP tools, and preserves the same
stable error envelopes and approval/audit contracts as Patrol. New operational
capabilities are added to the canonical API manifest first; MCP-only copies of
the same business logic are drift.

The tool list is registry-owned at runtime, not hand-maintained here. For the
current inventory, read the live `/api/agent/capabilities` manifest or
`pulse-mcp` `tools/list`. The same manifest carries reusable `workflowPrompts`
metadata, so MCP `prompts/list` clients discover the fleet triage, resource
investigation, and Patrol finding review workflows.

---

## Pulse Patrol

New to Patrol? Start with [Patrol: a short guide](PATROL.md).

Patrol is a scheduled model workflow that builds a rich, system-wide snapshot and gives your configured LLM the tools it needs to produce actionable findings.

### How Patrol Works

1. A schedule, an alert or **Run AI check** starts a check.
2. Pulse collects the current state, recent history and your notes, and hands
   them to your model.
3. The model can ask Pulse for more detail, such as storage, metrics or alerts,
   and then reports what it found.
4. Pulse validates each finding, joins duplicates and clears findings that no
   longer apply.
5. In the modes that investigate, Patrol looks into a finding and proposes or
   runs a fix, within the [Patrol mode](#patrol-modes) you chose.

### What Patrol checks by itself

Patrol also looks at everything Pulse monitors every 5 minutes. These checks
need no setup and send nothing to your AI provider. They use only what Pulse
already collects, and change nothing.

> **Do you need AI for this?** In stable releases Patrol shows once AI is turned
> on. Alpha and beta versions show it without AI too. The checks here, your
> instructions, connected apps and scheduled updates never need an AI model.

| Check | It needs you when |
| --- | --- |
| Running | A machine can't be reached, or a container or app keeps crashing, fails its health check or stopped with an error |
| Disk and storage health | A disk, pool or array reports trouble |
| Disk space | A disk is nearly full, or filling up fast |
| Installs finished | An install stopped halfway and its packages need repair. Patrol installs nothing there until then |
| Security updates | Security updates have waited for a week |
| System still supported | The system no longer gets free security fixes |
| Restart after updates | A restart to finish updating has been due for a week |
| Backups | The last Proxmox backup failed, or is more than a month old. A guest you left out of backup coverage isn't checked |
| Container images | Never. Patrol only notes that a newer image is available |

The **Patrol** page starts with **Needs you**, one list with the same problem on
several machines grouped together. **What Patrol checks** has one line per check,
with how many things are fine. Open a line to see what Patrol found, what is worth
knowing, and why some things are not checked. Something Patrol can't check never
counts as fine. A backup that failed is something to fix, until a later one works.
One that is only old can wait. To check security updates, a machine needs the Pulse
agent with package update checks turned on. [How to turn them on](UNIFIED_AGENT.md).

- **This is fine** stops Patrol asking about one problem until it has cleared up
  and come back. For an old backup it covers only its age, so you still hear about
  it if a backup fails. A schedule for updates that can't run has no such button.
  Change it or turn it off instead.
- **Look now** checks again straight away.
- Patrol leaves out what you muted, retired or put in maintenance. What you set as
  expected offline may be off, and its other checks still count. A problem that is
  still there afterwards comes back.
- To stop these checks, turn off **Everyday checks** in Patrol's settings. Your own
  instructions keep working.
- **Turning AI off** hides these checks in stable releases. Update schedules and
  instructions you already gave Patrol keep working in every version, and stay in
  sight so that you can stop them.

A VM or container that is simply switched off is only noted as not running. To hear
about it, [tell Patrol to look after it](#tell-patrol-what-to-look-after).

These checks don't send notifications. [Alerts](ALERTING.md) and your own
instructions do. What Patrol noticed, what cleared up and which updates it
installed are listed under **Patrol → Activity**.

### Tell Patrol what to look after

Open a VM, container or machine and choose the **Patrol** tab. In stable releases
it shows once AI is turned on. Write what you want in your own words, for example “tell me if it stops, or if
the disk is about to fill up”. Patrol shows how it understood each part before it
starts anything.

Pulse makes the checks below itself, without your AI provider. Patrol's
[AI checks](#schedule-and-triggers) do include the text of your instructions, so
leave out anything you don't want your provider to see.

| You ask about | You are told when |
| --- | --- |
| Stopping | 2 checks in a row, 30 seconds apart, find it stopped |
| The disk filling up | up to 7 days of history show it will be full within the days you chose, or it reaches 95% |
| A disk limit | the fullest filesystem is over your limit on 2 checks, 5 minutes apart |
| A CPU or memory limit | every check for the time you chose is over it |
| A temperature limit | 2 checks in a row are over it |

Each of these is an [alert](ALERTING.md) for that one machine or container. You
find it under **Alerts** and can acknowledge or snooze it there. It goes to your
usual destinations, quiet hours and maintenance windows apply, and it closes when
the problem clears. If alert notifications are off, the **Patrol** tab says that
Pulse won't message you.

- **You are told once.** When one of Pulse's own alerts has already told you the
  same thing, your instruction doesn't send a second message. It works the other
  way round too. A higher limit or a more serious level is still sent.
- **Your alert limits stay as they are.** An instruction never changes them, and
  turning off an alert type doesn't turn off what you asked for.
- **Missing data is not good news.** If Pulse can't get the data, the **Patrol**
  tab says so and doesn't count it as healthy.

On Machines, Docker and Proxmox, an amber dot beside a name means Patrol found
something to review. The count covers the whole page, including rows hidden
by filters. Clear the filters to find those rows. Open **Patrol** for details,
or use the **Patrol** tab where the resource has one. On the [Map](MAP.md),
the purple **Patrol finding** badge marks tiles that need review.

A row without a dot can still have missing readings. **Patrol → Your instructions**
shows the latest reading for each instruction, with problems first.

#### Watch what an app is doing

Connect the app that runs in a container, VM or machine, in the same **Patrol**
tab, and Patrol can watch these too, again without your AI provider:

| App | What you need | You are told when |
| --- | --- | --- |
| Pi-hole 6 | An app password | Ad blocking is turned off for good, or DNS stops answering. A timed pause is fine |
| Radarr, Sonarr | The API key | Something is waiting and nothing has moved for the hours you chose (6 unless you say otherwise), or the download client or indexers fail |
| qBittorrent | The web page's user name and password | No finished torrent is seeding, one has an error, or qBittorrent is offline |

You are also told when a connected app stops answering for 5 minutes. It
asks each app once a minute from the Pulse server, so the server must be able to
reach the address you enter. DNS is tested only if Pi-hole answered the Pulse
server when you connected it.

Pulse tries a connection before it saves it. The password or key is stored
encrypted, is never shown again, and is sent only to the address you saved. If
the app uses a certificate it made itself, Pulse shows the certificate and asks
before it trusts it. Pi-hole renews its own certificate every few weeks, and
Pulse then asks again, so on a home network Pi-hole's `http` address is simpler.
Connecting an app needs permission to change settings.

With an AI model connected, Patrol can also try to work out how to watch things
it can't read by itself. Watching never changes anything on your machines.

Instructions, app connections and update schedules stay with a Docker container
when it is recreated, for example by an update, as long as its name and host
stay the same. An availability check linked to the container stays with it too.

An instruction only asks Patrol to watch something. It can't keep Pulse from
changing something. To lock a guest against automated fixes, choose **Manage** and
turn on **Never auto-remediate**.

#### Let Patrol install updates

With Pulse Pro, Patrol can install updates by itself on the machines and
containers you choose. It is off everywhere until you turn it on.

- **For many at once:** on the **Patrol** page, open **Your instructions**. Under
  **Automatic updates**, select **Choose what to keep updated**, tick what
  you want or choose a whole group, then set the days and hours. The same place
  shows what shares each schedule, what is waiting, how the last update went, and
  what Patrol can't update yet with the setup it needs.
- **From waiting security updates:** under **Needs you**, select **Let Patrol keep
  them updated**.
- **For one machine or container:** open it, then **Patrol**, then **Updates**.

| Where | What Patrol installs | What it needs |
| --- | --- | --- |
| Debian, Ubuntu and other systems that use APT | The waiting system updates. It never removes a package or restarts the machine, and tells you when a restart is needed | A current Pulse agent that runs as its systemd service, with commands and package update checks turned on. [How to turn them on](UNIFIED_AGENT.md) |
| A Debian or Ubuntu LXC container | The same, inside it | The Pulse agent on its Proxmox node, set up as above. Nothing has to be installed in the container. A Pulse agent inside it works too |
| A Proxmox machine itself | Nothing. Proxmox needs a full upgrade, which can also remove packages. Update it in Proxmox, under **Updates** | Patrol still says when updates are waiting. The same goes for Proxmox Backup Server and Proxmox Mail Gateway. Inside a VM or container, Patrol recognizes them when they are connected to Pulse or when an update for them can be installed. Don't add a schedule to one that is not connected |
| A VM | The same, inside it | The Pulse agent inside it |
| A Docker container | The latest version of its image | Commands turned on for the agent on its host. Containers from a registered Compose file, and containers that share a network with others, still need your review each time |

- **Patrol looks first.** Many machines and containers never look for new updates
  by themselves. When nothing seems to be waiting, Patrol refreshes the package
  lists once in each window, then installs what turned up. Until then, Patrol
  doesn't call a system up to date when its lists are missing or over a month old.
  If a refresh fails, Patrol says why when APT names a common cause, such as DNS or
  a full disk. Otherwise the Pulse agent's log on the machine has the details.
- **Update now.** Select **Update now** on one machine or container, or **Update
  … now** for everything that shares a schedule. Patrol starts within a minute or
  two instead of waiting for the window, and the same rules apply.
- **One at a time.** Patrol updates one machine or container at a time. When
  several wait for the same versions of APT packages, or the same new image, the
  first one gets them alone. The others wait until it has worked for 15 minutes.
  If the update failed or broke something, they don't get it until you select
  **Carry on** for the first one, or turn its schedule off. If Patrol can't tell
  after 30 minutes, the next one goes ahead, also alone. What was updated longest ago
  goes first.
- **Choose what goes first.** Select **Change** on a schedule, then choose a
  machine you can do without for a moment under **Update first**. The others get
  the same updates once it has worked for 15 minutes. If it is off or can't be
  updated, they don't wait for it.
- **When there isn't enough time.** If a window ends before Patrol gets to something, the update check
  on that machine says so.
- **It checks that everything still works.** Before an update, Patrol notes what
  works: whether the machine or container is running, its
  [availability checks](CONFIGURATION.md) and its connected app. It looks at the
  same things for 15 minutes afterwards. If one of them goes wrong and stays wrong
  for three minutes, Patrol tells you under **Needs you**, stops updating that
  machine and says what you can go back to: the earlier image of a container, or
  the last backup from before the update. Patrol doesn't go back by itself. To let it notice more, add an
  availability check or connect the app.
- **Backups first.** For a VM or LXC container you can require a recent backup.
  New schedules ask for one from the last 7 days, and **Update now** follows the
  same rule. Without one Patrol installs nothing and says so. Patrol doesn't make
  backups. When you install updates yourself on the **Software updates** page, the
  review shows how old the last backup is, but doesn't stop you.
- **The guest you chose.** Proxmox can give the ID of a deleted guest to a new
  one. If that happens, or a new Pulse agent starts to answer for a VM or
  container, Patrol installs nothing there until you select **Carry on**. After
  that, only a backup made since then counts for a new guest. If you delete the schedule
  and make a new one instead, an old backup under the same ID can still count.
- **When something goes wrong.** A machine that is slow gets a minute to answer. If it
  is too busy, or an update can't start for another reason, nothing is changed and Patrol
  tries again every 10 to 15 minutes, up to 8 times in the same window. If something about
  the machine changed since Patrol planned the update, it plans again. If an update fails
  partway, Patrol tells you and stops updating that machine until you select
  **Carry on** next to it, under **Your instructions**. Changing the days or hours
  doesn't start it again.
- **When a schedule can't run.** If Patrol can't do what you asked, for example
  because commands were turned off or there was no recent backup, it is listed
  under **Needs you** with the reason. Each update Patrol installed or skipped is
  listed by name under **Activity**. A reason that lasts is listed there once, not
  every night. Select **Updates** there to see only those.
- **You can always stop it.** An administrator can select **Stop all changes** under
  **Your instructions**. Pulse then installs no updates on what it monitors and
  carries out no action, for anyone, until somebody selects **Allow changes again**.
  It covers one organization. It doesn't cover updating Pulse itself or adding
  agents. If Pulse can't save it, for example because its disk is full, it still
  stops, but only until Pulse restarts, and the page says so. That, and a **never
  automatic** setting on a resource, win over every schedule. It also cancels every
  **Update now** that has not started. The end of the window stops new updates from
  starting. An update that has already begun is always finished, because breaking
  it off could leave the machine half updated.

Every update is on record in **Alerts → Actions** with who set the schedule. A schedule
belongs to the machine, so it keeps running when the person who set it leaves or loses
their access. Turn it off if it should end. It allows only updates. It does not change the [Patrol mode](#patrol-modes), and only
someone who may approve and run actions can set one.

### Operational objectives and model-authored observers

A Patrol objective keeps the outcome you want, for example “keep camera streams
available”. You don't have to write every application-specific check. Active objectives are included as
value-oriented context in applicable Patrol runs. When an objective has no
observer, the configured model can use `patrol_propose_observer` to translate
that outcome into a bounded, versioned read-only observer proposal using the
estate context and tools available on that installation.

The proposal boundary is intentionally not an execution boundary. Pulse owns
the observer identity, revision, SHA-256 digest, encrypted local persistence,
declared trigger kind, and read-only posture. A model cannot mark its proposal
validated, install it, give it action authority, or claim that monitoring is
active. Coverage remains `uncovered` until a core-owned validator, sandbox
installer, runtime, and health lease have actually accepted the artifact. This
keeps the intelligence in the model while keeping continuity and authority in
Pulse. It also avoids calling a model repeatedly when a future cheap local observer
can handle the steady-state signal. Deleting a saved objective uses inline
**Confirm delete** / **Cancel** controls inside the Patrol objectives panel
rather than a browser dialog.

### The Patrol attention queue

With AI turned on, find **More Patrol can do** on the **Overview** tab and select **Review** next to **Look into N active alerts**. It opens a decision inbox headed "N decisions need you" (or "No decisions are waiting"), a single operator queue
projected from Pulse's canonical alert lifecycle. It combines current
operational state with evidence quality and protection context; it does not
create a second finding lifecycle.

- **Active** contains open work plus stale or unknown collection states that
  still require a decision.
- **Acknowledged and suppressed** opens the items you already dealt with. They
  don't count as active work. Resolved items are not listed here.
- **Stale or unknown** means Pulse lacks current enough evidence. It is never
  shown as healthy or resolved.
- A calm **Nothing needs you right now** message (and quiet-work reassurance)
  appears only when Patrol is enabled, has completed a fresh healthy check with
  current coverage (at least one resource checked), and no active item exists.
  When Patrol still needs setup, is off, has not finished its first check, is
  currently checking, failed its last check, has stale coverage, or recorded no
  resource coverage, an empty Inbox shows **No items in your Inbox** with that
  readiness state instead of treating the empty view as proof of health. For an
  uncovered check, it explains: "The last Patrol check recorded no resource
  coverage. Check your monitored resources." An unavailable lifecycle evaluation
  says so explicitly.
- When a full Patrol check covers zero resources, Patrol skips provider
  analysis and records an `error` run with `error_code` `no_resources` and
  summary **No resources checked** ("Patrol could not assess infrastructure
  health because the check covered no resources.") instead of marking the run
  healthy, and Patrol status reports unhealthy. Older persisted healthy full
  runs with zero resources checked are corrected to `error` (`no_resources`) on
  history load while retaining their timestamps, findings, model usage, and tool
  evidence. Run history suppresses the provider-retry primary action for
  `no_resources` runs because the gap is missing monitored-resource coverage
  rather than a provider failure.
- When a completed check files no finding but observes a host filesystem at or
  above its configured host alert threshold, Patrol records the run with status
  `observations` (shown as an **observation** status badge and a **High
  filesystem usage** badge in run history) instead of marking it healthy. An
  empty **Inbox** then heads with **Latest check** and shows **High filesystem
  usage** with the observed mount and usage summary rather than **Nothing needs
  you right now**. This keeps a single high reading visible even while the
  alert engine waits for another sample or before a disk alert fires. Stale
  agent disk readings and mounts outside the check's scope are not used.
- The Patrol setup card stays interactive while Patrol is off so you can
  configure a provider and check model readiness without turning scheduled
  scans on first. Alert-backed items still appear in **Inbox** independently,
  and completed setup points to **Inbox** and **Activity**.
- Operational Patrol panels surface inline retryable error notices (**Retry**
  or **Retry history**) when investigation history, action lookups, run
  tool-call traces, Weekly Digest, or verified-outcome reads fail rather than
  presenting read errors as empty or legacy states. Relative timestamps, Patrol next-check countdowns, coverage
  staleness and readiness checks, pending approval expiry ticks, and 7-day
  reminder previews anchor to live Pulse server wall time (synced from
  same-origin non-cached HTTP `Date` headers and live WebSocket `pong`
  timestamps, never snapshot `lastUpdate` timestamps), so workstation browser
  clock skew cannot mark Patrol coverage falsely stale or due now or mark live
  approvals as expired. Published releases through v6.10.0 do not yet include
  this server-clock anchoring.

Select an item to see the affected resource, impact, next step, typed evidence,
protection posture (shown only when the item carries one), and lifecycle
timeline.

Open items can be acknowledged directly. Suppression is temporary and requires
an operator reason plus a bounded expiry; it never resolves the detector's
finding. Eligible Pulse Pro Docker health items can offer a governed restart.
That journey uses the canonical action plan, approval, execution, audit, and
verification APIs. A successful command does not resolve the attention item;
fresh detector evidence must still confirm recovery.

### What Patrol Sees

Every patrol run passes the LLM comprehensive context about your environment:

| Data Category | What's Included |
|---------------|-----------------|
| **Proxmox Nodes** | Status, CPU%, memory%, uptime, 24h/7d trend analysis |
| **VMs & Containers** | Full metrics, backup status, OCI images, historical trends, anomaly evidence |
| **Storage Pools** | Usage %, capacity estimates, type (ZFS/LVM/Ceph), growth rates |
| **Docker/Podman** | Container counts, health states, unhealthy container lists |
| **Kubernetes** | Nodes, pods, deployments, services, DaemonSets, StatefulSets, namespaces |
| **TrueNAS** | Pools, datasets, disk health, SMART status, replication, alerts |
| **PBS/PMG** | Datastore status, backup jobs, job failures, verification status |
| **Ceph** | Cluster health, OSD states, PG status |
| **Agent Hosts** | Load averages, memory, per-mount filesystem usage (evaluated against host disk alert thresholds), RAID status, temperatures |

### Model-Bound Context

Beyond raw metrics, Patrol prepares structured evidence for the model:

- **Trend summaries** — 24h and 7d samples showing `growing`, `stable`, or `declining` behavior
- **Baseline evidence** — Z-score anomaly evidence from historical metrics
- **Capacity estimates** — "Storage pool reaches 95% in about 12 days at current growth rate"
- **Infrastructure changes** — Detected config changes, VM migrations, new deployments
- **Resource relationships** — Related events and topology context
- **User notes** — Your annotations explaining expected behavior
- **Dismissed findings** — Respects your feedback and suppressed alerts
- **Investigation context** — Uses prior alert context, Patrol run history, and resource timelines

### Deterministic Evidence Extraction

Before the model starts, Pulse goes through the current readings itself and flags
what stands out. The flags tell the model where to look first. They are not
findings, and Pulse does not convert them into Pulse-authored findings. See
[Patrol architecture](PATROL_ARCHITECTURE.md#deterministic-signal-detection-and-verification).

| What Pulse flags | When |
|------------------|------|
| CPU, memory, disk and storage use | At or close to your alert limit |
| A mounted filesystem on a machine | At or above its own disk alert limit |
| An unusual reading | Far from what Pulse has learned is normal |
| A disk or storage that is filling up | Likely full within 30 days |
| Proxmox backups | A running guest has no backup, or the last one is more than 48 hours old |
| Disk health | The disk reports a problem, runs hotter than its alert limit, or is an SSD with less than 20% of its life left |
| Containers | The health check fails, it restarted 3 times or more and hasn't settled, or it stopped cleanly without an alert |
| Active alerts | All of them, except a waiting container image update |
| Connections | Pulse lost contact with the system, or a running guest doesn't answer |

Your alert limits also decide what Patrol flags. Change them under **Alerts**.

### Examples of What Patrol Catches

| Issue | Severity | Example |
|-------|----------|---------|
| **Disk approaching capacity** | Warning/Critical | Storage growing toward full with concrete time-to-threshold evidence |
| **Backup failures** | Warning | PBS job failed, no backup in 48+ hours |
| **Storage issues** | Critical | PBS datastore errors, ZFS pool degraded |
| **Ceph problems** | Warning/Critical | Degraded OSDs, unhealthy PGs |
| **Kubernetes issues** | Warning | Pods stuck in Pending/CrashLoopBackOff |
| **SMART failures** | Critical | Disk health check failed, pending sectors, offline uncorrectable sectors, or NVMe media errors |

### What Patrol Ignores (by design)

Patrol is **intentionally conservative** to avoid noise:

- Small baseline deviations ("CPU at 15% vs typical 10%")
- Low utilization that's "elevated" but fine (disk at 40%)
- Stopped VMs/containers that were intentionally stopped
- Brief spikes that resolve on their own
- Anything that doesn't require human action
- Conditions already fully covered by the normal alert lifecycle unless the model finds additional context that changes the operator decision

> **Philosophy**: If a finding wouldn't be worth waking someone up at 3am, Patrol won't create it.

### Finding Severity

- **Critical**: Immediate attention required (service down, data at risk)
- **Warning**: Should be addressed soon (disk filling, backup stale)

Note: `info` and `watch` level findings are filtered out to reduce noise.

### Managing Findings

Findings can be managed via the UI or API:

- **Resolve**: Mark as fixed (finding will reappear if the issue resurfaces)
- **Dismiss**: Record feedback about this finding; use **Reopen** to undo its dismissal
- **Create rule**: Permanently auto-dismiss future findings for the selected resource and category

Dismissed and resolved findings persist across Pulse restarts.

Callers without action-execution authority can still dismiss or resolve
findings they can see, but adding free-text dismissal or resolution notes, or
saving a finding note, requires action-execution authority (`HTTP 403`,
`action_capability_denied`) because those notes enter Patrol's prompt context
on later runs. Patrol run summaries, findings, and the model's analysis remain
readable by authorised callers, while raw host tool outputs in Patrol run
history (`?include=tool_calls`), live streams, and investigation transcripts
are withheld unless the caller has action-execution authority.

#### Remove a rule created by mistake

**Reopen** undoes an individual finding's dismissal, not a separately created
rule. Removing a created rule allows future matching findings to appear again; it
does not resolve a problem or automatically reopen previously dismissed
findings. It leaves the other rules and finding history intact.

##### Use the rule controls when available

1. Sign in as an authorised administrator and select the correct organisation.
   Open **Patrol → Activity** and expand **What Patrol ignores for good**, or follow
   **Manage suppression rules** from the finding's rule-creation control.
2. Match the resource, category, reason and **Rule ID** before choosing
   **Remove rule**. **All resources** or **All categories** means a broad rule,
   not just the finding you were looking at.
3. Review the exact scope in the confirmation and choose **Remove this rule**.
   **Cancel** leaves the rules unchanged.
4. Check that the selected row disappears and Pulse reports **Rule removed**.
   If removal cannot be confirmed, choose **Reload rules** and check that exact
   ID before trying again: a lost response does not prove deletion failed.

After an organisation or access change, reload the rules in the intended
organisation before making another change. If you cannot load or verify them,
stop; do not bypass the failure with the console workaround. Other rules may
still cover the same scope, so removal does not guarantee a new finding.
To undo an individual dismissal, use **Reopen finding** in **Everything
Patrol found** instead.

##### Older builds without rule controls

In v6.4.5, **Create rule** has no corresponding rule-list or delete control in
the UI. If your build has no **What Patrol ignores for good** control, the existing API
workaround below can remove one manual rule without an upgrade or restart.
It is not a way around denied access or a failed removal in the UI.

For a rule made with **Create rule**, sign in normally to Pulse in an
authorised administrator's browser session, select the correct organisation,
and open that Pulse tab's developer console. Review the following snippet
before running it. It lists only manually created rules, asks for one exact
ID, and confirms its resource, category and reason before deleting it. Cancel
either prompt to leave the rules unchanged. Keep the list private: resource
names and reasons can describe your infrastructure.

No password, API token or session cookie needs to be copied or pasted. The
browser supplies its existing session; the snippet reads only the normal
CSRF and organisation cookies locally. Do not switch organisation while it
runs, use it on another website, disable authentication/CSRF protection, or
edit Pulse's data files. A token-only login or an expired session may not
support this workaround: stop on an authentication or missing-CSRF error
instead of inserting credentials into the snippet.

```javascript
(async () => {
  const cookie = (name) => {
    const row = document.cookie.split(';').find((part) => part.trim().startsWith(`${name}=`));
    return row ? decodeURIComponent(row.trim().slice(name.length + 1)) : '';
  };
  const org = cookie('pulse_org_id') || 'default';
  const headers = {
    Accept: 'application/json',
    'X-Requested-With': 'XMLHttpRequest',
    'X-Pulse-Org-ID': org,
  };
  const readRules = async () => {
    if ((cookie('pulse_org_id') || 'default') !== org) throw new Error('Organisation changed; stop.');
    const response = await fetch('/api/ai/patrol/suppressions', {
      credentials: 'same-origin', redirect: 'error', cache: 'no-store', headers,
    });
    if (!response.ok) throw new Error(`Rule list failed (HTTP ${response.status}); stop.`);
    const rules = await response.json();
    if (!Array.isArray(rules)) throw new Error('Unexpected rule list; stop.');
    return rules.filter((rule) => rule && rule.created_from === 'manual');
  };
  const rules = await readRules();
  console.table(rules.map((rule) => ({
    id: rule.id, resource: rule.resource_name || rule.resource_id || 'Any resource',
    category: rule.category || 'Any category', reason: rule.description,
  })));
  const id = prompt('Enter one exact rule ID from this list, or Cancel to keep all rules.');
  if (id === null || !id.trim()) return;
  const matches = rules.filter((rule) => typeof rule.id === 'string' && rule.id === id.trim());
  if (matches.length !== 1) throw new Error('ID must match exactly one listed manual rule; stop.');
  const rule = matches[0];
  if (!confirm(`Delete only ${rule.id}?\nResource: ${rule.resource_name || rule.resource_id || 'Any resource'}\nCategory: ${rule.category || 'Any category'}\nReason: ${rule.description}\nFuture matching findings may appear again.`)) return;
  if ((cookie('pulse_org_id') || 'default') !== org) throw new Error('Organisation changed; stop.');
  const csrf = cookie('pulse_csrf');
  if (!csrf) throw new Error('No browser CSRF token; stop and sign in normally, without pasting tokens.');
  const response = await fetch(`/api/ai/patrol/suppressions/${encodeURIComponent(rule.id)}`, {
    method: 'DELETE', credentials: 'same-origin', redirect: 'error',
    headers: { ...headers, 'X-CSRF-Token': csrf },
  });
  if (!response.ok) throw new Error(`Deletion not confirmed (HTTP ${response.status}); stop.`);
  if ((await readRules()).some((remaining) => remaining.id === rule.id)) {
    throw new Error('Rule is still listed; removal was not verified.');
  }
  console.info('Selected rule is no longer listed. Other rules were not deleted.');
})().catch((error) => console.error(error.message));
```

A failed or lost response is not confirmation of removal. Do not blindly run
the deletion again: refresh the rule list first (open
`/api/ai/patrol/suppressions` in the same signed-in Pulse browser) and check the
selected ID. If the rule is absent, it was already removed. If you cannot
verify the result, stop and report only the HTTP status or error, not cookies,
tokens or the full rule list. Entries whose `created_from` is `finding` or
`dismissed` are individual finding decisions and are deliberately excluded
from this snippet.

Every active finding shown or returned to a Patrol run must receive an
explicit `present`, `resolved`, or `uncertain` assessment. Silence is not an
all-clear signal. `present` refreshes current evidence, `resolved` remains
subject to deterministic verification, and `uncertain` keeps the finding open
and makes the run visibly inconclusive.

### Patrol model qualification

The Assistant model matrix below proves Assistant orchestration only. Patrol
recommendations are published separately from live, reversible canary faults,
healthy controls, normal collection paths, scenario-owned ground truth, and
track-specific launch gates. See
[Pulse Patrol autonomous operations and real-world qualification](AI_PATROL_QUALIFICATION.md)
for the catalogue, methodology, safe lab boundary, full-track local suite,
privacy-allowlisted community evidence export, and publication command.

---

## Patrol Modes

Patrol supports four modes that decide how far Pulse can go after it finds an issue:

| Mode | Behavior | Plan |
|-------|----------|------|
| **Watch only** | Detect issues only. No investigation or fixes. | Community (BYOK) |
| **Ask first** | Investigates findings and proposes fixes. All fixes require approval before execution. | Pro / Business / hosted Cloud / MSP / Enterprise |
| **Safe auto-fix** | Runs low-risk fixes for warnings automatically and verifies results. Critical findings and every other action still need approval. | Pro / Business / hosted Cloud / MSP / Enterprise |
| **Autopilot** | Runs the [actions that may run by themselves](AI_AUTONOMY.md#actions-that-may-run-by-themselves) automatically, also for critical findings, and verifies results. Use only in environments where this is acceptable. | Pro / Business / hosted Cloud / MSP / Enterprise |

Community and Relay installs can still run scheduled Patrol findings with BYOK. Watch only remains the free-first baseline, while investigation, proposed fixes, and fix execution are paid AI-operations capabilities rather than a core monitoring limit. Relay is no longer sold, and continuing Relay subscribers receive Pro capabilities, including investigation and governed fixes, at their current price.

On the Pulse Pro runtime, an install that has never chosen a Patrol mode starts in **Ask first** so warning and critical findings are investigated without an extra step. Until you choose, the Patrol header explains this and offers **Keep Ask first** or **Switch to Watch only**. Either choice is saved and dismisses the notice, and any mode you have already saved is never changed.

Activating a Pro, Business, or MSP licence on the public Community build keeps Patrol in **Watch only** until the installation runs the private Pulse Pro runtime. The Patrol header displays **Pulse Pro runtime required** directly beside **Watch only** (and the container update risk notice in Patrol settings shows the same runtime notice) with a **Switch to Pulse Pro** button that opens **Settings → System → Plans & Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab). From that **Plan** tab, eligible systemd and Proxmox VE LXC installs can switch in place, Docker installs receive registry-login-first commands that save the digest-pinned `PULSE_IMAGE` in `.env` before pulling and recreating the container (so later `docker compose up -d` runs stay on Pulse Pro), and other deployments can select **Open Pulse Pro downloads**, which leads to `https://pulserelay.pro/download.html` without buying another licence or resetting data. Preview (`beta`/`rc`) builds automatically resolve their matching Pulse Pro preview channel (`rc`) rather than refusing the switch against an older stable release. See [Patrol Modes and Autonomy](AI_AUTONOMY.md) and [Switching from Community to the Pulse Pro Runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime).

### Investigation Configuration

| Setting | Default | Description |
|---------|---------|-------------|
| `MaxEvidenceCalls` | 10 | Maximum evidence-tool calls per investigation. The terminal typed proposal is reserved separately |
| `MaxTurns` | 12 | Internal provider-response safety ceiling derived from the evidence budget (budget + proposal + final summary) |
| `Timeout` | 10 min (25 min on local Codex/Claude subscription CLIs) | Maximum duration per investigation. Explicit overrides clamp to 60–1,800 seconds (1–30 minutes) |
| `MaxConcurrent` | 3 (1 on Ollama and on local Codex/Claude subscription CLIs) | Maximum concurrent investigations. Ollama and local subscription CLIs run one investigation at a time |
| `MaxAttemptsPerFinding` | 3 | Maximum investigation attempts per finding |
| `CooldownDuration` | 1 hour | Cooldown before re-investigating |
| `FixRetryCooldownDuration` | 20 min | Shorter cooldown after `fix_failed` or `fix_verification_failed` |
| `TimeoutCooldownDuration` | 10 min | Shorter cooldown for timeout failures (failed runs without a conclusion carry no extra cooldown) |
| `VerificationDelay` | 30 sec | Wait before verifying fix |

### Investigation Outcomes

| Outcome | Meaning |
|---------|---------|
| `resolved` | Issue resolved during investigation |
| `fix_queued` | Fix proposed, awaiting approval |
| `fix_executed` | Fix auto-executed successfully |
| `fix_failed` | Fix attempted but failed |
| `fix_rejected` | Operator rejected the queued fix |
| `fix_verified` | Fix worked, issue confirmed resolved |
| `fix_verification_failed` | Fix ran but issue persists |
| `fix_verification_unknown` | Fix ran, but post-fix verification was inconclusive (next scheduled Patrol assessment follows up) |
| `needs_attention` | Requires human intervention |
| `cannot_fix` | Issue cannot be automatically fixed |
| `timed_out` | Investigation timed out or was closed overdue by stuck-run recovery |
| `unclassified` | Investigation finished, but its conclusion could not be classified |
| `interrupted` | Cancelled by a Pulse restart or shutdown (counts toward the three-attempt cap with no extra cooldown) |

---

## Pulse Assistant chat (retired)

The in-app Pulse Assistant chat window and its Settings page have been retired.
Patrol is the built-in operator, and the governed tools the chat used are
available to external agents through `pulse-mcp` (see
[Using Pulse from Claude Code, Codex, and other agents](#using-pulse-from-claude-code-codex-and-other-agents)).
An alert's **Have Patrol investigate** button starts a targeted Patrol check on
the alert's resource; its findings appear on the Patrol page.

Pulse Mobile keeps its chat tab until the app retires on 31 March 2027. It uses
the chat action level saved before the retirement, and the chat model override
if one was saved, otherwise the default model from **Provider & Models**. The web
settings no longer set the action level or the override; removing the provider
an override names clears it, and Mobile chat then uses the default model.

To keep automated actions away from a specific guest, lock it: open the guest,
choose **Manage**, turn on **Never auto-remediate** under Operator overrides,
and save. Pulse then refuses typed actions that target that resource, including
approved ones.

---

## Weekly summary and email

Pulse's weekly summary adds up Patrol's AI activity over the last seven days.
Open **Patrol → Activity** and look for **AI checks this week**. Use **Settings → Support → Data & Reports** (`/settings/support/reporting`)
to schedule the same summary by email. The card, weekly email and **Report type**
selector are included in **v6.5.0**. An older build can lack these controls.

This is a summary of recorded activity, not a complete audit or proof that every
resource is healthy. Use individual findings, run history and **Alerts → Actions** for
the result of a particular investigation or fix.

### Read the summary

The card normally says **Last 7 days**: a rolling window, not a calendar week.
If it adds **Runs since … (older runs are no longer kept)**, its run history covers
only part of that window. Refreshing the card reads existing records; it does
not run Patrol or recover missing history.

| Line | What it means and what to check |
| --- | --- |
| **Patrol runs** | Retained runs, checks and failures in the window. The resource count is the largest number checked in one run, not a count of distinct resources across the week. Read run history for failed or missing checks. |
| **New issues** | New-finding totals recorded by those runs. The open severity counts concern findings detected within the window; older open findings are not included. Check the full findings list before concluding that nothing needs attention. |
| **Issues resolved** | Recorded automatic resolutions plus manual resolutions still retained. Dismissed and muted findings are described separately. A cleared finding does not establish that an action ran or was independently verified. |
| **Investigated** | Recorded investigation outcomes on retained findings. “Fix run, result unknown” is not a verified fix; open the finding for its result and remaining work. |
| **Fixes run** | Actions recorded as successfully executed. “Verified afterwards” is a separate count. Review failed actions and waiting approvals in **Alerts → Actions**. Do not run an action again merely to increase the count. |
| **Estimated spend** | Recorded Patrol model calls and their estimated USD cost, not an invoice or all Assistant usage. If some calls have no known price, the displayed amount is incomplete, not a zero-cost result. Check [Cost Tracking](AI.md#cost-tracking). |

The displayed mode is Patrol's **current** mode, not a history of mode changes.
Watch-only mode can explain why investigations or fixes were not performed,
but changing mode is not a repair for an empty summary.

### Schedule the weekly email

Scheduling requires the **advanced reporting** entitlement and an account
allowed to manage report schedules. Reading the Patrol card does not itself
grant scheduling access. See [Plans and entitlements](PULSE_PRO.md).

1. Check that email notifications are **enabled and configured** under
   **Alerts → Notifications**. Listing recipients on a schedule does not
   configure a mail provider or enable email. Saving an enabled email schedule
   without enabled, valid SMTP settings and at least one resolved recipient is
   rejected with HTTP 400 (`email_not_ready`).
2. Open **Settings → Support → Data & Reports** (`/settings/support/reporting`), choose **Create schedule**, then set
   **Report type** to **Patrol weekly summary**.
3. Enter a schedule name, weekday, time and an IANA **Timezone**, such as
   `Europe/London`. The summary is weekly, covers the last seven days, and is
   sent as HTML and plain text email. It is not a PDF/CSV attachment, a
   resource/tag-filtered report, or a saved disk copy. Missed scheduled runs
   within 24 hours run automatically. Older ones are marked **Failed** with the
   date they were due, and **Retry** sends that summary.
4. Set **Email recipients** deliberately. Blank uses the existing email
   notification recipients; if none are configured, delivery can fall back
   to the sender address. If neither recipients nor a sender address is
   configured, saving or running the schedule fails with `email_not_ready`.
   Use explicit authorised recipients to avoid ambiguity. The email can contain
   resource names, findings and costs.
5. Save with **Enabled** selected for automatic runs. **Run** sends a real
   email; it is not a preview or a test of future scheduled delivery. Use it
   only when those recipients should receive the summary.

The Report type choice appears when the session reports AI as enabled. An
existing summary keeps its type when edited after AI is switched off. If the
choice is missing, check the installed version, current workspace, AI settings
and reporting access; do not change Patrol's autonomy mode, re-enrol agents or
create an API token just to reveal it.

### Check a missing email or empty summary

- **No recorded runs:** check Patrol's enabled state, configured provider,
  ordinary run history and errors. “Patrol has not run” can also reflect an
  unavailable Patrol service, not proof that the environment had no problems.
  Do not force a run, restart Pulse or change retention just to fill the card.
- **Retry scheduled (`retrying`) or Failed (`failed`):** read
  **Last run** and the saved error in **Settings → Support → Data & Reports**.
  On a narrow screen, use the same signed-in page at a wider viewport to see
  that column. Running an email schedule checks SMTP settings before sending, so
  a missing Patrol service and missing email configuration are different
  failures. Transient mail-server failures retry automatically up to 3 attempts
  (after 1 minute, then 5 minutes) while the schedule is enabled. Use **Retry**
  (`POST /api/admin/reports/schedules/{id}/run?retry=true`) only after fixing
  the cause to replay the saved window. Preserve the original error. Do not
  repeatedly trigger runs or send synthetic alerts to diagnose failures.
- **Delivery unconfirmed (`unconfirmed`):** the mail connection ended before the
  server confirmed acceptance, so the recipient may already have received the
  summary. Check the recipient mailbox or mail-server log before using **Retry**
  to avoid sending a duplicate email.
- **Email accepted (`ok` / `sent`) but no email received:** that status means
  Pulse's mail server accepted the message, not that the message reached the
  recipient's inbox. Check the selected recipients and the mail provider's delivery or
  rejection record, then the mailbox's filtering. A successful alert Test does
  not prove that this schedule ran or used the intended recipients.
- **Email links missing:** links depend on the configured Pulse public URL.
  Open Patrol in your existing authenticated browser; do not make Pulse
  publicly accessible or disable TLS to make an email link work.

Keep full mail errors, recipient addresses, credentials and exports private.
Share only a locally reviewed, redacted error and the relevant schedule time
and outcome; see [Getting Help](TROUBLESHOOTING.md#-getting-help).

### Honest limits of the data

- Run history retains at most **100 runs**. Event-triggered activity can
  exhaust it before seven days. The partial-window notice concerns run
  retention only; its absence does not certify all other lines as complete.
- Resolved findings can be purged after **24 hours**, and dismissed findings
  after **30 days**. Manual resolutions, dismissals and investigation outcomes
  on purged findings can disappear from these totals. Automatic resolution
  totals come from retained runs, so the lines need not reconcile exactly.
- Actions have their own retained audit records, but the digest reads a bounded
  set and can show an empty action line when that source is unavailable.
  Check **Alerts → Actions** itself. Zero in this summary is not proof that no action
  took place. Pending approvals can include actions created before the window.
- Model spend depends on recorded usage and known prices. This summary cannot
  establish that caching, a budget limit or a provider's bill is correct.

### API

For an existing authenticated integration, `GET /api/ai/patrol/digest` requires
`ai:execute` scope. Optional `days` is an integer from **1 to 30**, default
**7**; invalid values return 400. Scheduled email always uses seven days.
The response groups `window`, `mode`, `runs`, `findings`, `investigations`,
`actions`, `alerts` and `spend`. `window.history_complete` and
`window.history_since` describe the run-retention limitation above, not a
whole-report completeness guarantee.

A zero response can be returned when the Patrol service is unavailable.
Authentication, scope or transport errors are not a zero result. Prefer the
signed-in card for a one-off check; never extract a session cookie or put an
API token in a command, URL or public report. See [API authentication](API.md#-authentication)
for the private header-file approach when an integration needs it.

## Configuration

Configure providers in the UI: **Settings → Pulse Intelligence → Provider & Models**

### Supported Providers

- **Anthropic** (API key)
- **OpenAI** (with optional `openai_base_url` override)
- **OpenRouter**
- **DeepSeek**
- **Google Gemini**
- **Z.ai** (GLM models via the OpenAI-compatible API, with optional `zai_base_url` override)
- **Groq**
- **Mistral**
- **Cerebras**
- **Together AI**
- **Fireworks AI**
- **Ollama** (self-hosted, with tool/function calling support and optional `ollama_base_url` override)
- **ChatGPT plan** (preview): sign in with ChatGPT to use your own Plus or Pro
  plan, without an API key. See [Use your ChatGPT plan](#use-your-chatgpt-plan)
- **Codex subscription (local)** — uses an installed Codex CLI signed in with
  ChatGPT; no OpenAI API key is required or forwarded
- **Claude subscription (local)** — uses an installed Claude CLI signed in
  with a Claude plan; no Anthropic API key is required or forwarded
- **OpenAI-compatible base URL** (via `openai_base_url` for llama.cpp, LocalAI,
  LM Studio, and other compatible servers. The API key is optional when the
  custom endpoint is intentionally keyless)
- **OpenCode Go plan**: use the **OpenAI** card. Enter your OpenCode API key,
  and set **Custom Base URL** to `https://opencode.ai/inference/go/openai/v1`

Legacy Anthropic OAuth fields may still appear in stored settings so existing
installs can disconnect and clear old tokens, but Anthropic OAuth is not a
supported runtime authentication method and does not make Anthropic configured.

Changing an OpenAI, Z.ai, or Ollama provider's base URL to a different server
origin requires re-entering its saved API key or password so Pulse never
replays a write-only credential to another server.

Custom Ollama (`ollama_base_url`) and OpenAI-compatible (`openai_base_url`,
`zai_base_url`) base URLs are validated and normalized at save time without a
trailing slash. Non-HTTP(S) schemes, embedded `user:pass@` credentials, query
strings, and fragments return HTTP `400` and leave the saved value untouched,
while an empty value resets to the registry default. Valid overrides accept
`http://` and `https://` targets on loopback and private LAN networks so local
model servers work, while still blocking link-local, multicast, and unspecified
addresses. Cloud metadata and instance-credential endpoints (`169.254.169.0/24`,
`169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`,
`192.0.0.192`, `168.63.129.16`, and `metadata.google.internal` / `metadata.goog`
with or without a trailing dot, including IPv4-mapped and IPv6 transition forms)
are always blocked ahead of every allow flag.

### Use your ChatGPT plan

Patrol and Assistant can run on a ChatGPT Plus or Pro plan you already pay for.
This is a preview, it works only when you host Pulse yourself, and OpenAI decides
which accounts can share their plan with other apps.

1. Open **Settings → Pulse Intelligence → Provider & Models**, expand
   **ChatGPT plan** and select **Continue with ChatGPT**.
2. Sign in on the OpenAI page and allow Pulse to use your plan.
3. Your browser then opens an address that starts with `http://127.0.0.1` and says
   that the page can't be reached. That is expected. Copy the whole address, paste
   it into Pulse and select **Finish sign-in**.

The address works once and for 15 minutes, and only for the sign-in that Pulse just
started. Don't share it with anyone.

What Patrol and Assistant do counts towards the limits of your plan. Pulse never
switches to paid API use when a limit is reached. Patrol reports the limit and tries
again on its next run. See what is left at
[chatgpt.com/settings/usage](https://chatgpt.com/settings/usage). Your ChatGPT plan
and a Pulse license are separate, and you don't need Pulse Pro for this.

As with any cloud provider, the infrastructure details that Patrol and Assistant work
with are sent to OpenAI. Pulse keeps the sign-in encrypted in `ai_chatgpt.enc` in its
data directory and sends it only to OpenAI. Its requests go to `auth.openai.com` and
`api.openai.com`, so allow both if you restrict outbound traffic. To sign out, select
**Remove**. Pulse deletes the sign-in and asks OpenAI to cancel it.

If Pulse says that your sign-in has ended, sign in again in the same place. This
happens when you withdraw access in ChatGPT or when Pulse hasn't used the plan for
about 30 days. If it says that the sign-in could not be verified, check the clock of
the Pulse server.

### Local subscription-agent routes

The local subscription routes are explicit, same-machine transports for
self-hosted Pulse. Enable one under **Provider & Models** only when the Pulse
process runs as a user that can execute the corresponding CLI and read that
CLI's existing login. Pulse does not copy, store, refresh, or expose the CLI's
OAuth credentials. It also constructs a strict child-process environment that
does not forward API-key environment variables such as `OPENAI_API_KEY` or
`ANTHROPIC_API_KEY`, Pulse secrets, cloud credentials, or unrelated tokens,
preventing an installed API key from silently changing the billing route.

On a standard Linux systemd install, Pulse runs as the `pulse` account with
`HOME=/opt/pulse`. Install the selected CLI for that account (its supported
user-local binary directory is `/opt/pulse/.local/bin`) and complete the login
as that account; a CLI installed or authenticated only as `root` is
intentionally unavailable to Pulse. For Claude, verify the service identity
with:

```bash
sudo -u pulse env HOME=/opt/pulse PATH=/opt/pulse/.local/bin:/usr/local/bin:/usr/bin:/bin claude auth status --json
```

If it is not logged in, run `claude auth login` with the same `sudo -u pulse`
environment, restart `pulse.service`, and retry the provider test. Pulse also
accepts an absolute executable override through `PULSE_CLAUDE_CLI_PATH` or
`PULSE_CODEX_CLI_PATH` in `/etc/pulse/.env`; the target must remain executable
by the `pulse` account and its credentials must still belong to that account.

The child CLI is not given infrastructure authority. Each invocation runs in a
new temporary directory, with user extensions disabled, no Pulse MCP server,
no approval capability, and a structured output schema. It returns one proposed
provider turn. Pulse validates tool names, IDs, argument JSON, and tool-choice
constraints. Pulse retains tool execution and policy enforcement: the normal
Pulse tool loop independently applies control level, license,
protected-resource, approval, action, and verification policy. The CLI never
executes a Patrol tool itself.

Claude Code can occasionally express a requested Pulse tool as a local native
tool call even though local tools are disabled. Pulse audits Claude's buffered
event stream, accepts only the first call whose name was explicitly offered for
that turn, and routes it back through Pulse's normal executor; undeclared local
tool attempts fail closed. This does not grant Claude Code direct access to the
infrastructure.

This is still a local agent process, not a remote chat-completions API. Pulse
rejects a turn if Codex reports command, file, MCP, web, computer, or image-tool
activity, and Claude is launched with its built-in filesystem, shell, web, and
task tools denied. Codex's read-only sandbox is the remaining operating-system
boundary; operators should run self-hosted Pulse under a dedicated,
least-privilege OS account that cannot read unrelated user secrets. Do not
enable a subscription-agent route on a broadly privileged service account
merely to avoid API charges.

Install and authenticate the CLI before enabling its route:

```bash
codex login
codex login status

claude auth login
claude auth status --json
```

Use model IDs such as `codex-subscription:gpt-5.6-luna`,
`claude-subscription:sonnet`, or `claude-subscription:opus`. Model availability
and plan limits remain controlled by the installed CLI and the user's plan.
These routes are unsuitable for a container or service account unless that
runtime deliberately has the CLI and its own valid login. Pulse reports missing
binaries, logged-out sessions, plan limits, and model access failures as
provider readiness failures; it never falls back to a metered API provider.

Qualification reports record `inference_route=local_subscription_agent` so
subscription-backed runs cannot be confused with direct API or local-model
runs. Token counts depend on what the CLI exposes, and a subscription allowance
is not represented as a zero-dollar API price. The report keeps its monetary
cost unknown and marks the per-run metered-API budget as not applicable; plan
limits, provider errors, latency, and any usage the CLI exposes remain visible.
For automatic Watch checks, Pulse also sends a bounded output allowance and a
low reasoning-effort hint to the local Codex or Claude transport. This limits
routine structured routing and summary overhead; it does not reduce the tools
available to Watch or change Pro investigation reasoning, which remains
model-led and uses its normal reasoning depth unless you
[choose how much the model thinks](#how-much-the-model-thinks).

Runs on a signed-in ChatGPT plan are recorded as
`inference_route=chatgpt_plan_allowance` and handled the same way.

Z.ai requests sent through a configured `/api/coding/paas/` endpoint are
recorded as `inference_route=coding_plan_allowance`. Qualification keeps their
per-run monetary cost unknown and the metered-API dollar budget not applicable,
while still scoring tokens, latency, provider or plan failures, and model
quality. The standard Z.ai `/api/paas/` endpoint remains a `metered_api` route.

### Models

Pulse uses model identifiers in the form: `provider:model-name`

Custom OpenAI-compatible model catalogs are authoritative. Pulse normalizes the
configured base URL to a `/chat/completions` endpoint, derives the model-list
URL by replacing `/chat/completions` with `/models` (or falling back to
`/v1/models`), and expects an OpenAI-format `{"data": [{"id": "..."}]}`
response. Pulse lists every non-empty model ID returned by the endpoint,
including IDs without a known vendor prefix, and binds them to the configured
`openai` provider instead of guessing from the ID. Pulse omits empty
`Authorization` headers, uses the portable `max_tokens` request field, omits
optional OpenAI stream extensions on custom endpoints, and does not send
arbitrary custom HTTP headers (such as gateway-specific routing headers).
Gateways that require extra request headers, or that answer the model-list
request in another format, will fail model discovery and connection testing.

Some gateways serve chat completions but have no model list, and answer that
request with HTTP 404, 405 or 501. Enter the model ID yourself for these. Pulse
then tests the connection by asking the selected model for a short reply of at
most 256 tokens. Your provider may charge for it. The test runs when you choose
it or check the Patrol model, and also when the provider settings page opens or
is saved. These requests are not counted in Pulse's AI usage figures. In v6.12.0
and earlier, the connection test fails for these gateways.

OpenCode is the exception: Pulse sends `opencode.ai` the session ID that its Go
plan needs, which is a random value. If an endpoint explicitly supports only
buffered completions, Pulse validates the complete response before projecting
it through the streaming runtime. Partial or malformed tool responses never
become executable calls.

Ollama `keep_alive` is an optional provider setting. Blank is the default and
means Pulse omits the field so the Ollama server's own policy applies; explicit
duration, seconds, `-1`, and `0` values persist across restart and apply to both
streaming and non-streaming requests.

Patrol asks Ollama for a 32,768-token context (`num_ctx`), because its tools and
your infrastructure data do not fit in less. A larger context uses more memory.
If the model no longer fits on your GPU, Ollama runs part of it on the CPU and
Patrol gets slower. Run **Check Patrol model** to see whether it still keeps up,
or choose a smaller model or quantisation. Published releases through
v6.12.0 ask for 16,384 at most.

In **Settings → Pulse Intelligence → Provider & Models**, you configure the **Shared Default Model** (`model`). To override the model Patrol uses, set **Patrol model** (`patrol_model`) under **Settings → Pulse Intelligence → Patrol → AI model**. Web settings no longer expose a `chat_model` override because the in-app Assistant chat window is retired. A previously saved `chat_model` is still read as a compatibility fallback for legacy Pulse Mobile chat (until 31 March 2027) and for server-side narration or analysis when `patrol_model` is unset, and `auto_fix_model` is retained as a compatibility settings key.

### Patrol model readiness advisor

Open **Settings → Pulse Intelligence → Patrol → AI model** and select
**Check Patrol model** to evaluate the exact provider, model, and local runtime.
The advisor uses synthetic data only and never calls infrastructure tools. It
checks provider connectivity, exact typed streaming tool calls, two
Patrol-shaped context fixtures, a multi-turn tool-result continuation, and
projected loop latency. Provider calls respect the configured cost budget and
their token counts are recorded under the `patrol_readiness` usage category.

Probes run with the runtime the fixtures require rather than provider server
defaults: an explicit runtime context window sized to the haystack fixtures
(sent as `num_ctx` on Ollama and clamped to the model's trained window), a
pinned temperature of 0, a generation budget that absorbs `<think>` reasoning
from thinking models, and the same inter-chunk stream stall allowance as the
real Patrol loop. When an evaluation fails, the result carries per-scenario
evaluation detail (probe and validator errors, including the provider's stop
reason such as `done_reason=length`) so the failure is diagnosable from the
UI and the API snapshot.

#### How much the model thinks

Some models spend so much of their answer allowance on thinking that a Patrol
answer breaks off. The failed check then reports a stop reason such as `length`.
From `v6.12.0`, set **How much the model thinks** under
**Settings → Pulse Intelligence → Patrol → AI model**:

- **Automatic** asks for low effort on regular checks and leaves investigations
  at the provider's own default.
- **None**, **Low**, **Medium** or **High** applies to both. More thinking can
  find more, and costs more. Try **None** if answers break off.

Save before you select **Check Patrol model**, so the check uses your choice.
This is a request to the provider, not a guarantee. Some models can't turn
thinking off, and Pulse stops sending the setting to an endpoint that rejects it.

#### Reading the results

Results are reported separately for **Watch only** and **Ask first**. A short
synthetic evaluation never certifies **Safe auto-fix** or **Autopilot**; those
modes remain `not_assessed` until an extended governed canary is available.
Changing the selected model, provider credentials or endpoint, or relevant
timeout settings invalidates the cached result. Slow evaluations can be
cancelled from the UI without replacing the last completed evidence.

Provider transport health is reported independently from Patrol capability. A
local endpoint can remain healthy and reachable for basic provider calls while
the selected model receives an amber Patrol warning because it did not
demonstrate typed tool calls, context selection, continuation, or the required
latency envelope. That warning does not mislabel the provider as disconnected,
and it does not weaken Patrol's fail-closed tool/action admission.

Removing a provider is a complete lifecycle action: Pulse deletes that
provider's stored credential, custom endpoint and provider-owned runtime
options, clears model selections routed through it, invalidates its model
catalog, and disables Pulse Intelligence when no provider remains. Credential
rotation through the legacy clear-key fields remains credential-specific.

### Storage

AI settings are stored encrypted at rest in `ai.enc` under the Pulse config directory. Related files:

| File | Purpose |
|------|---------|
| `ai.enc` | Encrypted AI configuration and credentials |
| `ai_chatgpt.enc` | Encrypted sign-in to your ChatGPT plan |
| `ai_patrol_objectives.enc` | Encrypted instructions you gave Patrol |
| `ai_patrol_apps.enc` | Encrypted addresses and credentials of the apps Patrol watches |
| `ai_patrol_updates.enc` | Encrypted update schedules and their latest results |
| `ai_patrol_rounds.enc` | Encrypted results of Patrol's own checks, what you said is fine, and its log |
| `ai_patrol_containers.enc` | Encrypted names and hosts of the Docker containers your instructions refer to |
| `ai_findings.json` | Patrol findings |
| `ai_patrol_runs.json` | Patrol run history |
| `ai_patrol_model_readiness.json` | Last versioned Patrol model-readiness result; contains outcomes and timings, not prompts, credentials, or tool transcripts |
| `ai_usage_history.json` | Token usage data |
| `ai_chat_sessions.json` | Legacy chat sessions (UI sync) |
| `baselines.json` | Learned resource baselines |
| `ai_correlations.json` | Resource correlation data |
| `ai_patterns.json` | Detected patterns |

Config directory: `/etc/pulse` (systemd) or `/data` (Docker/Kubernetes)

### Testing

- Test provider connectivity: `POST /api/ai/test` and `POST /api/ai/test/{provider}`
- Evaluate Patrol model readiness: `POST /api/ai/patrol/readiness`
- List available models: `GET /api/ai/models`

---

## Schedule and Triggers

The regular checks run every few minutes and use none of your AI budget. Turn them on or off with
**Everyday checks** in **Settings → Pulse Intelligence → Patrol**. They start on, except
where you had AI turned on and Patrol turned off before you updated. AI checks run on
their own schedule, which you set under **AI checks** on the same page:

| Setting | What it does |
|---------|--------------|
| **How often** | **Manual only**, **Every hour**, **Every 3 hours**, **Every 6 hours** (the default), **Every 12 hours** or **Daily**. The API accepts any interval from 10 minutes to 7 days. Without a paid plan, Patrol runs at most once an hour |
| **An alert starts or clears** | Patrol also looks at what the alert is about. **Look right away for** decides which alerts count: **Critical only** (the default) or **Warning and critical**. A waiting container image update never starts a check. In the modes that investigate, Patrol also looks once at any other alert that has stayed active for 10 minutes, at most 4 an hour |
| **Something behaves unlike before** | Patrol also looks when a reading stays far from what Pulse has learned is normal: for 5 minutes for CPU, and 1 minute for memory and disk. It doesn't look again for the same reading until that has been normal for an hour, unless it gets worse |
| **Container update risk** | When a container update waits, Patrol says how risky it is to install. Needs Pulse Pro |
| **Tell me about new problems** | Sends new problems from AI checks through your alert channels, such as email and webhooks. **How serious** decides which: **Warning and critical** (the default) or **Critical only** |

To start a check yourself, select **Run AI check** on the Patrol page. The button
shows "Starting…" or "Running…" while a check is under way. Without a paid plan, the
limit of once an hour counts here too. An integration can use
`POST /api/ai/patrol/run`.

---

## What Patrol remembers

- **Investigation Context**: alert history, earlier Patrol runs and resource timelines.
- **What is normal**: the usual range of each reading, and events that keep coming back.
- **Your notes**: what you wrote about a resource, and what you dismissed.

### Check History

Earlier checks are under **Patrol → Activity**. Expand **Everything Patrol
found** and choose **History**. A past check does not tell you how things are
now. For that, use the **Overview** tab.

---

## Model Matrix (Pulse Assistant)

This table summarizes the most recent **Pulse Assistant** eval runs per model.

Update the table from eval reports:
```
EVAL_REPORT_DIR=tmp/eval-reports go run ./cmd/eval -scenario matrix -auto-models
python3 scripts/eval/render_model_matrix.py tmp/eval-reports --write-doc docs/AI.md
```
Or use the helper script:
```
scripts/eval/run_model_matrix.sh
```

Run the resource-context Assistant handoff eval against a live resource:
```
EVAL_RESOURCE_CONTEXT_ID=delly:delly:101 \
EVAL_RESOURCE_CONTEXT_NAME=homeassistant \
EVAL_RESOURCE_CONTEXT_TYPE=system-container \
EVAL_RESOURCE_CONTEXT_NODE=delly \
EVAL_RESOURCE_CONTEXT_FORBIDDEN="/mnt/pve/finance-db,/var/lib/homeassistant,literal-provider-token-123" \
go run ./cmd/eval -scenario resource-context -url http://127.0.0.1:7655 -user admin -pass "$PULSE_EVAL_PASS"
```

<!-- MODEL_MATRIX_START -->
| Model | Smoke | Read-only | Time (matrix) | Tokens (matrix) | Last run (UTC) |
| --- | --- | --- | --- | --- | --- |
| anthropic:claude-3-haiku-20240307 | ✅ | ❌ | 2m 42s | — | 2026-01-29 |
| anthropic:claude-haiku-4-5-20251001 | ✅ | ✅ | 8s | 18,923 | 2026-01-29 |
| anthropic:claude-opus-4-5-20251101 | ✅ | ✅ | 9m 31s | 1,120,530 | 2026-01-29 |
| gemini:gemini-3-flash-preview | ✅ | ✅ | 7m 4s | — | 2026-01-29 |
| gemini:gemini-3-pro-preview | ✅ | ✅ | 3m 54s | 1,914 | 2026-01-29 |
| openai:gpt-5.2 | ✅ | ✅ | 5s | 12,363 | 2026-01-29 |
| openai:gpt-5.2-chat-latest | ✅ | ✅ | 8s | 12,595 | 2026-01-29 |
<!-- MODEL_MATRIX_END -->

---

## Safety Controls

Pulse includes settings that control how "active" AI features are:

- **Patrol modes (Pro and above)**: Lets you choose whether Patrol only watches, asks before changes, handles safe fixes, or uses policy autopilot
- **Governed fixes (Pro and above)**: Allows Patrol to propose, approve, run, verify, and record fixes under the Patrol mode you choose
- **Issue investigation (Pro and above)**: Lets Patrol investigate findings with surrounding infrastructure context
- **Policy autopilot unlock (Pro and above)**: Permits eligible critical fixes without per-fix approval after an explicit opt-in

If you enable execution features, ensure agent tokens and scopes are appropriately restricted.

### Advanced Network Restrictions

Pulse blocks AI tool HTTP fetches (`fetch_url`) to `localhost`, loopback,
link-local, multicast, unspecified, private (`10.0.0.0/8`, `172.16.0.0/12`,
`192.168.0.0/16`, `fc00::/7`), and special-use internal IPv4 ranges
(`0.0.0.0/8`, CGNAT/overlay `100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`,
and `240.0.0.0/4`), including IPv6 transition addresses (NAT64, 6to4, Teredo,
ISATAP) that embed those destinations, by default. Cloud metadata and platform
credential endpoints (`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`,
`fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`,
`168.63.129.16`, and `metadata.google.internal` / `metadata.goog`, including
IPv4-mapped and IPv6 transition forms embedding them) are always blocked ahead
of `PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS`. The transport
resolves and checks every IP address before any TCP connection and dials only
the checked IPs so refused listeners are never reached and DNS rebinding cannot
bypass the check. Only `http://` and `https://` URLs without embedded
credentials (`user:pass@`) or fragments are permitted, redirects are capped at
`3` hops and re-validated on each hop, and responses are truncated at `64KB`.

For trusted local development or private-network environments only:

- `PULSE_AI_ALLOW_LOOPBACK=true`: permits loopback IP targets (cloud metadata, link-local, multicast, and unspecified addresses remain blocked).
- `PULSE_AI_ALLOW_PRIVATE_IPS=true`: permits private RFC1918/ULA and special-use internal IP targets (cloud metadata, loopback, link-local, multicast, and unspecified addresses remain blocked unless separately allowed).

Use these overrides only in trusted environments.

---

## Privacy

**BYOK is not local-only processing.** It supplies your own provider credentials,
not a guarantee that infrastructure data stays on your server. Model processing
happens at the configured endpoint. With a hosted model, context travels directly
from a self-managed Pulse instance to that provider, not through Pulse
infrastructure.

- **Model context differs from usage telemetry.** It can include resource names
  and addresses, monitoring state, relationships, operator notes and objectives,
  prior findings and tool results used in the run. Review the chosen provider's
  retention and training policies before enabling scheduled Patrol or an
  investigation; Pulse does not set those policies for you.
- **Redaction has a scope.** Non-local model requests, including Ollama cloud
  models and Ollama servers at a public address or a public-style domain name
  (even on your own network), apply secret filtering and
  resource-policy handling: local-only resource details are omitted or
  summarised, and known restricted identifiers are redacted. **Internal and
  Sensitive resources can still be shared with a hosted model.** These safeguards
  do not make every note or tool result anonymous. Keep credentials out of notes
  and prompts; do not treat a sensitivity label as a promise of local processing.
- **Local processing depends on the endpoint.** If context must stay within
  your network, use a trusted local model endpoint and verify that it does not
  forward requests elsewhere. BYOK or an API-compatible endpoint alone does not
  establish that. Local inference does not disable Pulse's other outbound
  connections.
- **Usage telemetry is separate.** Its enabled-by-default heartbeat contains a
  rotating pseudonymous install ID, aggregate counts and coarse flags, not model
  prompts or tool output. Turning off **Outbound usage telemetry** does not stop
  AI provider requests or delete locally retained AI history.
- **External MCP clients have their own data flow.** Review the external
  client's model provider and data-handling settings too: it can pass the Pulse
  tool results it is authorised to read to its own model, independently of
  Pulse's selected provider.

See [AI provider data](PRIVACY.md#ai-provider-data) for outbound handling and
[local history privacy](CONFIGURATION.md#handle-configuration-and-history-privately)
before sharing saved records. Do not attach prompts, run histories or raw tool
output to a public report; use only a relevant, locally reviewed and redacted
excerpt.

---

## Cost Tracking

In **Settings → Pulse Intelligence → Provider & Models**, choose **30d** under
**Provider Usage & Spend**. Compare **Estimated spend** across all AI features
with your **30-day Budget**. Patrol's schedule preview is a forecast, not the
amount you've spent.

Before Patrol starts an AI analysis, Pulse checks the last 30 days of usage.
If estimated spend has reached your budget, Pulse skips the analysis. Set
the budget to zero to turn off this check.

**This isn't a cap on your bill.** Check your provider's usage and set a
spending limit there if available. Pulse counts tokens even from interrupted
answers, but calls without a known price add nothing to the dollar total.
Cached tokens use the ordinary input rate unless Pulse has a separate price.
An update can change the estimate for past calls because Pulse uses the
prices in your installed version.

- View usage summary: `GET /api/ai/cost/summary` (admin).
- Reset counters: `POST /api/ai/cost/reset` (admin). This clears the usage
  behind the budget check, not your provider's charges.

---

## Troubleshooting

| Issue | Solution |
|-------|----------|
| Patrol not responding | Verify provider credentials in **Settings → Pulse Intelligence → Provider & Models** |
| Patrol stays in Watch only after activating Pro | Confirm the server is running the private Pulse Pro runtime rather than the public Community build. Use **Switch to Pulse Pro** in the Patrol header (or **Settings → System → Plans & Billing**, **Plan** tab) to switch in place, copy Docker commands, or select **Open Pulse Pro downloads** |
| No execution capability | Confirm at least one agent is connected and [allowed to run commands](UNIFIED_AGENT.md) |
| Findings not persisting | Check Pulse has write access to `ai_findings.json` in the config directory |
| Too many findings | This shouldn't happen — please report if it does |
| Investigation stuck | Check circuit breaker status at `/api/ai/circuit/status`; may auto-reset after cooldown |
| Model not available | Ensure provider API key is valid and model ID matches provider format |

## Related Documentation

### Deep Dives (Recommended for Technical Audiences)

- **[Pulse Assistant Deep Dive](ASSISTANT_ARCHITECTURE.md):** Three-phase tool execution pipeline, bounded parallelism, structured error codes, and grounded action execution for Patrol investigations and legacy Pulse Mobile chat.
- **[Pulse Patrol Deep Dive](PATROL_ARCHITECTURE.md):** Patrol runtime documentation covering deterministic triage, seed context assembly, agentic tool loop, deterministic verification, and investigation orchestration.

### Reference Documentation

- [Architecture: Pulse Assistant (Safety Gates)](ASSISTANT_SAFETY.md): Shared tool kinds, enforced action authority, and `ActionResultV2` evidence and verification boundaries.
- [API Reference](API.md): Complete API endpoint documentation.
- [Plans and entitlements](PULSE_PRO.md): Community, Pro, Business, continuing Relay, and Cloud features and licensing.
