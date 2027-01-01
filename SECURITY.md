# Pulse Security

This is the security policy and hardening guide for Pulse.

For a high-level overview of the system design and data flow, please refer to
[`ARCHITECTURE.md`](ARCHITECTURE.md).

---

## Reporting a vulnerability

Email <security@pulserelay.pro> for suspected vulnerabilities or sensitive
security details. **Do not open a public issue or discussion for these reports.**

Start with a short description of the problem, its impact and the affected
Pulse and agent versions, if known. Use existing, locally reviewed evidence;
do not send live credentials, private keys, full diagnostics or configuration
exports. Do not repeat a risky action just to make a report.

If private information has already been posted, follow the
[containment steps](docs/TROUBLESHOOTING.md#if-you-already-posted-private-information).
Removing a public copy is not credential revocation or proof that every copy
is gone. Do not repost the original sensitive material.

For ordinary bugs and usage questions, use the
[public issue tracker](https://github.com/rcourtman/Pulse/issues) or
[Discussions](https://github.com/rcourtman/Pulse/discussions), with secrets and
identifying details removed. The security address is not a general support route.

---

## Critical Security Notice for Container Deployments

### Container SSH Key Handling

**Keep host SSH private keys out of Pulse containers. A warning is not a
block.** The setup flow blocks automatic SSH-key generation in containers
unless the development override is active. The temperature collector has a
different boundary: **an existing usable key can still be used for legacy SSH
collection**, with a security warning. It does not revoke the key or prevent
outbound SSH.

Do not enable `PULSE_DEV_ALLOW_CONTAINER_SSH` or mount a host key to recover a
missing reading. That development-only setting is not needed for the legacy
collector to attempt SSH; it does not make container-held keys safe. A missing
warning is not proof that a container has no key. Use the
[private deployment review](#auditing-your-deployment) below.

#### Why This Change?

Storing SSH private keys inside Docker/LXC containers creates an unacceptable
risk in production environments:

- **Container compromise = infrastructure compromise** – if an attacker gains
  shell access to the Pulse container they obtain the SSH private keys used to
  reach your Proxmox hosts.
- **Keys persist in images** – private keys survive in image layers and can leak
  when images are pushed to registries or shared.
- **No key rotation** – long-lived keys inside containers are difficult to
  rotate safely.
- **Violates least-privilege** – monitoring containers should not hold
  credentials that grant host-level access to the infrastructure they observe.

#### Affected Deployments

Docker and LXC installations can be affected when a configured key is available
inside the container, including through a persistent mount. Container detection
uses `PULSE_DOCKER=true` or the runtime's container checks; it is not an audit of
every file or mount. Homelab use does not remove the risk.

VM and bare-metal installations are outside the container key-generation
restriction, not outside the need to protect and restrict their SSH keys.

#### Migration Path (Production)

Prefer an existing host-local agent for temperatures, without SSH keys or proxy
wiring. API-only monitoring without temperature data is also a valid choice;
do not widen access merely to fill a reading. Check the affected host's agent
version, last report and existing sensor data before changing its setup.

For a planned migration, not as a prerequisite for diagnosing an outage:

1. Install or upgrade the unified agent (`pulse-agent`) on each Proxmox host with Proxmox integration enabled.
   - Use **Settings → Infrastructure → Install on a host**. Keep the separately
     revealed credential out of the copied command; enter it only at the silent
     prompt on that host, or use the private token-file route in the
     [unified agent guide](docs/UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas).
   - For manual setup, download and inspect the **agent installer served by your
     Pulse instance**, using its verified HTTPS address, then install with
     `--token-file` and `--enable-proxmox`. GitHub's top-level `install.sh`
     installs the server, not the agent. Do not pipe an unchecked HTTP response
     into a privileged shell or disable certificate verification.
   - On a Linux Proxmox VE cluster host, `--enable-proxmox` also discovers
     online sibling nodes via `pvesh get /cluster/status` and runs `sensors -j`
     on those peers over Proxmox's inter-node root SSH keys (offering
     `/root/.ssh/id_ed25519` and `/root/.ssh/id_rsa`, with
     `StrictHostKeyChecking=no` and `UserKnownHostsFile=/dev/null`, bounded to
     8 seconds per peer and 15 seconds total). Set
     `--disable-cluster-peer-sensors` or
     `PULSE_DISABLE_CLUSTER_PEER_SENSORS=true` locally on the agent when you
     want strictly host-local sensor collection with no inter-node SSH.
     Centralized agent profiles cannot override this local opt-out. See
     [Proxmox cluster peer sensor collection](docs/TEMPERATURE_MONITORING.md#proxmox-cluster-peer-sensor-collection).

Legacy sensor proxy (removed):

- `pulse-sensor-proxy` is no longer supported. Migrate to `pulse-agent --enable-proxmox` or SSH-based collection.
- Cleanup steps are in `docs/TEMPERATURE_MONITORING.md`.

#### Removing Old SSH Keys

If you previously generated SSH keys inside containers:

First verify that agent-based temperature collection works and retain an
independent administrative login to each host. Identify the old monitoring
public key by its fingerprint, then remove **only that key's entry** from the
host's `authorized_keys`. A comment containing `pulse` is not proof of ownership.

Remove only the corresponding private-key files from the container and any
persistent mount that supplied them; do not use wildcard deletion or remove the
whole SSH directory. Deleting a container file does not erase an old image
layer or backup. Revoking the public key on every target host is the essential
step; replace affected images and protect or retire old backups separately.

#### Preferred Collection Layout

This is a deployment choice, not a guarantee enforced by container detection:

```text
┌─────────────────────────────────────┐
│  Proxmox Host                       │
│  ┌───────────────────────────────┐  │
│  │  pulse-agent                  │  │
│  │  · Reads sensors locally      │  │
│  │  · Sends metrics via HTTPS    │  │
│  └───────────────────────────────┘  │
│            │                         │
│            │ HTTPS + API token       │
│            │                         │
│  ┌─────────▼─────────────────────┐  │
│  │  Pulse (Docker/LXC container) │  │
│  │  · No host SSH keys           │  │
│  │  · API + agent reports        │  │
│  └───────────────────────────────┘  │
└─────────────────────────────────────┘
```

#### Homelab Exception

For an existing **non-containerized** VM or bare-metal installation, the legacy
SSH flow still works. This is not an exception that makes container-held keys
safe. Use a dedicated monitoring user,
restrict the key to the Pulse sensor wrapper with
`command="/usr/local/sbin/pulse-sensors"` and `from="<pulse-ip>"`, and
rotate keys regularly.

#### Auditing Your Deployment

Review the existing deployment's SSH keys and mounts privately with its
administrator. Checking one filename, or a failed file lookup, does not prove
that no key is present. Do not share private keys, full service definitions or
container inspections; those can contain credentials.

For temperature collection, check the affected host on **Proxmox** or
**Machines**, keeping its agent version, last activity and sensor observation
time separate. A reporting agent does not prove that every reading is fresh.
Use the [existing Linux temperature checks](docs/TEMPERATURE_MONITORING.md#check-existing-linux-readings-safely)
only when collection is safe. During a backup, freeze/thaw or an unresponsive-host
incident, defer live checks and follow [backup safety](docs/VM_DISK_MONITORING.md#backup-safety).

**Documentation:** [Critical security notice for container deployments](#critical-security-notice-for-container-deployments)
**Issues:** <https://github.com/rcourtman/pulse/issues>

---

## Security testing and audits

Pulse has not undergone a formal paid third-party human security audit. Instead, security review combines automated continuous checks with public threat modeling:

- **External automated vulnerability scanning:** Pulse is publicly enrolled in [Anthropic's OSS Scanner](https://github.com/anthropics/oss-scanner/tree/main/projects/pulse), which periodically builds Pulse in an isolated environment and runs automated exploit-reproducer scans against the repository threat model (`.oss-scanner/threat_model.md`). Automated scans complement, and do not replace, a human audit.
- **Continuous CI checks:** Pull requests run CodeQL (Go, TypeScript, Python, and Actions), gitleaks secret scanning, digest-pinned container base verification, and automated security regression tests.
- **Release and update integrity:** Shipped artifacts and agent updates are signed and verified per the [code signing policy](docs/CODE_SIGNING_POLICY.md).

---

## Mandatory Authentication

Authentication setup is prompted for all new Pulse installations. This protects your Proxmox API credentials from unauthorized
access.

> **Service name note:** systemd deployments use `pulse.service`. If you're
> upgrading from an older install that still registers `pulse-backend.service`,
> substitute that name in the commands below.

### First-Run Security Setup
When you first access Pulse, you'll be guided through a mandatory security
setup:
- Enter the [bootstrap token](docs/INSTALL.md#step-1-get-the-token) from the Pulse server to unlock the setup
- Create your admin username and password
- Automatic API token generation for automation
- Settings are applied immediately without restart
- **Your existing nodes and settings are preserved**

## Smart Security Context

### Public Access Detection
Pulse automatically detects when it's being accessed from public networks:
- **Private networks**: local/RFC1918 addresses (192.168.x.x, 10.x.x.x, etc.)
- **Public networks**: any non-private IP address
- **Stronger warnings**: red alerts when accessed from public IPs without
  authentication

### Trusted networks (deprecated)

`PULSE_TRUSTED_NETWORKS` lets nobody in without signing in. Pulse only uses it
to say, in the security status, whether your address is on that list. You can
remove it.

## Security Warning System

Pulse includes a non-intrusive security warning system that helps you
understand your security posture.

### Global Security Warning Banner

When Pulse detects missing baseline controls, a global warning banner appears
across the UI with **Enable Security →** (opening
**Settings → Security → Overview**), **Learn More** (linking to this guide),
**Show Details**, and **Dismiss**.

- **Privileged administrator sessions (`detailLevel=privileged`):** The banner
  appears when authentication is disabled, when configuration exports are not
  protected, or when Pulse is reached over HTTP from a non-private address. It
  displays `Security score: X/5` and expands under **Show Details** to list the
  five scored controls (**Credentials encrypted at rest**, **Export requires
  authentication**, **API token configured**, **Authentication enabled**, and
  **HTTPS connection**) plus **Audit logging enabled (not scored)** so audit
  logging remains visible without changing the `/5` total.
- **HTTPS behind a reverse proxy:** The banner counts both browser `https://`
  access and backend-detected `hasHTTPS` (such as a TLS-terminating reverse
  proxy), so reverse-proxied HTTPS deployments are not flagged with false HTTP
  warnings or score contradictions.
- **Unauthenticated and non-administrator sessions:** When authentication is
  disabled (`detailLevel=public`), the banner shows **Authentication is
  disabled** rather than fabricating a `1/5` score from omitted fields. **Show
  Details** lists only the two known checks (**Authentication enabled** and
  **HTTPS connection**) and notes that **Full posture checks require
  authentication and administrator access.** Non-administrator signed-in
  sessions (`detailLevel=authenticated`) receive no posture fields and do not
  display the global banner.
- **Dismissing the banner:** Activating **Dismiss** opens a click- and
  keyboard-accessible menu (**For 1 day**, **For 1 week**, or **Forever**) that
  stores the expiry in this browser's `localStorage`
  (`securityWarningDismissed`). Dismissing the banner hides it only in that
  browser profile and does not resolve the underlying posture gap. Clearing
  site storage or signing in from another browser restores the warning.

### Security Score

**Settings → Security → Overview** summarises authentication methods,
API-token configuration, export protection, HTTPS and audit logging. These
indicators describe configuration checks, not a complete security audit. A
strong score does not establish that every file is encrypted, a backup is safe
to share, or stored credentials can be recovered without their encryption key.

### Hardening Recommendations and Access

The security score and hardening checks read instance configuration and require
an administrator session. Non-administrator sessions receive a reduced status
response and a notice that security posture requires an admin session, rather
than false-negative checks. When hardening items remain, **Security Overview**
lists them as **Hardening priorities** or **Recommended hardening steps** with
direct links to **Authentication**, **API Access**, or this security guide.

## Credential Security

### Encrypted at Rest (AES-256-GCM)

Pulse encrypts configuration saved through its credential store. Examples in
the **active data directory** include:

| Stored configuration | File |
| --- | --- |
| Proxmox VE, PBS and PMG connection credentials | `nodes.enc` |
| SMTP settings, including passwords | `email.enc` |
| Webhook URLs and authentication headers | `webhooks.enc` |
| Apprise notification settings | `apprise.enc` |
| External dead-man's switch watchdog settings | `deadman.enc` |
| TrueNAS and vSphere connection credentials | `truenas.enc`, `vmware.enc` |
| Availability check targets and probe credentials | `availability_targets.enc` |
| AI provider credentials and SSO configuration | `ai.enc`, `sso.enc` |
| Existing retiring Relay/mobile pairing identity | `relay.enc` |

The directory is normally `/etc/pulse` for systemd or `/data` inside Docker;
`PULSE_DATA_DIR` and deployment configuration can select another location.
Use the existing deployment's actual data path, not an assumed default.

### Encryption scope and recovery

The auto-generated **`.encryption.key`** is stored alongside these files. It
is key material, not an encrypted credential file. Anyone with the encrypted
files **and their matching key** can decrypt them. Protect the entire data
directory, mounted volume and recovery copies; encryption does not protect
against an account or process that can read both. Pulse protects its key file
with owner-only permissions (`0600`, with a `0700` parent directory); preserve
the intended service ownership rather than granting wider access to fix a read
failure.

This is not whole-directory or whole-disk encryption. Deployment environment
files, service definitions, agent token files, logs and history can still
contain secrets or identifying details. Quick Security Setup saves a bcrypt
password hash, but hashing an externally supplied plaintext `PULSE_AUTH_PASS`
for use does not rewrite its original deployment source. Keep hashes and raw
client credentials private too; see [private authentication configuration](docs/CONFIGURATION.md#private-docker-authentication-file).

Keep encrypted files and their matching key together in a **private recovery
backup**, not in a public attachment. Do not delete or regenerate the key, mix
files from different instances, or reset the data directory to repair a
decryption error. Preserve the existing files and reconcile the data path and
matching backup first. A file copy alone is not verified recovery; follow the
[server migration and restore guidance](docs/MIGRATION.md).

### Security Features
- **Logs**: targeted masking and redaction are not a guarantee that every
  output is safe to share. Free-text errors and historical records can contain
  secrets or private details. Review excerpts locally; follow
  [safe diagnostics collection](docs/TROUBLESHOOTING.md#collect-diagnostics-safely)
  and the [log-sharing precautions](docs/TROUBLESHOOTING.md#inspect-notification-logs).
- **API**: ordinary configuration reads redact stored credentials; newly issued
  tokens are deliberately revealed for their owner to save securely
- **Export**: requires authentication (session, proxy auth, or `X-API-Token`
  header) to extract credentials
- **Migration**: use passphrase-protected export/import (see
  [Migration Guide](docs/MIGRATION.md))
- **Auto-migration**: supported legacy credential files migrate when loaded;
  this does not scrub earlier backups or external deployment configuration
- **Host-local Docker registry credentials**: by default, the unified agent's
  Docker module reads the host's Docker/Podman credential store (`config.json`
  and configured credential helpers) locally for image update checks and to
  pass `X-Registry-Auth` to the local daemon during governed container
  `ImagePull` updates. Those credentials stay on the agent host and are never
  sent to the Pulse server. Set `--disable-registry-credentials` or
  `PULSE_DISABLE_REGISTRY_CREDENTIALS=true` locally on the agent to disable
  host registry credential reads for both update checks and pulls. Centralized
  agent profiles cannot override this local opt-out. See
  [Agent Security](docs/AGENT_SECURITY.md#agent-privilege-model).

## Export/Import Protection

Configuration transfer requires management authority and a passphrase. Export
and import have different permissions; a successful public health check does
not establish either. Prefer the signed-in UI and keep the encrypted export and
its passphrase separate and private.

### Use existing authorised access

For a browser transfer, use an instance administrator in the default
organisation, or an owner/admin of the selected tenant. A viewer or editor
session is not enough. A trusted-proxy identity also needs administrator
authority. Check the [organisation and access requirements](docs/MIGRATION.md#confirm-organisation-and-access)
before exporting or replacing settings.

For automation, create a dedicated token in **API Access** with `settings:read`
and `settings:write` for export, or `settings:write` for import. An export holds
saved passwords and keys, so a token that can only read settings is refused. Use the [private-file export
example](#usage) below; do not paste a token or export passphrase into a command.
An organization-bound token can transfer only its selected organization, not
the whole instance. Signing in as an administrator does not enlarge an
explicitly supplied token's scopes or organisation binding.

### Recover an installation with no authentication

Only when Pulse has **no configured authentication**, configuration export and
import can use a direct loopback connection without enabling a network-wide
exception. The request must reach Pulse directly inside the server's own
network namespace: private-network and forwarded requests are not loopback.
A reverse proxy or your laptop's `localhost` is not that connection. Do not
change network exposure or remove working authentication to make recovery
possible.

If authentication is configured but you cannot sign in, follow the
[deployment-specific access recovery guide](docs/TROUBLESHOOTING.md#i-forgot-my-password).
Loopback does not bypass password, proxy, API-token, SSO or hosted
authentication. Keep the existing deployment, data and credentials intact.

### Existing unprotected-export exception

`ALLOW_UNPROTECTED_EXPORT=true` applies only to configuration export, and only
when Pulse has no configured authentication. It permits export beyond
direct loopback: **anyone who can reach the export endpoint can choose their
own passphrase and receive the configuration, including provider and SSO
secrets**. Export encryption does not authenticate the caller, and a homelab
or private network is not an access-control boundary.

Prefer the authorised or direct-loopback routes above; do not enable this
exception just to clear an export error. It never enables import and never
overrides configured authentication. If it is already enabled, review its
exposure privately and remove it from the existing deployment's managed
configuration when no longer needed, without replacing the installation or
discarding state. Do not test exposure by making a public export.

## Security Features Summary

### Core Protection
- **Encryption**: credential-store files use AES-256-GCM, within the
  [scope and recovery limits](#encryption-scope-and-recovery) above
- **Export protection**: exports always encrypted with a passphrase
- **Minimum passphrase**: 12 characters required for exports
- **Security tab**: check status in *Settings → Security → Overview*

### Advanced Security (When Authentication Enabled)
- **Password security**
  - Bcrypt hashing with cost factor 12 (60‑character hash)
  - Quick Security Setup persists the hash, not the password; external
    deployment sources remain separately managed
  - Automatic hashing during security setup
  - **Critical**: bcrypt hashes must be exactly 60 characters
- **API token security**
  - 64‑character hex tokens (32 bytes entropy)
  - SHA3-256 hashed before storage (64‑character hash)
  - Raw token shown only once
  - Pulse-issued token records store verification hashes; raw client and agent
    token copies must remain private
  - Stored in `api_tokens.json` and managed via the UI
  - API-only mode supported (no password auth required)
- **CSRF protection**: session-authenticated state changes require the CSRF token in the `X-CSRF-Token` header (query parameters and form fields are ignored), and replacement `pulse_csrf` cookies are issued only for live sessions. Server-side CSRF tokens expire after **4 hours** (up to **8** active tokens per session), and `pulse_csrf` browser cookies are capped at **3 hours 55 minutes** (or the session duration when shorter) so idle tabs drop stale cookies before server expiry. On `GET /api/*` requests for live sessions, Pulse refreshes missing, empty, invalid, or expired `pulse_csrf` cookies and proactively rotates valid cookies with less than **30 minutes** remaining (coalesced over a **30-second** window so concurrent page-load reads mint at most one replacement token). API-token requests use their enforced scopes rather than a copied session cookie. Writes from another origin's page are refused when they carry Basic or proxy-auth credentials, or an API token that origin has no CORS grant for, because a reverse proxy can attach those for the browser
- **Rate limiting**
  - Auth endpoints: 10 attempts/minute per IP
  - Config changes: 30 requests/minute per IP
  - Configuration exports and imports: 5 requests per 5 minutes per IP, counted together
  - Recovery operations: 3 requests per 10 minutes per IP
  - Update checks/actions: 60 requests/minute per IP
  - General API: 500 requests/minute per IP
  - Public endpoints and configuration reads: 1000 requests/minute per IP
  - Direct loopback requests (without proxy headers) and real-time UI streams (`/api/state`, `/api/guests/metadata`, `/ws`) bypass the universal middleware limiter so live updates and reconnects are not throttled
  - 429 responses include rate limit headers:
    - `X-RateLimit-Limit`: Maximum requests per window
    - `X-RateLimit-Remaining`: Requests remaining in current window
    - `X-RateLimit-Reset`: Window reset timestamp
    - `Retry-After`: Seconds to wait before retrying (on 429 responses)
- **Account lockout**
  - Locks after 5 failed login attempts
  - 15-minute automatic lockout duration
  - Applies atomically across browser login, HTTP Basic authentication, password changes, and Basic-authenticated configuration transfers
  - Clear feedback showing remaining attempts
  - Time remaining displayed when locked
  - Manual reset available via API for admins
- **Session management**
  - Secure HttpOnly cookies
  - Sessions expire after 24 hours without use (30 days when "Remember me" is enabled), and at most 90 days after sign-in. The browser keeps its sign-in cookie for 24 hours (or 30 days) from sign-in, and use does not extend it, so a browser asks you to sign in again at that point
  - Session invalidation on password change and quick-setup credential rotation
  - Admitted local sessions and API tokens are rechecked on every request body read so a logged-out session or revoked token fails with HTTP 401 before the body completes
- **Security headers**
  - Content-Security-Policy (includes `upgrade-insecure-requests` on HTTPS requests)
  - X-Frame-Options: `DENY` by default (omitted when `allowEmbedding` is enabled in system settings)
  - X-Content-Type-Options: nosniff
  - X-XSS-Protection: `0` (disables legacy browser XSS auditors in favour of Content-Security-Policy)
  - Referrer-Policy: strict-origin-when-cross-origin
  - Permissions-Policy restricting sensitive APIs
  - Strict-Transport-Security: `max-age=31536000; includeSubDomains; preload` on direct HTTPS requests or when `X-Forwarded-Proto: https` arrives from a peer listed in `PULSE_TRUSTED_PROXY_CIDRS`
- **Audit logging**
  - Authentication events include IP addresses
  - Events are always saved to `audit/audit.db` in the data directory. Viewing, verifying and exporting them in Pulse needs Pulse Pro
  - Update rollbacks are recorded in the update history, not the audit log
  - Log level changes are written to the server log, not the audit log

### What's Encrypted in Exports
The entire configuration bundle is passphrase-encrypted, including Proxmox VE,
PBS, and PMG connections and credentials, email passwords, webhook
authentication, Apprise and external dead-man watchdog settings, system
settings, alert rules, overrides, intent policies and schedules, guest
metadata, **SSO provider configuration (including client secrets)**, and
**API-token records** (hashes, scopes, and organization bindings). TrueNAS,
vSphere, and Machine Availability connections, local login credentials,
history, and agent enrolment state are not included (see
[configuration-transfer scope](docs/MIGRATION.md#configuration-transfer)). The
response's `status` wrapper is not encrypted. Encryption is not redaction:
anyone with the bundle and passphrase can recover the included credentials and
infrastructure details.

Restoring API-token records and SSO configuration on import requires
instance-wide authority (an instance administrator session or an unbound or
`default`-bound `*` API token). When a non-instance organization administrator
or a narrower `settings:write` token imports a bundle, Pulse restores the other
included sections, leaves destination API tokens and SSO configuration
unchanged, and returns `"accessCredentialsRestored": false`.

## Authentication Workflows

Pulse supports multiple authentication methods that can be used independently or
together.

> **Note**: `DISABLE_AUTH` is deprecated and no longer disables authentication. Remove it from your environment and restart if it's still present.

### SSO / Single Sign-On

Pulse supports **OIDC** and **SAML** SSO providers with multi-provider configuration:

- **OIDC**: Google, Authentik, Keycloak, Auth0, or any compliant provider.
- **SAML**: For enterprise IdPs that use SAML assertions. See the [SAML 2.0 SSO guide](docs/OIDC.md#saml-20-single-sign-on).
- Multiple providers can be enabled simultaneously; the login page shows all available SSO buttons.
- Configure via **Settings → Security → Single Sign-On** (admin required).
- **Which addresses Pulse may contact** for these providers is limited. See [outbound addresses](#outbound-addresses-pulse-refuses).

See `docs/OIDC.md` for OIDC and SAML configuration, and `docs/PROXY_AUTH.md` for proxy-based auth (Authentik, Authelia, Cloudflare).

#### Outbound addresses Pulse refuses

- **Sign-in providers:** OIDC discovery, JWKS, token, and userinfo fetches, SAML metadata downloads, and provider connection tests allow public and private LAN/VLAN addresses over `http://` or `https://`, but by default block loopback (`127.0.0.0/8`, `::1`), link-local (`169.254.0.0/16`, `fe80::/10`, including rootless Podman `pasta` host gateways such as `169.254.1.1`), multicast, unspecified addresses (`0.0.0.0`, `::`), and IPv6 transition addresses embedding blocked IPv4 destinations.
- **Cloud metadata, always refused:** Cloud metadata and platform credential endpoints (`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`, `metadata.google.internal`, and `metadata.goog`, including trailing-dot forms and IPv4-mapped or NAT64/6to4/Teredo transition forms) are always blocked ahead of every allow flag.
- **Webhooks:** Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce this same shared cloud metadata floor ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time (for literals, embedded IPv6 transition forms, and resolved DNS answers), and Cloud Companion off-site webhooks also refuse private, loopback, link-local, and special-use internal ranges.
- **Hosted Pulse Cloud:** On hosted Pulse Cloud tenant workspaces, private-network refusals also block shared and special-use internal ranges (`100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, and `240.0.0.0/4`) across tenant connections, availability checks, address probes, and SMTP targets. Self-hosted organizations and public-only audit webhooks keep their existing behaviour.
- **Redirects from a sign-in provider:** Every redirect hop is re-checked and redirects must stay on the same origin (same scheme, host, and effective port).
- **A provider on the same host as Pulse:** On self-hosted servers where a same-host SSO provider is reachable only over loopback or a link-local host gateway, `PULSE_SSO_TRUSTED_ORIGINS` (host environment variable only) can opt in exact `https://` origins while keeping TLS verification, same-origin redirects, and the cloud metadata block enforced (add the provider host to `NO_PROXY` if `HTTP_PROXY` or `HTTPS_PROXY` is set, and note that hosted Pulse Cloud ignores this variable).
- **Timeout:** OIDC IdP requests (discovery, JWKS key refresh, token exchange, and token refresh) also enforce a 15-second HTTP client timeout on both the default and custom CA bundle clients so an unanswered `jwks_uri` request fails rather than blocking subsequent sign-ins until restart.

See [Outbound network boundaries for IdP fetches](docs/OIDC.md#outbound-network-boundaries-for-idp-fetches).

### Password Authentication

#### Quick Security Setup (Recommended)
1. Navigate to *Settings → Security → Authentication*.
2. Under **Quick security setup**, keep the generated password, or choose
   **Custom** and enter your own user name and password.
3. Select **Enable Security Now**.
4. Save the password and the API token with **Download credentials**. They are
   shown only once.
5. Security is on straight away. No restart is needed.

This automatically:
- Hashes the password with bcrypt (cost factor 12)
- Creates secure API token (SHA3-256 hashed, raw token shown once)
- For systemd: Saves the hashed credentials to `.env` in the configuration directory, normally `/etc/pulse/.env`
- For Docker: Saves to `/data/.env` with hashed credentials (properly quoted to prevent shell expansion)
- Applies credentials immediately and persists them for future restarts

#### Manual Setup (Advanced)
Prefer Quick Security Setup so Pulse hashes and persists the password without
putting it in process arguments. For a deployment-managed headless instance,
edit a private environment file locally: set `PULSE_AUTH_USER` and a bcrypt hash
in `PULSE_AUTH_PASS`, using your deployment manager's file syntax. Keep the file
mode `0600` in a directory mode `0700`, outside repositories and diagnostics.

Have systemd read that file with `EnvironmentFile=`, or Docker Compose with
`env_file`, preserving the deployment's existing data volumes. Do not use
`docker run -e PULSE_AUTH_PASS=...` or a password-bearing shell assignment. An
environment file keeps the hash out of shell history and command arguments,
but does not hide it from the service or privileged inspection of its
environment. Treat hashes as sensitive too. Deployment environment values
override Pulse's generated authentication file; see
[password recovery](docs/TROUBLESHOOTING.md#i-forgot-my-password) before changing them.

#### Features
- Web UI login required when authentication enabled
- **Change password** keeps your API tokens. **Rotate credentials** replaces every API token, so agents and integrations need a new one. Both are under **Settings → Security → Authentication**
- Passwords ALWAYS hashed with bcrypt (cost 12)
- Session-based authentication with secure HttpOnly cookies
- A browser stays signed in for 24 hours after sign-in, or 30 days with "Remember me"
- CSRF protection for session-authenticated state-changing operations
- Session invalidation on password change

### API Token Authentication  
For programmatic access and automation. API tokens are SHA3-256 hashed for security.

#### Token Setup via Quick Security
The Quick Security Setup automatically:
- Generates a cryptographically secure token
- Hashes it with SHA3-256
- Stores only the 64-character hash
- Adds the token to the managed token list

#### Manual Token Setup (Legacy Seeding)
Manage scoped tokens through **API Access**, not shared startup credentials.
Pulse v6 ignores the `API_TOKEN` and `API_TOKENS` environment variables. If an
old deployment file still holds a raw token, remove it there and revoke the
token. Ignoring the variable does not erase copies in files, shell history or
the process environment.

#### Token Management (Settings → Security → API Access)
- Issue dedicated tokens for automation/agents without sharing a global credential
- View prefixes/suffixes and last-used timestamps for auditing
- Revoke tokens individually without downtime
- Regenerate tokens when rotating credentials (new value displayed once)
- All tokens stored as SHA3-256 hashes

#### Usage

For automation, follow the [API guide's private header-file preparation and
`pulse_api` helper](docs/API.md#-authentication) on the trusted machine running
curl. Define the helper in the **same Bash session** before using the examples
below; it is example code, not an installed Pulse command. It supports either
`X-API-Token` or Bearer authentication without putting a token in arguments.
These requests need curl 7.76 or later.

The helper sends one bounded request, prints only its HTTP status and a private
response-file path, and preserves earlier responses. It ignores local curl
configuration, bypasses environment proxies for the default loopback origin,
and does not follow redirects or retry an uncertain request. Response bodies,
including errors that can echo credentials, stay out of terminal output.

Check protected access with a `monitoring:read` token:

```bash
pulse_api GET /api/state/summary
```

`/api/health` is public, so a successful response there does **not** validate a
token. The helper's default loopback origin applies only on the Pulse host.
For remote access, configure your verified HTTPS origin **in the helper**, using
the API guide's transport settings and a separately verified private CA where
necessary, never `--insecure`. Do not share unredacted infrastructure responses,
credential files or configuration exports.

For an encrypted configuration export, use a separate token with `settings:read`
and `settings:write` in the header file. Prepare the private request file without placing the
passphrase in a command. This preserves an existing regular file and stops
before the editor if a path is symlinked, not a regular file, or preparation
fails. Use a trusted home directory; these checks do not protect against
concurrent path replacement:

```bash
(
  set -eu
  umask 077
  request_dir="$HOME/.config/pulse"
  request_file="$request_dir/export-request.json"
  if [ -L "$HOME/.config" ] || [ -L "$request_dir" ] || [ -L "$request_file" ]; then
    printf 'Refusing a symlinked export-request path.\n' >&2
    exit 1
  fi
  if [ -e "$request_file" ] && [ ! -f "$request_file" ]; then
    printf 'Export request must be a regular file.\n' >&2
    exit 1
  fi
  mkdir -p "$request_dir"
  chmod 700 "$request_dir"
  touch "$request_file"
  chmod 600 "$request_file"
  vi "$request_file"
)
```

In the editor, save this JSON with a strong, unique passphrase of at least
12 characters. The placeholder below is not a passphrase to reuse:

```json
{"passphrase":"replace-with-a-strong-unique-passphrase"}
```

If a path is refused, stop and choose a private regular file through your normal
credential-management procedure; do not unlink an unfamiliar path, add `sudo`
or relax permissions to get past the check. Then send the private file through
the helper, checking its path again before reading it:

```bash
(
  set -eu
  request_dir="$HOME/.config/pulse"
  request_file="$request_dir/export-request.json"
  if [ -L "$HOME/.config" ] || [ -L "$request_dir" ] || [ -L "$request_file" ] || [ ! -f "$request_file" ]; then
    printf 'Prepare a regular, private export request first.\n' >&2
    exit 1
  fi
  chmod 700 "$request_dir"
  chmod 600 "$request_file"
  pulse_api POST /api/config/export < "$request_file"
)
```

Open the reported private response file locally. A 2xx status is HTTP success,
not proof of an import or tested recovery. The successful export response
contains the encrypted bundle in `data`; it is not a plain configuration file.
An error or redirect is not a successful export, and a partial file after a
transport failure is not a complete result. Never import one or treat file
creation as success. Do not repeat an uncertain request just to obtain a clean
response. Keep the passphrase separate from the export. Remove the temporary
request file when no longer needed; do not include it in a diagnostics archive.

Configuration export needs a token with both `settings:read` and
`settings:write`. Import accepts a token with `settings:write`. Both `X-API-Token` and `Authorization: Bearer`
forms are supported, and organization-bound tokens can transfer only the
organization selected by the request.

### Scoped API Tokens

API tokens can be scoped to limit access. Available canonical scopes:

| Scope | Purpose |
|---|---|
| `monitoring:read` | Read resource data, metrics, charts |
| `monitoring:write` | Update metadata, trigger discovery |
| `settings:read` | Read configuration |
| `settings:write` | Modify settings, import, manage nodes. With `settings:read`: export |
| `audit:read` | Read audit log entries |
| `ai:execute` | Run AI operations and view Patrol findings |
| `ai:chat` | Existing Pulse Mobile chat access until retirement on 31 March 2027 (in-app chat is retired) |
| `actions:plan` | Create governed action plans |
| `actions:approve` | Approve governed action plans |
| `actions:execute` | Execute approved governed actions |
| `docker:report` | Docker agent metric reporting |
| `kubernetes:report` | Kubernetes agent metric reporting |
| `agent:report` | Agent metric reporting |
| `agent:config:read` | Read an agent's desired profile configuration |
| `agent:enroll` | Enrol agents through supported setup flows |
| `agent:exec` | Agent command-execution credential scope (requires local host opt-in) |
| `docker:manage` | Docker host management actions |
| `kubernetes:manage` | Kubernetes cluster management actions |
| `agent:manage` | Agent configuration updates |
| `setup:assist` | From v6.13.0: a [setup key](docs/API.md#setup-keys) for an AI assistant. Must be the only scope and expire within 24 hours |
| `relay:mobile:access` | Existing paired Pulse Mobile channel access until retirement on 31 March 2027 |

Endpoints enforce scope checks before processing. A token without the required scope receives `403 Forbidden`.

**Organization binding boundary:** In multi-organization deployments, API tokens
bound to a non-default organization are also refused with `403 Forbidden` on
instance-wide security and system routes (`POST /api/security/reset-lockout`,
`/api/security/tokens`, `/api/security/sso/providers`, `/api/system/settings`,
`/api/system/settings/update`, `/api/logs/level`, `/api/updates/status`, and
`/api/settings/relay`), even when they carry `settings:read` or
`settings:write`. Use an instance-wide (unbound or `default`-bound) token or an
instance administrator session for those routes.

**Narrow white-label branding boundary:** Organization owners and admins on
runtimes with the `white_label` entitlement can save or clear application and
report branding through `PUT /api/runtime/branding` (`settings:write`, 256 KiB
request body limit, returning `403 white_label_required` without the
entitlement) without gaining instance-admin access to
`/api/system/settings/update`. Authenticated viewers read the effective brand
from `GET /api/runtime/branding` (`monitoring:read`).

**Licence and monitored-system ledger boundary:** `GET /api/license/status`
requires administrator authority and `settings:read`. The monitored-system
ledger routes (`GET /api/license/monitored-system-ledger`,
`POST /api/license/monitored-system-ledger/explain`, and
`POST /api/license/monitored-system-ledger/preview`) require `monitoring:read`.
`GET /api/license/entitlements` stays readable to authenticated callers for
plan, capability, and limit checks, but omits `licensed_email`, `expires_at`,
`days_remaining`, `in_grace_period`, `grace_period_end`, and `payment_failed`
for API tokens without `settings:read`. `GET /api/license/commercial-posture`
stays readable by authenticated callers so the global payment-failed banner
works on kiosk sessions, exposing `payment_failed`, `payment_grace_end`,
subscription state, and trial end without licensee email, licence expiry, or
capabilities.

### Auto-Registration Security

Registration always authenticates its request; there is no separate registration
"secure mode" to enable. `/api/auto-register` validates its own credentials even
when no long-lived API token is configured. A reachable endpoint does not mean
that an unauthenticated caller can register a node.

Use the normal authenticated add-connection or agent installation flow for the
intended Pulse destination:

- **Initial setup:** the add-connection flow issues a short-lived, node-type-specific
  setup token. Registration consumes it; keep the token and setup URL private.
- **Existing Proxmox source:** an appropriate `agent:report` token can maintain
  an already registered source. An ordinary reporting token does not authorise
  arbitrary new connections. Installer-issued Proxmox tokens can carry a
  separate, limited bootstrap grant; not every API token is a setup credential.
  Before an `agent:report` token can update an existing Proxmox VE or PBS
  connection, Pulse verifies that the matched connection accepts the submitted
  PVE or PBS token (refusing with HTTP `403` otherwise) and rechecks that the
  agent token is still valid with the same registration authority before saving.
  Background agent re-registration never replaces an existing saved TLS
  certificate pin with a conflicting certificate and never lowers strict TLS
  verification on a saved connection. To update a changed certificate pin,
  verify the new fingerprint independently and edit the saved connection as an
  administrator.

**Command-enabled install tokens:** when an API token requests an agent
install token with remote commands enabled, Pulse requires `agent:exec` on
the calling token in addition to `settings:write`, so a settings-only token
cannot mint a command-capable credential. If a commands-enabled reinstall is
later refused because another unexpired token is still bound to the same agent
identity under exclusive ownership, the server warning names the conflicting
token IDs and names (`bound_by_token_ids`, `bound_by_token_names`, never raw
token material). Revoke the superseded token in **Settings → Security → API
Access** so the running agent is admitted on its next reconnect instead of
reinstalling again.

Manage long-lived tokens in **Settings → Security → API Access**,
using the [API token guidance](docs/CONFIGURATION.md#-api-tokens). The legacy
`API_TOKEN` and `API_TOKENS` environment variables are ignored in v6: setting
them does not create a token, secure an installation or repair registration.
Follow the [agent installation guidance](docs/UNIFIED_AGENT.md#quick-start)
instead of widening scopes, disabling authentication or reinstalling an existing
agent to clear a registration error. Keep HTTPS verification and existing saved
connections intact.

### Runtime Logging Configuration

Start with existing evidence at the current log level and the
[bounded Pulse log readers](docs/TROUBLESHOOTING.md#inspect-notification-logs).
**Debug is not a prerequisite for a report.** It can produce much more output,
including private names, paths and raw guest-filesystem responses. Do not enable
it, repeat the failed action or run Diagnostics just to fill an evidence gap.
If the interface stalls after enabling Debug, return to the previous working
level through the existing deployment's log-level control; do not reproduce the
stall. A responsive interface afterwards is not proof of underlying recovery.

The **Log Level** control in **Settings → Support → System Logs** changes the
server-wide threshold immediately, not just the browser's filter. Its saved
value is used at startup unless `LOG_LEVEL` overrides it. See
[log levels and display controls](docs/CONFIGURATION.md#log-levels).

#### Server logging environment settings

| Variable | Purpose | Default |
| --- | --- | --- |
| `LOG_LEVEL` | Startup threshold (`info`, `warn`, `error` or `debug`) | `info` |
| `LOG_FORMAT` | Output format (`auto`, `json` or `console`) | `auto` |
| `LOG_FILE` | Additional rotating file output | Unset |
| `LOG_MAX_SIZE` | File rotation size in MB | `100` |
| `LOG_MAX_AGE` | Rotated-file retention in positive days | `30` |
| `LOG_COMPRESS` | Compress rotated files | `true` |

File rotation and compression apply only when `LOG_FILE` is configured. These
settings do not bound the systemd journal, container logs or browser log buffer,
and do not configure the separate **Audit Log** retention. Zero or negative
`LOG_MAX_AGE` values do not disable cleanup: they are ignored with a startup
warning and the default applies. JSON formatting and compression do not redact
private information. Preserve incident evidence; do not delete logs or shorten
retention merely to complete a report.

Change only the intended settings in the existing deployment's managed source:

- **Systemd / Proxmox LXC:** edit the active service's environment file or
  drop-in privately. Reload the service manager if its unit or drop-in changed,
  then restart that service during a suitable maintenance window. For LXC,
  work inside the Pulse container, not on the Proxmox host.
- **Docker / Compose:** use the existing manager's recreate/redeploy operation
  for an environment change; `docker restart` does not apply it. Preserve the
  same image, persistent data mounts, credentials and other settings. Do not
  start a replacement `docker run` container just to change logging.

**Pause Stream** and **Clear Log Output** affect only the browser display; they
do not stop server logging, erase retained logs or remove them from a
**Support Bundle**. The bundle can include a complete log file, configuration
and environment information. Keep it private and share only relevant, locally
reviewed, redacted excerpts, not the whole archive. During backups, freeze/thaw
or an unresponsive-host incident, defer collection and follow
[safe diagnostics guidance](docs/TROUBLESHOOTING.md#collect-diagnostics-safely).

## CORS (Cross-Origin Resource Sharing)

By default, Pulse does **not** enable CORS (same-origin only). Configure allowed origins only when
you need cross-origin access (for example, a separate UI domain or external tooling).

### Configuring CORS for External Access

If you need to access the Pulse API from a different domain, configure **Settings → System → Network**
or use environment overrides:

```bash
# Docker
docker run -e ALLOWED_ORIGINS="https://app.example.com" rcourtman/pulse:latest

# systemd
sudo systemctl edit pulse
[Service]
Environment="ALLOWED_ORIGINS=https://app.example.com"

# Development (allow localhost)
ALLOWED_ORIGINS="http://localhost:5173"
```

Notes:

- `ALLOWED_ORIGINS` supports `*` or a comma-separated list of exact origins. When specific origins are configured, Pulse matches the request's `Origin` header against that list, writes only the matched origin to `Access-Control-Allow-Origin`, adds `Vary: Origin`, and enables `Access-Control-Allow-Credentials: true`. A wildcard `*` never enables credentialed requests.
- In production, set specific origins to avoid exposing the API to arbitrary sites.
- For local dev, Pulse auto-allows `http://localhost:5173,http://localhost:7655` when `NODE_ENV=development` or `PULSE_DEV=true`.

## Monitoring and Observability

### Scheduler Health API

#### Endpoint
```bash
pulse_api GET /api/monitoring/scheduler/health
```

First [prepare the private header file and define `pulse_api`](#usage) in the
same Bash session, using a `monitoring:read` token. Inspect the saved response
privately. A non-zero exit is not health evidence; piping an unauthenticated
error straight to `jq` can make a failed request look successful.

The response shows queue depth, circuit breakers and backoff delays. Open
circuit breakers or a growing queue usually mean that Pulse cannot reach
something, or that it is overloaded.

Use existing status and incident evidence first. The endpoint above is a
read-only status check, not proof that every workload or collector is healthy.
Collect new evidence only when Pulse is running and collection is safe; follow
[safe diagnostics guidance](docs/TROUBLESHOOTING.md#collect-diagnostics-safely)
rather than running Diagnostics during backups, freeze/thaw or an
unresponsive-host incident. Review responses locally before sharing them.

### Existing Mobile Pairings (Retirement)

Pulse Mobile and Relay retire on **31 March 2027**. Existing paired phones keep
working until then; Relay is no longer sold, and existing Relay subscribers
receive Pro features at their current price. Relay connects the app, not the
web UI. For alerts afterwards, use an ntfy, Gotify or Pushover destination and
open Pulse in the phone's browser.

- **ECDH key exchange**: App channels require ECDH key exchange verified against the server's pinned Ed25519 identity key before DATA frames are served, so the relay server never sees plaintext traffic.
- **Zero-trust relay boundary**: The phone sends its `relay:mobile:access` API token only inside the encrypted channel after Ed25519 key verification. The relay server never sees the API token and cannot impersonate paired phones.
- **Per-channel authentication**: Each mobile session authenticates independently inside its own encrypted channel, and push device tokens are registered only after the Pulse server confirms encrypted channel authentication.
- **Back-pressure**: Data limiters prevent channel flooding.
- **Existing access**: Paired-app access remains license-gated until retirement.

### Agent Command Security

**Agent commands are disabled by default.** Fresh installations mark the agent `monitoring-only` and omit `agent:exec` from its token so remote configuration cannot turn a monitoring agent into a command executor.

- Operators must explicitly opt in on the host with the combined command profile (`--enable-commands`) and an agent token carrying `agent:exec` bound to that agent.
- Zero-VPN Proxmox VE and PBS monitoring behind NAT or firewalls uses the separate read-only `/api/agent/proxmox-proxy/ws` WebSocket (`agent:report`, single-organization bound, `GET /api2/json/...` only), keeping `/api/agent/ws` restricted to `agent:exec` and continuing to reject `monitoring_collector` credentials unchanged. See [Read-Only Outbound Proxmox and PBS API Proxy](docs/AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy).
- Server-side command admission still enforces tenant, target, policy, and single-use approval checks before dispatching an approval-gated command, alongside operator action scopes (`actions:plan`, `actions:approve`, `actions:execute`, or `ai:execute`) and administrator authority.
- Command executions are logged to the audit trail, and circuit breakers halt automated AI runs after consecutive provider errors.
- See [Agent Security](docs/AGENT_SECURITY.md) for full privilege and command boundaries.

## Security Best Practices

### Credential Storage
- ✅ **DO**: Use Quick Security Setup for automatic hashing
- ✅ **DO**: Store only bcrypt hashes for passwords
- ✅ **DO**: Store only SHA3-256 hashes for API tokens
- ❌ **DON'T**: Put raw passwords or tokens in command arguments, URLs, logs or
  shared configuration files
- ✅ **DO**: Keep an agent's required raw credential and temporary API request
  files private; protect encrypted backups and keep their passphrases separate

### Authentication Setup
- ✅ **DO**: Use strong, unique passwords (16+ characters)
- ✅ **DO**: Rotate API tokens periodically
- ✅ **DO**: Use HTTPS in production environments
- ❌ **DON'T**: Share API tokens between users/services
- ❌ **DON'T**: Embed credentials in client-side code

### Verification Checklist

Review the existing deployment privately; a successful check is not a complete
security audit, and absence from one excerpt is not proof that no secret leaked.

- Protect the active credential source and its backups, including any
  deployment-supplied plaintext password. Follow
  [private authentication configuration](docs/CONFIGURATION.md#private-docker-authentication-file),
  rather than posting environment files or replacing a working installation.
- Server-side API token records contain SHA3-256 hashes; agents still require
  a private raw credential. Neither a token's shape nor a partial hint match
  proves that it is the credential used by a particular running process.
- Preserve the intended service ownership and owner-only access to sensitive
  files in the actual data directory. Review the
  [encryption and recovery limits](#encryption-scope-and-recovery); do not grant
  wider permissions or delete keys to repair a read failure.
- Review relevant existing logs, API responses and screenshots locally before
  sharing a redacted excerpt. Use the [bounded log readers](docs/TROUBLESHOOTING.md#inspect-notification-logs),
  not full logs, Support Bundles, service environments or network exports.
  Do not extract browser cookies or use **Copy as cURL** to create evidence.
- If private information was posted, use
  [disclosure containment](docs/TROUBLESHOOTING.md#if-you-already-posted-private-information).
  Removing the public copy does not revoke an exposed credential.

## Account Lockout and Recovery

### Lockout Behavior
- After **5 failed login attempts**, the account is locked for **15 minutes**
- Lockout applies to both username and IP address across login, HTTP Basic authentication, password changes, and Basic-authenticated configuration transfers
- Login form shows remaining attempts after each failure
- Clear message when locked with time remaining

### Automatic Recovery
- Lockouts automatically expire after 15 minutes
- No action needed - just wait for the timer to expire
- Successful login clears all failed attempt counters

### Manual Recovery (Admin)
Administrators with API access can manually reset a temporary lockout; this does
not reset a password or bypass SSO. First [prepare the private header file and
define `pulse_api`](#usage) in the same Bash session, using an instance-wide
(unbound or `default`-bound) `settings:write` token. Tokens bound to a
non-default organization are refused with HTTP `403`. Session-authenticated API
requests also require CSRF protection. Do not copy a session cookie into a
command.

Choose **one** request for the affected identifier and replace its placeholder
locally. A username and client IP have separate counters; resetting one does
not reset the other. This does not clear every lockout or change any credential.
Inspect the private response and the affected login's ordinary result before
considering a different identifier; do not run both examples as a batch or
repeat an uncertain POST.

```bash
# Reset lockout for a specific username
pulse_api POST /api/security/reset-lockout <<'JSON'
{"identifier":"username"}
JSON
```

Or, for the affected client IP:

```bash
# Reset lockout for an IP address
pulse_api POST /api/security/reset-lockout <<'JSON'
{"identifier":"198.51.100.100"}
JSON
```

## Troubleshooting

**Account locked?** Wait 15 minutes or contact admin for manual reset  
**Export blocked?** Check the [transfer access and direct-loopback requirements](#exportimport-protection). Do not enable unprotected network export just to clear an error.<br>
**Rate limited?** Wait for the time in the `Retry-After` header. Exports allow 5 requests in 5 minutes, and recovery 3 in 10 minutes  
**Can't sign in?** `PULSE_AUTH_USER` and `PULSE_AUTH_PASS` in the deployment override what Pulse saved itself. Check them there first  
**API access denied?** Verify the token you supplied matches one of the values created in *Settings → Security → API Access* (use the original token, not the hash), and confirm it carries the route's required scope and organization binding (a token bound to a non-default organization receives `403` on instance-wide security and system routes)<br>
**CORS errors?** Configure Allowed Origins in the UI or set `ALLOWED_ORIGINS` for your domain  
**Forgot password?** Follow the [deployment-specific recovery guide](docs/TROUBLESHOOTING.md#i-forgot-my-password). Deployment-managed credentials and identity-provider accounts need their own recovery path; deleting `.env` is not a universal reset.

---
