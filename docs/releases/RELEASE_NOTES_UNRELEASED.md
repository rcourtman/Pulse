# Pulse upgrade notes

## Highlights

- Package update checks are optional. You choose which Linux machines report available updates. Checks never install packages.
- A VM no longer sends a memory alert only because Proxmox counts its cached memory as used.

## Breaking changes

Earlier Linux agents checked for pending APT updates automatically. **Upgrading the agent turns these checks off by default.** Other monitoring continues. A missing package count means the current count is unknown.

**Some Proxmox VMs stop sending memory alerts.** Without the QEMU guest agent or a Pulse agent, Pulse has only Proxmox's memory reading for a VM, and that reading can count cached memory as used. Pulse no longer alerts on it. Windows VMs keep their alerts if the QEMU guest agent has reported that they run Windows. An alert already open on such a reading closes by itself, usually about 15 minutes after the upgrade.

## Upgrade notes

Open **Alerts > Thresholds > Proxmox** to see which VMs send no memory alerts. To get alerts for them, set up the QEMU guest agent on a Linux VM or install a Pulse agent in it. To keep alerts on Proxmox's reading as before, turn on **Alert on Proxmox's reading** there.

Open **Settings > Infrastructure > Package update checks (APT)** to review each agent. To resume reporting, set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` in the agent's service environment on that machine and restart the agent. Set it to `false` and restart to stop checks.

The agent uses local package lists, sends results to Pulse and any configured observers, and does not install updates. Remote commands can stay off. See [the agent guide](../UNIFIED_AGENT.md) for systemd instructions and the data included in each report.
