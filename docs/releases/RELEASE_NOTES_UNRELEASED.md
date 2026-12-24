# Pulse upgrade notes

## Highlights

- Package update checks are optional. You choose which Linux machines report available updates. Checks never install packages.

## Breaking changes

Earlier Linux agents checked for pending APT updates automatically. **Upgrading the agent turns these checks off by default.** Other monitoring continues. A missing package count means the current count is unknown.

## Readings and alerts that may change

These come from corrected readings in v6.12.0. They do not mean something has gone wrong with your containers.

- **Docker memory may read higher, and new memory alerts may appear.** On hosts that use cgroup v1, which includes older Linux versions and some NAS systems, Pulse left out shared memory. A container at 89% of its limit could read 1%. The new reading is the correct one, so a new alert means the container really is close to its limit. Raise the limit, or change the threshold in **Alerts → Thresholds**. This starts once the agent on that host has updated.
- **Restart loop alerts may appear for containers that never raised one.** Pulse missed a loop that began after someone restarted the container by hand.
- **Port checks show faster response times.** Earlier times included about 250 ms of Pulse's own waiting, so the history steps down at the update.
- **Container state alerts are worded differently.** For example, "exited with code 137" replaces "is Exited (137) 4 minutes ago". Update any filter or automation that matches the old text.

## Upgrade notes

Open **Settings > Infrastructure > Package update checks (APT)** to review each agent. To resume reporting, set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` in the agent's service environment on that machine and restart the agent. Set it to `false` and restart to stop checks.

The agent uses local package lists, sends results to Pulse and any configured observers, and does not install updates. Remote commands can stay off. See [the agent guide](../UNIFIED_AGENT.md) for systemd instructions and the data included in each report.
