# Pulse v6.11.1 Release Notes

`v6.11.1` is a stable patch release. It is `v6.11.0` with two sign-in fixes and nothing else. We recommend it for everyone on `v6.11.0`.

This patch went straight to stable without a release candidate, as an exception approved by the release owner on 26 December 2026. We don't know of anyone being harmed by these problems. We published early because the fixes are already public in Pulse's source code. The release has passed Pulse's automated checks but has not had the usual 24-hour preview.

## Security

- **Browser remote access needs a Pulse sign-in.** If you open Pulse in a browser through Cloud Companion, Pulse now always asks that browser to sign in. If you have never set up a sign-in, set one up before you update (#7531).
- **A sign-in set through Docker, Helm or systemd stays in force when Pulse reloads its settings.** To remove one, take it out of the place that sets it, and out of Pulse's `.env` if it is there too. Then recreate the container or restart the service (#7531).

## Before you upgrade

- If you can't update yet and use browser remote access without a Pulse sign-in, set one up or turn remote access off.
- If you can't update yet and set your sign-in through Docker, Helm or systemd, restart Pulse after any change to its `.env` file.
- Phone pairings, agents and API tokens keep working as they did in `v6.11.0`.
- Pulse Mobile remains compatible. This patch does not require a companion mobile release.
- Windows Unified Agent binaries are Authenticode-signed through SignPath Foundation. Published checksums and detached signatures are available too.
- The rollback target is stable `v6.11.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.11.0` to return to it. For Docker Compose, pin `rcourtman/pulse:6.11.0` and recreate the container. Going back brings back both sign-in problems.
