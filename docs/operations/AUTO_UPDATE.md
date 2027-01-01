# Automatic updates on installed servers

Use the [Pulse Server Automatic Updates guide](../AUTO_UPDATE.md) for the
current server update, timer, manual-update and recovery procedures. Server
updates and Pulse Agent updates are separate jobs.

On Community systemd and Proxmox VE LXC installs (`systemd_timer`), saving
**Automatic Updates** (including Preview opt-in when the installed helper
declares `PULSE_AUTO_UPDATE_CHANNELS="stable rc"` and `autoUpdatePreviewConsent`
is saved) does not provision or start a missing systemd update timer. Timer
scheduling belongs to the installed deployment; check its existing service and
timer before changing automation.

On activated Pulse Pro systemd and Proxmox VE LXC installs (`in_app`),
unattended updates run inside Pulse itself during a deterministic overnight
local slot (`02:00`–`06:00`) once `autoUpdateProConsent` is saved, without
requiring a systemd update timer. Durable attempt state
(`pro-auto-update-state.json`) suppresses retries of a version that fails
verification or does not come up after the restart, and major-version upgrades
are refused. Setting `PULSE_DISABLE_AUTO_UPDATE` in the Pulse service environment
stops this updater and locks the setting (`env_disabled` / HTTP `409`
`env_locked`). On a Community server, switch **Automatic Updates** off before you
set it, because the timer follows the saved setting.

Source-built servers do not use unattended release updates, and
Docker/Kubernetes servers are updated through their existing deployment manager.
On Docker deployments, check **Settings → System → Updates**. A failed
`container-data-persistence` check blocks the plan. Confirm `PULSE_DATA_DIR` (default
`/data`) is on a mounted volume with persistent storage. A memory mount
such as `tmpfs` can disappear on stop. Keep the container running until you
have a verified copy. See [Docker data recovery](../AUTO_UPDATE.md#docker).

Do not rewrite `system.json` through a shared temporary file to change update
preferences: that can expose configuration and replace its ownership or
permissions. Use the current guide and preserve the existing deployment's
configuration, credentials and data.

A failed update does not prove that the old version is still running or that
automatic rollback restored all state. Check the running version and service
health before retrying or restoring, keep the original failure evidence and
recovery snapshots, and follow the guide's qualified rollback procedure.
Do not start an update service just to test a reported failure.
