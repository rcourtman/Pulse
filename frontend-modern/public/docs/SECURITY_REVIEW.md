# Security Review Scope

Pulse does not currently claim an independent security certification or a
third-party penetration-test attestation. This page gives reviewers a concrete,
reproducible starting point and makes the intended trust boundaries explicit.

Before reviewing the code, read:

- [Production Deployment and Security](PRODUCTION_SECURITY.md) for the
  least-privilege deployment model and operational checklist.
- The canonical [Security Policy](../SECURITY.md) for reporting and hardening.
- [Agent Security](AGENT_SECURITY.md) for root privilege, command execution,
  guest access, and update verification.
- [Installation](INSTALL.md) for the signed, version-pinned server installer.

## First focused review packet

The [Authentication and Credential Storage Review Packet](security-review/AUTH_CREDENTIAL_REVIEW.md)
defines a narrow first assessment with explicit attacker capabilities, security
properties, source boundaries, manual review steps, and a reusable finding
template. Its baseline can be run with:

```bash
./scripts/security_review_auth_credentials.sh
```

## Suggested review boundaries

### 1. Authentication, authorization, and tenant isolation

Review browser sessions, CSRF token lifecycles, exact-origin browser write
checks for proxy-authenticated, Basic, and API-token requests, API-token
scopes, live session and token withdrawal enforcement across request bodies,
streams, downloads, and WebSockets, SAML 2.0 and OIDC SSO boundaries (including
the 15-second HTTP client timeout on OIDC IdP discovery, JWKS refresh, code
exchange, and refresh requests across both default and custom-CA clients so a
hung JWKS fetch fails instead of wedging logins, and the host-only
`PULSE_SSO_TRUSTED_ORIGINS` exact `https://` opt-in for same-host loopback and
link-local unicast SSO providers that keeps TLS verification and same-origin
redirects enabled, keys origins by IDNA ASCII host to match `net/http`
connection pooling, binds dialer relaxation to the round tripper's matched
origin context, logs and ignores invalid entries, keeps cloud metadata and
credential endpoints refused unconditionally, and is ignored in hosted Pulse
Cloud mode),
organization binding, narrow organization-owner `PUT /api/runtime/branding`
(`white_label` entitlement without instance-admin `/api/system/settings/update`
access), least-privilege licence and monitored-system ledger read scopes
(`GET /api/license/status` requiring `settings:read`,
`/api/license/monitored-system-ledger*` requiring `monitoring:read`,
`GET /api/license/entitlements` withholding `licensed_email`, `expires_at`,
`days_remaining`, `in_grace_period`, `grace_period_end`, and `payment_failed`
from API tokens without `settings:read`, and `GET /api/license/commercial-posture`
remaining authenticated-only without licensee email, expiry, or capabilities),
`GET /api/monitoring/scheduler/health` requiring `monitoring:read`,
RBAC fail-closed store handling (HTTP `503` `rbac_store_unavailable`
on store read or rejected legacy migration failures), case-insensitive
self-modification (`403` `self_modification_denied`) and self-deprovision
(`403` `self_deprovision_denied`) refusals with session revocation before RBAC
assignment deletion, instance-wide RBAC route authority, break-glass
`/api/admin/rbac/integrity` and `/api/admin/rbac/reset-admin` recovery
boundaries (4 KiB JSON cap, constant-time single-use recovery token, HTTP `408`
`request_cancelled` without consuming the token on pre-validation cancellation,
and cross-tenant `org_id` rejection), and denial behavior. Confirm that a
credential valid for one route or organization cannot acquire management,
agent, or cross-tenant authority elsewhere, and cannot keep reading after
logout or revocation.

Starting points:

- `internal/api/access_admin_handlers.go`
- `internal/api/access_admin_recovery.go`
- `internal/api/access_control_handlers.go`
- `internal/api/auth.go`
- `internal/api/authorization.go`
- `internal/api/csrf_store.go`
- `internal/api/middleware.go`
- `internal/api/oidc_service.go`
- `internal/api/oidc_service_test.go`
- `internal/api/oidc_jwks_timeout_test.go`
- `internal/api/sso_outbound.go`
- `internal/api/sso_trusted_origins_test.go`
- `internal/api/request_body_authority.go`
- `internal/api/router_routes_licensing.go`
- `internal/api/router_routes_monitoring.go`
- `internal/api/subscription_entitlements.go`
- `internal/api/license_route_scope_test.go`
- `internal/api/runtime_branding.go`
- `internal/api/runtime_branding_test.go`
- `internal/api/session_read_authority.go`
- `internal/api/token_response_authority.go`
- `internal/api/token_stream_lifetime.go`
- `internal/api/websocket_auth.go`
- `internal/api/api_token_scope_transport_integration_test.go`
- `internal/api/middleware_tenant_authorization_test.go`
- `internal/api/proxy_csrf_origin_test.go`
- `internal/api/rbac_admin_handlers_test.go`
- `internal/api/rbac_admin_recovery_test.go`
- `internal/api/rbac_admin_request_lifetime_test.go`
- `internal/api/rbac_handlers_test.go`
- `internal/api/rbac_integrity_query_test.go`
- `internal/api/rbac_reporting_auth_test.go`
- `internal/api/rbac_user_action_paths_test.go`
- `internal/api/saml_sp_boundaries_test.go`
- `internal/api/session_read_logout_test.go`
- `pkg/auth/`
- `docs/security-review/AUTH_CREDENTIAL_REVIEW.md`

### 2. Credential storage and configuration transfer

Review encryption-key creation and permissions, AES-GCM use, encrypted
configuration persistence, backup/restore behavior, and export/import
authorization. Confirm that missing or unsafe key material fails closed rather
than silently replacing a key and orphaning encrypted data.

Starting points:

- `internal/crypto/crypto.go`
- `internal/crypto/crypto_test.go`
- `internal/config/persistence.go`
- `internal/config/persistence_fail_test.go`
- `internal/api/config_transfer_authorization.go`
- `internal/api/config_transfer_authorization_test.go`

### 3. Agent privilege and command authority

Review the Linux agent's default root profile as a privileged monitoring
boundary. Confirm that command execution remains disabled by default, enabling
it does not bypass policy and approval, report-only credentials cannot acquire
execution authority, exclusive token-to-agent ownership binding (`bound_agent_id`)
refuses conflicting unexpired command-token bindings even for a live holder
while logging the conflicting token IDs and names (never raw secrets) so
operators can revoke the superseded token in **Settings → Security → API Access**
instead of reinstalling again, and agent health endpoints remain loopback-bound
unless explicitly changed. Also review the dedicated read-only
`/api/agent/proxmox-proxy/ws` channel (`proxmoxProxyAgents` session isolation,
single-organization `agent:report` admission with `bound_agent_id` and
`bound_hostname` enforcement, local `0600` `proxmox-pve-proxy.json` /
`proxmox-pbs-proxy.json` credentials, loopback TLS leaf pinning, read-only
`GET /api2/json/...` schema bounds, and continued rejection of
`monitoring_collector` tokens on `/api/agent/ws`).

Starting points:

- `cmd/pulse-agent/main.go`
- `internal/agentexec/`
- `internal/agentexec/server.go`
- `internal/agentexec/server_coverage_test.go`
- `internal/agentexec/proxmox_proxy.go`
- `internal/agentexec/proxmox_proxy_test.go`
- `internal/api/agent_command_authorization.go`
- `internal/api/agent_command_authorization_test.go`
- `internal/api/agent_exec_token_binding.go`
- `internal/api/host_agent_removal_lifecycle_integration_test.go`
- `internal/hostagent/proxmox_proxy.go`
- `internal/hostagent/proxmox_proxy_test.go`
- `scripts/install.sh`
- `docs/AGENT_SECURITY.md`

### 4. Installer and update supply chain

Review the server installer's release pinning and Ed25519 verification, agent
checksum and signature enforcement, executable validation, self-test, and
atomic replacement behavior. Also review Pro runtime switch channel resolution
(including preview `rc` resolution for running preview builds) and signed
download URL redaction (`scheme://host/path`, stripping query credentials,
fragments, and userinfo from update errors, status API, history, and logs).
Include the documented first automatic v5-to-v6 agent update limitation in the
threat model.

Starting points:

- `install.sh`
- `docs/INSTALL.md`
- `internal/agentupdate/update.go`
- `internal/agentupdate/update_http_test.go`
- `internal/updates/display_url.go`
- `internal/updates/display_url_test.go`
- `internal/updates/pro_runtime_switch.go`
- `internal/updates/pro_runtime_switch_test.go`
- `.github/workflows/create-release.yml`
- `docs/CODE_SIGNING_POLICY.md`

### 5. Discovery and outbound network boundaries

Confirm that network discovery is disabled by default, probes only the
documented Proxmox ports, honors subnet allowlists and blocklists, and applies
host, concurrency, and timeout bounds. Review outbound URL validation and SSRF
protections for integrations, probes, alert webhooks, Apprise HTTP endpoints,
and Cloud Companion off-site webhooks, including the never-allowed cloud
metadata and credential endpoint floor (`169.254.169.0/24`, `169.254.170.0/24`,
`fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`,
`168.63.129.16`, IPv4-mapped/NAT64 forms plus `6to4`/`Teredo` embedded IPv4
forms, and metadata hostnames including trailing-dot FQDNs) enforced ahead of
every allow flag and ahead of **Allowed Private IP Ranges for Webhooks** at
both URL validation and pinned dial time (with URL link-local literals parsed
via `net.IP` refused unconditionally), Cloud Companion off-site webhook
validation sharing the same cloud metadata floor and refusing private,
loopback, link-local, and shared/special-use internal ranges, AI `fetch_url`
enforcing the same unconditional cloud metadata floor ahead of
`PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS` with pre-connect
resolution and pinned-IP dialing (`DialPinnedIPs`) to close the DNS rebinding
window, save-time normalization and validation of `ollama_base_url`,
`openai_base_url`, and `zai_base_url` (returning HTTP `400` without persisting
invalid overrides), External watchdog (`/api/alerts/deadman`) save-time and
dial-time refusal of cloud metadata hostnames and addresses plus NAT64, 6to4,
Teredo, and ISATAP embedded IPv4 forms (`IsDeadManForbiddenIP`) alongside
Pulse Cloud hosted-tenant HTTP `403` refusals via `withTenantOutboundPolicy`
(leaving self-hosted LAN watchdogs unchanged) and organization backup imports
(`POST /api/config/import`) holding `archive.DeadMan.PingURL` to
`CheckTenantOutboundDestination` in `checkTenantImport` (returning HTTP `403`
with `Backup not imported.` before staging anything when refused), audit webhook save-time
validation applying the same metadata floor and embedded IPv4 checks in both
`internal/api` and `pkg/audit`, Pulse Cloud
hosted-tenant outbound refusals covering private, loopback, link-local, and
shared/special-use internal ranges (`100.64.0.0/10`, `192.0.0.0/24`,
`198.18.0.0/15`, `240.0.0.0/4`) while keeping self-hosted orgs and public-only
audit webhooks intact, and the host-only `PULSE_SSO_TRUSTED_ORIGINS` exact
`https://` opt-in for same-host loopback and link-local unicast SSO fetches
(leaving other outbound callers unchanged, binding dialer relaxation to the
round tripper's matched IDNA ASCII origin context so plain-HTTP and HTTP-proxy
dials never relax, and keeping hosted Pulse Cloud tenants on the default
boundary).

Starting points:

- `internal/config/config.go`
- `internal/discovery/`
- `pkg/discovery/`
- `pkg/securityutil/outbound_http.go`
- `pkg/securityutil/cloud_metadata_test.go`
- `internal/notifications/webhook_ssrf.go`
- `internal/notifications/webhook_delivery.go`
- `internal/notifications/webhook_metadata_floor_test.go`
- `internal/api/companion_handlers.go`
- `internal/api/companion_webhook_validation_test.go`
- `internal/ai/service.go`
- `internal/ai/service_tools_test.go`
- `internal/api/ai_handlers.go`
- `internal/api/ai_handlers_test.go`
- `internal/api/alerting/alerts.go`
- `internal/api/alerting/deadman_handlers_test.go`
- `internal/monitoring/deadman.go`
- `internal/monitoring/deadman_test.go`
- `internal/notifications/deadman_config.go`
- `internal/notifications/deadman_config_test.go`
- `internal/api/configapi/config_import_tenant_limits.go`
- `internal/api/configapi/config_import_tenant_limits_test.go`
- `internal/api/activity_audit_handlers.go`
- `internal/api/audit_handlers_test.go`
- `pkg/audit/webhook.go`
- `pkg/audit/webhook_validation_test.go`
- `internal/api/sso_outbound.go`
- `internal/api/sso_trusted_origins_test.go`
- `internal/securityutil/connection_outbound.go`
- `internal/securityutil/connection_outbound_test.go`
- `internal/securityutil/outbound_http.go`
- `internal/securityutil/tenant_outbound.go`
- `internal/securityutil/tenant_outbound_test.go`
- `pkg/securityutil/local_address_origins.go`
- `pkg/securityutil/local_address_origins_test.go`
- `pkg/securityutil/outbound_http_test.go`

### 6. Container and host separation

Review direct SSH temperature collection from Pulse containers (which logs a
security warning while still using an existing mounted private key under strict
host-key verification, rather than blocking key use), Proxmox host-agent
cluster-peer SSH sensor reads (enabled under `--enable-proxmox` unless
`--disable-cluster-peer-sensors` is set), local Docker registry credential
reads (`config.json` / credential helpers and local `X-Registry-Auth` pull
forwarding, disabled locally with `--disable-registry-credentials` or
`PULSE_DISABLE_REGISTRY_CREDENTIALS=true`, with neither host-local opt-out
overridable by centralized agent profiles), Docker/Podman socket handling,
Proxmox guest inventory opt-ins, and data-volume permissions. Confirm that
API-only Proxmox monitoring does not require Pulse software on the hypervisor.

Starting points:

- `SECURITY.md`
- `docs/AGENT_SECURITY.md`
- `docs/TEMPERATURE_MONITORING.md`
- `internal/monitoring/container_ssh_collection_test.go`
- `internal/hostagent/cluster_sensors.go`
- `internal/hostagent/proxmox_lxc_filesystems.go`
- `internal/monitoring/docker_detection.go`
- `internal/api/contract_test.go`
- `internal/dockeragent/`
- `internal/dockeragent/agent.go`
- `internal/models/profile_validation.go`

### 7. Production-scale failure behavior

Review behavior under concurrent reads and writes, stale data, partial platform
responses, retention, and large resource sets. Also review fail-fast SQLite
driver panic containment through `pkg/db.OpenSQLite` (enforced across all
production SQLite opens, including `cloudcp`), bounded 45-second `metrics.db`
write transactions, and 3-minute `metrics.db` persistence-stall detection wired
into both the independent `metrics-persistence` system alert and external
watchdog `/fail`. Pulse includes simulated
500-node API and metrics-store regression coverage. Treat that as reproducible
engineering evidence, not as a production certification.

Starting points:

- `internal/api/load_test.go`
- `internal/api/resourceapi/load_test.go`
- `pkg/db/sqlite_fatal.go`
- `pkg/db/sqlite_fatal_test.go`
- `pkg/metrics/store.go`
- `pkg/metrics/store_loadtest_test.go`
- `pkg/metrics/store_slo_test.go`
- `internal/monitoring/monitor_alerts.go`
- `internal/monitoring/system_alerts.go`

## Reproducible baseline

From a clean checkout with the documented Go and Node versions installed:

```bash
go test ./internal/crypto ./pkg/auth ./internal/agentupdate \
  ./internal/agentexec ./internal/discovery ./pkg/discovery \
  ./internal/securityutil ./pkg/securityutil

go test ./internal/api ./internal/api/resourceapi \
  -run '^TestLoad_500Node_(ConcurrentResources|ConcurrentMetricsHistory|MixedEndpoints)$' \
  -count=1

go test ./pkg/metrics \
  -run '^TestLoadTest500Nodes_WriteAndQueryIntegration$' \
  -count=1

python3 scripts/check_public_docs.py
```

These commands are a baseline, not a substitute for manual review, dependency
analysis, fuzzing, deployment-specific testing, or an independent threat model.

## Reporting findings

Please report suspected vulnerabilities privately to
<security@pulserelay.pro>. Include the affected version or commit, deployment
model, required privileges, reproduction steps, expected impact, and any
suggested containment. Do not include live credentials or customer data.

General defects and hardening suggestions that do not disclose an exploitable
weakness can use the public [issue tracker](https://github.com/rcourtman/Pulse/issues).
The canonical disclosure contact and current security guidance remain in the
[Security Policy](../SECURITY.md).
