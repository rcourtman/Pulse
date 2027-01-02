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
  usable `zpool` output, the agent falls back to mounted-dataset counters.
  Those are not necessarily whole-pool capacity. If `zpool` does not answer in
  time, the agent reports the pool's usage as unavailable instead.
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

## Find the guests that use a storage

Pulse links VMs and containers to the configured Proxmox storage that holds their
disks. On the [Map](MAP.md), select a storage pool and look for **Used by**. In
**Proxmox → Storage**, searching for a guest's name can also find its storage,
but each storage row carries at most three guest names.

For a VM, the link comes from the disks in its Proxmox configuration, so it does
not need a guest agent. CD-ROM and cloud-init drives and detached (unused) disks
do not count. Pulse rereads a running VM's configuration every few minutes, so a
disk you have just moved can show its old storage for a while.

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
| **Critical** | Pool `FAULTED`, `OFFLINE`, `REMOVED`, `UNAVAIL`, or `SUSPENDED`, pool data errors (files may be damaged), or an individual ZFS device in any non-healthy state other than `DEGRADED` (for example `FAULTED`, `OFFLINE`, `REMOVED`, or `UNAVAIL`). |

A disk problem raises one alert for the pool and one for the disk. The mirror or RAID group around the disk has no alert of its own unless it has errors itself or is in a worse state than `DEGRADED`.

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
  `ONLINE`. Check whether the row or a banner in **Proxmox → Storage** says the
  reading is old. See [Stale or failed storage readings](#stale-or-failed-storage-readings).

### Stale or failed storage readings

Pulse keeps the last reading and labels it:

| Banner | What it means | What to do |
| --- | --- | --- |
| **Some storage pool readings are stale.** | Readings stopped arriving. Affected pools show **Stale** or **Stale data**. | Check that the node is up and that Pulse can reach it. |
| **Some storage pool collections failed.** | The last attempt to read storage failed. Affected pools show **Poll failed**. | Expand the pool to read the error, then check the connection in **Settings → Infrastructure**. |

Capacity, usage and health are then from the last good poll. Each banner names up
to three sources: those Pulse has never read first, then the longest silence. A **Degraded**, **Faulted** or
**Offline** pool keeps that state, and an open alert stays visible. A stale pool
leaves the **Status: Healthy** filter and appears under **Status: Needs attention**
and **Status: Warning**. Its details say `Retained last-known storage values, not a
current reading.` The warnings clear by themselves when readings resume.

A pool can be current while one of its disks is not. The pool's details then list
those disks in a **Disk data** row under **Worth checking**. An old disk
temperature never counts as **Running Hot**. A failed availability check alone does
not make a disk stale.
Ages are measured against the Pulse server's clock, so a wrong clock on your
computer does not change them. Releases up to v6.10.0 used the browser's clock.

Keep established native ZFS health checks meanwhile. Do not scrub, export/import,
clear errors or replace a device just to investigate a display.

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
