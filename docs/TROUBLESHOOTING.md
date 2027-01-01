# 🔧 Troubleshooting Guide

## Choose the affected workflow

Start with the symptom below, using observations you already have. A restart,
reinstall or new diagnostic run is not a prerequisite for getting help.

**If a guest is unresponsive, a backup is in freeze/thaw, or an earlier guest
request's state is uncertain, read [Backup safety](VM_DISK_MONITORING.md#backup-safety)
first.** Do not run Diagnostics, force guest-agent probes or repeat a backup to
fill a report. A successful backup task or responsive console alone does not
establish safe recovery.

If you have an error message, look it up under
[Find your error message](#find-your-error-message).

- **Not sure which version is affected:** distinguish the
  [running server, reported agent and update target](TROUBLESHOOTING.md#find-the-running-server-and-agent-versions).
  A helper's selected release or an agent's target is not its running version.
- **Dashboard is stuck on “Connecting to Pulse” or stops updating:** distinguish
  [server liveness from dashboard delivery](#health-is-green-but-the-dashboard-is-stalled).
  Green health is not proof that current readings reached your browser.
- **Cannot sign in:** [local password](TROUBLESHOOTING.md#i-forgot-my-password),
  [OIDC `invalid_client` after saving](OIDC.md#invalid_client-after-saving-an-oidc-provider)
  or [other login errors](TROUBLESHOOTING.md#cannot-login--401-unauthorized).
  Keep your admin session open. Do not delete configuration or repeat setup.
- **Signed in, but saved infrastructure settings are unavailable:** use
  [saved-settings access recovery](#signed-in-but-saved-infrastructure-settings-are-unavailable).
  An unreadable connection is not evidence that it was removed; keep its saved
  credentials, TLS trust and collection scope.
- **A connection edit or removal says “Configuration saved but failed to apply changes”:**
  distinguish the [saved change from live monitoring](#infrastructure-changes-were-saved-but-not-applied).
  An error does not mean the removal was undone.
- **Server installation finished but Pulse is unavailable:** distinguish
  [container state, Pulse service state and web access](INSTALL.md#installation-did-not-reach-a-usable-server).
  Preserve the existing installation; a success banner is not readiness.
- **Update failed or its result is uncertain:** start with
  [Pulse server update checks](AUTO_UPDATE.md#update-failed). An update of a
  monitored container is a different job; use
  [Docker workload update checks](DOCKER.md#check-a-failed-or-pending-workload-update).
  Preserve the current state and rollback evidence; do not repeat the attempt.
- **Agent host is missing or reporting is rejected:** check the existing
  [agent authentication and reporting evidence](UNIFIED_AGENT.md#agent-lookup-returns-http-401-or-403)
  before replacing a token or reinstalling. Installer success is not an accepted
  report.
- **Agent stays on an older version, fails to update, or splits identity:** use
  [agent fleet update and identity checks](#agent-fleet-update-or-identity-issue)
  and **Agent Doctor** before reinstalling or revoking credentials. A current
  Pulse server does not prove every agent updated.
- **Proxmox or PBS rejects an HTTP → HTTPS redirect:** use the
  [direct HTTPS recovery](#proxmox-or-pbs-rejects-an-http-to-https-redirect)
  on the existing connection, without replacing credentials or weakening trust.
- **Proxmox or PBS reports a certificate error:** distinguish
  [certificate trust, renewal and saved-pin conflicts](TROUBLESHOOTING.md#proxmox-or-pbs-certificate-validation-failed).
  Keep verification enabled; a new certificate or a working browser is not
  permission to replace saved trust.
- **Copied agent install or removal command failed:** distinguish its
  [preparation, private prompt and lifecycle action](UNIFIED_AGENT.md#copied-agent-command-fails-before-installation).
  A stopped new command does not diagnose the existing agent. Keep state and
  credentials; do not repeat removal or installation to obtain an error.
- **Guest readings are missing or disagree:** distinguish
  [current, retained and unavailable disks](VM_DISK_MONITORING.md#current-retained-and-unavailable-disk-readings)
  from [guest memory pressure](TROUBLESHOOTING.md#guest-memory-is-high-but-available-memory-is-plentiful).
  Unknown is not zero, and a working Pulse Agent view does not prove API recovery.
  If only one disk is absent, use [missing-filesystem checks](VM_DISK_MONITORING.md#one-filesystem-is-missing-but-other-disks-have-readings);
  a container-data directory can hold a real disk, independently of backup selection.
- **Backups are visible but protection looks stale:** inspect the workload's
  [recorded assessment times](RECOVERY.md#protection-assessment-times) beside
  its backup and task evidence. A recent evaluation is not a fresh backup or
  proof of fresh collection; do not run another backup to reconcile a badge.
- **Proxmox data belongs to the wrong host, or healthy jobs look Pending:** use
  [cross-installation identity checks](TROUBLESHOOTING.md#monitoring-is-mixed-between-proxmox-installations)
  or [replication status checks](TROUBLESHOOTING.md#replication-jobs-are-pending-stale-or-missing).
  Do not rename, remove or re-enrol resources to create evidence.
- **TrueNAS readings are stale or absent:** use
  [TrueNAS data checks](TRUENAS.md#stale-truenas-data), keeping the platform API
  and Pulse Agent paths separate. If only some readings return, distinguish
  [host totals from individual disk activity](TRUENAS.md#host-totals-and-individual-disk-activity)
  and [memory usage from ARC cache](TRUENAS.md#memory-usage-and-arc-cache).
- **PBS is Active but missing from monitoring:** distinguish the
  [server, backup inventory and History](PBS.md#pbs-is-active-but-missing-from-monitoring).
  An Active API connection does not establish a visible PBS resource; installing
  an agent does not prove API recovery.
- **RAID is reported degraded despite a spare:** compare
  [required members, active members and spares](TROUBLESHOOTING.md#raid-array-is-degraded-with-a-spare).
  A spare-inclusive total is not the required member count; do not change the
  array just to clear a Pulse alert.
- **Unraid reports missing disks in empty slots:** distinguish
  [unassigned slots, missing members and parity counts](TROUBLESHOOTING.md#unraid-reports-missing-disks-in-empty-slots).
  Unraid parity is not Linux MD RAID; do not rebuild or change disk assignments
  just to make Pulse's count agree.
- **Pulse stopped and may have run out of memory:** start with the
  [checks after a suspected memory stop](#after-a-memory-cgroup-kill).
  A high memory chart is not proof of a kill. If the dashboard opens again,
  check for new History points before assuming that collection resumed.
- **Pulse itself uses more memory, CPU or disk writes:** use
  [memory baseline and growth checks](TROUBLESHOOTING.md#memory-use-keeps-growing)
  or [CPU and write-rate checks](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth).
  Guest usage and database size are different measurements.
- **Usage fell but an alert remains open:** compare the
  [evaluated reading, clear level and recovery progress](#usage-alert-stays-open-after-the-reading-falls).
  A previous breach, an active incident and a retained notification are different evidence.
- **Notification Test works but alerts do not arrive:** follow
  [ordinary delivery checks](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).
  Do not trigger an alert or replay the queue just to complete a report.
- **Private information was posted:** follow
  [disclosure containment](TROUBLESHOOTING.md#if-you-already-posted-private-information).
  Deleting the public copy does not revoke a credential.

If none fits, use [Getting Help](TROUBLESHOOTING.md#-getting-help).
Review evidence locally before sharing it; unknown or unavailable details are
valid, and a full configuration, journal or network export is not required.

## Find your error message

Look for the words on your screen or in the log. Each row says what they mean
and where to go next. If only part of the text matches, compare the wording:
`401` and `403`, for example, need different fixes.

### Signing in and first setup

| Message | What it means and what to do |
| --- | --- |
| `Invalid username or password` | The name or password is wrong, or an environment variable supplies a different one. See [login checks](#invalid-username-or-password-after-setup) or [I forgot my password](#i-forgot-my-password). |
| `Account locked` or `Account is now locked for 15 minutes` | Five failed attempts lock that username or address for 15 minutes. Wait. Clearing cookies does not help. See [Cannot login](#cannot-login--401-unauthorized). |
| `Too many requests` or `Rate limit exceeded` | Requests came too fast. It does not mean the password is wrong. Wait a minute, and stop any script or browser tab that keeps retrying. |
| `Pulse did not send a usable reply` (`Failed to connect to server` in `v6.11.0` and earlier) | The login page loaded, but then Pulse stopped answering, or a proxy answered in its place. Check that Pulse is running: see [Connection refused](#connection-refused). |
| `Invalid bootstrap token` or `requires the bootstrap token` | First-time setup needs the one-time token from the server. See [bootstrap token errors](#a-fresh-installs-bootstrap-token-was-missed). |
| `CSRF origin validation failed` | Pulse blocked a change because it seemed to come from another address. Behind a proxy, the public address is probably not passed on. See [reverse proxy checks](REVERSE_PROXY.md#other-issues). |
| OIDC or SAML error after returning from your provider | Look up the code in the [single sign-on error list](OIDC.md#-troubleshooting). |

### Opening Pulse and live updates

| Message | What it means and what to do |
| --- | --- |
| `ERR_CONNECTION_REFUSED` in the browser | Nothing is listening at that address and port. See [Connection refused](#connection-refused). |
| `Could not check your session` | Pulse or the proxy did not give a usable answer while the page loaded. Your saved sign-in is not cleared. Check that Pulse is running, then choose **Retry connection**. |
| `502 Bad Gateway` | Your proxy cannot reach Pulse. Check the proxy's target address and port. See [reverse proxy checks](REVERSE_PROXY.md#other-issues). |
| `Pulse did not answer its health check` or `Pulse is not answering` | The server is stopped, still starting or unreachable from this browser. |
| `Live updates are disconnected` | The server answers, but the live connection does not. Behind a proxy, see [live updates do not work behind a proxy](#live-updates-do-not-work-behind-a-proxy). |
| `Live updates have stalled` or **Updates stalled** | The server cannot finish preparing dashboard data. Proxy settings do not cause this. See [dashboard delivery checks](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled). |
| **Stale**, **Collection error** or **Poll failed** beside a reading | Pulse is showing the last known value. See [what the status words mean](FAQ.md#no-data-showing). |
| `encryption key not found but encrypted data exists` | Pulse stops at startup because its key file is missing. Do not delete anything. See [encryption key not found](#encryption-key-not-found). |
| `Failed to decrypt nodes config` or `Starting with empty config` in the log | Pulse started, but could not read its saved Proxmox, PBS and Mail Gateway connections. Do not add them again yet. See [connections are gone after a key change](#connections-are-gone-after-a-key-change). |

### Connecting to Proxmox, PBS and other platforms

| Message | What it means and what to do |
| --- | --- |
| `Connection refused` | The address answered, but nothing listens on that port. Check the port: 8006 for Proxmox VE and Mail Gateway, 8007 for PBS. See [Connection refused](#connection-refused). |
| `Host not found`, `Hostname could not be resolved` or `no such host` | The Pulse server cannot look up that name. Fix DNS on the Pulse server or in its container, or use the IP address. |
| `No network route to host`, `Host is unreachable from Pulse` or `Connection timed out` | A firewall, VLAN or stopped host is in the way. Test the path from the Pulse server, not from your computer. |
| `Authentication failed` or HTTP `401` | The user name or API token is wrong, expired or deleted. Include the realm, for example `root@pam`, and the token ID as well as its secret. |
| `Permission denied` or HTTP `403` | The login works, but the account or token lacks a permission. See [Check Permissions](#check-permissions-proxmox) and [PBS permissions](PBS.md#pbs-permissions). |
| `TLS certificate not trusted`, `x509`, or `certificate signed by unknown authority` | Pulse does not trust that server's certificate. See [certificate validation failed](#proxmox-or-pbs-certificate-validation-failed). |
| `TLS certificate expired` | Renew the certificate on that server, and check that the clocks on both machines are right. Do not turn verification off. |
| `Protocol mismatch` | The server and the saved address do not both use HTTPS. Proxmox needs `https://`, for example `https://host:8006` for Proxmox VE or `https://host:8007` for PBS. |
| `TLS fingerprint changed` | The certificate differs from the one you saved. It may have been renewed. Verify it on the server before you accept it. See [renewal and saved fingerprints](#certificate-renewal-and-saved-fingerprints). |
| `infrastructure redirects must stay on the same origin` | The saved address redirects somewhere else. See [HTTP to HTTPS redirect](#proxmox-or-pbs-rejects-an-http-to-https-redirect). |
| `Configuration saved but failed to apply changes` | The change was saved, but monitoring has not picked it up. See [saved but not applied](#infrastructure-changes-were-saved-but-not-applied). |

### Installing and running the agent

| Message | What it means and what to do |
| --- | --- |
| `Pulse rejected this agent's API token (401 Unauthorized)` or `(403 Forbidden)` | The token was deleted, has expired or lacks the right scope. See [agent lookup returns 401 or 403](UNIFIED_AGENT.md#agent-lookup-returns-http-401-or-403). |
| `Pulse rejected this agent's token (HTTP 401/403)` from the installer | The agent is installed, but Pulse does not accept its token. Create a new token under **Settings → Infrastructure → Install on a host** and run the command it shows. |
| `ssh-keygen is missing` | The installer needs it to check the download. Install the OpenSSH client package that the message names, then run the command again. Nothing was changed. |
| `had monitoring stopped at` and `cannot report again` | Someone removed this host in Pulse. See [a removed agent cannot report again](#a-removed-agent-cannot-report-again). |
| `Downloaded file is not a valid` executable, or `did not provide checksum header` | The download was not the Pulse agent. See [the agent download is refused](#the-agent-download-is-refused). |
| `Cryptographic signature verification failed for the downloaded agent binary` | If `Installing binary to` appears earlier in the output, the agent passed its check. See [the installer stops at a signature check](#the-agent-installer-stops-at-a-signature-check). |
| `Plain HTTP requires a local or private address` or `Could not run the downloaded agent` | See [agent URL and executable checks](UNIFIED_AGENT.md#agent-url-and-executable-checks). |
| `Not enough free disk space` | If it mentions the Pulse agent, see [installer disk space](UNIFIED_AGENT.md#installer-fails-with-not-enough-free-disk-space). If it mentions the Pulse update or your configuration, see [free up space for an update](AUTO_UPDATE.md#free-up-space-for-an-update). |
| `registration was not confirmed` or `registration failed` for Proxmox | The agent runs, but Pulse has no matching Proxmox connection yet. See [Proxmox registration did not finish](#proxmox-registration-did-not-finish). |
| `Agent exec token refused` | Another token already belongs to this agent. See [commands enabled but blocked](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked). |
| `permission denied` on the Docker socket | See [permission denied (Docker)](UNIFIED_AGENT.md#permission-denied-docker). |
| `Docker / Podman command agent is not connected` | See [command agent is not connected](DOCKER.md#command-agent-is-not-connected). |

### Missing readings

| What you see | What it means and what to do |
| --- | --- |
| A dash for a VM's disk usage | Pulse cannot read inside the guest. It is not zero. See [VMs show "-"](#vms-show---for-disk-usage). |
| No CPU or board temperature | See [Temperature data missing](#temperature-data-missing). |
| No SMART health or disk temperature | See [SMART data missing](#smart-data-missing). |
| Memory near 100% in Pulse but not in the guest | Cache may be counted as used. See [guest memory](#guest-memory-is-high-but-available-memory-is-plentiful). |
| PVE backups or PBS backups are missing | See [PVE backups not showing](UNIFIED_AGENT.md#pve-backups-not-showing-recovery) or [no PBS backups are listed](PBS.md#pbs-status-and-jobs-work-but-no-backups-are-listed). |

### Notification errors

| Message | What it means and what to do |
| --- | --- |
| `webhook URL resolves to private IP` or `localhost are not allowed` | Pulse blocks internal webhook addresses until you allow them. See [Webhooks failing](#webhooks-failing). |
| `SMTP auth failed`, `STARTTLS failed` or `TLS dial failed` | See [Emails not sending](#emails-not-sending). |
| `local rate limit exceeded` or `rate limit exceeded for webhook` | Pulse is slowing its own sending: by default 60 emails a minute, and 10 calls a minute for each webhook. Queued alerts wait for the next minute and then go out. See [notification delivery](FAQ.md#alert-notifications-not-arriving-or-showing-not-retried-or-rate-limited). |
| `message text is empty` from Telegram | See [the Telegram fix](#telegram-test-works-but-real-alerts-say-message-text-is-empty). |
| Test works, real alerts do not arrive | See [Test succeeds but real alerts are missing](#test-succeeds-but-real-alerts-are-missing). |

### Updating Pulse

| Message | What it means and what to do |
| --- | --- |
| **Update failed** | Pulse keeps the reason in Update History. See [Update failed](AUTO_UPDATE.md#update-failed). |
| No update button | See [Update button not showing](AUTO_UPDATE.md#update-button-not-showing). |
| The update stops while extracting | The server is probably short of memory. See [update stalls](AUTO_UPDATE.md#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host). |
| Pulse does not start after an update | See [Service won't restart](AUTO_UPDATE.md#service-wont-restart-after-update). |
| `Pulse Pro runtime required` | Your licence is active, but the free build is running. See [Switching to the Pulse Pro runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime). |

## ⚡ Quick Fixes

### Find the running server and agent versions

Use the existing display on the affected Pulse installation; no update, restart
or new diagnostic run is needed just to identify a version.

- **Pulse server:** open **Settings → System → Updates** and read **Server
  version**, not the available update. Keep any beta/RC suffix or development
  build identity exactly as displayed. A newer server does not establish that
  a separate agent has updated.
- **Pulse Agent:** under **Settings → Infrastructure**, open the affected
  connection and read **Pulse Agent version** alongside **Last seen**. An
  **Update available** value such as `6.4.5 → 6.5.0` distinguishes the reported
  version on the left from the target on the right. **Version target** alone
  is not a reported agent version. If the connection is stale or offline, its
  last report does not prove what is running now; keep that time and uncertainty.
  For an API-only connection with no Pulse Agent, report the agent as **none**,
  not the server's version. See [agent update behaviour](UNIFIED_AGENT.md#auto-update)
  for the separate update path.
- **Container image:** include the image tag or digest already available in
  your deployment manager, separately from **Server version**. A tag such as
  `latest` is mutable; a Compose file or selected image is not proof that a
  running container was replaced. Keep the exact reference, including the
  registry and preview suffix; do not substitute a GitHub release tag. A
  `helm-chart-…` release identifies a chart, not a Pulse server archive or the
  application version running in Kubernetes.

Keep the **version at the failure**, an interrupted update's **intended version**
and the **version observed after recovery** separate. Today's display does not
reconstruct the failing run. If the helper selected a release but Pulse never
started, give that attempted release and the public helper name or URL instead;
installer output or a verified download signature does not prove completion.

If a view is unavailable or you cannot access it with your existing permissions,
write **unknown**; do not widen access, reinstall or re-enrol an agent, rerun an
update or enable Debug to fill the gap. Do not share full container inspections,
resolved Compose configuration, service environments or command lines: they can
contain credentials. Existing version text or a locally reviewed, redacted
excerpt is enough. Add it to the [existing report](#-getting-help); information
already supplied does not need to be collected again.

### I forgot my password

Pulse does not provide an email password-reset flow. Choose the path that
matches how this self-hosted instance authenticates:

- **Local Pulse administrator username and password**: recovery requires
  authorised access to the host or deployment's credential source. Follow the
  steps below; keep the existing username.
- **OIDC, SAML, or proxy authentication**: contact the identity-provider or
  Pulse administrator. If the administrator deliberately kept local login as a
  fallback, they can open the Pulse URL with `?show_local=true`; this only
  reveals the existing local form and does not reset credentials.
- **Temporary lockout**: wait for the displayed lockout to expire. An authorised
  administrator can use the [manual recovery API](../SECURITY.md#manual-recovery-admin);
  this does not reset a password or bypass SSO.

#### Recover the existing local administrator login

**Usual case: you created the password in Pulse's setup page.**

1. Open the saved sign-in file: `docker exec -it pulse vi /data/.env` for
   Docker, or `sudo nano /etc/pulse/.env` on Linux or inside the LXC.
2. Replace only the text between the quotes in `PULSE_AUTH_PASS='...'` with a
   temporary password that contains no quotes or `$`, and save.
3. Restart Pulse: `docker restart pulse`, or `sudo systemctl restart pulse`.
4. Sign in with the same username, then set your real password with
   **Settings → Security → Change password**. That replaces the temporary one in
   the file with a hash.

If the old password still applies after step 3, or you set the password in
Compose, an environment file or a systemd unit, use the full steps below.

Do not delete `.env` or repeat first-time setup to recover a password. The file
can also hold deployment settings, and setup replaces the primary API token.
Replace only the password in its active credential source instead, preserving
the username, API tokens, encryption keys, monitoring configuration and data.
This is login recovery, not a complete response to a compromised account;
existing sessions and API tokens need separate review if credentials leaked.

1. **Find the active credential source locally.** Deployment-supplied
   `PULSE_AUTH_USER` and `PULSE_AUTH_PASS` take precedence over Pulse's `.env`.
   Do not post full service units, container inspections or resolved Compose
   configuration; they can contain secrets.
   - **Docker**: the generated file is in the mounted data directory, normally
     `/data/.env` inside the container. If Compose, `--env-file`, Kubernetes or
     another manager supplies the password, edit that managed source instead.
   - **Systemd**: check the active service's unit, environment files and
     drop-ins privately. Root-run setup in older versions also saved credentials in
     `/etc/systemd/system/pulse.service.d/override.conf` (or the corresponding
     `pulse-backend.service.d` path on legacy installs). Editing only
     `/etc/pulse/.env` will not override those values. A custom
     `PULSE_DATA_DIR` changes the generated file's location.
   - **Proxmox LXC**: perform the systemd steps inside the Pulse container, not
     on the Proxmox host. Use its console or `pct enter <ctid>`.
2. **Prepare a new password hash privately.** Use a trusted local bcrypt tool
   that prompts for a password of at least 12 characters, never one that needs
   the password in its command arguments. For example, if Apache's `htpasswd`
   is installed on your trusted administration machine:

   ```bash
   (
   set -eu
   umask 077
   recovery_dir="$(mktemp -d "${TMPDIR:-/tmp}/pulse-password.XXXXXX")"
   htpasswd -nB -C 12 pulse-recovery > "$recovery_dir/password-record"
   printf 'Private password record saved in %s/password-record\n' "$recovery_dir"
   )
   ```

   This prints only the file location. Open the record in a private editor and
   copy the complete 60-character hash after `pulse-recovery:`; that label is
   not a new Pulse username. Do not post the record or hash. If the tool fails,
   stop rather than saving a partial hash or putting the password in a shell
   command.
3. **Back up and edit only the active password setting.** Keep an owner-only
   backup of each file you change, then replace `PULSE_AUTH_PASS` in a private
   editor. Keep `PULSE_AUTH_USER` and unrelated settings unchanged. In a Pulse
   `.env`, put the hash in single quotes with literal `$` characters. Compose
   YAML has different interpolation rules; follow the
   [authentication guide](CONFIGURATION.md#private-docker-authentication-file)
   for the source you actually use. If a systemd drop-in supplies the password,
   update it and the generated authentication file consistently so a later
   restart or reload does not restore the old value. Preserve file permissions
   and ownership; hashes and backups are sensitive too.
4. **Apply through the existing deployment.** For a generated Docker data-file
   change, restart the same container. Changing Docker's managed environment
   requires its recreate/redeploy operation, not just `docker restart`; preserve
   the same image, mounted data and other settings. For systemd, reload the
   service manager after a unit or drop-in change, then restart the active Pulse
   service during a suitable maintenance window. Do not remove a data volume,
   reinstall Pulse or re-enrol agents.
5. **Verify the login.** Use a fresh browser session to sign in with the same
   local administrator username and new password, then check that monitoring
   and agent connections remain intact. If it still fails, stop and reconcile
   the effective source and any lockout; do not delete more state. Restore the
   private backup through the same deployment path if you need to undo the
   change. Remove the temporary password record after verification,
   and retain or dispose of the backup under your normal credential policy.

#### A fresh install's bootstrap token was missed

If no local password has ever been set, there is nothing to reset. Follow
[first login](INSTALL.md#step-1-get-the-token) to read the existing bootstrap
token for that instance, using its actual data directory. Enter it only in the
Pulse setup screen, not in command arguments, URLs or issue reports.

- **`Invalid bootstrap token. Please check and try again.`**: the token does not
  match this server. Read it again from the instance you are setting up and
  copy the whole line without spaces. A token from another container or an
  older data directory does not work.
- **`That looks like the encrypted .bootstrap_token file contents`**: you pasted
  the file, not the token. Run the `bootstrap-token` command for your platform
  and paste what it prints.
- **`Initial security setup requires the bootstrap token when accessed outside
  localhost`**: enter the token on the setup screen first.
- **`Too many bootstrap token validation attempts`**: Pulse allows 10 attempts in
  five minutes from one address. Wait five minutes, then try once more.
- **`Bootstrap token unavailable`**: Pulse could not read its data directory.
  Check that the directory is mounted and that the Pulse service account can
  write to it, then restart Pulse.

### Port change didn't take effect

The web UI and API listen on `FRONTEND_PORT` (default `7655`). The deprecated
`PORT` alias applies only when `FRONTEND_PORT` is unset; changing
`frontendPort` in `system.json` has no effect. `PULSE_AGENT_INGEST_PORT` is a
separate agent listener, not the web UI port. See
[Port configuration](CONFIGURATION.md#common-overrides-environment-variables).

- **Systemd / Proxmox LXC**: identify the active service with
  `systemctl is-active pulse` (legacy installs may use `pulse-backend`). Inspect
  only the port setting in its managed configuration locally. If you change a
  unit or drop-in, run `sudo systemctl daemon-reload`, then restart the affected
  service during a suitable maintenance window. For LXC, run these checks inside
  the Pulse container, not on the Proxmox host.
- **Docker / Compose**: distinguish the published host port from the listener
  inside the container. With the default listener, `8080:7655` exposes the UI on
  host port `8080`; changing the host port does not require `FRONTEND_PORT`.
  In the repository's Compose file, `PULSE_PORT` controls this host-side mapping.
  Save the mapping in your existing Compose project and apply it with
  `docker compose up -d pulse`, keeping the same image and mounted data volume.
  Restarting an existing container does not apply a new port mapping. For other
  container managers, use their recreate/redeploy action while preserving the
  data mount; do not delete the volume.
- **Reverse proxy**: check its upstream port and the firewall separately. A
  working agent connection on a split-port deployment does not prove that the
  web UI is reachable.

Do not post full service environments, `docker inspect` output or resolved
`docker compose config` output: they can include passwords and tokens. Share
only the relevant port numbers and a redacted error if help is needed.

### "Connection Refused"

Identify which connection failed before changing ports or credentials:

- **Your browser cannot open Pulse:** check that the intended Pulse service or
  container is running, then its actual listening port, container port mapping
  and reverse proxy target. Pulse's default port is **7655**, but an existing
  deployment can use a different one. Use the [port-change checks](#port-change-didnt-take-effect)
  and [reverse proxy guide](REVERSE_PROXY.md) for that path; do not broadly open
  firewall access or expose Pulse directly to bypass a proxy.
- **Pulse opens, but a monitored platform request is refused:** check the
  affected connection's saved hostname, scheme and port in **Settings →
  Infrastructure**, and the network path **from the Pulse server**. Browser
  access to the platform is a different path. Proxmox VE normally uses HTTPS
  on **8006**; PBS uses HTTPS on **8007**. Other platforms use their saved
  endpoint, not an assumed Proxmox port. Changing Pulse's listening port does
  not repair this connection.

A connection refusal is not an authentication response (**401/403**) or a
certificate-validation error. Keep the original time and redacted error;
do not replace credentials or disable TLS verification on a refusal alone.
For a page that opens but has missing readings, use the
[missing-data checks](FAQ.md#no-data-showing) instead of resetting the connection.

### Health is green but the dashboard is stalled

A public [`/api/health` response](API.md#system-health) checks limited server
liveness, not end-to-end readiness. HTTP `200`, `"status": "healthy"` or a
container's **healthy** badge can coexist with “Connecting to Pulse”, no initial
state or stale readings. They do not verify sign-in, recent platform polling,
dashboard-state delivery or notification delivery.

Use observations from the original failure, not a new diagnostic run:

| Existing observation | What it establishes — and what it does not |
| --- | --- |
| Pulse's page does not open | Check the [installation and service distinction](INSTALL.md#installation-did-not-reach-a-usable-server) and [connection path](#connection-refused). A healthy response from another address, proxy or earlier time does not establish this page's availability. |
| Sign-in succeeds and the page stays on “Connecting to Pulse” | Authentication worked for that attempt; the dashboard still did not become usable. A successful `/ws` upgrade or welcome message opens the transport, but does not establish receipt of initial state. It does not identify a lock owner or prove a proxy, browser-cache or credential fault. |
| The dashboard opens but readings stop advancing | Compare the affected resource's last visible observation with the original incident time. An open connection does not prove that collection or delivery continues. A current value, a retained value and stored History are separate evidence. On the [Map](MAP.md#read-the-map), healthy green dots switch to **not reporting** after two minutes without a new sample while keeping warnings, critical findings and powered-off states visible. Follow the [missing-data checks](FAQ.md#no-data-showing) for the affected source. |
| Resources look **Stale** or show an offset `...m ago` age on one browser or behind a reverse proxy | Compare the same resource on another device or check whether the workstation or proxy clock is ahead or behind the Pulse server. Live metrics with an offset age point to browser or proxy clock skew rather than stopped collection. Pulse `v6.11.0` and later use the server's clock for ages, so update an older server. See [stale telemetry and server-anchored clocks](UNIFIED_RESOURCES.md#stale-workload-telemetry) and [reverse-proxy clock checks](REVERSE_PROXY.md#other-issues). |

Keep the failure time and timezone, running server version and exact displayed
message when already available. If you already have browser network evidence,
retain only the relevant request path, status and timing or redacted error.
Keep cookies, headers, query values, WebSocket frames, full responses and network
exports private; do not use **Copy as cURL**. An unavailable observation is
unknown, not success or an empty infrastructure list.

Do not restart, reinstall, clear browser storage, sign out, bypass the proxy,
disable TLS or run Diagnostics just to demonstrate recovery. Do not send
repeated state requests, induce a freeze or take a process-terminating dump to
recreate the incident. Preserve existing configuration, credentials and logs;
[report the evidence already available](#-getting-help). A later recovery does
not explain the earlier failure, and this guidance is not a runtime fix.

**Already have a health response?** In a saved `GET /api/health` response from
the same server during the failure, look for `websocketStateStalled: true`.
Share only that flag and when you saw it, not the full response. On standalone
Pulse, it means one dashboard state build held the WebSocket slot for at least
30 seconds. The flag clears when the slot is released. Hosted and
multi-workspace servers omit it. A missing flag does not prove the dashboard
was ready.

**Checking server logs?** Starting in `v6.12.0` builds (not in `v6.10.0` or
`v6.11.0`), Pulse automatically logs `action: "state_build_stalled"` (with a
rate-limited grouped goroutine profile once per hour) when a WebSocket state
build holds the slot for at least 30 seconds, and
`action: "state_build_stall_cleared"` when the slot is released. Preserve those
log entries before restarting and see [System Health](API.md#system-health) for
the exact fields and size limits.

### Live updates do not work behind a proxy

Pulse opens, but the header stays on **Backend healthy** or **Sync reconnecting**.
**Disconnected** or **Reconnecting...** means that the health check fails too, so
check first that Pulse is running and that the proxy can reach it. The Pulse log
can contain one of these messages:

- `WebSocket rejected - origin is private but peer is public (potential CSWSH)`
- `WebSocket connection rejected - not from allowed local/private network`
- `WebSocket connection rejected due to CORS`

They mean that the address in your browser does not match the address the proxy
passes to Pulse, so Pulse refuses the live connection.

1. Make the proxy forward WebSocket upgrades and keep the public `Host` header.
   Use the [configuration for your proxy](REVERSE_PROXY.md#-quick-configs).
2. Send `X-Forwarded-Proto: https` on HTTPS routes. If the proxy changes `Host`,
   send `X-Forwarded-Host` too.
3. Add only the proxy's own address to `PULSE_TRUSTED_PROXY_CIDRS`. Pulse
   ignores forwarded headers from any other address. See
   [Before configuring the proxy](REVERSE_PROXY.md#before-configuring-the-proxy).

Do not set the allowed origins to `*` to get past this. An exact entry in
**CORS Allowed Origins** is only for a separate app at another address: see
[CORS errors](#cors-errors).

### Encryption key not found

Pulse stops at startup and logs `Failed to initialize config persistence` with
one of these messages:

- `encryption key not found but encrypted data exists`
- `existing encryption key ... is invalid; refusing to replace it`

Pulse encrypts saved passwords and tokens with the `.encryption.key` file in its
data directory (`/data` in Docker, `/etc/pulse` on systemd and LXC). The
encrypted files are there, but the matching key is missing or damaged. This
usually follows a move, a restore that skipped hidden files, or a volume that is
not mounted.

1. Stop Pulse and check that the correct data volume or directory is mounted.
2. Restore `.encryption.key` from the same backup as the encrypted files. Keep
   its owner and its private file permissions.
3. Start Pulse and check your saved connections.

In `v6.11.0` and earlier the message also offers to delete all `.enc*` files. **Do not do that while a
backup of the key may exist.** It permanently removes the saved connections and
credentials in those files. A new key cannot read the old files.

#### Connections are gone after a key change

If `.encryption.key` is a valid key but not the one that saved your connections,
Pulse starts with an empty connection list. The log says `Failed to decrypt nodes
config - file may be corrupted`, then `Starting with empty config`. Pulse keeps
the unreadable file beside the new one as `nodes.enc.corrupted-` and a date.

1. Stop Pulse. Do not add the connections again and do not delete the
   `nodes.enc.corrupted-` or `nodes.enc.backup` files.
2. Copy the data directory, then restore the original `.encryption.key` with its
   owner and private file permissions.
3. Start Pulse. With the right key, it restores the newest readable copy of the
   connections by itself.

### Proxmox or PBS rejects an HTTP to HTTPS redirect

The error **infrastructure redirects must stay on the same origin** means a
request was redirected to a different scheme, hostname or port. HTTP → HTTPS
changes the origin even when the hostname and port stay the same. A browser
following that redirect does not establish that Pulse can safely forward its
API credentials there; this is not an invalid-token or permission error.

For this specific HTTP → HTTPS failure, open the **existing** connection in
**Settings → Infrastructure → Manage → SSL settings**. If its **Endpoint URL**
starts with `http://` and the intended endpoint supports HTTPS at that same
hostname and port, change only the scheme to `https://`. Keep the saved
credentials, **Verify SSL certificate** and **SSL Fingerprint (optional)**
unchanged. Do not delete and re-add the connection, rotate tokens, clear pins,
disable verification or restart Pulse to make the redirect work.

If HTTPS requires a different hostname or port, establish the intended address
and certificate trust independently before editing; do not copy a redirect's
destination blindly. If direct HTTPS gives a certificate error, use the
[certificate guidance](#proxmox-or-pbs-certificate-validation-failed), not HTTP
fallback or a trust bypass.

Save the correction and check the next ordinary poll for the affected members.
A successful Test alone does not establish every member's polling recovery;
see [Test Connection and cluster polling](#test-connection-succeeds-but-cluster-polling-fails).
If the refusal remains, keep the connection intact and use [Getting Help](#-getting-help)
with the existing redacted error and running version. Keep literal endpoints,
credentials and full configuration private; no new diagnostic run is required.

### Proxmox or PBS certificate validation failed

A TLS error is not an invalid API token or a missing permission. Keep the
original error and time, and inspect the **existing** connection in
**Settings → Infrastructure → Manage → SSL settings**. Check its saved
**Endpoint URL**, **Verify SSL certificate** and **SSL Fingerprint (optional)**
without changing them just to diagnose the failure. PVE normally uses HTTPS
port **8006**; PBS uses **8007**. A browser reaching the platform is a different
client and trust store from the Pulse server or container.

**Keep certificate verification enabled.** Do not switch to HTTP, disable
verification, clear a saved pin, rotate API tokens or delete and re-add the
connection merely to get past an error.

- **Unknown authority or self-signed certificate:** the Pulse runtime needs
  the intended trusted certificate chain, or an independently verified SHA-256
  leaf fingerprint. Obtain trust through an already-trusted platform console
  or administration channel, not solely from the failing connection or its
  suggested fingerprint. See the [PBS certificate check](PBS.md#connection-failed-error).
- **Expired, not-yet-valid or hostname error:** reconcile the platform's
  certificate, its validity period, the clocks and the saved endpoint's
  hostname. An IP address is not interchangeable with a certificate's DNS
  name. Do not bypass the error or pin an unsuitable certificate to hide it.
- **Fingerprint mismatch:** the presented leaf differs from the saved pin.
  Renewal is one possible reason, not proof that this is the same server.
  Verify the replacement independently before making a trust change.
- **TLS trust conflict:** different saved fingerprints refer to equivalent
  endpoint URLs. This is contradictory saved trust, not a reason to choose
  whichever pin connects. Preserve the entries and verify which endpoint and
  certificate each belongs to before reconciliation.

#### Certificate renewal and saved fingerprints

A saved fingerprint selects leaf-certificate pinning instead of normal CA
chain and hostname validation, even with **Verify SSL certificate** enabled.
Renewing an ACME certificate can therefore invalidate a saved pin while the
new certificate's chain is valid. Leaving verification enabled with no saved
fingerprint uses the Pulse runtime's CA trust; disabling it with no pin removes
chain and hostname checks.

Choose the intended trust method, not an error-suppression workaround. Only
after independently verifying the replacement certificate and server identity,
update the affected connection's pin. If deliberately moving from leaf pinning
to CA validation, first establish the runtime's trusted chain and matching
endpoint hostname, then remove only that connection's pin while keeping
verification enabled. Preserve unrelated credentials, collection scope and
saved connections. If you cannot establish trust, stop rather than accept the
new certificate.

#### Cluster members and conflicting saved trust

Cluster members can have different certificates. A reachable primary or one
healthy member does not prove trust or polling recovery for every peer; do not
copy the primary's fingerprint to all members. In **Cluster members**, open the
failed member's **details** with touch or keyboard to read its last API check
result. **API access failed** can mean rejected credentials or denied read
access. It does not mean the member is down. Check access only for members you
intend to monitor. A display-name edit does not reconcile certificate trust.

#### Test Connection succeeds but cluster polling fails

For a PVE cluster, **Test Connection** checks the primary endpoint with the
selected TLS settings, not the saved per-member trust used by background
polling. Changing or clearing the primary **SSL Fingerprint** does not by
itself replace saved member pins, even for that same endpoint. A successful
Test therefore does not establish that ordinary polling has recovered, or
that every member now uses CA validation.

Keep the successful Test result and the failing members' existing errors as
separate evidence. If an independently verified primary-pin correction leaves
polling unchanged, do not keep clearing pins, copy that pin to peers or restart
Pulse to try to make the results agree. Preserve verification and saved trust;
an API connection's TLS result also does not establish whether a Pulse agent
is reporting successfully.

If the affected member pin or conflicting entry cannot be safely reconciled
through the existing controls, leave it intact and use [Getting Help](#-getting-help).
Share only the running Pulse version, PVE/PBS version, original time, redacted
error class, which primary or peers are affected, and whether a certificate
renewal was already observed. Use consistent aliases; keep literal endpoints,
fingerprints, credentials and full configuration private. Unknown is valid.
Do not edit encrypted files, run Diagnostics, force rediscovery, reinstall or
restart just to fill a report. During a freeze/thaw or unresponsive-guest
incident, follow [Backup safety](VM_DISK_MONITORING.md#backup-safety) first;
certificate help does not establish workload recovery.

### CORS errors

CORS controls whether a browser can read a response from a different origin.
It is not Pulse's connection to Proxmox, PBS or TrueNAS, and it does not replace
authentication, CSRF protection or TLS.

In your browser's developer tools, compare the page's origin with the failed
API request's origin and HTTP status. An origin consists of **scheme, host and
port**: HTTP and HTTPS, or two different ports, are different origins. Review
the original console error locally; a certificate failure, login redirect or
401/403 response needs its own correction, not a broader CORS allowlist.

- **Pulse UI and API share a public origin:** a same-origin reverse proxy needs
  no CORS exception. Keep the API behind that proxy and correct its routing or
  [trusted forwarded headers](REVERSE_PROXY.md#before-configuring-the-proxy);
  do not expose the backend or add wildcard response headers to bypass it.
- **A separate trusted browser app needs API access:** in **Settings → System →
  Network → CORS Allowed Origins**, list only that app's exact origin, for
  example `https://app.example.com:8443`. Do not include a path, trailing slash
  or a hostname pattern. Multiple exact origins are comma-separated.
  `ALLOWED_ORIGINS` overrides the saved setting; removing that environment
  override does not erase an existing saved allowlist. Re-open settings after
  saving and verify the effective value and the ordinary browser request.

An empty policy grants no cross-origin browser permission. `*` allows any
origin **without credentialed browser access**; it cannot fix a request that
needs a browser session cookie. Do not disable authentication, CSRF protection
or TLS verification to make such a request work. Iframe embedding and proxy
authentication have separate settings; CORS is not their trust boundary.

A write through your own forwarder that adds an API token can return 403
`CSRF origin validation failed` when forwarded browser metadata identifies a
different origin. Keep `Origin`, `Referer` and `Sec-Fetch-Site` intact. List only
the trusted page's exact origin above, not `*`.

Do not strip those headers simply because the forwarder requires a sign-in.
A browser can send its sign-in cookie with a write started by another origin,
so authentication alone is not a CSRF check. Removing the browser metadata
prevents Pulse from detecting that write.

Keep cookies, authorization headers, API tokens and full network exports
private. A report needs only the redacted error, HTTP status and relevant
origins, not a credential-bearing request or HAR file.

---

## 🔍 Common Issues

### Authentication

#### "Invalid username or password" after setup

When the local login form reports this error, stop repeated password guesses:
failed attempts count against both the username and client IP. Privately check
the existing username and the active credential source. Deployment-supplied
`PULSE_AUTH_USER` and `PULSE_AUTH_PASS` take precedence over Pulse's generated
`.env`, so changing only that file may leave the running password unchanged.

A bcrypt hash must be complete (60 characters). Compose YAML interpolation,
Docker `--env-file` and Pulse's generated `.env` use different quoting rules;
do not blindly replace every `$` with `$$`. Follow the
[authentication-file guidance](CONFIGURATION.md#private-docker-authentication-file)
for your actual source, keeping hashes and resolved deployment configuration
private. If the password is genuinely lost, use
[deployment-specific recovery](#i-forgot-my-password), not setup or re-enrolment.

#### SSO sign-in is gone and Pulse cannot read `sso.enc`

The log says **Failed to load SSO config from persistence**. Pulse could not read
the saved providers, so SSO sign-in is unavailable. Pulse still requires sign-in,
also from the machine it runs on and when SSO was the only method.

1. Stop Pulse and copy its data directory (`/etc/pulse`, or `/data` in Docker).
2. Restore `sso.enc` from a backup, or the `.encryption.key` it was saved with if
   the key changed. The two must come from the same installation. Do not generate a
   new key.
3. Check that the user Pulse runs as can read both files, then start Pulse.

Without a usable backup, set a local administrator with `PULSE_AUTH_USER` and
`PULSE_AUTH_PASS` ([credential sources](#recover-the-existing-local-administrator-login)).
While Pulse is stopped, move `sso.enc` out of the data directory, and `oidc.enc` too
if an older version left one. Start Pulse, sign in and add the providers again. Do
not move `sso.enc` away before a local administrator is set, because an installation
without any sign-in method starts first-time setup.

#### Cannot login / 401 Unauthorized

Identify which request failed before clearing cookies or changing credentials:

- **Browser session:** a 401 on an ordinary UI request can mean a missing or
  expired session, not a wrong password. Open the same public Pulse URL in a
  fresh browser session and sign in through the configured method. Preserve any
  working administrator session; do not clear unrelated sites' cookies.
- **SSO or proxy login:** see [OIDC `invalid_client` after saving](OIDC.md#invalid_client-after-saving-an-oidc-provider)
  and the [OIDC and SAML error reference](OIDC.md#-troubleshooting). The login
  screen maps known OIDC and SAML redirect error codes (`oidc_error` and
  `saml_error`, such as `oidc_init_failed`, `nonce_mismatch`, `missing_subject`,
  `provider_not_initialized`, and standard OAuth2/OIDC provider errors like
  `access_denied`) to specific messages and falls back to a safe generic notice
  for unrecognised codes without reflecting arbitrary query text. When a
  self-hosted identity provider runs on the same machine as Pulse (for example
  over loopback or rootless Podman's `169.254.1.1` host gateway), server-side
  OIDC and SAML fetches block loopback and link-local addresses by default and
  require same-origin redirects. See
  [Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches)
  for the `PULSE_SSO_TRUSTED_ORIGINS` exact `https://` opt-in (ignored on
  hosted Pulse Cloud, with `NO_PROXY` needed if an outbound proxy is set) and
  the 15-second OIDC IdP request timeout. For other SSO
  errors, ask your provider or Pulse admin. Proxy signed you in
  but Pulse refused? See [proxy authentication](PROXY_AUTH.md). A local lockout
  reset does not repair provider accounts or missing trusted proxy headers.
- **Local login form:** an **Account locked** response gives the remaining wait.
  Lockout applies separately to username and client IP, normally for 15 minutes;
  clearing cookies does not reset it. A **Too many requests** response (429) is
  rate limiting, not proof that the password is wrong. Wait rather than retrying
  rapidly, restarting Pulse or disabling authentication.
- **API client:** a missing or invalid API token can cause 401 even when browser
  login works. Check the token's status and intended permissions privately.
  A 403 can instead mean insufficient permissions or failed CSRF protection;
  do not disable those checks or reset the password to repair API access. Use
  the [private header-file examples](../SECURITY.md#usage), never a token or
  session cookie pasted into a command or URL.

Manual lockout reset requires an authenticated administrator with
`settings:write` authority; session requests also require CSRF protection. The
[manual recovery API](../SECURITY.md#manual-recovery-admin) resets one username
or IP identifier at a time, not a password, SSO account or every lockout. Do not
assume resetting the username also clears a separately locked IP.

For a report, retain the time, sign-in method, redacted error, HTTP status and
request path (without query strings). Keep passwords, hashes, cookies, tokens,
full headers, **Copy as cURL** commands and network exports private. A 401 alone
does not justify deleting configuration, recreating the data volume or
re-enrolling agents.

#### Signed in, but saved infrastructure settings are unavailable

In **Settings → Infrastructure → Manage**, an unavailable saved configuration
means Pulse could not read the matching connection for the current account and
organisation. It does **not** establish that the connection was removed, that
its saved password is lost, or that the monitored server rejected it. Monitoring
access and permission to manage saved connections are different.

1. Check that you are using the intended Pulse URL, account and organisation.
   Preserve any working administrator session. After an account, organisation
   or access change, Pulse withdraws stale fields and test results rather than
   reuse another reader's settings. Do not copy values back from an old tab.
2. Use **Retry saved configuration**, when shown, to read the saved settings
   again before editing. This is a read, not a save, connection test or removal.
   If the page says **Reload before making changes**, restore the intended
   access first, then reload that page; do not repeat a refused Test or Save.
3. If access is still refused, ask the Pulse administrator to check the
   account's intended role, organisation and connection access. A successful
   sign-in or visible dashboard does not grant settings access. Keep existing
   restrictions: do not widen token scopes, grant another department's nodes,
   disable authentication or bypass CSRF checks just to make the error go away.

An HTTP **401** concerns the Pulse session or token; follow the
[login guidance](#cannot-login--401-unauthorized). An HTTP **403** can be an
access refusal or a rejected browser write's CSRF check; identify the request
and whether it was a read or a write, not just the status. A failed read does
not prove an empty inventory. A timeout or lost Save response can occur after
a change was applied: check the existing state before any further write.

Do not remove and recreate the connection, reinstall an agent or enter
replacement secrets to recover an unread form. Preserve saved passwords/API
keys, certificate verification, fingerprints and collection scope. A successful
read restores the editor, not proof of polling or recovery of missing readings;
check those separately using the [affected workflow](#choose-the-affected-workflow).

For a report, keep the time, Pulse version, platform, action, redacted error and
request path without query strings, plus whether the failure followed an
account or organisation change. Use observations already available; do not
run Diagnostics or replay a mutation just to collect them. Keep tokens,
cookies, passwords, full configuration, **Copy as cURL** and network exports
private; a cropped error must not expose saved credentials or private hosts.

For membership, invitation, role or plan problems, use the
[saved-access reporting guidance](ISSUE_TRIAGE.md#saved-access-and-plan-reports).
It uses existing observations, not another grant, transfer or activation attempt.

#### Infrastructure changes were saved but not applied

**Configuration saved but failed to apply changes** means Pulse saved the
connection change, but could not reload monitoring to use it. After a removal,
the connection may already be absent from the saved list. **Failed to save
configuration** is a different error. A timeout or lost response alone does not
establish which stage completed.

Do not repeat the removal, recreate the connection or change an unrelated
setting to force a reload. Refreshing your browser reloads the page, not the
server's monitoring configuration.

If the page is usable, check the existing **Settings → Infrastructure** list
under the intended account and organisation, without another Test or Save.
Keep that saved inventory separate from live readings. An old dashboard row or
[green health response](#health-is-green-but-the-dashboard-is-stalled) does not
prove monitoring is still updating. Use the monitored platform's own status
and other existing alerts while Pulse's readings or delivery are uncertain.

For [help](#-getting-help), retain the original action, time, exact error and
version where known, plus whether readings continued afterwards. Unknown is
valid. Do not repeat the action or run Diagnostics to obtain evidence. Keep
saved credentials, certificate trust, data and encryption keys intact and private.

#### Audit Log verification shows unsigned events

**Unsigned** means no signature was stored for that event; it is not the same
as **Failed** verification or a request **Error**. Signing can be unavailable
when Pulse cannot initialise its encryption manager. Check a bounded startup
log excerpt and the persistent data mount and access for the service account,
without printing key contents. Do not delete or regenerate `.encryption.key`
or an audit signing key to make the warning disappear. Restoring signing for
new events cannot authenticate an old unsigned event.

See [Audit verification and safe recovery](AUDIT_LOGGING.md#verification-failures-and-safe-recovery)
for the different results and evidence to retain.

#### Audit Log is empty

Clear the Event, user search, Outcome and Verification filters (or use
**Clear all filters** in the empty-state message), and check the selected
organisation first. A query error is not an empty history.

- **Pulse Pro runtime required** means that your licence is active but the free
  build is running. Use the panel's **Switch to Pulse Pro** button, which opens
  **Plans & Billing**. If that page cannot switch your deployment, use its
  **Open Pulse Pro downloads** link (`https://pulserelay.pro/download.html`).
  Do not buy another licence or reset data.
- Without the audit capability, you cannot read or export the log, but Pulse
  still attempts to capture events persistently on all plans.
- If Pulse cannot open its audit database, it writes events only to its own log.
  Look in the bounded startup logs for
  `Failed to initialize global SQLite audit logger; falling back to console logger`,
  then check the data directory's free space and permissions.

Do not change passwords or create tokens merely to populate the panel.

#### Audit Log verification fails for older events

A failed signature check does not by itself prove tampering. An event signed
with a different key can fail even when its contents are unchanged; missing
signatures and an unsupported or damaged signature format also cannot verify.
Keep the failure as evidence. Do not swap an old key into the live instance,
edit audit rows or re-sign old events. Preserve the current data and keys
privately before any recovery; compare a matching backup only in an isolated
restore, not by overwriting today's history. Follow
[safe audit recovery](AUDIT_LOGGING.md#verification-failures-and-safe-recovery).

### Monitoring Data

#### A NAS is shown as a Proxmox node

First distinguish a wrong node association from disks appearing in a shared
storage view. Agent-reported physical disks can appear there without making
their host a Proxmox cluster member. Compare the affected host's existing Pulse
node/Machines rows with Proxmox's own inventory; use consistent private aliases
when reporting a mismatch, not full API responses or configuration files.

An update that prevents new false matches may leave an older association in
place. Pulse preserves links with unknown legacy provenance because they might
have been an operator's choice; repeated names or addresses alone are not enough
to discard one.

When the two records are confirmed to be different machines, an administrator
using an existing authenticated API integration can explicitly
[unlink the agent from the node](API.md#agent-management), using the exact agent
ID and the documented JSON body. This saves the separation while the agent keeps
reporting; it is not removal or reinstallation. Check both machines' attribution
and alert coverage afterwards. Do not grant broader access, rename hosts, delete
saved state or reinstall to diagnose the association. If the target or link is
uncertain, retain it and [report the mismatch](#-getting-help) instead.

#### Unraid reports missing disks in empty slots

Compare the same host's **existing** Unraid status with Pulse's disk inventory,
storage-topology alert and observation time. Keep the Pulse server and Unraid
Unified Agent versions separate: updating the server does not establish that
the agent updated. No new command, Diagnostics run or array operation is needed
to report a disagreement.

| Existing observation | Meaning |
| --- | --- |
| `DISK_NP`, no device or size, and only `fsType=auto` or a transport-only identity such as `ata-_` | A configured-but-unassigned slot, not evidence of a missing assigned disk. A slot name such as `disk6` or `parity2` alone is not assignment evidence. |
| `DISK_NP_MISSING`, even without a device or identity | Unraid explicitly reports an assigned-but-absent member. Do not discard it as an empty slot. |
| A missing/disabled slot with a real device, model/serial, filesystem or size | Assignment evidence remains; do not dismiss the failure because other slots are empty. `auto` alone is not a real filesystem. |
| Single online parity disk and five data disks | Pulse's `numProtected` counts online parity devices: **1**, not five protected data disks. That count alone does not prove complete protection or healthy disks. |
| No matching native observation, an old reading or an unknown version | The comparison is unavailable, not a healthy result. `STARTED` alone does not establish array health. |

**Pulse v6.5.0 and later** ignore empty slots that only report `fsType=auto`,
in both the server and the Unified Agent
([#1788](https://github.com/rcourtman/Pulse/issues/1788)). If either one is
older, update it. The fix does not prove that a current alert has the same
cause, or that an affected installation has recovered.

If existing native status shows no missing assigned members but Pulse disagrees,
preserve the mismatch rather than suppressing the check or changing the array.
Do not unassign a disk, rebuild, start a parity check, restart or re-enrol the
agent, or enable Debug just to diagnose the alert. A genuine missing, disabled,
invalid or unavailable parity member remains a separate safety concern.

For a report, share only already available versions, the original time, relevant
status/counts and redacted alert text. Keep disk serials, paths and raw agent
payloads private; use consistent aliases and leave unknowns unknown. Follow
[Getting Help](TROUBLESHOOTING.md#-getting-help), without repeating a failed
update or array operation to supply evidence.

#### RAID array is degraded with a spare

For a Linux MD RAID alert, compare the same array's **existing** native status
with Pulse's reading and observation time. In `mdadm` output, **Raid Devices**
is the required member count; **Total Devices** can include a spare. A spare
does not replace an active member until it has joined the array.

| Existing observation | Meaning |
| --- | --- |
| `clean`; Raid Devices **4**, Active **4**, Total **5**, Working **5**, Spare **1**, Failed **0** | Four required members are active, with one spare. The total of five does not by itself mean a member is missing. |
| Raid Devices **4**, Active **3**, with a spare still present | A required member is missing. Do not subtract the spare from the required count or treat it as restored redundancy. |
| Failed devices, a degraded/unavailable state, or recovery/reshape in progress | These are separate health or recovery observations. A spare or the word `clean` alone does not establish that recovery finished. |
| Missing counts, an old reading or different array identities | The comparison is unavailable or unlike-for-like, not a healthy result. |

Pulse **v6.5.0** includes the [spare-count correction reported in #2369](https://github.com/rcourtman/Pulse/issues/2369)
for the clean four-member-plus-spare case, including reports from older
collectors. That does not establish that every RAID alert has this cause or
that an affected installation has recovered. A healthy count also does not
verify data integrity, backup completeness or restore readiness.

For genuine member loss or recovery, use the storage platform's established
recovery procedure and independent monitoring. Keep RAID alerts enabled; do
not remove a spare, fail a member, assemble/rebuild an array, start a scrub,
reboot or change collection settings just to test or silence Pulse. No new
`mdadm` command, Diagnostics run or induced failure is required to file a report.

For help, retain the original alert/time, running Pulse and collector versions
where known, collection path, and the already available state and counts for
one matching array. A missing collector version or native observation can be
reported as unknown. Use consistent private aliases for the host and array;
keep UUIDs, serial numbers, private paths and full command output out of public
reports. Do not repeat an array operation to obtain evidence.

#### Primary IP shows a Podman or Docker bridge address

On a Proxmox VM or LXC, **Primary IP** is Pulse's selected address, not proof of
the guest's default route or reachability from your browser. An agentless LXC
uses the Proxmox collection path. When interface associations are supplied,
Pulse prefers other guest interfaces to recognised local-container/overlay
interfaces such as `podman0`; this is a display hint, not a physical-NIC test.
Useful secondary addresses are retained, including a virtual-only guest's
addresses. An unknown interface association remains unknown; address order
does not establish the intended route. The Proxmox API and Pulse agent use
different collection paths; an
agent's correct address does not establish that the API-only view is correct.

For access, use the intended guest address from your existing Proxmox network
configuration rather than assuming the displayed first address is suitable.
In **Workloads**, hover over the guest's network icon to inspect **Network
Interfaces**: when supplied, interface names appear beside their addresses.
The guest's details also show **Other IPs** when more than one address is
available. An address list without interface names does not establish which
interface it belongs to; keep that association unknown rather than guessing
from its prefix or position. These views do not test routing or connectivity.

Do not remove a working bridge, renumber the guest, reinstall or add an agent,
recreate the monitored connection, or run a guest-agent probe just to change
this display. For a report, retain the collection path and the interface/address
relationship already observed. Keep actual addresses, MACs and hostnames
private, using consistent aliases to preserve which address belongs to which
interface; a raw network or configuration dump is not needed.

#### Agent fleet update or identity issue

- If readings became mixed after adding another Proxmox installation, start
  with the [cross-installation identity checks](#monitoring-is-mixed-between-proxmox-installations),
  not an agent update or re-enrolment command.
- Open an outdated-agent notice or
  `/settings/infrastructure/agent-doctor` to open **Agent Doctor** and
  copy the platform-specific command for each reported host. This is a manual
  handoff; Pulse does not remotely execute the command.
- Administrators can call the read-only Agent Fleet Doctor endpoint,
  `GET /api/agents/diagnostics`, to inspect liveness, version drift, profile
  deployment drift, expected telemetry gaps, and identity-split evidence. It
  does not change agent configuration or enqueue a repair.
- A current Pulse server does not prove fleet convergence. Eligible agents
  update asynchronously. PVE, legacy, disabled, and failed updates require
  manual handling.
- If an agent fails to update or stays on an older build, follow
  [Agent Not Updating](UNIFIED_AGENT.md#agent-not-updating). On Windows,
  `Access is denied` or file-in-use staging errors require keeping endpoint
  protection and TLS verification enabled and updating in place with the
  **Agent Doctor** command rather than disabling security controls.
- If reinstalling an agent leaves remote commands or re-registration blocked by
  an older token, check the server warning for `bound_by_token_ids` and
  `bound_by_token_names` and revoke the conflicting token in **Settings →
  Security → API Access** instead of reinstalling again (see
  [Commands enabled but remote control blocked](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked)).
- On TrueNAS SCALE systems where `/tmp` and `/data` are mounted `noexec`, use
  [Agent install stops at the URL check on SCALE](TRUENAS.md#agent-install-stops-at-the-url-check-on-scale)
  rather than remounting system paths or moving `--state-dir` onto a pool.
- If Proxmox VE or PBS `/api/auto-register` requests pile up because agent
  hostnames do not resolve on the Pulse server, check the
  [Auto-Register endpoint rules](API.md#auto-register-public).
- For Pulse server updates rather than agent updates, open **Settings → System
  → Updates → Update History** to read the inline failure cause badge
  (including `Interrupted` when a restart or out-of-memory stop ended the run)
  and follow [Update History](AUTO_UPDATE.md#update-history).

#### A removed agent cannot report again

The agent log says that the host, Docker host or Kubernetes cluster
`had monitoring stopped at ... and cannot report again`. Someone removed it in
Pulse, and Pulse now refuses its reports so that it does not come straight back.

To bring it back, open **Settings → Infrastructure → Agent Doctor**
(`/settings/infrastructure/agent-doctor`), select the agent and choose **Allow
re-enrol**. It returns with its next report. If a host or Docker host is not
listed there, generate a new install command under **Install on a host** and run
it on that machine. An old token does not clear the block. A new token does not
clear it for a Kubernetes cluster: use **Allow re-enrol**. The block also ends by
itself 24 hours after the removal.

Some versions of the message name an **Allow reconnect** button. It is the same
control: the button is labelled **Allow re-enrol**.

If you meant to remove the agent, [uninstall it](UNIFIED_AGENT.md#uninstall) on
that machine so that it stops trying.

#### The agent download is refused

The installer refuses to install the file it downloaded and says one of these:

- `Downloaded file is not a valid linux ELF executable.` (or `macOS executable`)
- `Server did not provide checksum header; refusing install.`
- `Agent binary download did not include checksum header`

The file did not come from Pulse as expected. Usually the address leads to a
login page, a proxy error page or a cache, or the proxy removes the
`X-Checksum-Sha256` header.

1. Check the server address in the command. Use the address of Pulse itself, and
   include the port only once.
2. If a proxy adds its own sign-in, let the `/download/` and `/install.sh` paths
   through to Pulse without it, or use an address that reaches Pulse directly.
3. Make the proxy pass Pulse's response headers unchanged, then run the
   command again.

Do not install a file you downloaded by hand to get past the check.

#### The agent installer stops at a signature check

The installer ends with `Cryptographic signature verification failed for the
downloaded agent binary.` Look further up in its output for a line that starts
with `Installing binary to`.

**If that line is there**, the agent passed its check and the message is wrong.
The installer stopped later, while saving a copy of itself for uninstalling. This
happens in v6.12.0-beta.1, v6.11.0 and earlier, when Pulse has an HTTPS address
and was last updated from inside Pulse. The fix comes with v6.12.0.

1. Look for the machine in **Settings → Infrastructure**. If it is there and
   **Last seen** is recent, the agent works and you can leave it as it is.
2. If the machine is missing, or you used `--safe-profile-apply`, the install did
   not finish. Follow the
   [private-file installation](UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas)
   and add the same options. An installer that runs from a file does not need the
   step that failed.
3. To remove the agent later, download the installer from Pulse first, as in
   [Uninstall](UNIFIED_AGENT.md#uninstall).

**If that line is missing**, a file for the agent failed the check and nothing was
installed. Do not work around the check. Follow the steps in
[the agent download is refused](#the-agent-download-is-refused).

#### Proxmox registration did not finish

- **`Proxmox pve registration was not confirmed within ~30s. The agent keeps
  retrying in the background.`** The agent is installed. Wait a few minutes, then
  look for the node in **Settings → Infrastructure**. If it does not appear, read
  the [agent log](UNIFIED_AGENT.md#collect-agent-logs-safely) and see
  [auto-registration times out](UNIFIED_AGENT.md#proxmox-or-pbs-auto-registration-times-out-or-queues).
- **`Proxmox pve registration failed:`** followed by `this agent's token cannot
  create one`. Pulse has no connection for this node, and the agent's token may
  not add one. Generate a new command under **Settings → Infrastructure →
  Install on a host** and run it on that Proxmox host.

For a Proxmox Backup Server the messages say `pbs` instead of `pve`.

#### Removed Pulse server but `pulse-agent` still logs connection failures

Removing the Pulse server does not remove agent services installed on monitored
hosts. On a systemd host, stop and disable the orphaned service to halt retries:

```bash
sudo systemctl disable --now pulse-agent.service
```

If the Pulse server is still reachable, use its generated uninstall command so
the agent can deregister cleanly. If it is unreachable or the saved server URL
is missing, **stopping retries is not completed removal or credential
revocation**. Keep the agent's saved identity, credentials, connection files and
needed logs private and intact; do not reinstall, create a new token or delete
state to bypass a removal refusal. Temporary loss of connectivity does not
establish that the server is gone. Follow the
[saved-state removal guidance](UNIFIED_AGENT.md#uninstall) before local cleanup;
Unix credential-bearing removal needs confirmation from the same trusted Pulse
instance. The stop command above is for systemd, not Windows or other service
managers.

#### Filter Pulse's systemd journal by severity

Current systemd installs keep Pulse's log level as the journal priority. To see
only warnings and errors, take the systemd reader from
**Inspect Notification Logs** further down and replace its `journalctl` line
with this one:

```bash
journalctl -u pulse -p warning --since '15 minutes ago' --lines 200 --no-pager 2>&1 | head -c 262145
```

Keep the rest of that script: it sets the time and size limits. In Proxmox LXC,
run it inside the Pulse container, not on the Proxmox host. Use the actual
service name (`pulse-backend` on some older installs) and the time of the
original incident. The output is **not sanitised**. Follow
[log-sharing precautions](#inspect-notification-logs) before sharing any line.

The stored message remains JSON (`"level":"warn"`, for example), while
`PRIORITY` is available to `journalctl` and syslog forwarding. An empty filtered
read does not prove that no warning occurred: an older generated unit may store
all records at info priority. Use the [bounded unfiltered systemd reader](#inspect-notification-logs)
to retain the original incident evidence instead. An administrator can check
locally whether the service configuration contains `SyslogLevelPrefix=true` and
`PULSE_LOG_JOURNAL_LEVEL_PREFIX=true`; do not post the full unit or environment,
which can contain credentials. Do not reinstall or restart Pulse just to obtain
logs. Repair an older generated unit through the current signed installer at a
planned maintenance window, preserving the deployment's settings and data.

#### VMs show "-" for disk usage
- Start with [current, retained and unavailable disk readings](VM_DISK_MONITORING.md#current-retained-and-unavailable-disk-readings).
  A dash is not zero; a **Prior** number is not current free space. Clear numeric
  disk conditions to inspect missing readings, not to change collection or access.
  A filtered list or disk sort is not proof of complete monitoring.
- Check the guest-local service, current VM Options and the configured API
  token's read permissions. Schedule any setup change or restart outside backups.
- Do not run guest-agent probes during backup freeze/thaw. An OK backup task
  or an absent lock does not confirm thaw.
- See [VM Disk Monitoring](VM_DISK_MONITORING.md) for the passive host preflight;
  it does not verify a fresh disk poll. For an affected installation, follow
  the [manual backup precaution](VM_DISK_MONITORING.md#backup-safety) for your
  actual server deployment: **systemd or Docker/Compose**. A planned pause is
  **not incident recovery**, and stopping Pulse does not cancel a guest-agent
  request already issued. If an existing operation's state is unknown, do not
  start a backup on the strength of a stopped server or an elapsed wait.
- Keep Pulse stopped until the backup has ended and independent post-backup
  checks confirm **thaw, fresh successful workload writes to every filesystem
  covered by the backup, and workload liveness**. Use established safe checks,
  independent of Pulse and the QEMU Guest Agent; a console connection or a
  successful read alone is not enough. If any check fails or is unavailable,
  leave Pulse and its automatic updater paused and use the guest/platform's
  recovery procedure, not new probes, forced writes or another backup.
- After all checks pass, restore **only services and timers that were active
  before the pause**, following the deployment-specific precaution. Unknown
  pre-pause states are not permission to start them. **Pulse monitoring and
  alerts are unavailable while stopped**; arrange independent outage coverage.

#### Usage alert stays open after the reading falls

Start in **Alerts → Overview** with the affected incident, not an old email or
**Recent delivery activity**. Match the resource and metric; for guest disks,
match the filesystem too. Freeing space on one filesystem does not establish
recovery of another, a host storage pool or a separate backup-age alert.

Where the card supplies live metric details, read its evaluated value and
clear rule together:

- **Alert still open** means the evaluated value has fallen below the trigger
  but has not completed the clear rule. Usage rules have separate trigger and
  clear values: with a 90% trigger and 85% clear, 88% can still hold the alert.
  This is an example, not the saved rule for every resource. Check
  [threshold defaults and resource overrides](CONFIGURATION.md#metric-thresholds-off-and-inheritance).
- **Recovering** means the reading meets the clear level but the recovery delay
  is still being evaluated. Use the reported progress; elapsed wall-clock time
  alone does not prove that fresh eligible observations continued throughout.
  If the card says **averaged**, compare that evaluated value with the clear
  level, not only its **latest** sample or a different tool's instantaneous value.
- **No recent reading** is retained evidence, not a healthy zero or a completed
  recovery. The separate **Last reading at or above** value describes the
  previous breach, not current usage. Older versions or a restored incident
  may lack live detail; missing detail does not establish a current breach.

Starting in `v6.12.0` (not in `v6.10.0` or `v6.11.0`), when a host or Docker
agent's reporting lease expires, Pulse restarts pending metric alert runs and
active recovery windows so silence during a disconnect cannot satisfy a delay,
even when offline alerts are disabled. On Proxmox nodes, turning off node
offline alerts suppresses only offline tracking and alerts. Pulse still
evaluates online node CPU, memory, disk, and CPU temperature alerts, and clears
active node metric alerts and drops pending sustained-for runs when the node
goes offline or becomes unreachable. See
[wait before a CPU or memory alert fires](ALERTING.md#wait-before-a-cpu-or-memory-alert-fires)
for the exact rules.

Acknowledgement and snooze affect attention or notification delivery; they are
not required for a threshold alert to recover. A retained failed notification
can outlive its incident, so use [delivery recovery](#recover-retained-delivery-failures)
for that warning rather than changing the metric rule.

If fresh readings for the same resource remain within the displayed clear rule
but the incident does not recover, keep the original times, units, evaluated
value, clear rule and any reported progress with a locally reviewed screenshot
or excerpt. Unknown details are valid. Add only missing evidence to the
[existing report](#-getting-help); do not rerun a backup, create load, restart,
change thresholds, disable monitoring or retry notifications just to clear it.
Do not delete alert or queue data. A disappearing alert after a policy change
is not proof that the workload recovered.

#### Backup-age alerts were not evaluated

The **Pulse** warning “Backup-age alerts were not evaluated because recovery
data could not be read” means that Pulse could not complete that backup-age
check. It is a monitoring failure, **not evidence that a backup failed**.
Existing backup-age alerts are kept during the failed read; they are not a
fresh assessment, and the absence of a new age alert does not establish that
backups are current. A working connection or a visible backup row does not
prove that age evaluation completed.

Use the owning Proxmox/PBS installation's existing backup records and your
established backup checks while evaluation is unavailable. Compare the same
installation, guest type/ID, datastore, namespace and backup time; a matching
VMID in another installation is not the same guest. For a separate Coverage
disagreement, use the [backup health checks](PBS.md#backups-are-visible-but-coverage-says-unprotected).

Keep the warning's original time and message. On the actual Pulse server,
use the existing [bounded log reader](#inspect-notification-logs) for the
incident window, with the matching systemd or Docker deployment. The log
message **Failed to list recovery rollups for backup alerts** can identify a
failed evaluation read; a timeout does not by itself establish its cause.
A failed log read is unavailable, not an empty successful search. Share only
the running Pulse version, affected time window, warning and relevant manually
redacted error. Keep credentials, private paths/hostnames, full logs, API
responses and database files out of public reports.

**A disappearing warning alone is not recovery.** Disabling alerts or backup-age
checks, or setting both age thresholds to zero, can clear it without a
successful evaluation. Keep the intended policy unchanged and observe ordinary
polling; do not disable protection just to clear the warning. A successful age
evaluation still does not establish backup completeness, verification, restore
readiness or guest thaw.

Do not restart or reinstall Pulse, clear History, delete/prune backup records,
change database schema or increase timeouts just to diagnose this warning. Do
not run a new backup, verification, restore, live diagnostics or guest-agent
probe as a test. An OK backup task does not prove guest thaw; a frozen or
unresponsive guest needs the separate [backup safety procedure](VM_DISK_MONITORING.md#backup-safety),
including independent post-backup thaw, successful writes to every covered
filesystem and workload liveness before restoring only previously active
monitoring.

#### Backup health disagrees with PBS

A visible or Verified PBS backup is not the same reading as a workload's
Coverage posture. Use the [backup health checks](PBS.md#backups-are-visible-but-coverage-says-unprotected)
to compare one affected row's explanation, Job, History and Access with the
matching native PBS record. Do not run a new backup, restart or clear history
just to diagnose the disagreement.

For a fresh local PVE `vzdump` archive beside an old or Unprotected Coverage
row, use the [PVE Coverage comparison](RECOVERY.md#local-pve-backups-are-newer-than-coverage).
Compare the owning installation and archive without adding PBS, re-enrolling
nodes or changing stored history.

For a recent backup beside a failed or unknown **Task**, use
[task results and backup age](RECOVERY.md#backup-task-results-and-backup-age).
Expand the workload to inspect the task result and any task-order uncertainty;
a recent artifact does not cancel a task failure.

#### Replication jobs are Pending, stale or missing

**Proxmox → Replication** monitors storage replication between PVE nodes,
not PBS backups. A replication result does not establish backup coverage,
restore readiness or guest thaw. Use the owning Proxmox installation's
existing replication status while Pulse's reading is uncertain.

Start with **All** and clear the table's search. **No replication jobs match
current filters** is different from an empty inventory, a missing tab or
**Could not load replication jobs**. Record the actual message; a missing
row is not proof that Proxmox deleted the job.

| Observation in Pulse | What to compare | What it does not establish |
| --- | --- | --- |
| **Pending**, with current sync times | The same job's outcome, failures and error in Proxmox. Pulse can retain sync times without a usable outcome for its Healthy/Pending classification. | Pending alone does not prove a job is waiting or failed. A recent time, zero displayed failures or no displayed error alone does not prove success. |
| Old sync times or an overdue next sync | The same job's existing native last/next sync and outcome. Record whether actual sync times advance during ordinary polling. | A changing “ago” or “overdue” label reflects advancing server-anchored time, not evidence of a new poll. Ages and countdowns follow the Pulse server's clock, so a wrong clock on your computer does not make a sync look overdue. A Healthy pill does not establish current inventory or a running scheduler. |
| Empty inventory, missing tab or load error | Whether the expected jobs still exist in Proxmox, which Pulse connection owns them, and any displayed read error. | Missing or failed collection is unknown, not an empty healthy result. Correcting a status pill does not establish lifecycle or polling recovery. |

For one affected job, expand its row using the control beside **Guest**;
the details retain **Job**, **Route**, **Last sync**, **Next sync**, **Duration**
and **Failures** even when narrow layouts hide table columns. Compare the
owning installation, job/guest ID and source → target route with the existing
native Proxmox replication view. Similar names or VMIDs in separate
installations do not identify the same job. An unavailable native observation
can be reported as unavailable; do not force a sync to obtain one.

Treat **classification** and **stale or absent inventory after a lifecycle
change** as separate symptoms. If a previous restart restored data, keep that
observation and the now-working setup; do not repeat a restart, reboot or
update to reproduce it. One current row does not prove every job recovered.

For help, give the running Pulse/PVE versions, container image tag if relevant,
the original sequence and time, which symptoms remain, and one matching job's
Pulse versus native status, sync times, failures and redacted error. Include
any already-observed recovery, without recreating missing original evidence.
Use consistent placeholders for private installations, nodes and guest/job
identities so the route remains comparable. Do not share tokens, full API
responses, configuration, HAR exports or unredacted screenshots.

Do not restart or upgrade Pulse, reboot nodes, change schedules, disable/re-enable
jobs, recreate connections, widen token permissions or disable privilege
separation just to diagnose the table. Do not run a new sync, backup, restore,
live diagnostics or guest-agent probe as a test. A frozen or unresponsive
guest needs the separate [backup safety procedure](VM_DISK_MONITORING.md#backup-safety),
not these display checks.

#### Monitoring is mixed between Proxmox installations

Pulse is intended to monitor [multiple Proxmox installations](CONFIGURATION.md#multiple-proxmox-installations).
Separate installations can reuse native node names and VMIDs. A distinct
Pulse connection label or display name is not a repair for wrong attribution.

If adding a connection led to node errors on the wrong node, unavailable
backup status for overlapping VMIDs, or lost agent-backed Docker monitoring,
treat each as an unresolved symptom. One restored view does not establish
that the others recovered. Use **existing observations only**; if you already
repaired the setup, keep that working setup and the original sequence rather
than undoing the repair or repeating the addition.

| Affected reading | Safe comparison | What it does not prove |
| --- | --- | --- |
| Node errors | Compare the affected node and observation time with that installation's own Proxmox view. | A similar node name or a different Pulse label does not establish which installation owns the error. |
| Guest backup status | Compare one affected guest with the matching native Proxmox/PBS record: owning installation, guest type/VMID, datastore, namespace and backup time. Follow the [PBS evidence checks](PBS.md#backups-are-visible-but-coverage-says-unprotected) and distinguish [backup location from guest placement](RECOVERY.md#backup-location-and-guest-placement). | The same VMID or a visible backup from another installation does not establish protection for this guest. |
| Agent-backed Docker monitoring | In **Settings → Infrastructure → Agent Doctor**, inspect the affected host's existing **Last seen** and **Identity evidence**, including **Connection** and **Hostname** where available. Compare with the known Docker host, not a similar guest name. | Recent agent contact or a Healthy badge does not prove that the correct host's containers are visible or correctly attributed. Missing evidence is unknown, not proof that the agent stopped. |

While attribution is uncertain, use each installation's own Proxmox/PBS
views for node errors and backup status, and the Docker host's existing runtime
view for container status. Do not make backup, restore or workload changes
from a potentially misattributed Pulse reading.

For a report, give the running server/agent versions, the original sequence,
which of the three symptoms remain, and one affected pair's expected versus
displayed origin and observation times where available. Use **consistent
placeholders** such as `site-A`, `site-B`, `node-X` and `guest-100` across every
view; say explicitly when the native names or VMIDs are equal. Keep actual
addresses, hostnames, connection IDs and machine identities private. Do not
share a full Agent Doctor report, configuration, API response, HAR export,
token or unredacted screenshot. Unavailable original evidence can be reported
as unavailable; do not recreate the incident to obtain it.

Do not rename production nodes, change VMIDs or machine IDs, delete/re-add
connections, re-enrol agents, rotate tokens, restart services or clear History
just to diagnose this disagreement. Do not run live diagnostics, guest-agent
probes, a new backup or a restore as an identity test. An OK backup does not
prove thaw; a frozen or unresponsive guest needs the separate
[backup safety procedure](VM_DISK_MONITORING.md#backup-safety), not these display checks.

#### Temperature data missing
- Compare the affected host's active agent version, last report, sensor and
  observation time. A current server or another sensor's value is not evidence
  that this reading is available.
- Use the [bounded local reading check](TEMPERATURE_MONITORING.md#check-existing-linux-readings-safely)
  on the monitored host, not the Pulse container. Linux agents can use existing
  recognised CPU/SoC sysfs readings without `lm-sensors`; unavailable is not zero.
- A Proxmox cluster node without its own fresh agent reading can take node
  temperatures from another member's agent, which reads the peer over the
  cluster's existing root SSH keys. Check that reporting agent's log for a
  warning naming the peer and the reason (`authentication refused`, `timed out`
  or `connection failed`), then use
  [cluster peer sensor collection](TEMPERATURE_MONITORING.md#proxmox-cluster-peer-sensor-collection).
- If CPU temperatures appear but other motherboard, DIMM, NIC or fan sensors
  reported by the Linux agent (`sensors.native`) seem missing, starting in
  `v6.12.0` (not in `v6.10.0` or `v6.11.0`) check **Details → Hardware sensors**
  in a Proxmox node drawer or **Details → Machine/Host → Thermals** on a
  standalone machine or linked PBS host for chip-grouped sensor cards. For
  standalone machine temperature alert thresholds, check **Alerts → Thresholds →
  Machines** (**Machine Sensors**), where unconfigured sensors start **Off**.
  See [other Linux sensors and fan readings](TEMPERATURE_MONITORING.md#other-linux-sensors-and-fan-readings).
- Do not run automatic hardware detection, load drivers, reboot or loosen SSH
  restrictions merely to fill a temperature row. Retain output privately and
  follow the [platform-specific guide](TEMPERATURE_MONITORING.md) for any needed
  setup change during a maintenance window.

#### SMART data missing

Disk health and temperature come from `smartctl` on the machine that holds the
disks. Check there, not in the Pulse container:

- `smartmontools` is installed, and the agent runs as `root` or has permission to
  run `smartctl`. Without `smartctl` the agent skips disk health and reports
  everything else.
- On a NAS, `smartctl` may be outside the service's normal path. Set
  `PULSE_SMARTCTL_PATH` to its full path and restart the agent.
- **Standby** is not a fault. The agent does not wake a sleeping disk, so health
  and temperature return when the disk is next in use.
- The disk is not excluded with `--disk-exclude` or `PULSE_DISK_EXCLUDE`.
- A virtual disk inside a VM usually has no SMART data. Install the agent on the
  physical host instead.

See [S.M.A.R.T. disk health](UNIFIED_AGENT.md#smart-disk-health).

#### Sleeping hard drives keep waking up on Proxmox VE

Asking Proxmox for its disk list wakes hard drives that have spun down. Pulse
asks for that list while **Monitor physical disk health (SMART)** is on. The
Pulse Agent checks disks without waking them.

From `v6.12.0`, Pulse can read disks from the agent alone:

1. Install the agent on each Proxmox node whose disks you want to see. It needs
   [`smartctl`](UNIFIED_AGENT.md#smart-disk-health).
2. Open **Settings → Infrastructure** and choose **Manage** on the Proxmox VE
   connection.
3. Under **Advanced monitoring**, keep **Monitor physical disk health (SMART)**
   on and tick **Read disks only from Pulse Agent**. Save.

Nodes without an agent then show no physical disks. On earlier versions, choose a
longer time under **Poll every**. That makes the scans less frequent but does not
stop them.

**Run Diagnostics** follows the same settings: with that box ticked, or disk
monitoring off, it does not ask Proxmox for the disk list. If a drive still
wakes, another program on that machine may be reading it.

#### Container CPU differs from Docker or Podman stats

Pulse uses the runtime host's total CPU capacity; `docker stats` and
`podman stats` normally use 100% per logical CPU. Divide a per-CPU stats reading
by the **reported runtime host CPU count**, not the physical Proxmox host's
count when the engine runs inside a VM. Compare the same container and time
interval in **CPU History**, not just a rounded table label. A dash or missing
History is unavailable, not zero; an Active connection alone is not fresh CPU
evidence.

See [container CPU readings](DOCKER.md#container-cpu-readings) for worked
examples, rounding and alert limits, and a passive comparison. Do not restart
workloads, create CPU load or lower alert thresholds to test this.

#### Remove a Docker host that is gone for good

Open its offline alert in **Alerts → Overview** and choose **Remove host** in the
alert's menu (v6.13.0 and later). Pulse closes the host's alerts and removes it
from **Docker**. A host that is reporting again is not removed. If the host comes
back later, its agent may need to be installed again. If the machine is only
switched off, snooze the alert instead.

#### Docker hosts appearing/disappearing

Cloned hosts can share a **saved Pulse agent ID**, not just an OS machine ID.
The agent uses an explicit ID first, then its saved `agent-id` file, and derives
one from the machine only when neither is available. Changing a hostname, IP or
`/etc/machine-id` therefore does not necessarily change its Pulse identity.

Compare the affected hosts in **Agent Doctor** and inspect only their configured
`agent-id` files locally. Do not delete the OS machine ID, agent state or Pulse
history as a troubleshooting step. If a duplicate is confirmed, give only the
clone a stable, unique ID in its managed service or container configuration;
leave the original host unchanged. Follow
[Clone identity recovery](UNIFIED_AGENT.md#duplicate-agents) for the configuration
precedence, systemd example and checks after restart.

#### Guest memory is high but available memory is plentiful

A VM's hypervisor memory footprint is not the same as usable memory inside the
guest. Some Proxmox API readings include reclaimable cache or allocated memory;
a near-100% value alone does not establish guest pressure or a leak. Conversely,
a cache-heavy reading does not prove the guest is healthy. Keep an unresponsive
workload or genuine allocation failure separate from a misleading percentage.

For this reason Pulse sends no memory alert for a VM while its only reading may
include cache. To get memory alerts for that VM, set up the QEMU guest agent or
install a Pulse agent in it. A Windows VM keeps its alerts on the Proxmox
reading, because the QEMU guest agent has no better figure for it. Pulse knows
that a VM runs Windows only when the QEMU guest agent reports it.

**Alerts > Thresholds > Proxmox** names the VMs this affects. To get alerts on
the Proxmox reading for them anyway, turn on **Alert on Proxmox's reading**
there.

Compare **existing observations of the same guest, kernel and time**, with the
same units and memory allocation. The Proxmox node's available memory is not the
VM's available memory, and a single application's RSS is not total guest usage.
Do not sum process RSS to infer guest pressure: processes can share pages.

For History comparisons, keep each panel's stored time and qualification with
the value; a range endpoint, page refresh or today's live source does not date
a past reading. Use [History panel interpretation](METRICS_HISTORY.md#read-a-history-panel)
to distinguish a missing observation from zero, and stored data from fallback.

| Reading | What it describes | What it does not establish |
| --- | --- | --- |
| Linux `available` / `MemAvailable` | An estimate of memory usable for new allocations without swapping, including some reclaimable cache. | It is not just `free`, a guarantee of every allocation succeeding, or a reading for another guest. |
| Linux `free` and `buff/cache` | Unused pages and memory used for buffers/cache. Cache can be useful and partly reclaimable. | Low `free` alone is not pressure; not all cache is immediately reclaimable. |
| Proxmox status memory | The platform's selected footprint or estimate. The collection path matters. | A cache-inclusive or allocation-based percentage is not equivalent to cache-aware guest usage. |
| Application RSS | Resident pages for that process at that time. | It is not total guest usage, Pulse's heap size, or proof that no other process is under pressure. |
| Missing, retained or undated reading | Incomplete evidence, or an earlier observation. | Missing is not zero; a prior low value or a fresh page refresh is not current recovery. |

For a **same-guest, same-time** Linux example with **20 GiB total** and
**15.2 GiB available**, cache-aware usage is `(20 - 15.2) / 20 × 100 = 24%`.
Use the observed total, not a nominal configured limit, and do not mix GB with
GiB or kernel `kB` (1,024 bytes). This illustrates the distinction; it is not a
correction to apply blindly to another metric or evidence that an existing
Patrol finding has cleared. Do not subtract all `buff/cache` from total, or
substitute `free` for `available`.

Keep the running Pulse/agent and platform versions, collection path (platform
API, linked Pulse agent, or both), source and original observation time where
shown. A working agent reading does not prove that the API-only path recovered.
Unknown source, time or counters can be reported as unknown; existing screenshots
and the original sequence are enough to begin a report. Do not publish raw API
responses, full `/proc` output, configuration or private host names; review and
share only the relevant counters with consistent aliases.

[Memory metric Off](CONFIGURATION.md#metric-thresholds-off-and-inheritance)
disables that threshold rule only: it does not hide the reading, dismiss a
separate Patrol finding or establish recovery. Do not disable all monitoring or
change thresholds merely to make a comparison pass.

Use the guest's ordinary status if it is already available; do not run
Diagnostics, guest-agent probes or another Patrol run, install an agent, restart
the guest, drop caches or change memory limits just to obtain evidence or lower
the number. If the guest is frozen or unresponsive, stop these comparisons and
follow [backup safety](VM_DISK_MONITORING.md#backup-safety), not a memory probe.

#### Memory use keeps growing

For a monitored VM, start with [guest memory interpretation](#guest-memory-is-high-but-available-memory-is-plentiful);
the recipe below measures the **Pulse server process**, not a monitored guest.

A Proxmox LXC memory chart covers the container, not just Pulse. It can include
other processes and filesystem cache; Docker's displayed memory also uses its
own cache accounting. Neither is interchangeable with Pulse's resident memory
(RSS), a Go heap size, or virtual address space (`VSZ` / `VmSize`). A large
container reading alone does not establish a Pulse memory leak.

**A higher steady baseline is also worth reporting; continuing growth is not
required.** First distinguish what your existing readings show:

| Observation | What it establishes |
| --- | --- |
| Comparable Pulse process RSS settles at a higher level than before with an unchanged workload | A possible baseline regression, even if usage then stays flat. Keep the old and new versions, uptime and measurement scope; a plateau does not dismiss the increased requirement. |
| Comparable samples rise during one uninterrupted process run | Growth during that interval, not by itself a leak or its cause. Keep the same PID/start time, units, workload and collection settings. |
| A new process uses less memory shortly after an upgrade than an older process did after days | Different runs at different ages, not verified recovery or growth within one run. Startup and long-lived usage can differ. |

For example, **510 MiB after a week** and **420 MiB ten minutes into a new
process** cannot establish that steady-state memory improved. Use already
available readings at comparable uptimes and workloads if you have them;
otherwise keep the mismatch explicit. Do not restart, downgrade or change
retention, polling or enabled features to manufacture a comparison. A startup
CPU improvement is not evidence that the resident-memory baseline fell.

If the kernel stopped Pulse, [read the existing kill evidence](#after-a-memory-cgroup-kill)
instead of taking a new sample.

For a responsive **Linux systemd / Proxmox LXC** install, take this small,
read-only sample at a normally occurring high point. Run it **inside the Pulse
container** for LXC, not on the Proxmox host. Substitute the actual service name
(`pulse-backend` on older installs) in both `systemctl` calls. Use an account
already authorised to read these counters. The collector does not elevate
privileges or prompt; do not add `sudo` inside it. A failed read is unavailable,
not zero.

```bash
# systemd / Proxmox LXC: Pulse resident-memory sample
(
  set -eu
  command -v timeout >/dev/null 2>&1 || {
    printf 'Resident-memory sample unavailable: GNU timeout is required.\n' >&2; exit 1
  }
  if sample=$(timeout --signal=KILL 8s bash <<'PULSE_MEMORY_SAMPLE' 2>/dev/null
set -eu
date -u +'%Y-%m-%dT%H:%M:%SZ'
pid=$(systemctl show pulse --property=MainPID --value)
case "$pid" in
  ''|0|*[!0-9]*) printf 'No running Pulse PID; sample unavailable.\n' >&2; exit 1 ;;
esac
identity=$(TZ=UTC ps -p "$pid" -o pid=,lstart=)
if [ -z "$identity" ]; then
  printf 'Process identity unavailable.\n' >&2; exit 1
fi
counters=$(awk '
  $1 == "VmRSS:" || $1 == "RssAnon:" || $1 == "RssFile:" ||
  $1 == "RssShmem:" || $1 == "VmSwap:" {
    if (NF != 3 || $2 !~ /^[0-9]+$/ || $3 != "kB" || seen[$1]++) exit 1
    print; fields++
  }
  END { if (fields != 5) exit 1 }
' "/proc/$pid/status")
current_pid=$(systemctl show pulse --property=MainPID --value)
current_identity=$(TZ=UTC ps -p "$pid" -o pid=,lstart=)
if [ "$pid" != "$current_pid" ] || [ "$identity" != "$current_identity" ]; then
  printf 'Pulse changed during collection; discard this sample.\n' >&2; exit 1
fi
printf 'Pulse process (PID and UTC start): %s\n%s\n' "$identity" "$counters"
PULSE_MEMORY_SAMPLE
  ); then
    printf '%s\n' "$sample"
  else
    status=$?
    printf 'Resident-memory sample unavailable (exit %s); stop sampling.\n' "$status" >&2
    exit "$status"
  fi
)
```

The recipe requires GNU `timeout`: it gives the read-only sampling commands
eight seconds, then kills its own collection group, including readers that
ignore TERM. Waiting for the collection shell alone can leave a reader running
after it exits. This hard deadline does not stop or restart Pulse. A missing
utility, timeout or reader error means the sample is unavailable; keep the
failure, and do not remove the deadline or rerun it against an unresponsive
installation. No timestamp, process identity, counter or raw reader error is
printed unless every check succeeds; the failure reports only its exit status.

Linux labels these values `kB`, meaning 1,024 bytes; divide by 1,024 for MiB.
`VmRSS` is resident process memory, split into anonymous (`RssAnon`),
file-backed (`RssFile`) and shared-memory (`RssShmem`) pages. `VmSwap` is swapped
private anonymous memory, not additional resident memory or all container swap.
These counters are approximate and not an atomic snapshot; a nonzero
`RssFile` is not proof of a leak, and `RssAnon` is not specifically the Go heap.
Missing fields on an older kernel make this recipe fail rather than invent
values. If it fails or Pulse stops, retain that fact; do not loosen access
controls or keep retrying against an unresponsive installation.

Keep the sample time, PID/start time, running version, container memory limit,
fleet size, polling interval, enabled collectors/features and whether dashboards
were open. If safe, compare
another naturally occurring point with the **same PID and process start time**;
record any restart or upgrade as a different run, not evidence that the cause
was fixed. For Docker, the [bounded container statistics below](#excessive-cpu-writes-or-database-growth)
retain the container start time and memory usage but do not measure Pulse RSS;
do not assume its PID 1 is Pulse.

Do not restart Pulse, drop caches, force garbage collection, change memory limits
or delete history just to obtain a lower reading. If the container is near its
limit or the host is unresponsive, stop sampling and prioritise safe recovery.
Do not post a heap dump, profile, full `/proc` status or process command line:
they can contain private details. Share only these counters and the relevant
context after local review; existing screenshots remain useful if collection
is unsafe.

##### After a memory-cgroup kill

For LXC, check the Proxmox host's existing kernel log at the stop time. A
cgroup memory kill naming Pulse in the affected group confirms the stop.
A high peak or `oom` count alone does not. On cgroup v2, an `oom_kill`
increase counts kills in that group or its children, not necessarily Pulse.

Once Pulse is running again, open a resource that had stored readings before
the stop. In its [History chart](METRICS_HISTORY.md#read-a-history-panel), select
a short range that includes the restart. On its usual collection schedule,
look for a stored point dated after Pulse came back. If you can't see a new
point, collection for that resource is not yet verified. The dashboard opening
or showing its last value does not establish that collection resumed. Use normal
polling for this check. Do not restart again or run a test load.

Keep `memory.current`, `memory.peak` and `memory.max` together for the same
cgroup and note the peak's observation window. These are cgroup values, not
Pulse RSS. `max` means no finite limit at that level; a parent can still set
one. After a cgroup is recreated, its counters describe the new group, not
the one that stopped. A lower reading after Pulse restarts does not explain
the earlier peak or establish recovery.

If Pulse logged a memory limit at startup, use the line from the same run:

- `aligned Go memory limit with cgroup memory limit`: `cgroupLimitBytes` is
  the tightest limit Pulse could read from its cgroup and visible parents.
- `aligned Go memory limit with /proc/meminfo MemTotal`: `memoryLimitBytes`
  is the RAM reported where Pulse runs. In Proxmox LXC, the enforcing cgroup
  can be hidden from Pulse. The RAM reading can reflect the configured LXC
  limit, but it can also reflect host RAM. Compare it with the configured
  LXC limit or matching host cgroup evidence you already have.

In both cases `goMemLimitBytes` is the Go runtime's soft target, not a cap on
process RSS or total container memory. A missing line does not prove there
was no cap. An explicit `GOMEMLIMIT` takes precedence over automatic detection.

Share only the time, running version, scope, counts or byte values, and the
relevant kernel result with host names and paths removed. Do not restart
Pulse, change its limit or collect a profile just to fill a gap.

#### Excessive CPU, writes or database growth

First distinguish **Pulse server activity**, agent activity and total host or
storage-device activity. A database's size is retained space, not the number of
bytes written: repeated updates can produce high writes without growing the file.
Keep the original running version, uptime, measurement time and workload before
changing anything. A different binary can migrate persistent data; switching
back to an older version does not make that data a clean older-version baseline.

- For CPU, record the measuring tool, allocated CPUs or container quota and
  whether its percentage represents one core or the whole allocation. A `ps`
  `%CPU` value is an average since process start, not a recent sampling window.
- Note fleet size, polling interval and whether Pulse dashboards are open. If
  safe, close all Pulse tabs and compare another equal-length window, without
  restarting the server or changing polling. A decrease narrows the workload;
  it does not establish the cause or prove monitoring is healthy.
- If the host is unresponsive or storage is nearly full, do not prolong the
  failure to collect a benchmark. Keep existing observations and report the
  interruption instead. Do not enable Debug or repeatedly export diagnostics
  merely to measure performance; those actions add work and can change the result.

For a responsive **Linux systemd / Proxmox LXC** install, the following reads
two process-I/O samples, waiting 60 seconds between them. Run it inside the
Pulse container for LXC, not on the Proxmox host. Substitute the actual service
name (`pulse-backend` on some older installs) in both `systemctl` calls. Use an
account already permitted to read the process counters. The collector does not
elevate privileges or prompt: an unprivileged deadline cannot reliably stop a
privileged reader. If access is denied, stop rather than changing privileges
to make it pass; no service restart or database access is needed.

```bash
# systemd / Proxmox LXC: bounded process-write samples
(
  set -eu
  command -v timeout >/dev/null 2>&1 || {
    printf 'Write samples unavailable: GNU timeout is required.\n' >&2; exit 1
  }
  if samples=$(timeout --signal=KILL 80s bash <<'PULSE_WRITE_SAMPLES' 2>/dev/null
set -eu
read_sample() {
  set -eu
  pid=$(systemctl show pulse --property=MainPID --value)
  case "$pid" in
    ''|0|*[!0-9]*) exit 1 ;;
  esac
  identity=$(TZ=UTC ps -p "$pid" -o pid=,lstart=)
  [ -n "$identity" ] || exit 1
  start_ticks=$(awk '
    { sub(/^.*\) /, ""); if ($20 !~ /^[0-9]+$/) exit 1; print $20; found++ }
    END { if (found != 1) exit 1 }
  ' "/proc/$pid/stat")
  timestamp=$(date -u +'%Y-%m-%dT%H:%M:%SZ')
  counters=$(awk '
    $1 == "write_bytes:" || $1 == "cancelled_write_bytes:" {
      if (NF != 2 || $2 !~ /^[0-9]+$/ || seen[$1]++) exit 1
      print; fields++
    }
    END { if (fields != 2) exit 1 }
  ' "/proc/$pid/io")
  current_pid=$(systemctl show pulse --property=MainPID --value)
  current_identity=$(TZ=UTC ps -p "$pid" -o pid=,lstart=)
  current_ticks=$(awk '
    { sub(/^.*\) /, ""); if ($20 !~ /^[0-9]+$/) exit 1; print $20; found++ }
    END { if (found != 1) exit 1 }
  ' "/proc/$pid/stat")
  [ "$pid" = "$current_pid" ] && [ "$identity" = "$current_identity" ] &&
    [ "$start_ticks" = "$current_ticks" ] || exit 1
  printf 'Identity: %s; start ticks=%s\nSample UTC: %s\n%s\n' \
    "$identity" "$start_ticks" "$timestamp" "$counters"
}
first=$(read_sample)
sleep 60
second=$(read_sample)
[ "${first%%$'\n'*}" = "${second%%$'\n'*}" ] || exit 1
printf '%s\n\n%s\n' "$first" "$second"
PULSE_WRITE_SAMPLES
  ); then
    printf '%s\n' "$samples"
  else
    status=$?
    printf 'Write samples unavailable (exit %s); no complete pair. Stop sampling.\n' "$status" >&2
    exit "$status"
  fi
)
```

Each recipe requires **GNU `timeout`** and limits the complete two-sample
collection, including the 60-second wait, to 80 seconds. At the deadline it
kills its own read-only collection group, including readers that ignore TERM,
not Pulse or Docker. This deliberate hard stop prevents a reader surviving after
the collection shell exits. A missing utility, permission failure, timeout or changed identity
makes the pair unavailable; no partial identity, counter or raw reader error is
printed, and there is no unbounded fallback. Stop sampling on failure rather
than removing the deadline or retrying against an unresponsive installation.

The process recipe checks the same PID and process start time before and after
each read and across both samples. Linux start ticks also distinguish PID reuse
within one displayed second. These checks do not make the counters atomic.
Compare `write_bytes` only when no restart occurred and the counter did not decrease. Divide the
byte difference by the **actual elapsed seconds**. This is storage-accounted
process I/O, not filesystem growth or physical SSD wear; cancelled writes and
background writeback can differ from device measurements. Keep
`cancelled_write_bytes` alongside it, not as proof of bytes reaching the drive.
An extrapolated GB/day rate is a projection of that short window, not a measured
day's total. Preserve the window and units with the result.

For **Docker / Compose**, run this on the Docker host, replacing `pulse` with
the running container name. It reads only the start time and selected statistics,
not the container environment or configuration. Each stats call targets the
full container ID, not a reusable name. The name must still resolve to the same
running ID, start time and restart count after the read and across both samples;
a replacement, restart or stopped container makes the pair unavailable.

```bash
# Docker: bounded container statistics
(
  set -eu
  command -v timeout >/dev/null 2>&1 || {
    printf 'Container samples unavailable: GNU timeout is required.\n' >&2; exit 1
  }
  if samples=$(timeout --signal=KILL 80s bash <<'PULSE_CONTAINER_SAMPLES' 2>/dev/null
set -eu
read_sample() {
  set -eu
  identity=$(docker inspect --type container --format \
    '{{.Id}} {{.State.StartedAt}} {{.State.Running}} {{.RestartCount}}' pulse)
  case "$identity" in *$'\n'*) exit 1 ;; esac
  read -r id started running restarts extra <<< "$identity"
  [ "${#id}" -eq 64 ] && [ "$running" = true ] && [ -z "$extra" ] || exit 1
  case "$id" in *[!0-9a-f]*) exit 1 ;; esac
  case "$started" in 0001-*) exit 1 ;; ????-??-??T??:??:??*Z) ;; *) exit 1 ;; esac
  case "$restarts" in ''|*[!0-9]*) exit 1 ;; esac
  timestamp=$(date -u +'%Y-%m-%dT%H:%M:%SZ')
  stats=$(docker stats --no-stream --format \
    'CPU={{.CPUPerc}} Memory={{.MemUsage}} BlockIO={{.BlockIO}}' "$id")
  case "$stats" in
    *$'\n'*) exit 1 ;;
    CPU=*%\ Memory=*\ /\ *\ BlockIO=*\ /\ *) ;;
    *) exit 1 ;;
  esac
  cpu=${stats%% *}
  [[ "${cpu#CPU=}" =~ ^[0-9]+([.][0-9]+)?%$ ]] || exit 1
  case "$stats" in *--*) exit 1 ;; esac
  current_identity=$(docker inspect --type container --format \
    '{{.Id}} {{.State.StartedAt}} {{.State.Running}} {{.RestartCount}}' pulse)
  [ "$identity" = "$current_identity" ] || exit 1
  printf 'Identity: %s\nSample UTC: %s\n%s\n' "$identity" "$timestamp" "$stats"
}
first=$(read_sample)
sleep 60
second=$(read_sample)
[ "${first%%$'\n'*}" = "${second%%$'\n'*}" ] || exit 1
printf '%s\n\n%s\n' "$first" "$second"
PULSE_CONTAINER_SAMPLES
  ); then
    printf '%s\n' "$samples"
  else
    status=$?
    printf 'Container samples unavailable (exit %s); no complete pair. Stop sampling.\n' "$status" >&2
    exit "$status"
  fi
)
```

Docker **BlockIO** is cumulative read / write activity, not bytes per second;
compare its write side only across the same uninterrupted container run. Its
displayed units are rounded. Container, process and whole-device counters have
different scopes and must not be added together or compared as interchangeable
measurements. A failed, denied or empty read is unavailable, not zero activity.

For supported write-rate controls and storage health, see
[Disk Write Tuning](METRICS_HISTORY.md#advanced-disk-write-tuning)
(`PULSE_METRICS_ROLLUP_INTERVAL` to lengthen aggregation rollups, and the
storage-lifetime boundaries for `PULSE_METRICS_DB_PATH`),
[Persistence Health and Stall Detection](METRICS_HISTORY.md#persistence-health-and-stall-detection),
and [Store Health Stats](METRICS_HISTORY.md#store-health-stats-apimetrics-storestats)
(`GET /api/metrics-store/stats` for `writeStalled`, `consecutiveWriteErrors`,
and `droppedBatches` if a `metrics-persistence` alert appears). Starting in
`v6.11.0` builds, primary-key ordered `metrics.db` flush batches and incremental
auto-vacuum reduce SQLite WAL write amplification and reclaim freed pages
without manual `VACUUM`. Starting in `v6.12.0` builds (not in `v6.10.0` or
`v6.11.0`), Pulse also skips unchanged 1-minute SQLite active-alert checkpoints,
idle alerts-directory `fsync` calls, and unchanged 5-minute JSON-fallback
`alert-history.json` rewrites.

Keep persistent data on durable storage. Do not delete or truncate history,
incident, queue or audit files, remove database indexes, or move the data
directory to tmpfs as a diagnostic workaround. These actions can lose evidence
or protections without fixing the writer. Do not post databases, profiles, full
`/proc` dumps, container configuration or raw environments. Share only the bounded
measurements, workload, versions and a relevant manually redacted error; follow
[Getting Help](#-getting-help) for any additional evidence.

### Notifications

#### No alert when Pulse, power or internet goes down

Pulse cannot send a notification while its host is stopped or its outbound
network is unavailable. A local delivery-health warning is not an external
outage detector, and a successful **Send test** does not prove outage coverage.

- In **Alerts → Notifications → External watchdog**, configure a
  Healthchecks-compatible **success ping URL** and save the configuration.
  Keep the URL secret; do not include it in screenshots or support reports.
- Run the watchdog outside the failure you want to detect. Another machine on
  the same power supply or internet connection does not cover a whole-site
  outage. Its notification destination must also remain reachable independently
  of that site.
- At the watchdog, configure a one-minute period and a three-minute grace
  period, and enable its notification integration. Pulse sends a heartbeat
  every minute and a `/fail` signal if its monitoring loop stalls. For
  Healthchecks simple schedules, a missing heartbeat becomes down after
  **period plus grace**: approximately four minutes after the last success,
  not three. Recipient delivery can take longer. See
  [Healthchecks timing and notification concepts](https://healthchecks.io/docs/).
- Verify in an authorised test environment: confirm incoming heartbeats at
  the watchdog, stop the test Pulse instance, and check that the intended
  recipient actually receives the external alert. Restore Pulse and verify
  heartbeat recovery. Test loss of internet separately if you need that
  coverage; a stopped-process test does not prove it.
- To retire the check, pause or remove it at the watchdog too. Clearing the
  URL in Pulse stops its signals but does not pause the remote check.

A healthy heartbeat indicates Pulse monitoring-loop progress, not successful
delivery of every resource alert or external reachability of your services.
Continue checking delivery activity for destination failures.

#### Test succeeds but real alerts are missing

A test sends directly to its destination: it skips the persistent delivery queue
and is not listed in **Recent delivery activity**. It does not prove that a real
alert was generated, routed or delivered to the intended recipient.

- Open **Alerts → Notifications**. If **Notifications are paused** is shown,
  configured destinations and a successful test do not enable real delivery.
  Turn delivery on there only when you intend to send alerts. If you cannot see
  the **Notifications** tab, your account may not change notification settings:
  ask an administrator with notification settings access to review delivery
  activity. See [who can change alert settings](ALERTING.md#read-delivery-health-and-status-banners).
- Check the affected alert, the destination's **Enabled** state and
  [minimum severity and tag filters](CONFIGURATION.md#destination-severity-and-tag-routing).
  Both must match: an empty tag filter does not bypass minimum severity, and
  critical severity does not bypass a nonempty tag filter. Review the [quiet-hours schedule](CONFIGURATION.md#quiet-hours-and-notification-holds)
  and [acknowledgement or snooze](CONFIGURATION.md#acknowledge-and-snooze-existing-alerts),
  plus any mute or maintenance policy, before treating an absent attempt as a
  transport failure. In **Alerts → Overview**, use **Show acknowledged** to find
  hidden incidents; **Resume** ends a snooze but does not remove acknowledgement.
- For a missing repeat or all-clear, review [alert reminders and recovery notifications](CONFIGURATION.md#alert-reminders-and-recovery-notifications).
  Cooldown off stops ordinary reminders for the same occurrence; it does not
  mean unlimited repeats. Recovery messages require eligible prior firing
  delivery to that destination. Their absence does not establish whether the
  workload recovered: check fresh readings and the incident state separately.
- Use **Recent delivery activity** to correlate the original alert, destination
  and absolute timestamp, including plain-language suppression and
  held-notification reasons (also shown in **Alerts → Overview**). An empty window
  is not proof of healthy delivery; an **unavailable** read is not an empty log.
  Do not create an outage or repeat a notification storm to populate it.
- If a change to **Thresholds**, **Schedule → Quiet hours**, or enabled
  **Notifications** destinations does not take effect, check the unsaved-changes
  bar: pre-save validation shows the blocking error with a one-click **Open**
  jump button to the affected tab and card, and a server save failure keeps a
  dismissible error banner that distinguishes a partial save (**Thresholds and
  schedule were saved, but notification destinations failed to save**) from a
  full save failure.
- For escalation levels that never fire, open **Alerts → Schedule → Alert
  escalation**. Each level flags disabled or removed destinations inline with
  one-click **Use enabled destinations**, **Remove unavailable**, and **Open
  Notifications** actions so broken targets can be repaired directly. See
  [control reminders and handle an incident](ALERTING.md#control-reminders-and-handle-an-incident).
- To test real firing and recovery routing through the persistent queue without
  waiting for an outage, expand **Delivery rehearsal** in **Alerts →
  Notifications**. Failing rows show inline failure categories, **Not retried**,
  **Disabled**, and **Removed** badges, **Open settings** links, and a
  **Recovery delivery** summary. See
  [rehearse the saved delivery path](ALERTING.md#rehearse-the-saved-delivery-path).

#### Recover retained delivery failures

Open **Alerts → Notifications**. Pulse is still trying deliveries marked
**Retrying**. A **Not retried** row means Pulse stopped after one attempt.
Authentication, configuration, rejected, and TLS failures stop automatic
retries as soon as they are classified, even with attempts left.
Waiting will not resend these messages.

For other causes, when a later real alert or recovery reaches the same unchanged
destination, Pulse resends up to 25 stopped deliveries from the last 24 hours,
once each. A **Test** does not start this.

1. Select a cause to filter **Recent delivery activity**. **Failures & retries**
   (**Failures** on phones) puts current failures first. Use **All** for the
   full history, newest first, or choose a name from **All destinations**.
2. Read the first fix. **Technical details** holds the error and any repeated
   advice. Failed rows for existing destinations include **Open settings**.
   **Disabled** and **Removed** badges mark destinations that are turned off
   or deleted.
3. Open **Delivery details** for counts, retention and the causes that stop
   retries. See [delivery health](ALERTING.md#read-delivery-health-and-status-banners)
   and [webhook retry limits](WEBHOOKS.md#retries-and-retained-failures).

**Recent delivery activity** masks recognised credentials in URLs, **not all
private information**. Older records and other error sources can still include
email addresses, private destinations or credentials echoed outside a URL;
alert identifiers and resource names can also identify your infrastructure.
Withheld webhook response text is intentional, not a reason to collect it again;
see [withheld-response guidance](#webhook-response-body-is-withheld).
Keep full entries, copied responses and screenshots private.
A `REDACTED` marker does not make the rest
safe to share. For a public report, extract only the relevant timestamp,
delivery method, failure class, HTTP status or SMTP error code and a manually
redacted error. See [notification log precautions](#inspect-notification-logs).

Completed attempts remain for 7 days and dead-letter attempts for 30 days.
Start with the failure class and timestamp:

| Failure | Check before retrying |
| --- | --- |
| Authentication | Destination credentials and account permissions, locally; never post them. |
| Rate limited | Provider limits and delivery volume; repeated tests or retries can make this worse. |
| Connectivity | DNS, firewall, proxy and reachability from the Pulse server, not just your browser. |
| TLS | Certificate trust, expiry and hostname matching; do not disable verification to diagnose it. |
| Configuration / rejected | Enabled destination, required fields and the provider's endpoint or payload requirements. |
| Server error | Destination service status and a relevant, bounded local error excerpt. |
| Delivery unconfirmed | Whether the message arrived. The receiver may have accepted it before the reply was lost. |

Save the corrected destination settings and send one test; check receipt at the
intended destination. **Retained deliveries keep the destination settings saved
when they were queued.** Editing a URL, recipient, credential, header or template
does not replace that saved configuration. A test uses the edited settings;
retrying an old delivery can still use the old endpoint or credential and fail
again. If the old destination must no longer receive data, disable it rather
than relying on a URL edit to redirect queued work. This is not a recall of
requests already sent; see the [pause and cancellation limits](#pause-and-cancellation-limits).

Check the count before confirming. Filters do not limit either action.

- **Retry** (Retry retained deliveries) retries all stopped deliveries with
  their original settings. Use it only if the original settings still apply.
  A destination that accepted an earlier attempt may receive a duplicate.
  Check for the message and any provider limits first. If unsure, leave
  the failures in place. Never use Retry to test a settings change. A
  successful test does not itself retry the failed deliveries.
- **Dismiss** (Dismiss retained failures) clears the stopped deliveries and
  keeps their history. Other retries continue and the warning stays open
  while they still need attention. Do not delete `notification_queue.db`
  or audit data to clear a warning.

The queue is shared across the instance. Both actions require an instance
administrator or an API token with `settings:write` or `*`. Read-only sessions
hide both actions. Organization-scoped managers can still inspect delivery
health and **Recent delivery activity**. If you cannot open Notifications,
ask an administrator to check delivery activity.

If `notification_queue.db` itself is damaged, for example after a power cut,
Pulse sets it aside at startup as `notification_queue.db.damaged-` followed by
the date, starts a new queue and writes this to its log. Alerts go out again
from then on. An alert that is still open can be sent once more, and one that
was sent before the damage may end without a recovery message. The damaged file
can hold passwords and tokens, so delete it when you no longer need it.

#### Pause and cancellation limits

Turning off the global **Send notifications** switch on the Alerts overview holds
deliveries. Monitoring continues and nothing is sent. When you turn delivery back
on, each alert that is still open and was not sent yet is sent once. Alerts that
started and cleared while delivery was off are not sent. If an alert was sent before
and cleared while delivery was off, its recovery message goes to the destinations
that got the alert. Retained terminal failures are separate: pausing does
not dismiss them or repair their saved destination settings.

Disabling or removing an individual destination prevents a queued delivery that
sees that policy from sending. A policy-skipped item is cancelled, not a
successful provider delivery, and **Retry retained deliveries** does not replay
cancelled items. Re-enabling a destination is not proof of catch-up or receipt.
For a scheduled quiet period, use [Quiet hours](CONFIGURATION.md#quiet-hours-and-notification-holds)
instead, reviewing its critical-alert exceptions and later re-evaluation; it
still does not guarantee that every held message will be sent.

**Pause, disable and removal do not guarantee cancellation of a request already
in flight.** The receiver may accept it after the settings change. Neither a
paused banner nor a cancelled queue row proves that the destination received no
data, and Pulse cannot recall a message or delete the receiver's copy. Reconcile
the original time with **Recent delivery activity** and the receiver's existing
record, keeping both private; do not send another Test or replay a queue to
check containment. If a destination credential was exposed, revoke it with
the provider too: editing its URL or turning delivery off is not credential
revocation and cannot undo an earlier disclosure.

#### Pulse cannot save delivery records

**Alerts → Notifications** can show one of these instead of the delivery counts:

- **Pulse cannot save delivery records**: check free disk space and write
  permissions on the Pulse data directory, then refresh.
- **Delivery paused** (`Pulse cannot verify active alerts or save delivery
  records.`): make the same checks and read the server log.
- `Pulse cannot prepare saved notification delivery records.`: check storage and
  the server log, then restart Pulse. Until then, new notifications are not
  queued.
- `Pulse could not load saved notification settings.`: restore a configuration
  backup and restart Pulse. New notifications are not queued here either.

Do not delete `notification_queue.db` to clear these messages.

#### Emails not sending

Follow [retained-failure recovery](#recover-retained-delivery-failures) first.
Check SMTP host, port, sender, recipients, authentication and TLS settings in
**Alerts → Notifications** against your provider's requirements (some providers
require an app password). Keep passwords in the settings form, not a diagnostic
command or report. If the delivery error is insufficient, inspect
[bounded notification logs](#inspect-notification-logs) locally.

- **`SMTP auth failed`**: the user name or password was refused. Many providers
  need an app password instead of your normal one.
- **`STARTTLS failed`, `TLS dial failed` or `first record does not look like a
  TLS handshake`**: the security mode and port do not match. Use **STARTTLS**
  with port 587, or **TLS/SSL** with port 465.
  If the same error also mentions `x509` or `certificate`, the mode is right but
  Pulse does not trust the mail server's certificate. Check its expiry date and
  that the **SMTP server** name matches the certificate.
- **`TCP dial failed`**: Pulse cannot reach the mail server. Check the host name,
  the port and whether your provider blocks outgoing mail.
- **`RCPT TO failed`**: the mail server refused a recipient. Check the address
  and whether the server lets this sender relay.
- **`MAIL FROM failed`** (**Sender refused**): use a **From** address that the
  mail server allows for this account.
- **`SMTP authentication mechanisms: none are supported (PLAIN, LOGIN)`**: the
  mail server offers only sign-in methods that Pulse does not have. Enable PLAIN
  or LOGIN there, or use another mail server.

Starting in `v6.12.0`, Pulse introduces itself in `EHLO` with a valid ASCII
FQDN (preferring the host's FQDN, then the configured **From** address domain,
then `pulse.local`), emits a unique RFC 5322 `Message-ID` on the **From**
address domain (or on that FQDN when the **From** domain is not a valid FQDN),
and recognises legacy `AUTH=LOGIN` and `AUTH=PLAIN` server advertisements. On
`v6.11.0` and earlier, strict mail relays can reject `EHLO localhost`, a
non-FQDN `Message-ID`, or legacy `AUTH=` lines (for example with SMTP `504` or
`550`). Even on `v6.12.0+`, setting a **From** address with a real domain
supplies a valid FQDN when Pulse runs inside a Docker or LXC container whose
hostname is not an FQDN.

#### Webhooks failing

Follow [retained-failure recovery](#recover-retained-delivery-failures) first.
Use the failure class and HTTP status to check the provider's endpoint and
payload requirements. Verify reachability from the Pulse server.

- **`webhook URL resolves to private IP`** or **`webhook URLs pointing to localhost are not allowed`**: Pulse
  blocks internal addresses so that a webhook cannot reach your private services
  by mistake. If the receiver is yours, add only its address to **Allowed
  Private IP Ranges for Webhooks** under **Settings → System → Network →
  Webhook Security**. Do not broadly weaken network or TLS controls just to make
  a test pass.
- **`webhook URLs pointing to cloud metadata services are not allowed`** (or
  `link-local addresses`): these stay blocked whatever the list contains.
- **`failed to resolve webhook hostname`**: the Pulse server cannot look up that
  name. Fix DNS on the server or in its container.
- **`notification redirects must stay on the configured origin`** or
  **`redirect that would drop the message`**: the address redirects, often from
  `http://` to `https://` or to a login page. Save the final URL instead. See
  [what each failure cause means](ALERTING.md#what-each-failure-cause-means).

Starting in `v6.12.0`, Pulse automatically fits **Discord**, **Pushover**,
**Slack**, **PagerDuty**, and **ntfy** payloads to provider limits before
sending, including Slack Block Kit block, field, context, and text caps and
PagerDuty Events API v2 `summary`, `source`, `dedup_key`, and `links` rules
(with deterministic `dedup_key` shortening across trigger and resolve, and
omitting empty `AlertURL` links). Oversized grouped Slack and PagerDuty batches
keep whole entries and end with `… and K more not shown`. Built-in and custom
**ntfy** bodies are fitted to valid UTF-8 within ntfy's 4,096-byte
`message-size-limit` before signing so large grouped firing or recovery batches
do not arrive as `attachment.txt` or fail with HTTP 400 on servers without an
attachment cache. See [ntfy message size limit](WEBHOOKS.md#ntfy-message-size-limit)
and [Webhooks](WEBHOOKS.md) for provider-specific setup and limits.

Prefer the redacted delivery error over raw provider response bodies. A provider
can echo credentials or private content in its response, so do not post it
wholesale or enable debug logging just to collect it. If needed, inspect
[bounded notification logs](#inspect-notification-logs) and share only the
consequential, manually redacted error.

#### Webhook response body is withheld

`response body withheld`, `details withheld` and **Response body withheld**
are deliberate privacy messages, not the receiver's explanation of a failure.
Alert-webhook receivers can echo tokens, alert content or private provider data
in their replies. Pulse discards that response text instead of copying it into
delivery errors, logs or a Test result. Do not enable Debug, capture raw traffic,
weaken a safeguard or send another Test or queue retry to recover the text.

Use the original timestamp, destination type, failure class and HTTP status
from **Recent delivery activity**. An HTTP rejection still matters when its
body is withheld; withholding alone does not mean that delivery failed.
For example, HTTP 429 is still rate limiting, not missing diagnostic data.
If the error says **failed to read response body**, reading the reply failed:
the receiver may already have accepted the request, so retrying can duplicate
it. Neither HTTP 2xx nor a completed Test proves receipt at the intended
destination or the success of queued alert delivery.

A Test summary such as `Response body withheld (128 bytes read)` records only
how much Pulse read, not the response's contents or total size. **read incomplete**
means the read failed; **read limit reached** means it reached the **1 MiB** cap,
not proof that the response exceeded that cap. A complete empty reply may have
no summary. These are not byte counts of the alert Pulse sent.

If provider-specific detail is consequential, review the receiver's existing
record locally using its normal authorised access. Share only the relevant
error code or manually redacted explanation, not response bodies, headers,
payloads or credentials. Unknown receipt remains unknown; do not replay the
request to create evidence. Older logs and retained delivery errors are **not
retroactively scrubbed**, and this safeguard does not sanitise every other error
or export. Keep those private and follow the
[log and export precautions](#inspect-notification-logs).

#### Telegram Test works but real alerts say "message text is empty"

**From stable v6.6.0:** The built-in Telegram template (no custom template)
supplies `Content-Type: application/json` for real alerts as well as Test.
Keep your settings unchanged for this error. Check whether the next normally
occurring alert reaches the intended chat and compare its timestamp with
**Recent delivery activity**.

**On releases without that fix:** A blank or incorrect saved `Content-Type`
can make Telegram ignore the JSON body even when Test works. The HTTP 400
error does not by itself prove that Pulse omitted the `text` field. In
**Alerts → Notifications**, edit the Telegram destination. Under **Custom
headers**, set one static `Content-Type` header to `application/json` and remove
any conflicting duplicate, including differently capitalised names. Save,
leaving the bot URL, `chat_id`, template and grouping settings unchanged.

The webhook log can say `grouped` for one alert even when Smart grouping is
off. Check the next ordinary delivery; do not induce an alert or retry the
old rejected batch. A settings edit does not change
[retained delivery failures](#recover-retained-delivery-failures).

For a custom template, check its JSON and required Telegram fields locally
instead of assuming this built-in-template workaround applies. If reporting a
continuing failure, share only the version, redacted delivery error, timestamp
and whether a custom template is used. Keep the bot URL/token, chat ID and full
notification configuration private.

### TrueNAS

#### "TrueNAS service unavailable"

The exact `truenas_unavailable` error (HTTP **500** or **503**) concerns Pulse's
connection-management handler or configuration persistence, not proof of an
appliance outage or an invalid TrueNAS API key. Keep the existing request's
status/code and time, then inspect a bounded Pulse log excerpt locally. Do not
rotate the key, recreate the connection or weaken TLS verification to clear it.

Follow [TrueNAS error diagnosis](TRUENAS.md#truenas-service-unavailable) to
separate this from an explicitly disabled integration or a failed live test.
For missing or stale readings, use the [polling checks](TRUENAS.md#stale-truenas-data);
a successful **Test Connection** does not prove collection has recovered.

#### TrueNAS pools/datasets not appearing
- TrueNAS data appears in the unified resource model and may take one configured
  polling cycle (60 seconds by default) to appear.
- Open **TrueNAS → Overview** for the appliance, **TrueNAS → Storage**
  (`/truenas/storage`) for pools, datasets and disks, and **TrueNAS → Protection**
  (`/truenas/protection`) for snapshots and replication. These are tabs within
  TrueNAS, not separate top-level Storage or Recovery pages.
- For data that stops refreshing, check whether **TrueNAS → Storage**,
  **Services**, **Apps**, **VMs**, or **Shares** shows a collection-failure
  banner (`Some TrueNAS ... collections failed.`) or a staleness banner
  (`Some TrueNAS ... readings are stale.`), each with a live-ticking
  `Last TrueNAS reading: ...` detail line, and follow the
  [TrueNAS polling checks](TRUENAS.md#stale-truenas-data)
  before testing or restarting. A stale badge is not proof of an invalid key,
  and a successful connection test is not proof that collection has recovered.

### Navigation (v6)

#### Old bookmarks don't work

Current Pulse uses platform navigation. `/proxmox`, `/docker` and `/kubernetes`
are supported; do not replace them with the retired task-based routes.
Open Pulse at its base URL and use the menu to find the relevant page:

| Menu | Entry route |
| --- | --- |
| Proxmox | `/proxmox/overview` |
| Docker | `/docker/overview` |
| Kubernetes | `/kubernetes/overview` |
| TrueNAS | `/truenas/overview` |
| vSphere | `/vmware/overview` |
| Machines | `/standalone/machines` |

The short-lived top-level `/workloads`, `/storage` and `/recovery` layout is
retired, and those addresses show **Page not found**. `/infrastructure` now opens the default workspace, not the former
unified host page. For old `/hosts` or `/services` bookmarks, select the current
platform or Machines page instead of assuming an automatic redirect. PBS
backups are under **Proxmox → Backups**, and TrueNAS snapshots and replication
are under **TrueNAS → Protection**.

Platform-connected hosts can appear under their platform rather than Machines.
If a menu or expected resource is missing, check its saved connection and last
successful collection in **Settings → Infrastructure**; a missing page alone
does not prove a host was deleted. Do not delete connections or re-enrol agents
just to repair a bookmark.

If menu navigation works but reloading the same URL returns a proxy 404, check
the proxy's route handling using [Reverse Proxy Configuration](REVERSE_PROXY.md).
For the current layout, see [FAQ](FAQ.md#how-is-navigation-organised-in-pulse-v6).
The [unified-navigation migration](MIGRATION_UNIFIED_NAV.md) is historical,
not a guide to the current menu.

### Relay / Mobile

#### Relay showing "Disconnected"

Pulse Mobile and Relay retire on **31 March 2027**; existing paired phones keep
working until then. **Relay is no longer sold.** Existing Relay subscribers keep
Pro features at their current price for as long as their subscription continues,
including after the app retires. Do not buy or switch plans to diagnose a
connection failure.

For an existing paired phone, use the [Relay connection checks](RELAY.md#relay-showing-disconnected).
Keep the pairing and current configuration; a relay connection is not proof
that the phone has connected. Relay connects the app, **not the web UI**.
For phone alerts after retirement, configure [ntfy, Gotify or Pushover](WEBHOOKS.md#-quick-setup)
under **Alerts → Notifications** and open Pulse in your phone's browser, using
your own VPN or tunnel when away from home.

---

## 🛠️ Advanced Diagnostics

### Collect diagnostics safely

Open **Settings → Support → Diagnostics & Health** in your existing authorised
Pulse session (`/settings/support/diagnostics` on your Pulse URL). Opening this
panel does not run diagnostics. If no result is displayed, the download buttons
are absent: use the original errors or observations rather than running checks
just to obtain an attachment. Diagnostics are optional, not a condition of reporting.

**Run Diagnostics** (shown as **Run** on phones) is not just a passive export.
It can make live Proxmox/PBS API and guest-agent requests; results may also come
from a short-lived cache. Do not run it during a backup, freeze/thaw or an
unresponsive-host incident merely to obtain a report. Keep the original errors
and existing observations instead. A successful one-off check does not prove
that normal monitoring has recovered or that a guest has thawed.

After a result is displayed, the download buttons reuse that result without
running the checks again. They save a local JSON file, **not an upload**:

- **Full (private)** retains identifying diagnostic details. Keep it private;
  do not attach it to a public issue or discussion.
- **GitHub (review first)** replaces selected infrastructure and token
  identifiers, private filesystem paths and raw disk-response fields. Counts,
  measurements, collection times and diagnostic states remain useful for
  triage. It is not a guarantee that every free-text error or future field is
  free of private information. Open the file locally and review it before sharing.

Remove credentials, cookies, secret URLs, private host/network or personal
information, including details echoed in errors or notes. Do not paste a
**Copy as cURL** command, full network export, configuration or data directory.
Share only evidence relevant to the symptom; a screenshot or exact redacted
error may be enough. See [Getting Help](#-getting-help).

The **Support Bundle** download in **Settings → Support → System Logs** is a
different export: it can
contain a complete log file or server buffer plus configuration and environment
information. It is not the **GitHub (review first)** diagnostics export and is
not limited to the lines visible in the panel. Keep the archive private and
share only relevant, manually reviewed, redacted excerpts. See the
[log-control and export limits](CONFIGURATION.md#log-levels).

### If you already posted private information

Treat a publicly posted credential as exposed, even if you later edit or delete
the post. Do not paste it again to identify it or test whether it still works.

- **Revoke access at its source.** Use a trusted administrator session to revoke
  the affected credential with its issuer. Manage Pulse API tokens in
  **Settings → Security → API Access**. Proxmox/PBS tokens and notification-provider
  secrets need revocation at their respective providers. Removing a Pulse connection or
  stopping an agent is not credential revocation. A session cookie needs the
  authentication system's session-revocation procedure; clearing local browser
  cookies is not server-side revocation. Check the issuer's confirmation, not
  just a dismissed dialog. Revocation can interrupt monitoring or notifications;
  arrange independent coverage and configure legitimate consumers privately
  with a replacement carrying no wider permissions.
- **Remove the public copy too.** Edit the affected text and remove the attached
  file or screenshot. Editing the text alone does not remove an attachment.
  Ask GitHub for help with content you cannot remove yourself, but do not wait
  for removal before revoking access. Copies, notification emails and attachment
  links may survive; deleting a post is not proof that the information is erased.
- **Keep the remaining evidence private.** Preserve the original locally, not
  in another public upload. Public follow-up needs only the time, affected
  version, type of exposed information and relevant redacted symptoms. For
  sensitive security details, use the [private disclosure route](../SECURITY.md),
  not another issue or discussion. Do not send the credential itself or upload
  an unreviewed replacement bundle. If only private identifying details were
  exposed, seek GitHub's help with removal of copies you cannot remove yourself;
  that alone is not a reason to rotate unrelated credentials.

### Inspect Notification Logs

For notification failures, prefer **Recent delivery activity** in **Alerts →
Notifications**. These bounded Pulse log readers also apply to other server
errors; a request ID is not required. If a local log is needed, run only the
command for your deployment, on the Pulse host with an account authorised to
read its logs. For Proxmox LXC, run the systemd command
inside the Pulse container, not on the Proxmox host. Adjust the time window to
the original incident and substitute your actual service or container name
(`pulse-backend` on some older systemd installs). These examples read at most
200 records from the last 15 minutes; they do not follow the log or send a test.
Each requires **GNU `timeout`** and the listed local utilities. A **256 KiB**
byte limit complements the record limit: a single log record can be large.
The eight-second hard deadline kills only the read-only collection group,
including the reader and byte limiter, not Pulse or Docker. If a required
utility is unavailable, stop rather than running an unbounded substitute.
These are Bash examples; the enclosing subshell keeps an unavailable read from
exiting your interactive shell.

```bash
# systemd / Proxmox LXC
(
umask 077
for tool in timeout bash head mktemp wc rm cat; do
  command -v "$tool" >/dev/null 2>&1 || {
    printf 'Log read unavailable: required tool %s is missing; no unbounded fallback.\n' "$tool" >&2
    exit 1
  }
done
if ! pulse_log_file=$(mktemp "${TMPDIR:-/tmp}/pulse-log.XXXXXX" 2>/dev/null); then
  printf 'Log read unavailable: private temporary file could not be created.\n' >&2
  exit 1
fi
trap 'rm -- "$pulse_log_file"' EXIT
if timeout --signal=KILL 8s bash -o pipefail > "$pulse_log_file" 2>/dev/null <<'PULSE_LOG_READ'
journalctl -u pulse --since '15 minutes ago' --lines 200 --no-pager 2>&1 | head -c 262145
PULSE_LOG_READ
then
  if ! pulse_log_bytes=$(wc -c < "$pulse_log_file" 2>/dev/null); then
    printf 'Log read unavailable: excerpt size could not be checked.\n' >&2
    exit 1
  fi
  if [ "$pulse_log_bytes" -gt 262144 ]; then
    printf 'Log read unavailable: excerpt exceeds 256 KiB; no partial excerpt shown.\n' >&2
    exit 1
  fi
  cat -- "$pulse_log_file"
else
  pulse_log_status=$?
  printf 'Log read unavailable (exit %s); no partial excerpt shown.\n' "$pulse_log_status" >&2
  exit "$pulse_log_status"
fi
)
```

```bash
# Docker
(
umask 077
for tool in timeout bash head mktemp wc rm cat; do
  command -v "$tool" >/dev/null 2>&1 || {
    printf 'Log read unavailable: required tool %s is missing; no unbounded fallback.\n' "$tool" >&2
    exit 1
  }
done
if ! pulse_log_file=$(mktemp "${TMPDIR:-/tmp}/pulse-log.XXXXXX" 2>/dev/null); then
  printf 'Log read unavailable: private temporary file could not be created.\n' >&2
  exit 1
fi
trap 'rm -- "$pulse_log_file"' EXIT
if timeout --signal=KILL 8s bash -o pipefail > "$pulse_log_file" 2>/dev/null <<'PULSE_LOG_READ'
docker logs --since 15m --tail 200 pulse 2>&1 | head -c 262145
PULSE_LOG_READ
then
  if ! pulse_log_bytes=$(wc -c < "$pulse_log_file" 2>/dev/null); then
    printf 'Log read unavailable: excerpt size could not be checked.\n' >&2
    exit 1
  fi
  if [ "$pulse_log_bytes" -gt 262144 ]; then
    printf 'Log read unavailable: excerpt exceeds 256 KiB; no partial excerpt shown.\n' >&2
    exit 1
  fi
  cat -- "$pulse_log_file"
else
  pulse_log_status=$?
  printf 'Log read unavailable (exit %s); no partial excerpt shown.\n' "$pulse_log_status" >&2
  exit "$pulse_log_status"
fi
)
```

Application logs can be written to stdout or stderr; these commands collect
both into one owner-only temporary file, without preserving stdout/stderr
attribution, and display it **only after the reader completes successfully**
and the byte limit is checked. The file holds at most 256 KiB plus one byte
used to detect overflow; it is removed when the subshell exits. A failed,
oversized or timed-out read shows no partial excerpt that could be mistaken
for complete evidence. If the shell is forcibly interrupted, an owner-only
`pulse-log.*` file may remain in its temporary directory; remove that exact
file privately, not unrelated logs or deployment data.
Do not pipe the reader into `grep email`: it can miss SMTP or webhook errors
and hide a failed read behind a matching partial line. A nonzero reader exit,
access error or missing service/container is a failed read, not “no delivery
errors”. Even a successful empty read is inconclusive: the window, retained
logs or selected instance may differ.

These local excerpts are **not sanitised**. Do not post them wholesale. Share
only the relevant timestamp, method, HTTP status or SMTP error code and a
manually redacted error. Remove credentials, cookies, secret URLs, addresses
and private host or personal information, including anything echoed by the
provider. Never upload full environments, configuration, a queue database or
audit data. See [Getting Help](#-getting-help).

### Correlate Logs with Requests

For a failed HTTP API request, inspect its response in your authenticated
browser's **Developer tools → Network** panel. Copy only the `X-Request-ID`
response header, if present, and keep the HTTP status and time. Do not copy a
session cookie, **Copy as cURL** command or full network export into a report.
WebSocket upgrades do not pass through this request-ID middleware.

Service logs normally use JSON (`"request_id":"abc123"`); console logs may use
`request_id=abc123`. Search for the literal ID value so both formats work.
Replace `abc123` below with the response's ID. Run only the command for your
deployment, on the Pulse host using an account authorised to read its logs.
These examples limit collection to the last 15 minutes and 1,000 lines; adjust
the time window to the original incident rather than repeating the failed action.
Like the notification-log examples above, these require **GNU `timeout`**
and the listed local utilities, enforce an eight-second hard deadline and a
**256 KiB** byte limit, and search **only a successfully completed read**.
They use an owner-only temporary file with the same cleanup precautions. A
deadline, overflow or failure shows no partial match; a missing utility does
not fall back to an unbounded reader. Keep the original response status, time
and ID if the chosen window is too large; do not raise the limit or repeat the
failed action to fill that gap.

```bash
# systemd / Proxmox LXC
(
umask 077
for tool in timeout bash head mktemp wc rm grep; do
  command -v "$tool" >/dev/null 2>&1 || {
    printf 'Log read unavailable: required tool %s is missing; no unbounded fallback.\n' "$tool" >&2
    exit 1
  }
done
if ! pulse_log_file=$(mktemp "${TMPDIR:-/tmp}/pulse-log.XXXXXX" 2>/dev/null); then
  printf 'Log read unavailable: private temporary file could not be created.\n' >&2
  exit 1
fi
trap 'rm -- "$pulse_log_file"' EXIT
REQUEST_ID='abc123'
if timeout --signal=KILL 8s bash -o pipefail > "$pulse_log_file" 2>/dev/null <<'PULSE_LOG_READ'
journalctl -u pulse --since '15 minutes ago' --lines 1000 --no-pager 2>&1 | head -c 262145
PULSE_LOG_READ
then
  if ! pulse_log_bytes=$(wc -c < "$pulse_log_file" 2>/dev/null); then
    printf 'Log read unavailable: excerpt size could not be checked.\n' >&2
    exit 1
  fi
  if [ "$pulse_log_bytes" -gt 262144 ]; then
    printf 'Log read unavailable: excerpt exceeds 256 KiB; no partial excerpt shown.\n' >&2
    exit 1
  fi
  grep -aF -- "$REQUEST_ID" "$pulse_log_file"
else
  pulse_log_status=$?
  printf 'Log read unavailable (exit %s); no partial excerpt shown.\n' "$pulse_log_status" >&2
  exit "$pulse_log_status"
fi
)
```

```bash
# Docker
(
umask 077
for tool in timeout bash head mktemp wc rm grep; do
  command -v "$tool" >/dev/null 2>&1 || {
    printf 'Log read unavailable: required tool %s is missing; no unbounded fallback.\n' "$tool" >&2
    exit 1
  }
done
if ! pulse_log_file=$(mktemp "${TMPDIR:-/tmp}/pulse-log.XXXXXX" 2>/dev/null); then
  printf 'Log read unavailable: private temporary file could not be created.\n' >&2
  exit 1
fi
trap 'rm -- "$pulse_log_file"' EXIT
REQUEST_ID='abc123'
if timeout --signal=KILL 8s bash -o pipefail > "$pulse_log_file" 2>/dev/null <<'PULSE_LOG_READ'
docker logs --since 15m --tail 1000 pulse 2>&1 | head -c 262145
PULSE_LOG_READ
then
  if ! pulse_log_bytes=$(wc -c < "$pulse_log_file" 2>/dev/null); then
    printf 'Log read unavailable: excerpt size could not be checked.\n' >&2
    exit 1
  fi
  if [ "$pulse_log_bytes" -gt 262144 ]; then
    printf 'Log read unavailable: excerpt exceeds 256 KiB; no partial excerpt shown.\n' >&2
    exit 1
  fi
  grep -aF -- "$REQUEST_ID" "$pulse_log_file"
else
  pulse_log_status=$?
  printf 'Log read unavailable (exit %s); no partial excerpt shown.\n' "$pulse_log_status" >&2
  exit "$pulse_log_status"
fi
)
```

A log-reader failure is not an empty search result: resolve any access or
container/service error locally first. Exit **137** can mean the hard deadline
killed the collection group; an oversized excerpt is also unavailable. The
byte limiter can close the pipe before the reader finishes, producing a
nonzero reader exit such as **141**. These are collection results, not proof
that Pulse itself is hung. Do not restart Pulse or Docker, enable
Debug, widen collection or repeat the failed action merely to obtain logs.
Even a successful read with no match does not prove the request succeeded. At the default log level, this middleware
logs HTTP 5xx failures but not successful requests; HTTP 4xx failures are logged
at debug level. The selected window, retained logs or deployment may also differ.
Keep the original response status, time and ID even when there is no matching log;
do not enable debug logging or retry a state-changing request just to fill that gap.

These local excerpts are **not sanitised**. Before sharing a relevant line,
remove credentials, cookies, secret URLs and private host, network or personal
information. See [Getting Help](#-getting-help) for safe evidence collection.

### Check Permissions (Proxmox)

If Pulse cannot see VMs, storage or guest readings, start with the **user,
realm and token ID configured for the affected Pulse connection**, not a
guessed account or your administrator login. Use the existing connection
settings; do not dump the server configuration or expose the token secret.

With privilege separation enabled, the token's effective access is the
**intersection of the user and token permissions**: both must allow the
required privilege on the affected resource path. Ask the Proxmox
administrator to inspect both sides, including inherited ACLs and their
propagation, for that VM, storage or node. An administrator session or
user-only permission listing does not prove the token has access.

First distinguish a missing privilege on an intended target from an
**intentional access boundary**. Cluster discovery can list nodes outside the
token's authorised scope, and Pulse attempts to read them unless you leave them
out. From `v6.12.0`, you can
[poll only some nodes in the cluster](CONFIGURATION.md#poll-only-some-nodes-in-a-proxmox-cluster).
Earlier versions have no per-node include/exclude setting. Keep
a department-scoped token restricted to its intended nodes; **do not grant
access to other departments just to silence permission errors**. Table filters
and alert suppression do not stop API polling. Connecting to another member
of the same cluster does not limit discovery to that member. Denied readings
are unavailable, not evidence that those nodes are down or unhealthy.

Inspect the existing denial and compare it with the relevant read privileges:

- Inventory and metrics: `Sys.Audit` and `Datastore.Audit`, on the relevant
  node/storage scope.
- VM filesystem usage and guest information on PVE 9+: `VM.GuestAgent.Audit`.
- Guest memory through `/proc/meminfo` on PVE 9+: also
  `VM.GuestAgent.FileRead` (manual opt-in only — Pulse setup intentionally omits
  it because Proxmox cannot restrict guest file reads to `/proc/meminfo`; see
  [Proxmox Deployment Choices](AGENT_SECURITY.md#proxmox-deployment-choices) for
  the blast radius, safer alternatives, and how to strip it from an older
  `PulseMonitor` role).
- On PVE 8, `VM.Monitor` is the legacy guest-agent fallback, not an extra
  requirement for PVE 9+.

An intentionally denied optional read is not an access repair to perform. See
[repeated optional-check refusals](#optional-proxmox-checks-return-403-repeatedly)
before changing a role or testing the endpoint again.

The built-in `PVEAuditor` role cannot be modified. Where a read privilege is
actually missing, use the existing narrow custom role and matching scoped
user/token ACLs. **Do not disable privilege separation, grant Administrator or
add guest execution/write privileges** to diagnose missing data. Do not rerun
setup or replace a token as a permissions test: setup can rotate an existing
credential. Make any necessary access repair in your normal maintenance
window, outside backups, then observe normal polling without manual
guest-agent probes. `Sys.Modify` is not a read-only monitoring privilege; see
[pending-update access](#proxmox-pending-update-access) before considering it.

Keep token secrets and full permission listings private. A report needs only
the relevant missing privilege and a redacted denial, not private identities,
resource paths or the complete ACL tree. Successful inventory does not prove
that guest readings are fresh, or that a guest has thawed.

**Rocky Linux / RHEL VMs**: File-read restrictions in `/etc/sysconfig/qemu-ga`
can explain missing guest memory; they do not by themselves establish why disk
usage is absent. Review the guest's policy before changing it. Schedule any
allowlist change or agent restart outside backups, following the guest OS's
documentation. See [VM Disk Monitoring](VM_DISK_MONITORING.md) for the distinct
permissions and backup safety boundary.

### Optional Proxmox checks return 403 repeatedly

A token can read ordinary inventory while an optional endpoint returns
`403 Forbidden`. Identify the endpoint from an **existing** redacted error;
HTTP 403 alone does not identify the missing privilege or mean the whole
connection has failed.

| Denied request | Reading affected | Keep the boundary |
| --- | --- | --- |
| `GET /nodes/{node}/apt/update` | Pending package updates | Before Proxmox VE 9.2.31 this needs `Sys.Modify`, which is broader than read-only monitoring. An unavailable badge is a valid choice. See [pending-update access](#proxmox-pending-update-access). |
| `/nodes/{node}/qemu/{vmid}/agent/file-read` for `/proc/meminfo` | Linux guest-memory detail | On PVE 9+, `VM.GuestAgent.FileRead` is separate from inventory and guest-audit access and is intentionally not granted by Pulse setup because Proxmox cannot restrict it to a single path. Keep it denied if file reads are not intended. |
| `GET /nodes/{node}/status` | Per-node status and memory usage on an out-of-scope cluster member | A token scoped to some members of a cluster still sees every member in `GET /nodes`. Keep the token restricted to its intended nodes: Pulse logs the first Proxmox `403` warning per instance and node (`Proxmox denied node status - check API token permissions for this node; memory usage unavailable, repeats logged at debug for an hour`), logs repeats at `debug` for one hour, and re-arms the warning after a successful read. |
| `GET /nodes/{node}/disks/list` | Physical disk inventory on an out-of-scope cluster member | Keep the token restricted to its intended nodes: Pulse logs the first Proxmox `403` warning per instance and node (`Insufficient permissions to access disk information - check API token permissions; repeats logged at debug for an hour`), logs repeats at `debug` for one hour, and re-arms the warning after a successful read. |

That hourly warning limit applies only to Proxmox's own HTTP `403` response for
the `status` and `disks` reads (keyed by instance, node and read). HTTP `401`
authentication failures, a `403` quoted in a response body, and other API or
transport errors keep warning on every failure. Polling, fallbacks and published
node data are unchanged. The rate limit only keeps expected cluster-boundary
denials from burying other warnings in the server log.

Repeated refusals can be a polling-backoff defect, as reported in
[#3546](https://github.com/rcourtman/Pulse/issues/3546), rather than a reason to
grant more access. Lowering the log level or using **Pause Stream** does not
reduce API requests. Do not rerun setup, rotate the token, disable privilege
separation or add permissions just to silence them. Do not send manual
guest-agent probes; keep the [backup safety boundary](VM_DISK_MONITORING.md#backup-safety).

An unavailable reading is not measured zero. A retained update count and its
last successful check time are historical evidence, not a fresh successful
check on every poll. A denied guest-memory read does not by itself establish
memory pressure or invalidate an independently collected memory source.

Use the Pulse and Proxmox versions, endpoint, status and original times already
available when reporting repeated refusals. Keep private names, full URLs,
credentials and raw logs out of the report; no new request or diagnostics
export is needed just to demonstrate an existing denial.

### Proxmox pending-update access

A successful inventory check does not establish access to the package-update list.
Pulse requests `GET /nodes/{node}/apt/update` with its configured Proxmox credential.
Proxmox VE 9.2.31 and later accept `Sys.Audit` on `/nodes/{node}` for that GET.
[Earlier versions](https://github.com/proxmox/pve-manager/blob/614bede5d65599c67e068cbf18d49717ea8ab33b/PVE/API2/APT.pm)
require `Sys.Modify`, and `Sys.Audit` alone is not sufficient there. Check the API requirements for your installed Proxmox version.

`Sys.Modify` is broader than read-only monitoring: the same privilege also authorises
the separate POST that refreshes package indexes. Do not add it automatically to a
monitoring role just to obtain an update badge. Keeping the narrower role and an
unavailable update check is a valid choice; unavailable is not a confirmed zero.
Older Pulse wording that says “Sys.Audit permission required” may not name the
actual missing privilege.

For diagnosis, use the existing result for the affected node and the credential
configured in Pulse, not an administrator's browser session. If the denial is
intentional, keep the token unchanged; do not repeat the GET merely to confirm
it. Keep TLS verification enabled and credentials private; report only the HTTP
status and a redacted denial. Do not use POST, Refresh or Upgrade as a test.
If an already observed matching GET succeeds but Pulse remains unavailable
after its next update check, report the Pulse version and displayed check
time/status separately; API success alone does not confirm the Pulse display
has recovered.

### Recovery Mode

For a forgotten local administrator password, follow
[I forgot my password](#i-forgot-my-password) above to update its active
credential source without deleting configuration or repeating first-time setup.
For OIDC, SAML or proxy login, use the identity-provider or administrator path
described there instead.

The advanced `/api/security/recovery` API creates a **browser-bound recovery
session**, not a server-wide authentication bypass. Despite its legacy name,
`disable_auth` does not disable authentication for other clients. Recovery
sessions work only over direct loopback requests; remote and reverse-proxy
requests cannot use them. Starting one also needs a single-use token that Pulse
writes to `.recovery_token` in its data directory, so you need access to the
files on the Pulse host or container. A successful curl response does not unlock a separate
browser: the session cookie belongs to the client that made the request.
`enable_auth` clears that recovery session; it does not reset a password.

Do not transfer recovery cookies between clients or paste recovery tokens into
command arguments, URLs, screenshots or GitHub threads. The password-reset steps
above avoid that credential-handling detour.

---

## 🆘 Getting Help

If you're still stuck:

1. **Keep the original evidence**: note what you did, when it happened and the
   exact error. Do not repeat an update, outage or notification storm merely to
   reproduce it. A failed update banner does not prove the action left the
   target unchanged; check its current state before another attempt.
2. **Identify the affected version**: distinguish the
   [running server, reported agent and update target](#find-the-running-server-and-agent-versions),
   not just the version before an upgrade. For Docker, include the
   running image tag or digest. If installation never started Pulse, give the
   attempted release and public installer/helper source, or say "unknown".
3. **Choose relevant, safe evidence**: use existing logs, errors or observations
   first. If a result is already displayed in **Settings → Support → Diagnostics
   & Health**, **GitHub (review first)** downloads it without running checks again;
   follow [safe diagnostics collection](#collect-diagnostics-safely).
   For a visual problem, a screenshot or the exact
   error may be enough. If logs are needed, use the
   [bounded Pulse log readers](#inspect-notification-logs), choosing the command
   for the Pulse server's deployment, not the monitored target. A record limit
   alone does not bound a hung reader. If the read fails or times out, retain
   that result; do not use an unbounded substitute or treat a partial excerpt
   as complete. No request ID is required; do not repeat the failed action to
   obtain one. Never upload a full configuration or data directory.
4. **Review before posting**: even a sanitized export or screenshot can contain
   identifying details. Remove credentials, session cookies, webhook URLs and
   private host, network or personal information. Never post bootstrap/recovery
   tokens, `.env` files, private keys or an unsanitized export.
5. **Use the appropriate thread**: [GitHub Issues](https://github.com/rcourtman/Pulse/issues)
   for a bug, or [Discussions](https://github.com/rcourtman/Pulse/discussions) for
   a setup question. Add new evidence to an existing matching report rather
   than opening a duplicate. Do not refile information you have already supplied.
