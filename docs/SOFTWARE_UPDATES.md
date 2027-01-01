# Software updates

The **Software updates** page shows which of your machines have package updates
waiting and which containers have a newer image. You can install package updates
from it, one machine at a time.

> **This page is in Preview.** It appears only in alpha and beta builds, starting
> with `v6.12.0-beta.1`. Release candidates and stable releases don't show it.
> See [update channels](RELEASE_PROCESS.md#choose-your-update-channel).

Open **Summary** and select **Updates**, which says how many are waiting. Or open
`/software-updates` in your browser. The **Updates** tab on the **Proxmox**, **Docker**
and **Machines** pages shows the same checks for the systems on that page only.

## What the page shows

The first sentence sums things up: how many machines and containers have updates,
how many have security fixes, how many need a restart and how many couldn't be
checked. Below it you can search by system, package or image, and select a count
to filter the list.

**Progress** appears when there is an update to follow. It lists updates that are
running, waiting for a [Patrol schedule](AI.md#let-patrol-install-updates), failed
or finished in the last 7 days. Open a row to see the details.

| Section | What is in it |
| --- | --- |
| **Package updates** | Machines with packages waiting |
| **Image updates** | Containers whose image tag now points to a different image |
| **Couldn't check** | No current answer. Each row says why |
| **No updates reported** | The last check was recent enough to trust and found nothing |
| **Not set up**, **APT checks off**, **No image check** | Nothing is reported yet, or checks are off |
| **Package checks unsupported** | Systems where APT is missing or blocked, such as Fedora, Alpine, Windows, TrueNAS and Unraid |
| **Local images**, **Pinned images** | Images that can't be compared with a registry, or that you fixed to one digest |

Expand a row to see package names with their installed and available versions,
when the check ran and when APT last refreshed its lists. Pulse receives names
and versions for up to 200 packages per machine. The count still includes the rest.

There are three sources, and a row says which one it uses:

- **APT:** the Pulse agent asks APT what it would upgrade. This works on Debian,
  Ubuntu and other systems that use APT.
- **Proxmox:** Pulse asks the Proxmox API about each node. This needs no agent,
  but Pulse's Proxmox account needs
  [access to node updates](TROUBLESHOOTING.md#proxmox-pending-update-access).
  Proxmox also counts updates that need a new package, so its number can be
  higher than the agent's.
- **Image registry:** the agent on a Docker or Podman host compares each image
  with its registry.

## Turn on package checks

Package checks are off until you allow them on each machine. Pulse can't turn
them on for you.

1. Install the [Pulse agent](UNIFIED_AGENT.md) on the machine. For a VM, install
   it inside the VM. For LXC containers, see [below](#lxc-containers-on-a-proxmox-node).
2. On the **Software updates** page, select **Setup guide**. You can also open
   **Settings → Infrastructure → Package update checks (APT)**.
3. Open **How to turn checks on**, copy the command and run it as root on that
   machine. It saves your choice and restarts the agent.
4. Wait a few minutes for the first report, then expand the machine's row.

To stop, run the command under **How to turn checks off**. For machines without
systemd, see [local permission for APT checks](UNIFIED_AGENT.md).

The agent then checks about every 30 minutes, against the package lists
already on the machine. A check never refreshes them, so set up
`unattended-upgrades` or a regular `apt-get update`.

## What each choice allows

Two separate choices on each machine decide what Pulse can do there.

| Package checks | Remote commands | What Pulse can do |
| --- | --- | --- |
| Off | Off or on | No package count from the agent, and no package installs |
| On | Off | Show what is waiting |
| On | On | Also refresh the lists and install updates, when someone confirms it or a [Patrol schedule](AI.md#let-patrol-install-updates) you set covers it |

Remote commands allow much more than updates. Read
[Agent Security](AGENT_SECURITY.md#package-updates-on-a-command-enabled-collector)
before you turn them on. If they are off, the expanded row offers
**Turn on remote commands…** to people who may change settings. It gives you a
command to run on that machine.

To install updates, the agent must also run as root as the `pulse-agent` systemd
service. If something is missing, the row says what.

### LXC containers on a Proxmox node

With both choices on for the agent on a Proxmox node, it also checks the running
Debian, Devuan and Ubuntu LXC containers on that node, and can update them from
outside. You don't need an agent in each container, but you can't leave out
single containers. With remote commands off, the agent checks only the node. The
agent's systemd service must be named exactly `pulse-agent.service`.

If a container also has an agent of its own, one row shows both reports: **Agent**
and **Proxmox node check**. The container counts as one machine.

## Container images

For Docker and Podman, the agent on the host looks up each image tag about every
six hours. This doesn't need package checks or remote commands. The host must be able
to reach the registry. There are no image checks if the agent can only send a
container summary or has `PULSE_DISABLE_DOCKER_UPDATE_CHECKS=true` set. The agent
also doesn't check Pulse's own image.

A changed image can contain the same software version. This page only lists image
changes. To update a container, see
[Docker / Podman updates](DOCKER.md#-docker--podman-updates).

## Install updates by hand

You need permission to approve and run actions. This doesn't need Pulse Pro.

1. Expand the machine and read the package list. The next step doesn't repeat it.
2. Select **Install updates…**. Pulse asks the agent whether it can start, then
   shows a review. For a Proxmox VM or LXC container, the review can say how old
   the last backup is.
3. Select **Install updates**. The review expires after five minutes. If it does,
   select **Refresh plan**.

The agent then refreshes the package lists and compares what is waiting with what
the machine last reported. If anything changed, it installs nothing and asks you
to review the new list. This is common when the lists were old. Wait for the row
to update, then start again.

When nothing seems to be waiting, the button is **Check now…** instead. It
refreshes the lists and says how many updates it found. It installs nothing.

Once an install has begun, let it finish. Closing the page or losing the
connection doesn't stop it. Stopping the `pulse-agent` service on the machine
does, and can leave packages half installed.

If Patrol looks after the machine's updates, the expanded row says so. Read its
reason before you install something it is holding back.

## Results and history

After an install, the agent asks APT again and checks that no package was left
unfinished. **Updates installed** means the packages are in place. It doesn't
mean that your services still work, so check those yourself.

If the machine needs a restart, the row shows **Restart required**. Pulse doesn't
restart it. For an LXC container checked from its Proxmox node, Pulse ignores
requests that come only from kernel or microcode packages, because the container
uses the node's kernel.

Every install and every **Check now** is kept for 90 days in **Alerts → Actions**.
Finished ones are under **History**. When something fails, APT's own message stays
in the Pulse agent's log on the machine.

## Security updates

An update is marked **Security** when APT gets it from a security archive, such
as Debian's or Ubuntu's. Machines with security updates come first in the list,
and **Security updates** above the list shows only those.

The mark covers packages Pulse received a name for, so on a machine with more
than 200 updates the security count can be too low. The Proxmox count and
container images carry no security mark. You can't install only the security
updates from here. An install covers everything listed for that machine.

To be warned, open **Alerts → Thresholds** and find **Package updates**. Tick
**Any security update**, or choose how many updates on one machine should trigger
a warning, then save. Both are off by default. Like the page, this is in Preview.

## What Pulse won't do

- **Install anything during a check.** Checks only read.
- **Remove packages or do a full upgrade.** Updates that need a new package, as
  new kernels often do, are held back. So are pinned packages and updates that
  Ubuntu is still rolling out. The expanded row says how many. Install those on the
  machine.
- **Update a machine that runs Proxmox itself.** This includes Proxmox Backup
  Server and Mail Gateway. They need a full upgrade. Use **Updates** in Proxmox.
- **Replace your configuration files.** If you changed a file that an update also
  changes, your version stays.
- **Restart the machine.** Services can still restart. Where `needrestart` is
  installed, it may restart the ones that use updated libraries.
- **Undo an install.** There is no rollback. Make a backup or snapshot first.
- **Update several machines at once from this page.** Use a
  [Patrol schedule](AI.md#let-patrol-install-updates) for that, which needs Pulse Pro.

## When a count is unknown

An unknown count is not zero. The row says what to do, or asks you to open it for
details.

| The row says | What to do |
| --- | --- |
| **APT checks are off on this machine** | [Turn them on](#turn-on-package-checks) if you want a count |
| **No package report from an agent** | Install the agent there, or check that it monitors the host and that checks are on |
| **Waiting for a package report** | Wait a few minutes after the agent starts |
| **APT list refresh over 2 days ago**, **Package lists are missing or over a month old** or **No local package lists found** | Run `apt-get update` on the machine, or use **Check now…** if the row offers it. Set up a regular refresh |
| **APT list refresh unknown** or **Package lists found, refresh time unknown** | Do the same. Also check that the agent runs an alpha or beta version, like Pulse |
| **Last check was over a day ago** | Check that the machine is on and its agent is running |
| **Package manager needs repair** | Follow [When an install fails](#when-an-install-fails) |
| **The node’s agent can’t check its containers** | Rename the agent's systemd service on the Proxmox node to `pulse-agent.service` |
| **Package check timed out** | The agent tries again by itself. If it keeps happening, check the machine's load |
| **Package check failed** | Read the agent's log. For a container without its own agent, that is the agent on its Proxmox node |
| **APT can’t write to /tmp**, **APT temporary folder is read-only** or **No space for APT temporary files** | Check permissions and free space in `/tmp` |
| **Proxmox update access unavailable** | Give Pulse [access to node updates](TROUBLESHOOTING.md#proxmox-pending-update-access), or leave it. That right is broader than monitoring |
| **Agent stopped reporting** or **System offline** | Bring the machine or its agent back online |
| **Image check failed** | Check that the container host can reach the registry. A private image needs [registry access](DOCKER.md#private-registries) |

If old lists still show updates, the count is shown with **There may be more**.

## When an install fails

Read **What to do next** in the result. You can open it again under
**Alerts → Actions → History**.

| What happened | What to do |
| --- | --- |
| The waiting updates changed | Nothing was installed. Review the new list and start again |
| Another package manager is running | Often the machine's own daily update. Wait a few minutes, then try again |
| APT couldn't refresh its lists | Follow the cause in the result, such as DNS, the network, a package source, its signing key or a full disk. Without one, check that the machine can reach its package repositories |
| APT stopped before it installed anything | Read the agent's log. A failed download or a full disk is a common cause |
| **Package manager needs repair**, or an earlier change was left unfinished | Make sure no install is running. Then run the commands below as root |
| It failed partway, or **Recovery required** is **Yes** | Don't try again yet. Look at the machine and repair it first |
| **Waiting for the agent receipt** | The install may still be running. Don't start another. Pulse keeps checking while the review is open |

To finish an interrupted install, run this on the machine:

```bash
dpkg --configure -a
apt-get -f install
```

Read what `apt-get` plans to do before you confirm, because it can remove
packages. The agent looks again within minutes, and the row clears once nothing
is left unfinished.

To read the agent's log, run `journalctl -u pulse-agent.service`. Before you share
it, read [Collect agent logs safely](UNIFIED_AGENT.md#collect-agent-logs-safely).
