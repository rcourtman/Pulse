# Recovery

Pulse collects backup, snapshot and replication evidence from connected
providers. Use it to find recorded artifacts, identify gaps in protection and
check the source of a backup before using the provider's own recovery tools.
Pulse does not restore workloads from these views.

## Choose the right backup

The **Recovery** settings panel and the platform backup views serve different
jobs. Their backups are not interchangeable:

| Backup | What it is for | What it does not establish |
|---|---|---|
| Provider backup, snapshot or replication artifact | Recovering a monitored workload through the provider's own tools; see [where to look](#where-to-look) | A successful task does not prove guest thaw or application recovery |
| **Create Backup** in **Settings → System → Recovery** | Encrypted transfer of the [included Pulse configuration](MIGRATION.md#configuration-transfer) | Not a workload backup or a full Pulse installation backup; history and agent enrolment state are excluded |
| Consistent filesystem/volume backup of Pulse | [Full-state recovery](MIGRATION.md#full-state-recovery), including retained history and the matching encryption key | Not a backup of the workloads Pulse monitors |
| Updater installation snapshot | Version-specific [server update recovery](AUTO_UPDATE.md#what-an-update-snapshot-contains) | A recorded snapshot path does not prove a complete or consistent data backup |

**Restore Backup** in the Recovery settings panel imports Pulse configuration,
not a VM, container, dataset or PVC. Import **replaces** the included settings
and API-token records; it does not merge them. Export the destination's existing
configuration before importing, retain the original passphrase privately, and
follow the [transfer and validation steps](MIGRATION.md#transfer-the-included-configuration).
First [confirm the installation, organisation and access](MIGRATION.md#confirm-organisation-and-access)
for each side of the transfer. The archive passphrase does not grant permission
to replace settings, and configuration import does not migrate organisation
membership or rebind API tokens to a different organisation. On Hosted Pulse
Cloud, tenant administrators' configuration imports are also checked against
the tenant outbound destination policy, including any saved External watchdog
ping URL (`deadMan.pingUrl`): a disallowed private-network target is rejected
with HTTP `403` before anything is staged, leaving the saved watchdog unchanged
(instance administrators and self-hosted tenant imports still restore
private-network targets).
Do not import configuration, restore Pulse data or restart monitoring to clear
a guest freeze or an incorrect backup badge. Follow the independent guest-safety
checks below and the provider's recovery procedure instead.

## Where to look

There is no top-level Recovery page. Open the existing platform view:

- **Proxmox → Backups** (`/proxmox/backups`): **By date** lists recorded
  artifacts. **Coverage** groups them by workload. For an unprotected workload,
  the reason appears beneath its name. For example, **Only guest snapshots**
  means Pulse found snapshots but no separate backup. **OK** in the Task
  column describes the job result. Expand the row to inspect the restore
  points and task history. Backup servers have their own rows on the same page,
  including monitoring-mode badges and direct restore controls when alerts are
  muted or expected offline. When Proxmox VE or PBS polling goes quiet or hits
  an error, separate stale and failed-poll indicators mark affected summaries
  and rows rather than showing retained data as fresh. Active **Backup
  Evaluation** system alerts in **Alerts → Overview** link straight here via
  **Open Proxmox Backups**. See
  [Stale Proxmox backup telemetry](#stale-proxmox-backup-telemetry).
- **Proxmox → Replication** (`/proxmox/replication`): scheduled ZFS
  replication jobs between Proxmox VE nodes, read separately from PBS backups.
  See [Proxmox replication freshness](#proxmox-replication-freshness).
- **TrueNAS → Protection** (`/truenas/protection`): snapshots and replication
  activity reported by the TrueNAS connection. **Snapshots & Replication**
  separates a failed TrueNAS collection from readings that went quiet, with two
  filter-aware amber warning banners above the table. When the owning TrueNAS
  system reports an explicit collection failure (`error`, `failed`, or
  `unauthorized`), it shows **Some TrueNAS protection collections failed.**
  (`Affected snapshot and replication outcomes reflect the last successful
  TrueNAS poll because Pulse could not refresh TrueNAS protection data. Newer
  runs or failures may be missing. Check the affected TrueNAS connections in
  Settings.`). Open that connection in **Settings** to fix its credentials or
  reachability. When the owning system has stale telemetry or goes offline in
  Pulse without a reported failure, it shows **Some TrueNAS protection readings
  are stale.** (`Affected snapshot and replication outcomes reflect the last
  successful TrueNAS poll. Newer runs or failures may be missing.`). A system
  with both failed and stale rows is listed only under the failure banner, and
  both banners can appear together for different appliances. Each banner
  appends its own live-ticking detail line (`Last TrueNAS reading: ...`) naming
  up to three affected TrueNAS systems, longest silence first (ranking systems
  that have never delivered a reading since startup first), with each system's
  last TrueNAS reading age (ignoring online linked agent refreshes) and
  counting any remaining systems (`more system` / `more systems`), without
  re-announcing the status region. When two affected appliances share a name,
  each is labelled with its connection ID (`<name> (<connection ID>)`) so you
  can tell which one failed and which went quiet. Each banner updates with
  active status or search filters, hides on its own when filters narrow to
  current-only rows or when live polling recovers, and coexists with
  refresh-failure alerts. Cached events surface amber **Stale data** indicators
  (**Stale** on phones for stale **Healthy** rows), or **Collection error**
  when the TrueNAS source reports a failed collection, appending live-ticking
  silence ages (**Stale data · `<age>`** at desktop widths, compact **Stale ·
  `<age>`** on phones, or **Stale data** when no timestamp is available, derived
  from validated `sourceStatus.truenas.lastSeen` while ignoring fresh
  linked-agent refreshes and unset pre-2000 zero timestamps and keeping healthy
  tables unsubscribed), move out of **Healthy** and **Running** into
  **Attention** and the dynamic **Stale** filter chip, and show live-ticking
  **Status** and **Last reported** rows with a stale warning notice
  (`aria-live="off"` inside `role="status"`) in expanded details. See
  [Read TrueNAS protection evidence](TRUENAS.md#read-truenas-protection-evidence).
- **Kubernetes**: recovery records depend on the agent reporting VolumeSnapshot
  or Velero inventory. An installed agent or a connected cluster does not
  establish that either is available. When Kubernetes reporting stops updating,
  an amber **Some Kubernetes readings are stale** banner appears across
  Kubernetes tabs alongside row and drawer **Stale data** cues until live
  reporting recovers (or **Some Kubernetes collection sources are degraded**
  when collection reports an error or degraded state without a stale reading,
  and both banners can appear together for different clusters). For collection
  failures (`error`, `failed`, `unauthorized`, `offline`, `unreachable`, or
  `disconnected`) or degraded states (`degraded` or `warning`) without a stale
  reading, affected rows and drawers show **Collection error** or **Collection
  degraded** instead of **Stale data**, appending live-ticking silence ages
  (`Collection error · <age>` or `Collection degraded · <age>`) derived from
  `sourceStatus.kubernetes.lastSeen` (omitting the age when no Kubernetes
  reading timestamp is available) and including `Last Kubernetes report: <age>
  ago.` in open drawer notices.
  Both banners append a live-ticking detail line (`Last Kubernetes reading: ...`)
  naming up to three stale or degraded clusters, longest silence first (ranking
  clusters that have never delivered a reading since startup first), with each cluster's last Kubernetes reading age (ignoring linked host agent
  refreshes) and counting additional clusters (`more cluster` /
  `more clusters`), or counting affected non-cluster resources (`Affected: ...
  resource` / `resources`) when no cluster row itself is affected, without
  re-announcing the status region. See
  [Stale Kubernetes readings](KUBERNETES.md#stale-kubernetes-readings).

Provider collection is separate from presentation. Not every platform displays
the same columns or filters, and a missing reading is not proof that no backup
exists. [Check missing evidence](#missing-or-inconsistent-evidence) before
changing the provider or Pulse's stored data.

## Why Proxmox backup counts differ

In **Proxmox → Backups**, the protection rating, job activity and restore-point
counts answer different questions:

- **Protected (rated only)** in **Backup health** compares protected workloads
  with the workloads Pulse could include in the rating. **Unknown** counts
  towards the total but not as protected. **Checking** means Pulse is still
  waiting for a protection assessment. **Not evaluated** means Pulse has no
  linked resource to assess for that row. Neither counts towards the rating,
  and neither means a workload was deliberately excluded from backups. Unmatched
  backups are also outside this ratio. For example, **2 / 2 protected (rated
  only)** beside **1 checking** does not tell you whether the third workload
  is protected. Select a reason such as **Backup history unreadable** to show
  the affected rows in **Coverage** and check their
  [protection evidence](#protection-posture).
- **Backup entries** includes running and failed entries, kept for inspection.
  The **completed restore points** total in **Backup health** excludes both,
  even when an incomplete entry has a size or a verification flag. The total
  covers the loaded inventory, not just the rows matching your list filters.
  For a row marked **Unknown size**, use the
  [individual size checks](#restore-point-sizes-and-unknown-values).
- **Backup jobs** counts retained Proxmox tasks for current workloads, even
  failures. List filters don't change it. Failed jobs usually leave no point,
  and retention prunes old ones, so daily totals can differ. Hover or focus a
  bar for outcomes and failed guests. Select a bar to show that day's restore
  points in **By date**. Use **Clear day** above the list or select the same
  bar again to remove the day filter. **Running** can mean a fresh read with
  [no guest result](#backup-task-results-and-backup-age). Stale reads count as
  **Unknown**. In the **Last 24h** header summary, a complete window with zero
  recorded tasks shows neutral **No jobs recorded** rather than a green zero or
  success badge, because a complete summary can end before the request and does
  not assert that no backup ran. An incomplete window with no recorded outcomes
  shows **No outcomes observed** alongside **incomplete data**, while unreadable
  counts show **Last 24h unavailable** or **History unavailable** with a
  **Retry backup jobs** action rather than implying zero jobs.
- Guest **snapshots** can contribute to completed-point totals. They are not
  independent backups and do not fill Coverage's **Last backup**. If a
  completed backup's date is unavailable or in the future, the latest backup
  age stays unknown rather than choosing an older dated backup.

The list follows the selected day and the **By date** search, **Node**,
**Backup location**, **Type** and **Source** filters, including Verified or
Unverified. The completed-point total in **Backup health** still covers the
loaded inventory: a non-zero total there can sit beside an empty filtered
list. An unresolved or ambiguous saved backup location shows no matching
points; choose the intended location again or clear
that filter, rather than treating the empty view as missing backups. An empty
list is not proof that no backups exist; check any inventory loading or access
warning first. None of these display controls changes collection, permissions,
retention or protection policy. Older versions may use different labels or
show a per-day restore point chart.

**Completed is not Verified, a tested restore or guest thaw.** Compare the same
provider, guest, location and time using existing records, not just a count.
Do not run a new backup, verification or restore, delete entries, or clear
History to make totals agree. For contradictory PBS verification or protection,
use the [PBS evidence checks](PBS.md#backups-are-visible-but-coverage-says-unprotected).
An unresponsive guest or uncertain freeze/thaw needs the
[backup safety precaution](VM_DISK_MONITORING.md#backup-safety), not a count check.

**Backup list not confirmed** can appear even when both inventories have
loaded. Wait if Pulse is still checking protection status. If it says
**Protection status is unavailable**, choose **Retry protection status** to
repeat just that read, not run a backup. Counts ending in **read** cover only
the restore points Pulse could list.

### Partial reads, unread sources and undated entries

Pulse keeps readable backup evidence visible when another read on the page
fails, instead of hiding the whole view or guessing guest coverage:

- **Workload inventory unavailable:** **Backup health** shows **Guest
  protection not assessed**, **Coverage** shows **Workload coverage
  unavailable**, and collapsed backup groups show **Guest matching not
  assessed** rather than calling them unmatched. Use **By date** to inspect
  listed restore points and choose **Retry Proxmox workloads** to repeat only
  that read.
- **Backup server details unavailable:** **Coverage** and **By date** stay
  usable. Choose **Retry backup server details** to repeat only that read.
- **One backup inventory unavailable:** Pulse shows **Backup inventory is
  incomplete** with **Retry PVE inventory** or **Retry PBS inventory** while
  keeping the other source readable. Each retry repeats only that read and does
  not run a backup.
- **Unread backup sources:** When a provider reports partial or unavailable
  backup history, Pulse shows **Backup list incomplete** and names the affected
  storages, datastores or namespaces in a page-level notice. Permission
  refusals read **Pulse does not have permission to read** and identify the
  affected **PVE connection** or **PBS connection** even when only one reader
  is configured, so you can check that token's read permissions without
  widening unrelated access. Other unread sources read **Pulse cannot read**
  and name the connection when multiple readers exist (including when a healthy
  namesake shares the same storage or datastore name), pointing to connection
  reachability rather than token permissions.
- **Backup polling or per-connection collection turned off:** When global backup
  polling is disabled or a Proxmox VE or PBS connection has backup or datastore
  monitoring turned off, **Proxmox → Backups** surfaces an amber notice above
  the page instead of presenting an empty list or cached green coverage as
  current. When global polling is off, the banner reads **Backup polling is
  turned off.** and includes **Open General settings** when your session can
  read system settings. When per-connection collection is off, the banner names
  the affected connections with `(Backup monitoring off)`, `(Backup snapshots
  off)`, or `(Datastore monitoring off)` and includes **Open Infrastructure
  settings** when your session can read infrastructure settings. Both links are
  hidden in read-only or restricted sessions. **Backup health** switches a green
  protected verdict indicator to amber with `· Polling off` (and **Protected at
  last read**) or `· Collection off` (and **Protected (active sources)**) while
  keeping exact counts visible. An empty **By date** list shows **Backup polling
  is turned off** or **Backup collection is turned off for some connections**,
  explaining that missing restore points do not mean no backups exist. Affected
  **Backup servers** rows switch a green reachability dot to amber, add
  **Backup polling off**, **Backup snapshots off**, or **Datastore monitoring
  off** in the server header, replace a bare `0 listed` **Backups** cell with
  **Polling off**, **Snapshots off**, or **Collection off** (and qualify
  non-zero counts), and add a **Backup collection** row in expanded datastore
  details without hiding capacity or jobs. See
  [PBS status and jobs work, but no backups are listed](PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed).
- **Undated entries under a day filter:** Selecting a bar in **Backup jobs**
  matches only entries with a known date. When matching entries have
  unavailable or future dates, **By date** notes that entries with unknown
  dates are hidden and labels an empty day **No restore points listed for**
  that date. Choose **Clear day** to reveal those entries labelled **Unknown
  date** while keeping your search and other filters.

## Restore-point sizes and unknown values

In **Proxmox → Backups → By date**, **Unknown size** means no usable byte
count was reported, not that the restore point is empty, corrupt or failed.
Missing sizes and zero placeholders both remain unknown. The point stays in
the inventory; its completion, verification and protection are separate evidence.
A positive size is the reported artifact size, not the guest's disk capacity,
PBS datastore usage or deduplicated physical space.

On a wide screen, use the **Size** column. Sorting it keeps measured sizes
ahead of unknowns in **both directions**; reversing the sort reverses only
the measured order. On a phone, expand the restore-point row and read **Size**
under **Restore point**. A hidden column is not a missing reading. In
**Coverage**, expand the workload to see each point's size; narrow layouts
show it alongside the point's identity. One known size does not fill the gaps
for other points. For totals, see [why backup counts differ](#why-proxmox-backup-counts-differ).

Compare the same workload, repository and time in existing provider records
before drawing a conclusion. Do not run another backup, verification or
restore, delete a point or clear History just to obtain a size. Older versions
may show a dash or zero instead; neither establishes an empty backup. If a
guest is unresponsive or thaw is uncertain, stop this display comparison and
follow [Backup safety](VM_DISK_MONITORING.md#backup-safety).

## What the evidence means

Keep these observations separate:

| Observation | What it establishes | What it does not establish |
|---|---|---|
| Successful task or `success` outcome | A provider-reported result or collected artifact | Guest thaw, application health or a tested restore |
| Running task or partial artifact | Work or an incomplete artifact is observed | A completed recovery point, even if a size is shown |
| Verified backup | The provider's verification result for that artifact | A successful application restore or guest thaw |
| Recent snapshot | A point on the source system | An independent copy that survives loss of that system |
| Protected posture | Current, linked evidence meets Pulse's protection policy | A recovery guarantee or permission to discard other backups |

**A backup task's OK status is not confirmation that the guest has thawed.**
For an affected installation, use the
[backup safety precaution](VM_DISK_MONITORING.md#backup-safety) **before a planned
freeze-enabled Proxmox backup**. It covers the actual server deployment and
automatic updaters, not just a guest agent. A planned pause is not an incident
recovery procedure, and stopping Pulse does not cancel a guest-agent request
already issued. If an existing operation's state is unknown, do not start a
backup on the strength of a stopped service or an elapsed waiting period.

Keep Pulse stopped until the backup has ended and **independent post-backup
checks confirm all three**:

1. Guest thaw.
2. Fresh successful workload writes to **every filesystem covered by the backup**.
3. Workload liveness.

Use the workload's established safe checks, independent of Pulse and the QEMU
Guest Agent. An OK task, an absent lock, a console connection, a successful read
or a write to only the OS disk is not enough. If any check fails or is
unavailable, leave Pulse and its automatic updater paused and use the
guest/platform's recovery procedure. Do not force writes, repeat a backup or
send guest-agent probes to fill the gap.

After all checks pass, restore **only services and timers that were active
before the pause**. Unknown pre-pause states are not permission to start them.
An updater must not restart a previously inactive server; follow the
deployment-specific restoration steps in the precaution. **Pulse monitoring
and alert delivery are unavailable while it is stopped**; arrange independent
outage coverage. Do not disable filesystem freezing to make a task look
successful. This precaution is not proof of a repaired or reproduced native
thaw failure.

Before relying on an artifact, confirm its provider, repository, workload
identity and time in the provider's own tools. For recovery assurance, test a
restore to an isolated destination using that provider's procedure and check
the restored application's data and operation. Do not overwrite the live
workload as a diagnostic test, delete older backups, or change retention to
hide a Pulse display problem.

### Artifacts and subjects

A **recovery point** is a collected backup, snapshot or replication result.
Its **subject** is the protected workload, dataset or PVC; its **repository**
is the storage location. Pulse links subjects to monitored resources where it
can, and retains provider-local references when it cannot.

Independent Proxmox installations can reuse a VMID. Compare the connection,
node, guest type/ID, datastore, namespace and artifact time; matching names or
VMIDs alone are not sufficient to identify a duplicate or the right restore.
Direct PBS observations and PBS-through-PVE observations can differ in detail.
See [PBS data sources](PBS.md#data-source-indicator).

### Backup location and guest placement

In **Coverage** and **By date**, expand the workload or backup row before
deciding which installation owns it. Keep these identities separate:

| Evidence | Meaning and limit |
|---|---|
| Workload type, **Target ID**, **PVE connection** and **Node** | The guest and its reported PVE scope and placement. A VMID is unique only within its owning installation; a missing connection or node stays **Not reported**. |
| Artifact **Source** and **Location** | The inventory reader and backup repository, including a PBS datastore or namespace. A repository name is not a guest node, and its reader is not necessarily the guest's owning PVE connection. |
| **Provider evidence → Scope** | The collection context for that evidence, not a substitute for missing workload ownership or placement. |

**Node: Not reported** does not mean that a backup failed, a guest was deleted
or its node is offline. An unmatched PBS backup may retain its repository and
guest type/ID without a known PVE owner. Do not infer that owner or node from
the datastore, namespace, connection label or a repeated VMID. Older versions
may have shown one of those hints as a Node; that label alone is not native
placement evidence.

The **Node** filter offers reported placement, not every backup location.
If an expected row is absent under a selected node, choose **All nodes** and
compare its **Backup location** or search for its repository instead. A
namespace missing from the Node options is not evidence that its backups are
missing. Clearing a display filter neither refreshes collection nor repairs
identity or protection posture. On a phone, expand the row to read its full
source and location rather than relying on the shortened summary.

Compare existing provider records with consistent private aliases for the
installation, guest type/ID, repository and time. Keep unknown ownership
unknown; do not rename nodes, move backups, widen permissions or recreate a
connection to fill the label. Keep full identifiers and private paths out of
public reports. If node errors or agent-backed Docker readings are also mixed,
follow the [cross-installation identity checks](TROUBLESHOOTING.md#monitoring-is-mixed-between-proxmox-installations):
one corrected backup label does not establish recovery in those other views.
An unresponsive guest or uncertain thaw needs the separate
[backup safety procedure](VM_DISK_MONITORING.md#backup-safety), not a filter change.

If a notification names a guest you cannot find, check [backup-age alert
scope](#backup-age-alerts-for-unlisted-guests) before changing thresholds.

### Outcomes and verification

Recorded outcomes are `success`, `warning`, `failed`, `running` or `unknown`.
An unknown outcome is not success; an error fetching records is not an empty
history. Where available, the API returns `startedAt`, `completedAt`,
`sizeBytes` and provider-specific `details`. Missing times and sizes are not
zero-valued measurements. A source backup timestamp is not necessarily the
completion time of a later copy or sync task.

The `verified` field is optional: `true` is a positive provider verification
observation; `false` supplies no positive verification, so inspect the
provider's detailed state; an omitted value supplies no verification result.
Do not interpret an omitted field as a failed verification. Rollups may also
report `verifyIntent` (`verified`, `stale` or `unknown`) and `lastVerifiedAt`;
these summarise observed verification recency, not an end-to-end restore test.

### Protection posture

Pulse combines subject-linked artifacts with current provider collection
evidence:

- **Protected**: a qualifying current recovery point is linked to the resource
  and complete provider evidence does not invalidate the claim.
- **Attention**: evidence is stale, failing, incomplete or unverified when
  verification is expected.
- **Unprotected**: complete evidence confirms that no qualifying protection
  exists.
- **Unknown**: identity, permissions or collection completeness cannot support
  a stronger claim.

**Coverage counts do not mean Pulse sent an alert.** Workloads you deliberately
leave out of backup jobs still appear until you
[exclude them from Coverage](#leave-a-workload-out-of-coverage).
A VM with no readable recovery evidence can show **Unknown**, and one with only snapshots can show **Unprotected**.
[Ignore VMIDs](RECOVERY.md#backup-age-alerts-for-unlisted-guests) won't change
Coverage or its counts. It can silence backup-age alerts for a different
workload with the same VMID on another connection, so don't use it to clear a
Coverage count.

A retained artifact can remain visible while posture is unknown. A running
backup is not a new completed recovery point; inspect any earlier completed
point separately rather than treating current activity as protection.

For PBS artifacts that disagree with the health strip, use the
[backup health checks](PBS.md#backups-are-visible-but-coverage-says-unprotected)
to compare one workload's explanation and provider evidence without running a
new backup or changing stored history. For local `vzdump` archives, use the
[PVE comparison below](#local-pve-backups-are-newer-than-coverage); PBS is not
required.

### Leave a workload out of Coverage

From `v6.12.0`, you can mark a VM or container that you don't intend to back up.
Open **Proxmox → Backups → Coverage**, expand the workload and choose
**Exclude from coverage**. It then shows **Excluded** and no longer counts
towards the protection rating. Any backups Pulse already knows about stay
visible. Choose **Include in coverage** to undo it.

The button needs permission to change alert settings. Excluding a workload
doesn't change its Proxmox backup jobs, and its backup-age alerts stay on or off
as they are now. If you later turn backup alerts on or off for all workloads,
set this one separately in **Alerts → Thresholds**.

### Protection assessment times

In **Proxmox → Backups → Coverage**, expand the affected workload and read
**Protection assessment**, where available. Its recorded times are shown in
**UTC**, not your browser's local timezone:

- **Evaluated**: when the server assessed protection, not when the backup
  completed or the provider last collected data. A recent evaluation can use
  older or incomplete evidence; read **Provider evidence** and the posture
  explanation as well.
- **Latest successful point**: the successful-point time recorded by that
  assessment. It is not the latest task's result or necessarily **Last backup**
  in the current filtered list.
- **Last verified**: the verification time recorded by the assessment, not
  proof of a tested restore, application health or guest thaw.

These clocks are workload-wide. Selecting a **Backup location** changes the
listed artifacts and their backup age, not the assessment or its times. Compare
[the matching archive](#local-pve-backups-are-newer-than-coverage), owning
installation and guest; repeated names or VMIDs do not establish identity.
Keep an archive's creation time separate from its task's completion time, and
compare the same instant with its timezone, not just the calendar date.

**Not reported** means that clock was not supplied; **Unknown** means its
supplied value could not be interpreted. Neither means zero, no backups or a
failed verification. Do not borrow another clock to fill it. If the section is
absent or the assessment cannot be loaded, a retained artifact or green
connection does not establish a current assessment. Older versions may not
show these details; use existing provider records without rerunning collection.

Use existing observations only; do not run Diagnostics, another backup or a
guest-agent probe, restart monitoring or clear History to reconcile the clocks.
If a guest is unresponsive or freeze/thaw is uncertain, follow
[Backup safety](VM_DISK_MONITORING.md#backup-safety) instead. A current timestamp
or corrected badge does not establish safe workload recovery.

### Backup task results and backup age

A recent backup and a failed task can both be genuine. In **Proxmox → Backups
→ Coverage**, read these columns separately:

| Column | What to compare |
|---|---|
| **Last backup** (**Backup** or **Age** at narrower widths) | The latest completed backup visible for the selected backup location, not the result of the latest task. A guest snapshot does not fill this column. |
| **Task** | A collected task result for this workload, where the evidence establishes which task started last. It does not verify an artifact or replace its timestamp. |
| **Protection** (**Status** on a phone) | Pulse's assessment of subject-linked protection evidence, not a synonym for either task success or backup age. A location filter does not recalculate this assessment. |

Expand the workload, including on a phone, and open **More details** to inspect **Latest task**: **Status**,
**Started**, **Duration**, **Error** and **Task ID**, where reported. Keep the
workload's type, ID, node and **PVE connection** separate from the provider
reader's **Scope**. Match the existing native task and backup record to that
same owning installation and guest, not just a repeated name or VMID.

- **Failed** does not erase an earlier completed backup. Inspect the task's
  error and the existing artifact independently; a recent backup age does not
  cancel the failure either.
- **Running** is not a new completed recovery point. **OK** is a task result,
  not verification, a tested restore or confirmation that the guest thawed.
- If **Task order** says **Latest task: Unknown**, missing, future or tied
  start times prevent Pulse from ordering several possible latest tasks.
  Inspect each **Possible latest task** section. Its number is not a time
  order: do not choose an OK task over a failed one to declare recovery.
- **None** or a dash means no matching recent task is shown, not that no task
  ran in the provider. An **Unknown** status is not OK, and **Not reported**
  under Error is not proof that there was no error. If your version has no
  task details, use the existing native task record rather than assuming success.

**Duration** is a reported completed interval, not a live running timer or
backup age. Read it separately from **Status** and **Error**:

- **Not reported**: no end time for this guest. The whole job's end tells
  you neither this guest's end time nor its result.
- **Unknown**: an end time was supplied, but the timestamps or running status
  do not establish a completed duration. Examples include a missing or invalid
  start, a future time, an end at or before the start, or **Running** with a
  reported end. Unknown timing does not turn an OK status into a failure or
  clear a reported error.
- **0s**: a valid positive interval shorter than half a second can round to
  zero. Equal start and end times are **Unknown**, not a measured zero;
  absent or invalid timing is never replaced with 0s.

Compare this guest's start, end and status in the existing Proxmox task log.
Do not guess the duration from **Started** or another task. Duration does not
prove success, verification or guest safety. Older versions may not
distinguish missing and invalid timing, so check the task log.

Use the records already available. Do not run another backup, verification,
restore or guest-agent probe, restart monitoring, clear History or change
retention merely to reconcile these readings. Keep full task IDs, private
paths and unredacted errors private; a public report needs only the affected
view, running Pulse version, task status/time and a locally reviewed error
summary with consistent aliases.

If a guest is unresponsive or freeze/thaw is uncertain, stop this display
comparison and follow [Backup safety](VM_DISK_MONITORING.md#backup-safety).
Neither an OK task nor a corrected badge confirms independent thaw, fresh
successful writes to every covered filesystem and workload liveness.

### Backup freshness hours and per-guest cycles

Backup shield and age-badge colours use **Fresh Hours** and **Stale Hours**,
separately from the **Warning Days** and **Critical Days** alert thresholds.
An amber age badge on a weekly or multi-day schedule does not by itself mean a
backup failed or that an alert fired.

In **Alerts → Thresholds → Proxmox → Recovery**, **Global Defaults** sets the
shared **Fresh Hours** and **Stale Hours** windows. For guests on a different
cycle, use **Per-guest backup freshness**, choose the guest, click **Add
guest**, and enter **Fresh Hours** and/or **Stale Hours** before clicking
**Save Changes**. Leave a field blank to inherit **Global Defaults**, or click
**Reset** to return the guest to Global Defaults. Adjusting freshness hours
changes display colours only and never turns missing or unknown backup evidence
into a healthy reading. For full examples and `alerts.json` syntax, see
[Backup age colours for a longer backup cycle](PBS.md#backup-age-colours-for-a-longer-backup-cycle)
and [Different backup cycles for different guests](PBS.md#different-backup-cycles-for-different-guests).

### Backup-age alerts for unlisted guests

A notification can refer to a backup that still exists after a guest was
deleted. First compare the existing provider record with the [guest's owning
connection](#backup-location-and-guest-placement). A missing node label or a
VMID shared with another connection does not prove the guest was deleted.

In **Alerts → Thresholds → Proxmox → Recovery**, **Orphaned backups** controls
alerts for retained backups with no matching guest. **Ignore VMIDs** is not
limited to orphaned backups: it suppresses backup-age alerts for matching IDs
across Proxmox connections using those settings, including live guests.
A trailing `*` matches a whole prefix. Leave the ignore list unchanged if you
mean to silence only one guest and another connection uses the same ID.
Neither setting changes or deletes backups.

### Local PVE backups are newer than Coverage

A recent archive in PVE and an old or **Unprotected** Coverage row are
different observations, not proof that the archive failed or the workload is
protected. Compare one existing archive with the same workload in Pulse:

1. Open **Proxmox → Backups → By date**. Clear search, start with
   **All nodes** and **All backup locations**, then select
   **PVE backup files** (**PVE files** on narrow screens). A list filter is
   not the protection policy; widening it does not refresh collection or
   change a backup's age.
2. Expand the archive to read **Source**, **Location**, **Created**, **State**
   and **Identifier** under **Details**, including on a phone. Compare these
   with the existing record in the owning PVE installation: connection,
   native node, guest type/ID, storage, volume identifier and archive time.
   Keep the native task's completion result separate from the archive's
   creation time. The PVE source names the inventory reader, not necessarily
   local storage: a PBS-backed storage target can also appear as a PVE file.
3. Open **Coverage**, clear its Protection filter, expand that same workload and open **More details**.
   Read the protection explanation and **Provider evidence**: provider,
   **Scope**, **Source**, **Reported outcome**, **History** and **Access**.
   A successful inventory read is not a backup-job completion result; keep task
   and restore-point states separate. Keep **All backup locations** for a
   whole-workload comparison. Selecting a location limits the listed
   artifacts and backup age, but does not recalculate the workload's posture.
   A visible archive and a green connection do not establish that the posture
   assessment received the same complete, correctly linked evidence. Read the
   [Protection assessment times](#protection-assessment-times) separately from
   the archive and task clocks; a recent evaluation is not a fresh collection.
4. Compare **Last backup** (**Backup** or **Age** at narrower widths) with the
   archive's timestamp. **Restore points** can show only a selection of the
   workload's points; use **By date** to locate an omitted archive. **Unknown**
   is not **None**: unavailable or future dates, or incomplete readable
   history, can prevent a reliable latest age. Do not substitute an older
   dated point for an unknown latest backup.

Use consistent private aliases when comparing installations: names, VMIDs and
storage names can repeat. If the readings still disagree, report the running
Pulse version, affected view, one archive's time/state and that workload's
protection explanation and Provider evidence. Keep the full volume identifier,
private paths, hostnames, credentials and full inventories out of public
reports; retain the exact originals privately.

**Do not run another backup, verification or restore, restart or re-enrol a
node, clear History, change retention or widen permissions to change the
badge.** If a guest is unresponsive or freeze/thaw is uncertain, stop this
display comparison and follow [Backup safety](VM_DISK_MONITORING.md#backup-safety).
An OK task or a corrected posture does not establish guest thaw, successful
writes to every covered filesystem or workload liveness.

## Stale Proxmox backup telemetry

When a Proxmox VE node or Proxmox Backup Server stops reporting fresh polling
data, hits a poll error, or goes degraded or offline in Pulse, **Proxmox →
Backups** (`/proxmox/backups`) keeps retained protection, job, and restore-point
records visible while marking them stale so retained `200 OK` responses do not
look like current protection:

- **Source detection:** Pulse checks backend Proxmox VE (`proxmox`) and PBS
  (`pbs`) source status, connection health, and resource staleness. An optional
  stale host agent on a Proxmox host does not mark backup telemetry stale while
  the underlying PVE or PBS API poll itself is healthy.
- **Page-level banners:** **Proxmox → Backups** separates explicit collection
  failures from silent staleness into two independent warning banners at the top
  of the page. When a PVE node or PBS server reports a collection error
  (`error`, `failed`, or `unauthorized`), a warning banner reads **Some Proxmox
  backup collections failed.** `Protection status, job counts, and restore
  points for affected sources show the last values received before polling
  failed. Check the affected Proxmox VE or PBS connections in Settings.` When a
  source stops updating without reporting an explicit failure, a warning banner
  reads **Some Proxmox backup readings are stale.** `Protection status, job
  counts, and restore points show the last values received before polling
  stopped.` Each banner appends a live-ticking detail line (`Last backup
  reading: ...`) naming up to three quiet PVE nodes or PBS servers, longest
  silence first (or up to three failed sources on the collection-failure banner,
  ranking sources that have never delivered a reading since startup first), with
  each source's last backup reading age (using provider `lastSeen` even without
  a separate backend stale detail string, disambiguating namesake sources with
  `(<instance>)` or `(PBS)` / `(PVE)`, and counting any remaining sources as
  `more source` / `more sources`) without re-announcing the status region.
  Failed collections date their last backup reading only from the provider's own
  `lastSeen` timestamp, never from a linked host agent, and show
  `(no reading time reported)` when no provider timestamp is present. When a
  stale source has a longer reported telemetry gap than its recent provider
  reading, the stale banner keeps `(reported stale age: <age>)` visible (and can
  name one extra source when its longer gap would otherwise be hidden) until the
  provider clock catches up. Each
  banner clears independently on live recovery and stays visible while **Backup
  servers** remain mounted during inventory failures or loading.
- **Backup health and Backup jobs:** **Backup health** switches a green
  protected verdict indicator to amber and adds `· Stale data` (or `· Poll
  failed` when any affected source reports an explicit collection failure) in
  the header without hiding protected counts, exception groups, or share bars.
  Protected guests on an affected source are counted in their own **Protected
  at last read** row, with an amber indicator and neutral count pill and bar so
  cached totals are not coloured as current success. Guests on sources that
  still report stay in the green **Protected** row. **Backup jobs** adds
  `· Stale data` (or `· Poll failed` for collection failures) in its header
  while keeping **Last 24h** pills and 14-day bars intact. Header tooltips in
  both cards tick their silence ages live in lockstep with the top banner.
- **Coverage rows and drawers:** Only workloads affected by a stale or failed
  PVE node, PVE connection, or PBS scope show a live-ticking cue beneath their
  posture (`Poll failed · <age>` or `Poll failed`, or `Poll failed` on compact
  phone layouts, when any affecting source reports an explicit collection
  failure, or `Stale · <age>` or `Stale data`, or `Stale` on compact
  phone layouts), derived from validated provider `sourceStatus.{proxmox,pbs}.lastSeen`
  timestamps (rejecting pre-2000 zero timestamps, sorting multi-source notices
  never-read and longest-silence first so badges surface the longest silence
  across PVE and PBS sources, dating `Poll failed` badges strictly from failed
  sources, and keeping healthy tables unsubscribed from the clock) and switch a
  green **Protected** indicator to amber. Unaffected fresh siblings stay
  untouched, and backup ages remain visible. Expanding an affected row shows
  `<posture> · <cue>` in the drawer status and an amber warning notice starting
  `Poll failed.` for explicit collection failures or `Readings are stale.` for
  quiet staleness (`protection status and restore points show the last values
  received.`) whose silence age ticks live with `aria-live="off"` inside
  `role="status"`.
- **By date rows and drawers:** Only restore points whose owning PVE or PBS
  source is stale or failed show the live-ticking amber cue (`Poll failed ·
  <age>` / `Poll failed` for explicit collection failures, or `Stale · <age>` /
  `Stale data`, and `Poll failed` / `Stale` on phones) beneath **State** while
  keeping **Verified**, **Unverified**, **Kept**, **Running**, **Failed**, and
  **Snapshot** badges visible. Expanding an affected restore point shows an
  amber warning notice starting `Poll failed.` for explicit collection failures
  or `Source telemetry is stale.` for quiet staleness (`newer backups or prunes
  may not appear yet.`) ticking live with `aria-live="off"` inside
  `role="status"`.
- **Search and Backup servers:** Search in both **Coverage** and **By date**
  matches `poll failed` and `collection error` for failed-poll rows, `stale` /
  `stale data` across non-fresh rows, stale details, and recorded source error
  text. The **Backup servers** table shows **PBS data stale** for quiet polls and
  **PBS collection failed** for explicit failures. Server header badges,
  status indicators, and expanded datastore **PBS data** notices update the
  age live when it is known. A failed collection takes its age only from
  `sourceStatus.pbs.lastSeen`, not from a linked agent. With no PBS reading
  time, the failure badge has no age and the collection banner says
  **no reading time reported**. A muted, expected-offline, or retired PBS server
  also displays an **Alerts muted**, **Expected offline**, or **Retired** badge
  in its **Backup servers** header (and in the collapsed **Server** disclosure
  summary on its datastore rows). For **Alerts muted** and **Expected offline**,
  choose **Resume monitoring** beside the badge to restore **Normal monitoring**
  without clearing unrelated operator overrides. To inspect all overrides or
  restore a **Retired** server's **Active** lifecycle, open one of its datastore
  rows (or the server row when it has no datastores), choose **Show server**,
  and switch to the **Manage** tab. See
  [Stale PBS readings and unread datastore capacity](PBS.md#stale-pbs-readings-and-unread-datastore-capacity)
  and [Un-muting an API-only PBS server](PBS.md#un-muting-an-api-only-pbs-server).

When live PVE or PBS polling recovers, the banner, header cues, row cues, and
drawer notices clear automatically. While telemetry is stale, check the affected
PVE or PBS connection in **Settings → Infrastructure** and confirm current
backups directly in Proxmox or PBS. Do not restart Pulse, run another backup,
verification, or restore, clear History, or widen token permissions just to
clear a stale indicator. If a guest is unresponsive or freeze/thaw is uncertain,
follow [Backup safety](VM_DISK_MONITORING.md#backup-safety).

## Proxmox replication freshness

**Proxmox → Replication** (`/proxmox/replication`) shows scheduled ZFS
replication jobs between Proxmox VE nodes from `/api/replication/jobs`, not
PBS backups. A replication row does not establish backup coverage, restore
readiness or guest thaw.

Because `/api/replication/jobs` carries no per-job source-health envelope,
Pulse derives each job's freshness from its owning Proxmox VE source node (or
the owning PVE connection when every node on that connection is stale or
impaired), using backend Proxmox staleness and poll health rather than a
fixed browser timer:

- **Table warning banners:** **Proxmox → Replication** separates explicit
  Proxmox collection failures from silent staleness into two independent
  banners above the table. When any displayed job's owning Proxmox VE source
  reports a collection error (`error`, `failed`, or `unauthorized`), a
  filter-aware warning banner appears above the table (**Some replication job
  collections failed.**: `Affected status, sync times, duration, and failure
  counts reflect the last values received before polling failed. Check the
  affected Proxmox VE connections in Settings.`). When a displayed job has
  stale Proxmox readings without an explicit failure, a filter-aware warning
  banner appears above the table (**Some replication job readings are stale.**:
  `Affected status, sync times, duration, and failure counts reflect the last
  successful Proxmox poll, not current conditions.`), hiding automatically when
  active filters narrow to current-only jobs or when live polling recovers.
  Each banner also names up to three affected Proxmox nodes or all-stale
  connections, longest silence first (ranking sources that have never delivered
  a reading since startup first), with the age of each source's own last
  Proxmox reading (`Last Proxmox reading: ...`, deduplicating multiple jobs on
  the same node or connection, disambiguating namesake nodes across instances
  with `(<instance>)`, falling back to `(no report for <age>)` when only
  backend health staleness age is available, counting any remaining entries as
  `more node` / `more nodes` or `more source` / `more sources`, ignoring
  linked-agent timestamps, and ticking live without re-announcing the status
  region).
- **Healthy jobs when the source goes stale:** Jobs whose last reported sync
  succeeded move out of **Healthy** into the amber **Stale** filter chip and
  display live-ticking **Stale · `<age>`** or **Stale data** (**Stale** on
  compact phone layouts), derived from validated provider `sourceStatus.proxmox.lastSeen`
  timestamps (including all-stale instance fallbacks using the oldest reading
  across instance nodes, while keeping healthy tables unsubscribed from the
  clock), instead of remaining green while polling is impaired. When the owning
  Proxmox VE source reports an explicit collection failure (`error`, `failed`,
  or `unauthorized`), those rows display live-ticking **Poll failed · `<age>`**
  or **Poll failed** (and **Poll failed** on compact phone layouts) instead,
  omitting the age when no Proxmox reading timestamp is available.
- **Impaired or non-healthy jobs:** **Failed**, **Pending**, **Unknown** and
  **Disabled** jobs keep their primary status and add a compact inline amber
  **Stale** cue (or stacked live-ticking `Stale · <age>` cue on desktop) beside
  it so existing failures are never masked by staleness. For explicit
  collection failures, that cue reads **Poll failed · `<age>`** or **Poll
  failed** (and **Poll failed** on compact phone layouts).
- **Finding affected jobs:** Select the **Stale** filter chip (shown whenever
  at least one job is stale) or search for `stale` to list stale jobs, or
  search for `poll failed` to list only jobs affected by a Proxmox collection
  failure.
- **Stale schedule times:** When a job's readings are stale, **Next sync** does
  not raise a red overdue warning after the last reported schedule passes or an
  amber imminent highlight before it. A past schedule displays a neutral
  elapsed time (for example, `5m ago`) in the table and **Last scheduled sync**
  in expanded details, while a future schedule displays `in <time> (last read)`
  in expanded details. Valid overdue and imminent warnings stay active for
  fresh sibling jobs and return automatically when live polling recovers.
- **Inspecting an affected job:** Expand the row to read the amber **Stale
  data.** (or **Poll failed.** when the owning Proxmox poll failed) warning
  banner (whose silence age ticks live with `aria-live="off"` inside
  `role="status"`), **Last reported** (**Healthy** for stale jobs whose
  last sync succeeded), **Failures**, **Route**, **Last sync**, **Next sync**
  (or **Last scheduled sync** once a stale schedule has passed) and **Last
  polled** (when supplied by `/api/replication/jobs`). Live relative ages,
  backup-age shields, and schedule countdowns anchor to live Pulse server wall
  time (synchronized from same-origin non-cached HTTP `Date` headers and
  WebSocket `pong` timestamps, never from snapshot `lastUpdate`, with a 2.5 s
  engage and 1.5 s release deadband so synced browsers stay at 0 ms offset) so
  a skewed workstation clock neither makes live backups or syncs look falsely
  stale nor masks real staleness. A changing relative **Last sync** or elapsed
  schedule time still only reflects advancing time and is not proof of a new
  poll.

When live Proxmox polling resumes, incoming node updates clear the stale
banner, inline cues and **Stale** filter count automatically without
reloading the page. While readings are stale or **Unknown**, check the owning
PVE connection's health and confirm existing job status directly in Proxmox.
Do not restart Pulse, trigger a manual sync, change schedules or widen token
permissions just to clear a stale badge. For an unresponsive guest or
uncertain freeze/thaw, follow [Backup safety](VM_DISK_MONITORING.md#backup-safety).

## Missing or inconsistent evidence

1. Open the relevant platform view, clear its search and filters, and check the
   selected connection and organisation. Record the route that is affected.
2. Inspect connection health, the latest observation time and any collection
   error. Wait for that provider's configured polling interval, not a fixed
   30-second assumption. A green connection badge does not prove that every
   history or backup read succeeded.
3. Check the expected artifact in the provider's own inventory using an
   existing authorised session. Verify its identity, location and permissions;
   do not grant write or restore permissions merely to fill a monitoring row.
4. For an **Unknown** posture, expand the coverage row and use the specific
   limiting evidence. Resolve that collection or identity gap; do not turn
   retained artifacts into a protection claim by clearing Pulse history.

If the guest stopped responding during backup, preserve the task's warning or
thaw error and the observations already available. Do not repeat the backup,
reset the guest, or run active guest-agent probes just to reproduce it. Use
the provider's recovery procedure; a separate trusted guest console can help
assess the guest, but a console connection alone does not clear the precaution.
Keep monitoring paused until the independent post-backup checks above confirm
thaw, writes to every covered filesystem and workload liveness, not just until
Pulse's backup badge looks healthy.

When reporting missing records, share the failing view, running Pulse version,
affected provider, time range, expected reading and relevant redacted error.
Use consistent placeholders for private hostnames, datasets and IDs. Do not
share full backup inventories, request headers, tokens, cookies or recovery
keys. See [safe issue reporting](TROUBLESHOOTING.md#-getting-help).

## API reference

These are read-only monitoring endpoints. Use an existing authenticated browser
session or a `monitoring:read` token supplied through a private header file,
never a token in a URL or diagnostic command argument. See [API access](API.md).

| Method | Endpoint | Result |
|---|---|---|
| `GET` | `/api/recovery/points` | Paged recovery points |
| `GET` | `/api/recovery/rollups` | Paged subject summaries |
| `GET` | `/api/recovery/series` | Completed-point counts grouped by day |
| `GET` | `/api/recovery/facets` | Filter values from matching points |
| `GET` | `/api/recovery/postures` | Canonical resource postures and limiting evidence |

### Point and rollup filters

Points, rollups, series and facets accept these filters:

| Parameter | Values or meaning |
|---|---|
| `platform` | `proxmox-pve`, `proxmox-pbs`, `truenas` or `kubernetes`; `provider` is an alias |
| `kind` | `backup`, `snapshot` or `other`; TrueNAS replication results use `backup` |
| `mode` | `local`, `remote` or `snapshot` |
| `outcome` | `success`, `warning`, `failed`, `running` or `unknown` |
| `from` | Lower time bound in RFC3339, for example `2026-10-01T00:00:00Z` |
| `to` | Upper time bound in RFC3339 |
| `subjectResourceId` | Exact linked resource identity; `itemResourceId` is an alias |
| `rollupId` | Exact subject summary identity |
| `q` | Text search; `query` is an alias |

For example, this relative browser request selects PBS backup records within
the stated time bounds without putting a credential in the URL:

```text
/api/recovery/points?platform=proxmox-pbs&kind=backup&from=2026-10-01T00:00:00Z&to=2026-10-02T00:00:00Z&page=1&limit=100
```

Use `from`/`to`, not `since`/`until`, and `subjectResourceId`, not `subject`.
Unrecognised query names do not apply those filters. Invalid `from` or `to`
values return an error rather than an empty result.

Points and rollups accept `page` (starting at 1) and `limit` (default **100**,
maximum **500**). Their response has a `data` array and `meta` pagination;
inspect every required page rather than assuming the first is the inventory.
Series and facets return aggregate data, not that paged-list contract.
`/api/recovery/series` returns dense daily buckets bounded to at most **3,660**
UTC days ending at `to`, so a wider `from` to `to` window keeps only the newest
3,660 days. Unlinked Kubernetes PVC and TrueNAS dataset rollups include their
reporting cluster or connection scope so same-named subjects on different
clusters or appliances stay separate instead of sharing one rollup.

### Posture lookup

`/api/recovery/postures` uses a separate filter contract. Repeat `resourceId`
for a batch of at most **200** resource IDs, or omit it for a paged list.
`state=attention` selects attention postures; `page` and `limit` control list
pagination. Its response includes policy and provider evidence states. Do not
apply point filters to this endpoint or re-derive posture from artifact count.

## See also

- [PBS integration](PBS.md) — access, data sources and host History
- [TrueNAS integration](TRUENAS.md) — snapshots and replication monitoring
- [VM disk monitoring](VM_DISK_MONITORING.md) — guest-agent and backup safety
- [Migrating Pulse](MIGRATION.md) — configuration transfer versus a full-state backup of Pulse itself
