# Authentication and Credential Storage Review Packet

This packet defines the first focused external review boundary for Pulse. It is
an invitation to inspect and challenge the implementation. It is not a claim
that an independent review has already happened.

## Review objective

Assess whether Pulse keeps authentication, authorization, tenant isolation,
credential storage, and configuration transfer within their documented trust
boundaries. Findings should identify a concrete path from attacker capability
to security impact.

Test against a named commit so that every observation can be reproduced.

## In scope

- Browser session authentication, CSRF token lifecycle (4-hour TTL, 3-hour 55-minute cookie cap, proactive GET refresh), and logout behavior
- Password hashing and password policy enforcement
- API token generation, hashing, comparison, scope enforcement, and revocation
- Live session and API-token withdrawal enforcement across request-body reads, SSE log streams, ZIP support-bundle downloads, and WebSocket connections
- Organization binding, narrow organization-owner `PUT /api/runtime/branding` (`white_label` entitlement without instance-admin `/api/system/settings/update` access), and cross-tenant denial behavior
- Least-privilege licence and monitored-system ledger read scopes (`GET /api/license/status` requiring `settings:read`, `/api/license/monitored-system-ledger*` requiring `monitoring:read`, `GET /api/license/entitlements` withholding licensee billing fields from API tokens without `settings:read`, and `GET /api/license/commercial-posture` exposing only non-email banner posture)
- RBAC fail-closed store handling (HTTP `503` `rbac_store_unavailable` on read or rejected legacy migration failures), case-insensitive self-modification (`403` `self_modification_denied`) and self-deprovision (`403` `self_deprovision_denied`) refusals with session-revocation-before-delete ordering, instance-wide RBAC route authority, and break-glass `/api/admin/rbac/integrity` plus `/api/admin/rbac/reset-admin` recovery boundaries
- Proxy authentication, forwarded request boundaries, and exact-origin CSRF checks on proxy-auth, Basic, and API-token browser writes
- OIDC and SAML 2.0 authentication boundaries, including SP-initiated SAML login cookie binding, single-use replay rejection, default-off `allowIdpInitiated`, validated SP-initiated SLO, issuer-scoped SSO principals, fail-closed group-role mapping replacement, the 15-second OIDC IdP HTTP client timeout across default and custom-CA clients, and the host-only `PULSE_SSO_TRUSTED_ORIGINS` exact `https://` opt-in for same-host loopback and link-local unicast SSO fetches (ignored in hosted Pulse Cloud mode)
- Authorization for configuration export and import
- Encryption key creation, permissions, migration, and validation
- AES-GCM encryption and decryption behavior
- Failure behavior when encrypted data exists without usable key material
- Secret redaction, allowlisted support-bundle summaries, signed Pro download URL query-string stripping (`scheme://host/path`), and API responses that represent credential presence

## Out of scope

- Security of an external identity provider itself
- Security of the operating system, reverse proxy, or container runtime
- Agent command authority, update delivery, network discovery, and SSRF
- Availability testing against a production Pulse installation
- Customer data or credentials from any real deployment

Those boundaries remain valid review targets, but they should be handled as
separate packets so that evidence and conclusions stay precise.

## Attacker capabilities to consider

1. An unauthenticated network client can reach the Pulse HTTP service.
2. An authenticated user has the least privileged available role.
3. A caller holds a valid API token with one narrow scope.
4. A tenant user knows or guesses another organization identifier.
5. A reverse proxy supplies forwarded identity and network headers.
6. A local user can read a copied data directory but not the original key.
7. An operator restores encrypted configuration without the matching key.
8. A caller sends a malformed, oversized, or partial import request.

Root access to the running Pulse host is not treated as a boundary that
application-level encryption can defeat. The review should still report any
unnecessary secret exposure that would increase the impact of host compromise.

## Security properties to verify

- Protected routes deny access when identity is missing or invalid.
- A credential cannot gain authority outside its assigned scopes.
- Browser session writes enforce `X-CSRF-Token` against live server-side session tokens, and cross-site browser writes using proxy-auth, Basic, or API-token credentials enforce exact-origin checks.
- Logged-out sessions and revoked or narrowed tokens lose access promptly on in-flight request bodies, SSE streams, ZIP support-bundle downloads, and open WebSocket connections.
- SP-initiated SAML responses are accepted at most once from the initiating browser within their 10-minute window, IdP-initiated assertions stay disabled by default, and repointing an SSO provider to a different issuer does not transfer saved roles across issuer-scoped principals.
- OIDC IdP discovery, JWKS refresh, code exchange, and refresh requests enforce a 15-second HTTP client timeout on both default and custom-CA clients, and host-configured `PULSE_SSO_TRUSTED_ORIGINS` relaxes loopback and link-local unicast checks only for exact IDNA ASCII `https://` SSO origins bound to the round tripper's request context while keeping TLS verification, same-origin redirects, unconditional cloud metadata refusals, and hosted Pulse Cloud defaults intact.
- Organization selection cannot bypass tenant authorization.
- Management operations require management authority.
- Export and import authorization happens before request bodies are consumed
  or state can change.
- Failed import or export requests do not mutate configuration or trigger a
  reload.
- Stored API tokens and passwords are one-way hashed where the runtime only
  needs comparison.
- Reversible secrets use authenticated encryption with unique nonces.
- Encryption key files reject unsafe permissions, symlinks, invalid material,
  and unexpected replacement.
- Existing encrypted data without its key fails closed instead of creating a
  replacement key.
- API responses and support-bundle `system-info.json` summaries expose only
  allowlisted diagnostic metadata or credential presence without returning
  stored secret values or arbitrary process environment variables, and signed
  Pro download URLs strip query-string credentials, fragments, and userinfo to
  `scheme://host/path` in update errors, status responses, history, and logs.
- Organization-admin white-label edits via `PUT /api/runtime/branding` require
  the `white_label` entitlement and `settings:write`, stay bounded to the
  branding fields (256 KiB payload limit), and do not grant access to
  instance-admin `/api/system/settings/update`.
- Licence and monitored-system ledger endpoints enforce least-privilege read
  scopes: `GET /api/license/status` requires `settings:read`,
  `GET /api/license/monitored-system-ledger` plus its `/explain` and `/preview`
  POST routes require `monitoring:read`, `GET /api/license/entitlements` omits
  `licensed_email`, `expires_at`, `days_remaining`, `in_grace_period`,
  `grace_period_end`, and `payment_failed` for API tokens lacking
  `settings:read`, and `GET /api/license/commercial-posture` stays
  authenticated-only without exposing licensee email, licence expiry, or
  capabilities.
- RBAC management routes (`/api/admin/roles*` and `/api/admin/users*`) require
  instance-wide authority, fail closed with HTTP `503` `rbac_store_unavailable`
  when store reads or legacy migration fail, refuse case-insensitive
  self-modification (`403` `self_modification_denied`) and self-deprovision
  (`403` `self_deprovision_denied`), and revoke active user sessions before
  deleting the RBAC assignment. Break-glass `/api/admin/rbac/integrity` and
  `/api/admin/rbac/reset-admin` reject cross-tenant `org_id` values (`403`),
  enforce a 4 KiB JSON cap and constant-time single-use recovery token on
  `reset-admin`, and return HTTP `408` `request_cancelled` without consuming
  the token when cancelled before validation.

## Source map

Authentication and authorization:

- `internal/api/access_admin_handlers.go`
- `internal/api/access_admin_recovery.go`
- `internal/api/access_control_handlers.go`
- `internal/api/auth.go`
- `internal/api/auth_principal_identity.go`
- `internal/api/authorization.go`
- `internal/api/csrf_store.go`
- `internal/api/router.go`
- `internal/api/router_routes_auth_security.go`
- `internal/api/router_routes_licensing.go`
- `internal/api/subscription_entitlements.go`
- `internal/api/license_route_scope_test.go`
- `internal/api/router_routes_registration.go`
- `internal/api/runtime_branding.go`
- `internal/api/runtime_branding_test.go`
- `internal/api/security.go`
- `internal/api/security_tokens.go`
- `internal/api/session_store.go`
- `internal/api/session_read_authority.go`
- `internal/api/request_body_authority.go`
- `internal/api/token_response_authority.go`
- `internal/api/token_stream_lifetime.go`
- `internal/api/websocket_auth.go`
- `internal/api/middleware.go`
- `internal/api/middleware_tenant.go`
- `internal/config/api_tokens.go`
- `internal/api/oidc_handlers.go`
- `internal/api/oidc_service.go`
- `internal/api/saml_handlers.go`
- `internal/api/saml_service.go`
- `internal/api/sso_load_state.go`
- `internal/api/sso_management_admission.go`
- `internal/api/sso_outbound.go`
- `internal/config/sso.go`
- `internal/api/api_token_scope_transport_integration_test.go`
- `internal/api/log_bundle_authority_test.go`
- `internal/api/log_stream_auth_test.go`
- `internal/api/oidc_jwks_timeout_test.go`
- `internal/api/oidc_legacy_callback_recovery_test.go`
- `internal/api/proxy_csrf_origin_test.go`
- `internal/api/rbac_admin_handlers_test.go`
- `internal/api/rbac_admin_recovery_test.go`
- `internal/api/rbac_admin_request_lifetime_test.go`
- `internal/api/rbac_handlers_test.go`
- `internal/api/rbac_integrity_query_test.go`
- `internal/api/rbac_reporting_auth_test.go`
- `internal/api/rbac_user_action_paths_test.go`
- `internal/api/router_csrf_middleware_test.go`
- `internal/api/saml_callback_policy_test.go`
- `internal/api/saml_sp_boundaries_test.go`
- `internal/api/security_tokens_lifecycle_test.go`
- `internal/api/session_read_logout_test.go`
- `internal/api/session_store_test.go`
- `internal/api/saml_service_test.go`
- `internal/api/sso_oidc_issuer_test.go`
- `internal/api/sso_provider_write_authority_test.go`
- `internal/api/sso_trusted_origins_test.go`
- `internal/api/middleware_tenant_authorization_test.go`
- `pkg/auth/`
- `pkg/securityutil/local_address_origins.go`
- `pkg/securityutil/local_address_origins_test.go`

Credential storage, diagnostics redaction, and configuration transfer:

- `internal/crypto/crypto.go`
- `internal/crypto/crypto_test.go`
- `internal/config/persistence.go`
- `internal/config/persistence_fail_test.go`
- `internal/api/config_transfer_authorization.go`
- `internal/api/config_transfer_authorization_test.go`
- `internal/api/log_bundle.go`
- `internal/api/log_handlers.go`
- `internal/updates/display_url.go`
- `internal/updates/display_url_test.go`

## Reproducible baseline

From a clean checkout of the commit under review, run:

```bash
./scripts/security_review_auth_credentials.sh
```

The script prints the tested commit, records the Go toolchain version in its
output, runs the focused package and authorization tests, verifies that every
named API security regression still exists before running it, and validates
the public documentation mirrors. The explicit inventory prevents a renamed
or deleted test from becoming a silent successful no-op. A passing result is
regression evidence only. It does not prove that the implementation is free
of vulnerabilities.

## Manual review procedure

1. Trace each authentication method from request parsing to the final user and
   token context.
2. Build a route matrix for anonymous sessions, user sessions, proxy identity,
   unrestricted tokens, and narrowly scoped tokens.
3. Trace organization selection before and after authorization decisions.
4. Trace export and import requests from authorization through body reads,
   persistence, reload, and error handling.
5. Trace every stored secret from input through hashing or encryption to API
   serialization and logging.
6. Exercise malformed credentials, stale sessions, revoked tokens, conflicting
   organization identifiers, forwarded loopback claims, and missing key files.
7. Record any assumption that depends on deployment configuration rather than
   application enforcement.

Use only disposable local data. Do not test against a community member or
customer installation without the operator's explicit permission.

## Requested output

Use the [finding template](FINDING_TEMPLATE.md) for each confirmed issue or
material hardening gap. A useful report contains:

- The exact tested commit and deployment mode
- Required attacker access and privileges
- Minimal reproduction steps
- Expected and observed behavior
- Security impact and affected boundary
- Relevant source locations and test evidence
- A practical containment or remediation suggestion when known

Send suspected vulnerabilities privately to <security@pulserelay.pro>. General
hardening suggestions without an exploitable path can use the public issue
tracker after confirming that publication does not expose a weakness.
