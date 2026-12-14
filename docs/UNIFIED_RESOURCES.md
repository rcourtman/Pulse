# Unified Resource Model

Pulse v6 introduces a **unified resource model** that normalizes all monitored infrastructure (Proxmox VE, Proxmox Backup Server, Proxmox Mail Gateway, Docker, host agents, Kubernetes, TrueNAS, VMware vSphere, and Availability checks) into a single, consistent data structure.

## Why Unified Resources?

In earlier versions, each platform had its own data model, API endpoints, and frontend pages. This created:

- Duplicate UI code for each platform
- Inconsistent filtering and search
- No cross-platform comparison
- Separate alert logic per platform

The unified model eliminates this by representing **every resource** as a single `Resource` struct with a common set of fields plus optional platform-specific extensions.

## Core Concepts

### Resource

Every monitored entity is a `Resource` with:

| Field | Description |
|---|---|
| `id` | Globally unique identifier |
| `name` | Display name |
| `type` | `agent` (Proxmox node, host agent or other host-class parent; `docker-host` when it carries only Docker data), `vm`, `system-container`, `app-container`, `docker-service`, `storage`, `ceph`, `physical_disk`, `pbs`, `pmg`, `network-share`, `network-endpoint`, `pod`, `k8s-cluster`, `k8s-node`, `k8s-deployment`, plus further `docker-*` and `k8s-*` types |
| `status` | `online`, `warning`, `offline`, `unknown` (critical severity is reported separately as `critical` in the `health` object's verdict) |
| `health` | Backend-owned canonical health envelope with a `verdict` (including `stale` and `critical`) and stable `reasons` (`code` such as `telemetry_stale` plus optional detail) |
| `sources` | Array of contributing data sources (e.g., `["proxmox", "agent"]`) |
| `sourceStatus` | Per-source health status |
| `metrics` | CPU, memory, disk, network (when available). Capacity percentages use the canonical `0`–`100` percentage-point scale, so sub-1% usage such as `0.88%` stays in percentage points rather than being multiplied by 100. Proxmox and PBS CPU ratios are normalised into percentage points |
| Platform extensions | `.kubernetes`, `.truenas`, `.docker`, etc. |

### Sources

A single resource can be reported by **multiple sources**. For example, a Proxmox node might have data from both the PVE API and a host agent:

```
sources: ["proxmox", "agent"]
sourceStatus:
  proxmox: { status: "online", lastSeen: "..." }
  agent: { status: "online", lastSeen: "..." }
```

The aggregate `status` is computed from all contributing sources.

### Proxmox VE 9.3 persistent identity

On Proxmox VE 9.3 and later, Pulse reads persistent guest identity (`uid` and
`rtime`) and cluster identity (`cluster-id` from `GET /cluster/status`, for
both clustered and standalone hosts):

- **Upgrade continuity and live migration:** Existing guests keep their
  pre-9.3 canonical ID when they receive their first `uid`, and live migrations
  between nodes in the same cluster stay pinned to that same canonical ID.
- **VMID reuse isolation:** When a VMID slot on the same Proxmox instance is
  reused by a different guest with a new `uid`, Pulse mints a distinct
  UID-based canonical ID so overrides, metadata, alerts, and sibling-node
  History do not leak from the deleted guest.
- **Cluster identity guard:** Differing `cluster-id` values prevent independent
  clusters or standalone nodes that share a cluster or node name from
  auto-merging during membership reconciliation or unified node matching.

### Data Sources

| Source | What it feeds |
|---|---|
| `proxmox` | Proxmox VE API — nodes, VMs, containers, storage |
| `pbs` | Proxmox Backup Server — datastores, backups, sync jobs |
| `pmg` | Proxmox Mail Gateway — mail stats, cluster health |
| `agent` | Unified agent — host metrics, temperatures, S.M.A.R.T. |
| `docker` | Docker/Podman — containers, images, networks |
| `kubernetes` | Kubernetes — clusters, nodes, pods, deployments |
| `truenas` | TrueNAS — system info, ZFS pools, datasets, snapshots, replication |
| `vmware` | VMware vSphere: vCenter and ESXi hosts, VMs, datastores, networks |
| `availability` | Availability checks: website, service, device, and TLS certificate checks |

## Unified Navigation

The v6 UI keeps platform-shaped top-level navigation. The unified resource model sits behind it, but there are no separate Dashboard, Workloads, Storage or Recovery pages.

| Page | What it shows |
|---|---|
| **Map** | Interactive infrastructure map across monitored networks, hosts, workloads, storage, and checks (`/map`) |
| **Proxmox**, **Docker**, **Kubernetes**, **TrueNAS**, **vSphere**, **Machines** | One page per platform, shown only when Pulse has resources for that platform (**Machines** includes **Machines** at `/standalone/machines` and **Machines → VMs** at `/standalone/vms` for agent-reported libvirt/KVM guests) |
| **Availability** | Website, service, device, and TLS certificate checks (`/availability`) |
| **Alerts** | Alerts across all platforms |
| **Patrol** | Patrol checks, shown only when AI is enabled |
| **Actions** | Approvals, ready work and recorded outcomes |
| **Settings** | Pulse configuration, shown only to users with settings access |

`/infrastructure` is not a page of its own. It redirects to the first available platform page, or to Settings (or Alerts when the user has no settings access) when no platform has resources.

### Unified Routes

The unified `/workloads`, `/storage` and `/recovery` routes that briefly shipped in earlier release candidates were reverted in `v6.0.0-rc.6` and do not exist. See [Migration Guide](MIGRATION_UNIFIED_NAV.md) for the platform-shaped equivalents.

### Stale Pulse Agent telemetry on Machines

On **Machines** (`/standalone/machines`), Pulse keeps a host's last known metrics visible when its Pulse Agent stops reporting, but marks the readings clearly so stale hosts do not appear healthy:

- **Status and filter classification:** When `agent.stale` is true, `lastSeen` is older than 5 minutes, `sourceStatus.agent` records an error or a status other than connected, pending, unknown or offline, or backend `health.verdict` is `stale` (or `telemetry_stale` is recorded) for the agent itself, the host leaves **Healthy**, joins **Degraded**, and shows an amber **Stale** status indicator. A backend stale verdict counts for the agent only while the agent source is not reporting as connected and no other source on that host, such as an availability check or Docker, is impaired. A host whose agent is still reporting is therefore not marked **Stale** when only one of those other sources stalls. Explicit **Offline** and awaiting-first-report states remain distinct.
- **Table banner and row cue:** A table-level warning banner lists affected hosts and ages (`Telemetry is stale for <host> (<age>). CPU, memory, disk, and sensor readings shown are last known values until their agents report again.`). Each affected row displays an always-visible compact amber cue beneath the machine name (`Stale · <age>` or `Stale data` on desktop, and `Stale` on narrow screens).
- **Expanded details, search, and fallbacks:** Expanding a stale machine displays an amber warning notice (`Agent has stopped reporting.`, the last report age, `Showing last known readings.`, and `Last error:` when recorded). Machine search matches stale labels, detail text, and recorded source errors. Retained RAID summaries are labelled `RAID Arrays (last known)`, and retained temperatures stay muted as last-known values.
- **Standalone VMs (`/standalone/vms`):** On **Machines → VMs**, stale VMs, including guests last reported stopped (`shutoff`, `stopped`, `halted`, or `offline`), join **Attention** instead of **Running** or **Stopped**, because **Stopped** describes a confirmed state rather than a last-known state from stale agent telemetry. The row keeps the last reported power state and configuration visible (appending `· Stale` to the status label) while continuing to withhold live CPU, memory, disk I/O, and network utilization for VMs last reported stopped until fresh telemetry arrives.

### Stale workload telemetry

Workload tables and drawers (VMs, system containers, and container workloads across Proxmox, VMware vSphere, Docker, and Kubernetes) project canonical resource staleness and primary provider `sourceStatus` directly onto each workload row:

- **Primary provider scope:** Staleness tracks the workload's primary hypervisor or container provider (`Proxmox`, `vCenter`, `Docker`, or `Kubernetes`). On hybrid workloads (such as a Proxmox VM with an optional Pulse agent), fresh hypervisor readings stay unflagged when only the linked agent goes silent. Agent-sourced fields track agent staleness separately.
- **Filter routing and status priority:** Stale running and stopped workloads leave **Running** and route into **Attention** so stale workloads do not appear healthy, while explicit `offline`, `error`, and `failed` resource states stay ahead of staleness. If a running workload also has a failed attached availability probe, the header indicator keeps the probe warning alongside the stale label (`Running, not responding to probe · <stale label>`).
- **Parent node headers and workload rows:** Only a confirmed offline parent node marks its guests **Node offline** and dims them. A stale or degraded parent node displays an amber **Stale data** badge in the node group header (`Node telemetry is stale. Workload readings below reflect the last poll received.`) while keeping last-known guest rows readable. A collection-errored parent node (`error`, `failed`, or `unauthorized` connection health) displays an amber **Collection error** badge (`Proxmox collection failed for this node. Workload readings below reflect the last poll received.`) and keeps last-known guest rows readable when retained host state is present. Affected workload rows show an inline amber cue (`Stale · <age>` when report age is available, or `Stale data` for quiet staleness, and `Collection error · <age>` or `Collection error` for explicit `error`, `failed`, or `unauthorized` collection failures without borrowing an unrelated impaired source's age) with hover detail while preserving last-known metrics.
- **Search and workload drawer:** Workload search matches stale labels, stale detail text (`Showing the last values received.`), and recorded source error text (matching both `collection error` and `stale data` for explicit collection failures). Expanding a stale workload aligns the drawer header status dot to amber, shows an inline **Readings are stale** warning notice with the provider stale detail (or **Collection error** for explicit collection failures), defers stale primary-provider metrics in inline History as last-known (`Last value received <age> ago.` or `Last value received before polling stopped.`), or `Collection error. Last value received <age> ago.` / `Last value received before collection failed.` for explicit collection errors, while keeping live linked-agent disk readings current when the agent supplies disk usage, and keeps static total disk capacity (`<total> disk`) in the drawer facts strip instead of showing stale used bytes. These notices and deferred metrics clear reactively as soon as live telemetry resumes.

### Colouring workload I/O values by rate

On Proxmox and VMware vSphere workload tables in **Bars** mode, open **View → I/O values** to switch between **Outliers** (the default, where only rates far above the other workloads stand out) and **By rate**. The choice is stored in browser storage.

- **Rate bands:** In **By rate** mode, each Net I/O and Disk I/O direction is styled on its own using 1024-based units so a quiet direction never inherits its partner's emphasis. Values under `1 KB/s` (including `0 B/s`) stay muted, `1 KB/s` to under `1 MB/s` use default text, `1 MB/s` and up use teal semibold, and `10 MB/s` and up use fuchsia bold.
- **Activity, not severity:** The colour bands show throughput activity rather than an alert threshold. In a quiet cluster where both directions are under `1 MB/s`, the dominant direction still keeps its top-outlier emphasis without bolding an idle `0 B/s` partner.
- **Stale readings stay uncoloured:** When a workload's readings are stale, **By rate** leaves the last recorded I/O values uncoloured and adds `(Stale reading, not coloured by rate)` to the hover title so retained numbers are not mistaken for live throughput.

### Platform stale-reading banners

Across platform overviews and inventory tabs, canonical resource staleness (`health.verdict: stale` or an impaired primary source) also surfaces a warning banner so last-known readings are never mistaken for live health:

- **Proxmox VE Overview** (`/proxmox/overview`): **Some Proxmox VE collections failed.** means the VE source or its connection reports an explicit failure (`error`, `failed`, or `unauthorized`), or the source reports an error before it has an established status. Affected node and guest readings may be missing or out of date. **Some Proxmox VE readings are stale.** qualifies retained values when VE explicitly reports staleness, other VE health is impaired, or backend health marks VE readings stale (`verdict: stale` or `telemetry_stale`). Both warnings add a detail line (`Last Proxmox VE reading: ...`) naming up to three affected nodes longest silence first with each node's own Proxmox VE reading age (counting additional nodes as `and N more node(s)`, marking unset timestamps `(no reading time reported)`, distinguishing same-named nodes by connection, cluster, or node ID, or showing `Affected: N guest(s).` when only guests are affected). Both warnings can appear together for different readings and clear independently as VE recovers. Pending discovery without an error and linked-agent-only stalls do not trigger a VE warning.
- **Storage pools and physical disks**: **Some storage pool readings are stale.** (capacity, usage, and health) and **Some physical disk readings are stale.** (SMART health, temperature, and wear) appear above affected tables when visible sources stop updating, while explicit collection failures (`error`, `failed`, or `unauthorized`, preserving collection-failure precedence across merged records and Ceph pool consolidation) trigger separate **Some storage pool collections failed.** and **Some physical disk collections failed.** banners so a stale source cannot hide a collection failure. Both banners can appear together with independent live-ticking detail lines and hide automatically when filters narrow to current-only resources or live polling recovers. For an explicit collection failure, affected storage pool rows show **Poll failed** with the last reading age when known (without hiding the pool state or an open alert, and keeping the reported poll error in the expanded row), and affected physical disk rows and linked guest physical disks show **Poll failed** instead of **Stale** or **Stale data** (with the last reading age when known and without hiding **Replace Now** or **Needs Attention**), while the expanded disk drawer leads with **Poll failed.** and the reported poll error. Physical disk freshness also honours backend health staleness (`verdict: stale` or `telemetry_stale`), while ignoring availability-only staleness when the disk's primary telemetry source is online.
- **Proxmox Ceph, Replication, and Mail Gateway**: Filter-aware banners appear above **Proxmox → Ceph** (**Some Ceph cluster readings are stale.**), **Proxmox → Replication** (**Some replication job readings are stale.**), and **Proxmox → Mail Gateway** (**Some Mail Gateway readings are stale.**), clearing when filtered to current-only rows or when live polling resumes. **Proxmox → Ceph** and **Proxmox → Replication** also show separate **Some Ceph cluster collections failed.** and **Some replication job collections failed.** banners for collection errors, so a stale source cannot hide a failed one. For Ceph, check the VE connection in Settings or the reporting host agent. The row detail names the **Last collector** when known. Replication still points to the affected Proxmox VE connections in Settings, and rows whose Proxmox VE source reports an explicit collection failure show **Poll failed** (`Poll failed · <age>` when an age is known) instead of **Stale** or **Stale data**, matching `poll failed` in search without hiding **Failed** job verdicts or quiet **Stale** controls. Both kinds of banner can appear together, and a cluster or node name shared by more than one connection is labelled with that connection (`(<instance>)`). **Proxmox → Mail Gateway** likewise shows a separate **Some Mail Gateway collections failed.** banner when its connection fails or its PMG poll reports `error`, `failed`, or `unauthorized`, pointing to the affected Mail Gateway connections in Settings, and labels gateways that share a name with their PMG host (`<name> (<PMG host>)`). Each banner also names up to three stale sources, longest silence first, with each source's last reading age: **Proxmox → Ceph** lists affected Ceph clusters (`Last Ceph reading: ...`, counting additional clusters as `more cluster` / `more clusters`), **Proxmox → Replication** lists affected replication nodes or sources (`Last Proxmox reading: ...`, counting additional entries as `more node` / `more nodes` or `more source` / `more sources` when falling back to an instance name), and **Proxmox → Mail Gateway** lists affected Mail Gateways (`Last Mail Gateway reading: ...`, counting additional gateways as `more gateway` / `more gateways`). On **Proxmox → Ceph**, failed polls show **Poll failed** (`Poll failed · <age>` when report age is known) beneath the cluster name and switch affected **Healthy** or **Unknown** rows and drawer headers to amber **Poll failed** while preserving worse **Warning** and **Critical** verdicts. Quiet or backend health-stale clusters keep **Stale data** / `Stale · <age>` and amber **Stale**, initial `pending` clusters stay out of **Stale**, Ceph search matches `poll failed`, `collection error`, and `stale data`, and all-running MON/MGR **Services** rows demote from bright green to neutral inside stale Ceph drawers while keeping last-reported values visible. On **Proxmox → Mail Gateway**, failed connections show **Poll failed** without using the attempt time as a reading. For other collection errors and backend health staleness, the table and drawer show the report age when known. The view keeps error details searchable, keeps pending or unrelated stalls quiet, and demotes stale cluster node dots from green to neutral.
- **Proxmox Backups** (`/proxmox/backups`): **Some Proxmox backup collections failed.** identifies explicit Proxmox VE or PBS poll and authentication failures (`error`, `failed`, or `unauthorized`), while **Some Proxmox backup readings are stale.** covers sources that went quiet without a reported failure, and both banners can appear together and clear independently on live recovery. **Backup health** and **Backup jobs** headers add `· Poll failed` when any affected backup source failed collection (or `· Stale data` when only quiet sources remain) without hiding counts, bars, or **Last 24h** pills. Affected **Coverage** and **By date** rows and open drawer headers show **Poll failed** (`Poll failed · <age>` when a failed source has a prior reading, dating failed-poll badges strictly from failed sources so a quiet sibling never invents an age for a never-read failure, and `Poll failed` on compact phone layouts) instead of **Stale** or **Stale data**. Expanded **Coverage** and **By date** drawer warnings lead with `Poll failed.` for collection failures while keeping `Readings are stale.` (Coverage) and `Source telemetry is stale.` (By date) for quiet staleness, and search in both tables matches `poll failed`, `collection error`, and `stale data`.
- **Docker host drawer** (`/docker/hosts`): Stale or collection-errored Docker hosts no longer show a green **Online** status dot in the drawer header across the **Overview** and **Manage** tabs (keeping explicit offline and degraded states ahead of staleness). Opening **Overview** surfaces the stale or collection-error notice at the top, withholds stale live readings and RAM/disk usage facts in favour of retained history (`Docker collection error. Showing its history only.` or `No recent report. Showing its history only.`), lifts non-offline danger states into **Observed state**, and leaves unreported Network I/O directions unfabricated rather than showing `0 B/s`.
- **Docker Compose Applications** (`/docker/applications`): **Some Compose application readings are stale.** appears above affected Compose application rows when Docker reporting goes quiet, while explicit Docker collection failures (`error`, `failed`, or `unauthorized`) trigger a separate **Some Compose application collections failed.** banner so a quiet stale host cannot hide a failed one. Both banners hide when filters narrow to current-only applications or live Docker reporting recovers. A Compose project shows a green **Healthy** pill only when every container is running and confirms a Docker healthcheck. When all containers are running without a Docker healthcheck result, the row shows **Running** under the **Running normally** filter (compact **Running**). Projects with failing, unhealthy, alerted, or failed-service-check containers, or stale Docker reporting, stay under **Attention** (showing `<N> needs attention` / `<N> need attention` or the amber stale cue), while explicit Docker collection failures show **Collection error** (`Collection error · <age>` when a valid Docker `lastSeen` timestamp is present, without adopting unrelated `health.telemetry_stale` ages) and stack below the application name on narrow phone viewports. Projects where not all containers are running without a failure or stale reading show a neutral **Not all running** status (compact **Not all up**, detail `Not all containers report running.`) without showing green or implying failure. Attached **Service checks** on a Compose application never show a green dot or green result text when their latest probe reading is stale (**Stale reading**), lacks a poll interval or validity window (**Freshness unknown**), or reports an indeterminate, degraded, or disagreed outcome. Red and amber failure pills stay ahead of staleness while keeping last measured latency and hover details visible.
- **Docker Swarm, Images, Storage, and Networks** (`/docker/swarm`, `/docker/images`, `/docker/storage`, `/docker/networks`): Separate **Some Docker Swarm collections failed.**, **Some Docker image collections failed.**, **Some Docker storage collections failed.**, and **Some Docker network collections failed.** banners appear alongside their stale-reading banners, each with its own live-ticking `Last Docker reading:` detail line, so a quiet stale host cannot hide a collection failure. Rows and drawers from an errored Docker source show **Collection error** (`Collection error · <age>` when a valid Docker `lastSeen` timestamp is present, without adopting unrelated `health.telemetry_stale` ages) instead of **Stale data**, and on narrow phone viewports the inline cue stacks below the row name so long names remain readable.
- **Kubernetes** (`/kubernetes/*`): **Some Kubernetes readings are stale** and **Some Kubernetes collection sources are degraded** render independently across all seven Kubernetes tabs (including direct bookmarks) so both warnings stay visible together when one source is stale and another has a degraded collection source, excluding pending or agent-only staleness and clearing each warning independently on live recovery. Each warning names up to three stale or degraded clusters, longest silence first, with each cluster's last Kubernetes reading age (`Last Kubernetes reading: ...`, counting additional clusters as `more cluster` / `more clusters`) from the Kubernetes source rather than a linked host agent's refresh time, or counts affected non-cluster resources (`Affected: ... resource` / `resources`) when no cluster row itself is affected. On Kubernetes clusters, nodes, pods, and deployments whose Kubernetes source is in collection error or degraded state, rows show the specific **Collection error** or **Collection degraded** status label with a live age derived from `sourceStatus.kubernetes.lastSeen` (rather than a generic **Degraded** label or a duplicate inline freshness cue), keep native non-healthy statuses (`NotReady`, `CrashLoopBackOff`, `Failed`, `Pending`, `Unschedulable`, `Offline`, and replica shortfalls) visible alongside the inline freshness cue, and include `Last Kubernetes report: <age> ago.` in open drawer notices without borrowing unrelated `health.telemetry_stale` ages.
- **TrueNAS Overview, Storage, Protection, and Drawers**: **Some TrueNAS readings are stale** appears on **TrueNAS → Overview** when readings stop updating (including backend health staleness). **TrueNAS collection failed** instead identifies an explicit error, failure, or unauthorized source status and points to the connection in Settings. The warnings can appear together for different readings. Initial discovery stays quiet unless backend health explicitly marks the reading stale. Each Overview warning names up to three affected systems, longest silence first, with the age of each system's last TrueNAS reading (`Last TrueNAS reading: ...`, counting any remaining systems as `more system` / `more systems`) from the TrueNAS source rather than a linked agent's refresh time, or counts stale **Health Alerts** rows (`Affected: ... alert` / `alerts`) when no system is affected. In **TrueNAS → Overview** **Health Alerts**, rows whose TrueNAS source reports an explicit collection failure (`error`, `failed`, or `unauthorized`) show **Collection error** (`Collection error · <age>` when report age is known, without borrowing an unrelated impaired source's staleness age) instead of **Stale data**, while keeping both `collection error` and `stale data` searchable. **TrueNAS → Storage** and **TrueNAS → Protection** (`/truenas/protection`) make the same split with two independent, filter-aware banners each: **Some TrueNAS storage collections failed.** or **Some TrueNAS protection collections failed.** when an owning system reports an explicit collection failure (`error`, `failed`, or `unauthorized`), ending `Check the affected TrueNAS connections in Settings.`, and **Some TrueNAS storage readings are stale.** or **Some TrueNAS protection readings are stale.** when readings went quiet without a reported failure. They appear above affected pools, datasets, and disks on Storage (with Storage search matching stale labels and collection-error text) and above affected ZFS snapshot and replication rows on Protection. A system with both failed and stale rows is listed only under the failure banner, each banner names its own systems in a live-ticking `Last TrueNAS reading: ...` line, and identically named appliances are labelled `<name> (<connection ID>)` so you can tell which connection failed and which went quiet. Across Storage and TrueNAS detail drawers (systems, pools, datasets, physical disks, shares, VMs, and apps), backend health staleness (`verdict: stale` or `telemetry_stale`) includes report-age detail (`No TrueNAS report for <age>` or `(last report <age> ago)`), positive green status tones are demoted to neutral while last-reported values and warning or danger tones remain visible, and drawer metric History defers stale TrueNAS readings as last-known values while hybrid appliances with a connected Pulse agent keep live agent host metrics flowing when only the TrueNAS API stalled unless backend health marked the system stale.
- **VMware vSphere Overview, Storage, Networks, and Activity**: On **vSphere → Overview** and **vSphere → Health** (`/vmware/health`), **Some vSphere collections failed** identifies explicit vCenter collection errors (`error`, `failed`, or `unauthorized`), **Some vSphere collection sources are degraded** identifies other impaired sources, and **Some vSphere health readings are stale** identifies aged-out readings. The warnings can appear together and clear independently on recovery. `New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.` Each warning names up to three affected ESXi hosts, longest silence first, or names affected VMs, datastores, or networks when no ESXi host is affected in that group. `Last vCenter reading: ...` uses the vCenter source rather than the linked agent's refresh time (falling back to reported staleness age). Additional affected entries in the list are counted as `more host` / `more hosts` or `more resource` / `more resources`. In the **vSphere → Overview** ESXi hosts table, stale rows keep the last reported power state visible next to the stale notice without a green current-power dot: desktop shows a muted dot for a stale powered-on state with **Last reported** beneath the power label, and narrow screens show `Last power: <state>` inline beneath the host name, restoring the current state cue on the first fresh snapshot. ESXi host rows whose vCenter source is in an error state display **Collection error** beneath the host name, while pending or unknown vCenter sightings without an error stay quiet instead of showing **Stale data** and hybrid hosts with an online vCenter connection and a stale agent stay healthy. vSphere host, datastore, network, and VM search indexes stale labels and vCenter collection-error messages. On **vSphere → Overview** and **vSphere → Health** (`/vmware/health`), if the separate Health read fails, Pulse keeps the host overview and any retained alarms visible, shows **Could not refresh vSphere health signals** (`New alarms may be missing, and older alarms may still be listed.`) with a **Retry health read** action until a Health read succeeds, and replaces **No active vSphere health signals** with **No vSphere health signals in the available readings** (`Pulse cannot confirm whether there are new alarms.`) whenever the Health view is empty while health readings are stale, degraded, or unreadable. Filter-aware banners also appear above **vSphere → Storage** (`/vmware/storage`, **Some vSphere datastore readings are stale.**), **vSphere → Networks** (`/vmware/networks`, **Some vSphere network readings are stale.**), and **vSphere → Activity** (`/vmware/activity`, **Some vSphere activity readings are stale.**), hiding when filters narrow to current-only rows, on agent-only staleness, or when live vCenter polling recovers. When a vCenter connection reports a collection error (`error`, `failed`, or `unauthorized`), its rows move out of those stale banners into separate **Some vSphere datastore collections failed.**, **Some vSphere network collections failed.**, and **Some vSphere activity collections failed.** banners that point to the affected vCenter connections in Settings, so a stale source cannot hide a failed one. Datastore, network, and activity rows from that connection show **Collection error** beneath the name with the last reading age (`Collection error · <age>`), matching the ESXi host rows, and the activity drawer heads its notice **Collection error.**, while rows whose readings only aged out keep **Stale data · <age>**. In **vSphere → Overview** and **vSphere → Health** **Health Signals**, rows whose vCenter source reports an explicit collection failure (`error`, `failed`, or `unauthorized`) likewise show **Collection error** (`Collection error · <age>` when report age is known, without borrowing an unrelated impaired source's staleness age) instead of **Stale data**, while keeping both `collection error` and `stale data` searchable. Both kinds of banner can appear together, each naming up to three affected vCenter connections, longest silence first, with a live-ticking last reading age (`Last vCenter reading: ...`, counting additional connections as `more vCenter` / `more vCenters`).
- **Infrastructure Map** (`/map`): **Some map collections failed.** (when visible resources report explicit collection or polling failures), **Some map collections failed and other readings are stale.** (when both collection errors and quiet staleness appear in the active view), **Map readings are stale and some collections failed.** (when estate-wide telemetry has expired alongside collection errors), **Some map readings are stale.** (when visible resources in the active view have stopped reporting), or **Map readings are stale.** (when no fresh telemetry has arrived recently across the estate) appears above the map stage across **By host** and **By role** layouts. Explicit collection failures switch affected tiles to **needs attention** (keeping stronger **critical** and **off** verdicts ahead), add a **POLL ERR** badge on host headers and **Collection error** badges with failure details in the inspector drawer and on affected storage pools, and keep affected resources visible under the **Critical & warning** filter, while explicit stale `sourceStatus` prevents affected tiles from showing a green **Healthy** dot (keeping stronger critical and attention verdicts ahead of staleness). The banner hides when filters narrow to current-only resources or zero matches, avoids leaking resource names under **Hide names** (redacting raw error details as well), and clears automatically on live recovery.

## API

### Primary Endpoint

```
GET /api/resources
```

Returns all unified resources. Supports query parameters:

| Parameter | Description |
|---|---|
| `type` | Filter by resource type, comma-separated (`agent`, `vm`, `system-container`, `app-container`, `storage`, `pod`, etc.). Unknown tokens return HTTP 400. |
| `source` | Filter by data source, comma-separated (`proxmox`, `pbs`, `pmg`, `agent`, `docker`, `kubernetes`, `truenas`, `vmware`, `availability`) |
| `excludeSource` | Exclude one or more data sources, comma-separated |
| `status` | Filter by status (`online`, `warning`, `offline`, `unknown`) |
| `parent` | Filter by parent resource ID |
| `cluster` | Filter by cluster name |
| `namespace` | Filter by Kubernetes namespace |
| `q` | Case-insensitive substring match on resource name |
| `tags` | Filter by resource tag |
| `page` | 1-based page number (default `1`) |
| `limit` | Page size (default `50`, maximum `100`) |
| `sort` | Sort field: `name` (default), `status`, `type`, or `lastSeen` |
| `order` | Sort direction (`asc` or `desc`, default `asc`) |

### Resource Details

`GET /api/resources` prunes heavy platform-specific fields (such as PMG domain statistics) to keep list responses compact. Fetch the full payload for one resource with `GET /api/resources/{id}` (URL-encoding the canonical resource ID). Real-time updates are also pushed to the frontend over the unified state WebSocket connection.

### Authorization and Redaction Boundaries

- **Resource reads and identity mutations:** Reading `/api/resources`, `/api/resources/{id}`, facets, timelines, stats, storage summaries, storage incidents, and maintenance verifications requires `monitoring:read`, and delayed responses recheck live session or token validity before returning data. Resource identity writes (`POST` link, unlink, and report-merge) and maintenance-verification reruns or reviews require `monitoring:write`.
- **Operator overrides (`PUT`/`DELETE /api/resources/{id}/operator-state`):** API tokens require `monitoring:write`. Browser and proxy sessions also require administrator privileges or an explicit `approve` action grant to change the **Never auto-remediate** lock, **Lifecycle** state (`Retired`), or automatic remediation policy (refused with HTTP `403` otherwise), while non-remediation fields such as notes or maintenance windows remain editable when saved remediation fields are unchanged.
- **Agent context and event streams (`/api/agent/*`):** `GET /api/agent/capabilities` is an unauthenticated discovery manifest. `/api/agent/resource-context/{id}`, `/api/agent/resource-capabilities/{id}`, `/api/agent/fleet-context`, `/api/agent/changes`, `/api/agent/metric-history`, `/api/agent/patrol-control/status` (and its legacy `/api/agent/operations-loop/status` alias), and the `/api/agent/events` SSE stream require `monitoring:read`. On `/api/agent/resource-context/{id}`, `/api/agent/changes`, and `/api/agent/events`, callers without `ai:execute` (for API tokens) or `approve` action authority (for browser and proxy sessions) receive command-redacted projections (`commandRedacted: true`) with command text, raw `ActionResultV2` output, verification commands and notes, and free-form action error suffixes stripped.
- **On-host infrastructure update checks:** `POST /api/infra-updates/check` queues a Docker update scan on the target host (which can invoke a configured registry credential helper) and therefore requires both `monitoring:write` and `execute` action authority.

### Operator monitoring modes and restore controls

Per-resource operator state (`PUT`/`DELETE /api/resources/{id}/operator-state`) records whether a resource runs under **Normal monitoring**, **Alerts muted**, **Expected offline**, or **Retired** (`lifecycleState: "retired"`):

- **Proxmox Backup Server headers:** In **Proxmox → Backups → Backup servers**, a server whose monitoring is not normal shows an **Alerts muted**, **Expected offline**, or **Retired** badge. For **Alerts muted** and **Expected offline**, a direct **Resume monitoring** button restores `monitoringMode: "normal"` (`intentionallyOffline: false`) via `PUT /api/resources/{id}/operator-state` while keeping unrelated saved overrides (maintenance windows, criticality, notes, remediation lock, auto-remediation policy, and lifecycle state).
- **Alert policy preview:** In **Alerts → Thresholds → Alert intent & grace → Configure policies → Per-resource override and preview**, selecting a non-normal resource displays a **Resource monitoring mode:** banner (**Alerts muted**, **Expected offline**, or **Retired**) with a direct **Resume normal monitoring** button for **Alerts muted** and **Expected offline** that uses the same non-destructive `PUT` update.
- **Full override edits and retired resources:** Open the resource's detail drawer and switch to **Manage** to edit any override, restore **Active** lifecycle for a **Retired** resource (**Save overrides**), or delete all saved overrides (**Clear all overrides** via `DELETE`). See [Alerting](ALERTING.md) and [Proxmox Backup Server](PBS.md) for step-by-step recovery flows.

## Frontend Architecture

The frontend uses SolidJS reactive selectors to derive views from the unified store:

- `useResources()` — access the full unified resource list, plus derived views such as `infra()` (nodes, agents, docker-hosts), `workloads()` (VMs, containers, docker-containers), `byType()`, `filtered()` and `children()`

The hook hydrates from the WebSocket state when available and falls back to the REST API.

## See Also

- [Architecture](../ARCHITECTURE.md) — system architecture overview
- [Retired unified-navigation migration](MIGRATION_UNIFIED_NAV.md): historical context and platform-shaped equivalents for retired `/workloads`, `/storage`, and `/recovery` routes
- [API Reference](API.md) — full API documentation
- [TrueNAS Integration](TRUENAS.md) — TrueNAS-specific details
