# 💾 ZFS Pool Monitoring

Pulse adds ZFS pool health to **configured Proxmox storage** on your nodes.
The Proxmox → Storage list is not an inventory of every local ZFS pool.

> **TrueNAS users:** TrueNAS ZFS pool monitoring is handled separately via the TrueNAS integration. See [TrueNAS SCALE and CORE](TRUENAS.md) for setup, pool health, and disk details. This page covers Proxmox-native ZFS pools.

## 🚀 Features

*   **Auto-Detection**: Matches configured storage to its backing ZFS pool, including directory storage on a ZFS dataset.
*   **Health Status**: Tracks `ONLINE`, `DEGRADED`, and `FAULTED` states.
*   **Error Tracking**: Monitors read, write, and checksum errors.
*   **Dataset Inventory**: With a Unified Agent on the node, expanded pool details list ZFS filesystems and zvols with used, available, referenced, and mountpoint information.
*   **Alerts**: Notifies you of degraded pools or failing devices.

## Unregistered and data-only pools

Pulse reads `/nodes/{node}/disks/zfs` and the pool-detail endpoint to enrich
Proxmox storage rows. A pool that is not configured in `/etc/pve/storage.cfg`
does not get its own row, even if it is `ONLINE` in the ZFS API, its physical
disks are visible, and the API account has the required permissions. A pool
used only through datasets and LXC bind mounts can therefore be absent from
Proxmox → Storage without a collection error.

Do not register a pool as Proxmox storage or change its datasets solely to make
it appear in Pulse. For a pool you intentionally keep unregistered:

* A **Unified Agent on the Proxmox host**, with a locally mounted ZFS dataset
  and access to `zpool`, can report capacity and usage in the node's
  **Overview** tab: expand **Details** and check the **Storage** section, which
  lists each mount point once the agent reports two or more. Without
  usable `zpool` output, the agent falls back to mounted-dataset counters;
  those are not necessarily whole-pool capacity.
* That capacity view and physical-disk SMART data do **not** provide
  `DEGRADED`/`FAULTED` pool-health alerts for an unregistered pool with no
  matching Proxmox storage row. Keep a separate ZFS health check for it.
* On the Proxmox host, these read-only commands show pool capacity, health and
  device errors. Replace `tank` with your pool name:

  ```bash
  zpool list -o name,size,alloc,free,health tank
  zpool status tank
  ```

`zpool list` reports raw pool capacity; it can differ from the agent's usable
capacity estimate on RAIDZ. These commands do not change the pool or register
it as Proxmox storage.

## ⚙ Requirements

Pool health and device status come from the Proxmox API and need `Sys.Audit`
on the affected node's disk scope. Use the **user, realm and token ID actually
configured for that Pulse connection**, not an example account. With privilege
separation enabled, effective access is the **intersection of user and token
permissions**; a working administrator session or a user-only permission
listing does not test Pulse's token.

If an existing API denial identifies missing access, have the Proxmox
administrator inspect both scoped ACLs and inherited permissions. Follow
[Check permissions](TROUBLESHOOTING.md#check-permissions-proxmox) for a necessary
access repair in a maintenance window. Do not grant a role across all nodes,
disable privilege separation, substitute an administrator token or rerun setup
just to diagnose absent ZFS data. A missing unregistered-pool row is not a
permission failure.

Dataset inventory additionally requires a Unified Agent on the Proxmox node
with read access to the local `zfs` command. If the command is unavailable,
Pulse falls back to the mounted ZFS datasets visible to the agent. Agent
capacity or dataset readings do not prove the API token can read pool health.

## 🔧 Configuration

ZFS monitoring is **enabled by default**. To disable it:

```bash
# Add to /etc/pulse/.env (systemd/LXC) or /data/.env (Docker/Kubernetes)
PULSE_DISABLE_ZFS_MONITORING=true
```

## 🚨 Alerts

| Severity | Condition |
| :--- | :--- |
| **Warning** | Pool `DEGRADED`, pool read/write/checksum errors, individual ZFS device `DEGRADED`, or individual device read/write/checksum errors. |
| **Critical** | Pool `FAULTED`, `OFFLINE`, `REMOVED`, `UNAVAIL`, or `SUSPENDED`, or an individual ZFS device in any non-healthy state other than `DEGRADED` (for example `FAULTED`, `OFFLINE`, `REMOVED`, or `UNAVAIL`). |

## 🔍 Troubleshooting

Start with the same **Proxmox installation, node, configured storage and
backing pool** in Pulse and Proxmox. Repeated storage or pool names on different
nodes are not one identity. Use the existing configuration and observations;
do not register a pool, rename storage or recreate a connection to make them
match.

- **No storage row:** check whether the pool backs configured Proxmox storage,
  using the existing **Datacenter → Storage** configuration and the affected
  node's storage view. An intentionally unregistered pool has no separate row;
  use [the capacity and separate health paths above](#unregistered-and-data-only-pools).
  A pool's existence alone does not establish that Pulse should list it.
- **Storage row present, pool health absent:** capacity/usage is a separate
  reading. Inspect the original collection error and time, if available.
  Only an actual access denial supports the [scoped permissions check above](#-requirements);
  a green connection badge or an administrator's successful native view does
  not establish that Pulse's token read the pool.
- **Pool health disagrees:** compare the same pool's native health and device
  errors with Pulse's reading and last successful collection time. A retained
  value is not proof of a fresh read; missing health is **unknown**, not
  `ONLINE`. When Proxmox polling goes stale, **Storage → Pools** shows a
  filter-aware warning banner above the table (**Some storage pool readings are
  stale.** `Capacity, usage, and health for affected pools show the last
  successful poll, not current conditions.`), hiding automatically when filters
  narrow to current-only pools or live reporting recovers. When storage
  collection fails explicitly (`error`, `failed`, or `unauthorized`), **Storage
  → Pools** shows a separate filter-aware warning banner (**Some storage pool
  collections failed.** `Capacity, usage, and health for affected pools show
  the last successful poll because Pulse could not refresh storage data.`),
  keeping collection-failure precedence across merged records and Ceph pool
  consolidation so a stale source cannot hide a collection failure. Both
  banners can appear together when different visible pools are affected, each
  with its own live-ticking detail line naming up to three affected storage
  sources longest silence first (ranking sources that have never delivered a
  reading since startup first, naming shared cluster pools by pool name instead
  of `Shared`), showing each source's last reading age, and counting any
  additional stale sources, and each clears independently when filtered out or
  when live updates recover. Clear
  ZFS storage pool rows switch to amber **Stale** (leaving **Status: Healthy**
  and joining **Status: Needs attention** and **Status: Warning**) with a
  compact live-ticking silence age (`Stale · <age>`), while
  **Degraded**, **Faulted**, **Offline**, and open alert headlines stay visible
  with an inline amber **Stale data** cue (`Stale data · <age>` when an age is
  known) and retained usage bars. For an explicit collection failure, the
  affected row instead shows **Poll failed** with the last reading age when
  known, without hiding the pool state or an open alert. The expanded row keeps
  the poll error when one was reported. Pool silence ages use validated provider
  timestamps (rejecting pre-2000 zero timestamps and honouring backend
  `telemetry_stale` age when no timestamp is present), while healthy pool rows
  stay unsubscribed from the clock. Storage pool and member-disk silence ages,
  refresh notices (`Last successful refresh ...`), and stale-source banner ages
  anchor to live Pulse server wall time (synced from same-origin non-cached HTTP
  `Date` headers and live WebSocket `pong` timestamps, never snapshot
  `lastUpdate` timestamps, with a 2.5 s engage / 1.5 s release deadband so
  synced browsers stay at 0 ms offset), so workstation clock skew (such as a
  missed daylight saving change) cannot distort storage staleness ages or hide
  genuine stalls. Published releases through v6.10.0 do not yet include this
  server-clock anchoring. Expanding the
  pool drawer lists the stale **State** reason under **Worth checking** (with
  its refresh age ticking live) and
  defers inline Capacity History as a last-known value
  (`Retained last-known storage values, not a current reading.`) until live
  reporting recovers. When a linked physical disk's host agent or Proxmox source
  goes stale, pool member details keep its retained temperature muted as a
  last-known reading without triggering live **Running Hot**, and clear the
  stale cue automatically once live reporting resumes. While the pool itself is
  still current, its drawer also names those disks in one **Disk data** row
  under **Worth checking** (for example
  `2 of 3 disks (/dev/sda, /dev/sdb): Retained last-known disk readings. Last successful refresh 25 mins ago.`,
  with the refresh age ticking live while the drawer is open),
  and hovering a stale member disk adds the same **Stale data:** reason. When a
  linked physical disk instead reports an explicit collection failure, both the
  **Disk data** row under **Worth checking** (falling back to
  `Poll failed. Retained last-known disk readings.` when all affected disks
  failed with differing details) and hovering that member disk lead with
  **Poll failed.** instead of **Stale data:**. A
  stale pool leaves that row out, because its **State** reason already covers
  every disk. The same stale
  qualification applies when backend health reports stale disk telemetry, while
  an availability-only probe stall does not mark a linked physical disk stale as
  long as its primary agent or Proxmox telemetry source remains online. Keep
  established native
  ZFS health checks meanwhile. Do not scrub, export/import, clear errors or
  replace a device just to investigate a display.

If server logs are needed, use the
[bounded Pulse log reader](TROUBLESHOOTING.md#inspect-notification-logs) for your
actual deployment and original time window. For a Pulse LXC, read inside that
container, not the Proxmox host; for Docker, use the container reader. Do not
pipe a journal read into `grep zfs`: a matching partial line can mask a failed
read, and an empty search does not prove collection succeeded. Do not restart
Pulse, enable Debug or run diagnostics merely to collect evidence.

For a report, retain the failing surface (row, capacity, pool health or dataset
inventory), time, collection path (API or agent), and relevant redacted error.
Use consistent aliases for private installation, node, storage, pool and device
names. Keep token secrets, full permission listings, raw logs and screenshots
with private paths or serial numbers out of the public thread. A working
capacity view does not resolve a pool-health failure.
