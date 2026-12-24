# Pulse upgrade notes

## Highlights

- **New in Preview: Software updates.** See pending package updates and container image changes in one place. Package update checks are optional: you turn them on or off for each Linux machine with one command. Checks never install packages.
- A VM no longer sends a memory alert only because Proxmox counts its cached memory as used.

## Breaking changes

Earlier Linux agents checked for pending APT updates automatically. **Upgrading the agent turns these checks off by default.** Other monitoring continues. A missing package count means the current count is unknown.

**Some Proxmox VMs stop sending memory alerts.** Without the QEMU guest agent or a Pulse agent, Pulse has only Proxmox's memory reading for a VM, and that reading can count cached memory as used. Pulse no longer alerts on it. Windows VMs keep their alerts if the QEMU guest agent has reported that they run Windows. An alert already open on such a reading closes by itself, usually about 15 minutes after the upgrade.

## Upgrade notes

Open **Alerts > Thresholds > Proxmox** to see which VMs send no memory alerts. To get alerts for them, set up the QEMU guest agent on a Linux VM or install a Pulse agent in it. To keep alerts on Proxmox's reading as before, turn on **Alert on Proxmox's reading** there.

Open **Settings > Infrastructure > Package update checks (APT)** to review each agent. To turn checks on or off for a machine, copy the command shown there and run it on that machine. To make the change by hand, set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` or `PULSE_ENABLE_APT_UPDATE_CHECKS=false` in the agent's service environment and restart the agent.

The agent uses local package lists, sends results to Pulse and any configured observers, and does not install updates. Remote commands can stay off. See [the agent guide](../UNIFIED_AGENT.md) for systemd instructions and the data included in each report.

### What moved in v6.12.0

- **Actions is now inside Alerts.** Open **Alerts → Actions** to review approvals and past results. The Alerts tab counts waiting approvals in blue. Existing `/actions` links still work.
- **The Availability tab appears once you have a check.** Without one, the tab is hidden. Add your first check in **Settings → Availability checks**.
- **Patrol's everyday checks start by themselves if you use AI.** They use no AI, change nothing and send no notifications. They stay off if you had turned Patrol off. Turn them on or off with **Everyday checks** in **Settings → Pulse Intelligence → Patrol**.
- **CPU and critical temperature alerts wait five minutes.** Short bursts no longer open an alert. A delay you set yourself still applies.
