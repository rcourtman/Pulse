# Role-Based Access Control (RBAC)

RBAC lets you define custom roles with granular permissions and assign them to users. This restricts what each user can see and do in Pulse.

**Requires:** Pro, Business, legacy Pro+, Cloud, MSP, or Enterprise/custom license with the `rbac` capability.

For plan details, see [PULSE_PRO.md](PULSE_PRO.md). For API endpoints, see [API Reference](API.md#-rbac--role-management-pro).

---

## Concepts

### Roles

A role is a named set of permissions. Each permission is an `(action, resource)` pair:

- **action**: `read`, `write`, `delete`, `admin`, or `*` in the **Settings → Security → Roles** editor. Granting `*` gives no access: use `admin` to allow every action on a resource. Backend authorization and API role definitions also recognize `plan`, `approve`, and `execute` for governed `actions` and remediation-lock controls.
- **resource**: A Pulse resource type. The **Settings → Security → Roles** editor lists `settings`, `audit_logs`, `nodes`, `users`, `license`, and `*`. Custom role definitions via the API also accept additional backend resource names such as `alerts`, `ai`, `actions`, and `discovery`.

Pulse ships with built-in roles: `admin` (full access), `operator` (manage nodes, workloads, and alerts, including `write` on `alerts` for alert policy changes), `viewer` (read-only), and `auditor` (read access to audit logs, nodes, and alerts). Only administrators and roles that name `audit_logs` can open the audit log: reading everything (`read` on `*`), as `operator` and `viewer` do, does not include it. You can create additional custom roles for more granular control.

### Role Assignment

Users can hold multiple roles. Their effective permissions are combined across all assigned roles. Explicit `deny` rules take precedence over `allow` grants. A `deny` with the action `*` covers every action on its resource.

### OIDC Group Mapping

When using OIDC/SSO, built-in roles can be automatically assigned based on group membership on every plan. See [OIDC Group-to-Role Mapping](OIDC.md#group-to-role-mapping) for configuration. Creating custom roles and manually managing user assignments require Pro RBAC.

SSO authentication is not an administrator grant. An SSO-only deployment must
map at least one trusted IdP group to the built-in `admin` role (or retain a
configured local administrator) before operators can use instance-administration
routes. Mapping a user to `operator`, `viewer`, or no role never elevates that
user merely because no local administrator is configured.

---

## Quick Start

1. Confirm a Pro, Business, grandfathered Pro+, Cloud, MSP, or Enterprise/custom license is active in **Settings → System → Plans & Billing**.
2. Go to **Settings → Security → Roles**.
3. Create roles with the permissions you need.
4. Assign roles to users.

An active licence is not an administrator grant. For self-hosted Pulse, the
public Community runtime also does not gain Pro-only hooks when a licence is
activated. Check **Settings → System → Plans & Billing** for both the licence and runtime
status before changing access. If it shows **Pro runtime missing**, eligible
systemd and Proxmox VE LXC installs can use **Switch this install to Pulse Pro**
(**Switch to Pulse Pro**) on that same **Plan** tab, and Docker installs can
follow the digest-pinned commands in **Switch this container to Pulse Pro**.
Otherwise follow its **Open Pulse Pro downloads** action, the
[Pro runtime switch guide](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime),
and the [plans guide](PULSE_PRO.md), and do not buy a second licence or reset the
data directory to clear this gate.

Keep an independent administrator recovery path while changing roles. If OIDC
group mappings are configured, the next sign-in replaces manually assigned
roles with the mapped set. Review [automatic role assignment](#automatic-role-assignment-via-oidc)
before relying on a manual assignment for continued access.

If a save or removal response is lost, use
[unconfirmed-change recovery](#a-role-or-user-change-could-not-be-confirmed)
before making another change.

### If Roles or Users is missing or unavailable

- **Controls missing:** Settings navigation checks the runtime's `rbac`
  capability and this session's permission to administer users. On standard
  self-hosted Community installs, authorised administrators see **Roles** and
  **Users** as a locked plan preview, while sessions without user-administration
  permission or environments that hide commercial surfaces do not see them. A
  missing menu entry alone does not tell you which check failed. Check the
  licence/runtime status above and use an account already authorised for user
  administration.
- **Roles are unavailable for this session** or **User access is unavailable
  for this session:** the panel cannot use this session's access. Have an
  authorised administrator review the intended assignment; do not remove proxy
  role gating or widen an agent's token to bypass a denial.
- **Failed to load roles** or **Failed to load user assignments:** a failed
  read is not proof that no roles or users exist. Use the panel's **Retry** for
  that read when access is available. Do not create or delete access records to
  test it, and keep tokens, cookies and full API responses out of reports.

### A role or user change could not be confirmed

A timeout, server error or unreadable response can happen **after** Pulse has
saved a role or removed access. It does not establish that the change failed
or was undone. Do not repeat the Save or Delete, recreate a user or role, or
restore an old permission list just to clear the warning.

Keep your working administrator session open. In **Settings → Security**, use
the read-only check for the affected panel, when offered:

- **Roles → Check saved roles** reloads saved role definitions. Review the
  affected role's permissions, not just its name.
- **Users → Check saved access** reloads saved user assignments and roles.
  Review the intended user's identity and complete role list. A saved empty
  role list means no assigned roles, not that the previous roles still apply.

These checks do not repeat the change, send a connection test or change an
account's permissions. Pulse hides the unconfirmed list and closes its editor
so an old draft cannot be mistaken for saved access. If your version does not
offer these buttons, reopen the affected panel to read its saved list before
considering another write. Do not replay the API request as a substitute.

If the read fails, access remains unknown, not empty or unchanged. Use the
panel's read retry only when the intended account has access. If the session
is refused or the account or organisation changed, return to the intended
account and organisation first. Keep existing restrictions and an independent
administrator recovery path. Do not grant broader roles, widen a token or
disable authentication to recover an unread list.

A successful read establishes the saved assignments, not that the intended
user's access works. Check [OIDC role mapping](#automatic-role-assignment-via-oidc)
before relying on a manual assignment: the next sign-in can replace it. User
removal also does not disable the upstream identity-provider account.

For [help](TROUBLESHOOTING.md#-getting-help), give the original action, time,
Pulse version, redacted error and whether the saved-state read succeeded, where
already known. Do not repeat the change to obtain evidence. Keep identities,
permission exports, tokens, cookies and full responses private.

---

## Managing Roles

### Before Using the API

Prefer **Settings → Security → Roles** and **Settings → Security → Users** for
one-off changes. API calls (`/api/admin/roles*`, `/api/admin/users*`,
`/api/admin/rbac/integrity`, and `/api/admin/rbac/reset-admin`) need licensed
`rbac`, permission to administer users, and an instance-wide (unbound or
`default`-bound) full-access (`*`) token bound to an authorised administrator.
API tokens bound to a non-default organization are refused with HTTP `403`, even
with `*` scope. A monitoring token is not enough. Do not widen an agent's token.
Changing roles, assignments or users, and `reset-admin`, also needs a token that
has no expiry. An expiring token can only read, and a write gets HTTP `403`.

Use [API authentication](API.md#-authentication) to prepare a private header
file and define `pulse_api` **in the same Bash session**. It is example code,
not an installed Pulse command. Never paste tokens or session cookies into
commands, URLs or reports, or use **Copy as cURL**. Use loopback on the Pulse
host. Remotely, use that guide's HTTPS origin with certificate verification enabled.

The helper sends one request with five-second connection and twenty-second
total limits. It prints only HTTP status and saves each response in a new
owner-only file. Inspect errors and results privately. Share only a relevant
redacted excerpt, not full responses, header files or tokens.
HTTP 401/402/403, HTTP 503 (`rbac_store_unavailable`), redirects and transport errors are not an empty role or user list.
When the RBAC store cannot be read or a legacy RBAC migration was rejected, `/api/admin/roles*` and `/api/admin/users*` fail closed with HTTP `503` (`rbac_store_unavailable`) rather than serving an incomplete list or accepting edits over unmigrated data. Check the server logs before retrying.

Role IDs must match `^[a-zA-Z0-9_-]{1,64}$` (`400 invalid_role_id`), and `POST /api/admin/roles` rejects an ID in the URL path (`400 invalid_request`). Role create/update and user-role assignment request bodies are capped at 64 KiB (`400 invalid_json`). Usernames in `/api/admin/users/{username}*` must match `^[a-zA-Z0-9._@+:-]{1,256}$` and be URL-encoded as one path segment. Only `/api/admin/users/{username}` (`GET`, `DELETE`), `/api/admin/users/{username}/roles` (`GET`, `PUT`, `POST`), and `/api/admin/users/{username}/permissions` (`GET`) are admitted (unknown suffixes return `404` and unsupported methods return `405` with an `Allow` header).

**Run one operation at a time.** Keep admin recovery access. Role deletion can
remove grants or lift deny rules. Check assignments in **Users** first.
Removing a user or clearing their role list clears assignments. The helper
won't follow redirects or retry. A timeout or partial reply can follow a saved
change. Check saved roles and intended access before another write. HTTP
success neither proves access nor disables IdP accounts.

**Role PUT replaces the complete policy.** Read the existing role from
`GET /api/admin/roles`. Preserve its exact ID, `parentId`, `priority`, and each
permission's `effect` and `conditions`, except for intended changes. Missing
`effect` means `allow`, not “keep deny”. Use lowercase `allow` or `deny`. Stop
on failed reads or missing/null `permissions`. Coordinate writers.
Re-read the list after saving, not just the write response.

### Creating a Role

**UI:** Settings → Security → Roles → New Role

Use a new role ID. Built-in roles (`admin`, `operator`, `viewer`,
`auditor`) cannot be modified or deleted. These examples use the new `alert-manager`.

**API:**
```bash
pulse_api POST /api/admin/roles <<'JSON'
  {
    "id": "alert-manager",
    "name": "Alert Manager",
    "description": "Can view and manage alerts",
    "permissions": [
      {"action": "read", "resource": "alerts"},
      {"action": "write", "resource": "alerts"},
      {"action": "read", "resource": "nodes"}
    ]
  }
JSON
```

### Listing Roles

```bash
pulse_api GET /api/admin/roles
```

### Updating a Role

**Full replacement.** [Preserve saved fields](#before-using-the-api).

```bash
pulse_api PUT /api/admin/roles/alert-manager <<'JSON'
{ "permissions": [
    {"action": "read", "resource": "alerts"},
    {"action": "write", "resource": "alerts"},
    {"action": "read", "resource": "nodes"},
    {"action": "read", "resource": "ai"}
  ], "name": "Alert Manager",
  "description": "Updated description" }
JSON
```

### Deleting a Role

```bash
pulse_api DELETE /api/admin/roles/alert-manager
```

---

## Managing User Assignments

### Listing Users and Their Roles

```bash
pulse_api GET /api/admin/users
```

SSO users are displayed using the latest configured username claim and email
when available. The `username` field remains the provider-scoped stable
principal used for authorization. Each SSO provider binds that principal to its
original verified issuer, so repointing an existing provider to a different
issuer creates separate issuer-scoped principals on subsequent logins instead of
transferring saved manual roles from the previous identity provider.

### Setting Roles for a User

Role assignments are set as a complete list — the user's roles are replaced with the provided set:

Use the stable `username` returned by the user list, not the display name or
email. URL-encode it as one path segment (for example, `:` becomes `%3A` for an
SSO principal). `jane` below is an example local username. Create the custom
role before assigning it; do not run the deletion example first.

```bash
pulse_api PUT /api/admin/users/jane/roles <<'JSON'
{"roleIds": ["alert-manager", "viewer"]}
JSON
```

To clear a user's entire role assignment, including built-in roles, send an empty list:

```bash
pulse_api PUT /api/admin/users/jane/roles <<'JSON'
{"roleIds": []}
JSON
```

Note: Users cannot modify their own role assignments (self-escalation prevention: `PUT` or `POST /api/admin/users/{username}/roles` against your own identity is refused case-insensitively with HTTP `403` `self_modification_denied` and logged as `user_roles_self_modify_denied`). Read-only `GET /api/admin/users/{username}` and `GET /api/admin/users/{username}/permissions` remain allowed on your own identity.

### License Seat Limits

When the active licence carries a user seat limit (`max_users`, such as 3 named
team seats on Pro), single-instance RBAC counts every user with at least one
assigned role as a seated user. Users with an empty role list (`[]`) do not
occupy a seat, and plans without a seat cap (such as Business, Lifetime,
Community, or grandfathered licences) allow unlimited team seats and omit
`max_users` from `/api/license/runtime-capabilities` `limits`.

- **Seat usage in Settings → Security → Users:** When a seat limit applies and
  at least one user record is loaded, the User Access summary bar shows
  `X of Y seats used`. When the instance reaches its cap, Pulse highlights that
  counter and shows **Upgrade for unlimited seats** alongside it unless
  commercial surfaces are hidden by the deployment's presentation policy.
- **Blocked new seat:** Assigning roles to a previously unseated user once the
  seat limit is reached is rejected with HTTP `402` (`feature: "max_users"`)
  and logged in the [audit log](AUDIT_LOGGING.md) as
  `user_roles_seat_limit_denied`.
- **Allowed edits at the cap:** Updating roles for an already-seated user or
  clearing a user's roles (`{"roleIds": []}`) remains allowed even when the
  instance is at its seat limit.
- **Fail-closed check:** If Pulse cannot read saved role assignments to count
  seated users, it refuses the assignment rather than bypassing the seat limit.
- **Manage Access 402 handling:** A `402` seat-limit response is a definite
  rejection, not an unconfirmed save. Pulse shows *"User seat limit reached for
  this license. Remove a seated user or upgrade your license to assign more team
  members."*, includes a **View Business plan** link when commercial surfaces
  are enabled, keeps the role editor open with your draft selections intact, and
  leaves saved assignments unchanged. Clear roles from or remove an existing
  seated user, or upgrade your licence in **Settings → System → Plans &
  Billing** (see [PULSE_PRO.md](PULSE_PRO.md)).

### Removing User Access

```bash
pulse_api DELETE /api/admin/users/jane
```

This removes the Pulse identity and all role assignments and revokes its active
sessions. Pulse revokes the user's active sessions **before** deleting the RBAC
assignment so a storage failure cannot leave an authenticated session alive
after the RBAC identity is gone. If deletion fails after session revocation,
Pulse logs `user_deprovision_failed` and returns HTTP `503`
(`rbac_store_unavailable`). You cannot remove your own current identity (refused
case-insensitively with HTTP `403` `self_deprovision_denied` and logged as
`user_deprovision_self_denied`). Removal does not disable the upstream IdP account.
A later authorized SSO login recreates the record.

### RBAC Integrity and Break-Glass Admin Recovery

Both `/api/admin/rbac/integrity` and `/api/admin/rbac/reset-admin` require
licensed `rbac`, `admin` permission on `users`, instance-administrator
authority, and an instance-wide (`*`) token when called with an API token. Both
reach the RBAC provider directly so they remain available even when a rejected
legacy migration causes `/api/admin/roles*` and `/api/admin/users*` to fail
closed with HTTP `503` (`rbac_store_unavailable`).

- **`GET /api/admin/rbac/integrity`** checks RBAC data integrity for the
  authenticated context organization (or an explicit `org_id` query parameter
  matching that context organization). Supplying `org_id` more than once returns
  HTTP `400` (`invalid_query`), a malformed ID returns HTTP `400`
  (`invalid_org_id`), and requesting a different organization returns HTTP `403`
  (`access_denied`).
- **`POST /api/admin/rbac/reset-admin`** performs a break-glass administrator
  role reset from a JSON body capped at 4 KiB containing `username`, a
  single-use `recovery_token` validated in constant time (HTTP `403`
  `invalid_token` when invalid or expired), and an optional `org_id` matching
  the authenticated context organization (HTTP `403` `access_denied` otherwise).
  If the request ends before token validation begins, Pulse returns HTTP `408`
  (`request_cancelled`) without consuming the one-use recovery token. To get a
  token, use `generate_token` in
  [Recovery sessions](API.md#recovery-sessions-direct-loopback) on the Pulse
  host, then read it from `.recovery_token` in the Pulse data directory. Send
  `reset-admin` from the same host too, because the token only works from the
  address that requested it.

---

## Automatic Role Assignment via OIDC

If you use an OIDC identity provider, Pulse can automatically assign roles based on group membership on each login.

Mapping groups to the built-in `admin`, `operator`, and `viewer` roles is part of Community SSO. Creating custom roles and manually managing user assignments require Pro RBAC.

**UI:** Settings → Security → Single Sign-On → Group Role Mappings

**Environment variable** (legacy env-configured OIDC provider only — it does not apply to providers created through the UI or the SSO provider API):
```bash
# Format: group1=role1,group2=role2
OIDC_GROUP_ROLE_MAPPINGS="oidc-admins=admin,oidc-operators=operator,oidc-viewers=viewer"
```

How it works:
- On each login, Pulse reads the user's groups from the OIDC groups claim.
- Matching groups are mapped to Pulse roles.
- A user can receive multiple roles from multiple group mappings.
- Once a provider has any group role mappings configured, the mapping is authoritative: on every login the user's role assignments are replaced with whatever the mapping resolves to. A login that matches no mapped group resolves to an empty set, which clears the user's existing role assignments. Watch for identity providers that silently drop the groups claim (see the Entra ID group overage warning in [OIDC.md](OIDC.md#microsoft-entra-id-formerly-azure-ad)) — to Pulse that looks the same as losing every group.
- Logins that assign at least one role are logged to the [audit log](AUDIT_LOGGING.md) as `sso_oidc_role_assignment` events for OIDC providers and `saml_role_assignment` events for SAML providers. A login that clears a user's roles does not write either event.
- If a configured group mapping references a deleted or missing role, Pulse replaces the user's saved roles with only the mapped roles that exist, and refuses sign-in (`session_failed`) if saved roles cannot be replaced.
- Removing all group role mappings from a provider clears roles that an earlier mapping saved on the user's next login, while keeping roles assigned manually by an administrator.
- OIDC provider requests (discovery, code exchange, token refresh, and JWKS key refresh, on both default and custom CA bundle clients) enforce a 15-second HTTP timeout so a stalled `jwks_uri` fetch fails cleanly and lets the next login fetch fresh keys rather than blocking sign-ins and role sync until restart. Those requests use Pulse's restricted SSO outbound transport, which allows private LAN identity providers while blocking loopback, link-local, multicast, unspecified, and all cloud metadata/credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`, and `metadata.google.internal` / `metadata.goog` with or without a trailing dot) by default. On self-hosted servers where a same-host IdP is reachable only via loopback or a link-local gateway, `PULSE_SSO_TRUSTED_ORIGINS` can opt in exact `https://` origins for SSO fetches while keeping TLS verification, same-origin redirects, and the cloud-metadata block enforced (hosted Pulse Cloud ignores it).

See [OIDC documentation](OIDC.md#group-to-role-mapping) for full configuration details.

---

## Organization Roles (Enterprise/Internal Multi-Org)

In Enterprise/internal multi-organization deployments, each organization has its own role hierarchy:

| Role | Permissions |
|------|------------|
| **Owner** | Full control. Can transfer ownership and delete the org. |
| **Admin** | Manage members, shares, and org settings. Cannot transfer ownership. |
| **Editor** | Read/write access to org resources. Cannot manage members. |
| **Viewer** | Read-only access to all org data. |

These organization roles are separate from the RBAC custom roles described above. Organization roles control access within a specific internal organization, while RBAC roles control access to Pulse features globally.

Organization owners and admins manage organization-scoped infrastructure, alert rules, notification destinations (in a signed-in session), organization-scoped Advanced Reporting (`/api/admin/reports/*`: `settings:read` with `read` on `nodes` for catalog, generation, exports, and listing schedules, and `settings:write` with `admin` on `nodes` for schedule changes, with the `advanced_reporting` entitlement required beyond `/api/admin/reports/catalog`), and, when the runtime carries the `white_label` entitlement, application and report branding via `PUT /api/runtime/branding` without gaining instance-admin access to `/api/system/settings/update`, host LAN discovery (`/api/discover`, reflected by `settingsCapabilities.discoveryRead` on `/api/security/status`), audit log and audit webhook administration (`/api/audit*`, `/api/admin/webhooks/audit`), or instance-wide RBAC administration (`/api/admin/roles*`, `/api/admin/users*`, `/api/admin/rbac/integrity`, `/api/admin/rbac/reset-admin`). Pending action approval queues (`/api/ai/approvals`, `/api/actions/pending`) require the `approve` capability on `actions` (reflected by `settingsCapabilities.actionApprove`).

Across Alerts, Maintenance, Machines, Docker, Actions, Patrol, and resource Manage tabs, the UI mirrors these session and token boundaries so read-only/demo viewers, non-admin sessions, and scoped API tokens do not see doomed mutation buttons or dead configuration links:

- **Alerts & Maintenance:** Per-alert triage and verification writes (acknowledge, snooze, clear, incident notes, per-resource monitoring-policy changes, and Maintenance Verification writes) require a writable session with `monitoring:write`. Alert-policy mutations (**Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on delivery**, and clearing **Alerts → History**) follow `settingsCapabilities.alertPolicyWrite` (`requireAlertPolicyManager` + `monitoring:write`), admitting instance administrators, organization owners/admins, browser/proxy users with an explicit RBAC `write` grant on `alerts` (such as the built-in `operator` role), and API tokens with `monitoring:write` (with configuration tabs also requiring `settings:read` for scoped API tokens). The **Notifications** tab and delivery-activity links require `settings:read` and, for browser sessions, instance-administrator or organization owner/admin authority (`RequireOrgManager`), so non-admin RBAC alert operators save threshold and schedule edits without accessing `/api/notifications/*`. Sessions that can view **Thresholds** or **Schedule** without alert-policy write capability see an inline notice distinguishing a read-only session from missing `monitoring:write` while keeping saved thresholds, **Alert Delay (s)** disclosures, overrides, notes, and schedules readable with mutation controls disabled or hidden. Inside **Notifications**, editing webhooks, email, or Apprise destinations and running tests or rehearsals require `settings:write` (`RequireOrgManager` + `settings:write`), editing **External watchdog** requires alert-policy write (`monitoring:write`), and editing **Mobile push** requires a writable instance-administrator session with `settings:write`. Sessions with `settings:read` but without the needed write scope keep truthful inspection of saved destinations, delivery health/logs, and rehearsal results with an inline scope notice. Notification queue retry/dismiss controls require an instance-administrator session or instance-wide API token with `settings:write`. Read-only sessions keep truthful health banners and direct **Timeline** inspection. Sessions that cannot read notification health skip that check rather than showing a false unavailable warning.
- **App shell & global notices:** Pulse loads the organization list (`GET /api/orgs`) only for sessions with `settings:read`. A scoped API token without it keeps an organization it already selected, or stays unbound so the server resolves an organization-bound token to its own organization, and the organization switcher is hidden. Global notices stay visible to every viewer, but their Settings links follow the same boundaries: **Open license settings** on the commercial migration notice requires `settings:read` and instance system-settings access (`systemSettingsRead`), **Enable Security** on the security warning requires `settings:read`, **View History** after a server update requires `settings:read` and `systemSettingsRead`, and the Pulse Mobile settings link under Alerts push destinations requires `settings:read` and `relayRead`. All four links are hidden in read-only sessions.
- **Server updates & appearance:** The global server update banner is shown only on self-hosted sessions that can read instance system settings (`systemSettingsRead`), so non-admin users, organization-only managers, and hosted Pulse Cloud sessions do not inherit a cached update banner from `localStorage`. In-app update apply controls require a writable instance-administrator session (or API token) with `settings:write`. Theme and full-width layout toggles persist to `/api/system/settings/update` only for writable instance-administrator sessions with `settings:write`. Non-admin, read-only, and scoped sessions without `settings:write` still toggle theme and full-width layout locally in `localStorage` without triggering `403` errors.
- **Machines & Docker:** Removing a machine in **Machines** requires a writable org-admin session or an API token with `settings:write` (`RequireOrgAdmin` + `settings:write`). Docker host update checks and **Docker live logs** require a writable org-admin session or an API token with `docker:manage` (`RequireOrgAdmin` + `docker:manage`). Docker **port check** suggestions require a writable org-admin session (with availability settings access) or an API token with both `settings:read` and `settings:write`, and skip background suggestion polls when unavailable.
- **Actions & Docker container controls:** Viewing **Alerts → Actions** (`/actions`) and **Docker → Applications → Service deployments** history requires administrator privileges or a role or token with action-approval access (`settingsCapabilities.actionApprove`). Sessions without it skip action-list and deployment-history requests and see an access-restricted notice instead of `403` errors. Checking Patrol's Watch-only status on **Actions** also requires instance-administrator `settings:write` authority. In read-only or demo sessions, per-container **Update** buttons are hidden (keeping update status badges visible), and container start/stop/restart controls are hidden in the resource detail drawer and shown as `—` in the Docker table.
- **Patrol & shared platform health notices:** Across **Patrol** (`/patrol`, `/patrol/protection`, and `/patrol/activity`), reading `/api/settings/ai` and showing **Settings** links (including **Check Patrol model**) require `settings:read` and `settingsCapabilities.pulseIntelligenceRead` (with links hidden in read-only sessions), Patrol configuration and autonomy changes require an editable instance-administrator session with `settings:read` and `settings:write`, starting a run requires an editable session with `settingsCapabilities.patrolRun`, triaging findings requires an editable session with `ai:execute` (replacing **Finding options** with a direct **Copy summary** button when withheld), writing finding or dismissal notes, starting or re-running investigations (**Investigate**, **Re-investigate**), and managing objectives require an editable session with `ai:execute` and `settingsCapabilities.actionApprove` (keeping existing notes readable and proposed-action review buttons labeled **View action** when the session can inspect but not act), and creating (**Create rule from this**) or removing manual suppression rules or opening `/settings/infrastructure` links from Patrol (including the commands-off diagnosis notice) or shared platform health notices (outdated agent and outdated sensor setup) requires an editable session with `settingsCapabilities.infrastructureRead` (plus `ai:execute` for suppression rules) while keeping the diagnosis and health notices visible to every viewer. See [Operational Trust](OPERATIONAL_TRUST.md) for the complete endpoint matrix.
- **Resource Manage tab:** In a resource's **Manage** tab (`PUT`/`DELETE /api/resources/{id}/operator-state`), browser and proxy sessions require `settingsCapabilities.actionApprove` in addition to monitoring-metadata write access to change **Lifecycle**, **Never auto-remediate**, or **Automatic action limits**, or to use **Clear all overrides** while any of those remediation fields is non-default (API tokens keep `monitoring:write` or `*`). Non-admin sessions without action-review access keep truthful readback of those fields and can still update monitoring mode, priority, notes, and maintenance windows cleanly.

Provider-hosted MSP uses a different boundary: each client workspace is its own isolated Pulse runtime. RBAC inside that runtime controls access for that client, and the provider control plane handles account-level staff access and handoff.

See [Multi-Tenant Organizations](MULTI_TENANT.md) for details.

---

## Example: Team Setup

A typical team configuration:

| User | Role | Access |
|------|------|--------|
| alice | `admin` | Full access to everything |
| bob | `operator` | Can view nodes/VMs and manage alerts |
| carol | `viewer` | Read-only access to monitoring views and metrics |
| monitoring-bot | API token with `monitoring:read` scope | Automated alert polling |

---

## Related Documentation

- [Plans and Entitlements](PULSE_PRO.md) — RBAC availability by plan
- [OIDC / SSO](OIDC.md) — Automatic role assignment from identity providers
- [Audit Logging](AUDIT_LOGGING.md) — Track role changes and access events
- [Multi-Tenant Organizations](MULTI_TENANT.md) — Organization-level roles
- [API Reference](API.md#-rbac--role-management-pro) — RBAC API endpoints
- [Security Policy](../SECURITY.md) — Core security model
