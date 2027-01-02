# Security Privacy Contract

## Contract Metadata

```json
{
  "subsystem_id": "security-privacy",
  "lane": "L14",
  "contract_file": "docs/release-control/v6/internal/subsystems/security-privacy.md",
  "status_file": "docs/release-control/v6/internal/status.json",
  "registry_file": "docs/release-control/v6/internal/subsystems/registry.json",
  "dependency_subsystem_ids": [
    "agent-lifecycle",
    "api-contracts"
  ]
}
```

## Purpose

### A permission list keeps unconditional grants (1 January 2027)

A user's permission list treats two grants for the same action, resource and effect as one only when their conditions are the same too. An unconditional grant is listed beside a conditional one. Access decisions never used this list and are unchanged.

### Security and privacy settings lead with what to know first (27 December 2026)

Usage data says on the page that Pulse sends it, what is sent, including the
rotating install ID, how long it is kept, what is never sent and that the switch
beside it turns it off, in every language. The full list of fields is behind the question mark beside it and in
the payload preview. The Security Overview shows its checks as one ruled list.
A check that is off, and every recommended step, stays visible. The generic list
of best practices is gone, because the page's own recommendations replace it.

### A configuration import cut short is settled at startup (24 December 2026)

`ImportConfig` journals its targets and the fences it raises in `.import-journal.json` before the first change. `RecoverInterruptedImports` runs once in `pkg/server/server.go` before any configuration is read: it restores every previous file, or keeps the imported ones once the journal says committed. A new import settles an older journal first, and a file saved after the crash is kept. The telemetry consent fence stays raised after a committed recovery, and a rollback that fails in a running process stays fenced as before.

### Any sealed file blocks a replacement encryption key (24 December 2026)

A missing `.encryption.key` is regenerated only when the data directory holds none of the stores in `sealedFilePatterns`, including their backups. Add every new sealed store there. Other `.enc` files do not count: the licence key seals `license.enc` and `activation.enc`, and a settings export may be named `pulse-config.enc`.

### Agent rollback runs only the binary it replaced (24 December 2026)

After a self-update, `cmd/pulse-agent/main.go` restores the previous executable, which the updater kept beside the installed one, when the new version keeps failing to start. The backup and its trial record live in the install directory, so writing them needs the same access as replacing the agent. Signature and checksum checks on every download are unchanged.

### Recovery posture exclusion lookup preserves tenant isolation and alert write authority (21 December 2026)

`internal/api/router.go` wires `RecoveryHandlers.SetAlertConfigProvider` through the tenant-scoped `configHandlers.Monitor(ctx)` resolver (`#4909`) without broadening `/api/recovery/postures` read scope or weakening `/api/alerts/config` write enforcement (`TestAlertPolicyRoutesAdmitRBACAlertWriteGrant`).

### Per-PBS `VerificationExpected` config field leaves credentials and auth boundaries unchanged (21 December 2026)

`internal/config/config.go` adds non-secret boolean pointer `PBSInstance.VerificationExpected` (`verificationExpected,omitempty`) and deep-copies PBS pointer/slice fields in `Config.DeepCopy()` (`#5181`). No credential storage, redaction, authentication, or outbound policy changes. Covered by `TestPBSInstanceVerificationExpectedPersistenceAndClone`.

### Cloud Companion localized copy and credential redaction boundaries (1 December 2026)

The EN/DE/ES/FR message catalogs add localized titles and descriptions for the Stage 2 `cloudCompanion` Settings tab without exposing stored webhook URLs or browser remote access tokens. Covered by `settingsLocalization.test.ts` and `internal/api/companion_handlers_test.go`.

Live Docker log requests require local read consent, a caller with Docker
management authority and the bound agent report identity. Raw paths, shell
commands and remote URLs are absent from reviewed Compose action requests.
Daemon membership, an operator-registered deployment source, an immutable
image and the complete approval digest bind each source operation.

### API-token control follows live authority through its transaction (17 November 2026)

An admitted token snapshot does not grant a later credential mutation. Token
creation, metadata/scope edits, revocation and rotation resolve that caller's
live ID, credential hash and principal while holding the same configuration
writer lock as the saved inventory transition. A slow request body or a wait
for configuration ownership cannot outlive credential withdrawal. Current
expiry, runtime-role validity, settings-write scope, organization access and
the admitted instance boundary apply before target/grant checks or mutation.
Those target and grant checks use the current caller, not its earlier scopes.
Revoked, expired, replaced or differently owned credentials receive 401;
a still-valid credential that lost a needed privilege receives 403. Refused
writes neither issue a secret nor change the live or saved credential inventory.

Valid self-rotation, self-revocation and self-narrowing remain possible. The
shared issuer retains its existing organization-scoped relay compatibility;
this adds no Mobile capability. Session/proxy admission stays with existing
route policy. Body reads, audit destinations and HTTP output remain outside
configuration ownership, and persistence failure retains existing rollback.
`internal/api/security_token_withdrawal_test.go` exercises paused registered
routes with independent durable admin withdrawal, old admitted transactions,
current grant containment and live self-change. Existing token tests retain
their target/organization, private snapshot, failed-save and I/O boundaries.
These synthetic proofs do not establish historical exposure, original-client
recovery or installed availability.


### Public OIDC login bounds input before IdP work (16 November 2026)

`handleSSOOIDCLogin` reuses the existing whole-document 16 KiB security JSON
admission for its optional POST body, before callback resolution, cached-service
matching or lazy IdP discovery. The limit does not trust Content-Length and
also covers ignored fields and trailing whitespace. Oversized input returns
413 and malformed/extra documents return 400 with fixed errors; neither can
create state, replace a service, erase another pending login or set a cookie.
Method and enabled-provider checks still run before reading the body.
Valid POSTs re-resolve the enabled provider after that potentially slow read,
so a management withdrawal, missing OIDC config or replacement during input
cannot be undone by lazy initialization of the earlier client snapshot. The
request ownership regression holds this boundary for cold and warm services.

The ordinary GET login used by the web UI and valid bounded POST calls retain
the existing return-path sanitization, client/redirect binding, nonce, S256
PKCE and single-use state. No permissions, trust settings, credentials or saved
configuration change. `internal/api/oidc_login_request_test.go` uses cold/warm
services, observed streaming readers and a guest-local IdP to verify admission
and compatibility. These are source-fixture controls, not historical exposure,
original-client recovery or installed protection.

### Tenant appliance policy follows each connection (14 November 2026)

The existing tenant destination rule is enforced at each new TrueNAS REST or
WebSocket connection and VMware vCenter HTTP connection, not only before a
save/test. One bounded DNS answer is checked in full, then the dialer connects
only to those numeric addresses. A later dial/reconnect resolves and checks
again. Proxies are not used for tenant appliance connections because a proxy
could independently resolve the original name. Original HTTP Host, TLS SNI,
CA/fingerprint validation, credentials and same-host redirect rules are retained.
LAN/VPN private addresses remain allowed for self-hosted/provider tenants and
excluded for Pulse Cloud tenant saves; local/link-local/metadata addresses stay
excluded in both. Ordinary instance-managed proxy/dial behavior is unchanged.

TrueNAS and VMware saves stamp server-owned `outboundPolicy` provenance from
the authenticated request. Supplied JSON cannot clear or widen it; it is omitted
from public connection projections. Pollers reload it from encrypted storage,
and a policy change rebuilds the client. An explicit instance-authority save
can take ownership without a tenant restriction. Old records have no saving-actor
provenance and retain their existing behavior: this repair does not establish
retroactive protection for them. Unknown nonempty saved policies fail closed.
Other connection families are not claimed to gain dial-time protection here.
Failed polls retain prior inventory/success timestamps and report their error,
not healthy empty state. No History, authority or saved credential is deleted.

`pkg/securityutil/validated_dial_test.go` holds the one-resolution/pinned-IP,
mixed-answer, rebinding, LAN/Cloud and failure rules. Registered appliance
`tenant_outbound_test.go` tests use synthetic resolver changes and local
listeners through real REST, WebSocket and VMware authentication consumers.
`internal/api/appliance_outbound_policy_test.go` and config
`connection_outbound_test.go` hold authenticated save/input/projection and
fresh encrypted reload. Monitoring `appliance_outbound_policy_test.go` exercises
warm-client replacement, cold saved polling, failed-observation retention and
explicit instance-managed recovery. These are offline fixture proofs, not
original-appliance recovery, installed protection or historical exposure.


### Local helper work cannot restart its operation allowance

The typed client advertises only the budget remaining after preparation and
dialing. The server charges peer resolution and request ingress to that
connection's allowance and does not dispatch an already-expired operation.
Existing peer UID admission, closed operations, bounded frames, payload-free
auditing, typed deadline errors and durable update transactions remain intact.
`internal/agenthelper/operation_budget_test.go` verifies wire budgets and
cooperative provider lifetime through the actual client/server paths, alongside
the existing admission, cancellation and update recovery suites. This changes
no credential, permission, report field, rendered state or data category; it
neither measures exposure nor establishes original-host recovery. Noncooperative
providers are not forcibly preempted, and disconnect is not rollback.

### Container log lines leave a host only by local opt-in (13 November 2026)

Log text is content. A default agent never reads it. An operator can turn on
`--enable-failure-logs` on a host, and nothing else can: the setting is not in
remote configuration and the server has no request that reads a log. This is
the custom-sensors pattern, a local boundary with fixed rules, and not a
read-only command mode: the server never chooses a container, a path or a
line count.

What then crosses the boundary is bounded twice and masked twice, on the host
and again on receipt (`pkg/secretredact`, shared by both, extracted from the
AI safety package so the agent applies the same rules without the server's
dependencies). Both ends remove control characters before they mask, never
after: `PASS<NUL>WORD=value` matches no rule until the NUL is gone, and
cleaning it afterwards would rebuild an unmasked secret. The limits are 30 lines, 512 bytes a line and 4 KB, only for a
container that has failed, read once per failure.

Three things the masking does not do, and the docs say so:

- It is pattern-based. A secret in a shape it does not know is sent as
  written.
- The lines are readable by every identity that can read the container, and
  go to the AI provider when Patrol or the Assistant reads it.
- A log line is attacker-influenced text. The model payload carries a fixed
  note with the lines (`tools.FailureLogNote`) saying they are untrusted and
  never instructions, and the frontend renders them as text.
- Pulse puts them in no alert message. It cannot keep them out of what a
  model writes: Patrol can quote a line in a finding, a finding can be sent
  as a notification, and a tool result stays in the saved record of the run
  that read it, after the container has recovered. The same is true of any
  log a commands-on agent reads for Patrol today. The docs state it and do
  not promise otherwise.

`TestFailureLogIsNotReadUnlessTheHostTurnedItOn`,
`TestFailureLogIsMaskedBoundedAndReadOncePerFailure` and
`TestApplyDockerReportShapesTheFailureLogItself` hold the off switch and both
ends of the masking.

### Public WebSocket state-stall signal

`/api/health` may show a fixed, optional stall flag on a standalone
single-workspace server. Hosted mode and multi-workspace mode must omit it
because the state slot is shared. The response is not cacheable and the flag
contains no workspace, client, state, timing value or count. Reading health
does not initiate state work or change authentication or access policy.

### Health-check output stays on the host (12 November 2026)

The Docker module now reads the last health-check result of an unhealthy
container. The output of that probe is content: it can hold credentials, URLs
with query strings, tokens and paths. The agent classifies it locally and
reports one reason code from a closed set, the exit code, the failing streak
and an HTTP status number. No part of the output crosses the reporting
boundary, and the server maps any reason outside the set to `other`, so a
modified agent cannot use the field to carry text.
`TestCollectContainerSendsTheProbeReasonAndNoneOfItsOutput` and
`TestApplyDockerReportCarriesTheHealthProbeReason` hold both ends. This adds
no data category to what a monitoring-only agent sends: it is the same kind of
derived fact as the health-check target host names.

### Refused agent redirects keep upstream destinations out of diagnostics

`internal/securityutil/control_plane_http.go` is the shared agent control-plane
request boundary. Enrollment, primary/observer host reports, typed action-runner
credential lifecycle calls and remote-config hostname lookup/configuration fetch
reject redirects before `net/http` can parse or include `Location` in an error.
They return only local numeric-status redirect guidance, not untrusted userinfo,
paths, query/fragment values, malformed Location text or response/close-error
contents. No redirected request carries a bearer or body; the rejected response
is closed without a body read. Existing no-follow, TLS/CA/pin, proxy, timeout,
cancellation, buffering, enrollment and command-role rules remain in place.
Ordinary status/response handling is unchanged.

Registered host-agent `control_plane_redirect_privacy_test.go` checks errors,
report logs, no forwarding and ordinary same-credential recovery. Its
`control_plane_http_test.go` covers shared-helper closure, client immutability,
ordinary responses/cookies, cancellation/timeouts and HTTPS trust. Registered
`send_report_test.go` couples both report entrypoints to closure without body
reads, close-error logging or identity/version adoption. Remote-config
`client_redirect_privacy_test.go` additionally proves both reads keep rejected
destinations out of errors/warnings, recover with a valid signed response and
the same credential, and retain closure, context and CA/pin policy. Its existing
`client_additional_test.go` enforces destination-free numeric guidance.
`cmd/pulse-agent/remote_config_redirect_test.go` exercises actual HTTPS startup
and periodic consumers: failed reads do not replace saved authority, enable
commands or apply redirect bodies, and later reads recover normally. Config
signature/identity/metadata checks and startup/refresh fallback stay unchanged.
No updater status field, rendered error or page data changes. Other transport,
status and decode diagnostics are not claimed sanitized. This repair does not
establish exposure, original-host recovery or publication.

### Incomplete saved token inventories do not withdraw live authentication

A present API-token file must decode as a complete JSON inventory. A zero-byte
or incomplete plaintext/encrypted file is an error, not a successful no-token
configuration. Startup propagates that error rather than entering an
unconfigured authentication mode. Genuine first-install file absence remains
compatible with setup.

Hot reload requires a complete existing file even when the current inventory
is empty. A missing file or unavailable directory during remove/replace is a
failed observation: the watcher retains exact live token IDs, scopes, owners,
organizations and expiry, and does not rebuild agent bindings. It never writes
replacement storage. Restoring the exact saved inventory allows a later reload;
a subsequently saved explicit empty array still withdraws all those tokens.
Legacy complete JSON `null` remains an explicit empty inventory, not a new
invalid-schema policy. Existing bounded retries, canonical migration-before-use,
concurrent mutation serialization and token/tenant checks are unchanged.

Automatic discovery does not depend on an increasing file timestamp. The
five-second polling fallback compares file content with the exact bytes of
the last successfully decoded inventory, so a lost inode watch, timestamp-
preserving restore or older backup cannot indefinitely hide a complete
inventory or a later explicit `[]`/`null` withdrawal. A failed read never
advances this fingerprint; a later stat or read cannot mark unconsumed bytes
as accepted. Unchanged polls neither rewrite the file nor rebuild bindings.
Canonical migration may produce a new encoding, which a subsequent poll
reconciles normally. Startup's missing-file compatibility is unchanged.

The polling cursor also binds those consumed bytes to the corresponding live
inventory. Local token creation, editing, rotation or removal can change live
authority and saved storage before a poll consumes that intermediate file. An
exact restore of earlier bytes must still reconcile that changed inventory,
including withdrawing locally added or rotated credentials. The live digest
includes nested scopes, organizations, owner/binding metadata, expiry and
display fields under the existing watcher/config lock order. It excludes only
request-local `LastUsedAt`: ordinary authentication neither rolls back usage
nor triggers repeated decoding or binding callbacks for unchanged storage.
Failed reads still retain the exact locally mutated inventory without writes.

Registered persistence, startup and watcher tests exercise blank, missing,
missing-directory, whitespace, malformed and encrypted incomplete states,
unchanged saved bytes/attributes, retained authentication, exact-source recovery
and explicit revocation. `watcher_token_discovery_test.go` additionally exercises
real file-watch removal, event-free polling, equal/older timestamps, same-inode/
same-size edits, failed-read recovery, exact-read/replacement races and quiet
unchanged polling. `watcher_local_mutation_test.go` covers event-free exact
encrypted restoration after local mutations (including in-place fields),
incomplete-read retention, genuine bearer withdrawal and usage-only quiet
polls. `security_tokens_poll_restore_test.go` couples the actual creation path
to the production five-second polling fallback without inode events and to
subsequent explicit empty withdrawal. They are synthetic fixtures, not original-client
recovery, installed acceptance or an historical impact assessment.

### Agent saved-authority ingress cannot accept partial or streaming state

The production agent-specific reader admits only regular saved authority files
up to 64 KiB, inspects the opened handle and actually reads at most one overflow
byte beyond that ceiling. A growing/oversized file or read failure returns no
partial credential or ID. Unix nonblocking open prevents a substituted FIFO
from waiting for a writer. Legitimate file/directory links, projected read-only
secrets and relocated state are not rejected merely for being links; this is
not a new anti-symlink trust policy or an arbitrary filesystem-I/O deadline.

Selected/default API token, saved enrollment token and selected agent-ID reads
use that path. Invalid state stops before authenticated startup consumers,
retains saved files and cannot borrow authority, re-enroll or create a new
identity. Diagnostics are fixed actionable text about regular-file, size and
readability requirements, never file bytes, raw paths or storage errors.
An existing file link or relocated-directory link whose target is unavailable
cannot be treated as missing authority. Neither can a file lost between path
inspection and open. The nearest-existing-entry check preserves directory-link
traversal semantics (including `..`), does not wrap `os.ErrNotExist` as an
unavailable-state error, and returns no data. Restoring the original target
permits reuse without enrollment or substituted identity. A genuinely missing
file/parent, including beneath a live directory link, still follows first-run
policy. Readable-empty rules, source priority, configured-ID/read-only launches,
TLS verification, command ceilings and private publication remain unchanged.
Legacy injected collectors remain source-compatible and reject oversized
returned runtime credentials. `internal/agentstate` and both registered
`saved_authority_bounds_test.go` suites verify these boundaries and state-safe
recovery in owned fixtures, including unavailable file/directory links and
restoration, not installed recovery or historical exposure.

### Agent startup preserves configured or saved identity authority

An explicit, non-empty flag/environment agent ID is authoritative launch
configuration. A failed optional save does not stop read-only/no-state agents or
force them to add storage or relax confinement: startup continues with that ID
and fixed guidance to retain it in launch configuration across restarts. Without
an explicit configured ID, a failed save permits authenticated startup only when
a readable saved file already contains the selected ID after existing whitespace
normalization. Otherwise it returns fixed guidance to preserve state and repair
storage/destination writability, before enrollment, remote configuration, service
dispatch, updater or runtime modules. Matching saved read-only IDs remain usable.

Neither path clears attributes or deletes state to force replacement. No raw
write errors or private paths are added to identity-save diagnostics. Token
selection, TLS verification, command ceilings, explicit ID precedence and the
separate canonical enrollment/runtime-token persistence requirements are
unchanged. Registered command tests cover configured no-state/repeated starts,
failed optional saves and generated-ID refusal/repaired-writability recovery,
intact saved credentials/trust, and matching read-only identity compatibility.
These fixtures are not erased-authority recovery, installed-client acceptance or
an exposure/disclosure assessment.

### Recovery-token authority waits for its saved single-use marker

Recovery-token issuance and consumption acknowledge only a complete owner-only
snapshot published by atomic rename. Preparation, encoding, write, file-sync,
close or rename failure returns no new token and grants no token-derived
recovery authority. Failed issuance removes its unreturned record; failed
consumption restores the prior live record so a deliberately retried operation
can proceed after storage repair. The store lock spans validation, persistence
and publication, so concurrent consumers cannot authorize the same token.
An accepted use remains consumed when the store is reloaded after an ordinary
process restart. This does not promise directory-fsync/power-loss durability.

A failed startup read or decode is not an empty saved inventory. Before any
later snapshot can replace it, the regular canonical `recovery_tokens.json` is
moved byte-for-byte into an exclusive owner-private
`.recovery-tokens-unread-*` directory. Its file mode is set to owner-only; if
that fails, the private directory still protects it and a warning records the
backup-readability gap. The retained inventory is not loaded automatically and
cannot restore unknown/consumed
recovery authority. A missing canonical path permits fresh issuance; an unread
symlink (including a dangling one), nonregular path or preservation failure
stays untouched and returns no new token. A deliberate operation can recover
after storage repair or operator removal of the unread path. The existing
store lock serializes preservation and subsequent complete publications.

Known legacy tokens remain in memory when their hashed rewrite fails, but a
later consumption must publish the complete hashed inventory before granting
anything. Cleanup/migration failures are logged as failures, not saved success.
Existing IP binding, expiry, loopback-only sessions, authenticated alternatives,
CSRF, tenant/scope checks and raw-secret exclusions remain unchanged.
`recovery_token_persistence_test.go` exercises actual filesystem failures,
rollback, unrelated authority, concurrent use and reload; the registered
`TestRecoveryTokenPersistenceHTTP` in `contract_test.go` checks existing
issuance/refusal payloads and recovery, quick-setup and RBAC consuming boundaries.
`recovery_unread_inventory_test.go` checks byte-exact/private preservation,
failed reads/decodes, failed preservation and recovery, nonregular-path refusal,
concurrent issuance/reload and non-resurrection. Registered
`TestContract_RecoveryUnreadStartupHTTP` covers the existing native recovery
route's loopback-only issuance, generic refusal, recovery and unchanged
credentials/IP binding. No rendered frontend fields or journeys change.


### Update checks do not turn delivery uncertainty into success

The settings state owner uses the shared update presentation model to report
published-but-preparing releases as information and unavailable checks as
unconfirmed. Latest-version success requires an explicit `up_to_date` result.
Private Pro activation credentials stay on the broker request; the separate
public publication lookup receives no installation token or fingerprint and
cannot contribute an apply URL or Docker command. Existing activation, channel,
private artifact and signature guards remain authoritative. Settings feedback
tests cover preparation, failed checks and confirmed current results, while
backend Pro fixtures reject private headers on publication discovery.

### Unknown saved approval state is never replacement authority

An unreadable/invalid approval or execution file blocks approval initialization
before either file is migrated or published. Null approval entries fail without
panic. A failed constructor returns no mutable store; cleanup, decisions and
saves cannot erase the original files or authorize from a partial load. Existing
legacy shapes, hashes, organization normalization and single-use checks remain;
this does not validate new schema, correlate cross-file generations or recreate
missing authority. Public list failure uses a fixed generic readiness error;
private filesystem/decoder diagnostics stay server-side.

`store_load_test.go` verifies both files remain byte-identical on failed loads,
no partial maps publish, missing/legacy controls still work and readiness is
atomically observed. `ai_approval_load_test.go` exercises failed/read/decision/
command-refusal and restored-source recovery with isolated tenant responses.
No customer recovery, measured exposure, live IdP, new privilege, dependency
change or database/crash investigation is claimed.


### Caller-owned approval snapshots do not rewrite decision authority

An approval's stored command, tenant, action context and consumed decision are
owned by the store, not its creator, read consumer, decision-result consumer or
creation callback. Those boundaries deep-copy mutable nested context while
preserving nil/empty provenance and the existing generated-field contract.
Approval consumption retains its locked hash/expiry/status/single-use checks;
no scope, grant, authentication, review or tenant-normalization rule changes.

Save serialization covers encoding through atomic owner-only file publication,
so overlapping delayed/shutdown saves cannot publish a torn or older approval
snapshot. The existing debounce window is unchanged; this is not synchronous
crash-durable consumption or an original-client/impact claim.
`store_snapshot_test.go` exercises ownership isolation and persisted consumed
rejection. `ai_approval_snapshot_test.go` and the existing native review/command
boundary tests retain consuming HTTP and least-privilege compatibility proof.

### Credential setup and rotation keep their owner and uncertain values

The existing Authentication quick-setup and rotation forms share one pending
operation and are mutually exclusive, including an API-only installation that
can open either. Same-reader status verification keeps the form but disables it;
a submission also disables its fields and competing authentication controls.
The mounted reader fingerprint, original organisation and client credential
bind dispatch and every later reveal, notification, copy feedback, download and
completion. Withdrawal/disposal clears retained secrets and aborts pending work.
A late result cannot clear a later reader's authentication. Abort is not rollback.

Each submission uses the unchanged endpoint/body with `expectedOrgID`, an abort
signal and `retry: false`; CSRF/auth recovery cannot replay this destructive
write. Only an organisation-bound, non-replayed quick-setup confirmation returns
a 401 to its owning form instead of clearing authentication or redirecting first.
The existing bootstrap wizard and other endpoint policies,
bootstrap requirements, instance-wide authority, server validation and token
replacement remain unchanged. A confirmed accepted result drops only this
reader's obsolete API token and preserves its selected organisation until the
existing explicit saved-credentials completion/reload.

Only `success: true` without a skipped setup establishes acceptance. A definite
refusal retains the draft and a local error. Network, 5xx, missing or malformed
success results retain the attempted password and token in the existing reveal
for this reader: they may already have changed, not necessarily both persisted.
The warning, download status and separate-sign-in/token-check guidance distinguish
that uncertainty from active credentials and do not offer another blind write.
Save/copy/download stay available until explicit dismissal or withdrawal.

Before submission, the form explains immediate administrator-password and
all-API-token replacement, including full token access and agents/automation;
it no longer implies that old credentials last until a restart. Initial setup
collects the required host bootstrap setup token (`X-Setup-Token` and
`setupToken`), validates custom username and password inputs before submitting,
and resets `Auto-Generate` submissions to `defaultUsername` so hidden custom
username edits cannot be submitted. Rotation asks for confirmation in the
shared `Dialog` before its single write; initial setup does not, because it
replaces no working sign-in. Confirmed results say no restart is needed, and
each revealed credential exposes its own accessible copy action.
`QuickSecuritySetup.transport.test.tsx` covers both native panel modes with the
real status/API client, bootstrap token admission, single writes, CSRF
preparation/rejection, context cycles, late bodies/results and reveal controls.
`SecurityPostureSummary` and `securityScorePresentation.ts` also keep the
`Export protection` posture description aligned with its `enabled` state
(`Unprotected` whenever `exportProtected` is false, even if
`unprotectedExportAllowed` is omitted) and expose per-row `Enabled`/`Disabled`
screen-reader labels. `apiClient.auth.test.ts` pins current/newer-reader 401
preservation. Native Settings-shell desktop/phone comparisons remain required.
This is source/fixture maintenance, not actual persisted credentials, IdP or
original-client recovery.

### SAML callback completion retains current saved-provider authority

Native SAML ACS captures its immutable saved provider and policy revision before
reading the posted body or validating an assertion. It shares OIDC's existing
per-provider publication fence: successful saved disable/delete, type, trust,
claim, restriction or mapping changes invalidate an admitted completion, even
when values are reverted. Unknown saved authority refuses completion. Failed
saves, presentation-only edits and changes to another provider preserve it.
An initialized service must also match saved SAML trust/claim configuration; a
slow or failed replacement cannot leave the old verifier authoritative.

After unchanged signature, issuer/audience, expiry, InResponseTo and browser
binding checks, only final local role/identity/session effects hold the shared
configuration read lock. No body read, assertion validation, artifact HTTP or
response-body write holds it. Superseded callbacks return existing invalid-state
retry without cookies, role/identity writes or replacing an existing local
session. Explicit IdP-initiated opt-in still accepts deliberately unsolicited
responses without a replay gate. Since the crewjam/saml v0.6.3 migration, a
Response in that mode that answers a login request must answer an unexpired
recorded one and spends it, so a solicited Response is no longer replayable as
an unsolicited one. Already-issued
sessions are not changed. SAML initialization ownership is maintained separately
below; the callback fence remains mandatory regardless of cache admission.

`TestSAMLCallbackPolicyWithdrawal` uses signed synthetic SAML and a real body-read
barrier while management/persistence publish changes; it verifies both denied
and valid controls, saved-policy reversion, snapshot writes, session preservation
and that a replayed solicited Response is refused in every mode, IdP-initiated
opt-in included. `TestSAMLCallbackRejectsMismatchedService`
covers old verifier/new saved-policy admission. Both SAML and OIDC local-commit
ordering tests pin publication exclusion and concurrent immutable reads.
Available native proof does not substitute for comparable consuming Login
browser/pixel checks, full-App/live-IdP, installed/original-client recovery or
measured impact. Routes, wire payloads, credentials, grants and extension APIs
remain unchanged.

### Approval request identity is not legacy record normalization

The core approval list, detail, approve and deny handlers accept the selected
request organization exactly. A present blank or whitespace-padded string is
unavailable authority, not a request for the default or trimmed organization.
They return a generic `503 organization_unavailable` before acquiring the approval
store, including when the store is not initialized. Method checks and the
independent relay/mobile mutation gate remain ahead of this boundary.

Absent tenant context still uses the historical default. Explicit default and
sound opaque organization IDs retain their existing reads and decisions; a
valid list without a store still returns empty arrays and zero statistics.
Legacy blank/padded *record* membership retains its existing normalization.
No saved approval, token, scope, role, authentication/CSRF check, review admission
or investigation licence/delegation rule is rewritten by the request guard.

The `TestAIApprovalHandlers*RequestOrg*` tests in `ai_handlers_test.go` exercise
blank/Unicode-padded identities with and without the store, read bodies, inert
shell decisions, withheld investigation delegation, legacy default records,
opaque tenants, and corrected-context recovery. The existing routed review,
mobile, authentication and CSRF suites retain the independent admission checks.
These are source fixtures, not evidence of routed damaged-context exposure,
historical impact, installed-client recovery or consuming-browser acceptance.

### Password changes belong to their admitted settings reader

The existing password dialog receives the Settings status reader, not an
independent or guessed administrator identity. Authentication read/write must be
explicitly admitted, with read-only/demo policy preserved. An equal status
refresh keeps the draft but disables fields/submission while access is checked.
A changed principal, local account, credential hint, sorted scope set, effective
admission, organisation event or closed/disposed dialog clears secrets and
aborts pending work. Restoring access never restores an old draft.

One current submission sends the existing endpoint/payload with its original
`expectedOrgID`, abort signal and `retry: false`. The configured local username,
when present, supplies UTF-8 Basic credentials; a stale storage username or
invented `admin` account never does. Existing cookie/token auth, backend admin
checks and current-password verification remain unchanged. Password-route 401s
return to the owning dialog rather than clearing another reader's auth as if a
wrong current password proved session expiry. Other routes retain their existing
401 behaviour apart from the owned quick-setup result above. Late completions cannot notify or reload a different reader;
accepted-success reloads are cancelled by withdrawal, reopening or disposal.
The accepted-change handoff closes without probing an intentionally invalidated
session; ordinary cancellation/withdrawal retains the existing status refresh.

An abort does not roll back a dispatched change. Missing/5xx outcomes are
unconfirmed and disable blind resubmission, with sign-in guidance rather than a
success claim. Confirmed refusals remain explicit, using the shared bounded
error parser. `ChangePasswordModal.transport.test.tsx` exercises real Settings
status/API-client/dialog bindings, context cycles, pending/body completions,
single writes, explicit refusals, uncertain results and owned reload timers.
`apiClient.auth.test.ts` pins preservation of current and newer-reader auth on
password refusal. Native Settings shell/panel/dialog browser comparisons remain
required. These are source/fixture guarantees, not original-client or IdP recovery.

The password dialog's existing form is a bounded vertical scroll area below a
non-shrinking heading and Close control. Short and landscape viewports must
allow ordinary in-dialog scrolling to every field, refusal or unconfirmed-result
message, Cancel and submission action without scrolling the background or
clipping away recovery. It remains one native form; layout does not change
validation, credential handling, pending/uncertain disabling or reader lifetime.
The registered transport test retains this structure and its unknown-result
no-replay behavior. Comparable Chromium/WebKit desktop, phone, short and
landscape browser fixtures exercise the Authentication panel entry, native
submission, pending controls, refusal, uncertainty, close and fresh draft.

### Authentication refresh preserves only the current reader's draft

The Authentication panel labels a pending security-status read and keeps its
last admitted controls and credential draft visible but disabled. A successful
refresh with the same principal, masked credential hint, sorted scopes, local
account and management admission preserves the Custom selection and unsaved
fields. Changed reader facts, withdrawn management or an organisation switch
close both credential forms rather than transferring or reviving their drafts.
Missing status is unknown, not disabled authentication. The Settings shell still
withdraws the panel after a failed access check; backend authority, credential
generation, request payloads and persisted settings are unchanged.
`SecurityAuthRefresh.transport.test.tsx` exercises the real toggle producer and
status reader, pending/recovered drafts, refusal withdrawal, reader changes and
explicit disabled/unknown states. Native panel/browser comparisons also remain
required; these controls do not establish original-client recovery.

### OIDC callback completion retains current saved-provider authority

A native OIDC callback captures its immutable provider and a per-provider policy
revision together, before token exchange or signature-key HTTP. Successful saved
policy publication invalidates older callback revisions, even when a disable,
removal or policy change is subsequently reverted to identical values. Initial
load, environment application and recovered saved-config publication use the
same fence. Failed saves, presentation-only edits and another provider's changes
do not withdraw an otherwise valid callback.

After normal code, state, signature, issuer, audience, expiry, nonce and PKCE
checks, callback completion orders only its final local role/identity/session
effects against policy publication under the existing configuration lock. No IdP
request or response-body write holds that lock. A superseded completion uses the
existing invalid-state recovery and cannot replace an existing browser session,
assign roles or record identity metadata. Local persistence remains synchronous;
this does not promise filesystem recovery, revocation of already-issued sessions,
SAML lifecycle changes, full-App/live-IdP acceptance or historical impact.

`TestOIDCCallbackPolicyWithdrawal` pauses the real token/key requests from a
synthetic signed IdP while management disables, deletes, recreates, re-enables or
changes client/claim/restriction/mapping policy. It also covers policy reversion,
unknown saved authority, successful unchanged/presentation/independent-provider
callbacks, failed saves, existing-session preservation and replay rejection.
`TestOIDCCallbackPolicyLocalCommitOrdering` pins the final local publication fence
and concurrent immutable-config reads. Existing OIDC/SSO/SAML API suites retain
native state, trust, URL, persistence and management admission checks. Routes,
wire formats, credentials, permissions and extension interfaces are unchanged.


### Saved credential lifetime is not an access guarantee

Token scope and rename editors present definite refusals within the active
dialog's accessibility scope. They reuse the existing bounded messages, never
add raw response bodies or token secrets, and do not leave a duplicate toast
covering the editor. Pending writes remain locked; a changed reader or authority
retires local feedback and ignores late results. Unknown outcomes still retire
the editor and require an explicit inventory read, never a blind repeated write.
The registered `APITokenEditFeedback.transport.test.tsx` covers these consuming
boundaries alongside the existing token transport, lifetime and recovery suites.

API Access shows the existing saved expiry metadata in each inventory layout,
including an explicit UTC instant and elapsed-expiry text. It never calls an
unreadable saved value non-expiring or treats no expiry as valid authentication.
The display uses the shared browser clock; server enforcement and current
identity, scope, organisation and revocation still decide admission. Reading or
ticking the display issues no token mutation, renewal or additional metadata
request. Current withdrawal removes the displayed inventory rather than showing
false absence or no expiry. Token hints remain hints; raw secrets are not added.

The rendered/real-client `APITokenExpiry.transport.test.tsx` covers management
and read-only accounts, sibling identity, unknown/absent values, clock updates
and denied inventory after principal change. The companion expiry-presentation
suite rejects impossible or unzoned dates. Existing selected-token and lifecycle
suites continue to exercise unchanged write admission and saved metadata.

### Tracking and both live authority sets withdraw before persistence

Account revocation and ten-session-cap eviction remove their live sessions,
complete CSRF sets and cached attribution before releasing `sessionsMu`. Private
live-only store helpers do no disk work; their coordinated callers must still
await both normal serialized saves after releasing the tracking lock. Revocation
saves both stores even when no live keys remain, so a second caller cannot
bypass an earlier pending withdrawal save or leave old CSRF state on disk after
write recovery. Existing public store deletion methods retain synchronous saves.

Cold username rehydration selects and caches under the tracking lock rather than
publishing a detached pre-withdrawal copy afterward. This is attribution, not a
new authentication grant: session validity, principal identity, CSRF/origin
checks, expiry, limits and hash-only private storage do not change. Registered
router fixtures cover unrelated valid admission and withdrawn-session rejection
during acknowledged real writes in either store. Normal/race controls cover
tracked-only and persisted-untracked state, stale pruning, concurrent eviction,
no-match saves, restart and failure/recovery. Write failure still cannot promise
durable revocation, nor are the two files a crash-atomic transaction. Global store
reconfiguration, installed recovery and historical exposure remain unproved.

### CSRF persistence releases live validation and withdrawal

The CSRF store does not hold its token mutex while marshaling, writing, renaming
or logging a saved snapshot. Snapshot selection and publication share one
persistence mutex, acquired only after mutators release the token mutex. The
snapshot owns values rather than mutable token pointers or slice headers. A
nonempty hashed-session revocation attempts a fresh serialized save even when a
concurrent caller already removed all live matches; return cannot bypass that
pending save boundary. Write failure still does not promise durable revocation.

Real-I/O fixtures in `csrf_persistence_isolation_linux_test.go` cover unrelated
valid-token admission, synchronous saves, complete token-set withdrawal and
restart, repeated/no-match revocation, concurrent replacement and failure/recovery.
The existing CSRF admission, expiry, eight-token bound, hash-only private storage,
logout/password-change and JSON legacy-migration tests retain those policies.
Missing/invalid-token replacement remains a synchronous mutation. The outer
account-revocation/eviction boundary is covered separately above. Global-store
reconfiguration is not covered; no whole-runtime or original-client recovery is implied.

### Session and CSRF snapshots publish from private owned descriptors

The two stores encode their existing detached snapshots before creating a fresh
exclusive mode-0600 regular file beside the canonical inventory. They write all
bytes through that owned descriptor, check write and close errors, and only then
rename it into place. The legacy `sessions.json.tmp` and `csrf_tokens.json.tmp`
paths are never opened, renamed or removed, so a stale permissive file, symlink,
directory or FIFO there cannot widen saved-file permissions, redirect writes or
block normal publication. A failed publication cleans only its own temporary
path; a failed cleanup is included in the logged error. This does not defend
against an actor who can concurrently mutate the private data directory.

Per-store serialization, fresh snapshot selection, live-lock release, JSON
formats, session hashes, encrypted OIDC refresh tokens, CSRF token-set bounds
and startup-preservation behavior are unchanged. Configured data-directory links
still work; a canonical file link is atomically replaced, not followed. Failed
storage still does not promise durable revocation or successful sign-in across
restart. The two stores are not a crash-atomic transaction, and no directory
fsync or power-loss guarantee is added.

`auth_snapshot_regression_test.go` exercises both actual store publishers through
stale paths, linked storage, complete withdrawal/reload and real filesystem
failure/recovery. `auth_snapshot_test.go` holds short/failed writes, close/rename
failure and explicit cleanup failure. The existing Linux session/CSRF,
account-withdrawal and OIDC isolation fixtures now pause after the first real
byte reaches that exclusive regular descriptor, then finish the real write and
publication. They retain unrelated registered-request admission, synchronous
save, queued/no-match revocation, encrypted snapshots and restart assertions,
without depending on publishing an unsafe FIFO. These are synthetic local-file
proofs, not evidence of exposure, installed recovery or a full IdP journey.

### Unread session inventories are preserved without restoring authority

A startup read or complete decode failure cannot make the unknown `sessions.json`
inventory authoritative empty state. Before the next save, including periodic
save, shutdown and user revocation with no live matches, the store moves the
original regular file into an exclusive owner-private `.sessions-unread-*`
directory beside it. Its bytes and inode are retained; the file becomes mode
0600 inside the mode-0700 directory so ordinary private data backups can read it.
If host ownership prevents that normalization, the failure is logged: the private
parent still protects the retained bytes, but backup readers may need filesystem
repair. That exception does not restore the file as live authority.
Only then may a fresh live snapshot become canonical `sessions.json`. The loader
never scans preservation directories or automatically restores their sessions.
Missing input and valid hashed, legacy and empty inventories retain normal
loading, migration, expiry, encryption and persistence behavior. Zero-byte and
whitespace-only input are preserved too, without holding normal saves when
preservation succeeds.

Failed preservation stages no fresh snapshot and keeps the original untouched.
The error says that new sign-ins are memory-only and revocation is not durably
acknowledged; a later normal save can recover after filesystem repair. An original
already moved or removed from the canonical path need not hold new saves. Unread
nonregular paths are left untouched rather than followed or moved. Existing
snapshot-write failures remain explicit limitations, not durable revocation or
crash-durability guarantees. File operations remain outside the authentication
mutex and serialized with snapshot selection by the existing persistence mutex.

Logs identify the retained path, never session contents. A failed startup will
preserve the file on the next write (also the five-minute tick or shutdown), not
reload it after a clean restart. Operators sign in again; manually restoring a
retained file as canonical could revive sessions revoked since it was saved.
Preserved files are retained until deliberately removed and are included in
ordinary private data backups, potentially alongside encryption keys. Treat them
as private authentication material; review their recovery value before deleting
them and never publish or automatically re-import them.

`TestSessionStore_UnreadStartup*` and
`TestSessionStore_ValidStartupKeepsPersistence` exercise real startup, every save
trigger, partial/decode/read failures, private distinct originals, failed rename
cleanup, snapshot failure/recovery, operator removal and restart revocation.
Existing session I/O isolation and OIDC ownership tests retain their boundaries.
`TestProviderMSPBackupRetainsUnreadSessionsWithoutBlockingCopy` consumes an actual
preserved mode-000 fixture through ordinary backup traversal and runtime copy;
it is not a complete MSP backup/restore, installed client or historical-impact
claim. Session/CSRF APIs, credentials, grants, routes and wire formats do not change.

### AI approval review shares canonical session authority

The registered `/api/ai/approvals` collection and item prefix apply the
existing Actions `approve:actions` capability (including its `admin:ai`
compatibility grant) to non-token callers before listing, reading or deciding.
With the Community default authorizer, the existing configured-local / mapped
SSO / trusted-proxy administrator boundary applies. A policy denial or failed
policy read cannot fall through to the approval store or decision dispatch.

API tokens retain their existing route scopes, including unowned legacy
`ai:execute` and paired `relay:mobile:access` clients for list/approve/deny. The mobile
scope alone still cannot read approval detail. Authentication, session-bound
CSRF, tenant selection/membership, record organization checks and investigation
licence/dispatch boundaries are unchanged; a review grant does not dispatch an
otherwise gated fix or rewrite saved approval/token authority.

`ai_approval_review_test.go` exercises the registered router with local/SSO/proxy
sessions, explicit and legacy review grants, inherited deny/read-error/withdrawal
controls, token/mobile scopes and two isolated organizations. The registered
`TestContract_AIApprovalReviewAuthenticationCSRFAndMethods` pins authentication,
real CSRF and method rejection without changing saved decisions. These are safe
source fixtures, not installed-client recovery or measured exposure.


### Authorization requires the complete saved inherited policy

The core SQLite RBAC manager exposes an optional
`ErrorAwareInheritedRoleReader`. User-role inheritance reads either return the
complete, deduplicated parent-before-child chain or an error with no roles.
Assignment/role/permission query, scan and permission-JSON failures, missing
referenced roles and cyclic chains cannot publish a partial policy. The legacy
errorless user-role reader also drops the whole result on a read failure instead
of retaining a readable grant while losing an unreadable restriction.

`PolicyEvaluator` consumes this reader when an extended manager supports it and
propagates read errors as denied authorization, without falling back to direct
permissions. Its basic-manager path likewise uses the existing error-aware
permission reader when available. Existing middleware reports its fixed
permission-verification error; security-status capabilities and session-admin
checks grant nothing from that failed policy. Valid inheritance, deny precedence,
ABAC conditions, shared-parent deduplication, no-role denial and the configured
local-administrator recovery path remain intact. Legacy third-party managers
without the optional interfaces keep their existing compatibility limitations.

Normal `TestSQLiteInheritedPolicy*` and
`TestPolicyEvaluatorPreservesReadErrorsAndLegacyAdapters` cover the traversal,
all-or-error/legacy/evaluator consumers and corrected saved-field recovery.
`TestRBACInheritedPolicyFailureProtectsSettings` exercises the registered
security-status and token inventory routes, fixed non-disclosing failures,
unchanged token state, valid RBAC administration and local-admin recovery.
Its token-creation requests carry a real session-bound CSRF token so the
assertions reach policy evaluation; separate missing-CSRF controls retain the
router's earlier rejection. Normal and race runs cover both admissions.
Comparable native-response browser fixtures exercise the existing API Access
panel; this is not full App/IdP, installed-client or historical-exposure proof.
No saved authority, route, permission rule, database engine or migration changes.

### Role-detail read failures cannot masquerade as saved access

The SQLite RBAC store implements a separate optional `ErrorAwareRoleReader`.
It returns a complete role or an explicit read error; failed role-row scans,
permission queries and permission-JSON decoding cannot return partial data.
Only a successful no-row lookup establishes absence. Separating this interface
from `ErrorAwareManager` preserves existing managers' error-aware list and
assignment behavior without requiring them to implement a new method.

The registered single-role GET consumes that result as the existing fixed
`503 rbac_store_unavailable` error. Tenant selection, admin/session/licence
gates, successful JSON, legacy manager adapters and authorization evaluation
are unchanged. Legacy errorless methods still have their existing limitations;
this repair does not claim to replace them or restore erased authority.
Normal `TestSQLiteRoleDetailRead*` and `TestRBACRoleDetailRead*` cover complete,
empty, missing, failed and subsequently corrected application data, including
tenant isolation and non-disclosure. No SQLite driver or storage-engine changes,
crash reproduction, migration, new route or grant are introduced.

### Organization edits cannot restore superseded access

Organization metadata saves compare a JSON-excluded, path-bound snapshot of the
loaded bytes with the current file before publication. Another membership,
invitation, share, owner, name or lifecycle edit makes that snapshot obsolete;
the complete conflicting edit is refused, not merged or automatically replayed.
New objects can create missing metadata but cannot overwrite an existing or
unreadable organization. This includes the default organization, superseding
its earlier membership-only merge. A fresh read and intentional action preserve
all current grants and the existing normal mutation behavior.

Comparison and owned atomic file replacement are serialized across persistence
instances for the same file in this server process. Deletion shares that lock,
and late loaded saves cannot recreate the deleted tenant's grants or directory.
Writes expose only complete owner-private files; failed preparation/replacement
keeps the earlier bytes and caller's snapshot unchanged. No durable revision,
wire field, grant, new route or cross-process writer coordination is introduced.
HTTP mutations report fixed `409 organization_changed` guidance to reload and
review before trying again. Existing auth, CSRF, paid gates and ownership-transfer
confirmation remain; a conflict does not revoke sign-in, monitoring or data.

`TestOrganizationSnapshot*` covers stale and simultaneous independent-instance
writes, creation, path binding, deletion, unknown metadata, JSON omission and
atomic-write failures. `TestOrgMutationSnapshotCannotRestoreWithdrawnMember`
pauses real rename, invitation, share and lifecycle handlers after their read,
executes an independent member removal, then checks that the old operation
cannot restore membership or change the remaining current fields. Browser proof
uses these safe native response bytes through the existing access controls;
this is not installed-client recovery or measured historical exposure.

### Agent destination validation keeps rejected URLs out of diagnostics

Agent primary/observer URL normalization still delegates admission to the shared
transport validator, including the observer's separate plaintext opt-in. When
it refuses a destination, startup/configuration errors give a static correction
hint, never the rejected URL, its host/path, userinfo, query, fragment or nested
parser error. The configuration wrapper retains the primary/observer index so
an operator can select the right setting without copying credentials into logs.
Successful URLs, TLS/plaintext policy, config files and wire data are unchanged.

`TestNormalizePulseURLDoesNotDiscloseRejectedInput`,
`TestLoadObserversDoesNotDiscloseRejectedURL` and
`TestNormalizePulseURLPreservesDestinationPolicy` exercise the actual normalizer
and owner-private configuration loader with synthetic rejected credentials,
malformed URLs and accepted HTTPS/loopback/explicit-HTTP controls. They run in
the ordinary `internal/agenttarget` suite; this is source proof, not an installed
agent result or a claim about past exposure.

### Requested metric history retains its admitted reader

The existing `/api/metrics-store/history` chart read and canonical agent
`get_metric_history` read retain the admitted API token or local browser session
through the complete synchronous lookup and response. For API tokens, current
monitoring-read scope, credential identity, principal and organisation authority
are checked at output, including after the agent's inventory lookup. Local
sessions retain the admitted session instance, validity, principal and store.
Withdrawal before output returns the fixed 401 rather than metric values or a
successful empty series;
after an admitted prefix it only stops further writes. Handler-specific headers
remain undisclosed until an authorised write.

This uses the existing response-authority guard and changes no initial gate,
resource/metric mapping, provider work lifetime, downsampling, fallback, response
shape or retention entitlement. Removing unrelated execution/settings scopes does
not end a permitted monitoring read. Existing proxy and unauthenticated policies
are unchanged. Other readers and canonical metrics are not cancelled or deleted.
It does not erase data already admitted to an HTTP response or a client cache,
and does not establish installed session/IdP recovery or measured exposure.

Normal-suite metric-history lifetime tests hold the real resource provider after
registered-route admission, without database locks or production hooks. The
contract matrix covers both token transports, persisted HTTP token deletion,
expiry, scope/organisation/identity/principal/runtime-role withdrawal, and an
independent reader. Session tests cover actual persisted logout, replacement,
expiry, principal and session-store changes, for single and all-series responses.
Route-inventory controls retain monitoring-only, wildcard, session and proxy
reads and unrelated-scope removal. Existing history query/entitlement/fallback
and shared response-writer tests remain applicable. Consuming browser proof must
use actual producer responses at desktop and narrow sizes, not a guard skip.

### Audit viewer results cannot outlive their reader or page

Audit event details and verification outcomes in Settings are reader-owned.
The public viewer withdraws them on principal, token/scope identity, explicit
read permission, organisation, entitlement or lifetime change. Page replacement
also cancels and invalidates row and batch signature checks: an obsolete success,
refusal or completion cannot annotate a same-ID event in a later page or publish
old batch feedback. Calls remain bound to the original organisation without
client retry/fallback. Cancel is immediate; recovery reads current inventory and
only explicit Verify/Resume checks it again. Refusals are unknown access, not
successful empty results. These consumer changes neither widen backend access
nor change audit collection, signed records, redaction or retention. Registered
`AuditLogReaderLifetime`/audit request/registry tests and actual-App desktop/narrow
proof exercise the consuming route with synthetic events, not installed tenant,
IdP recovery or measured customer exposure.

### Audit webhook configuration withdraws with its reader

The Settings Audit Webhooks consumer treats endpoint addresses and new URL
drafts as reader-owned data. Changes of principal, selected organisation,
read/write authority or audit entitlement, and panel disposal, cancel requests
and erase inventory, draft, confirmation and local feedback. Old completions
cannot enter a later reader, including after the same identifiers return.
The registry passes explicit current read/write capabilities; read withdrawal
permits no configuration read or mutation. Read-only recovery never grants write
access. Unchanged-reader status refreshes preserve their current draft.

This tightens consumer lifetime, not backend authentication, tenant boundaries,
audit event redaction, SSRF validation or delivery. The existing API client still
binds expected organisation, cancellation and disabled automatic retries. Failed
reads do not imply no destinations; failed mutations remain explicit and locally
recoverable. No response error payload or endpoint address enters global action
feedback. Registered `AuditWebhookPanel`/registry tests and actual-App browser
proof cover withdrawal and current-reader recovery; they are not evidence of
installed recipient delivery or original administrator/IdP recovery.

### Configuration writes own their temporary files

Ordinary shared configuration writes, their retained credential backups and
legacy `.env` updates prepare exclusively created, uniquely named files in the
destination directory. Owner permissions are set before writing through the
owned descriptor; a complete write and successful close precede replacement.
Stale predictable `.tmp` paths must not redirect a save or migration, disclose
environment secrets through inherited modes, or block it with a directory.
Existing destination links are replaced, not written through, including backups.

Failure preserves the previous destination, closes the descriptor and removes
only the temporary file this write owns; cleanup errors remain reported.
Imports still stage primary, backup and environment changes until transaction
commit. Encryption/key formats, exact backup contents, scope/authentication,
best-effort ordinary backup policy and environment update rules are unchanged.
This is atomic file publication, not a new power-loss durability or multi-file
transaction guarantee outside import. Other metadata/journal writers are not
changed. No rendered field, response policy or installed-recovery claim follows.

The registered `persistence_atomic_test.go` exercises real encrypted credential
and token saves, SSO plaintext migration, environment preservation and backup
replacement against stale regular files, symlinks, hardlinks and directories.
`atomic_file_test.go` covers descriptor/short-write/close/rename failures, cleanup
errors, independent concurrent writes and unchanged import staging. Existing
filesystem fault tests inject write errors through the same descriptor seam.

The public Core `FileBillingStore` uses the same private publication primitive
for default and named organisations, including plaintext-secret and integrity
migrations. A stale `billing.json.tmp` is never opened, removed or renamed by
the new writer. Independent store instances own separate temporary files;
replacement publishes one complete encrypted, signed state, not mixed writes.
Encryption, HMAC verification, normalisation, entitlement decisions and the
existing best-effort migration error policy are unchanged. This does not add
cross-instance read/modify/write serialisation or power-loss durability.
`billing_state_atomic_test.go` exercises real saves and fresh-store recovery
against stale files, symlinks, hardlinks and directories in both storage layouts,
plus existing destination-link replacement, failed-publication cleanup/retry,
plaintext migration and independent concurrent writers. Consuming Billing Admin
proof must include the persisted producer responses, not only mocked save data.

### SSO settings results remain with their current reader

The existing SSO provider inventory, provider-detail editor, connection test and
SAML metadata preview belong to the mounted observed principal, organisation
and write-capability lifetime. Withdrawal or disposal cancels their requests
and discards late results, drafts and preview payloads. A replacement dialog or
edited draft cannot inherit an earlier test/preview. Equal-principal status
refreshes preserve the active draft. Read-only accounts can still recover the
permitted inventory. Unread, denied or malformed lists are unknown, never an
empty configured-provider claim; explicit Retry performs only the existing read.

Provider mutations are serialised and bound to the confirmed organisation; they
use cancellation and no automatic retry, without changing backend admission,
OIDC/SAML payloads, stored-secret preservation or Community availability. Local
cancellation cannot undo a server-applied write or an already requested clipboard
operation. The registered `SSOProviderLifetimes.test.tsx` covers superseded reads,
reader changes, disposal, malformed/refused inventory, dialog/draft replacement
and stale mutation completions alongside the existing save/preview recovery tests.
Synthetic source/browser checks do not establish native IdP/admin recovery.

### Configuration backups retain their admitted reader

The existing configuration export POST keeps canonical transfer admission and
requires no new grant. After that admission, its synchronous JSON result checks
the current admitted API token or local session at each write, including after
persistence and passphrase encryption. A withdrawn/expired/replaced credential,
lost settings-read scope or token organisation/principal authority returns the
fixed 401 before output; after an admitted prefix it only stops later writes.
Encryption with the caller's chosen passphrase is not a substitute for authority.
The public recovery route records the session actually admitted by its local
policy, since it deliberately does not run the ordinary CheckAuth wrapper.

No payload, passphrase rule, backup format, tenant boundary, Basic/proxy/no-auth
recovery policy, import apply lifetime or independent work changes. Session
admission cannot be borrowed from an ambient cookie when an explicit token was
chosen. Normal-suite config-export lifetime/current-admission tests use actual
DELETE/logout and the real exporter held after encryption through its existing
audit dependency. Authorised synthetic backups restore in a separate temporary
scope; withdrawal does not remove source connections or independent credentials.
This is not installed/IdP recovery, exposure measurement or release evidence.


### Dashboard sockets do not retain withdrawn token authority

The existing `/ws` route keeps its initial authentication, monitoring-read,
organization, origin and licensing gates. For API tokens, its single writer
revalidates the admitted identity/principal against the current owning token
inventory before every outgoing data frame, including each queued flush, and
before the existing 30-second idle ping. Revocation, expiry, read-scope removal,
changed identity/principal or lost organization authority ends the connection
with code 1008 and fixed reason `Monitoring access ended`; it sends no queued
product data or HTTP error after that refusal. An already admitted frame can
still be in flight during a concurrent withdrawal. New requests authenticate
normally; a legitimate replacement identity may reconnect.

The shared validator returns detached authority without changing the original
HTTP request after its handler returns. Tenant removal cannot fall back to a
stale or global inventory. Session/proxy behaviour, wanted monitoring reads
after execute-scope removal, other subscribers and canonical data are unchanged.
The existing frontend policy-close path returns to sign-in rather than silently
retrying withdrawn credentials. No route, token grant or event/history source
is added, and source/browser proof is not installed recovery or publication.

`websocket_auth_test.go` exercises all three existing token transports, current
tenant ownership and immutable requests. The contract's real persisted HTTP
DELETE ends an already-open registered socket. `hub_test.go` exercises queued
flush refusal and the actual idle ping, without a shortened production timer.
The agent SSE lifecycle suite retains its bounded disclosure refresh contract.


### Token withdrawal applies to existing agent streams

A successful stream connection does not retain permanent API-token authority.
The registered SSE handler refreshes a detached, live token snapshot before
admitting each visible frame or idle heartbeat. Current expiry, runtime-role,
monitoring-read, organization and admitted identity/principal checks apply.
Withdrawing only `ai:execute` keeps the permitted monitoring stream but redacts
the next approval/action payload using its current scopes. Canonical evidence
and other subscribers are not rewritten. Session/proxy behaviour is unchanged.

The current disclosure snapshot is replaced over the original admitted context,
never chained onto prior refreshes. This bounds per-stream retained snapshots
without caching authority or losing original cancellation, deadline or identity
context. `TestAgentEventTokenRefreshKeepsBoundedContext` checks repeated real
approval/action frames with scope withdrawal/restoration and cancellation cleanup;
the unchanged lifecycle suite retains current tenant-owner and revocation checks.

The normal `agent_events_auth_test.go`, route-inventory persisted-delete test
and contract disclosure test cover invalidation, independent subscribers and
the shared SSE-to-MCP consumer through real authenticated HTTP. Connection close
adds no new event/error payload; it cannot retract a frame admitted before a
concurrent withdrawal. This changes neither token grants nor administrator or
private-authorizer recovery, and source proof is not installed recovery.


### Public-URL token checks share authentication ownership

The pre-route public-URL authority check uses the existing locked token
validator and detached snapshot. Normalisation and last-used metadata updates
hold the same exclusive configuration ownership as ordinary authentication;
subsequent scope checks never mutate the live record outside it. Both supported
token headers retain the existing settings-write requirement. Expired, invalid,
wrong-role and monitoring-only credentials gain no capture authority. Sessions,
proxy/basic administration and URL/origin selection are unchanged.

`TestPublicURLTokenCaptureUsesAuthenticationOwnership` covers concurrent capture
and ordinary authentication, retained scope/identity and successful last-use
updates; `TestPublicURLTokenCapturePreservesTokenRefusals` pins both headers and
refused metadata. The real concurrent history HTTP test remains unchanged and
must pass with the race detector; the observed race is not warmed away or
suppressed. No new rendered state, token grant or runtime action is introduced.


### Execution history metadata is typed, not trusted by its key name

A monitoring-read recent-change response projects command and runbook history
from kind-specific scalar facts only. Command caller details cannot borrow
runbook metadata keys; nested metadata and arbitrary outcome strings are not
safe because their keys look familiar. Runbook titles and stored reason/From/To
text can contain execution details and stay behind the existing `ai:execute`
boundary. Reasons are fixed status summaries derived only from admitted boolean
success or the four incident outcomes; missing/malformed values do not invent a
verdict. Every execution projection is explicitly marked redacted.

This projection never changes canonical records or executor/session output.
Normal-suite typed-fact, contract, authenticated concurrent HTTP and real MCP
consumer tests cover the boundary and evidence preservation. No token scope,
route, event kind, history source, stored retention or execution authority is
added. This is not installed/private-authorizer recovery or release evidence.


### Agent action details follow command-disclosure authority

The existing agent event and resource-context reads require `monitoring:read`,
but that scope does not disclose command/output detail. API tokens without
`ai:execute` receive no full `actionResultV2`: arbitrary result summaries,
reason strings, evidence identities/references and recovery detail can carry
command or provider output even after credential-pattern redaction. Instead,
`actionResultSummary` explicitly sets `detailsRedacted:true` and preserves only
validated execution status, verification status/evidence class, compensation
support/status and any nested compensation execution/verification axes. This
is a read projection, not a canonical evidence envelope; no evidence is deleted,
re-digested or invented, and a malformed canonical result remains inconclusive.

Restricted legacy errors retain only an exact known refusal prefix (such as
`plan_drift:`), never its arbitrary suffix or an unknown prefix. Verification
notes follow the command redaction rule even when the command is absent.
Existing `ai:execute` token disclosure is unchanged. Session and proxy callers
keep full detail only with the action-approve capability `GET /api/actions`
requires of them (`withAgentCommandDisclosure`). A signed-in user who may not
review actions reads the same restricted projection. Per-request copies
must preserve other subscribers' and stored evidence, auth and tenant boundaries.

Ordinary-suite `agent_action_disclosure_test.go` checks both completion producers,
pointer/value payloads, legacy/V2 records, scoped/session/wildcard callers,
independent outcome axes, malformed digests, durable context HTTP reads and
concurrent authenticated SSE subscribers. `action_disclosure_test.go` in the MCP
adapter runs the real authenticated handlers through tools/call text/structured
output and live JSON-RPC notifications. `TestContract_AgentScopedActionResultIsAnExplicitSummary`
pins the distinction between withheld detail and canonical evidence.

### Unread token inventory is not a safe access posture

API Access never claims no credentials or no full-access credentials from a
pending, denied, failed or malformed inventory read. Counts remain nonnumeric
until a complete supported response is admitted; inventory totals describe
only credentials visible to the caller. Malformed members and duplicate IDs
reject the whole response rather than inventing absence or a smaller inventory.
Legacy explicit nil lists and missing/nil/empty scope lists retain their existing
empty-inventory and full-access meanings respectively.

Persistent fixed-text feedback does not render server error bodies. Its explicit
retry runs the existing read only, one consumer request at a time; it preserves
token-name/scope drafts and existing read-only write restrictions. Creation of
one known token does not establish a complete inventory after an unread list.
Failed reads do not trigger the existing absent-token revocation reconciliation.
No server authorisation, session, scope, token reveal or mutation rule changes.

Normal-suite `security.test.ts` and `APITokenManager.test.tsx` cover invalid
envelopes/members/scopes, supported legacy shapes, pending and repeated failed
reads, explicit empty recovery, draft and authority preservation. Browser proof
uses safe denied/failed/malformed/populated/empty responses through the real
Settings consumer at desktop and narrow widths; it is not installed account
recovery or a claim about the separate private authoriser repair.

### OIDC discovery cannot republish an obsolete provider lifecycle

An explicit OIDC management initialization starts a new per-provider lifecycle
before discovery begins. Removal invalidates that lifecycle even when no service
has been published yet. A discovery completing under an older lifecycle stops
its unused candidate and reports failure; it cannot reinsert a removed service,
replace the current service or discard its pending login state. Removing and
re-enabling the same ID cannot reuse the removed lifecycle. Other providers are
independent. A failed replacement still retains the previously installed service;
its failure does not grant older in-flight discovery permission to publish.

Matching native login/callback initializations share a lifecycle and retain their
existing matching-snapshot reuse. Explicit management resets, including identical
settings, remain resets. Discovery and CA-file reads stay outside the manager
mutex; no pending nonce, PKCE verifier or return path is copied across resets.
Issuer, audience, signature, expiry, replay, TLS, claim and access-policy checks,
wire formats and routes are unchanged.

`TestOIDCInitializationManagementOwnership` uses real guest-local discovery and
channel barriers for native/management starts, removal, changed/identical resets,
failed reset, re-enable and provider isolation. The native management-handover
fixture saves a new client through the existing provider handler, starts its
login, then releases the old discovery. The current signed callback must create
a verified session, the old start must fail closed and replay must stay rejected.
These are source fixtures, not live-IdP, full-App, installed-client recovery or
historical-exposure proof. Broader concurrent configuration-save ordering and
SAML lifecycle are not established by these tests.

### OIDC userinfo only completes a verified sign-in (25 December 2026)

`handleSSOOIDCCallback` calls userinfo after ID token and nonce verification,
and only when a configured username, email or groups claim is absent from the ID
token. The request uses the provider's restricted SSO client, so address and
same-origin redirect checks apply to the discovered URL, and is limited to 5
seconds and 1 MiB. An answer without the ID token's exact `sub` is ignored. A
signed answer must pass go-oidc signature, issuer and audience checks.
`email_verified` travels only with the email it came with, and an ID token that
says unverified is still believed. Every failure logs a warning without the
answer, access token or subject and keeps the ID token's result. Token refresh
reads no claims and changes no roles. `internal/api/oidc_userinfo_test.go`
drives the real login and callback handlers through these cases.

### OIDC retains the bounded JOSE key and token verifier

OIDC discovery, remote JWKS and signed ID tokens use go-oidc's real verifier
with go-jose/v4 at least 4.1.6. The upstream default RSA JWK modulus ceiling is
4096 bits; Pulse must not raise its process-global limit to accept larger
provider keys. Supported RSA 2048/4096, P256/ES256 and Ed25519/EdDSA keys remain
usable. A larger provider key requires rotation to a supported key, not a
signature, issuer, audience, expiry or TLS-verification bypass. The ceiling
also applies while decoding a key set: a mixed JWKS is not automatically usable
merely because one of its keys is within range.

`TestOIDCJOSEJWKModulusBound` checks the exact default, both supported sizes and
the first out-of-range size without performing expensive oversized-key crypto.
`TestOIDCServiceJOSECompatibilityAndRejection` uses Pulse's actual discovery and
remote-key consumer with independently stdlib-signed tokens. It preserves key
IDs/subjects containing spaces and rejects invalid signatures, unsigned
algorithms, wrong issuers/audiences, expired tokens and P256/ES384 confusion.
Existing mixed unsupported-key and custom-CA/cross-origin controls still apply.
No verifier skip or library-limit override is introduced. These are source
obligations, not evidence of installed sign-in or publication.


### Audit CSV is a spreadsheet projection, not rewritten evidence

The canonical audit exporter prefixes dangerous text cells with one apostrophe
at CSV rendering only. ID, event type, user, IP, path, details and signature
text cannot begin as formulas, including after whitespace/BOM, with full-width
formula introducers, or with leading tab/CR/LF controls. Ordinary and already
literal text is unchanged; CSV quoting still owns column/row boundaries.
Generated timestamps, success and verification booleans keep their existing forms.

Verification receives the original signed events before this projection. Valid
v2 and historical signatures, invalid and absent verdicts, JSON evidence, stored
records, selection/tenant scope and the 10,000-event ceiling are unchanged.
Use JSON for lossless evidence; CSV's text marker is not part of the signed event.
`TestExporterCSVLiteralCells` covers every text column and idempotence;
`TestExporterCSVVerifiesOriginalSignedEvents` covers original inputs, real
signatures, repeat CSV/JSON exports and unchanged source records. The canonical
HTTP export tests retain attachment metadata and the same bounded, scoped rows.

### Proxmox trust choices are endpoint-scoped

Persisted PVE `tlsFingerprintOverrides` are exact authority/base-path operator
choices, including deliberate empty pins. Empty does not authorise TOFU or
inherit another endpoint's pin; with verification enabled, normal certificate
chain and hostname checks remain required. A known member's renewed certificate
is not automatically trusted. Unrelated saved pins, credentials, routing and
access restrictions remain unchanged. Primary and per-member edits cannot
silently disagree for the same authority. Trust maps are deeply copied before
candidate mutation and survive encrypted node save/reopen.

`TestPVEEndpointTrustOverridePersistenceAndClone` and
`TestPVEEndpointTrustSavedPolling` cover clone isolation, encrypted persistence,
valid-CA/renewed-pin controls and no authenticated HTTP on rejected TLS.

### Agent delivery is separate from authenticated transport

A saved agent enrollment or an authenticated rejected report does not establish
accepted current telemetry after a server restart. Pending delivery stays
informational, with its historical receipt, and cannot establish a live metric
reading or imply that credentials or command-channel policy were verified.

### Restricted outbound connections keep approved destinations pinned

`pkg/securityutil/outbound_http.go` owns restricted HTTP destination validation,
redirect policy and DNS pinning. `pkg/securityutil/pinned_dial.go` owns shared
numeric-address connection scheduling, including notification callers. The
dialer never resolves a hostname or expands destination permissions. Callers
must validate every candidate before handing it over.

The primitive validates and normalises numeric IPs, rejects malformed input,
deduplicates equivalent IPv4 forms, respects the requested TCP address family,
and races at most two staggered serial workers under one positive connection
timeout. Remaining time is shared among each worker's remaining candidates.
Caller cancellation cancels in-flight work. A successful connection cancels
competitors and closes any late successful loser without writing an HTTP
payload to it. Transport TLS and destination-policy checks remain in place.

`pkg/securityutil/pinned_dial_test.go` verifies family fallback, later-address
budget, concurrency, cancellation, late-connection closure, numeric-only input
and error preservation. Notification loopback controls exercise both clients
against a real stalled TCP address and a healthy receiver. The registry routes
both shared runtime files to these controls and the existing outbound policy
tests, keeping this primitive owned without moving notification allowlisting.

### Cloud metadata endpoints are refused under every outbound option (13 December 2026)

`validateOutboundIP` in `pkg/securityutil/outbound_http.go` checks a
never-allowed set before any allow flag: `169.254.169.0/24` (instance
metadata, AWS DNS and time sync), `169.254.170.0/24` (ECS task credentials,
EKS Pod Identity), `fd00:ec2::/64` (AWS over IPv6), `fd20:ce::254` (GCP over
IPv6), `100.100.100.200` (Alibaba), `192.0.0.192` (Oracle) and
`168.63.129.16` (Azure WireServer). It answers "metadata service address is
not allowed". `AllowPrivateIPs` and `AllowLoopback` never relax it. The IPv6
entries sit inside fc00::/7, and the others pass today, so before this every
`AllowPrivateIPs` client (SSO, AI providers, connection probes, tenant LAN
policy) could reach them. IPv4-mapped forms match through
`net.IPNet.Contains`, and NAT64 and other transition forms through the
`EmbeddedIPv4Candidates` recursion. The link-local endpoints no longer depend
on the link-local rule, so this set is the floor a future opt-in for
loopback or link-local destinations (for example a same-host SSO provider,
#5803) has to keep. The metadata hostname check ignores a trailing dot on
both the fetch and connection paths. Proof:
`TestValidateOutboundIP_NeverAllowsMetadataServices`,
`TestRestrictedOutboundHTTPClient_BlocksMetadataNamesResolvedToIPv6Metadata`
and `TestOutboundPolicy_RefusesFullyQualifiedMetadataHostnames` in
`pkg/securityutil/outbound_http_test.go`.

### Same-host SSO providers use an origin-scoped, environment-only opt-in (13 December 2026)

`RestrictedOutboundHTTPOptions.LocalAddressOrigins`, owned by
`pkg/securityutil/local_address_origins.go`, admits loopback and link-local
unicast destinations for exact `https://` origins only (scheme, lowercase
IDNA-ASCII host without a trailing dot, effective port; userinfo, path and
query never change the decision). Spellings `net/http` pools onto one
connection (Unicode and punycode hosts, an explicit or implied default port)
get the same decision, so a relaxed pooled connection is never reused by a
request the origin set did not match. It is not a client-wide flag:
`validateOutboundIPFor` relaxes only those two checks, after the never-allowed
metadata set, and multicast, unspecified and every other refusal still apply,
including through IPv6 transition forms. URL validation and the round tripper
match scheme, host and port. The pinned dialer sees only host and port, so it
never relaxes on those alone: the round tripper records its full-origin
decision in the request context (`withLocalAddressOriginDecision`), and
`dialAllowsLocalAddressOrigin` relaxes only when that decision is present for
the same host and port. A plain `http://` request to a trusted origin's host
and port whose name resolves to both a local and a public address is therefore
dialled only to the public address, and a dial to an HTTP proxy never relaxes.
Redirects stay same-origin and TLS verification is unchanged. TLS binds a
local destination to the configured name but is not an operator-only trust
anchor: OIDC roots are the system pool plus the provider's `caBundle`, an
on-disk PEM path that any user with SSO provider management permission can
select through the SSO provider API
(`OIDC_CA_BUNDLE` for the legacy environment provider). Which origins may use
local addresses is decided only by the server environment variable below.
`ParseLocalAddressOrigin` refuses `http://`, userinfo, paths, queries,
fragments, wildcards, zones, metadata hostnames and never-allowed literals.

The only caller is SSO (`internal/api/sso_outbound.go`): OIDC discovery, JWKS,
token and userinfo, SAML metadata and provider tests. The set comes from the
operator-controlled `PULSE_SSO_TRUSTED_ORIGINS` server environment variable,
with no API, UI or persisted setting. Invalid entries are logged and ignored,
accepted origins are logged, and `PULSE_HOSTED_MODE` disables it so a Pulse
Cloud tenant cannot widen its reach. `allowLoopbackSSOFetch` stays test-only.
AI providers, webhooks, connection probes and tenant LAN policy do not set the
option. This answers #5803 (rootless Podman `host-gateway` resolving to
`169.254.1.1`). Proof: `pkg/securityutil/local_address_origins_test.go` (parsing,
the per-origin relaxation, the metadata floor, a real TLS loopback request
that fails for other origins and on a certificate-name mismatch, a plain-http
request to the trusted host and port resolving to loopback and a public
address that never reaches a loopback listener, and the dialer's
decision-matching rules including pooled-spelling consistency),
`internal/api/sso_trusted_origins_test.go` (environment parsing and the
hosted-mode refusal) and `scripts/tests/test_oidc_session_docs.py` (operator
guidance in `docs/OIDC.md` and its served mirror).

### Reporting usage remains content-free and distinguishable from missing measurements

`internal/config/reporting_activity.go` is the canonical durable count store.
It retains 30 UTC-day buckets of closed report kinds and outcomes. Local opaque
schedule/period SHA-256 markers expire after 90 days and use existing config
storage encryption when configured. No raw report, recipient, schedule, scope,
organization identifier, range or error content enters the tally. Only schema
v20 scalar counters, measurement availability and elapsed observation days leave
the installation through the existing opt-out-controlled heartbeat. Local tally
errors never fail reporting. Mock mode never records real reporting activity.

Generation counts include separate attempts and complete direct response writes.
Distinct successful-generation days measure activity, including manual downloads
and scheduled retries, with same-day attempts counted once. Multiple days alone
cannot establish a fresh successful period or returning manual use. The adoption
summary keeps multi-day generation separate from successful repeat periods.
Saved files, SMTP acceptance, definite failures and uncertain acceptance remain
separate. Persisted successful saved-schedule windows count once. A successful
repeat period requires a different window on that schedule within 90 days,
including monthly reuse, so retries and same-period reruns do not inflate that
period metric. The aggregate
query uses only each eligible rotating ID's latest counts and marks old-schema,
missing-column and unavailable-tally data unmeasured. Elapsed observation days do
not establish continuous uptime, and SMTP acceptance does not prove inbox receipt.
No customer/account joins or paying-customer census are permitted.

`internal/config/reporting_activity_test.go`,
`internal/api/reporting_activity_test.go`, the telemetry payload/disclosure tests,
the server snapshot tests and the adoption-report tests verify this boundary.
Both privacy document copies and `docs/releases/TELEMETRY_SCHEMA_V20.md` disclose
the payload. Client source landing and compatible receiver activation remain
separate from release and installed fleet measurement.


### Investigation evidence retains tenant and runtime-source boundaries

Recovery HTTP and tool reads share `Manager.ListPointsForOrg`: a nonblank tenant
is required, cancellation and read failures remain errors, and ordinary reads
use that tenant's cached store. The optional demo source follows the current
fixture graph and never merges persisted tenant rows into demo evidence. The
real-to-demo-to-real regression checks both consumers and retained store data;
the persisted task regression excludes another tenant and another guest with
the same provider VM ID. Historical storage reads preserve source labels and
requested time bounds. These read paths add no credential, execution or approval
authority.

### Reports and metric summaries read only the requesting organization

The server's report engine (`pkg/server/server.go`) resolves the metrics store
of each request's organization through the multi-tenant monitor
(`EngineConfig.MetricsStoreForOrg`) and refuses a request that names no
organization, so no report path falls back to the default organization's
store. Report handlers also reject a resource that is not in the requesting
organization's inventory, scheduled runs resolve their scope against their
owning organization's inventory, and Pulse Assistant's `pulse_summarize`
reads its executor's organization. A resource ID that exists in two
organizations yields each organization only its own history.
`internal/api/reporting_org_scope_test.go`,
`TestReportingScheduledRunReadsOnlyItsOwningOrganizationsMetrics`,
`pkg/reporting/engine_org_scope_test.go` and
`TestSummarizeToolReadsOnlyItsOrganizationsMetrics` hold this boundary.

### Conflicting saved endpoint pins cannot select certificate trust

For equivalent Proxmox endpoint URL spellings, all nonempty saved member pins
must agree under the TLS verifier's existing case/colon normalization. Exact
spelling and map iteration can no longer select one of contradictory pins.
Resolution returns a fixed, credential-free trust-conflict error before a TLS
probe, password login, token read, first-use capture or polling-client creation.
The member stays unreachable to Pulse; an independently trusted sibling can
continue ordinary monitoring. No saved pin is removed or overwritten, and the
error cannot become an empty pin/CA or opt-out fallback. Agreeing pin formats,
nonempty invalid pins, primary-pin fallback, declared-member first-use and the
existing scheme/port/base-path/IPv4-mapped trust boundaries remain unchanged.

`TestClusterConflictingSavedPinsNeverAuthenticate` covers startup, recovery and
lazy selection in token/JSON/form modes, three URL spellings and both VerifySSL
settings with real TLS sockets. It checks zero TLS/login/read work for conflicts,
no installed client or trust mutation, sibling use, and accepted monitoring
following a normal reload with reconciled fixture pins. Existing established-pin,
first-use, cancellation, ownership and guest-admission controls still apply.
`TestClusterSavedPinResolutionRejectsConflicts` and
`TestClusterFirstUseCaptureDoesNotReconcileConflictingPins` retain the conflict
through normalized authorities, invalid nonempty pins and a capture race.
`TestClusterConflictingPinsEndpointProjection` uses the production endpoint
builder, real clients and monitor projection in all three auth modes: native
Online, identity and saved trust are not changed by failed Pulse reachability.
The producer also records contradictory exact duplicate saved rows before
its map/deduplication can overwrite them, and carries those endpoint conflicts
through initialisation, missing-client reconnect and cluster refresh. The
cluster owns a copy of that conflict set; aliases cannot escape it, and a
later repeated row cannot clear it. Normal configuration reload with agreeing
pins is required to resume that endpoint. A non-conflicting sibling is not
refused. The public constructor's optional conflict inputs preserve existing
callers and do not introduce a new trust mode. Producer tests cover both
routes, pin formatting, repeated contradictions and configuration ownership.
The projection cases include exact duplicates as well as URL aliases.
A credential-free agreement check also holds automatic topology refresh while
saved trust is contradictory: discovery cannot collapse the rows, move an
alias or substitute a pin to clear that refusal. Current trusted sibling
clients keep monitoring; topology changes wait for independently reconciled
configuration. `TestClusterPinConflictsSurviveMonitorLifecycle` exercises the
actual initialisation, missing-client retry and refresh/rebuild paths in all
three auth modes and both layouts, including normal refresh after reconciliation.
Saved-view consolidation also refuses a view with internal pin contradictions,
so map indexing cannot hide an earlier contradictory row before monitoring
starts. `TestConsolidatePVEInstancesRetainsInternallyConflictingPins` covers
both merge orders, repeated rows, same-node/address evidence and agreeing formats.
Internal agreement uses the TLS verifier's case/colon comparison even when
legacy identity formatting would erase or simplify a malformed nonempty pin;
colon-only, whitespace and prefixed pins cannot hide a contradiction.
The endpoint-ownership routing control uses a five-second fixture client and
a ten-second enclosing caller lifetime, rather than a one-second latency
criterion. It records elapsed time and both targets' request counts; unchanged
pin, admission and routing assertions remain required. Runtime timeouts and
separate timeout/cancellation controls are unchanged. This is not a diagnosis
or dismissal of the retained earlier one-second timeout.
Lock-evidence fixture cases use independent base-path namespaces while each
case's clients share the same guard key. A recycled loopback port cannot inherit
an earlier synthetic guest's cooldown. `TestGuestAgentLockEvidenceFixtureIsolation`
shares one listener and retains an earlier uncertainty fence unchanged while an
independent fixture completes its lock/command checks. No runtime fence is
cleared, expired or weakened; native guest recovery is not established.
This establishes source/consumer behaviour, not native recovery or attribution
of a guest, PBS or certificate report.


### First-use cluster trust includes password construction

Declared, previously untrusted Proxmox members use the existing credential-free
TLS capture and pinned retry whether the inherited primary pin fails during
password login or during the token-authenticated nodes probe. Startup, ordinary
unhealthy recovery and lazy first selection share this path. Capture still
requires typed local pin-mismatch evidence and cannot replace a primary, saved
member or concurrent winner pin; it never sends an HTTP request or credentials.
The pinned retry is not repeated to obtain a nodes count. Failed or cancelled
authentication installs no polling session; a separately accepted full-timeout
client is required before recovery becomes healthy. Refusal retains the
established runtime pin for a distinct later ordinary recovery. Saved trust,
CA/redirect policy, login encodings, cadence and guest/backup fences do not change.

`TestClusterFirstUseSessionAdmission` covers JSON password, existing form
fallback and token modes in all three phases, then ordinary member reads.
The adjacent refusal, established-pin and cancellation controls exercise actual
TLS sockets. Concurrent lazy selection retains serialized construction while
health/trust inspection stays usable during capture. `TestClusterFirstUsePasswordEndpointProjection` carries first-use
probe/full-session refusal and later public-read recovery into the monitor's
cluster-member projection without changing native Online state, identity or
saved fingerprints. This is source/consumer qualification, not installed
cluster recovery or attribution of an existing user report.


### Proxmox password success admits a complete session, not just HTTP 200

PVE and PBS consume the entire existing byte-bounded login body before
publishing ticket, CSRF token and the normal two-hour expiry together. The
shared `internal/securityutil/proxmox_session.go` parser requires canonical,
unambiguous envelope/session keys, complete UTF-8 JSON, a nonempty cookie-safe
ticket and a nonempty header-safe CSRF token. Unknown unique metadata such as
username and capabilities remains supported. Partial/null, duplicate or
case-conflicting credentials, extra JSON values, incomplete reads and oversized
tails fail without replacing the retained tuple or advancing PVE generation.
Validation errors contain no response credentials. A malformed success is not
a provider credential refusal and does not trigger JSON-to-form fallback.
A PVE, PBS or PMG password sign-in that got no answer (refused, timed out,
cancelled or untrusted certificate) is a connection failure, never an
authentication failure. `WrapSignInError` keeps the authentication label for
answered refusals only, so test-connection messages, auth-failure counts and
cluster failover do not blame the credentials.
`TestPasswordSignInFailureNamesTheRealProblem` covers all three products.

`session_response_admission_test.go` in both client packages exercises these
controls and eight joined expired readers, zero subsequent API/form requests
on invalid success, retained state and distinct later ordinary recovery with
coherent cookie/CSRF pairs. Cluster recovery additionally checks empty and
partial success for the retained polling client, with and without a previous
client. `TestPBSInvalidSessionKeepsFirstPollBoundary` exercises the real pinned
constructor, normal startup retry, poll executor and production broadcast:
invalid success installs no client, valid construction is not healthy telemetry,
and only the accepted first poll publishes recovered node/datastore readings.

TLS trust, credentials, auth encodings and 400/415 fallback, API-token paths,
renewal ownership, retries/cadence, guest/backup fences and History are unchanged.
The parser establishes response integrity, not cryptographic ticket validation
or native/installed acceptance. It neither attributes nor resolves a reported
PBS, Windows guest, restart or workload-safety incident.


### Rejected infrastructure URLs stay out of diagnostics

PVE/PBS constructors validate a host before logging it. URL syntax errors omit
`url.Parse`'s copy of the supplied input; ordinary validation reasons remain.
Cluster logs, health snapshots, recovery summaries and aggregate errors use
display-only labels:
a valid base URL or `[invalid endpoint]`. Health snapshots preserve each entry
even when rejected endpoints share that label, and are built only for enabled
log events. These labels never supply routing,
alias membership, saved configuration or TLS-pin identity. HTTP/HTTPS defaults,
base paths, authentication, CA/pin/opt-out choices and guest fences are unchanged.

`TestClientRejectedHostDiagnosticsContainNoCredentials` and
`TestClusterRejectedEndpointDiagnosticsContainNoCredentials` exercise actual
constructors, single/multiple endpoint routing and recovery with synthetic
userinfo/query/fragment and malformed URLs. Accepted-host and
`TestInfrastructureURLValidationPolicyUnchanged` controls preserve ordinary
routing and diagnostics. This bounds client diagnostics, not arbitrary provider
error text, previously saved logs, native trust recovery or an installed service.

### Patrol maintenance coverage widens no authority

Patrol inherits only maintenance from an ancestor window scoped
`resource_and_descendants`. Monitoring mode, lifecycle and the
`NeverAutoRemediate` lock are never inherited, so descendant scope can quiet
findings but cannot unlock or grant automated action on any resource.

### Startup provisioning cannot replace retained access

`pkg/server/server.go` admits environment-selected startup import only into an
absent or empty resolved data directory; a regular deployment `.env` is the
only allowed pre-start entry. Existing non-Proxmox settings, token/session
records, encryption keys, tenant directories and unknown contents all block it.
Admission uses the same `NormalizeStorageDir` path as persistence before any
filesystem probe: raw symlink/`..` traversal must not inspect an empty peer while
the importer writes a different existing destination, and a trailing separator
must not hide a final directory link. Canonical destination credential validation
and live/dangling link spellings have explicit regression controls.
Directory inspection errors, non-directories and symlinks are not absence.
Admission reads no file contents and creates no persistence/key. The importer
rechecks before creating persistence or writing and audits a classified refusal
without a path, archive or passphrase. This is not cross-process exclusion:
provision an isolated destination and keep the source archive outside it.

`TestStartupImportRetainsNonProxmoxAccess` exercises ordinary configuration
loading, retained agent-token validation and session/key bytes through both
production startup helpers. It also proves that deliberate `ImportConfig`
transfer still replaces the included records while keeping excluded local state.
`auto_import_destination_test.go` covers blank provisioning, `.env`, all
observed/unknown destination types, uncertain access, pre-write recheck and
file precedence/refusal. Encrypted export scope and authenticated Recovery
authorisation are unchanged; source proof is not installed transfer acceptance.

### Enrollment diagnostics do not copy upstream credential-bearing bodies

The agent retains only numeric HTTP status from non-200 enrollment replies;
server/proxy body bytes never enter an enrollment error or retry log. A bounded
amount may be drained and discarded without replacing the known status with a
body-read error. Success-response parse/read failures also use fixed local
reasons, not upstream JSON values, private read-error text or partial tokens.

An HTTP 200 reply is not confirmed authority until its body is complete, at most
64 KiB, structurally decodable and contains a nonblank runtime token. An
unconfirmed success ends the exchange loop without saving or releasing its
partial authority or replaying the possibly consumed bootstrap token. It preserves
existing state, reports uncertainty and suggests checking the server/proxy response
before restart. This does not undo remote issuance/revocation or restore lost
credentials. Cancellation remains recognizable as its original context error.

Both enrollment entrypoints, permanent/manual/transient status controls, complete
size-boundary/optional-field replies and raw read-error/close behavior are covered
by registered hostagent `enrollment_response_test.go` tests. The command-package
test of the same name exercises real trusted-HTTPS startup and retained identity
and CA bytes. Status policy, TLS/URL trust, command authority, payload fields and
private-file publication are unchanged; source proof is not original-estate or
installed acceptance and does not measure prior disclosure.

### Failed enrollment persistence does not release replacement authority

A successful bootstrap response is not usable startup authority until its
runtime token and any canonical ID have completed private publication and
permission checks. A local save failure returns no EnrollmentResult, leaves
in-memory authority unchanged, stops authenticated startup consumers and never
retries the completed exchange. A later ID failure preserves the already-saved
runtime token, including when a separately selected identity destination fails.
Existing atomic-file/link protections, TLS verification and command ceilings
remain unchanged; report-time identity refresh is still best-effort.

Persistence diagnostics disclose neither raw storage errors, private paths nor
credentials. They distinguish unconfirmed storage from absence: a permission
failure can follow publication, and bootstrap authority may already be consumed.
There is no automatic deletion, rollback or re-enrollment, no cross-file or
remote/local atomicity claim, and no promise of recovering previously lost state.
Registered hostagent and command-package `enrollment_persistence_test.go` cases
exercise storage failures, saved-state retention, one-use exchange behavior and
real trusted-HTTPS consuming startup. Saved-token restarts and manual 403 skip
remain supported by the existing enrollment controls.

### Saved agent identity read errors cannot create replacement identity

The Unified Agent entrypoint treats a non-absence error reading its selected
saved agent ID as a startup refusal, not permission to derive, persist or use a
replacement ID. The diagnostic names the readable-file recovery requirement
without exposing the private path, original ID, credential or filesystem error.
The refusal precedes enrollment, remote configuration, service dispatch and
updater/host/Docker/Kubernetes construction, retaining saved identity and trust.
A missing/readable-empty identity still permits first startup. Explicit
flag/environment IDs remain deliberate overrides with the same persistence
semantics. Credential selection, canonical enrollment, TLS verification and
monitoring-only command ceilings do not change.

Registered command-package coverage is in `agent_id_read_failure_test.go`:
real read obstructions preserve files and reach no authenticated consumer,
while known/explicit identities reach the real config transport and consistent
module configurations. This does not establish original-client recovery,
installed service state, exposure or release availability.

### Explicit agent credential-file failure does not borrow authority

The `cmd/pulse-agent/main.go` flag loader keeps `PULSE_TOKEN` separate from an
explicit `--token` so an environment value cannot shadow `--token-file`. A
selected unreadable or empty credential file stops startup without disclosing
the file path or contents and without substituting environment/state authority.
Non-empty direct tokens retain first priority. Implicit token-optional startup
still accepts a missing or readable-empty instance token file, but another read
failure stops configuration loading before any module receives an empty
credential. Its static correction hint discloses neither the saved path, file
contents nor nested filesystem error. Unselected implicit files are not read,
and enrolled runtime-token restart remains supported. Opaque credential contents
are not interpreted as shell assignments or unquoted on the operator's behalf.

Actual flag-loading/error controls are `TestLoadConfigTokenSources` and
`TestResolveTokenSelectedFileReadErrorIsPrivate`. The synthetic trusted-HTTPS
`TestHostAgentCredentialFileHandoff` also checks no request on selected-file
failure, no environment credential use, no token in agent logs, preserved
monitoring-only scopes/commands and ordinary process identity continuity.
Neither this local journey nor a credential's inventory entry establishes
authentication or recovery of an unobserved installed agent.

`TestResolveTokenImplicitFileReadStates` and
`TestLoadConfigRejectsUnreadableImplicitToken` exercise safe error classification
and real filesystem read failures without replacing saved state.
`TestResolveTokenDoesNotReadUnselectedImplicitFile` and
`TestLoadConfigKnownImplicitTokenStates` retain source precedence, token-optional
startup, enrolled restart, identity, TLS verification and command ceilings.

### Turning off guest agent readings (29 December 2026)

`PVEInstance.DisableGuestAgentReads` (`internal/config/config.go`,
`internal/config/pve_instances.go`, `Pulse#2439`) is a plain boolean preference with no
credential or network target. It only removes outbound guest agent requests. It does
not alter authentication, authorization, TLS pinning or SSRF boundaries, and it is not
a permission control: a command a user runs or approves is governed separately.
Verified by `TestPVEInstanceDisableGuestAgentReadsCopyMergeAndPersistence`.

### Infrastructure credentials remain within the configured HTTP origin

The shared `tlsutil.CreateHTTPClientWithTimeout` transport permits redirects
only within the first request's scheme, hostname and effective port. This
protects token and ticket headers, CSRF headers and replayable password bodies
before a redirected request reaches another service, subdomain or plaintext
endpoint. Redirect userinfo and invalid authorities are refused. Hostname
case, default ports and equivalent IPv6 literals are canonicalised; IPv6 zone
case remains significant. The existing ten-redirect limit and same-origin
proxy path/query redirects remain supported.

System CA checks, configured leaf pins, the TLS floor, explicit verification
opt-outs, initial HTTP configuration, DNS/proxy routing and independent cluster
member admission do not change. Guest-agent commands and backup-lock evidence
retain their stricter no-redirect policy, including same-origin redirects; an
ordinary read's policy cannot admit a redirected guest command.

`TestInfrastructureRedirectOriginPolicy`,
`TestInfrastructureRedirectChainAndLimit` and
`TestCreateHTTPClientRedirectAuthorityValidation` pin the shared boundary.
`TestInfrastructureRedirectRefusesConnectedOriginChanges` uses actual owned
TLS/plaintext sockets in CA, pin and explicit opt-out modes. PVE and PBS
`client_redirect_test.go` exercise actual token, ticket/CSRF and password
JSON/form flows plus retained same-origin proxy reads with synthetic credentials.
These are bounded source controls, not an installed connection or an observed
credential incident.

### Certificate capture uses the connection's socket authority

`tlsutil.FetchFingerprint` selects an explicit HTTP(S) URL's host and port,
including 443 for a portless HTTPS URL and 80 for a portless HTTP URL. Bare
hostnames and IP addresses retain the existing Proxmox default, 8006. Explicit
ports and IPv6 zones are preserved; IPv6 socket addresses are bracketed rather
than formed by appending a port to a bare literal. Proxy base paths never
change the socket authority. Invalid authorities, userinfo, query/fragment and
invalid ports fail before dialing, using the existing base-URL validation.

Capture remains only a bounded, credential-free TLS handshake with a parseable
peer certificate; it sends no HTTP request, grants no trust and changes no
saved pin, verification choice, CA policy or authentication. A plaintext HTTP
service cannot become trusted through this TLS-only capture. Declared-member
first-use and established-pin recovery rules remain as below.

`TestFetchFingerprintEndpointSelection` discriminates the previous wrong-port
and bare-IPv6 failures through the public helper. `TestFingerprintTargetAuthority`
and `TestFetchFingerprintRejectsInvalidAuthorityBeforeDial` check exact parsing;
`TestFetchFingerprintConnectedAuthority` and
`TestFetchFingerprintLegacyDefaultConnected` check actual distinct loopback
leaves over IPv4/IPv6 and unchanged bare-host defaults, without HTTP. Existing
cluster trust and provisioning controls remain required. This is source proof,
not installed connection recovery or completion of #2140.

`FetchFingerprintContext` additionally binds TCP dialing and the TLS handshake
to the caller's context under the same five-second ceiling. A cancelled or
expired caller receives no fingerprint, and a stalled capture closes its own
socket. The existing `FetchFingerprint` helper retains its background-context
interface and ordinary leaf/authority semantics. Proxmox first-use recovery
uses the context-bound helper and checks cancellation under the trust mutex
before committing a runtime pin; established pins and first-use eligibility
are unchanged. `TestFetchFingerprintCancellationContract` covers pre-cancelled
no-dial, stalled-handshake cancellation/deadline with peer-observed EOF, and
ordinary owned-leaf capture through both interfaces without HTTP. These are
local source/connection-lifecycle proofs, not installed trust recovery.

### TLS pin failures remain local typed trust evidence

`tlsutil.FingerprintVerifier` preserves its existing certificate digest checks,
normalisation, minimum TLS version and mismatch diagnostic, while returning a
`FingerprintMismatchError` from the local verifier. Error wrapping retains the
type; provider text repeating that diagnostic does not acquire it. Proxmox
cluster first-use admission uses this distinction and never automatically
replaces a known primary or member pin. `TestFingerprintVerifier_MismatchedFingerprint`
in `pkg/tlsutil/tlsutil_test.go` checks digest identity, wrapping and rejection
of quoted text; `TestClusterClientFingerprintTrustContract` supplies connected
startup/recovery/first-use proof. CA verification and the existing explicit
unverified-discovery modes are unchanged. No live security acceptance is claimed.

### Existing PMG collection choices constrain provider reads

The owning PMG collector honours the saved mail, queue, quarantine and domain
switches at its read boundary. `PMGInstance.MonitoringConfigured` distinguishes
new explicit all-off choices from old configurations that stored only zero
booleans: those old ambiguous entries retain the existing mail-statistics
default until a collection option is saved. This is not retrospective proof of
intent or privacy. The discriminator survives encrypted node persistence and
reload, covered in `TestPMGCollectionPersistenceDefaults` in `config_load_test.go`.
Scope changes apply to subsequent polls, not requests already in flight;
pausing remains the boundary for all ordinary reads. Authentication, TLS and
permissions are unchanged, and no live mail/privacy acceptance is claimed.

### Removing browser-origin trust is a durable explicit patch

The system settings handler accepts an explicit empty string for
`allowedOrigins` and applies it only after the durable save succeeds. Omitted
origins do not reapply a different saved value to the runtime. Null and
non-string values are invalid requests. GET presents the effective runtime
policy, not a saved value concealed by a deployment override.

Either existing override marker (`ALLOWED_ORIGINS` or `allowedOrigins`) keeps
the deployment policy authoritative. A requested different value is rejected
with `409 env_locked` before any part of the patch is persisted. The unchanged
value sent by a disabled form field leaves underlying disk policy untouched
and permits other settings to be saved. Clearing origins grants no CORS headers;
production config reload does not revive removed trust. No change to the
existing development localhost fallback or deployment environment precedence
is made. CORS never replaces authentication, `settings:write`, CSRF, TLS or
iframe policy. The `TestAllowedOrigins*` controls in
`internal/api/system_settings_telemetry_test.go` cover real middleware responses,
exact-list matching, protected writes, rejected/failed saves and reload.

Assistant retained-history wiring uses the store belonging to its current
monitor and read-only metric queries. Canonical identity resolution precedes
store lookup, and ambiguous names fail with a request for canonical identity.
This provider extension grants no infrastructure execution or write authority.

API-token rename is an authenticated token-management mutation: blank labels
fail closed, successful changes are persisted and audited as `token_renamed`,
and neither the plaintext credential nor its stored hash is exposed or
rotated. Rename UI copy must state that connected agents remain unchanged.
Live token-file reloads must serialize their disk snapshot with in-process
rename, scope-update, rotate, create, and revoke mutations under `config.Mu`.
An older watcher snapshot may never overwrite newer runtime and durable token
state; `TestConfigWatcher_ReloadAPITokensDoesNotOverwriteConcurrentMutation`
is the required concurrency proof.

Pulse-minted Unified Agent credentials follow least authority at issuance.
Implicit and ordinary monitoring installs require `agent:report` and
`agent:config:read`; host collectors may additionally receive only
`docker:report` and `kubernetes:report`. The role policy denies wildcard,
operator, action, `agent:exec`, `agent:manage`, and unknown future scopes.
Issuance and runtime admission reject non-canonical role credentials;
persisted-token loading durably subtracts historical excess scopes and rejects
a credential missing its mandatory baseline. Execution scope is added only for
an explicit command-capable installer choice. Local runtime
authority remains an independent ceiling: a credential with `agent:exec`
cannot promote a service installed as `monitoring-only`, and Agent Doctor must
warn when such excess scope remains attached to that runtime.

Privileged host telemetry crosses only the local typed helper boundary owned by
`internal/agenthelper/` and `cmd/pulse-agent-helper/main.go`. That root process
has no network or Pulse credential, admits only the configured collector UID
through Linux peer credentials, and exposes named versioned collection
operations rather than command, path, argument, environment, or shell input.
Protocol decoding is bounded and strict, request deadlines are mandatory, and
audit records contain metadata only. SMART and Proxmox LXC filesystem payloads
remain local collector data and must never be copied into helper audit output.
The server owns listener and accepted-handler shutdown: an ended service
context closes blocked transports and skips new provider dispatch, then joins
accepted handlers and close callbacks. This is cooperative local cleanup, not
revocation or rollback of an accepted operation; peer disconnect alone conveys
no such guarantee. `internal/agenthelper/server_lifecycle_test.go` and the Unix
lifecycle test in `cmd/pulse-agent-helper/main_test.go` exercise these boundaries
without changing peer admission, operation authority or durable update recovery.
Temporary listener failures use a bounded, cancelable 5-ms-to-1-second backoff
instead of a busy retry loop; successful accepts reset it. The registered
`server_accept_retry*_test.go` fixtures preserve accepted work and terminal
cleanup without changing peer grants, connection limits or request deadlines.
Container inventory is a bounded helper-owned projection of fixed
Docker/Podman daemon endpoints, never a daemon proxy. Update staging accepts
only an artifact identity and digest from the fixed collector-owned quarantine;
the request cannot select a source, destination, target, URL, command, or
argument. The helper revalidates the quarantine owner, signature, digest, ELF
shape, regular-file identity, symlink resistance, and byte ceiling before
copying into fixed root-owned staging. Activation and rollback then revalidate
the root boundary, perform atomic replacement, and durably bind the transition
identity before changing the root-owned collector binary.
The helper must identify the candidate statically as the Pulse agent Go
command, require both its build metadata and bounded `--version` output to
equal the requested target, and reject a target that does not advance the
installed version. Commit is accepted only from the activating process ID when
the digest of its live `/proc/<pid>/exe` equals the pending artifact digest.
Activation is not final authority: the helper records a bounded pending state
and last-known-good digest before replacement, and exposes an exact typed
commit. Only the replacement collector's local readiness plus an accepted new
authoritative report may request commit. Restart/power-loss recovery and the
deadline watchdog roll back an uncommitted activation, while strict private
handoff parsing and fixed artifact cleanup prevent a collector-selected target
or stale quarantine from widening that boundary. Configuring the helper also
requires a successful versioned health exchange at collector startup and
forbids privileged telemetry fallback into the collector process.
Helper health exposed beyond the local process is a classified status boundary,
not a copy of privileged error output. SMART, Proxmox LXC filesystem, and
container inventory failures share one operation-aware module status, but only
stable transport/provider categories may enter host or Docker reports. Raw
helper messages, request payloads, bearer-shaped values, local paths, and
provider output must be discarded before serialization. A Docker-only status
report explicitly marks inventory incomplete, retains the last complete server
snapshot, and cannot widen the collector into direct rootful socket access or
create a remediation grant.

Remediation credentials belong only to the separately installed
`pulse-agent-runner`. They bind organization, canonical host identity, token
record, runtime role, and `typed_actions.v1`; monitoring credentials cannot be
upgraded in place or accepted on the action session. The runner's closed
protocol permits only the enumerated typed host, Proxmox guest, and container
operations with strict payloads, target binding, deadlines, request digests,
replay protection, cancellation, and durable terminal receipts. Generic
shell/exec, unrestricted `read_file`, deploy, and trusted-origin bypasses are
forbidden. The legacy combined command channel remains a disclosed full-trust
migration boundary only until runner enrollment and live session parity are
qualified; it is not safe-profile authority.
Development admin bypass applies only when no explicit API credential is
present. Bearer, X-API-Token and WebSocket token credentials retain normal
validation, tenant identity and scopes. Invalid explicit tokens cannot fall
back to development authority. This preserves the exact bearer identity needed
for runner activation and self-revocation.

The action runner necessarily has a writable host view for its closed mutation
set, so `ProtectSystem=strict` is not a valid runner sandbox claim. Its separate
credential, no-listener transport, typed admission, target and digest binding,
bounded capabilities, state privacy, and durable receipts are the compensating
boundary; collector and helper filesystem hardening remains independent.
Action-runner issuance and rotation are a two-phase durable host-bound
transition per organization and canonical agent ID. Re-issuance prepares a
ten-minute replacement credential while retaining the prior active record,
returns the new plaintext secret only after persistence succeeds, and removes
older unactivated replacements. Issuance, root-owned runtime configuration,
session admission, typed payloads, and receipts share one bounded
action-identity vocabulary, so an unsafe or unrepresentable host identity is
rejected before any action credential is minted. The pending credential may authenticate one
exact runner transport in a separate bounded pending slot but cannot become
dispatch authority. Pending reconnects replace only that slot; they cannot
close or displace the active predecessor, which remains the dispatch target
until activation begins. Activation first fences the host's session authority
under the execution-server lock, so neither transport can dispatch or satisfy
inbound work while the credential inventory is being changed. Every typed
request and durable-operation query is also bound to an immutable per-WebSocket
authority generation; a promoted replacement cannot complete work sent to the
predecessor even though both share the same host identity. A failed initial
save restores the token inventory before removing the fence, successful
persistence commits the exact pending map swap before unfencing, and an
indeterminate compensating save removes both active and pending transports.
After the runner
durably records its current activation nonce as pending, its authenticated
activation request durably activates the replacement and revokes the
server-recorded predecessor set, then atomically promotes the exact pending
transport under the same token-inventory transaction; displaced transport
cleanup occurs outside both locks and the local activated marker follows that
commit. If the pending transport vanished or was superseded, a compensating
durable save restores both sides of the transition and returns conflict. If the
compensating save itself fails, memory remains aligned with the last known
durable activated inventory and the response is indeterminate rather than a
false success. Session cleanup and socket I/O occur only after both locks are
released. An initial persistence failure also restores both sides;
an unactivated replacement expires without revoking the predecessor.
Installer recovery stops the replacement and may restore a predecessor only
after a bodyless self-cancellation durably removes the exact pending credential
under the activation transaction lock. Activation conflict or any transport,
TLS, persistence, or admission-tombstone uncertainty retains the new
credential/runtime and surfaces repair-required rather than reinstalling a
secret that the server may already have revoked. Retention is claimed only
after the exact requested replacement bearer is atomically and durably
reinstalled with root-only ownership; failure keeps the runner stopped and
requires re-enrollment without restoring the predecessor.
That invalidation is exact and post-persistence: it matches organization,
token, canonical agent, hostname, runtime role, and typed capability before
closing the session, so a stale rotation cannot evict a replacement. Activation
is idempotent for an already committed exact credential so transport-level
response loss is recoverable without requiring a stale pending-session
snapshot. The
runner may also delete only its own matching record using its bearer
credential; browser sessions and a caller-selected token ID are rejected, and
persistence failure restores the prior inventory. Installer teardown keeps the
secret in a private file/config boundary rather than argv, stops and disables
the runner first, and removes no artifact until self-revocation is durably
confirmed. Runner WS and lifecycle HTTP use HTTPS/WSS with normal/custom CA
trust or exact DER pinning; plaintext accepts only exact `localhost`, `127/8`,
or `::1` literals, never resolver-controlled `*.localhost`, and curl `-k` never
carries the runner bearer. These bearer-bearing lifecycle clients also disable
ambient proxy discovery so an unconfigured `HTTP_PROXY`/`HTTPS_PROXY` cannot
receive the credential.
Safe-profile migration uses the authenticated
`POST /api/agents/collector/reduce-authority` transition. The server accepts
only the caller's exact organization, agent, and canonical hostname; rejects
wildcard, cross-host, and cross-organization credentials; durably removes both
`agent:exec` and `agent:manage`; restores a deep token snapshot on persistence
failure; and then closes only the superseded live collector session. The
installer must not undo that server-side reduction during local rollback and
must strip collector command flags from any restored service definition.

Own Pulse's canonical privacy disclosures, outbound usage-data boundary,
and the security-facing settings surfaces that expose authentication posture,
token-management visibility, and privacy controls to operators. Customer-facing
privacy and Settings surfaces must not present maintainer commercial-event
controls as normal product settings.
Configuration-level validation also keeps Proxmox cluster-node display
overrides presentation-only: valid Unicode is bounded to 128 code points,
control characters are rejected, and tenant deep copies must isolate the
retained identity ledger and aliases. Those labels never become authentication
principals, API-token ownership, credential lookup, TLS identity, routing
authority, audit actor identity, or organization scope.

External-probe mobile notifications are a metadata-minimization boundary.
Only the generated event type, generic operator copy, canonical alert ID,
severity/category, and `view_alert` action may leave the instance through
Relay. Agent names, hostnames, target names, URLs, IP addresses, failure text,
and target lists must remain local. Detection remains behind the existing
Pulse Pro availability entitlement; the push adapter cannot turn Relay access
into availability-probe entitlement.

`cmd/pulse-agent/main.go` treats disk inclusion as explicit local operator
configuration. It may override Pulse's automatic filesystem suppression only;
it must not override a matching operator exclusion or introduce remote
authority to expand the reported filesystem set silently.

The local `--disable-cluster-peer-sensors` control may suppress only the
agent's outbound Proxmox peer sensor SSH probes. It neither accepts a remote
command nor changes SSH credentials, target authority, agent scopes, token
handling, enrollment, or the local host/SMART/Ceph/Proxmox reporting boundary.

The local `--proxmox-backups-from-pbs` control in `cmd/pulse-agent/main.go` may
only narrow access. It leaves `PVEDatastoreAdmin` off this agent's own Proxmox VE
token and takes back one it already holds. It grants nothing, never changes the
shared `pulse-monitor@pve` user, and cannot be set by remote configuration or a
server response. It is off by default, so an upgrade changes no permission.

Retained Patrol objective briefs and optional context are operator-authored AI
content. They are encrypted at rest in the organization-scoped Pulse data
directory and loading fails closed if decryption fails. Audit and telemetry
records must not contain the brief, optional context, observer artifact,
resource identifiers, or health evidence. Audit records may include the
objective ID; usage telemetry may include only content-free aggregate lifecycle
counts. When Patrol is enabled, applicable active objective text becomes part
of the context sent to the configured AI provider under the same local-provider
and non-local provider-bound resource-policy redaction rules as other Patrol
context. Merely saving an objective makes no outbound model request.
When a configured provider returns an observer proposal through the first-party
Patrol builder, the bounded probe and requirements artifact is persisted only
inside the same encrypted objective document. Public objective reads and later
Patrol prompt seeds omit the artifact, and telemetry/audit surfaces remain
content-free. The proposal is not executable and carries no infrastructure
mutation authority; any future validator or installer must preserve this
confidentiality boundary while enforcing declared secret references rather
than accepting secret values.
The canonical and shipped privacy documents must state this retained-data and
telemetry boundary explicitly and remain byte-for-byte synchronized, so the
promise visible inside the product cannot drift from the repository policy.
Their telemetry table must identify the current schema version and name every
outbound JSON field individually. Grouped prose may explain related aggregates,
but it cannot replace field-level disclosure or make a newly added counter
invisible to operators reviewing exactly what Pulse sends.

### Independent content-free investigation measurements (17 November 2026)

Schema v23 counts closed investigation runs in a private installation-scoped
30-day ledger, independently of finding cleanup. The canonical writer is
`internal/config/patrol_investigation_telemetry.go`; core's
`internal/api/patrol_investigation_telemetry.go` records a closed session and
later canonical action transitions before any finding lookup. Organization/run
identity is hashed locally for deduplication; only counts, fixed categories,
availability and observation age leave the installation. Replays update one
run and do not extend its original completion window. Distinct retries remain
distinct. Startup replays retained post-observation sessions for crash recovery
without backfilling a falsely complete pre-upgrade window. Read/write failures
remain unavailable, and a failed observation is retried before coverage returns.

`InvestigationHandoffReason` in `pkg/aicontracts/investigation_telemetry.go`
is a closed vocabulary. Model conclusions may classify human decision,
missing evidence or unsupported remediation. A specific recorded handoff reason
survives measurement and replay. If the reason is absent, unspecified or invalid,
an expired action, disabled commands or unavailable guest actions supply the
fallback category in that order. No
heuristic reads customer prose to classify a handoff. Unknown attribution is
unspecified. Labels do not grant authority or score model quality.
`internal/telemetry/patrol_investigation_runs.go` owns the outbound projection.
Old surviving-finding counters retain their old semantics solely for published
wire compatibility; schema23 aggregate reports keep a separate denominator,
coverage and release cohort. Sender, preview type, private receiver, migration,
aggregate query and authenticated reader must evolve together. Privacy and the
pending schema23 release note disclose the exact fields and rollout boundary.

Proofs: `TestPatrolInvestigationTelemetry*`,
`TestPatrolInvestigationMeasurementsDoNotRequireSurvivingFindings`,
`TestConcludeInvestigationHandoffAttributionIsClosedAndReplaySafe`, and
`TestPatrolInvestigationRunTelemetryPreviewIsAggregateOnly`. Receiver tests
reject inconsistent partitions and older-schema spoofing. Aggregate proofs
retain null counts for unmeasured/older installs and reject extra content.

Shutdown in `pkg/server/server.go` gives open HTTP requests three seconds and
then closes them, so an event stream cannot use up Docker's ten-second stop
window before state is saved and the databases are closed.
`TestStopHTTPServersClosesOpenStreams` is the proof.

`cmd/pulse-agent/main.go` shares its self-update lock with the Docker module.
An agent that is updating itself refuses a container update before any change.
The lock grants no authority and changes no signature or checksum check.

## Canonical Files

1. `SECURITY.md`
2. `docs/PRIVACY.md`
3. `frontend-modern/public/docs/PRIVACY.md`
4. `frontend-modern/src/utils/docsLinks.ts`
5. `frontend-modern/src/api/security.ts`
6. `frontend-modern/src/components/Settings/APIAccessPanel.tsx`
7. `frontend-modern/src/components/Settings/APITokenManager.tsx`
7. `frontend-modern/src/components/Settings/APITokenManagerDialogs.tsx`
8. `frontend-modern/src/components/Settings/apiTokenManagerModel.ts`
9. `frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx`
10. `frontend-modern/src/components/Settings/SecurityAuthPanel.tsx`
11. `frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx`
12. `frontend-modern/src/components/Settings/QuickSecuritySetup.tsx`
13. `frontend-modern/src/components/Settings/SecurityPostureSummary.tsx`
14. `frontend-modern/src/components/Settings/SSOProviderTypeIcon.tsx`
15. `frontend-modern/src/components/Settings/useAPITokenManagerState.ts`
16. `frontend-modern/src/components/Settings/useSystemSettingsState.ts`
17. `frontend-modern/src/constants/apiScopes.ts`
18. `frontend-modern/src/utils/apiTokenPresentation.ts`
19. `frontend-modern/src/utils/auditLogPresentation.ts`
20. `frontend-modern/src/utils/auditWebhookPresentation.ts`
21. `frontend-modern/src/utils/securityAuthPresentation.ts`
22. `frontend-modern/src/utils/securityScorePresentation.ts`
23. `internal/api/security.go`
24. `internal/api/security_tokens.go`
25. `internal/api/system_settings.go`
26. `internal/config/config.go`
27. `internal/config/watcher.go`
28. `internal/telemetry/telemetry.go`
29. `internal/telemetry/service_health.go`
30. `internal/config/workload_history_activity_tally.go`
31. `internal/api/telemetry_workload_history.go`
32. `pkg/server/service_health.go`
33. `pkg/server/telemetry_pulse_intelligence.go`
34. `internal/api/router_routes_auth_security.go`
35. `internal/crypto/crypto.go`
36. `internal/securityutil/secure_storage_dir.go`
37. `internal/cloudcp/auth/magiclink.go`
38. `internal/cloudcp/auth/magiclink_store.go`
39. `pkg/tlsutil/fingerprint.go`
40. `pkg/audit/audit.go`
41. `pkg/audit/async_logger.go`
42. `pkg/audit/sqlite_logger.go`
43. `pkg/audit/signer.go`
44. `pkg/audit/sqlite_factory.go`
45. `pkg/extensions/audit_admin.go`
46. `scripts/telemetry_adoption_report.py`
47. `frontend-modern/src/components/Settings/DataHandlingPanel.tsx`
48. `frontend-modern/src/components/Settings/dataHandlingPanelModel.ts`
49. `internal/api/agent_exec_token_binding.go`
50. `internal/logging/logging.go`
51. `pkg/auth/agent_credentials.go`
52. `pkg/auth/rbac.go`
53. `pkg/auth/rbac_manager.go`
54. `pkg/auth/sqlite_manager.go`
55. `pkg/server/server.go`
56. `pkg/securityutil/outbound_http.go`
57. `pkg/securityutil/pinned_dial.go`
58. `internal/config/patrol_investigation_telemetry.go`
59. `internal/telemetry/patrol_investigation_runs.go`
60. `internal/config/infrastructure_map_activity_tally.go`
61. `internal/config/infrastructure_map_topology_tally.go`
62. `pkg/securityutil/local_address_origins.go`
63. `internal/config/activity_tally.go`
64. `internal/config/summary_activity_tally.go`


## Shared Boundaries

The generated typed helper and effective-unit admission retain `PrivateNetwork=true` on every platform, including native linux-386 and unknown architectures. `RestrictAddressFamilies=AF_UNIX` is additional hardening, not a portable proof of IP socket denial: systemd ignores this filter on native 32-bit x86. `SystemCallArchitectures=native` does not repair that ABI limitation.

- Configured local-admin synchronisation is a runtime identity replacement, not an additive role grant: changing the configured identity removes the previous bypass, and clearing it during first-run reset clears that bypass. Configurable authorizers must synchronise identity updates with concurrent authorization reads; other users still require their own policy grants.

### Notification recovery reload ownership

Refreshing the notification queue handler on reload changes only its default
monitor reference, under a handler-local lock. It does not remove route
administrator or settings-scope checks, expose queue contents to new callers, or
change tenant selection. Missing owners fail with 503 rather than dereferencing
nil.

The authenticated security-status currentUsername is the validated caller principal, not an administrator configuration disclosure. Public responses omit it. An organisation-scoped local session may receive its own identity while authUsername and instance-settings capabilities remain withheld; clients must not interpret identity availability as privilege. A manager of that organisation additionally receives the org-bound infrastructureRead, availabilityRead and reportingRead capabilities, because their routes admit org managers through RequireOrgAdmin / ensureOrgAdminSession and read only that organisation's state (reports read only its inventory and metrics store, and reportingRead still requires read:nodes); this never extends to authentication, SSO, API tokens, users, roles, audit, relay, system, updates, logs, diagnostics or billing surfaces, whose routes use ensureAdminSession and admit instance administrators only, and refuse an API token bound to a tenant organization whatever its scopes.

API token scope copy must match runtime authority. `ai:chat` covers Assistant
conversation, model selection, sessions, and knowledge reads only. Knowledge
save/delete/import/clear and explicit governed action approval/execution
require `ai:execute`; relay-mobile chat access does not inherit it. Browser
sessions retain their authenticated product permissions, while token requests
with missing, unknown, or unrelated scopes fail closed.

1. `frontend-modern/src/api/security.ts` shared with `api-contracts`: the security frontend client is both a security/privacy control surface and a canonical API payload contract boundary.
2. `frontend-modern/src/components/Settings/APIAccessPanel.tsx` shared with `frontend-primitives`: the API Access settings intro is both a security/privacy token-management trust surface and a canonical settings-shell presentation boundary.
   Its Docker / Podman token wording must come from
   `frontend-modern/src/utils/apiTokenPresentation.ts` rather than page-local
   copy. The scope-reference action may compose frontend-primitives'
   `ButtonLink` info variant for external docs-link chrome and new-tab safety;
   security-privacy owns the scope trust copy, not the anchor shell.
   Phone layouts may tighten this intro into the shared compact settings frame,
   but scope-reference access, token inventory semantics, and credential-safety
   guidance must remain visible and unchanged.
3. `frontend-modern/src/components/Settings/APITokenManager.tsx` shared with `api-contracts`: the API token settings surface is both a security/privacy control surface and a canonical API payload contract boundary.
   Token-management table rows are security-facing content, but the visual
   table frame and scroll shell belong to `frontend-primitives`
   `PulseDataGrid`; do not add token-surface-local overflow, side-border, or
   negative-margin wrappers around the inventory grid. Scope-reference
   documentation links compose `ExternalTextLink` for shared rel/target safety
   and link chrome.
   API token scope selectors follow the same split: security/privacy owns
   the wildcard, preset, and custom scope semantics, while frontend-primitives
   owns the pressed selector pill chrome through `SelectablePillButton`.
   Full access is a deliberate wildcard choice, not the default empty
   selection. The token creation form must require an explicit scoped preset,
   custom scope, or Full access selection before a credential can be minted.
   Existing token rows may open an explicit checkbox checklist for in-place
   scope editing. That editor must initialize from the token's effective live
   scopes, preserve wildcard exclusivity, reject empty or unchanged
   submissions, state that the token value does not rotate, and keep the
   dialog open when the backend rejects the transition.
   Stable in-page anchors for sibling API Access onboarding panels are allowed
   only as navigation into the token creation section; those sibling panels do
   not own token scope derivation or preset contents.
3. `frontend-modern/src/components/Settings/APITokenManagerDialogs.tsx` shared with `api-contracts`: the deferred API token edit and revoke dialogs preserve the shared security/privacy and API contract boundary.
   The dialogs may load on demand after the operator selects their row action.
   This bundle boundary changes neither authorization nor mutation semantics
   and must preserve the explicit revoke confirmation, scope validation, and
   failed-edit state.
4. `frontend-modern/src/components/Settings/apiTokenManagerModel.ts` shared with `api-contracts`: the pure API token settings model is both a security/privacy control surface and a canonical API payload contract boundary.
5. `frontend-modern/src/components/Settings/DataHandlingPanel.tsx` shared with `frontend-primitives`: the data-handling settings surface is both a security/privacy trust surface and a canonical settings-shell presentation boundary.
6. `frontend-modern/src/components/Settings/dataHandlingPanelModel.ts` shared with `frontend-primitives`: the data-handling settings model is both a security/privacy posture projection and a canonical settings-shell presentation boundary.
7. `frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx` shared with `frontend-primitives`: the general settings privacy panel is both a security/privacy control surface and a canonical settings-shell presentation boundary.
   Privacy documentation links compose `ExternalTextLink`; security-privacy
   owns the telemetry/privacy meaning and retention copy. Localized settings
   copy for this surface may route through `frontend-modern/src/i18n/messages.ts`
   and `frontend-modern/src/i18n/policy.ts`, but translation must preserve the
   governed privacy guarantees and leave machine-facing tokens such as
   `PULSE_TELEMETRY`, API fields, config keys, commands, logs, and product or
   source identifiers untranslated.
   At phone widths, the expanded privacy explanation may collapse to a
   localized details link to the same canonical privacy document. The
   telemetry state, environment override, and outbound-data control meaning
   must remain directly visible; density must never imply weaker disclosure or
   a different telemetry default.
8. `frontend-modern/src/components/Settings/SecurityAuthPanel.tsx` shared with `frontend-primitives`: the authentication settings surface is both a security/privacy control surface and a canonical settings-shell presentation boundary.
9. `frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx` shared with `frontend-primitives`: the security overview settings surface is both a security/privacy control surface and a canonical settings-shell presentation boundary.
   Security guide links compose `ExternalTextLink`; security-privacy owns the
   hardening and proxy-auth guidance semantics.
10. `frontend-modern/src/components/Settings/useAPITokenManagerState.ts` shared with `api-contracts`: the API token settings state hook is both a security/privacy control surface and a canonical API payload contract boundary.
11. `frontend-modern/src/constants/apiScopes.ts` shared with `api-contracts`: the API token scope catalog is both a security/privacy token-management trust surface and a canonical API token payload boundary.
    Scope labels and descriptions are visible security controls. Docker /
    Podman scopes must use the shared source-platform label rather than
    generic `container` copy.
    The `ai:execute` scope must stay labeled and described as Pulse
    Intelligence actions for governed Patrol actions: plans, approvals,
    policy-allowed fixes, verification, and history. Security-facing token
    setup must not present it as generic operations workflow access.
12. `frontend-modern/src/utils/apiTokenPresentation.ts` shared with `api-contracts`: the API token presentation helper is both a security/privacy control surface and a canonical API token management boundary.
13. `internal/api/agentbinding/policy.go` shared with `agent-lifecycle`, `api-contracts`: install-token command-channel binding is simultaneously an agent lifecycle admission policy, a canonical API identity contract, and a security boundary.
14. `internal/api/agenttokens/install.go` shared with `agent-lifecycle`, `api-contracts`: agent install-token issuance and persistence are simultaneously an agent lifecycle authority, a canonical API token contract, and a security boundary.
    It owns Docker / Podman token copy for API Access, token presets, usage
    summaries, and revoke warnings so security-facing copy does not drift into
    page-local `container runtime` labels.
13. `internal/api/security.go` shared with `api-contracts`: the security handlers are both a security/privacy control surface and a canonical API payload contract boundary.
    SSO session status must distinguish stable identity from presentation:
    `ssoSessionUsername` remains the provider-scoped principal used for
    authorization-sensitive comparisons, while `ssoSessionDisplayName` is
    display/contact metadata for app chrome. Security/privacy surfaces may show
    the display label, but they must not use mutable username, email, or name
    claims as proof of admin, organization owner, token owner, or tenant
    membership.
14. `internal/api/security_tokens.go` shared with `api-contracts`: the security token handlers are both a security/privacy control surface and a canonical API payload contract boundary.
    Pulse Mobile relay token creation is a security token-management surface,
    but it is not a free API-token convenience. After admin and
    `settings:write` authorization, `POST /api/security/tokens/relay-mobile`
    must fail closed with the standard license-required response unless the
    active entitlement includes the paid `relay` feature.
15. `internal/api/system_settings.go` shared with `api-contracts`: the system settings telemetry and auth controls are both a security/privacy control surface and a canonical API payload contract boundary.
    Remote command authorization is also a trust boundary: security-facing
    copy and controls must distinguish desired command policy from applied
    agent runtime truth. `/api/connections` `fleet.commandPolicy` is the
    source for desired, applied, enforcement, and reason; top-level
    `remoteControl` or `commandsEnabled` must not be used to imply that a
    desired server state is already enforced on the agent when the applied
    report is missing or divergent.
    Token conflict advice requires exactly two distinct, unexpired legacy
    command tokens bound to this agent and scoped exclusively to the
    current organization. One must be the reporting token. A collector
    and an action runner can legitimately share an agent. The reason
    contains no credential identifiers, names or hints. It cannot change
    bindings or grant access. Revocation requires separate confirmation
    in API Access.
    Report branding settings are also a trust-surface payload because they
    can carry operator-authored names and logo material into generated PDFs.
    `reportBranding` updates must validate object shape, supported keys,
    string types, bounded lengths, newline-free values, supported logo formats,
    and valid bounded base64 before persistence. Workspace settings must not
    accept local filesystem `logoPath` values; file-backed logo paths are
    provider-default runtime configuration only. Rendering custom branding
    remains gated by the `white_label` entitlement in the reporting layer, so
    storing a brand setting never becomes a free branding bypass.
16. `internal/cloudcp/auth/magiclink.go` shared with `cloud-paid`: control-plane magic-link HMAC handling is both a Pulse Cloud account-access boundary and a security/privacy token-secrecy boundary.
17. `internal/cloudcp/auth/magiclink_store.go` shared with `cloud-paid`: control-plane magic-link persistence is both a Pulse Cloud account-access boundary and a security/privacy storage-hardening boundary.
18. `pkg/extensions/audit_admin.go` shared with `api-contracts`: the enterprise audit endpoint and canonical store configuration seam is both a security persistence trust boundary and a canonical API extension contract.

## Extension Points

The agent-lifecycle-owned `internal/collectorlifecycle/` package and
`cmd/pulse-agent/collector_lifecycle.go` are the security boundary for
bearer-authenticated safe-profile migration calls. They must preserve direct
transport, redirect rejection, normal/custom CA or exact DER-leaf pin trust,
literal-loopback-only plaintext, and single-open bounded credential-file
validation with an explicit root-or-collector-owner matrix. Installer changes
must not replace this boundary with curl `-k`, plaintext to a non-loopback
host, proxy-aware transport, or a bearer supplied in argv.

Catalog edits in `frontend-modern/src/i18n/` that add or promote Patrol-trigger
copy (such as an alert's primary "Have Patrol investigate" action) must stay
non-disclosing: the manual Patrol trigger carries resource identity only —
resource ids plus alert identifier/type — and injects no operator briefing,
command, prompt, or remediation payload into the model beyond the existing
scoped-investigation context, so it adds no new disclosure surface and the
existing resource-policy redaction still governs any model-bound context.

The Alerts > History Assistant label keys (`alerts.assistant.iconLabel`,
`alerts.assistant.iconLabelAt`) render the alert type, resource name and start
time into the operator's own browser as accessible names. They are local UI
copy: they add nothing to the Assistant handoff, the model-bound context or
any request, so resource-policy redaction is unaffected.

Renaming the alerts Schedule page title (`alerts.page.schedule.title`) changes
local presentation copy only; it carries no resource data and changes no
request, handoff or model-bound context.

First-run setup reports the usage-statistics choice truthfully when the server
owns it. An opt-out written after the admin account exists is refused with
409 `env_locked` on a server started with `PULSE_TELEMETRY`; the security step
then reads `/api/system/settings` and says nothing when statistics are already
off, tells the operator to set `PULSE_TELEMETRY=false` and restart
(`setup.security.error.telemetryLockedOn`) when the server keeps them on,
because removing the variable would restore the default (on), and keeps the
generic failure only when it cannot tell. It never claims statistics are off without reading that they are.

`DO_NOT_TRACK` turns outbound usage telemetry off for the whole server when it
holds anything other than empty, `0`, `false`, `no` or `off`. A valid
`PULSE_TELEMETRY` value is the more specific choice and wins either way, and an
unreadable one never cancels the opt-out. While `DO_NOT_TRACK` decides, the
setting is locked, and both the 409 `env_locked` error and the Settings lock
badge name `DO_NOT_TRACK` as the variable to change. Every direct reader of
`PULSE_TELEMETRY` must apply the same rule through
`config.TelemetryDisabledByDoNotTrack`.

No usage telemetry leaves a server whose first-run setup is still pending. Until
sign-in is configured, which is when first-run setup shows the choice,
`pkg/server/telemetry_consent.go` starts no runner, creates no install ID and
sends no startup or failure report; the two-minute startup delay counts from
that moment. A valid `PULSE_TELEMETRY` or `DO_NOT_TRACK` value is already a
choice and does not wait. `TelemetryChoiceOffered` in
`internal/api/telemetry_infrastructure_map.go` owns the rule. It never turns
telemetry on: effective consent still decides, and it is read again before
every send.

Overview, History and Notifications omit their introductory descriptions in every
supported catalog. The translated page names and delivery switch remain.
The delivery warning keeps queue actions restricted to instance administrators
with settings write access. Use that same permission to offer recovery
steps. Viewers retain the counts, cause and retention period, with direction
to an administrator for queue changes. A failed health read hides stale
counts and actions. Recent activity still uses server-filtered diagnostic text and
settings links only when the reader can access the destination. Removing the
static descriptions leaves security terms, token names, identifiers and
privacy disclosures unchanged. History uses the authenticated active alert
read for Retry. Clearing history still requires write access and explicit
confirmation of permanent deletion.

The Alerts overview control for external notification delivery is labelled
**Send notifications** in every state, so an off switch is never described
with a word that reads as "on". Turning it off still pauses only outbound
delivery (email, webhooks, Apprise); detection and the in-product alert view
continue, and the paused banner and toast say so. No payload, destination or
delivery behaviour changes.

The Alerts paused banner describes pending notification delivery as turned off
rather than never turned on, since switching delivery off stores the same
state. Delivery, payloads and destinations are unchanged.

Docker and Podman container CPU normalization may expose numeric raw per-core
CPU percent, normalized capacity percent, and reporting host CPU count in
resource or alert metadata. Those fields are operational usage telemetry only;
they must not be expanded into command lines, environment variables, secret
material, or unbounded container inspection output at the API boundary.

Patrol attention list, summary, and detail routes require `monitoring:read`.
They expose bounded canonical evidence and resource references only; no route
grants action authority, returns credentials, or turns Assistant explanation
into approval. Canonical record IDs are compared as opaque identities even
when their percent-encoded route representation contains `/`.

Scheduled report management under `/api/admin/reports/schedules` is a
settings/reporting control surface, not a new public data export. It must reuse
the existing reporting feature gate and settings read/write scopes, persist
workspace-local schedule metadata only, and never add cross-tenant report
creation, unauthenticated delivery, raw SMTP secret exposure, or bypasses for
the `white_label` branding entitlement.

1. Change privacy disclosures, usage-data vocabulary, or outbound-data guarantees through `docs/PRIVACY.md`, `frontend-modern/public/docs/PRIVACY.md`, `internal/telemetry/telemetry.go`, and `pkg/server/telemetry_pulse_intelligence.go` together.
   Workload-history adoption telemetry may cross the browser boundary only as
   one of four closed milestones: populated preview, cursor scrub, range
   change, or Details-mode selection. The browser must deduplicate each value
   once per session before calling the authenticated local intake. The intake
   rejects unknown fields and values, and persistence retains only bounded
   UTC-day counts. Guest/user identity, route, selected range, cursor/value,
   timing, browser identity, and raw event streams are forbidden at every
   layer; only rolling 30-day aggregate counts enter the existing opt-out
   startup/daily heartbeat.
   Mock/demo fixture mode is a hard suppression boundary for outbound usage
   telemetry: while `internal/mock.IsMockEnabled()` reports true,
   `internal/telemetry` must not send startup or heartbeat pings — the check
   runs per event so runtime mock toggles take effect immediately — because a
   mock-mode snapshot describes the synthetic fixture fleet rather than a real
   installation.
   A Go test binary is the same kind of suppression boundary: while
   `testing.Testing()` reports true, `internal/telemetry` must not post to the
   production receiver on any path, including the synchronous service-health
   failure event `pkg/server.Run` sends from its deferred handler. A test that
   boots the real server runs against a throwaway data directory, so it mints
   a fresh install ID on every run and the receiver counts it as a distinct
   live installation. The guard compares the resolved endpoint against
   `productionPingEndpoint`, so tests that redirect `pingEndpoint` at a local
   server keep asserting on real ping content.
   Pulse Intelligence external-agent/MCP telemetry may expose only content-free
   adapter-origin usage and capability-class counters for context, event
   stream, provisioning, operator state, finding, and action requests. It must
   not expose token identity, route parameters, resource IDs, finding text,
   command text, action output, prompts, responses, or request bodies.
   External-agent activity markers may be recorded for narrow tokens that
   satisfy the called manifest capability's own scope, such as
   `monitoring:read` for context reads, but that does not widen token
   permissions or export token identity. The emitted telemetry remains only the
   coarse activity class.
   External-agent/MCP readiness for the operations loop may likewise be true
   only when a single non-expired API token satisfies every scope required by
   the published Pulse MCP operations-loop capability set; readiness must not
   require the full manifest scope set and must not export token identity,
   token name, token counts, or matched scopes.
   The broad external-agent configured signal may remain true for a narrower
   read-only MCP token, but Patrol autonomy completed/resolved loop telemetry no
   longer uses MCP readiness as a value gate; readiness remains optional
   external-agent setup telemetry and settings handoff context.
   Pulse Intelligence guided operations-loop starter telemetry may expose only
   content-free 30-day request counts for the total starter flow and the
   coarse Assistant, Pulse Patrol, Patrol control, legacy Patrol autonomy
   compatibility, legacy Pro activation
   entry-point, and Pulse MCP source surfaces. It must not expose prompt text,
   prompt arguments, resource
   IDs, finding IDs, session IDs, token identity, checkout/account identity,
   request bodies, model output, remediation command text, or
   infrastructure-specific details.
   Pulse Intelligence Patrol control completed-loop telemetry may expose only a
   content-free boolean derived from the Patrol control starter or legacy Patrol
   autonomy/Pro activation entry-point aliases, Patrol issue evidence,
   contextual Assistant or external-agent collaboration, and either a rejected
   governed decision or an approved governed decision with verified outcome
   proof. Pulse Intelligence Patrol control resolved-loop telemetry remains
   stricter: it may expose only a content-free boolean derived from the same
   evidence plus an approved governed decision and verified outcome proof. Paid
   Patrol control completed/resolved loop cohorts may expose only whether the
   current coarse paid-license posture coexists with those same primary Patrol
   control completed/resolved booleans. Legacy Pro activation completed,
   resolved, and paid cohort fields may remain as mirrors for longitudinal
   commercial analysis, but they must not add exact tier, checkout, account,
   license, token, or customer identity. None of these fields may expose prompt text,
   prompt arguments, checkout/account identity, token details, resource IDs,
   finding IDs, session IDs, request bodies, remediation command text, action
   output, or infrastructure-specific details.
   The shared count-only classifier in
   `internal/telemetry.ClassifyPulseIntelligencePatrolControlProof` is the
   privacy boundary for those Patrol control booleans and the native
   `patrolControlValueState` string. The legacy
   `ClassifyPulseIntelligencePatrolAutonomyProof` and
   `ClassifyPulseIntelligenceProActivationProof` wrappers plus
   `patrolAutonomyValueState` and `proActivationValueProofState` aliases may
   remain for metric/storage continuity, but callers may pass aggregate
   evidence counts only, never external-agent readiness, prompt text, request
   bodies, resource/finding identifiers, token metadata, actors, commands, or
   outputs.
   The agent operations-loop status endpoint may mirror that same starter
   evidence and contextual Assistant/external-agent collaboration evidence only
   as aggregate count fields in its content-safe payload; it must not expose the
   underlying workflow-prompt event records, AI prompt or response content,
   Assistant session IDs, external-agent route parameters, surfaces beyond the
   approved coarse categories, token metadata, prompt names, or request context.
   The same endpoint may expose aggregate active Patrol finding counts and let
   active findings or pending approvals outrank historical completed/resolved
   proof in `nextAction`, but that precedence must remain count-only and must
   not expose finding IDs, resource IDs, commands, prompt text, actors, token
   metadata, or remediation output.
2. Change security policy, hardening guidance, or supported auth boundaries through `SECURITY.md`.
3. Change telemetry/privacy settings state handling through `frontend-modern/src/components/Settings/useSystemSettingsState.ts`.
   A non-admin General panel may read the effective `telemetryEnabled` boolean
   from the authenticated `/api/runtime/display` whitelist after the complete
   admin settings request is refused. That fallback must expose no preview
   payload, install ID, environment override, origin, webhook-network, or login
   configuration, and it must preserve an operator-selected `false` rather than
   reverting to the frontend's enabled default. The same response may carry
   the effective Docker-action display boolean because both values are needed
   to render read-only global state; this does not widen settings write access.
   The projection may likewise carry the effective PVE polling cadence in
   seconds so the read-only Monitoring Cadence card stops misreporting the
   Realtime default (issue #1601); that single integer is presentation state,
   not a channel for any other admin-only polling, discovery, or override
   configuration, and consuming it grants no settings write access.
   Relay runtime access through `internal/api/router.go` must stay behind the
   existing protected route and API-token gates. Testable router seams may
   expose relay status to onboarding validation, but they must not broaden
   Pulse Mobile token scopes, bypass the server-minted credential requirement,
   or expose relay secrets beyond the existing public onboarding diagnostics.
   Route helpers in `internal/api/router.go` that start work on an agent's
   host must keep the canonical action capabilities: finding reinvestigation
   runs host commands and can plan a fix, so `routeAIFindings` wraps it in
   `requireActionCapability` for both `auth.ActionPlan` and
   `auth.ActionExecute`. A route-level token scope is never the only gate for
   such work, because browser and proxy sessions skip scope checks. The
   router installs `actionAuthority` as the action lifecycle's
   `LiveCheckAuthorizer` too, so the agent preflight a plan, refresh, review
   or approval would send needs the action-execute capability; plan-only and
   approve-only grants never make the agent do work.
4. Change security/auth/token transport behavior through the shared `frontend-modern/src/api/security.ts`, `frontend-modern/src/components/Settings/APITokenManager.tsx`, `frontend-modern/src/components/Settings/apiTokenManagerModel.ts`, `frontend-modern/src/components/Settings/useAPITokenManagerState.ts`, `internal/api/security.go`, `internal/api/security_tokens.go`, and `internal/api/system_settings.go` boundary.
   Local username/password verification in `internal/api/auth.go` and
   `internal/api/router.go` must snapshot `AuthUser` and `AuthPass` under
   `config.Mu.RLock()` before comparison. Security/privacy may consume that
   shared auth result, but it must not read mutable credential fields outside
   the shared config lock or hold the lock across password hashing, session
   mutation, SSO provider checks, or response writing.
   Release metadata surfaced through `/api/version` remains outside token,
   auth, and privacy state. Adding or changing `agentUpdateTargetVersion`
   must stay limited to non-secret deployable release identity and must not
   expose agent inventory, scoped update selections, or command authorization
   state.
   CSRF token-store behavior in `internal/api/csrf_store.go` is part of that
   shared browser-auth trust boundary: parallel stale-token mutations may
   receive distinct bounded replacement tokens for one session, but explicit
   session deletion, password-change invalidation, and logout must invalidate
   every retained CSRF hash for that session.
   Sessionless proxy-auth requests have no session to bind a CSRF token to,
   so `isCrossSiteBrowserRequest` in `internal/api/router.go` is their CSRF
   boundary. `Sec-Fetch-Site: same-site` never proves same origin: a sibling
   subdomain or another port on the same host can be same-site. A
   same-site write is admitted only when its `Origin`, or failing that its
   `Referer`, exactly matches the request origin including scheme and port,
   with the scheme taken only from TLS or a trusted proxy; an opaque `null`
   origin or a same-site write without either header is refused.
   `cross-site` stays refused. Same-origin and user-initiated requests,
   requests with no browser origin metadata (non-browser clients), requests
   without `Sec-Fetch-Site` that carry the web client's marker, and same-site
   reads keep their admission. This gate is additional to, never a
   substitute for, the session CSRF token. `proxy_csrf_origin_test.go` covers
   the router matrix, the trusted-forwarded-scheme comparison and the
   unchanged session-token requirement.
   Auth and session changes that involve hosted, SSO, or commercial identity
   must also preserve `docs/release-control/v6/internal/IDENTITY_INVARIANTS.md`:
   email is contact metadata once a stable principal exists, and browser
   sessions must bind to the durable principal rather than a delivery address.
   For SSO, the durable principal is the provider-scoped subject, and mutable
   username/email/display claims may not be written as the session owner. Those
   mutable claims may persist only as display metadata for user-facing chrome.
   Live organization authorization follows the same trust boundary: contact
   email can support display, delivery, or migration, but request access must
   match the authenticated principal against stored `OwnerUserID` or member
   `UserID`.
5. Change security/privacy settings presentation through the shared `frontend-modern/src/components/Settings/APIAccessPanel.tsx`, `frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx`, `frontend-modern/src/components/Settings/SecurityAuthPanel.tsx`, `frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx`, `frontend-modern/src/components/Settings/QuickSecuritySetup.tsx`, `frontend-modern/src/components/Settings/SecurityPostureSummary.tsx`, `frontend-modern/src/components/Settings/SSOProviderTypeIcon.tsx`, `frontend-modern/src/constants/apiScopes.ts`, `frontend-modern/src/utils/apiTokenPresentation.ts`, `frontend-modern/src/utils/securityAuthPresentation.ts`, `frontend-modern/src/utils/securityScorePresentation.ts`, `frontend-modern/src/utils/auditLogPresentation.ts`, `frontend-modern/src/utils/auditWebhookPresentation.ts`, and the localized catalog/policy boundary in `frontend-modern/src/i18n/`. Locale-catalog edits owned by another product surface may share this boundary only if they preserve API token names, token preset ids, privacy disclosures, and non-translatable security terms exactly; changing those security/privacy strings requires the security/privacy owner and tests.
   Pulse Intelligence Provider & Models, Patrol, and Assistant
   settings labels may use the same localized catalog boundary, but those edits
   must stay product-settings copy only and must not change token scope names,
   preset ids, privacy disclosures, or security control terminology. The
   Assistant settings header naming external agent (MCP) connectors across
   locales is such product-settings copy: it describes what the page hosts and
   does not alter the scoped-token model, connector token handling, or any
   security/privacy disclosure. `MCP` stays untranslated as a protocol
   identifier. Self-hosted
   Plans & Billing header and navigation localization may share that same catalog
   boundary when it frames Pro setup as choosing Patrol autonomy; it must not
   alter API Access, authentication, privacy, or token-management terminology in
   the same edit.
   Commercial pricing handoff localization may share the same catalog boundary
   only for redirect/manual-link copy and must preserve `Pulse Account`,
   security/privacy disclosures, token names, API field names, route/query keys,
   and purchase-return state exactly.
   The first-session setup completion Pro activation pointer
   (`setup.completion.proActivation.*`) is likewise product-surface copy in the
   shared catalogs: it must stay a factual statement of build edition and
   license state plus the activation action, must not add upgrade-marketing
   language, and must not alter API token, authentication, privacy-disclosure,
   or non-translatable security terms. `Pulse Pro` stays untranslated as a
   product identifier across locales.
   Alerts-owned localization may distinguish detector state, in-product alert
   visibility, and external notification delivery, but it must preserve all
   security/privacy terminology and destination confidentiality. Pausing
   delivery changes no authorization, tenant boundary, destination secret, or
   active-alert evidence access rule.
   Localized active-alert hydration states may distinguish unconfirmed,
   unavailable, and confirmed-empty alert truth, but they remain presentation
   only. Retry must reuse the authenticated active-alert read boundary and must
   not disclose destination configuration, recipient identity, alert evidence,
   or tenant-private failure detail in customer-facing copy.
   Per-alert snooze and resume remain authenticated `monitoring:write`
   operations. Their canonical lifecycle projection may retain the authenticated
   actor and exact expiry needed for auditability, but must not copy destination
   credentials, recipient details, alert evidence, or other tenant-private
   notification configuration into the resource or incident timeline.
6. Change operator-facing telemetry/adoption reporting through `scripts/telemetry_adoption_report.py` together with the privacy disclosure whenever release-identity interpretation changes.
   Release service-health telemetry must come from a bounded loopback probe of
   the listener Pulse actually bound. It may report only whether the API, UI,
   and referenced frontend assets were served, a fixed failure category, and
   the immediately previous normalized release observation. It must not report
   listener addresses, URLs, asset names, response bodies, errors, hostnames,
   customer identity, or account identity. Adoption reporting must interpret
   those direct current/previous observations as release cohorts rather than
   attributing rolling historical counters to the current release.
   The adoption report excludes mock-fixture-fleet-signature rows (120×N
   Kubernetes pods with 7×N VMware hosts, the `internal/mock` template) from
   adoption reads by default and must disclose the excluded row/install
   counts, because versions that predate client-side mock suppression keep
   pinging the synthetic fleet until upgraded; `--include-mock-fleet` remains
   the audit path.
   The existing `known_install_age_bucket` wire field must be presented as
   time since the first schema-v2 lifecycle observation. For an upgraded
   install it is only a lower bound, never original installation age.
   Deployment-method buckets are best-effort current-runtime evidence.
   `container_other` and `binary_other` are unknown fallbacks for many upgraded
   installs and must not be presented as precise original installation
   provenance.
7. Change data-at-rest encryption-key or control-plane magic-link HMAC key and storage-root hardening semantics through `internal/crypto/crypto.go`, `internal/cloudcp/auth/magiclink.go`, `internal/cloudcp/auth/magiclink_store.go`, and `internal/securityutil/secure_storage_dir.go` together so writable-but-not-owned runtime storage mounts stay supported without weakening file-level secrecy.
   Control-plane portal session lifetime rides on that same service: the auth
   service session TTL is configurable (`CP_SESSION_TTL`, longer
   provider-hosted MSP default) but must stay bounded; non-positive overrides
   are ignored so a misconfigured caller cannot issue never-expiring or
   instantly-expired sessions, and session issuance sites must read the
   service TTL instead of the package constant.
8. Change auth-env password normalization, hosted commercial base URL
   normalization, or shared TLS fingerprint verification defaults through
   `internal/config/config.go`, `internal/config/watcher.go`, and
   `pkg/tlsutil/fingerprint.go` together so startup auth ingestion, live
   auth-env reloads, hosted entitlement refresh origins, and
   pinned-fingerprint TLS clients keep one fail-closed security floor.
9. Change operator-facing Resource Privacy/Data Handling posture through `frontend-modern/src/components/Settings/DataHandlingPanel.tsx` and `frontend-modern/src/components/Settings/dataHandlingPanelModel.ts` together so resource classification, handling-boundary, redaction copy, and the route-backed/hidden-sidebar presentation stay governed as a trust surface. The panel must consume the compact backend-owned policy posture through `frontend-modern/src/hooks/useResourceStats.ts` and `ResourceAPI.getStats()`; it must not hydrate and adapt every unified-resource row merely to display aggregate privacy counts.
10. Change inside-guest runtime collection boundaries through `docs/AGENT_SECURITY.md`, `docs/UNIFIED_AGENT.md`, `cmd/pulse-agent/main.go`, `internal/api/router.go`, and `internal/config/config.go` together. Docker / Podman inventory inside a VM or LXC may come from a guest-local `pulse-agent` module or explicitly reported guest data; LXC Docker inventory may also be collected by a Proxmox host agent only through explicit server opt-in, with optional VMID allowlisting and a minimal summary command set that avoids `docker inspect`, environment, mount, file, command, and process collection. Local Unified Agent Docker / Podman disables must not be reversed by remote profile configuration, and self-test/update preflight that needs the live runtime token must pass it through a short-lived token file rather than argv. A deploy bootstrap token is exchanged before the agent builds any authenticated client, so no module ever holds the enrollment-only credential Pulse revokes on exchange. The `--enable-docker` help line is part of that operator privacy control, so it must remain "Enable Docker / Podman Agent module" instead of exposing internal collection-module wording. The `--enable-commands` help line and installer disclosure must identify Pulse command execution as disabled by default and required for Patrol actions or the explicit Proxmox LXC Docker inventory path, not as implicit guest access.
    APT simulation and disclosure of pending package versions to Pulse and
    observers require separate local consent. In `cmd/pulse-agent/main.go`,
    command authority, enrollment and profile changes cannot grant it.
    The grant defaults to off even on upgrade. Explicit denial wins, and a
    restart applies revocation to future checks and buffered inventory.
    `TestAPTUpdateChecksLocalConsent` and `TestAPTConsentAppliesToPersistedReports`
    cover local configuration and both delivery queues.
    The development collector requires both local APT permission and a
    separate kernel inventory opt-in before querying installed image packages.
    Only the fixed trusted dpkg-query executable can read package status and
    selected manifests. Never disclose raw file lists, run a privileged helper
    or enable an action to collect this evidence. TestKernelInventoryLocalConsent
    and TestKernelInventoryQueueConsent cover grant, denial and replay.
    Helper-backed update recovery is part of the same local executable trust
    boundary. On startup, a pending update handoff must be compared with the
    SHA-256 identity of `/proc/self/exe`: the candidate identity may proceed
    toward accepted-report commit, the rollback identity may only acknowledge
    the helper's idempotent rolled-back state and clear the stale handoff, and
    an unrelated executable identity must leave the handoff intact and fail
    closed without mutation. Helper-backed startup supplies an authoritative
    update-evidence override even when no update took effect or the recovered
    handoff was already cleared. It must not fall back to a stale local update
    marker and manufacture first-report success. Only typed post-replacement
    restart failure can trigger service-manager handover; upstream error text
    does not carry process-exit authority.
    Node-local LXC filesystem capacity is a distinct automatic host telemetry
    boundary, not inside-guest command authority. A PVE Unified Agent may use
    bounded `pct list` plus `pct df` only for guests reported running and may
    report only VMID, exact guest name, mount key, volume label, mount path,
    and capacity/usage values. That path must not use `pct exec`, read guest
    file contents, or collect guest processes, environment, commands, or
    container-runtime inventory.
    Agent file logging is local operational state, not a second telemetry path:
    `cmd/pulse-agent/main.go` must use the canonical owner-only rotating sink,
    retain that sink when remote configuration changes log level, and never
    place runtime tokens or enrollment secrets in the service command or log
    output.
    Custom agent state directories share that same credential boundary: the
    directory is owner-only, token, runtime-token, identity, and connection
    files are mode `0600`, and implicit token lookup is confined to the
    resolved directory instead of falling through to another instance's
    default token. Installer health, lookup, and uninstall HTTP calls must feed
    token headers through private curl configuration rather than exposing the
    token in curl process arguments; generated service definitions and
    `connection.env` may contain only protected token-file paths.
    Disk exclusion is an operator-defined collection boundary:
    `--disk-exclude` accepts device names, device paths, and mount-point
    patterns, combines repeated flags with comma-separated environment values,
    and applies before filesystem-usage, disk-I/O, and SMART collection.
    Excluded inventory must not re-enter through linked Proxmox disk health or
    wear alerts, and the CLI help text must state the supported exclusion
    forms.
    Global resource timeline reads through `/api/resources/timeline` are
    adjacent monitoring-read surfaces, not a privacy bypass. Provider activity
    filters may expose backend-authored task/event metadata, but the endpoint
    must keep normal API auth, resource-policy redaction, and inside-guest
    runtime collection limits intact rather than expanding what collectors are
    allowed to gather.
11. Change Agent context, discovery-readiness, or action-related route wiring
    through `internal/api/router.go` without weakening the existing
    `RequireAuth` and scope checks, resource-policy redaction pass, or
    read-only Agent-context boundary. Router glue may connect providers, but
    it must not become an alternate command path, raw provider-command path,
    config path, environment path, or secret-bearing metadata path.
    The command-authorization bridge wired by `internal/api/router.go` preserves
    that rule: public chat and relay input cannot serialize its org/action
    authorization context, and invalid approvals fail before signing or agent
    dispatch rather than falling through to a route-local trust shortcut.
    The Assistant steer sub-route (`POST /api/ai/sessions/{id}/steer`) added
    to the session dispatch is bound by the same rule: it requires
    `ScopeAIChat`, carries conversation text only, cannot approve or bypass
    a pending approval, cannot change the running turn's control level,
    autonomous mode, or model route, rejects Pulse-owned system sessions,
    and its response discloses only `accepted` plus a coarse reason, never
    run internals, provider state, or transcript content.
    The Patrol action-broker and proposal-catalog factory glue wired here is bound by the
    same rule: it may connect the investigation orchestrator to the tenant-bound
    action lifecycle, but it exposes only typed-proposal capture and gives the
    orchestrator no autonomy control, command execution, or command-shaped
    approval path.
    Operator-state mutation callbacks wired here may trigger alert
    reconciliation across active incidents so descendant-scoped maintenance
    takes effect immediately, but they receive only tenant-bound canonical
    resource identity and the already authorized mutation result. They must not
    expose inventory, operator notes, maintenance reasons, credentials, or
    cross-organization state through router callbacks or synchronization events.
    Automatic action authority is a versioned, one-use admission lease rather
    than a reusable approval. Tenant mode/license/unlock, capability safety and
    approval floor, resource allowlist/window/Never state, plan hashes, and the
    action emergency stop are revalidated under one admission coordinator and
    committed with `executing`. Missing or unreadable policy denies dispatch.
    Human approval remains separate, but `NeverAutoRemediate`, plan drift, and
    emergency stop are universal for every new admission, and human dispatch
    revalidates them under the same admission coordinator rather than before
    it, so an acknowledged lock save is never followed by a new lifecycle
    admission. An already admitted dispatch, including one resumed by restart
    recovery, is not revalidated. Emergency stop after
    `executing` is only best-effort cancellation and must never be described
    as rollback.
    The typed host-update executor wired here is likewise not generic command
    authority. It may dispatch only the closed `install_os_updates` operation,
    bound to the server-observed package inventory fingerprint and canonical
    action approval. Package names, versions, raw APT output, and agent error
    text must not enter model context or action results; reboot remains a
    reported fact rather than an authorized operation.
    The typed storage-cleanup executor is equally closed: only
    `clean_package_cache` may cross the boundary, bound to the server-observed
    fingerprint and canonical approval. The model and API never supply a path,
    command, package selector, or deletion rule. Cache entry names,
    fingerprint, raw APT output, and agent error text remain out of model
    context and terminal action output.
    Proxmox VM/LXC lifecycle observer wiring is also not mutation authority.
    It may resolve only the current tenant's existing monitor and use that
    monitor's configured Proxmox client for bounded status/uptime reads after a
    governed node-agent action. It must not expose provider credentials or raw
    provider responses, cross tenant or guest identity, call a provider
    mutation API, or classify the executing agent's own trust domain as
    independent evidence.
    Router glue may also pass monitor-owned source freshness thresholds into
    unified-resource adapters, but those thresholds are operational cadence
    metadata only. They must not disclose credentials, command output, raw
    provider payloads, tenant-crossing config, or any new resource-policy bypass
    through monitoring-readable API responses.
    The Pro update credential source in router glue hands the activation's
    installation token, instance fingerprint, and license server URL to the
    server updater only. The token travels solely as an Authorization header
    to the activation's normalized license-server base URL; it must never be
    logged, echoed through update payloads, status, or history surfaces, or
    sent to any other host, and the broker's short-lived signed artifact URLs
    are transport only and must not be persisted or exposed.
	    Assistant session rename routing through `PATCH /api/ai/sessions/{id}`
	    stays on that same auth/scope boundary: the route may accept only a
	    user-visible title mutation, must not expose transcript contents,
	    provider-bound model context, tool evidence, approvals, or action state,
	    and must not treat title text as trusted secret-bearing or command-bearing
	    input.
	    Assistant session undo/redo routing through
	    `POST /api/ai/sessions/{id}/undo` and
	    `POST /api/ai/sessions/{id}/redo` stays on that same trust boundary:
	    responses may expose only browser-safe repair metadata such as restored
	    prompt text, removed/restored message counts, and `can_redo`; they must
	    not expose redo-stack internals, provider reasoning, raw tool output,
	    model-only handoff text, approval payload internals, environment data, or
	    command-bearing fix details.
12. Change host registry-credential use for Docker / Podman update detection
    through `cmd/pulse-agent/main.go`,
    `internal/dockeragent/registry_credentials.go`, `docs/UNIFIED_AGENT.md`,
    and `docs/DOCKER.md` together. Update detection may read the host's own
    Docker / Podman credential store (`config.json` auths entries,
    `credsStore`/`credHelpers` credential helpers, and Podman's `auth.json`)
    to authenticate digest checks against private registries, and that read
    is an explicit local operator boundary: resolved credentials are
    presented only to the registry or the token endpoint it names, must
    never be sent to the Pulse server, logged, or embedded in reported check
    errors, and credential helper output must stay out of returned error
    surfaces. Credential helper names must be validated before the agent
    executes `docker-credential-<name> get`, helper execution stays
    time-bounded with capped output, and `--disable-registry-credentials` /
    `PULSE_DISABLE_REGISTRY_CREDENTIALS` must keep detection anonymous-only
    without reading the store or executing helpers. Remote profile
    configuration has no key for this boundary and must not gain one that
    can re-enable credential reads a local operator disabled.

Node connection test telemetry reports two counters over the install-ID
rotation window: `node_test_attempts_30d` and `node_test_failures_30d`. They
count only tests that carried a target and credentials, and they carry counts
alone. Hostnames, addresses, ports, credentials, fingerprints, and error text
must never enter the tally or the outbound ping. The tally is stored as plain
JSON in the config directory precisely because it holds no secret material;
adding any field that identifies a target would invalidate that storage choice
and require the encrypted history path instead. Both fields must stay disclosed
in `docs/PRIVACY.md` and `frontend-modern/public/docs/PRIVACY.md`, which
`TestAllTelemetryFieldsAreDisclosed` enforces.

### Actions section wording (23 December 2026)

The locale catalogs under `frontend-modern/src/i18n/` gain the name, heading and
description of the Actions section in Alerts. The strings are fixed interface
copy. They carry no resource name, command, approver or action output, and no
new value is stored or sent.

### Incident timeline filters

The filter summary uses only translated event types and selection counts.
Never pass a note, command, resource name or event body into its translations.
Changing or resetting the selection filters the loaded events locally.
See `alertOverviewPresentation.test.ts`, `IncidentEventFilters.test.tsx`
and `i18n.test.ts`.

### Alert snooze

The localized explanation of what pauses is fixed text. The alert name
and the local expiry remain separate from that translation. See the
snooze checks in `i18n.test.ts`.

Group acknowledgement uses the same catalog boundary. Only the size of
the group and the two result counts enter the labels, never alert names,
receiver messages or the key used to link the group. See the group
and partial result checks in `i18n.test.ts`.

### Relay settings saves take turns (1 January 2027)

Every writer of the relay settings loads and saves them under one lock, and a
settings save holds another until the client it restarts is running. A revoked
companion token stays revoked and only one relay client remains. Proof:
`TestRevokedCompanionTokenStaysRevokedDuringOtherRelaySaves` and
`TestConcurrentRelaySavesLeaveOneClientToStop`.

### A reloaded monitor keeps push, analysis and license (1 January 2027)

Every reload builds a new monitor. It now gets the mobile push, the AI analysis
of alerts and the license check that the first one got at startup, and request
handlers read the current monitor under its lock. Proof:
`TestReloadedMonitorKeepsPushAnalysisAndLicense` and
`TestMonitorReadersDoNotRaceWithAReload`.

## Forbidden Paths

Removing the helper's private network globally or for an unproved platform in order to reach pmxcfs is forbidden. Partial telemetry does not justify root/sudo fallback, caller-selected commands or paths, token exposure, wider socket families, or a healthy empty inventory after a failed list.

1. Changing telemetry payload semantics without updating the canonical privacy disclosure.
2. Letting security-facing settings copy or privacy guarantees drift between runtime behavior and the governed docs.
3. Treating API token management, auth posture, or telemetry controls as generic settings-shell polish instead of explicit trust-surface behavior.

## Completion Obligations

`scripts/installtests/safe_profile_migration_test.go` renders every shipped helper architecture plus an unknown case for PVE/non-PVE and rejects host/unknown effective network values; `scripts/installtests/secure_runtime_platform_matrix_test.go` binds truthful shipped documentation. These are renderer/admission regressions, not kernel enforcement proof. Any future host-IPC exception requires source-bound actual generated-child IPC success and IPv4/IPv6 creation denials with unsandboxed controls, plus owned active migration/rollback and identity evidence before acceptance.

Split-port agent exposure is complete only when its exact allowlist covers
report/config routes, command WebSocket admission, version/server bootstrap,
and the supported installer/download endpoints while every UI and management
route remains unavailable. Registration binds one execution-scoped token to
one organization, agent ID, and hostname; the server stores only the resulting
non-secret admission, revalidates it before visibility or dispatch, and rejects
multi-organization authority, identity drift, replay after migration, revoked
tokens, and path-normalization variants.

1. Update privacy/security docs and the telemetry runtime together when outbound-data behavior changes.
2. Keep shared API-contract proof routing aligned whenever auth, token, or telemetry settings payloads change.
3. Keep shared frontend settings proof routing aligned whenever security/privacy presentation changes.
4. Keep the checked-in telemetry adoption report aligned with the same release-identity rules used by the runtime telemetry payload.
4a. Keep full-history Pulse Intelligence cohort and funnel aggregation linear
    in the number of input rows. Parse and order each install's timestamps once,
    share that analysis across cohort and funnel projections, and preserve
    exact aggregate counts, rates, exclusions, and privacy boundaries.
5. Update this contract whenever a new canonical security, token, auth, or privacy surface becomes part of the governed trust boundary.
5a. Keep localized privacy and telemetry settings copy covered by catalog
    completeness, fallback, and non-translatable-token tests so translated
    surfaces cannot weaken the governed privacy disclosure or turn machine
    identifiers into localized prose.
6. Keep Security Overview and Resource Privacy/Data Handling loading
   placeholders on the shared `SettingsLoadingSkeleton` primitive. This
   subsystem owns the security/privacy posture semantics; frontend-primitives
   owns skeleton animation, fill tokens, and placeholder shell consistency.
   Posture severity is one rule across the Security Overview: the HTTPS tile
   counts as critical, in its label and in the posture score, only when the
   status response does not classify the request as private (`publicAccess`),
   matching the hardening step. That classification describes the client
   address seen by Pulse, not whether other clients can reach the instance.
   Do not display a private classification without an observed address and
   consistent status flags. Missing observations do not change severity.
6a. Keep API token refresh/loading indicators on the shared `LoadingSpinner`
    primitive. Security/privacy owns the token-management trust copy and
    refresh semantics; frontend-primitives owns spinner shell, tone, and
    accessible status behavior.
6b. Keep API token scope selector pills on the shared `SelectablePillButton`
    primitive. Security/privacy owns scope authority, wildcard behavior, preset
    membership, and custom scope toggles; frontend-primitives owns active and
    inactive pill tone, focus, disabled treatment, and pressed-state wiring.
6c. Keep authentication setup, password-change, and credential-rotation actions
    on the shared `Button` primitive. Security/privacy owns the auth authority,
    setup/rotation semantics, and read-only capability state;
    frontend-primitives owns warning, primary, secondary, focus, disabled, and
    settings-action chrome.
6. Keep the shared storage-directory and secure storage-file hardening helper aligned with the crypto manager plus control-plane magic-link key and store handling whenever runtime data-root ownership assumptions change.
7. Keep auth-env ingestion, hosted commercial base URL validation, and shared
   fingerprint-verifier TLS defaults aligned whenever runtime auth loading,
   hosted entitlement refresh origin handling, or pinned-certificate transport
   behavior changes. Hosted commercial URL overrides must remain absolute
   HTTP(S) URLs, with plain HTTP limited to loopback development origins.
7a. Keep v5 RBAC file import transactional and fail closed, retain source files
    on validation or persistence failure, keep SSO and settings on one
    canonical manager, require the enterprise authorizer to resolve that live
    manager rather than capturing a startup-local store, and prove that moving
    a legacy identity alias cannot union conflicting grants.
8. Keep the Resource Privacy/Data Handling settings surface neutral and non-commercial: it may show resource policy posture, local-only counts, and redaction coverage, but it must not advertise trials, upgrades, paid plans, or monitoring limits, and it must remain route-backed rather than promoted in the normal Settings sidebar while it is informational only.
9. Keep operator-facing Resource Privacy/Data Handling posture aligned with runtime AI/context enforcement: `local-only` resource details must not be sent to external model prompts, and sensitive free-form alert, tool-result, investigation, handoff context, and any retained legacy managed-model compatibility text must use the shared resource-policy redaction helper before leaving the local trust boundary. Assistant handoffs may surface canonical policy handling guidance and current resource-state summaries for product-originated resources, but that guidance and state are model-only context and must not become disclosure authority. Product-originated Assistant handoff text must also be policy-cleaned before prompt injection, including operator briefings and finding/action context, so raw governed resource identity cannot leak through local-model briefing prose while non-local transport still receives the final provider-bound sanitizer. All provider-bound AI requests to non-local models must use the shared resource-policy sanitizer immediately before transport so later agentic turns cannot bypass the advertised handling posture.
   Native Pulse Assistant provider seams and native tool-adapter names in the
   shared AI/API route wiring are part of that same trust boundary. `MCP`
   remains an external protocol, manifest, and wire-schema term; the in-app
   Assistant `ToolAdapter` family must stay governed by the same sanitizer,
   approval, auth, and action-audit checks as the rest of AI/runtime. Security
   and privacy code must not treat MCP-named native seams as a separate trust
   boundary, and must not bypass provider-bound redaction or approval controls
   because a tool call is replayed through Assistant route wiring.
10. Keep the canonical and frontend-served privacy disclosures aligned with
    the actual AI transport boundary: self-managed installs must describe local
    providers as staying on the operator network, non-local providers as direct
    provider-bound requests from the Pulse instance, and managed-model
    quickstart/trial transport as absent from normal self-hosted v6 GA docs.
    Both disclosures must state that governed resource details use
    resource-policy redaction before non-local model transport.
11. Keep durable identity and email-contact semantics aligned with the
    canonical identity invariant record. Hosted and commercial auth paths must
    use stable Pulse user/account/tenant IDs where they exist; SSO subject
    migration must be explicit and compatible rather than silently substituting
    email or display claims as durable principals.
12. Keep inside-guest runtime visibility explicit: Pulse may show Docker /
    Podman workloads from a VM or LXC when a guest-local agent or another
    explicit guest reporting path supplies that inventory. Pulse may
    additionally show LXC Docker workloads from a Proxmox host agent only when
    the server has explicitly enabled LXC Docker inventory collection; that
    path must remain read-only, VMID-allowlistable, and limited to Docker
    host/container summary fields plus aggregate stats, with no
    `docker inspect`, environment, mount, file, command, or process collection.
    Its trusted `pct exec` commands go only to the agent proven to run on the
    guest's node on its connection, so a same-named node elsewhere can neither
    run them nor have its guest's answer attributed here (#2681).

13. A rejected legacy RBAC import must not destroy the store. The import is
    transactional and leaves the legacy files in place, so a failure leaves the
    database un-migrated rather than half-migrated, which denies access rather
    than granting it. Failing manager construction instead takes the whole org's
    RBAC surface offline including `ResetAdminRole`, the operator's only way
    back, on a conflict an ordinary v5 upgrade can produce. The store therefore
    stays live and records the failure on `SQLiteManager.MigrationError`.
    Management routes still fail closed with `rbac_store_unavailable` through
    the handler manager accessors; recovery reaches the provider directly and is
    deliberately exempt. Regression coverage:
    `TestAdminRecoverySurvivesFailedLegacyRBACMigration` in
    `internal/api/contract_test.go`,
    `TestRBACHandlersReportLegacyMigrationFailure` in
    `internal/api/rbac_handlers_test.go`, and the rejection cases in
    `pkg/auth/sqlite_manager_test.go`.

The audit (`pkg/audit/sqlite_logger.go`) and RBAC (`pkg/auth/sqlite_manager.go`)
stores take their SQLite page cache from `pdb.PageCachePragma` in
`pkg/db/pagecache.go`, 2000 KiB per connection, not a private `cache_size`.
The modernc driver holds that cache outside the Go heap at about twice its size, where neither the garbage collector nor `GOMEMLIMIT` reaches it (#1803).
The former 64 MB audit cache held about 120 MB of resident memory once the audit
database grew past it. `TestSQLiteLoggerUsesSharedPageCacheBound` and
`TestSQLiteManagerUsesSharedPageCacheBound` pin the effective value, and
`TestNoStoreSetsItsOwnPageCache` rejects any other `cache_size` in production code.

`pkg/auth` role stores report why a role change was refused through
`ErrRoleNotFound`, `ErrBuiltInRole` and `ErrRoleInheritsSelf` in
`pkg/auth/rbac.go`, in both the file and SQLite managers, so a caller can
separate an invalid request from a storage failure. Creating a role never
replaces the permissions of a role that users already hold. Permission
evaluation and stored roles are unchanged.

14. Security posture presentation must never be computed from a payload the
    caller was not authorized to read. `/api/security/status` truncates its
    response by authority and declares which tier it returned through
    `detailLevel`. `frontend-modern/src/utils/securityScorePresentation.ts`
    treats an `authenticated` payload as carrying no posture at all and a
    `public` payload as authoritative for `hasAuthentication` only; only a
    `privileged` payload supports the full assessment. Absent posture fields
    must not be read as disabled controls.
15. Historical credential containment remains release governance, not a prose
    security sign-off. Keep the rc-ready release gate fail-closed until every
    redacted Pulse and Pulse Pro subject has typed provider/control-plane
    closure plus replacement-deployment or verified-retirement evidence at the
    required tier. Keep optional history rewriting separate and nonblocking
    after containment.
16. Keep startup-stall diagnostics inside the local process boundary. A stalled
    startup may write the last completed startup phase and a full goroutine
    stack to the local process log so a bound-but-not-serving listener is
    diagnosable in the field. Goroutine stacks are local log output only: they
    must never enter the outbound telemetry payload, a service-health event, or
    any provider-bound request, and the diagnostic must not expose request
    bodies, credentials, or governed resource detail beyond what the local
    operator already holds. Regression coverage:
    `TestStartupWatchdogLogsPhaseAndStack` in `pkg/server/service_health_test.go`.

## Current State

### Setup keys (27 December 2026)

`setup:assist` is the one scope of a setup key, an API token that lets a person's
own AI assistant set Pulse up. `validateSetupKeyRequest` refuses it beside another
scope, without `expiresIn`, or for longer than 24 hours, and a token can't be
edited to gain or lose it. `SECURITY.md` lists the scope with those limits and the
version it starts in. The scope satisfies no scope check by itself.
`internal/api/setup_key.go` lists every route the key may use:
`admitSetupKeyRequest` refuses the rest, and `setupKeyRecordForRequest` lends the
request's copy of the record the scopes a listed route needs. A route belongs on
the list only if it can't change or remove something already connected, return a
saved secret, or hand out authority that works without the key. That is why
`/api/setup-script-url` is not on it. `AISetupPanel.tsx` says what the key can do
before one is made and offers **Cancel key** while one is active.

### A chosen name claims no saved roles (26 December 2026)

Roles saved before stable SSO principals move only to a verified, or not reported
as unverified, OIDC address, or to a SAML NameID or email. A username or display
name does not claim them. `warnUnclaimedLegacyRoles` logs what was left in place.
`lockoutRefusals` keeps refused sign-ins from filling the log and audit database.
Proof: `TestSSOOIDCCallbackUsernameDoesNotClaimLegacyRoles` and
`TestLockoutRefusalsAreRecordedOncePerAddressAndLockout`.

### Authority that outlives or exceeds its caller (26 December 2026)

`ensureLastingRoleAuthority` keeps an expiring token from granting a role, because
the role would stay. Linking resources decides whose operator limits apply, so
`internal/api/router_routes_monitoring.go` asks a signed-in user for organization
administration. `TestRBACEndpointsRequireFullAccessScope` and
`TestResourceMutationsRequireAdminSession` cover both.

`PULSE_ENABLE_APT_UPDATE_CHECKS` permits looking at package updates and never installs them. Installing also needs `--enable-commands` on that machine and a person's confirmation or a schedule they set. The agent's help text states both, and neither permission turns on the other.

Feature eligibility is independent of local APT consent and installation authority. A client version reply, environment variable or disk version label cannot enable backend collection. A packaged agent must carry a matching release stamp. Kernel inventory remains separately restricted to consenting development collectors.

- Unattended Pulse Pro consent and host veto boundary (2026-11-30): `internal/config/config.go` and `internal/api/system_settings.go` enforce `PULSE_DISABLE_AUTO_UPDATE` as a host-level veto that cannot be bypassed through the UI or API (HTTP 409 `env_locked`), require explicit `autoUpdateProConsent` so dormant Pro configs never self-activate on upgrade, re-verify consent and credentials right before binary mutation inside `PreApplyCheck`, and persist Pro updater state with `0600` permissions via atomic temp-file sync and rename.

### Reloads keep a login that the watched `.env` did not supply (26 December 2026)

`internal/config/config.go` notes before it loads any `.env` whether the process
environment already held the local login. `internal/config/watcher.go` treats a
login missing from the watched `.env` as removed only when that file supplied it
and the environment did not. With `PULSE_AUTH_CONFIG_DIR`, a watched `.env` that
once held a login still counts as its source, even if another `.env` supplied the
running one. A login in the file still takes over, and a first-run reset stays
reset.
`watcher_deployment_login_test.go` covers each case.

### Docker update step codes add no new data to the agent boundary

A typed Docker update that stops before changing the container now reports
which step stopped it with a bounded machine code, and the pulse-agent bridge
reports a missing Docker module as the existing `agent_capability_unavailable`
refusal. The codes are fixed shapes validated by `IsActionRefusalReasonCode`;
registry and daemon error text stays in the bounded result error the server
already receives, and telemetry exports only the existing category counts.

### Token revocation preserves its saved inventory position

Closing the existing revoke confirmation does not make its trigger a durable
return target: the asynchronous successful DELETE removes that credential.
After a current, settled response, keyboard focus returns to the same saved
credential on an explicit refusal, the next surviving creation-sorted credential
on success, or the preceding one when the last row is removed. Only a confirmed
empty inventory uses New token; this does not choose scopes or issue credentials.
The return targets only the visible table/card within the originating panel.

An unknown outcome retains its explicit read-only inventory-check notice.
Completion must not override that notice, a deliberate focus move while waiting,
a newer principal/organization, withdrawn management or an unmounted panel.
The existing single-request, selected-ID, CSRF, authorization and no-replay
contracts are unchanged. Normal-suite `APITokenManager.test.tsx` and
`APITokenSelections.transport.test.tsx` exercise empty/next/previous/retained
focus, delayed failures and withdrawal through the consuming component.


`internal/api/router.go` wires a read of a Proxmox node's task log for one
guest into Patrol, resolved through the organization's own monitor on every
call, so one organization never reads through another's connection. The read
returns each task's type, status, times and the Proxmox user who ran it.
Patrol uses the type and times to tell a guest somebody stopped from one that
went down by itself. The user is kept in memory with the stop and written to
one debug log line. It is never put into a finding, the scan's seed, a tool
result or a proposal reason, because each of those can reach a model
provider (`TestProxmoxUserNeverReachesModelFacingText`). The read needs no
new permission: it uses the token Pulse already holds, and without
`Sys.Audit` on the node Pulse says it cannot tell and does not guess.

### The commands path installs package updates (23 December 2026)

A collector whose machine allows both commands and APT checks may run the action
runner's fixed package update commands in the runner's containment. It accepts
arbitrary root commands already, so the closed catalog adds no authority there. A
monitoring-only collector and an agent without the local APT permission refuse.
The server reads what the live session reported
(`HostPackageUpdateSupportForOrganization` in `internal/agentexec/server.go`) and
the agent checks again. To reverse this, remove the package case from
`validateCollectorTypedActionInvocation`.

A Patrol update schedule (`internal/api/patrol_updates.go`) is a standing approval
for one capability on one resource in one window. Writing it needs `ai:execute` and
the capabilities to approve and execute actions. It issues a one-minute policy lease
with authority `standing_instruction` at the moment of execution, after checking
the license, emergency stop, operator lock and window again. It never widens the
Patrol mode.

### The commands path carries one typed guest action

A collector installed with command execution may now start a stopped Proxmox
VM or container after an admin approves. Nothing is enabled by default, the
installer is unchanged and no credential gains a scope. The node opts in by
the same install choice as before, and that node already accepts a root shell
from Pulse under the command policy.

The boundary that holds: stop, shutdown and reboot stay with the action
runner and are refused on a collector session by the server gate, by the
executor and by the agent. A monitoring-only collector holds no command
session and is refused. A start goes only to an agent Pulse has evidence
runs on the guest's own node: the only agent tied to it, on the guest's own
Proxmox connection, carrying a name no other monitored node carries, with an
address on one of its own interfaces that Proxmox lists for that node alone.
A link made on a matching name does not count, nor the address Pulse dials,
nor the agent's configured report address. This is evidence and not proof.
The residual is a machine Pulse does not monitor as a node that carries the
node's name and holds one of its addresses.
The start runs in the runner's containment with a durable
receipt, and only Pulse's own Proxmox API read confirms it, so a collector
that answers "started" without starting is not believed.

On plain HTTP the command channel is neither encrypted nor signed, and the
collector credential crosses it in clear text. That was already true and a
start adds nothing to it. `docs/AGENT_SECURITY.md` says so where it describes
the legacy/full-trust profile.

Valid-user organization withdrawal is authorization denial, not expired login:
protected synchronous results use403/access_denied and monitoring sockets4403.
Credential withdrawal still uses401/1008, evaluated first. Handler-private bytes
and headers remain withheld, and denied partial results cannot reopen after
regrant. Browser clients preserve saved authority/selection and do not retarget
established403 reads; History also pins a saved selection against invalid-org
recovery. Only unbound bootstrap summary GET/HEAD probes may discard a stale
saved default selection and retry `default_org_access_denied` through the
authorized server landing, before activating a workspace or its socket. They
never discard authentication or retry a generic pending-result `access_denied`.
The API contract owns this transport detail and its native HTTP/WS and consumer
regressions; no new permission, public surface or independent-work cancellation
is introduced. Regrant recovery uses the existing reload or organization switch.


The Router agent artifact cache contains validated executable package/release/target and digest metadata tied to file identity, size, modification time and filesystem change time. Platforms without a reliable change clock revalidate each download. It caches no authentication or tenant decisions and serves the descriptor validated for that request. Runtime activation additionally checks the bounded embedded release identity after checksum and required signature verification.

### Requested change history retains its disclosure authority

`GET /api/agent/changes` retains the admitted token identity, principal,
selected organisation and `monitoring:read` scope until each response write.
A projection admitted with command-reading authority must also retain
`ai:execute`; these are cumulative requirements, not scope alternatives.
Before any result is committed, withdrawal produces generic `401`, not history,
handler-specific headers or successful empty JSON. After an admitted prefix,
withdrawal only stops later bytes. An already-admitted write may be in flight.

The existing synchronous response guards retain session-instance withdrawal
checks and non-executable JSON/plain-text transport without buffering payloads,
replacing the request context, cancelling independent work or retrying reads.
A fresh monitoring-only read remains valid and command-redacted; adding command
scope during an old read does not unredact that read. Unrelated scope changes,
explicit required scopes replacing wildcard, and unchanged session/proxy reads
remain valid. Stored history, retention, event kinds, collection, the capability
manifest and all other routes are unchanged. The history-success activity
observer remains outside the disclosure guard so a refused response is not
counted as a successful history read.

Registered `agent_recent_changes_authority_test.go` suspends the normal inventory
lookup on the full authenticated HTTP route, with real history store reads,
independent controls, both token headers, token/scope/organisation/principal
withdrawal, actual persisted logout, session replacement/expiry and intact
canonical evidence. This external-agent endpoint has no frontend API consumer;
no rendered fields or first-party journeys change.


### Synchronous audit recovery reads have an actual row ceiling

The canonical audit exporter and summary reader request at most 10,001 matching
events and refuse more than 10,000 before signature verification or encoding.
No count/read race or caller pagination can turn overflow into a partial success.
The fallback HTTP routes return `400 export_too_large` without an attachment or
event payload, directing the operator to narrow the incident selection. Complete
accepted exports, original signature verdicts, tenant logger selection and the
existing role/admin-session/licence/audit:read gates remain unchanged. The ceiling
does not establish a byte-size limit, query deadline or installed recovery.
`pkg/audit/export_bounds_test.go`, `pkg/audit/export_test.go` and
`internal/api/audit_handlers_test.go` cover the producer and consuming HTTP seam;
the API contract owns the exact rejection and selection semantics.

### Tenant agent install tokens are org-bound instance credentials

Agent install tokens minted for a tenant organization, from its Settings or
from the control plane, are instance-inventory records bound by `OrgID` to
exactly that organization. A tenant monitor sees only records bound solely
to its organization: tokens bound to another organization, multi-org tokens
and default-org or instance-wide tokens stay invisible to it, and the
org-bound authority rules (no instance administration) apply unchanged.
Deleting the token from the organization's token list, or removing the agent
that uses it, stops it at once; there is no second copy in the
organization's config for a header-selected request to fall back to. Proof:
`TestSecurityTokensDeleteRevokesTenantAgentInstallToken` in
`internal/api/security_tokens_lifecycle_test.go`.

### Telemetry `discovery_enabled` now reports network discovery only (2026-10-11)

With AI Discovery removed, the telemetry snapshot's `discovery_enabled` flag
comes from network subnet discovery alone; AI settings can no longer set it
(`applyAIConfigTelemetrySnapshot`, pinned by
`pkg/server/telemetry_pulse_intelligence_test.go`). `docs/PRIVACY.md` and its
shipped mirror describe the field that way. No field was added or removed, so
the telemetry schema version is unchanged; readers must treat the change as a
definitional break at the release that carries it.

### Native disk History stays inside authenticated reads

Store-backed single/all-metric disk History supplementation occurs only after
the existing monitoring-read, tenant binding, resource selection and licensed
window checks. Native reads use the current tenant's monitored provider, not
a caller-selected host or credential. Failed store queries stay errors; a
revoked or wrong-scope token cannot initiate native reads. The connected
TrueNAS History route tests assert those refusals and unchanged native read
counts before and after revocation. No write or cross-tenant fallback is added.


This repair preserves the existing isolation boundary and introduces no host-IPC grant. Successful partial filesystem rows retain explicit completeness and degraded health; sanitized status exposes no raw provider errors. Native PVE recovery remains unproved. No old v6/v7 receipt is reinterpreted and no v8 qualification layer is introduced.

### Container diagnostics keeps copied material credential-free (1 October 2026)

Container migration-token issuance returns its secret separately on the
existing authenticated route, with a no-store response. Copied install source,
download URLs and the diagnostic systemd reference must never contain that
secret, a raw token process argument or a secret-bearing environment directive.
The installer receives a bounded private file only after complete download and
preflight, from silent root/sudo terminal input; failure and handled signals
clean the handoff. The service reference points to the canonical default
Linux private state file and does not replace installer-owned profile policy.
URL percent specifiers are literal in the systemd environment, and structural
control characters are rejected before minting. Monitoring scopes, tenant
resolution, persistence rollback and HTTPS verification remain unchanged.
`TestSecurityContainerDiagnosticsRejectsUnitInjectionBeforeTokenIssuance` and
`TestSecurityContainerDiagnosticsServiceReferenceUsesPrivateState` exercise
that boundary, including real systemd grammar validation without installation.

### Node TLS verification preference is operator-owned

A PVE connection's `VerifySSL` value is security-relevant, so the stored
operator choice must not be changed by automatic reconciliation. The persisted
`VerifySSLExplicit` field records that a caller supplied `verifySSL` through the
node add or update API, distinguishing a deliberate opt-out from the zero
value. Automatic PVE consolidation (`ConsolidatePVEInstances`) and canonical
auto-registration never override an explicit choice; the historical promotion
is retained only when neither side recorded one, and a merged certificate
fingerprint still pins the peer. A record written before the field existed
loads as non-explicit and is unchanged until the operator saves a choice.
`TestPVEInstanceVerifySSLExplicitRoundTrips` in
`internal/config/config_load_test.go` pins the persisted default and round-trip.

### Manual update availability feedback

The settings state owner has a dedicated proof route to
`useSystemSettingsState.test.ts`, which exercises its telemetry and update
feedback behavior rather than substituting an unrelated telemetry test.

The system settings owner reads runtime identity from the shared update store,
rather than retaining a stale snapshot if another check is already pending.
Manual check failure reports an error and cannot emit a latest-version success
notification. This read-only feedback does not broaden update installation or
settings-write permissions.

### Alert-quality telemetry remains aggregate and comparison-safe

Telemetry schema v14 exports only counts and closed buckets. It exports no
resource or destination identity, hostname, alert or rule content, lifecycle
timestamp, actor, reason, error text, or clickstream. Public and frontend-served
privacy disclosures enumerate the fields and explain the deliberately excluded
resolution, maintenance-suppression, and detected-flapping classifications.

The adoption report treats a version's first heartbeat as baseline-only and
uses only consecutive same-version changes for rolling counters. Optional
release comparisons require schema v14 in both cohorts, then match observations
by the latest known-install-age bucket and version heartbeat-count bucket.
Unmatched exposure is reported rather than pooled, and the specific 6.4.0
versus 6.3.2 comparison is rejected as schema-incompatible instead of presenting
legacy alert volume as alert quality.

### Development VPN update authority

The unified agent bridge delegates read-only membership checks separately
from mutation. Require a development receiver, a development agent and an
explicit admin review for the full, ordered VPN group. Recheck ownership,
image identity, configuration and attachment on the daemon. No arbitrary
create configuration, environment values or credentials cross this boundary.
Retain only public review facts, identifiers and configuration hashes in
local recovery records. Do not replay interrupted changes.

### VPN readiness uses an administrator-selected TLS peer

Only the Linux development build can probe a tunnel. The host administrator
chooses the destination in a bounded regular file owned by root, with no
symlinks or group or world write access. No remote action, container label
or environment setting selects the target. The peer sees the connection
and TLS server name. The probe sends no HTTP request or credentials.

Pin the provider's network namespace, reject the host namespace and check
each supplied client PID against it before and after probing. Enter on a
dedicated OS thread that exits locked. Never switch the process leader,
which must keep the original host namespace for subsequent comparisons.
Bind a fresh IPv4 socket to the
active point-to-point `tun0` interface, with no proxy or DNS lookup. Require
a verified TLS handshake within three seconds. This proves a working path
to that peer at that instant. It does not verify a public exit address,
other routes, DNS privacy or continuous isolation after startup.

### Docker group observation stays on the connected daemon

The unified agent passes an immutable provider ID to its active Docker
module. Inspection reconstructs membership locally. It does not accept
a command, read a caller-selected file, run the health probe or start
containers. Health output and create configuration stay local. A missing
module or unsupported observer cannot confirm recovery.

### Docker update preflight remains read-only across the unified-agent bridge

The `pulse-agent` late-bound Docker updater delegates the typed, read-only
container-update preflight through the same required capability as execution.
The preflight checks runtime identity, container identity, and expected image
digest without mutating the workload; adding it to the bridge restores the
existing approval boundary and grants no new command, inventory, environment,
mount, file, process, or guest-inspection authority. An unavailable Docker /
Podman module continues to fail closed.

### Historical credential containment is prerelease-blocking

The `historical-credential-containment` release gate now owns the cross-repo
containment boundary for the stable redacted Pulse identities and the redacted
Pulse Pro credential roles. Its `owner-action` state blocks `rc_ready`, and the
status audit refuses to make a raw `passed` state effective until both typed
record sets cover every declared subject with production-observed evidence.
The opening sanitized inventory is recorded in
`docs/release-control/v6/internal/records/historical-credential-containment-open-2026-08-08.md`.
History rewrite remains an optional post-containment operation and cannot
satisfy the gate.

### Custom metric source authority is local-only and fail-closed

`pulse-agent` may load site-defined probes only from the absolute path
named by `--custom-sensors-file` or `PULSE_CUSTOM_SENSORS_FILE`. Server
profiles, remote configuration, AI tooling, and command transport cannot author
the executable, REST URL, or arguments. The strict versioned YAML schema accepts
exactly one absolute executable or HTTP(S) URL per metric. Executables use no
shell or arguments; POSIX ownership, permissions, and symlink checks protect the
config, executable, and immediate parent directory, and the executable is
revalidated before each run. REST URLs reject embedded credentials and
fragments, retain standard TLS validation, do not follow redirects, and expose
neither the configured URL nor transport errors that could contain query
credentials in reports. Count, concurrency, timeout, output, response, label,
and error sizes are bounded. Probe stderr is discarded so credentials or query
detail cannot enter reports or alerts; tests in
`internal/hostagent/custom_sensors_test.go` pin unsafe-config rejection and the
stderr, REST-shape, freshness, and response-size boundaries.

### System settings mutation surface no longer accepts dead schedule inputs

The governed system-settings write path in `internal/api/system_settings.go`
and the runtime config in `internal/config/config.go` dropped the
`autoUpdateCheckInterval` / `autoUpdateTime` fields, which were stored but
never consumed by any runtime. Dead accepted-but-unread input is surface the
security review has to reason about for no benefit, so the fields, their
validation, and their persistence were removed together. Legacy keys in a
POSTed settings body are ignored rather than rejected, and a `system.json`
written before the removal still loads cleanly with the legacy keys ignored
(`TestLoad_IgnoresLegacyAutoUpdateScheduleFields` in
`internal/config/config_load_test.go`,
`TestSystemSettingsUpdate_LegacyAutoUpdateFieldsIgnored` in
`internal/api/system_settings_telemetry_test.go`).

### Settings save resets only SSH retry timing, never SSH trust state

The governed system-settings write path in `internal/api/system_settings.go`
now clears the temperature SSH failure backoff on every live tenant monitor
after a successful save (#1638). The reset touches retry *timing* state only —
in-memory per-host backoff windows and the knownhosts keyscan backoff — and
never SSH trust state: it does not remove pinned host keys, does not relax
known-hosts verification, and discloses nothing in the response. It runs
behind the same authenticated write access as the rest of the settings
mutation surface and adds no new accepted input — no request field enables,
disables, or targets it, so there is no new attacker-controllable surface
beyond the already-governed ability to save settings. The worst an authorized
save can do is advance an SSH retry that the poll cycle would have run anyway
once the window expired.
`TestIssue1638SettingsSaveResetsSSHFailureBackoff` in
`internal/api/system_settings_telemetry_test.go` pins the trigger.

### Canonical mutation-plane dependency

Raw command, file-write, arbitrary pod-exec, and legacy remediation authority
are retired before handler or transport execution. Extension aliases cannot
shadow retired names, and transport delivery must name committed lifecycle
authority rather than accepting model-supplied command or rollback text.
Container image updates re-entered the plane as a closed typed operation:
the `docker_container_update` payload carries only an immutable container id,
runtime, and the plan-observed image digest (never a pull reference or
command text), the unified agent binds it through the same durable
operation-receipt admission as the other typed operations, and the process
bridge in `cmd/pulse-agent/main.go` late-binds the Docker module so a missing
module refuses before any mutation.
The steps an agent reports during an update are untrusted display text. The
server cuts them to 256 printable characters, ties them to the request it sent
to that session, and returns them only through the action detail read, under
that read's existing authorization and organization.

Unified Agent Pulse transports share one fail-closed TLS policy across host,
Docker/Podman, Kubernetes, remote configuration, commands, and self-update.
Custom CA bundles and SHA-256 leaf-certificate pins are runtime trust inputs,
not monitoring data, and malformed pins must fail during client construction
instead of silently degrading to system roots or blanket skip-verification.
Plaintext transport to a non-local-looking control plane is never implicit:
it requires the operator's explicit `--allow-plaintext-http` consent recorded
once at agent startup, is logged as a warning naming the cleartext token
exposure, and cannot be enabled by the server, by remote configuration, or by
generated install commands.
Installer persistence may carry the non-secret pin into service arguments, but
must not copy API tokens or certificate material into reports or diagnostics.

The browser-auth boundary now owns one request-derived cookie policy for every
session, CSRF, organization, SAML, magic-link, and cloud-handoff cookie. Secure
requests use Secure cookies and host-prefixed session names; explicitly
supported non-TLS self-hosted requests retain the bounded compatibility path
without allowing individual handlers to choose weaker attributes. Audit
Session cookies pass through a dedicated writer that forces `HttpOnly`; CSRF
and organization cookies use a separately named client-readable writer because
the frontend must read them. The request-derived `Secure` decision remains the
explicit compatibility boundary for supported non-TLS self-hosted deployments,
not a handler-local exception.
Audit backends persist events through `Logger.Record`; realtime projections omit raw
actor/IP identity and redact free-form details, keeping queryable audit storage
distinct from process logs. Certificate discovery and availability probing use
the single `tlsutil.PeerCertificateCaptureTLSConfig` TOFU boundary, while
fingerprint-pinned clients continue to require exact leaf-certificate identity;
the capture helper's `Unverified` name makes the pre-trust boundary explicit to
callers and static analysis.

The multi-tenant authorization boundary now also owns default-org token
scoping. An org-bound API token is a client-scoped credential: it must be
denied implicit access to the default org so a token that leaks from a client
site cannot read the provider's own estate, while authenticated users and
legacy unbound tokens keep default-org access for compatibility. The webhook
SSRF allowlist is the related instance-wide security setting: it must
propagate to every tenant org's notification manager (update, reload, and
tenant-monitor creation), because an allowlist that only the default org
observes silently denies legitimate per-client private webhook targets and
invites per-org security drift.

Webhook SSRF classification is an address-reachability decision, not a
byte-pattern decision. The `net.IP` predicates (`IsLoopback`, `IsPrivate`,
`IsLinkLocalUnicast`, `IsMulticast`, `IsUnspecified`) read only the literal
address handed to them, so an IPv6 transition address carries an internal IPv4
destination past every one of them: `64:ff9b::a9fe:a9fe` reaches
169.254.169.254 while reporting itself as ordinary global unicast. Both SSRF
layers -- the webhook URL validator (`pkg/audit/webhook.go`) and the restricted
outbound transport (`pkg/securityutil/outbound_http.go`) -- must therefore
unwrap NAT64 (RFC 6052 well-known and RFC 8215 local-use prefixes), 6to4,
Teredo, ISATAP, IPv4-compatible, and IPv4-translated encodings through the
single shared `securityutil.EmbeddedIPv4Candidates` helper and apply the same
policy to every embedded destination they find. Unwrapping is a shared helper
rather than a per-layer predicate because a bypass that defeats one layer
defeats the other identically, so the two layers must never drift on which
encodings they recognize. The embedded destination inherits the caller's
policy, not a stricter one: a NAT64 address wrapping a permitted public target
stays permitted, and `AllowPrivateIPs`/`AllowLoopback` relax the embedded check
exactly as they relax the outer one.

This subsystem now gives `L14` an explicit governed home for privacy guidance
and telemetry disclosures instead of leaving those trust surfaces as lane-level
evidence with no subsystem ownership.
The per-rule patrol alert-trigger policy is operator-authored input validated at
the API boundary before it reaches persisted AI config: the settings handler
(`internal/api/ai_handlers.go`) rejects any minimum-severity value other than
`warning` or `critical` and canonicalizes the alert-type allowlist (lowercase,
trim, drop blanks, de-duplicate) so untrusted request bodies cannot widen the
alert-driven investigation surface beyond the validated shape.
The alert bridge now consults that validated policy before it counts an
`alert_fired` trigger (`alertBridgePatrolWiring.acceptsFiringAlert` in
`internal/api/ai_alert_bridge_trigger.go`). A repeat firing of one alert can
wake Patrol again, at most 3 times an hour and 6 times a day per alert
identifier, so the policy still decides which alerts reach the model and the
cap bounds how often. No authentication, authorization or data-exposure
surface changes.
That same governed home now also owns the single customer-facing "usage data"
vocabulary for outbound usage telemetry. Local commercial activation and
license-recovery runtime records must stay out of ordinary Settings, support
diagnostics, outbound telemetry disclosure copy, and public configuration
reference tables.
Customer-facing telemetry disclosures and telemetry-enabled log copy must
describe the governed AI counters as coarse Patrol, Assistant, and
external-agent usage counters, not as Pulse Intelligence loop-adoption,
activation-loop, operations-loop, or value-proof internals.
That same operator-reporting boundary now also owns reusable latest-install
adoption baselines. `scripts/telemetry_adoption_report.py` must emit
windowed 24h, 72h, and 7d latest-install snapshots that split published
versions from unpublished or development builds, so RC adoption reads stop
depending on ad hoc SQL or one-off local helper scripts.
Target-release activity reads must not attribute a rolling counter already
present on an install's first heartbeat after upgrade to the target release.
The first target-version heartbeat in the selected source window is a
non-attributable baseline; activity
requires consecutive heartbeats from the same pseudonymous install on the same
version and is reported as the observed counter increase across those pairs. A
version departure breaks the comparison chain, so returning to the target
version starts with another non-attributable observation. Counter decreases
remain separate because a rolling window or local reset can reduce a value. If
the latest later heartbeat reports a different version, the report must
classify that departure as a semantic-version rollback, a forward transition,
or unclassified development/version drift and must expose aggregate
destination-version counts without install identifiers. Activity from an
install whose latest later heartbeat departed the target must remain separate
from activity on installs still reporting the target version, so a rolled-back
install cannot supply positive evidence for the currently running cohort.
Pulse Intelligence derived governed-operation booleans must treat content-free MCP /
external-agent capability-class counters as external-agent collaboration
activity, not only the legacy `pulse_intelligence_external_agent_used_30d`
boolean. The `pulse_intelligence_mcp_adapter_used_30d` bit is an adapter-origin
marker for the `pulse-mcp` surface, while the aggregate external-agent
recent-use bit still represents direct HTTP and MCP adapter use together. The
runtime telemetry snapshot, checked-in adoption report, and commercial value
report must agree on that interpretation so class-only MCP usage and
adapter-specific MCP usage still contribute to governed-operation activity,
completed/resolved compatibility metrics, retention, and signal-to-paid proof
without adding prompts,
request bodies, command output, resource IDs, finding IDs, token identity, or
route parameters. Source-specific Pulse Intelligence loop booleans for native
Assistant, external-agent, and `pulse-mcp` adapter operations-loop,
approved-execution, approved-action-success, and resolved-loop stages are
allowed only as content-free 30-day adoption evidence over those same
privacy-safe counters; they must not introduce separate prompt, request,
approval, resource, finding, action-output, or token-identifying payloads.
The checked-in Pulse Intelligence adoption report must expose machine-readable
rate fields beside the privacy-safe counts for cohort and operations-funnel
outcomes: retention, latest-paid posture, observed free-to-paid conversion, and
signal-to-paid conversion. Text output may format those rates for humans, but
JSON consumers must not need to parse prose or recompute denominators to tell
whether Patrol, Assistant, MCP, and governed action usage drives activation,
retention, and paid conversion.
That same report must treat Patrol control as the primary paid value cohort and
operations-funnel stage. Legacy Pro activation telemetry may contribute to
Patrol-control cohorts as a compatibility source and may remain visible as a
legacy entry-point count, but report keys and funnel stages must not present
Pro activation as the first-class product loop.
That same storage hardening boundary now also owns secure regular-file
handling for secret-bearing local trust material and the control-plane
magic-link storage root. `internal/crypto/crypto.go`,
`internal/cloudcp/auth/magiclink.go`, and
`internal/cloudcp/auth/magiclink_store.go` must route encryption keys,
magic-link HMAC keys, and the magic-link SQLite store path through the shared
secure storage helpers so symlink, oversize, and non-regular file paths fail
closed instead of slipping past directory-only hardening.
Kubernetes Secret inventory is part of that same secret-handling boundary.
Agent collectors and unified-resource projections may expose Secret metadata,
type, labels, and data key names for platform inventory, but they must not read,
store, serialize, search, or display Secret data values. Secret inventory
policy metadata must remain `restricted` and `local-only` because names and key
names can still reveal deployment intent.

Security-facing settings remain intentionally shared with `frontend-primitives`
because shell framing and presentation consistency still belong there, but the
meaning of those surfaces now lives here so auth posture, token controls, and
privacy toggles stop borrowing their governance only from adjacent lanes.
That settings presentation boundary also owns trust-sensitive vocabulary around
operator access. `frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx`
and `frontend-modern/src/components/Settings/apiTokenManagerModel.ts` must use
monitoring/workspace wording for tours and read-only token presets instead of
reviving Dashboard-specific labels after the Dashboard route has been retired.
The Resource Privacy/Data Handling settings surface extends that trust boundary
to resource policy posture. It may expose the canonical sensitivity,
handling-boundary, and redaction counts that Pulse already applies to
resources, but it must stay informational, route-backed, hidden from the
normal Settings sidebar, and non-commercial so free/self-hosted operators are
not shown paywall, trial, upgrade, monitoring-limit prompts, or an empty
read-only destination inside a privacy surface.
That posture is now enforced at the AI provider boundary too: non-local model
requests must be sanitized from the same resource-policy metadata that powers
the Data Handling surface. Assistant finding handoffs may hydrate policy
guidance for the handed-over resources from that same metadata, but it remains
read-only model context and cannot authorize raw identifier disclosure. Hosted
quickstart traffic is retired from the Pulse runtime, so privacy governance must
not describe a live public hosted-model proxy for normal self-hosted v6 installs.
That shared settings boundary now also has an explicit split of responsibilities:
`frontend-modern/src/components/Settings/useSystemSettingsState.ts` remains the
canonical owner for customer-visible telemetry and auth/privacy runtime state,
while maintainer commercial analytics controls stay out of customer settings
payloads and frontend settings state entirely.
The update panel reads the current offer only for a self-hosted session
with access to system settings. A plan belongs to that check. Show an
open confirmation only while the session can still see the plan it
reviewed. A new offer needs a new confirmation. The server still
checks update permissions and readiness when the request arrives.
`frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx` stays a
customer-facing presentation boundary for outbound telemetry controls and
`frontend-modern/src/components/Settings/useSettingsSystemPanels.tsx` may only
assemble customer-visible props for the shared settings shell. Privacy or telemetry
behavior must not drift into `frontend-modern/src/components/Settings/Settings.tsx`
or the registry hook just because the shell wiring changed.
Telemetry preview, copy, and install-ID rotation controls keep their
security/privacy behavior in that surface, but their button chrome must compose
the frontend-primitives `Button` family instead of carrying privacy-local
compact action shells.
That shell split now also applies to tab-save coordination: the dedicated
`frontend-modern/src/components/Settings/settingsTabSaveBehavior.ts` owner may
decide which settings tabs participate in shell-level save prompts, but it must
remain pure shell metadata. Telemetry and auth/privacy state transitions stay
canonically owned by `frontend-modern/src/components/Settings/useSystemSettingsState.ts`,
and maintainer analytics state must not be carried by
`frontend-modern/src/stores/systemSettings.ts`, settings navigation metadata, or
other frontend-primitives owners.
Retired local-upgrade-metrics compatibility must not become customer-side or
runtime commercial analytics emission: browser product surfaces must not POST
pricing, checkout, paywall, funnel, or onboarding signals to
`/api/upgrade-metrics/events`; the normal product API must not register
`/api/upgrade-metrics/*` or `/api/admin/upgrade-metrics-funnel`; product startup
must not open or migrate `upgrade_metrics.db`; and customer frontend source must
not keep `upgradeMetrics`, `conversionEvents`, or infrastructure onboarding
metrics wrappers as compatibility imports.

The security transport surfaces remain intentionally shared with
`api-contracts`: token, auth, and telemetry settings payloads are still API
contracts, but they now also count as first-class security/privacy runtime
behavior that `L14` must govern directly.
That same shared auth and forwarded-header trust surface must reject wildcard
proxy trust ranges in `PULSE_TRUSTED_PROXY_CIDRS` at startup, and runtime
client-IP derivation must fail closed instead of trusting forwarded headers if
an invalid wildcard proxy trust range is configured.
That shared settings/auth boundary now also inherits the runtime-versus-
commercial licensing split. Security/privacy settings may consume runtime
capability truth where feature availability matters, but billing identity,
trial posture, and upgrade routing stay on the dedicated commercial boundary,
and public-demo suppression must resolve from the shared `presentationPolicy`
contract instead of security-surface entitlement reads or local demo flags.
Security/privacy feature gates that are suppressed by
`presentationPolicy.hideUpgrade` must also use neutral unavailable-capability
copy: privacy and audit surfaces must not leave `(Pro)`, trial, plan-tier, or
upgrade wording visible after their commercial actions are hidden.
Security audit surfaces must also distinguish runtime mismatch from billing
failure. If `runtime-capabilities` blocks `audit_logging` with
`paid_runtime_required`, Audit Log and Audit Webhooks may explain that the
active Pro license needs the private Pulse Pro runtime, but they must not
expose license keys, billing identity, or plan-upgrade copy as part of that
security/privacy feature gate. The gate copy in `auditLogPresentation.ts` and
`auditWebhookPresentation.ts` says the license is active, that the install is
on the community runtime, and to switch the install to Pulse Pro; its action
opens the Plan tab and never the download page, so the operator is not asked
to enter an activation key on another site to reach a security surface.
The Audit Webhooks panel also states its scope before any gate or endpoint
list: these webhooks carry security events only, and alert delivery lives in
alert notifications (`getAuditWebhookNotificationsSignpost`), so an operator
looking for Discord or Slack alerts is not left configuring an audit sink.
Audit-log storage availability is also a security/privacy trust boundary.
The `pkg/audit/` runtime package owns persistent audit-store classification:
transient SQLite busy/locked conditions must be retried and surfaced as
structured `audit_store_busy`, while missing, corrupt, readonly, or
uninitialized audit stores must surface as `audit_store_unavailable`. The
Audit Log settings surface may translate those stable API codes into recovery
copy, but it must not show raw internal server errors or collapse audit-store
state into a generic frontend failure.
The persistent audit reader must also tolerate legacy timestamp encodings that
were previously written into `audit_events.timestamp`, including Unix seconds,
SQLite datetime values, and Go wall-clock strings carrying a monotonic
`m=+...` suffix, so valid historical audit rows cannot make `/api/audit`
return `query_failed`.
The runtime now has one canonical persistent audit owner across Community and
Pro. Enterprise startup may provide directory, signing-key, and explicit
retention settings through `ResolveAuditStoreConfig`, but it must not open a
second database, create a competing signing key, replace the canonical list or
verify handlers, or make storage behavior depend on install history. Store
startup must transactionally normalize legacy `DATETIME`, textual, and mixed
timestamp rows into the schema-v2 integer contract before serving reads. A
malformed legacy row must roll the migration back and surface a sanitized
`audit_store_unavailable` diagnostic rather than deleting, skipping, or
silently returning an empty history.
Canonical reads use stable `(timestamp DESC, id DESC)` ordering, and a paged
read must derive rows plus total from one SQLite snapshot. Async wrapping must
retain persistent-reader and signature-verification capabilities. Retention
`0` is an explicit keep-forever setting, persisted retention is restored at
startup, the configured cleanup cadence is preserved across the enterprise
configuration seam, and cleanup must tolerate concurrent writers without
exposing partial results. Existing core and Pro signing keys remain valid
through upgrade. Every new global and tenant SQLite row must carry a
self-identifying `v2:` HMAC-SHA256 signature over the domain-separated,
length-prefixed persisted tuple (ID, Unix-second timestamp, event type, user,
IP, path, success, and details). Arbitrary string bytes, including pipes,
empty values, Unicode, and newlines, must retain injective field boundaries.
Verification dispatches by the signature envelope: unknown or malformed
versions fail closed, and a v2 signature is never retried against a historical
representation. Unprefixed 64-hex signatures remain explicitly identifiable
as legacy and may verify against the three previously accepted encodings for
read/export compatibility, but that result proves only the historical MAC and
must not be represented as providing v2 boundary integrity. Startup and reads
must not rewrite or re-sign those historical rows.
That shared token-management boundary now also includes
`frontend-modern/src/utils/apiTokenPresentation.ts`, so API-token load,
generate, and revoke errors stay on one governed customer-facing wording path
instead of drifting back into hook-local notification strings.
That same API-token presentation helper also owns API token management-location
copy for Settings surfaces. Token reveal and rotation guidance must point
operators to `Settings → API Access` and must not revive legacy
`Security → API tokens` wording.
That same token-management boundary must also treat top-level TrueNAS
appliances as canonical agent-scope resources through the shared agent-facet
helper. Security surfaces may consume compatibility-normalized
`platformType: 'truenas'` resources, but they must not reintroduce a separate
`resource.type === 'truenas'` trust path when calculating token usage,
revocation targets, or operator-facing token ownership.
The API Access tab now hosts an Agent Integrations section
(`frontend-modern/src/components/Settings/AgentIntegrationsPanel.tsx`)
alongside the existing API Token Manager. The section reads
`/api/agent/capabilities` at mount and renders the declared
agent surface (capabilities grouped by category, stable error
codes, scopes) plus an MCP config snippet generated from the
deployment's own origin so an operator wiring Claude Desktop or
Claude Code sees the right base URL automatically. The section
does NOT introduce a new token-mint flow or auth path: tokens
still flow through the API Token Manager, and the snippet
documents the manifest-derived scopes the agent surface requires.
Pulse Intelligence owns the agent-surface disclosure so the operator sees MCP as
an access path over governed Patrol actions, while API Access owns the scoped
credential minted for that access path. Normal API Access visits keep the token
manager first; `/settings/security/api?tokenPreset=pulse-intelligence-agent#api-token-create`
may open token creation for the external-agent preset, but
`/settings/security/api#external-agent-setup` and legacy
`/settings/security/api#pulse-mcp-setup` links must redirect to the canonical
Pulse Intelligence Assistant setup route instead of placing Agent Integrations
inside the API Access trust surface.

Audit webhook delivery (`pkg/audit/webhook.go`) isolates destinations from each
other. Every configured URL has its own bounded queue and its own workers, so a
receiver that hangs or fails through its retries can neither delay nor drop the
security events meant for a receiver that works. One dispatcher owns those
queues: it opens one when a URL first has an event, closes it once the URL has
left the configuration, and closes them all at shutdown, where the existing
drain limit still applies. An event still queued for a removed URL is discarded,
not sent. A full queue drops only that destination's event, and logs it with the
URL redacted. Delivery stays best effort with no replay.
`TestWebhookDeliveryHangingReceiverDoesNotHoldBackOthers` in
`pkg/audit/webhook_delivery_test.go` pins this.

A hostname is not command authority (#2681). The command server admits a session
by token, tenant and agent ID, and two machines with one hostname each hold their
own. One agent ID from two hostnames stays refused. A token holder who claims a
hostname gains no route its real owner holds: a route holding only a name refuses
the tie, a route that knows its machine asks by identity, and an agent ID never
reads as a name. A name nothing else contests still routes to its one holder, as it
did when the first token to connect held the name and locked the real machine out.

That same token-management boundary also reserves token-owner identity for the
server-authenticated principal. Token-minting helpers must derive
`owner_user_id` from the authenticated session or caller token and reject any
extension metadata that attempts to overwrite that field. This applies beyond
the visible API-token manager: agent install command tokens, deploy bootstrap
tokens, enrollment runtime tokens, container runtime migration tokens, and
first-run/regenerated admin tokens must use the same shared server-side owner
setter rather than carrying owner identity in caller-controlled metadata.
Container-runtime migration tokens must also follow the requested module
boundary. The default host-plus-Docker migration may grant only the bounded
Agent report, configuration-read, Agent-manage, and Docker-report scopes; an
explicit `enableHost:false` workload-only migration must retain only the
Docker-report scope. Neither path may gain command-execution or Kubernetes
report authority implicitly.
That same command-token trust boundary also owns first-use binding for
Proxmox install-command tokens. `internal/api/agent_exec_token_binding.go` may
persist `bound_agent_id`, `bound_hostname`, and `bound_at` only for
Pulse-minted PVE/PBS install-command tokens when the command agent first
registers. Generic unbound `agent:exec` tokens, or tokens already bound to a
different agent, must fail closed so command execution cannot cross hosts
through reusable bearer credentials. Within that boundary the immutable
machine-derived agent ID is the binding identity: a version-2 binding whose
agent ID does not match fails closed even when the hostname matches, while a
token whose agent ID matches exactly may re-bind a drifted `bound_hostname`
in place, because a hostname is an operator-renamable label, not a second
credential. Hostname comparison follows the system-wide short-name vs
fully-qualified equivalence rule rather than ad-hoc case folding. The
accept/reject decision is single-sourced (`evaluateAgentExecBinding`) and the
agent config gate must consume the same decision, so no surface can advertise
command execution that channel admission would refuse.
That binding boundary also covers install tokens that auto-registered a Proxmox
source before their agent ever reached the command channel. The registration
bootstrap writes `bound_hostname` with no `bound_agent_id` and no binding
version (#1644), which is the record shape the legacy pre-v6.1.1 migration
branch exists to repair. Such a token is a clean first use instead: an
equivalent hostname binds the fresh machine-derived agent ID and the current
binding version through the first-use path, an unrelated hostname still fails
closed, and the registration-bound hostname is never overwritten by an
equivalent spelling the agent reports, because the install grant compares
against it.
Deploy-enrolled runtime tokens follow the same immutable-identity rule.
`POST /api/agents/agent/enroll` binds the runtime token to the enrolled node's
hostname and the current binding version only, marks its identity as coming
from the agent (`deploy_identity_binding=agent`), and returns no agent
identity, so the agent's first command registration backfills its own
machine-derived ID. Enrollment used to bind and return an invented
`agent-<hostname>`, which the agent abandons once Pulse acknowledges its
reports. A token still carrying that placeholder, its `deploy_job_id`, and no
identity marker may move exactly once to the registering agent's ID on exactly
the same hostname (case-insensitive, never the short-name equivalence),
whatever its binding version, and the move persists
`deploy_identity_binding=repaired` in the same save. Any other identity or
hostname presented to such a token is refused outright rather than handed to
the legacy hostname migration, which would rebind without the marker. A marked
token never moves again, even after a hostname rebind recreates the
`agent-<hostname>` shape, and a non-deploy token of that shape, a different or
merely equivalent hostname, or a deploy token bound to a real ID fails closed;
the agent config gate consumes the same decision.
`TestEvaluateRepairsDeployPlaceholderBindingOnce` and
`TestEvaluateCurrentDeployTokenBackfillsTheAgentIdentity` in
`internal/api/agentbinding/policy_test.go`, and
`TestDeployPlaceholderTokenMovesToTheRegisteringAgentOnce`,
`TestVersionlessDeployPlaceholderCannotBeMovedTwice`, and
`TestCurrentDeployTokenNeverMovesOnceBound` in
`internal/api/security_regression_test.go` pin that boundary.
Authenticated reports also name the agent on a token bound only to its
hostname, so a token without `agent:exec`, or whose agent never connects the
command channel, still carries the identity the safe-profile authority
reduction matches. After `/api/agents/agent/report` applies a report,
`recordReportedAgentIdentity` in `internal/api/agent_exec_token_binding.go`
writes the server-resolved host ID as `bound_agent_id`, with `bound_at` and the
current binding version, only when the token has a `bound_hostname` and no
`bound_agent_id`, the report presented exactly the ID Pulse resolved for it
(in the same run, the ID the agent's command registration presents), and
`agentbinding.EvaluateReportedIdentity` finds that the shared `Evaluate`
decision would first-bind, legacy-migrate, or backfill that ID for the
reported hostname. The token must also run command sessions in the request's
organization, be bound to at most one organization, and carry a collector,
legacy full-trust, or no runtime role, and the host must be one the monitor
resolved and holds under that token, so mock mode's discarded, unresolved
acknowledgements never qualify. The path never changes scopes, runtime role,
command policy, or `bound_hostname`, and never moves a recorded ID or repairs
a deploy placeholder. The binding version makes the recorded ID immutable to
every later registration, and a recorded identity grants no execution
authority: command admission still requires `agent:exec` and the same ID.
As with a command registration, the first identity recorded is final: an
agent later restarted under a different configured `--agent-id`, or replaying
a report buffered by an earlier run, meets a token already bound to its first
reported identity and is refused under the new one. When the presented and
resolved IDs differ (a configured agent ID, a continuity fork), nothing is
recorded and the command channel's first registration decides as before;
reconciling that disagreement belongs to command-channel identity
convergence. A token bound to no hostname is left to command-channel first
use. The write runs against the live record under the token lock command
admission holds, and a failed save restores the previous metadata.
`TestEvaluateReportedIdentityRecordsOnlyWhatCommandRegistrationWouldBind` in
`internal/api/agentbinding/policy_test.go`, and the `TestReportedIdentity*`
tests and `TestReportHandlerOffersOnlyQualifyingLiveReportsToTheRecorder` in
`internal/api/security_regression_test.go`, pin that boundary.
Command-channel identity converges by naming, never by moving a binding.
`commandIdentityForToken` in `internal/api/agent_ingest.go` returns the
server-resolved host ID, which `/api/agents/agent/report` acknowledges as
`commandAgentId` for a host the monitor resolved and holds under the reporting
token, judged for the hostname the report presents. It names that ID only for
a credential command admission would take on its legacy path (`agent:exec`, at
most one organization, no runner, collector, or unsupported runtime role), and
only when the shared `evaluateAgentExecBinding` decision admits it: the token
already holds it, or a registration presenting it would take the first bind,
backfill, legacy migration, hostname rebind, or one-time deploy repair it would
get anyway. The name grants nothing that registration would not, and it
discloses no ID the acknowledgement's `agentId` does not already carry. A token
whose binding would refuse the resolved ID gets no name and keeps its binding.
Identity resolution can map a report onto another host's continuity record by
machine ID without a token check, so a stale-ID report and a forged one are
indistinguishable, and an established binding therefore moves only through the
moves registration could already make (legacy migration, hostname rebind, and
the one-time deploy placeholder repair, each still decided at admission), never
from report contents alone. Mock mode's
unresolved acknowledgements name nothing. The agent config gate consumes the
same predicate, so it never enables commands for an identity the channel would
refuse. `TestReportAckNeverMovesAnEstablishedCommandBinding`,
`TestReportAckNamesTheResolvedIdentityForAHostnameBoundDeployToken`,
`TestReportAckLandsTheDeployPlaceholderRepairOnTheResolvedIdentity`,
`TestReportAckNamesTheRecordedIdentityToALaterReconfiguredAgent`, and
`TestReportAckNamesNoCommandIdentityInMockMode` in
`internal/api/security_regression_test.go` pin that boundary.
Pulse-minted install tokens now carry a server-authored command-policy intent
in addition to first-use binding metadata. That intent grants no independent
authority: first-report convergence requires the same shared binding decision
as command-channel admission, and enabled intent is projected only while the
live token still has `agent:exec`. A generic API token cannot opt itself into
this path by holding `agent:exec`, and the applied-agent marker makes the
installer choice one-shot so it cannot override a later administrator disable.
This is the security side of #1728's stale-policy repair: reinstall intent may
replace policy retained from an earlier installation exactly once, without
turning reusable bearer credentials into command credentials.
Telemetry/privacy disclosures now also route through the shipped frontend docs
boundary: `frontend-modern/src/utils/docsLinks.ts` is the canonical frontend
owner for privacy-document URLs, while `frontend-modern/public/docs/PRIVACY.md`
is the version-matched asset served by the running build. Privacy disclosures
must not drift back to GitHub `main` links that can describe a different
revision than the installed runtime.
Relay privacy copy belongs to that same synchronized disclosure boundary: both
the canonical and frontend-served privacy docs must describe Relay outbound use
as secure remote web access, Pulse Mobile pairing for handoff, and push
notifications rather than generic mobile-app monitoring.
That same disclosure boundary now also fixes the telemetry payload floor:
commercial and auth-adjacent telemetry may report only coarse posture signals
such as whether a paid license is active or whether any API tokens exist.
Exact license tiers and exact API-token counts are not part of the canonical
outbound usage telemetry contract and may not be reintroduced without updating this
trust boundary and the governed privacy disclosure together.
That same rule also applies at the license-server ingest and storage boundary:
server-side telemetry rows may preserve the canonical normalized version
identity plus those same coarse booleans, but they must not retain legacy
exact commercial tier or exact API-token count fields as first-class analytics
dimensions just because older clients once sent them.
That same outbound usage telemetry floor now also permits only privacy-safe
aggregate self-hosted adoption counters: counts of monitored platforms,
workloads, storage resources, physical disks, Ceph clusters, network shares,
TrueNAS and VMware resource categories, availability targets, and active
alerts. Those counts may describe scale and feature adoption, but they must not
include hostnames, resource IDs, infrastructure identifiers, credentials,
prompts, chat messages, command text, action output, token values, or personal
information.
Multi-location availability evidence stays inside the same privacy floor.
Saved configuration and authenticated operator surfaces may use source-owned
location IDs and agent display names to distinguish selected paths, but
categorical history, evidence envelopes, telemetry, incidents, logs, and
Patrol context must not retain or export customer network names, addresses,
agent identity, or location labels. Durable categorical history remains keyed
only by the logical target and its aggregate conclusion; location identity is
not a new telemetry, history, or customer-identity dimension.
Infrastructure incident synthesis remains inside that same boundary. Its alert
correlation envelope may retain only canonical alert/resource IDs, typed
failure class and inference, severity, observation time, and existing evidence
IDs. It must not copy probe addresses, observation-location names, response or
request bodies, headers, credentials, raw provider metadata, or unbounded error
text into alerts, event logs, frontend catalogs, telemetry, or Patrol context.
Localized synthesis labels are product copy only and must not change API token
names, privacy disclosures, authentication terminology, or non-translatable
security identifiers.
That same outbound usage telemetry floor now also permits content-free update
funnel counters derived from local update history inside the same rotating
30-day telemetry window: update attempts, successful updates, failed or
rolled-back updates, and the latest coarse failure category. The category may
identify only the governed class (`download`, `signature`, `checksum`,
`disk_space`, `extract`, `backup`, `apply`, `restart`, `rolled_back`,
`cancelled`, `interrupted`, or `unknown`). It must not export raw updater error text,
download URLs, command output, log lines, paths, hostnames, release asset URLs,
checksums, signatures, or operator-entered values.
The class comes from the stage the updater names at the head of its recorded
error (`internal/telemetry/update_failure_category.go`), never from words found
in the wrapped cause. Paths, release URLs and the candidate binary's own output
must not be able to choose the bucket. Kernel out-of-space or out-of-quota
errors and the updater's own free-space refusals report `disk_space` at any
stage. An entry settled as `interrupted` because Pulse stopped before the
attempt finished reports `interrupted`, whatever words its message holds. A
stage with no governed class of its own (pre-install validation, or a staging
directory failure that is not about disk) reports `unknown` rather than
borrowing a wrong class. The word heuristic remains only for failures that record no known stage.
Schema v13 adds a direct local service-health observation so a process-level
telemetry heartbeat is not mistaken for proof that the installed UI and API
are being served. The runtime probes the address bound by its TCP listener
(loopback for wildcard binds) and reports only observed/healthy booleans, one fixed failure class (`listener`,
`startup`, `runtime`, `api_connectivity`, `timeout`, `api_status`, `ui_status`,
`frontend_assets`, or `unknown`), a fixed observation cohort, and the
immediately previous normalized release's observed/healthy booleans. No probe
target, listener address, URL, IP address, asset path, response content, raw
error, account, customer, or infrastructure identity may enter the payload or
persisted receiver row. The previous-release fields are direct adjacent-release
observations, not 30-day update counters, and are the only valid basis for a
before/after release-health cohort in the adoption report.
The service-health self-check must preserve the explicit bound TCP address and
port. It inspects the IPv6-only option of a bound IPv6 wildcard socket: only a
proven dual-stack listener tries IPv4 then IPv6 loopback. IPv6-only or
uninspectable IPv6 wildcards remain IPv6-only, while IPv4-only and nil-IP
wildcards remain IPv4-only. Another socket on the same port is not evidence of
this listener's health. No external address discovery,
proxy, redirect, or remote frontend asset fetch is permitted. One bounded
settling retry may follow a failed observation in the telemetry background
runner: at most two five-second attempts, separated by one second. Each attempt
shares its deadline across API/UI/assets and reserves time for an alternate
loopback family. Once an API responds, status/body/UI/asset failures cannot be
masked by switching families. Deadline and network timeout failures use only
the fixed `timeout` bucket; other failure classes remain visible. Tests must
cover unavailable IPv6 with working IPv4, IPv6-only serving, a stalled family,
startup recovery, final timeouts, explicit addresses, HTTPS, redirect refusal,
bounded bodies/assets, closed-category serialization and background execution.
`service_health_socket_test.go` also pins real HTTP/HTTPS wildcard socket modes,
both healthy/unhealthy same-port isolation directions, and unavailable socket
inspection. Socket-mode inspection does not add a telemetry field or export
its result, target or error. Telemetry preference saves invoke the live toggle
only for persisted explicit boolean transitions; unchanged/null/omitted values
do not restart the sender. A `startup` event also follows re-enabling telemetry
or resetting its ID, so its count alone does not establish process restarts or
a release regression. Existing payload confidentiality remains unchanged.
That same outbound usage telemetry floor now also permits only content-free Pulse
Patrol control and governed Pulse Intelligence operations adoption flags and
counters inside the same rotating 30-day telemetry window:
configured/active/completed/resolved governed-operation and approved-execution
adoption booleans, primary Patrol-control completed/resolved and paid-cohort
adoption booleans, legacy Pro activation mirrors where needed for cohort continuity,
source-specific native
Assistant, external-agent, and `pulse-mcp` adapter operations-loop,
approved-execution, approved-action-success, and resolved-loop adoption
booleans, governed-operation workflow starter request counts for the canonical
`pulse_operations_loop` prompt split by total, native Assistant, first-party
Patrol, primary Patrol-control, legacy Pro entry-point, and Pulse MCP surfaces, Assistant AI call
counts, Assistant governed-context AI call counts, Assistant governed-tool call counts, Patrol AI call counts, Patrol run/
new-finding/investigation/resolved-finding/autofix counts, external-agent/MCP
readiness and recent-use booleans including the adapter-origin `pulse-mcp`
recent-use boolean, action-plan counts, approval-request counts,
rejected-action-decision counts, approved-action-decision counts,
approved-action-attempt counts, approved-action-success counts, and the
source-specific Patrol-origin subset of plan, approval request, rejected or
approved decision, approved attempt, and approved success counts. Those fields may measure whether Patrol,
Assistant, external agents, approvals, and governed actions form an adopted
governed operation, whether an operator entered the guided Patrol-control
starter, which source carried the stage, whether the Patrol control journey
reached a terminal approve/reject decision or the stricter
approved-and-verified resolved outcome, whether that path reached approved
action-execution depth, and
whether approved governed actions completed successfully, were rejected before
execution, or coincided with content-free Patrol resolution,
but they must not include tool names, tool inputs, tool outputs, prompts,
responses, chat messages, command text, action output, approval actors,
approval reasons, token values, token counts, resource IDs, finding IDs, or
other local identifiers.
Governed-operation workflow starter telemetry is entry-point evidence only: a
successful starter render may make the coarse active-loop boolean true, but it
must not by itself count as contextual collaboration, approved execution,
verification, resolved finding evidence, or a completed governed operation.
Completed governed-operation telemetry is approve/reject evidence, not a pending
request shortcut: `pulse_intelligence_complete_operations_loop_30d` and the
source-specific operations-loop booleans may be true only when the same
content-free telemetry window contains Patrol issue evidence, contextual
Assistant/MCP/external-agent collaboration, and either a rejected action
decision, an approved action decision, or approved execution evidence. Generic
Patrol runs, Patrol AI calls, action plans, and approval requests may contribute
to activity or governed-action reach, but they must not complete the loop
without issue-backed Patrol evidence and a real decision/outcome signal.
The public privacy disclosure table is the operator-facing inventory for that
same payload. `docs/PRIVACY.md` and
`frontend-modern/public/docs/PRIVACY.md` must name every
`update_*` and `pulse_intelligence_*` field exported by
`internal/telemetry.Ping` using update-funnel, Patrol control, and
governed-operation vocabulary, including source-specific Assistant,
direct external-agent, and `pulse-mcp` governed-operation booleans, workflow
starter counts including primary Patrol control and legacy Pro entry-point counts,
Patrol-control completed/resolved booleans, paid Patrol-control cohort booleans,
legacy Pro activation mirrors, rejected decisions, and
approved-action outcome counts, so runtime telemetry can never grow a Patrol
control or legacy activation signal that is invisible to operators inspecting
outbound usage data.
External-agent/MCP recent-use is derived from content-free authenticated
agent-surface capability activity by a manifest-capable API token, not from
broad API token last-use metadata. The activity class may identify only the
coarse manifest category being used, never resource IDs, finding IDs, node IDs,
request bodies, outputs, token identity, or prompt/chat content.
The `pulse-mcp` adapter may additionally mark requests with a content-free
surface-origin header so telemetry can distinguish adapter use from direct
HTTP agent use without recording the client identity, prompt, request payload,
route parameters, or local resource identifiers.
External-agent/MCP readiness is derived from a non-expired API token that
covers every scope required by the published Pulse MCP operations-loop
capability set. This keeps OpenCode, Claude Code, Claude Desktop, `pulse-mcp`,
and direct HTTP agent setups measurable only when they can run the same
governed loop, without treating generic `ai:chat` tokens as external-agent
readiness and without requiring the operator to grant every manifest scope.
The operations-loop status endpoint may expose only the resulting boolean; it
must not expose token identity, token names, token counts, token last-use
metadata, or the specific matching scopes.
The Pulse Pro license-server telemetry ingest may persist those same
content-free Pulse Intelligence fields only alongside the canonical coarse
`paid_license` posture and received timestamp, so
`scripts/telemetry_adoption_report.py` can summarize Patrol-control and governed-operation adoption,
7-day retention windows, latest paid/free posture, source-window
entry-to-retention cohorts, paid Patrol-control completed/resolved
cohorts, and observed free-to-paid conversion counts without linking telemetry
to customer accounts or storing exact commercial tiers. The report may also
derive or persist a completed governed-operation signal from those same content-free
fields, but completion may only mean observed Patrol
issue evidence plus Assistant governed-context or MCP collaboration activity
plus approved/rejected governed-action decision evidence inside the source window;
approved action success may only mean a content-free successful completion
counter derived from approved action audit state. Neither signal may imply that
Pulse stored prompts, findings, resource identifiers, command payloads,
verification detail, or action outputs to prove that linkage.
The stricter approved-execution loop signal may only mean that the same Patrol
issue evidence and Assistant governed-context or MCP collaboration
signals also coincided with at least one approved governed-action attempt in
the source window. It may not encode action targets, command text, execution
output, verification detail, approver identity, or approval rationale.
The resolved governed-operation signal is stricter again: it may only mean that
Patrol resolved or fix-verified at least one finding in the source window, the
same window had Assistant governed-context/tool or MCP/external-agent
collaboration, and at least one approved governed action completed
successfully. It may not encode finding IDs, resource IDs, fix details,
verification detail, command text, action output, approver identity, or a
causal claim that the approved action directly resolved the finding.
The Patrol control completed-loop status count follows that same content-free telemetry
evidence contract: it may only mean the same content-free window also had
Patrol issue evidence, contextual collaboration, and either a rejected governed
decision or an approved governed decision with verified outcome proof. Legacy
Patrol autonomy and Pro activation completed-loop fields may mirror that value
for compatibility, but must not add checkout/account identity, prompt content,
action identity, resource identity, finding identity, token identity, or a
causality claim.
The Patrol control resolved-loop status count follows that same content-free telemetry
evidence contract: it may only mean the same content-free window also had
Patrol issue evidence, contextual collaboration, an approved governed decision,
and verified outcome proof. It must not require MCP readiness, treat rejected
decisions as resolved proof, or add checkout/account identity, prompt content,
action identity, resource identity, finding identity, or token identity. Both
the status projection and outbound telemetry must derive these Patrol control
completed/resolved values through the shared `internal/telemetry` proof
classifier so privacy-sensitive reporting cannot drift into a richer runtime
event join in one caller.
That same outbound usage telemetry contract also treats `install_id` as a rotating
pseudonymous identifier, not a lifetime install handle. The runtime may keep a
local rotating UUID so startup and heartbeat pings can still represent an
active installation window, but it may not preserve one stable install
identifier indefinitely or echo that identifier back into routine logs.
Customer-facing legal pages, shipped privacy documentation, in-product copy,
runtime comments, operational notes, and governed contracts must therefore
describe this telemetry as pseudonymous. The stronger anonymity claim is
prohibited; disclosures must instead state the concrete direct identifiers and
content that the allowlisted payload excludes.
The identifier must be resolved at each outbound event, not frozen when the
process starts, so a continuously running installation still rotates after the
30-day window. Each payload also carries a schema version and one UTC build
time so receiver and reporting semantics can be selected explicitly.
Schema v2 may add only privacy-bounded user-base signals: a closed deployment
method, known-age/activation/time-to-first-resource/estate-size buckets,
authentication and current-monitoring booleans, configured-connection count,
and aggregate alert and notification outcome counts from the runtime's existing
30-day and seven-day local retention windows. The lifecycle record kept on the
instance may contain only first observation time, first monitored-resource
milestone time, and highest coarse activation stage. It must not retain or send
names, email addresses, account IDs, locale, URLs, paths, host/resource IDs,
recipients, endpoints, alert content, notification content, prompts, commands,
or an event-level journey/clickstream. Known install age for an upgraded
installation is therefore a lower bound beginning with its first schema-v2
observation, not a reconstructed installation date.
The adoption report must name that bucket as time since the first schema-v2
lifecycle observation without renaming the wire field. Its deployment-method
projection must preserve the closed wire buckets while clearly marking the
signal as best effort. Unknown `container_other` and `binary_other` fallbacks
must not be interpreted as precise original installation provenance.
Schema v3 preserves that field/type allowlist but corrects
`notification_failures_7d` from all unsuccessful attempts to terminal
failed/dead-letter outcomes; `notification_attempts_7d` still includes retry
attempts. Adoption reporting must keep legacy schema-v2 failed-attempt values
separate from schema-v3 terminal-failure values. This semantic correction
must not add destination, recipient, endpoint, error, notification, alert, or
identity content to either the outbound payload or central aggregate.
If monitoring is already populated at that first observation, time-to-first
resource must report a dedicated present-at-first-observation bucket rather
than inventing an under-15-minute activation duration.
The public Go payload, Settings preview TypeScript interface, and Pulse Pro
receiver must remain field/type-equivalent under
`scripts/check_telemetry_schema_parity.py`, except for explicitly named legacy
receiver-only compatibility fields. The receiver JSON struct is the storage
allowlist: unknown input fields are discarded, and inserts are generated from
that allowlist so a declared client field cannot be silently dropped by a
hand-maintained SQL list. Receiver values must clamp counts and validate every
new categorical value against its fixed set before storage. The adoption
report may aggregate those latest-per-install signals and use indexed time
filters plus compressed remote transport, but it must not enrich them with
accounts, request IPs, customer records, or event-level browser data.
The compressed remote-report transport must compile the exact generated Python
program in its unit proof. Its JSON-lines delimiter is escaped at the outer
generator boundary so the program sent over SSH contains a valid `b"\n"`
literal rather than an unterminated bytes literal.
That same telemetry trust boundary must remain operator-inspectable in-product:
the shared system settings surface may preview only the exact runtime payload
Pulse would send, and it must allow an operator to rotate the local telemetry
install ID immediately without waiting for the scheduled 30-day window.
Payload changes are disclosed through the dated `Payload changes` section of
that same governed privacy disclosure and through the release notes of the
first release that carries them, and every change must bump the schema
version. Existing installations are not interrupted with an in-app notice for
a new counter inside an already-disclosed category; the Settings payload
preview is the live disclosure. An in-app notice is reserved for a change in
kind (a new identifier, a new class of data, or a change to retention or
handling), and such a notice must not carry a one-click disable action: a
disable control attached to a disclosure reads as a prompt to opt out rather
than as information. First-run setup must present the telemetry choice as a
real control on the first authenticated step, defaulting to enabled and
applied through the canonical system-settings path once the admin token
exists; it must not instruct the operator to set an environment variable
before a process that has already started. That instruction belongs in the
privacy disclosure and install docs, where the reader can still act on it.
Setup, disclosure, and Settings copy must say what the data is for before
saying how to turn it off, and must name concrete exclusions (hostnames,
credentials, IP addresses) rather than only abstract categories.
The same copy, and the governed privacy disclosure's `What it is not used
for` section, must also state the negative uses plainly: not sold or shared,
not used for advertising or outreach, not linked to a Pulse account, license,
purchase, or email address, and not used to single out an install. Those are
statements of fact about the license-server path (which never joins telemetry
rows to license or customer records), so any change to that path is a change
in kind that requires the in-app notice above before it takes effect.
That same governed privacy disclosure must also state the current server-side
telemetry retention and handling rules plainly. If the license-server path
retains telemetry rows for a fixed window or uses client IPs transiently for
abuse controls, `docs/PRIVACY.md` and the shipped
`frontend-modern/public/docs/PRIVACY.md` copy must say so explicitly rather
than implying the server stores nothing at all.
That same rule also applies to the short in-product summary on the shared
General settings privacy surface. That surface may stay concise, but it must
not claim a stronger privacy posture than the governed docs; if telemetry rows
are retained for a fixed window and IP addresses are not stored rather than
“never seen,” the summary copy must say that plainly.
That same shared trust boundary now also owns the TLS floor used by pinned-
fingerprint runtime clients. `pkg/tlsutil/fingerprint.go` may support
certificate-fingerprint capture and verification for self-signed deployments,
but every mode must still set an explicit minimum TLS version instead of
silently inheriting whatever older protocol floor the host runtime would allow.
The same shared client transport must not leak local infrastructure API
requests through inherited environment proxies: loopback, private, link-local,
CGNAT/Tailscale, mDNS/local, and single-label infrastructure hosts are direct
connections by default, while public endpoints may still honor the operator's
proxy environment. Proxy-bypass changes for this path require targeted TLS
client tests plus adjacent Proxmox, PBS, and PMG client coverage.
That same rule also applies inside shipped security guidance itself:
`SECURITY.md` and the synced `frontend-modern/public/docs/SECURITY.md` copy may
not bounce the operator back to GitHub `main` for section references that the
running build already owns locally. Their Relay security section must also use
the current Relay-and-higher entitlement boundary instead of stale Pro-only
license wording.
Agent-based Proxmox hardening guidance in those same security docs must also
point operators to the current Infrastructure install or upgrade command
surface and to post-report verification on the relevant platform page or
Machines view. It must not revive the retired Settings Agents install-command
route or imply that v6 can prove upgraded-agent state before the agent has
authenticated and reported.
That same governed settings trust boundary now also includes
`frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx`,
`frontend-modern/src/components/Settings/QuickSecuritySetup.tsx`,
`frontend-modern/src/components/Settings/SecurityPostureSummary.tsx`,
`frontend-modern/src/components/Settings/SSOProviderTypeIcon.tsx`,
`frontend-modern/src/utils/securityAuthPresentation.ts`,
`frontend-modern/src/utils/securityScorePresentation.ts`,
`frontend-modern/src/utils/auditLogPresentation.ts`, and
`frontend-modern/src/utils/auditWebhookPresentation.ts`, so auth bootstrap
copy, security posture scoring, audit-log wording, audit-webhook wording, and
SSO provider-type presentation remain part of the governed security trust
surface instead of floating as unowned settings helpers.
That SSO security surface is not a paid-feature trust boundary. OIDC, SAML,
and multi-provider SSO share the same Community-tier authentication control
plane; security/privacy code may enforce authenticated settings capability
reads and writes, but it must not turn SAML metadata, SAML runtime routes, or
multi-provider administration into an `advanced_sso` paywall.
SSO action chrome is intentionally not security-owned: add, edit, delete,
test, preview, copy, close, and modal footer controls in
`frontend-modern/src/components/Settings/SSOProvidersPanel.tsx` must compose
the frontend-primitives `Button`, `ActionIconButton`, and `CopyValueButton`
family while security/privacy owns the authority, capability, SAML/OIDC, and
principal-trust semantics behind those controls.
Audit-log filter option wording is part of that same trust surface: event,
success, and verification filter labels must be sourced from
`frontend-modern/src/utils/auditLogPresentation.ts` and the shared filter-option
label primitive rather than hard-coded title-case strings in
`AuditLogPanel.tsx`.
That same governed security-score presentation boundary also owns the
operator-facing low-score warning copy used by the top-level runtime banner:
`frontend-modern/src/utils/securityScorePresentation.ts` must describe the
actual missing controls surfaced by the current security posture, and it may
only claim the instance is accessible without authentication when
`hasAuthentication` is false. Authenticated local runtimes that are merely
missing HTTPS, API tokens, or protected exports must not reuse the
unauthenticated credential-exposure warning just because the aggregate score
remains below the banner threshold.
That same shared runtime-warning boundary must also keep the global banner
reserved for active exposure states rather than generic setup debt:
`frontend-modern/src/components/SecurityWarning.tsx` and
`frontend-modern/src/utils/securityScorePresentation.ts` may surface an
always-visible app-wide warning when authentication is disabled, export
protection is disabled, or a request not classified as private uses HTTP.
Warning copy must not treat that classification as an internet exposure test.
Private authenticated requests that are only missing optional
hardening controls such as HTTPS on localhost or an API token must route that
guidance through the governed Security Overview posture surfaces instead of
covering the primary app chrome with a persistent warning.
That same governed trust boundary now also owns the runtime contract for
storage-root hardening of at-rest secrets: `internal/crypto/crypto.go` and the
shared `internal/securityutil/secure_storage_dir.go` helper may attempt to
harden storage directories when Pulse owns them, but they must not assume the
process owns the mount root of a writable Kubernetes or container volume.
Mounted storage roots that are writable but not chmod-able must still support
secure startup, while sensitive leaf files such as `.encryption.key` remain
file-hardened at `0600`. The mount root itself must be validated as the real
directory path rather than a symlink or other filesystem object, but its mode
bits are not a fatal startup gate when Kubernetes or another runtime owns that
mount point.
Agent lifecycle state that explicitly requires a private local path uses the
stricter shared `internal/securityutil/private_path_*` contract. It must reject
symlinks and special files before hardening. POSIX paths must grant no group or
other access; Windows paths must disable DACL inheritance and grant access only
to an approved owner identity, LocalSystem, and Administrators. `os.Chmod`
success and Unix-style mode bits are not evidence of Windows privacy.
That same Security Overview surface must stay action-oriented once those
low-risk states are demoted out of the global banner:
`frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx` and
`frontend-modern/src/utils/securityScorePresentation.ts` must render explicit
next-step hardening actions that point to the owning auth, API-access, or
security-guidance surface rather than dropping operators onto a generic score
without a remediation path.
That same shared security transport boundary must stay under explicit proof
routing on both sides: `frontend-modern/src/api/security.ts`,
`internal/api/security.go`, `internal/api/security_tokens.go`, and
`internal/api/system_settings.go` must continue to carry the direct
`security-api-surface` proof path together with a direct API-contract proof
path instead of borrowing coverage only from broader API fallback rules.
That same shared trust boundary now also owns canonical recovery-token
persistence: `recovery_tokens.go` may mint raw recovery secrets for immediate
operator use, but persisted `recovery_tokens.json` state must store only token
hashes and treat any legacy plaintext-token file as a one-time migration input
that is rewritten immediately into hashed canonical persistence on load.
Direct auth probes on that same boundary must fail closed with an explicit
response: public-network or missing-credential calls into shared `CheckAuth`
must emit the canonical auth-required error, while middleware-owned paths use
shared response capture so setup, recovery, and API-token-specific handlers can
preserve their stricter single response.
That same recovery trust boundary also governs live use of those secrets:
recovery tokens must bind to the generating client IP, may authorize only a
direct-loopback browser recovery session, and must not reopen authentication
through a shared `.auth_recovery` flag that affects every localhost client.
Loopback is not operator identity, because a same-host proxy that adds no
forwarding headers looks the same. A token issued over HTTP is therefore
delivered only to the owner-readable `.recovery_token` file in the data
directory, and `disable_auth` requires it, so starting a recovery session
proves access to that directory.
Secret-bearing comparisons on adjacent auth paths such as metrics bearer
validation and local-auth username matching must stay constant-time.
Metrics bearer-token transport is also part of this trust boundary:
`internal/config/config.go` owns `PULSE_METRICS_BIND_ADDRESS`, which defaults
the metrics listener to loopback, and the explicit
`PULSE_METRICS_ALLOW_INSECURE_REMOTE` escape hatch. Runtime metrics serving
must reject a configured bearer token on non-loopback plaintext HTTP unless
that override is set, so a UI/API bind address cannot silently widen scrape
credentials to a remote network.
That same persistence rule also governs API token metadata: even though
`api_tokens.json` stores hashed records rather than raw token secrets, a
legacy plaintext metadata file may only serve as migration input. Canonical
runtime persistence must rewrite plaintext API token metadata immediately into
encrypted-at-rest storage on load instead of continuing to run against the
unencrypted file as a normal primary path.
Live `api_tokens.json` reloads and in-process token mutations share that same
inventory authority. `internal/config/watcher.go` must serialize reading and
applying a disk snapshot with rename, scope-update, rotate, create, and revoke
mutations under `config.Mu`; an older snapshot may not be applied after a newer
mutation has updated runtime state and durable storage. The concurrency proof
is `TestConfigWatcher_ReloadAPITokensDoesNotOverwriteConcurrentMutation`.
That same trust boundary also governs API token scope identity: legacy
`host-agent:*` scopes may be accepted only at request-ingress or persistence/
migration boundaries, where they must be rewritten immediately into canonical
`agent:*` scopes. Live token records and runtime scope checks may not keep the
legacy scope names as an active second contract.
In-place token scope mutation belongs to that same boundary.
`PATCH /api/security/tokens/<id>` must require `settings:write`, normalize and
validate the complete replacement scope set, and prevent token-authenticated
callers from controlling a target whose existing authority exceeds their own
or granting authority they do not hold. Successful edits preserve the token
secret and all identity/binding metadata, apply to the next request, and
record both sides of the transition in a `token_updated` audit event without
including a raw secret or hash.
Update-readiness checks may inspect loaded API token metadata to determine
whether agent reporting scope exists or has expired, but they must not expose
raw token values, token hashes, or owner metadata in the update plan payload.
Legacy `host-agent:*` continuity must be reported only after the loaded token
record has normalized to canonical `agent:*` scope.
That same token-scope boundary also owns audit-log least privilege: audit
event, verification, summary, export, and unified action/export audit reads
must require the dedicated `audit:read` scope instead of inheriting broader
monitoring or settings-read token access.
The same security boundary now depends on unified action-audit normalization:
persisted action records must identify the requester, resource, capability,
approval policy, preflight dry-run posture, and lifecycle state before they are
read through audit APIs, so audit history cannot silently accept an unscoped or
unplanned execution record.
Assistant handoff context may hydrate those normalized action-audit facts for
review, but that read is still model-only context: it must remain org-scoped,
must not expose raw command text or raw execution output, and must not grant
approval or execution authority.
Scoped Assistant `handoff_actions` from Patrol finding and attention handoffs may carry
only safe approval/action metadata for model-only refresh, including approval
IDs, action IDs, policy, expiry, dry-run posture, and proposed-fix labels; they
must not expose raw command or execution payloads or become an approval bypass.
Assistant operator briefings generated from Patrol findings follow the same
boundary: they may summarize approval IDs, proposed-fix IDs, risk, destructive
posture, and bounded evidence for model review, but they must not expose raw
command payloads, present Patrol-authored remediation guidance, or convert chat
into approval or execution authority.
Action planning and action decision mutations remain privileged runtime
control surfaces even though the decision endpoint does not execute the
capability. `POST /api/actions/plan` and
`POST /api/actions/{id}/decision` must both require the governed `ai:execute`
scope so API tokens cannot create or approve executable action intent through a
read-only or mobile-only grant. `POST /api/actions/{id}/execute` is governed by
the same `ai:execute` scope because it is the only API-owned handoff from
approved intent into capability execution; missing executors must fail closed
without creating execution lifecycle evidence.
Docker / Podman container lifecycle execution stays under that same privileged
handoff: the executor may use agent command execution only after scope,
approval/policy, stale-plan, operator-lock, source-freshness, and runtime
posture checks pass, and it must record redacted audit and verification facts
instead of exposing raw command text through monitoring-readable surfaces.
The containerized Unified Agent's daemon bridge does not widen that grant. It
accepts only the canonical typed lifecycle payload after command admission,
binds an immutable container id and an allowlisted start/stop/restart operation,
and exposes no raw daemon request, command text, arbitrary name, or general
socket capability to the model or server. It reuses the locally configured
module connection that already collects Docker / Podman inventory; a missing
or mismatched module fails before mutation, and an ambiguous mutating daemon
call is never retried automatically.
Proxmox VM/LXC lifecycle execution is governed by the same privileged action
handoff: `start`, `shutdown`, `reboot`, and `stop` may use a Proxmox node
command agent only after the API action scope, approval/policy, stale-plan,
operator-lock, fresh resource capability, and connected-agent checks pass. Raw
`qm` / `pct` command text and command output must remain action-executor/audit
implementation detail, with monitoring-readable surfaces receiving only
redacted result, verification, and readiness facts.
That same token-scope boundary now also governs Pulse Mobile relay runtime
credentials: `internal/api/security_tokens.go` must mint only the dedicated
backend-owned `relay:mobile:access` scope for new mobile relay tokens, and the
shared auth/router helpers may expose backward-compatible gates for older
mobile tokens only on the governed mobile runtime routes enumerated in
`internal/api/relay_mobile_capability.go`. Browser callers and route-local
handlers must not recreate wildcard or broad AI-scoped mobile credentials, and
future route expansion must update that backend-owned inventory explicitly
rather than widening compatibility through ad hoc handler checks.
That same trust rule also applies to AI-owned persisted state under
`internal/config/persistence.go`: findings, usage history, patrol run history,
and chat sessions may use plaintext files only as migration input. Once those
AI persistence owners can read the data, they must rewrite it immediately into
encrypted-at-rest storage instead of keeping plaintext history on the runtime
primary path.
That same persistence rule also applies to shared encrypted-slice config
owners under `internal/config/persistence.go`: TrueNAS instances, agent
profiles, assignments, profile versions, deployment status, change logs, and
other `loadSlice()`-backed data may use plaintext files only as migration
input. The shared loader must rewrite those slices immediately into
encrypted-at-rest storage on load instead of letting plaintext files remain the
runtime primary path.
The same migration-only rule applies to single-object encrypted config owners
in that package as well: email, Apprise, webhook, SSO, and AI config payloads
may accept plaintext files only as upgrade input, and the owning loader must
rewrite canonical encrypted-at-rest storage immediately on load rather than
deferring encryption until some later save path.
That same rule extends to AI guest knowledge under `internal/ai/knowledge/`:
legacy `.json` knowledge files and plaintext `.enc` knowledge files may only
serve as migration input, and the knowledge store must rewrite canonical
encrypted-at-rest storage immediately on load instead of leaving guest
knowledge plaintext on disk until a future note update.
The AI knowledge store must fail closed at construction when encryption cannot
be established. It must not persist runtime state in plaintext.
That same trust boundary also covers audit-signing key persistence:
`pkg/audit/signer.go` may keep the 32-byte HMAC signing key in runtime memory,
but `.audit-signing.key` may only accept plaintext key material as migration
input. Once a legacy plaintext signing-key file can be read, canonical
persistence must rewrite encrypted-at-rest storage immediately on load instead
of leaving the audit signing root in plaintext on the runtime primary path.
That same fail-closed rule also applies to persisted OIDC refresh tokens in
the session store: if session-store crypto is unavailable or a stored refresh
token cannot be decrypted canonically, the runtime must drop that token
instead of accepting or writing plaintext-at-rest refresh-token state.
RBAC persistence follows the same single-owner and fail-closed posture.
`internal/api/access_tenant_provider.go` owns per-organization manager
selection, while `pkg/auth/sqlite_manager.go` is the canonical v6 store and
`internal/api/router.go` binds its default-organization instance to the global
SSO and authorization boundary. The enterprise runtime registers authorization
behavior only: `pulse-enterprise/internal/rbac/rbac.go` must resolve the current
global manager for each authorization check and must not construct, register,
or retain a parallel file-backed manager before the router installs SQLite.
`pkg/server/server.go` must not initialize a parallel file-backed manager.
Legacy `rbac_roles.json` and
`rbac_assignments.json` files are migration inputs only: the complete role and
assignment graph must validate and commit transactionally before either source
is archived. Corrupt JSON, missing role references, inheritance cycles, and
conflicts with newer v6 state must preserve the source files and make RBAC
unavailable with an explicit error rather than silently yielding empty data.
The canonical identity table must retain known local and stable SSO principals
when their role set is empty or a custom role is deleted, without retaining a
permission grant to the deleted role. It may also retain bounded mutable SSO
display-name, email, provider, and last-login metadata for operator
presentation, but those claims never replace the stable provider-scoped
principal used for authorization. Deprovisioning removes the identity and its
assignments, writes the acting administrator to the RBAC changelog, rejects
self-removal, and revokes every persisted session and matching CSRF record for
that principal, including sessions restored after restart. Deprovisioning is
not an IdP denylist: a later login that still passes provider restrictions may
recreate the identity. The identity table also records whether a principal's
current role list was written by an SSO group role mapping
(`roles_from_mapping`, set only through `MappedRoleManager`). A mapped grant
must not outlive its mapping: once the provider has no group role mappings,
the principal's next login withdraws roles carrying that origin, while roles
saved by an administrator or break-glass recovery clear the origin and are
preserved. Rows that predate the column carry no origin until the next mapped
login. Enterprise regression coverage in
`pulse-enterprise/internal/rbac/rbac_test.go` must preserve the real startup
order and prove that an OIDC principal assigned after initialization is
authorized from the canonical manager.
That same rule also applies to hosted entitlement lease secrets in
`internal/config/billing_state.go`: `billing.json` may not keep
`entitlement_jwt` or `entitlement_refresh_token` as plaintext-at-rest billing
state. Canonical billing persistence must encrypt both values at rest, rewrite
legacy plaintext billing files on load, and drop those secrets instead of
preserving raw lease state if billing encryption cannot be established.
Billing persistence also may not auto-create a new crypto/key footprint just
to add integrity metadata for empty no-secret billing state; no-key graceful
degradation remains the canonical behavior until a real secret or real key is
present.
That same trust boundary also owns runtime store initialization: session, CSRF,
and recovery-token persistence may not silently self-initialize on a hidden
`/etc/pulse` fallback or remain locked to the first caller through package
`sync.Once` state. The configured router data path must stay the canonical
owner, and reinitializing it must replace the prior runtime store instead of
leaking old-path auth state into the active process.
That same path-ownership rule also governs the shared runtime data-dir helper
under `internal/config/config.go` together with `internal/config/watcher.go`:
`PULSE_AUTH_CONFIG_DIR` may remain an explicit watcher-only override, but the
canonical runtime owner for auth, token, billing, and bootstrap-adjacent disk
state must otherwise come from the resolved `ConfigPath` / `DataPath` owner or
the shared `PULSE_DATA_DIR` fallback. These surfaces may not probe `/etc/pulse`
or `/data` independently and silently override the configured path authority
just because those directories exist on the host.
`PULSE_METRICS_DB_PATH` is the explicit non-secret exception for metrics
history placement only: it may move `metrics.db` to tmpfs or a dedicated mount,
but it must not become a second authority for `.env`, tokens, encrypted
credentials, sessions, bootstrap state, billing state, or other security
persistence. `internal/config/config.go` owns that env parsing so the exception
stays visible at the shared runtime config boundary.
That same auth-env boundary must also fail closed on password normalization:
`internal/config/config.go` and `internal/config/watcher.go` may auto-hash a
plaintext `PULSE_AUTH_PASS`, but they must never preserve a raw plaintext value
in runtime config just because hashing failed. Startup must return an explicit
error, and live `.env` reloads must keep the previous runtime auth password
until a valid replacement is available.
That same rule also governs the auth `.env` file path itself: `router.go`,
`router_routes_auth_security.go`, and `security_setup_fix.go` must derive the
manual-auth env file through the shared auth-path helper instead of
reconstructing `/etc/pulse/.env` locally when `ConfigPath` is empty.
That same shared boundary also owns writable auth-env target order: password
changes and first-session setup may not reintroduce per-handler config-path
writes with private data-path fallback branches, and must instead write `.env`
through the shared auth-env helper contract.
That same first-session trust boundary also owns bootstrap-token persistence:
the one-time setup secret may remain operator-recoverable through the supported
`pulse bootstrap-token` command, but `.bootstrap_token` may not remain a raw
plaintext secret file on disk. Canonical runtime persistence must keep the
token encrypted at rest, and any legacy plaintext bootstrap-token file must be
treated only as migration input that is rewritten immediately into the
encrypted canonical format on load.
Bootstrap ciphertext persistence uses the existing secure storage writer's
exclusive, uniquely named owner-only temporary file in the resolved data
directory, followed by rename. It must not open, truncate or remove a stale
`.bootstrap_token.tmp` file, link or directory, or inherit that path's modes.
Successful direct writes and legacy migration preserve the existing encryption
key and unrelated files; failed replacement cleans up only the writer's own
temporary file and returns an error. Concurrent writes with an established key
remain complete records, not a shared-temporary-file collision. The encrypted
format, token hash, creation timestamp, local reveal command, initial key
creation and first-run authentication contract are unchanged.
`internal/bootstrap/token_store_atomic_test.go` covers stale regular files,
symlinks, hardlinks and directories through both persistence and migration,
failed replacement/state preservation, private final modes and independent
concurrent writes. The ordinary API bootstrap tests retain actual creation,
reload, rejection and setup validation; a stale temporary directory is not an
authoritative failure injection. This is local filesystem safety, not evidence
of installed exposure or a change to rendered setup fields or policy.
Operator guidance for recovering that token, in the startup log and on the
first-run unlock screen, must name the supported command and never the token
file, because the file holds ciphertext. The unlock screen lists the host,
`docker exec`, in-container console (`/app/pulse bootstrap-token`) and
`pct exec` forms without revealing the server's deployment details.
Managed first-session proof may reset that boundary only through the dev-only
`/api/security/dev/reset-first-run` route under authenticated
`settings:write`; harnesses may not scrape `.env`, delete persisted token
state, or recreate bootstrap material through lane-local teardown logic.
That same trust rule also applies to persisted relay client secrets:
`internal/config/persistence_relay.go` may only accept plaintext `relay.enc`
files as migration input. Once relay config can be read, canonical runtime
persistence must rewrite encrypted-at-rest storage immediately so
`instance_secret` and relay identity private-key material do not remain on the
steady-state runtime path.
That same migration-only rule also applies to `nodes.enc`: the canonical
infrastructure credential store may carry PVE, PBS, and PMG passwords and
token values, so `LoadNodesConfig()` may not treat legacy plaintext
`nodes.enc` as a steady-state runtime path or as silent data-loss corruption.
If the file still parses as plaintext config, the loader must keep the
credentials in memory and immediately rewrite encrypted-at-rest storage on
load.
That same rule also applies to local commercial activation persistence:
`pkg/licensing/activation_store.go` may keep `InstallationToken` and
`GrantJWT` in runtime activation state, but `activation.enc` may only accept
plaintext as migration input. Once a legacy plaintext activation file can be
read, canonical persistence must rewrite encrypted-at-rest storage immediately
on load.
That same trust boundary also covers the persisted commercial license itself:
`pkg/licensing/persistence.go` may keep the local license key and grace-period
metadata in runtime state, but `license.enc` may only accept plaintext as
migration input. Once a legacy plaintext license file can be read, canonical
persistence must rewrite encrypted-at-rest storage immediately on load instead
of allowing plaintext licensing state to remain on the runtime primary path.
That same shared token-settings boundary must stay under explicit proof routing
on both sides: `frontend-modern/src/components/Settings/APITokenManager.tsx`,
`frontend-modern/src/components/Settings/apiTokenManagerModel.ts`, and
That same security settings presentation boundary also owns deployment-specific
restart guidance after auth changes. When `securityAuthPresentation.ts`
describes the development deployment, it must point at the canonical managed
runtime control surface (`npm run dev:restart` from the repo root), not a
stale `pulse-hot-dev` service name or any lane-local restart folklore.
For the ProxmoxVE deployment it must give `systemctl restart pulse` as root and
name the older `pulse-backend` unit, never the community-scripts `update`
helper, which exits without restarting Pulse when no newer release exists.
`SecurityAuthPanel.tsx` renders that instruction's label and optional command
once for every deployment type rather than through per-type blocks.
`frontend-modern/src/components/Settings/useAPITokenManagerState.ts` must
continue to carry the direct `security-settings-surfaces` proof path together
with the API-contract token-management proof instead of borrowing coverage only
from broader settings-shell or API ownership.
That same token-settings surface must also derive presets lazily from the
canonical scope constants. `apiTokenManagerModel.ts` may expose a
`getAPITokenScopePresets()` factory, but it must not freeze preset scope data
at module-load time in a way that can break security settings initialization in
production chunks.
Operator-created Agent tokens must default to the least authority needed for a
long-lived agent lifecycle: `agent:report`, `agent:config:read`, and
`agent:manage`. The custom scope chooser and in-place editor must expose
`agent:manage`; server-minted bootstrap, mobile-relay, and granular governed-
action scopes remain unavailable as general-purpose operator choices.
The manifest-derived full-surface preset may keep the internal
`pulse_intelligence_agent` id for route compatibility, but its visible label and
default token name must be `Patrol external agent` so API Access presents the
token as connected-agent access to Patrol work rather than an internal
Pulse Intelligence proof surface. Its description must frame the preset as
scopes for connected agents that use Pulse MCP or HTTP to read context and
request Patrol work, not as generic external-client access.
That same revoke/usage surface must also preserve canonical local operator
identity for the runtimes currently bound to a token. When token usage is
attributed to Docker hosts, agents, PBS, PMG, or similar monitored systems,
the security settings UI must keep the local instance name instead of swapping
in governed summary text, so the operator can revoke credentials against the
correct concrete system.
That same governed AI trust boundary also covers unified-resource context
posture derivation: `internal/ai/resource_context_policy_model.go` is now the
canonical owner for the policy-posture summary, local-only count, and
redaction-hint inputs that drive outbound AI context export decisions, so
`resource_context.go` does not duplicate trust-boundary policy assembly inline.
That same shared token-settings boundary now also governs relay pairing token
lifecycle. `internal/api/security_tokens.go`,
`internal/api/router_routes_auth_security.go`, and
`frontend-modern/src/api/security.ts` expose canonical single-token metadata
reads, expose the backend-owned Pulse Mobile relay access token creator, and
the relay pairing UI may revoke a displayed token only when that metadata still
shows no `lastUsedAt`. Refreshing or hiding a QR payload must not delete a
token that an already paired device is actively depending on.
That same auth/security boundary also owns browser session-capability posture:
`internal/api/router_routes_auth_security.go` together with
`internal/api/security_status_capabilities.go` must expose public demo posture
through `/api/security/status.presentationPolicy.demoMode`; authenticated
responses may additionally expose `sessionCapabilities.demoMode` as caller
context. Security/privacy consumers must not infer demo state from response
headers, `/api/health`, or hostname heuristics. That authenticated
session-capability contract now also carries the closed-shell assistant
availability fact through
`/api/security/status.sessionCapabilities.assistantEnabled`, so general
settings or security surfaces do not probe `/api/settings/ai` or other
assistant endpoints merely to decide whether dormant assistant chrome may be
opened.
Security status disclosure is tiered by construction: public callers receive
only login/setup discovery, authenticated callers receive their own identity
and capability context, and deployment, network, credential, token-hint,
audit, proxy-configuration, and agent URL details require an admin session or
a `settings:read` API token. Bootstrap paths and container identifiers are not
security-status fields. Initial service restart requires either normal
admin/settings-write authorization or the rate-limited bootstrap token, and
quick security setup rejects structurally unsafe local usernames before it
mutates runtime state or renders `.env` and systemd configuration.
That same token-management boundary now also depends on one neutral
app-runtime context owner. `frontend-modern/src/components/Settings/useAPITokenManagerState.ts`
may consume websocket-backed revocation fan-out through
`frontend-modern/src/contexts/appRuntime.ts`, but security/privacy authority
stays in the governed API token contract. The hook must not import `@/App` or
borrow root-shell ownership as token-management authority.
That same live auth-env reload boundary also owns watcher lifecycle cleanup:
`internal/config/watcher.go` must not return from `ConfigWatcher.Stop()` while
its fsnotify or polling goroutine can still read debounce or callback state.
Stopping the watcher is the synchronization point that lets tests and runtime
teardown restore auth/config state without racing a background reload.
That same server-bind config boundary now also owns optional agent-ingest
network isolation. `internal/config/config.go` may accept
`PULSE_AGENT_INGEST_PORT` as a dedicated listener for the bounded agent control
plane so operators can place report/config traffic, command WebSocket
admission, version checks, and bootstrap downloads on one network or firewall
boundary, but the option must fail closed at validation: the agent
ingest port stays disabled at `0`, must be a valid `1`-`65535` port, and must
differ from both the frontend port and any HTTP redirect port. When that
listener is active the runtime must serve only `/api/agents/*` plus the exact
agent-owned `/api/agent/ws`, `/api/agent/proxmox-proxy/ws`,
`/api/auto-register`, `/api/agent/version`, `/api/server/info`, `/install.sh`,
`/install.ps1`, `/download/pulse-agent`, `/download/pulse-agent-helper`, and
`/download/pulse-agent-runner` routes. It must never
expose the web UI or management REST API through that port, so a port reachable
from an untrusted agent network cannot widen into the operator console.
Enabling the dedicated port is additive: the main listener keeps serving the
agent control plane too, so the default single-port deployment and existing
agents are unaffected.

The CORS middleware, the license and SSO handlers and the security status and
recovery handlers read the allowed origins, the public URL and the login name
under `config.Mu` too, because a settings save, a setup or an `.env` reload
replaces them while requests are being served.
`TestRequestsReadLiveSettingsUnderTheConfigLock` pins this.

The setup token is good for one first-run setup. Setup checks for a login again
once it holds the auth env file lock, and refuses a second request that started
before the first was saved. The in-memory token has its own lock, because
setup, reset and token checks can overlap.
`TestSecondFirstRunSetupDoesNotReplaceTheFirst` pins this.

Command admission is a separate security fact from report health. A live
session is owned by one organization, one token identity, one runtime agent ID,
and one hostname. Multi-organization exec tokens are ambiguous and must be
rejected; duplicate IDs remain isolated across organizations but fail closed
inside one organization when hostnames conflict. Legacy hostname-bound tokens
may migrate a synthesized ID to the first observed runtime ID once, after
which both identity fields are immutable. Revoked, expired, re-scoped, or
re-bound token records invalidate an existing socket before connectivity is
reported or work is dispatched. Raw bearer values must not be retained in the
session registry.

Locale-catalog additions for shared mobile copy controls remain contract-neutral
to security and privacy only while they preserve every governed token, scope,
privacy disclosure, and API name unchanged. Responsive presentation work may
add localized accessible labels, but it must not rename or weaken security-owned
terms through a mobile-specific catalog variant.

Patrol action authority remains server-derived through the canonical action
lifecycle. Relay-mobile callers may read their pending queue and submit a
decision or execution request only through the existing scoped route checks;
they cannot supply requester identity, origin, approval policy, capability
catalog entries, or verification outcome. Legacy command-shaped investigation
history is never exposed as an executable payload in desktop or mobile review.
Core-owned Patrol policy authorization is additive to that boundary, not a new
caller grant. It requires an eligible capability, an effective tenant Patrol
mode that admits the eligibility class, and an absent Never-auto-remediate
lock. An absent or empty per-resource policy inherits those server-owned global
bounds; an enabled per-resource capability limit and recurring window can only
narrow them. Unreadable or malformed state denies automatic execution.
The policy actor/method are server-stamped and cannot be supplied by the model,
enterprise orchestrator, browser, relay, or action-proposal payload.

Plan-time policy provenance follows the same trust boundary. The server owns
the version, authority kinds, source identities/revisions, scope, approval
result, and bounded reason vocabulary. Public payloads cannot provide the
object, and compatibility adapters must strictly reject malformed canonical
JSON rather than interpreting it as legacy. Cross-organization, duplicated,
contradictory, unsupported, and unbounded provenance cannot enter Memory or
SQLite audit truth. The field named `planningAllowed` is deliberately not an
execution grant; only current RBAC/scope checks and Task 04 dispatch policy can
authorize control.

The same server-derived boundary now applies to every public governed action.
Session actors are credential-bound and remain subject to current organization
membership and RBAC; browser-session scope bypass does not bypass those checks.
API-token actors must prove a current durable human owner, matching credential
and organization, current owner membership/role, and an explicitly enumerated
action or compatibility scope. Detached/service tokens cannot approve or
execute as humans, and owner-bound tokens can satisfy only authenticated/admin
floors, never cryptographic step-up. Ordinary session, API-token, mobile-local-
biometric, or UI method labels are not MFA evidence. MFA-required actions fail
closed unless the core verifier validates and single-use consumes evidence
bound to the actor, credential, organization, action, plan, outcome, and
challenge.

Action completion and resource-context projections expose only normalized and
redacted canonical evidence plus legacy compatibility fields derived from that
truth. A present but malformed `ActionResultV2` fails closed to bounded
inconclusive truth; it cannot fall back to legacy success or verified labels.
Independent verification requires durable evidence from a trust domain
distinct from the executor. Raw commands, provider stderr, credentials, and
secret-bearing text do not enter `ActionResultV2` projections. Stable bounded
refusal reason codes such as `resource_remediation_locked:` and `plan_drift:`
may remain visible so authorized consumers can branch without receiving raw
provider output.

### Patrol Autopilot acknowledgement authority

Autopilot acknowledgement and activation stamp the authenticated human session
as an immutable `ActionActor` binding with organization and credential. Public
actor, organization, version, scope, limits, time, and digest fields are
rejected; owner-bound and detached API tokens are both ineligible. Cross-org,
wrong-credential, tampered, stale, expired, revoked, or conflicting evidence
fails closed and cannot change effective full mode. The legacy unlock boolean
is retained only for wire/storage compatibility and is never treated as user
acknowledgement.

This is not an MFA implementation. No acknowledgement label or local browser
state may satisfy an action MFA floor without the existing server-verified,
action-bound cryptographic step-up contract.

Self-hosted commercial transitions authenticate the customer through the
existing emailed manage-code boundary, then bind the quoted catalog identity,
amount, proration timestamp, effective date, license version, continuity epoch,
Stripe customer, subscription, and item to one short-lived hashed quote token.
The apply route accepts that opaque token only and re-verifies authoritative
Stripe ownership and current state before mutation. Downgrade artifact cleanup
must stay within the tenant `reports/generated` directory and skip symlinks so
commercial retention cannot become an arbitrary-file deletion primitive.

Multi-destination Unified Agent configuration preserves authority separation.
The primary token is never reused for an observer, observer tokens are loaded
only from private regular non-symlink files, and observer URLs independently
enforce TLS, CA, fingerprint, and explicit plaintext policy. Observer payload
responses are report acknowledgements only and cannot authorize configuration,
commands, enrollment, or updates. Per-destination Proxmox tokens prevent one
Pulse instance from rotating credentials used by another.
The process-wide plaintext override belongs only to the authoritative primary:
it cannot satisfy an observer's opt-in. Every non-loopback HTTP observer must
declare its own `allowPlaintextHTTP` consent, and that decision must propagate
unchanged through host, Docker, Kubernetes, and observer Proxmox transports.

Operational Trust action offers enforce current plan, approve, and execute
authority before a mutating affordance is returned. Planning repeats those
checks after reloading the selected canonical record and before entering the
shared action lifecycle; execution retains the existing fresh authorization,
plan-hash, policy, and delivery gates. The browser cannot claim a first-party
origin, target, evidence set, handler, actor, or parameters. The server binds
the exact operational record and policy-shaped evidence IDs internally.
Unauthorized, stale, partial, permission-limited, ambiguous, unsupported, or
executor-unready records return no offer and no cross-resource detail.

Agent Fleet Doctor is an authenticated admin `settings:read` projection, not a
support-bundle export or command channel. Its identity evidence may expose only
a one-way machine-ID fingerprint, normalized platform metadata, and validated
IP/interface addresses. Raw machine IDs, credentials, tokens, environment
values, command text, and unbounded updater or module errors must not cross the
API boundary; secret-shaped error detail is reduced to bounded redacted
evidence. A repair entry is descriptive support metadata only and never grants
`settings:write`, local shell, agent execution, or action approval authority.
Unknown platform and unverified installer state fail closed without rendering
an executable upgrade command.

### Operational Trust evidence and mutation authorization

Evidence detail is tenant-scoped through the selected canonical record and
requires `monitoring:read`; lifecycle mutation requires `monitoring:write`.
Unknown record/evidence pairs do not permit cross-resource enumeration, and an
expired referenced envelope returns typed expiry without disclosing another
record. Acknowledge and suppression actors are server-derived. Suppression
accepts only a non-empty reason and bounded future expiry. Action offer and
planning require the `ai_autofix` entitlement in addition to current RBAC,
evidence, resource-capability, executor-readiness, approval, and action-policy
checks.

Guest, Docker, and host metadata reads, writes, and reloads must resolve the
active request tenant's monitor-owned store. A default-tenant cache must never
be reused to satisfy another organization, including Assistant-authored URL
updates, and stable workload identities must retain their full host or cluster,
namespace, kind, and name scope so a saved URL cannot cross a tenant or
resource boundary.

Agent update cache reconciliation on the shared router preserves the existing
credential boundary. `/api/agent/version` is non-cacheable, and current agents
put only the running version plus a non-secret request nonce in its query;
runtime tokens remain in protected request headers and redirects remain
rejected. The target-version query on `/download/pulse-agent` is cache identity,
not trust evidence: checksum, embedded-key signature, self-test, and atomic
replacement validation remain mandatory and fail closed.

### Request-derived absolute URLs share one trusted command-target boundary

`internal/api/router.go` owns one `resolveRequestOrigin` boundary behind
`requestOriginBaseURL`, public-URL capture, and the shared
`resolveConfiguredPublicBaseURL` precedence function consumed by
`Router.resolvePublicURL` and config-owned installer paths.
Direct `Host` values must parse as strict HTTP authorities and reject
userinfo, schemes, path/query/fragment bytes, whitespace and controls,
malformed DNS labels, invalid IPv4/IPv6 bracket forms, and ports outside
1-65535. `X-Forwarded-Proto`, `X-Forwarded-Scheme`, `X-Forwarded-Host`, and
`X-Forwarded-Port` are honored only when the immediate peer matches
`PULSE_TRUSTED_PROXY_CIDRS`, which is empty by default. Invalid forwarded
values are ignored independently rather than being copied or allowed to erase
a valid direct fallback.

This derivation is not authorization evidence, but it is security-sensitive
credential targeting. A validated live origin may outrank only an
auto-detected `PublicURL`; `AgentConnectURL` and explicit `PublicURL` remain
authoritative. Config-owned PVE/PBS install commands and setup-script
artifacts, diagnostics install commands, cluster deploy payloads, hosted
install commands, onboarding payloads, security status, SSO endpoint
responses, and magic links must consume the canonical resolver instead of raw
request headers because several of those payloads pair the resulting URL with
fresh API or bootstrap tokens. The legacy loopback-aware helper that copied
raw `Host` and untrusted forwarded scheme values is retired. Hosted mode
remains fail-closed without a configured external URL. The adversarial
contract proof is
`TestContract_RequestOriginCannotRetargetTokenBearingCommands` in
`internal/api/contract_test.go`, including direct execution of the PVE/PBS
`POST /api/agent-install-command` handler with a newly minted token.

Hosted fail-closed behavior is now enforced at the registered config routes,
not only inside the router-owned resolver. `Router.hostedMode` is immutable
input to `ConfigHandlers`; hosted config-owned consumers validate the selected
`AgentConnectURL` or explicit `PublicURL` through the canonical Pulse URL
validator and never accept an auto-detected URL, direct Host, or forwarded
origin as a substitute. PVE/PBS API-token issuance, setup-token issuance,
diagnostics container-runtime migration-token issuance, and password-driven
PBS token-label creation all occur only after that resolution succeeds.
`TestContract_HostedInstallerOriginsFailClosedAtRouter` proves the config-owned
install/setup boundary, while
`TestContract_HostedDiagnosticsDockerPrepareTokenValidatesOriginBeforeMutation`
proves that missing, auto-detected-only, invalid, or invalid-higher-precedence
hosted configuration returns 503 from the registered diagnostics route without
changing the in-memory or persisted API-token store. Both proofs keep valid
configured URLs authoritative under hostile direct, trusted-forwarded, and
untrusted-forwarded request evidence; the install/setup proof also follows the
returned setup artifact through the public script route so the rendered
token-bearing shell body remains bound to the configured origin.

The returning-user and post-checkout magic-link paths are credential-target
consumers of that same resolver. They must resolve a valid authoritative hosted
URL before `GenerateToken`, so missing, auto-detected-only, invalid, or invalid-
higher-precedence configuration cannot leave an unreachable HMAC token record
and cannot fall through to direct Host or trusted/untrusted forwarded headers.
The public route preserves one generic `200 OK` response for registered and
unknown email while leaving both supported stores empty; Stripe completion
skips only best-effort delivery while preserving billing and event idempotency.
Configured `PublicURL` and higher-precedence `AgentConnectURL` remain valid
targets. Exact in-memory/SQLite state and adversarial header proof lives in
`TestContract_HostedMagicLinkRequestValidatesOriginBeforeMutation` and
`TestStripeWebhook_CheckoutMagicLinkValidatesOriginBeforeMutation`.

### The global security banner no longer scores a truncated status payload

`/api/security/status` in `internal/api/router_routes_auth_security.go` returns
three payload tiers and names the tier it served in `detailLevel`. Only the
`privileged` tier (settings:read) carries `exportProtected`,
`apiTokenConfigured`, `hasHTTPS`, and `publicAccess`. The browser banner used
to compute its score from whatever arrived, so a kiosk API token holding
`monitoring:read` alone received an `authenticated` payload with those fields
absent, read them as disabled controls, and rendered a false "security score
1/5" banner whose "Enable Security" link pointed at a settings page the token
cannot open (#1650).

`shouldShowGlobalSecurityWarning` in
`frontend-modern/src/utils/securityScorePresentation.ts` now takes the served
`detailLevel` and refuses to assert anything the payload does not support. An
`authenticated` payload raises no warning. A `public` payload is authoritative
for `hasAuthentication` only, so an instance with no authentication configured
is still warned about — the case the banner exists for — while a public payload
that does have authentication contributes no invented posture debt. A
`privileged` payload keeps the full assessment unchanged, and a caller passing
the posture directly without a `detailLevel` is still treated as privileged.
`frontend-modern/src/components/SecurityWarning.tsx` carries the field through
from the response. This is presentation authority only; every settings endpoint
already enforces scopes server-side and no backend behaviour changed.
Regression coverage: the `Issue1650` cases in
`frontend-modern/src/utils/__tests__/securityScorePresentation.test.ts` and
`frontend-modern/src/components/__tests__/SecurityWarning.test.tsx`.

### Runtime branding reveals presentation material only after entitlement

The authenticated application header cannot depend on the admin-only full
system-settings response, so `/api/runtime/branding` is deliberately readable
with `monitoring:read`. That wider read authority is safe only because the
payload is a strict allowlist of three presentation fields and the server
fails closed: without the active `white_label` entitlement it returns
`enabled: false` with empty name and logo values. It never exposes
`logoPath`, other settings, environment values, licence records, or storage
locations.

Brand mutations remain behind `settings:write` and the existing report-brand
validation rejects unsupported keys, newlines, oversized base64, malformed
base64, and formats outside PNG/JPEG/GIF. Browser rendering consumes only the
server-filtered runtime payload; hiding controls or checking a client-side
capability is not treated as the authorization boundary.
`internal/api/runtime_branding_test.go` proves the no-entitlement non-leakage
and image normalization.
### Licensed-feature adoption telemetry stays count-only

Licensed-feature adoption telemetry exports only the coarse counts and booleans
declared in `internal/telemetry/licensed_feature_fields.go`. Role names,
permission sets, usernames, schedule names, delivery recipients, report scope
and contents, profile names, and every audit event field stay on the install.
Config signals come from `pkg/server/telemetry_licensed_features.go`; RBAC counts
come from `internal/api/telemetry_licensed_features.go`, and licensed audit-read
activity follows the gated recorder below.

`docs/PRIVACY.md` and its shipped copy disclose the current fields.
`TestAllTelemetryFieldsAreDisclosed`,
`TestApplyLicensedFeatureConfigSnapshot_CountsScheduledReportingAndProfiles`
and `TestApplyLicensedFeatureTelemetrySnapshot_CountsOnlyOperatorAuthoredRBAC`
pin disclosure and count semantics. Audit-store presence and background write
volume are not adoption signals.

### Telemetry RBAC reads never provision an RBAC store

The usage telemetry snapshot runs on a timer against every known org, so it
reads RBAC through `TenantRBACProvider.PeekManager`
(`internal/api/access_tenant_provider.go`), which returns an already-cached
manager and never creates one. Using the provisioning `GetManager` there would
have created a SQLite RBAC store for every org that has never used RBAC, as a
side effect of a background read. A store reporting a migration failure is
skipped rather than counted, so a degraded store cannot silently understate
adoption. `TestTenantRBACProvider_PeekManagerDoesNotProvision` and
`TestTenantRBACProvider_PeekManagerNilProviderIsSafe` in
`internal/api/rbac_tenant_provider_test.go` pin both properties.
`ApplyLicensedFeatureTelemetrySnapshot` uses that cached-only read boundary.
### Audit adoption telemetry counts gated reads, never store presence

`audit_reads_30d` counts
requests that cleared `RequireLicenseFeature(featureAuditLoggingValue, ...)` on
an audit read or export surface, which requires a human action and so cannot
settle into a constant. The recorder in
`internal/api/telemetry_audit_reads.go` is wrapped inside the licence gate, and
`AuditReadActivityRecord` (`internal/config/audit_read_activity.go`) carries
only a timestamp and an activity class drawn from a fixed allowlist; unknown
classes are dropped rather than stored. Query filters, requested ranges, the
actor, and every audit row read stay on the install.
`TestWithAuditReadActivity_RecordIsContentFree` and
`TestRecordAuditReadActivity_RejectsUnknownActivity` pin both properties.

### Extended history demand remains a content-free successful-read count

Schema v19 adds only `successful_history_reads_over_7d_30d`. Authenticated
metric-history and chart HTTP handlers observe successfully written GET
responses only when the requested duration exceeds seven days and an actual
returned metric point is strictly older than seven days. Empty/denied/failed,
cancelled and mock responses are excluded. Cache hits count as reads, as do
automatic refreshes. Background queries and range selection alone do not count.

The router observer receives no request, tenant, actor, resource, range or
metric value. Root persistence retains bounded UTC-day counts with private
permissions and atomic replacement. Restart preserves them. The snapshot
exports only their rolling 30-day sum including the cutoff UTC day, never the
day buckets. Opt-out, rotating pseudonymous ID, account-join prohibition and
receiver retention are unchanged. This is observed HTTP delivery, not proof
that a person saw a chart or would pay for it.

The receiver migrates the integer column, clamps negatives, and discards this
field from pre-v19 payloads. The report contributes only each reporting ID's
latest rolling count, splits coarse nonfree/free/unknown posture, excludes
nonproduction and inactive latest states, and exposes v19 coverage separately
from unknown old/missing measurements. Neither an initial zero nor an older
schema establishes 30 days of nonuse. No billing identity join is introduced.

Proof: `history_read_activity_test.go`, `chartapi/history_activity_test.go`,
`telemetry_history_reads_test.go`, telemetry Preview/schema-disclosure tests,
server snapshot tests, receiver migration/intake tests, report coverage tests,
and `tests/integration/tests/19-telemetry-disclosure.spec.ts`. Canonical and
shipped privacy documents must remain byte-identical. Pending release notes
carry the schema notice for the first release that includes this field.

### Telemetry ingestion matches the released sender while storage stays compatible

The active outbound contract is schema v26. Schema v8 added content-free
approved-action refusal counters for target change, prerequisite failure, and
invalid typed contract so agent-side pre-mutation failures no longer collapse
into `other`. Schema v9 completes that split with a content-free `uncoded`
counter for refusals that carried no machine reason code at all, which is what
every agent older than the typed refusal contract reports. Without it a split
starved by agent rollout is indistinguishable from a broken one, because both
present as `other` absorbing every refusal. Schema v10 adds the Patrol blocked
cause: one fixed machine enum exported only while an enabled Patrol is in the
blocked runtime state, so an install whose Patrol can never run is
distinguishable from one that runs and finds nothing. Blocked-reason text,
provider endpoints, model names, and configuration stay on the install, and an
untyped blocked reason exports nothing rather than free text.
Schema v16 adds four workload-history adoption counts. Each closed activity is
deduplicated once per browser session before the authenticated local intake,
stored only as a bounded UTC-day count, and exported only as a rolling 30-day
total. The contract forbids raw browser events, event-level clickstream data,
guest/user identity, routes, selected ranges, cursor coordinates or values,
interaction timing, and browser identity.
Schema v24 adds three infrastructure map counts by the same route:
`infrastructure_map_open_sessions_30d`,
`infrastructure_map_export_sessions_30d` and
`infrastructure_map_export_names_hidden_sessions_30d`. The browser sends one
closed milestone per session to `POST /api/usage/infrastructure-map`.
`internal/config/infrastructure_map_activity_tally.go` keeps bounded UTC-day
counts and drops any key outside the closed set on read and on write. The map
draws names, addresses and networks and the saved image contains them, so the
contract forbids any of them, and the image, its size and its format, from the
request, the tally and the payload. The receiver stores the fields only from
schema v24 and caps saves with names hidden at the saves. Proofs:
`TestInfrastructureMapActivityTally*`, `TestHandleInfrastructureMapActivity*`,
`TestApplyInfrastructureMapTelemetrySnapshotAggregatesRollingCounts` and
`TestPingCarriesInfrastructureMapCounts`.
Schema v26 (skipping 25 to avoid colliding with unmerged feature branches)
adds `infrastructure_map_topology_telemetry_available` and four content-free
30-day distinct UTC day counters (0 to 30) for external live
`GET /api/agent/topology` reads where the server's `ResponseWriter` accepted
the complete `200 OK` body while the request context remained active and
telemetry is enabled: `infrastructure_map_topology_read_days_30d`,
`infrastructure_map_topology_cli_days_30d`,
`infrastructure_map_topology_mcp_days_30d`, and
`infrastructure_map_topology_anonymized_days_30d`. CLI and MCP day counts
measure server reads tagged by the caller via `X-Pulse-Agent-Surface`.
Markers live in a dedicated root file
(`infrastructure_map_topology_tally.json`, initialized on writable startup,
separate from v24's browser tally so rollbacks cannot discard v26 history),
with UTC-day-rounded `LastSaved`, only when effective telemetry is enabled
and for valid `monitoring:read` API tokens when monitor and registry
provenance are affirmatively verified as live (`ProvenanceVerified`,
`captureMockProvenanceSample` bound on both sides of view capture,
post-reset `mockModeFence.advance()`, even `mock.ModeGeneration()`, and
resolved tenant/default monitor), excluding first-party browser requests via
topology-scoped `isFirstPartyTopologyBrowserRequest`. Missing, unreadable,
empty, duplicate-key, or structurally invalid files are preserved untouched
on disk, unrecovered write failures and detected runtime tally loss
(`history_lost_day` and `tally_missing`) persist in
`infrastructure_map_topology_tally.degraded.json` across restarts (on both
write and snapshot paths), recover all outstanding in-window failed days on
storage recovery without rewriting identical sidecars or extending a single
loss watermark, clean up expired-only sidecars, and guard against backward
clock movement under a single lock, reporting
`infrastructure_map_topology_telemetry_available=false` with zero counts
when unavailable. Browser `POST /api/usage/infrastructure-map` rejects
topology milestones with 400, and snapshots read topology days only from root
persistence with subset intersection against root read days. Both sender and
Pulse Pro receiver clamp counts to 0..30, cap subsets at total read days, and
zero pre-v26 or unavailable pings. Proofs:
`TestInfrastructureMapTopologyTally*`,
`TestMonitorUnifiedResourceSnapshotProvenanceDuringAndAfterDisable`,
`TestHandleTopologyObserverWriteFailuresAndMockProvenance`,
`TestBuildRegistryWithProvenanceTracksTransitionsAndCache`,
`TestRouterTopologyTelemetryRecordingEndToEnd`,
`TestApplyInfrastructureMapTelemetrySnapshotTopologyRootOnlyAndIntersection`,
`TestPingCarriesInfrastructureMapTopologyReadDays`, and
`TestPingClampsInfrastructureMapTopologyReadDays`.
Schema v17 adds four closed Patrol posture strings and thirteen investigation
outcome counts so the fleet can be read for local versus cloud model routes,
approximate Patrol cost, effective autonomy mode, and how investigations end.
`ai_provider_class` is derived locally from the configured Patrol or default
model route (`none`, `local`, `cloud_byok`, `cloud_subscription`,
`hosted_legacy`, `unknown`) with a syntactic private-host check on
operator-supplied OpenAI-compatible endpoints; it never resolves DNS and never
carries the provider ID, model name, endpoint, or account.
`pulse_intelligence_patrol_autonomy_level` is the effective level after
licence and Autopilot gating, bounded to `monitor`, `approval`, `assisted`, or
`full`. The two token fields are closed buckets of the existing local usage
ledger's Patrol events; exact token counts, prices, providers, and models stay
on the install. The outcome counts partition the same findings already counted
as investigated, one bucket per finding, and add no finding, resource,
session, or action identity. The receiver canonicalizes every one of the four
strings to its released vocabulary or `unknown` and clamps the counts like
every other counter.
Schema v18 adds `update_channel`, `update_check_outcome`, and
`update_available` so the fleet can tell an install whose update check cannot
complete from one that was offered an update and did not apply it. A failed
check never reaches the update-history counters because nothing was applied,
which let a 6.4.3-rc.1 check that failed on every call look healthy (#2285).
The channel is the install's effective update channel. The outcome is one
closed category recorded by `internal/updates` for the most recent check on
that channel only, so a Settings preview of the other channel never leaks into
it. The sender and receiver both force `update_available` false unless the
outcome is `available`. No version, release tag, URL, response, or error text
leaves the install, and the receiver canonicalizes both strings to the released
vocabulary or `unknown`.
Schema v19 adds the rolling count of served metric history responses with data
older than seven days, and schema v20 adds aggregate reporting outcomes and
distinct-period reuse. Schema v21 adds only
`pulse_intelligence_external_agent_history_read_days_30d`: the number of
distinct UTC days, 0 to 30, on which an external agent or MCP client got a
successful response from `list_recent_changes` or `get_metric_history`. It
backs the agent event-record review. Locally it is one content-free
`history_read` marker per UTC day in the external-agent activity history,
written to the root persistence after a 2xx response, never for a request
Pulse's own pages made (`Sec-Fetch-Site: same-origin`) or in mock mode, and kept
outside the 500-record cap so busy agents cannot erase earlier days. Days are
whole UTC dates inside the window, so the partial start date is left out and
the count never exceeds 30. No query, resource ID, time window, result
or request count leaves the install, and the receiver clamps the value to
0 to 30.
Schema v22 adds two counts of agents whose owner turned on a local opt-in:
`agent_hosts_commands_enabled` (agent hosts reporting commands on) and
`docker_hosts_failure_logs_enabled` (Docker hosts whose agent reports
`failureLogsEnabled`, the host's own `--enable-failure-logs` setting). They
are counted in the install snapshot from the unified host and Docker host
views (`countAgentHostsWithCommands`, `countDockerHostsWithFailureLogs`).
Only the two integers leave the install: never which hosts, their names or
any log text. The receiver stores them only from schema v22 and caps each at
`agent_hosts` and `docker_hosts`. The agent reports the setting so the server
can count it; the server still cannot change it.
Patrol run and new-finding volumes use bounded local UTC-day tallies in
`internal/config/persistence.go`, preserving aggregate activity after the
operator-facing run history is trimmed. Finding volume has its own persistence
cursor so installations with an existing run tally backfill retained runs on
upgrade without recounting run volume. No run, finding, resource, provider, or
session identity is added to the tally or outbound ping. The rolling totals
include the whole UTC day containing the cutoff. Activity trimmed before the
finding tally existed cannot be recovered. This changes retention of existing
aggregate fields and does not expand the telemetry schema. Investigation
counts remain one per surviving finding investigated in-window, with one
current outcome bucket per finding. They do not count repeated attempts or
form a conversion denominator for newly detected findings.
The earlier draft schema-v8 `business_estate` field was reverted and must not
remain in the license server's accepted ping struct merely because a private receiver build
and database migration briefly carried it. Existing deployed databases need no
destructive column migration, while new databases do not recreate the retired
column. Incoming draft-field values are ignored and can never enter adoption
reporting. `TestTelemetryPing_IgnoresRetiredBusinessEstateField` pins that
boundary, while `scripts/check_telemetry_schema_parity.py` requires the public
sender, frontend preview, and active private receiver struct to stay exact apart
from the named receiver-only inputs. `license_tier` and `api_tokens` remain
receiver-derived compatibility inputs, while `deployment_proof` is a
receiver-only marker for synthetic operator verification traffic. None is
accepted as an outbound public heartbeat field.

### Adoption reporting aggregates high-cardinality history in one pass

`scripts/telemetry_adoption_report.py` must select only its explicit reporting
projection instead of copying every receiver column over SSH. That projection
includes the licensed-feature, availability-probe, and updater signals added to
the released schema, while excluding the retired `business_estate` draft.
SQLite reduces remote history to one latest-state row plus compact sufficient
facts per install: first free, first paid, observed signal fields, and signal
fields observed while free before the first paid posture. For an explicitly
selected target release, those compact facts also include the first and latest
target-version heartbeat times, consecutive same-version pair counts, the
first-heartbeat values, and separately accumulated increases and decreases for
the closed activity-counter projection. This preserves
latest-state reporting, first-free/first-paid conversion, and all outcome
cohort membership while allowing inherited first-heartbeat totals,
same-version net changes, and later version departures to remain distinct,
without sending raw heartbeat history over SSH. The local
fallback must analyze each row once and keep only bounded per-install evidence
sets and earliest observation times. It must not regroup rows into per-install
history lists or sort those lists before producing the outcome cohorts and
operations funnel. The production-scale guard exercises 120,000 rows across
12,000 installs, verifies exactly one timestamp parse per row, and keeps the
cohort plus funnel aggregation inside the bounded runtime budget.

Reporting must remain usable while an operator upgrades an older receiver
database. The report inspects `telemetry_pings` before building its explicit
projection, substitutes zero only for known requested fields that are absent,
and emits the absent-field list as a source-schema warning. It must not expand
to unknown columns, hide a missing field without that warning, or reinterpret
an unavailable counter as positive adoption evidence.

### Licensed-feature adoption fields must discriminate

`telemetry.LicensedFeatureAdoptionFields` registers every telemetry field whose
purpose is to measure adoption of a licensed feature, and
`TestLicensedFeatureAdoptionFieldsDiscriminate`
(`pkg/server/telemetry_licensed_features_guard_test.go`) fails if any registered
field is non-zero on an install that uses none of them. The guard builds that
install through the real production snapshot paths and installs a real SQLite
audit logger exactly as `pkg/server` does, because pinning a console logger
would let the guard pass while the outbound payload lied. A field that reads the
same on a used and an unused install measures nothing and is worse than no field
because it looks like data in the fleet aggregate.
`TestRetiredNonDiscriminatingFieldsStayRemoved` additionally pins
`audit_logging_persistent`, `audit_events_30d`, and
`pulse_intelligence_patrol_autofixes_30d` so they cannot return under their old
names.
### Per-tenant resource stores are released on offboarding and shutdown

Tenant offboarding and process shutdown use the [API store-lifecycle contract](api-contracts.md#per-tenant-resource-stores-are-released-on-offboarding-and-shutdown),
including its source controls and qualification limits.
Tenant services finish their final encrypted writes before the deletion
handler removes the tenant key. Listing organizations cannot generate a
replacement key for a deleted tenant.

### Report-ack server versions cannot steer agents beyond one validated check

The unified-agent report ack's `serverVersion` echo gives acks a version
channel, but it carries no update authority. Only the authoritative Pulse
destination's ack reaches the updater hook — observer destination acks are
discarded before config parsing
(`TestAgentSendReport_ObserverAckNeverInvokesCallback`) — and a nudged updater
re-fetches the server version itself and runs the existing download, checksum,
and self-test pipeline before swapping binaries, so a stale or spoofed ack
version can at most trigger one extra validated check
(`TestRunLoopRunsCheckOnNudge`).

### Routine authorization refusals log at debug; the rate is what warns

`RequireAuth`, `RequireAdmin` and `RequirePermission` used to emit `log.Warn()`
for every refusal — an unauthenticated caller before login, a non-admin on an
admin route, an RBAC denial — and `internal/api/middleware.go` independently
warned on *every* 4xx. A single refusal therefore produced two warn lines, and a
correctly configured instance could not produce a quiet log. #1601's rc.9
reporter read that stream as an RBAC regression.

Refusals now route through `logAuthDenial`
(`internal/api/auth_denial_signal.go`), which records the refusal at debug and
counts it per caller. Attribution prefers the authenticated username so a
principal is still tracked across rotating source addresses, falling back to
`GetClientIP`. When one caller crosses `authDenialWarnThreshold` refusals inside
`authDenialWindow`, exactly one warn is emitted for that window
(`"Repeated authorization denials from one caller; possible endpoint probing"`),
which is the shape that actually distinguishes probing from a UI mounting a
surface its session cannot read. The tracked set is bounded by
`authDenialMaxTracked` with oldest-window eviction so spoofed forwarded-for
values cannot grow it without bound.

The middleware now warns only on 5xx — a fault this build owns — and logs 4xx at
debug.

**Enforcement is unchanged.** Every route returns the same status to the same
callers; only the log level and the escalation moved. Verified live on a
proxy-auth instance: `/api/connections`, `/api/updates/status` and
`/api/system/settings` still return 403 to a viewer and 200 to an admin, while
an idle non-admin browser session produced zero warn lines across 90 seconds
where it previously produced roughly one per refusal plus a paired
`"Request failed"`.

Pinned by `auth_denial_signal_test.go`: below-threshold refusals stay at debug,
the escalation fires exactly once per window, a closed window re-arms it, a
username aggregates across addresses, separate callers keep separate budgets,
and the tracked set stays bounded.

### Global update polling follows the route's served authority

`/api/updates/status` remains protected by `RequireAdmin` plus
`settings:read`. The authenticated app shell now mounts its five-second
fallback watcher only when `/api/security/status` serves
`settingsCapabilities.systemSettingsRead=true`, the capability derived from
that same admin-and-scope predicate. Authenticated viewers therefore do not
generate a perpetual stream of expected 403 responses. Auth-free installations
remain an explicit exception: `requiresAuth=false` keeps the watcher mounted
because `RequireAdmin` intentionally leaves the update route reachable there.
The frontend behavior is pinned by `App.architecture.test.ts`, and
`TestContract_SecurityStatusSystemSettingsReadTracksSettingsReadScope` pins the
capability against both `/api/system/settings` and `/api/updates/status`.

### Resource policy identity resolution remains tenant scoped

Operator-state reads and writes resolve source-native or superseded resource
references through the requesting tenant's canonical registry before touching
the tenant resource store. Runtime reconciliation may visit every live monitor,
but each alert manager resolves policy through its own tenant-scoped store, so a
matching provider ID in another organization cannot import the mutation. The
existing route scopes and authenticated actor attribution remain unchanged.
Patrol's finding operator-state provider follows the same rule: it resolves a
finding's reference through the read state of that organization's own monitor
(`resolveMonitorForOrg`) and then reads that organization's store, so a
source-native or link-folded reference never resolves through another tenant's
registry.

### Secret-bearing configuration transfer fails closed before data access

Configuration archives may contain node credentials, notification secrets,
API-token hashes and metadata, OIDC client secrets, and SAML private keys. The
export/import router therefore authorizes the resolved organization before
request-body parsing or persistence access. Hosted mode, enabled persisted or
environment-backed SSO, and an SSO load failure all require authentication;
none may fall through to no-auth recovery. Browser sessions and verified local
Basic credentials need instance-admin authority on the default organization or
`CanUserIDManage` on the resolved tenant; the configured instance
administrator holding only tenant membership is refused under either
credential. Basic credentials first pass the organization access policy that
tenant admission could not apply before they were verified. Proxy identities
need the configured admin role, and API tokens preserve organization binding
plus the operation-specific `settings:read` or `settings:write` scope.

### Basic API clients receive no browser session

A verified Basic request from an API client is authenticated for that request alone:
`checkAuth` creates no session or CSRF token and sets no cookie, so reusing Basic
credentials cannot evict a signed-in browser. Only a request marked by Pulse's own
web client gets a session, which serves browsers behind a proxy that forwards Basic
credentials. For issuing a session that marker is a hint, not a boundary, because the
caller has already proved the credentials and a session grants nothing beyond them.

A rejected session cookie reaching the Basic branch is retired, so a handler that
reads the cookie cannot attribute the request to its old owner. A password used only
over Basic still leaves a trace: the first successful call per organization, user and
client address is audited, then once a day, and an address the bounded tracker cannot
remember is audited on every call. Failed attempts count toward lockout and are always
audited.

### Basic credentials a proxy attaches do not admit other origins

A reverse proxy that adds Basic credentials to every request attaches them to a form
another site's page submits, unless its own `SameSite=Lax` sign-in cookie stops the
request first. No session cookie arrives, so `CheckCSRF` has nothing to judge and the
proxy's credentials would admit the write. `isCrossSiteBasicAuthWrite` in `internal/api/router.go` refuses any write
carrying Basic credentials that `isCrossSiteBrowserRequest` calls cross-site, before
the handler or a route-local Basic check runs. An exact origin on the operator's CORS
list stays admitted, because that list is what grants credentialed browser access;
`*` grants none. A client sending no browser origin metadata is unaffected, while one
that sets a foreign `Origin` or `Referer` itself is judged as a browser. An explicit
API token outranks Basic and is judged by the rule below, and reads are unchanged.
`/api/setup-script-url` needs no session CSRF token, but it mints a credential, so
these origin checks apply to it under Basic and proxy auth alike.

Without `Sec-Fetch-Site`, on plain HTTP or in an old browser, only the `Origin`
comparison is left, and a proxy that rewrites `Host` or hides the scheme makes Pulse's
own pages fail it. `isCrossSiteBrowserRequest` therefore accepts the web client's marker
on that path, for proxy auth as well. Here the marker is a boundary, and it holds only
because no Pulse CORS response allows that header, which
`TestPulseCORSNeverAllowsTheWebClientMarker` pins. It never overrides a `Sec-Fetch-Site`
of `cross-site` or `same-site`. `TestBasicAuthenticatedBrowserWritesRequireExactOrigin`
covers the matrix.

### API tokens a proxy attaches do not admit origins without a CORS grant

A proxy that adds `X-API-Token` or a Bearer token to every request attaches it to a form
another site's page submits, and the page then spends that token's scopes.
`isCrossSiteAPITokenWrite` in `internal/api/router.go` refuses a token write that
`isCrossSiteBrowserRequest` calls cross-site, before the handler or a route-local check
runs, unless the origin has a CORS grant. A page cannot send its own token without one,
because the browser stops it at preflight, so no such page is refused. Any grant admits
the write, `*` included: unlike Basic, a page under `*` may send its own token, and Pulse
cannot tell that apart from one a proxy attached. A client sending no browser metadata is
unaffected and reads are unchanged. A client or server-side forwarder that passes on a
foreign `Origin`, `Referer` or `Sec-Fetch-Site` is judged as a browser.
`TestBasicAuthenticatedBrowserWritesRequireExactOrigin` covers the matrix.

No-auth recovery trusts only a direct loopback transport without forwarded
identity headers. `isDirectLoopbackRequest` (`internal/api/loopback_trust.go`)
is that one rule for every loopback grant: a loopback peer, no reverse-proxy
forwarding header, a local `Host` (`localhost`, `*.localhost` or a loopback
literal, never a DNS name that could be re-resolved to 127.0.0.1), and a
browser request that is `same-origin`/`none` by Fetch Metadata or names
exactly this origin (`isSameOriginOrNonBrowserRequest`); a page on another
local port is same-site but gets no loopback trust, reads and WebSocket
upgrades included.
`TestRecoveryTokenRequiresLocalHostAndSameOrigin` and
`TestNoAuthLoopbackAccessRequiresLocalHostAndSameOrigin` prove a rebound
host, a same-host proxy passing a public `Host` and a cross-site page get no
recovery token, session or anonymous access. The relay client's in-process
proxy is such a same-host forwarder: it marks every request it serves for a
remote app with `Via`, and `TestRelayedRequestGetsNoLoopbackTrust` proves a
relayed request gets no recovery token or session. `GetClientIP` takes the
right-most `X-Forwarded-For` hop that is not in `PULSE_TRUSTED_PROXY_CIDRS`,
reading every header line, so a client behind an appending proxy cannot choose
its lockout, rate-limit, audit or recovery-binding address
(`TestGetClientIPUsesRightMostUntrustedForwardedHop`). `ALLOW_UNPROTECTED_EXPORT` is an export-only exception and is
ineffective once any authentication or hosted mode is active. Security status
reports that effective policy rather than the environment variable alone, and
the root and shipped security guides remain byte-for-byte synchronized. The
router matrix proves that malformed and otherwise valid denied requests read no
body and perform no export, import, config replacement, or runtime reload.

### Packaged server identity outranks inherited image metadata

`pkg/server.Run` binds the version supplied by the executing binary into the
canonical update/version subsystem before runtime initialization. Wrapper
binaries such as Pulse Pro therefore report the same packaged identity through
`/api/version` that they report through `--version`, even when a derived test
container inherits a stale `VERSION` file from its base image. The public
endpoint remains non-secret release metadata; this binding does not expose
inventory, credentials, update selections, or command authority.
`TestRunBindsPackagedVersionIdentity` in `pkg/server/server_test.go` pins the
wrapper-runtime boundary.

### Least-privilege agent install profile boundaries

The least-privilege agent install profile is a security boundary, not a
convenience flag: `install.sh --least-privilege` must keep the service user
non-root with a nologin shell, keep every sudoers grant exact-command and
visudo-validated with the pct grant excluding `pct exec`/`start`/`stop`/
`enter`, refuse `--enable-commands` under the profile, refuse unsupported
platforms instead of silently reverting to root, and drop the LXC-attach
ambient capability grant. `NoNewPrivileges` stays enabled on a grantless
profile and is relaxed only when a sudo grant is active, because NNP blocks
sudo outright; that relaxation is part of the grant's declared cost. The agent-reported privilege profile is
informational: the fleet doctor presents it descriptively and must not treat
a non-root agent as unhealthy on that evidence alone.

### API token creation and revocation are durable credential transitions

Creation may not admit an unreturned secret or evict an older valid token when
persistence fails. Both token-management creation and shared agent
install-token issuance retain the complete pre-creation inventory until the
expanded inventory commits, then restore that inventory and its primary-token
projection before returning an error on failed writes. The generated secret
and record are returned only after a successful commit. The agent-install
failure proof is
`TestIssueAndPersistRollsBackCompleteInventoryWhenPersistenceFails` in
`internal/api/agenttokens/install_test.go`.

Revocation may not create different live and restart-time credential sets.
The token-management API therefore retains a complete pre-mutation inventory
until the reduced inventory is persisted. A failed write restores the prior
tokens and primary-token projection, emits only a failed `token_deleted` audit
event, and returns an error; a successful response identifies a deletion that
will survive restart. Creation rollback, exact multi-token removal, and
revocation persistence-failure rollback are exercised in
`internal/api/security_tokens_lifecycle_test.go`.

Automatic credential cleanup after host-agent, Docker-host, or Kubernetes
cluster removal obeys the same rule. One shared lock protects mutation and
persistence; a failed reduced-inventory write restores all prior records and
the primary-token projection. The resource remains removed, but Pulse keeps
the orphaned credential visibly active so restart cannot silently reverse a
claimed revocation.
`internal/monitoring/monitor_host_agent_removal_lifecycle_test.go` proves both
commit and rollback outcomes.

### Schema v15 separates destination server failures from rejections

Telemetry schema v15 adds only the bounded integer field
`notification_failures_server_error_7d`. It counts terminal notification jobs
whose locally classified response was HTTP 5xx. New schema v15 terminal
failures enter `notification_failures_rejected_7d` only for HTTP 4xx responses
after the dedicated authentication and rate-limit buckets. Retained pre-upgrade
rows can preserve the v5-v14 mixed 4xx/5xx meaning for up to seven days, so
first heartbeats are baseline-only and reports must use consecutive
same-version deltas. No raw error, response, destination, provider,
notification, alert, tenant, account, or infrastructure identity is sent.
Sender, receiver, local preview, adoption report, and the public privacy copies
must remain in lockstep.

### Deploy enrollment never exposes an uncommitted credential

The deploy bootstrap secret is single-use only at the durable API-token commit
boundary. Pulse generates the host-bound runtime credential without admitting
or returning it, then replaces the bootstrap record under one lock and persists
the resulting inventory once. A concurrent replay cannot pass the locked
removal. A failed persistence write restores the complete prior inventory and
primary-token projection, returns an error, and discloses no runtime secret;
failed bootstrap minting likewise returns no credential material. The success,
replay, and forced-write-failure paths are exercised in
`internal/api/deploy_handlers_test.go`.

### Mobile alert notifications are private by construction

Ordinary warning and critical alert pushes contain a generic severity-aware
title and private prompt to open Pulse Mobile; lock-screen payloads do not
include hostnames, resource names, addresses, metric values, thresholds,
provider identifiers, probe targets, or notification credentials. The action
carries only the canonical alert ID required to open the authenticated alert
surface, where current state is re-read rather than trusted from stale push
copy. External-probe outages retain their existing private specialized
message. Relay configuration responses expose the normalized alert-severity
floor but never the Relay private key, and omitted or invalid floors fail open
to `all` rather than silently suppressing warnings. Payload-shape and config
normalization proofs live in `internal/relay/push_test.go` and
`internal/api/relay_hosted_runtime_test.go`.

### Alert correlation stays inside authenticated incident context

The optional alert `correlation` object carries only a bounded shared-system
key, kind, presentation role, and auditable reason. It is available through the
same authenticated alert read surfaces as the resource and instance identity
already present on the alert; it must not be copied into public telemetry,
lock-screen push copy, notification destination configuration, or
unauthenticated status output. The overview uses only the typed role and group
membership and does not render the raw key or reason.

Malformed, unsupported, or incomplete persisted correlation fails open during
alert cloning and is omitted from client payloads. Clients likewise require
the closed `shared-system` kind and a non-empty key before cross-resource
grouping, and they never infer identity from hostnames, message text,
timestamps, or resource-path truncation. `internal/alerts/correlation_test.go`
and the alerts overview state tests pin these disclosure and fail-open
boundaries.

### Typed-helper container inventory never delegates daemon authority

Under the typed-helper profile, the collector admits a direct container
runtime only when the endpoint is a real Unix socket below
`/run/user/<collector-uid>`, owned by that UID, and not a symlink. Admission
occurs before the first daemon API request and is repeated on reconnect.
Rootful, remote, missing, malformed, and replaced candidates are closed and the
collector falls back to the helper's fixed-endpoint summary operation.

The helper request contains no daemon URL, HTTP method, query, container
selector, or mutation argument. Summary mode does not bind lifecycle or update
bridges, and its report labels the reduced authority as
`typed-helper-summary`; helper loss cannot trigger sudo, root execution, or a
broader direct socket fallback.

### Journald priority framing does not alter durable or live log payloads

The systemd-only `PULSE_LOG_JOURNAL_LEVEL_PREFIX=true` opt-in wraps the
process stream with zerolog-aware syslog priority framing so systemd can assign
native journal severity. The prefix is a transport marker, not part of the
structured event: it must be applied before the stderr branch only and systemd
must remove it from `MESSAGE`. The owner-only rotating file sink and the
authenticated in-memory live-log broadcaster continue receiving the original
unprefixed record, preserving their existing payload and access boundaries.

`internal/logging/logging_test.go` pins both the level-to-priority mapping and
that sink isolation. Deployments that do not explicitly opt in—including
containers and interactive terminals—must retain their unprefixed output.

### Patrol digest emails carry counts, not infrastructure detail

The weekly Patrol summary email contains aggregate counts, mode copy, and an
optional link to the configured public URL. It never includes resource names,
finding text, commands, evidence, or model names, and it uses the tenant's
existing email configuration and recipients under the admin-only report
schedule routes.

Explicit legacy incident archive reads use the organization's pinned data path
and exact resource/window identifiers. They retain bounded regular-file and
symlink checks and expose no enumeration, sampling or writing capability.
Removing the disconnected recorder does not alter alert, action approval or
operator authority. An unrelated organization receives no default archive
fallback.

### Report GETs cannot spend AI budget

`Router.wireReportingAIResolvers` in `internal/api/router.go` wires a second
reporting resolver, `SetExistingFindingsResolver`, backed by
`AISettingsHandler.ExistingAIService`.
A `GET /api/admin/reports/generate` uses only that resolver and the
deterministic narrator, so it makes no AI provider call, writes no cost-ledger
entry and never constructs a tenant AI service. GET passes the demo-mode guard
and the CSRF check, and a SameSite=Lax session cookie rides a cross-site
top-level navigation, so AI narration of a single-resource report now requires
a CSRF-checked `POST`. No authentication, scope or session rule changed.

### Node setup action v7 compatibility

Workflow consumers and their trust controls follow the [deployment toolchain contract](deployment-installability.md#node-setup-action-v7-compatibility),
including its source controls and qualification limits.

### Updates settings copy rename

The System settings item formerly labelled "Pulse server updates" is now
"Updates" in English, German and Spanish, with a plain-language description
that still routes agent updates to Infrastructure. This is locale copy only:
the `system-updates` route id, its `systemSettingsRead` capability gate and
every update endpoint and authorization check are unchanged.

### Relay privacy description corrected

`PRIVACY.md` states that the relay connects paired Pulse Mobile devices and
delivers push notifications, and that it does not provide remote access to the
web UI. The earlier "secure remote web access" wording described a capability
that never existed. No data flow changed, and the published docs mirror stays
identical.

### Alert overview locale additions

The shared locale catalogs gain alert overview summary, row-disclosure and
paused-delivery banner strings in English, German and Spanish. This is alert
presentation copy only: no API token name, scope preset, privacy disclosure,
telemetry statement or security term changes, and no request, storage or
authorization path moves.

### French locale catalog

French joins the first-wave locale catalogs for the already-localized
settings, first-session setup, alerts overview and pricing handoff copy. The
French telemetry and privacy disclosures state the same buckets, exclusions and
"never sold" promise as English, and `PULSE_TELEMETRY`, API token names, scope
presets, `Pulse Account`, product names and placeholders stay byte-identical;
`frontend-modern/src/i18n/__tests__/i18n.test.ts` checks the French catalog
against the same non-translatable token and disclosure rules as German and
Spanish. The Settings > General language row only changes its phone layout; no
request, storage, authentication or privacy path moves.

### Live temperature fallback uses the shared primary rule

`router.go`'s live metrics fallback now picks node and agent CPU temperature
through `models.PrimaryCPUTemperatureCelsius` and its sensor-map form instead
of local copies. It serves the same rows to the same authorized callers; the
route, authentication, scope checks, tenant resolution and response shape are
unchanged.

### Retained disk temperatures are not served as live history

`/api/metrics-store/history` now omits a disk's `smart_temp` live point, and
the mock-mode synthetic series derived from that reading, when the temperature
was not collected by the current observation. This only withholds a value the
caller was already authorized to read; the route, its authentication and scope
checks, tenant resolution and response shape are unchanged.

The optional all-metric disk History origin map carries only closed origin
labels for series already returned by the authorized disk read. It exposes no
provider identity, raw response, or display name and grants no independent
history access. A denied or failed store read must not become native success.

The same endpoint also withholds the live point for host agent, Proxmox node,
guest, integration host, Docker host and app container rows it judges to have
stopped reporting, and answers a lapsed agent linked to a Proxmox node from
that node's row in the same monitor. This only withholds or substitutes values
the caller could already read; the new `NodeView` and `DockerHostView`
`SourceStatus` accessors expose no field beyond the delivery state the registry
already records on the resource.

### Patrol operator-state resolution keeps its org scoping

`patrolResourceOperatorStateProvider` (`internal/api/router.go`) resolves a
finding's resource reference to a canonical ID before it reads the operator
state, and now reads the monitor's structure read state
(`Monitor.GetUnifiedStructureReadState`) for that. The org is resolved by
`resolveMonitorForOrg` as before, the operator-state store is the org's own, and
the resolver is identity-only. In mock mode the read state can be several metric
ticks old; the fixture moves no pod between nodes and re-IDs nothing on a tick
(pod node names are set when the estate is built, and they feed the platform
aliases a reference can resolve through), so a reference resolves to the same
canonical ID for as long as the fixture structure holds. Outside mock mode it
is the read state the resolver used before. No authentication, authorization, token or
tenant-isolation path is touched.


### Reporting rejection guidance preserves credentials and command ceilings

`internal/hostagent/agent.go` no longer treats 401 as proof of lost upgrade or
restore credentials or prescribes reinstall/replacement. Primary and observer
reporting direct operators to the existing credential's issuing instance,
record and endpoint policy without logging token values or response bodies.
A 403 does not call for disabling host monitoring or adding command authority.
Request authentication, TLS/HTTP opt-ins, token scopes, identities, buffers and
command ceilings are unchanged. The host and observer auth-guidance recovery
controls in `send_report_test.go` and `observer_delivery_test.go` verify observed
status/endpoint, non-disclosure and resumed ordinary reporting with the same
credential. They are not a credential inventory probe or native recovery proof.

### Concurrent chart service publication retains tenant boundaries (16 October 2026)

`internal/api/router.go` initializes each router's chart service through the
same guarded accessor used by concurrent history and chart requests. The
service remains scoped to its router and resolves the monitor from the current
request context. This synchronizes publication without changing authentication,
authorization, tenant selection or disclosure. The concurrent initialization
regression in `internal/api/contract_test.go` and the existing
`TestMultiTenant_TenantIsolation` race test verify that boundary.

### Instance administration refuses organization owners (17 October 2026)

`ensureAdminSession`, the session check behind `RequireAdmin` and the settings
scope helpers, admits only instance administrators: the configured admin or an
instance RBAC admin grant, whichever organization the request names. It used
to admit any manager of the request's organization, which on a multi-tenant
install let an organization owner rotate the instance administrator's API
token and receive its secret, widen token scopes, change SSO providers and
system settings, apply updates and restart the service. API tokens follow the
same boundary: `ensureAdminSession` and `ensureSettingsScope` refuse a token
bound to any organization other than the default one (`tokenActsForInstance`)
whatever its scopes. Before that, an org-bound `settings:write` token resolved
to its own organization without naming it, passed the tenant middleware and
reached system settings, SSO providers, token management, relay, log level,
updates and diagnostics. `internal/api/org_bound_token_authority_test.go` holds
the token matrix. Routes that act only on
the request organization opt in through `RequireOrgAdmin`,
`ensureOrgAdminSession` or `ensureOrgSettingsWriteScope`; every other route fails
closed. `internal/api/org_admin_session_authority_test.go` holds the session
matrix and `TestSettingsWriteScopeSplitsInstanceAndOrgManagerSession` the
settings scope split.

### Backup report renderer hook preserves authority

The server supplies `GenerateBackupHealthReportFunc` from BusinessHooks before
router and scheduler construction, and clears it for runtimes without the hook.
The callback receives already-scoped recovery evidence and effective branding.
It adds no route, organization selection, credential, action or licensing
authority. Existing report administrator/settings scopes and advanced-reporting
checks remain before generation and delivery. Missing private rendering fails
explicitly. `pkg/server/server_test.go` retains runtime identity separation.
Backup reporting tests cover missing renderer and unchanged entitlement refusal.
The live disposable Pro runtime proof exercises actual registered rendering.

### Diagnostics does not prescribe credential or ACL churn (14 October 2026)

Proxmox 403 is an access denial, not evidence that a saved token must be
rotated or privileges broadened. Diagnostic recovery keeps intentional target
boundaries, both user/token ACLs and privilege separation; 401 replacement is
conditional on confirmed invalidity. Typed HTTP status precedes untrusted
provider text. The existing displayed error summary uses connection positions
and fixed diagnoses/guidance, not host, token, username or provider-body text.
No credential, TLS, authorization, caller-filtering or endpoint contract is
weakened. The diagnostic wire/identity and ordinary same-credential recovery
controls in `diagnostics_access_test.go`, `diagnostics_additional_test.go`,
`contract_test.go` and `client_request_test.go` cover these properties; they do
not establish provider or installed acceptance.

The i18n catalogs dropped the retired Assistant alert hand-off strings on
2026-10-22. The `alerts.assistant.*` keys were replaced by user-visible
`alerts.investigate.*` action labels in English, German, and Spanish, and their
entries left the allowed-identical-translation lists in
`frontend-modern/src/i18n/policy.ts`. No alert identifiers, resource names, commands, or machine-facing
text moved into translated copy, and the untranslated-content policy is
otherwise unchanged.

The security status `settingsCapabilities.patrolRun` field (2026-10-22) is a
read-only projection of the existing RequireAdmin + `ai:execute` gate on
`POST /api/ai/patrol/run`. It grants nothing: the route still enforces its own
gate, and the field only stops the browser offering alert Investigate to
sessions that route would refuse.

Removing the browser-only chat routes on 2026-10-23 (`/api/ai/assistant/surface-tools`, `/api/ai/workflow-prompts/render`,
`/api/ai/question/{id}/answer`, and the `/summarize`, `/fork`, `/undo`,
`/redo`, `/steer`, `/diff`, `/revert`, and `/unrevert` session sub-resources) narrows the
`ai:chat` surface and adds no access. The removed session sub-resources fall to
the session router's default branch, which still refuses tokens without
`ai:chat` before answering `404`
(`TestRelayMobileAccessScopeDeniesAdjacentAIRoutes`). The undo, redo, and steer
notes above are history.

### Agent change events stay inside their organization (29 October 2026)

`alert.fired`, `alert.resolved` and `resource.status_changed` events carry an
unexported organization tag from the monitor that recorded the change, and
`HandleAgentEvents` delivers a tagged event only to subscribers whose request
organization matches (the legacy empty organization is `default`). A tenant
therefore never hears another tenant's alerts or outages on
`/api/agent/events`. The payload excludes alert messages, change reasons and
command metadata, so a monitoring-read token learns nothing from an event that
it could not already read through `list_recent_changes`. Proof:
`TestContract_AgentChangeEventsStayInsideTheirOrganization` in
`internal/api/contract_test.go`.

### Agent metric history reuses the chart route's authority (29 October 2026)

`/api/agent/metric-history` (`get_metric_history`) requires `monitoring:read`,
the same scope as `/api/metrics-store/history`. It resolves the canonical
resource id through the request organization's registry and hands a cloned
request, with the organization context intact, to `handleMetricsHistory`, so
tenant resolution and the response are the chart route's own. The direct
chart route refuses malformed or longer-than-365-day windows before tenant
lookup or retained reads, without a plan check; the agent's narrower range
and point limits remain in force. This bounds the admitted time window, not
individual row density. The rewritten query carries only resourceType, resourceId, range,
maxPoints and metric; any other parameter the caller sent is dropped. A
monitoring-read token therefore reads nothing through it that it could not
already read from the chart route. `normalizeMetricsHistoryResourceType` now
also accepts the registry's Kubernetes target kinds (`pod`, `k8s-cluster`,
`k8s-node`, `k8s-deployment`) as the `k8s` store type; that widens which
spellings reach the same store type, not who may read it.

### System Logs retains its existing route authority throughout a token stream

`GET /api/logs/stream` keeps the instance-admin and `settings:read` gates, its
existing SSE log-line format and session/proxy admission. A token reader must
also retain its admitted credential, principal, selected organization and
instance-wide authority before every replayed or live line. Revocation, expiry,
scope withdrawal, rebinding or a disallowed runtime role ends only that reader;
an idle token reader is rechecked every 15 seconds without emitting a log or
heartbeat. Already admitted response bytes cannot be retracted. Independent
readers and server logging continue. The existing current-inventory snapshot
validator is shared with monitoring streams, with the required scope explicit.

The existing System Logs panel reports native connection state, not a green
Streaming indication after EOF or a denied reconnect. Display pause is still
local and does not hide a connection failure; no failure cause or recovery is
inferred. Tests: `internal/api/log_stream_auth_test.go`,
`frontend-modern/src/components/Settings/__tests__/useSystemLogsPanelState.test.tsx`,
`frontend-modern/src/components/Settings/__tests__/SystemLogsPanel.safety.test.tsx`
and `frontend-modern/src/utils/__tests__/systemLogsPresentation.test.ts`.


### Support bundles use an explicit diagnostic allowlist

`GET /api/logs/download` retains instance administration plus `settings:read`,
the ZIP attachment and the configured log-file/retained-buffer fallback. Logs
are unchanged private evidence, not anonymised or safe to publish. The existing
System Logs warning and display-only pause/clear behaviour remain applicable.

`system-info.json` is a diagnostic summary, not a configuration backup: only
selected scalar polling, retention, logging, transport and feature settings,
connection counts/order, credential-presence/TLS flags and monitored surfaces
are copied. No Config object, free-form endpoint/name/path or credential is
serialized. Enumerated strings accept only fixed values; unknown values are
redacted. New configuration fields are excluded by default. A detached snapshot
uses configuration ownership shared by log-level updates; export never rewrites
live credentials, connections or logs. Runtime metadata uses the injected build
version (explicitly unknown when missing), current Go runtime and OS, not a
hardcoded legacy version.

Environment export includes only `GOMAXPROCS`, `GOGC` and `GOMEMLIMIT`, with
bounded numeric/unit/off grammars. Other names and values are absent, including
credential-bearing proxy URLs and DSNs; invalid allowlisted values are redacted.
No name-based secret heuristic or claim of complete log scrubbing remains.
`TestContractSupportBundleCredentialBoundary` exercises the real authenticated
HTTP route, both token headers, independent administration, unchanged denials,
synthetic credentials and preserved live data. `log_bundle_test.go` covers
value grammars, detached projections, log fallbacks, runtime identity and race
ownership. Consuming browser evidence exercises the unchanged download control
with the exact synthetic native ZIP; it is not installed/customer recovery.

### Token values belong to the active API Access panel

Repeated inventory actions and their existing dialogs identify the saved token
with its name (the existing ID fallback when unnamed) and already-visible masked
hint. The hint remains visible in each dialog heading, and the saved identity in
the rename dialog's accessible name does not change with an unsaved name draft.
No plaintext token value is read or rendered for these labels. Missing or
colliding hints remain display metadata, not authentication or mutation
authority. The namesake transport regressions cover both table/card layouts,
all three dialogs, cancellation/focus and exact selected-ID writes; existing
read-only and context-withdrawal checks remain required.

API Access binds token request completion to its organisation, authenticated
username, current management permission and mounted lifetime. An obsolete
create response cannot open the shared token-reveal dialog, change inventory,
notify success or call its containing panel. Withdrawal/disposal clears the
panel's retained raw token and kiosk link and dismisses only the exact reveal
state it issued, never a newer reveal from another issuer. Editing dialogs and
pending focus restoration do not survive that context boundary. Aborting is not
server-side rollback: a dispatched change may have applied and must not replay.

The primary-token hint is not an authenticated identity; the existing Settings
username is passed through API Access instead. Token metadata visibility,
least-privilege scope presets, deliberate wildcard selection and server-side
scope/organisation containment remain unchanged. Registered
`APITokenLifetimes.test.tsx` covers late successes/failures, authority/user/org
cycles, single writes, obsolete rows and reveal ownership; native browser proof
uses synthetic credentials and responses. No release or installed recovery is
implied by source/component/browser proof.

Authority and authenticated-user watchers compare their effective primitive
values, not the containing security-status object's identity. An ordinary status
refresh or primary-token hint change with the same user/permission must not
withdraw a confirmed token or start another inventory read. The registered
unchanged-principal status-refresh test pins this boundary.

Accepted token rows retain their inventory-read generation across confirmed
scope/name replacements. Keyed desktop-table reconciliation may retain the
earlier raw object; that current-read object remains usable for the same live
ID. A later full read, context withdrawal or deletion invalidates the old
confirmation. The registered sequential scope-edit/revoke consumer regression
and earlier-read rejection test cover both sides without ID-only admission.


### Reporting drafts and downloads cannot outlive their reader

The existing Data & Reports panel keys its whole workspace, resource-picker
searches and lazy schedule editor to the current organisation, authenticated
principal, non-secret credential hint/sorted scope set, reporting-read admission
and reporting entitlement/readiness. An equal security-status refresh preserves
the reader's drafts. A changed reader withdraws schedules, recipients, selections,
searches, titles and local feedback; restoring access requires fresh reads and
never revives the old editor.

Every reporting request retains its original `expectedOrgID`, abort signal and
`retry: false`. Disposal and current-reader checks suppress late catalog/list/
mutation results, follow-up requests, feedback and downloads, including a response
whose blob finishes after withdrawal. Aborting a client does not undo a server
write or recall an already downloaded file. Backend permission/scope checks,
report generation, scheduled delivery and retention policy are unchanged; the
client fingerprint is not a new authorisation grant or a write-capability promise.

Schedule actions require an accepted current inventory and current row identity,
are mutually excluded, and recheck admission after a confirmation. Failed or
malformed reads are unknown, not an empty schedule directory; Refresh explicitly
retries them. Refused saves retain the editor for deliberate retry, with feedback
inside this reader rather than global toasts or duplicate raw console output.
Registered `ReportingPanel.reader.test.tsx`, `useReportingPanelState.test.ts`,
`ReportingPanel.test.tsx` and `settingsPanelRegistryContext.test.ts` cover lifetime,
late body completion, same-reader refresh, refused-save retry, malformed inventory,
confirmation, route props and existing reporting/delivery behaviour. Actual App
Settings/API-client/browser proof remains required for the consuming surface.

### Default-organization access in multi-organization mode

`internal/api/router.go` now builds one organization access policy and hands it
to tenant selection, action authority, the organization handlers and the
WebSocket hub. In self-hosted multi-organization mode the default organization
admits only instance administrators (local admin, an RBAC admin grant that
honours inheritance and deny precedence, or a proxy user admitted with the
admin role, bound to that username) and explicit members of its strictly
loaded `org.json`. Live WebSocket, SSE and agent-event reads re-check the
policy every 10 seconds. API-token bindings are unchanged.

Organization metadata reads and pre-save snapshot comparisons reject a
persisted non-regular `org.json` target before reading, so an invalid restore
such as a named pipe does not park the organization lock. An unread target
is neither a fresh organization nor permission to replace the stored
authority. Regular files (including resolved regular-file links), genuine
absence, saved-version comparison and atomic publication keep their existing
behavior. The organization snapshot tests cover refusal before read, file
and version preservation, restoration, and regular-file link compatibility.

Websocket `actionReadinessCatalog` entries omit a refusal's `detail`, which can name a
host's enrollment token ID, agent ID and hostname, so that text stays on the REST and
error surfaces that already carried it. The catalog is per-tenant state like the rows
that reference it, and the refusal pass reads session state without granting or
widening any action.

### SSO presentation limits also bound rune-conversion allocations

Identity metadata normalization converts only the retained 128/256/320-rune
prefix of oversized claims, not the entire claim. The truncated result owns its
storage rather than retaining the original large string. Existing whitespace,
Unicode, malformed-UTF-8, provider case and fitting-value behavior is unchanged;
these display fields never become principals or grants. `rbac_metadata_test.go`
compares the former output, fuzzes rune boundaries, bounds allocation bytes and
reloads distinct file-backed principals with their original roles. Paired
benchmarks measure conversion cost, not full sign-in or installed recovery.

### Invalid saved encryption keys are not first-run authority

Encryption initialization refuses invalid existing primary key material before
consulting a legacy key or generating a new one. When the primary is absent,
an invalid or unreadable existing legacy key also stops initialization. Errors
preserve their cause and give recovery guidance without disclosing key bytes.
The existing key, its inode/permissions and saved ciphertext remain untouched;
no replacement authority or writable config store is inferred from corruption.
A valid primary still wins, and genuinely missing keys on a clean install and
absent-primary/valid-legacy migration keep their existing behavior. Existing
secure-path, encrypted-file discovery and live-key verification rules remain.

Registered crypto key-preservation tests cover malformed/empty/truncated/wrong-
length primary and legacy files, different valid legacy keys, valid-primary
precedence and unreadable legacy refusal. Bootstrap, config and CLI regression
tests exercise the real saved setup-token and least-privilege token/schedule
consumers through refusal and deliberate original-key restoration, checking
byte preservation. This is local source/startup proof, not installed recovery,
key rotation, missing-key inventory completeness or a new frontend state.

The file-backed billing consumer treats required-crypto initialization failure as
an unknown read, not absent secrets or permission to migrate the signed lease.
A save refuses crypto/encryption failure before publication or caller mutation;
only a committed write installs normalized values and the new integrity value.
The default and per-org original bytes, identity, lease/refresh secrets and HMAC
remain recoverable with the original key. No-secret/missing-key compatibility,
verified plaintext migration and current grant/signature rules are unchanged.
`TestBillingCryptoFailurePreservesSavedLease` covers both org layouts through
failed encrypted/legacy reads and saves, then explicit original-key restoration.
Native errors are not reconstructed or renewed authority or installed recovery.


### Single-use command approvals survive completed consumption publication

The existing arbitrary-command admission boundary returns successful persistent
approval consumption only after atomic publication of its consumed bit. Normal
saves share the same snapshot-to-publication lock so an older pending save cannot
revive that authority. No permission, tenant/action binding, command-target hash,
expiry rule or agent grant is widened. A failed encode/write returns no command
authority, keeps the local decision spent, and exposes only a generic persistence
error to callers. Expiry and request cancellation during this barrier refuse
late dispatch even if consumption was saved.

`internal/ai/approval/store_consume_persistence_test.go` proves immediate saved
rejection without shutdown Flush and preservation on failure;
`internal/api/agent_command_durability_test.go` checks the real verifier and
synthetic signed transport together. Agent transport tests separately assert
no grant or frame after cancellation/deadline inside the verifier. In-memory
compatibility, deferred creation/review/execution saves and all existing outer
authentication/authorization checks remain. This is process-reload protection,
not power-loss durability, evidence of exploitation or original-client recovery.

### Tenant administrators and outbound connections (13 November 2026)

An organization's owner or admin is not the instance operator, so the addresses
they can make this server connect to are limited by
`securityutil.TenantOutboundPolicy`: never loopback, link-local, unspecified,
multicast or cloud metadata addresses (including IPv6 transition forms), and on
Pulse Cloud no private address either. On Pulse Cloud "private" includes the
special-use ranges `net.IP.IsPrivate` misses (100.64.0.0/10 shared address
space, 192.0.0.0/24, 198.18.0.0/15, 240.0.0.0/4 and the rest of
`IsSpecialUseInternalIP`, 13 December 2026): `CheckTenantOutboundDestination`
and the `ConnectionOutboundTenantPublic` dialer set
`RestrictedOutboundHTTPOptions.TreatSpecialUseAsPrivate`, which no other
client sets, so instance-level public-only clients such as the audit webhook
keep their behaviour. A host name is refused unless every
address it resolves to passes (`pkg/securityutil.ValidateOutboundHost`).
A destination must name the same host however its caller dials it: one without
a scheme that contains `@` (an IPv6 zone when dialed as written, user
information behind a default scheme) and a URL that is not http(s) are refused.
Private networks stay open on self-hosted shared-process installs and provider
client runtimes, where tenants' systems sit on the LAN or behind a VPN. Availability checks are held to it even when assigned only to host agents,
since a lapsed external probe entitlement moves them back to this server.
TrueNAS and vCenter clients refuse redirects that change the host
(`tlsutil.SameHostRedirectPolicy`), as Proxmox clients already refuse
cross-origin redirects. Webhook and Apprise API destinations keep their own
validation and the instance webhook allowlist, which is the operator's grant.
Credentials combining an instance token or proxy admin with a tenant session
cookie are judged by the cookie, the same as the Apprise CLI rule. The
check runs when a destination is tested or saved; addresses saved before it,
cluster member addresses a monitored Proxmox reports, and DNS changes after the
check are not re-checked at poll time.
The External watchdog ping URL (`PUT /api/alerts/deadman/config`, 14 December
2026) is held to the same policy on save: `/api/alerts/` carries
`withTenantOutboundPolicy` and a refused URL answers 403 without persisting.
A tenant administrator's configuration import holds an archived
`deadMan.pingUrl` to the same policy (15 December 2026), so a backup cannot
restore a watchdog URL its importer could not save directly.

### Cloud metadata floor on remaining outbound validators (14 December 2026)

The Assistant `fetch_url` tool, External watchdog validation and delivery, and
audit webhook save-time validation (`internal/api/activity_audit_handlers.go`
and `pkg/audit/webhook.go`) refuse `pkg/securityutil.IsCloudMetadataIP` and
`IsCloudMetadataHostname` destinations, including IPv6 transition forms, with
no setting that relaxes it. 168.63.129.16 is global unicast and
100.100.100.200, 192.0.0.192 and fd00:ec2::254 sit in ranges the
`PULSE_AI_ALLOW_*` flags open, so the floor is checked first. `fetch_url`
checks every resolved address before any TCP connection and dials only those
addresses. The API audit webhook validator also judges the IPv4 destination
embedded in NAT64, 6to4, Teredo and ISATAP addresses. Audit webhook delivery
already used the restricted outbound client and is unchanged. Private-network
External watchdogs and the `PULSE_AI_ALLOW_*` loopback/private escape hatches
keep their behaviour. Tests: `internal/ai/service_tools_test.go`,
`internal/notifications/deadman_config_test.go`,
`internal/monitoring/deadman_test.go`,
`internal/api/alerting/deadman_handlers_test.go`,
`internal/api/audit_handlers_test.go` and
`pkg/audit/webhook_validation_test.go`.


### Appliance destination refusal feedback keeps the editor usable

TrueNAS fresh/saved connection tests present a typed, wrapped destination-policy
refusal as “This TrueNAS destination requires an instance administrator.” VMware
keeps its `invalid_config` classification with the equivalent concise message.
Neither rewrites ordinary TLS, authentication or network diagnostics, changes
HTTP status/code, widens a grant or alters the retained dial-time policy. Saved
credentials, pins, enabled state and monitoring options remain unchanged after
a failed test. Compact role guidance avoids letting a nested transport chain
cover controls in the existing editor toast.

`TestTrueNASPolicyRefusalFeedbackPreservesSavedConfiguration` exercises fresh and
saved response producers, nested typed refusal, ordinary diagnostics and a
text-only non-sentinel control, with saved configuration readback. VMware's
tenant rebinding and policy-message tests retain zero sockets/requests and
sanitized concise feedback. Comparable production-consumer browser pairs at
desktop/phone and light/dark remain necessary; native tests alone are not pixels.

### SAML metadata completion is not fresh provider authority (16 November 2026)

Management replacement/removal invalidates in-flight SAML initialization for
that provider, including work started while its service cache was empty. Native
login and metadata requests use matching cache admission instead of resetting
another initializer's pending browser-bound requests. Reuse after concurrent
initialization requires identical captured configuration, metadata and SP/
signing material, not just identical saved file paths or metadata URLs. A
changed public base or incompatible newly published service refuses the old
completion. The new comparisons do no network or signing-file I/O under the
manager lock and never transfer pending requests across trust snapshots.

The existing ACS checks for current saved config/policy, assertion signatures,
issuer/audience, request/browser binding, single use and local session effects
are unchanged. Explicit resets still replace a prior service even for identical
settings, and failed resets retain that prior service without granting it
current saved authority. `saml_initialization_ownership_test.go` holds the
management, native-race, distinct-trust, public-URL and signed-callback controls.
This repairs sign-in reliability; it does not establish an authentication
bypass, measured exposure or recovery of an original user's sign-in.

### Refuse nonregular auth inventories before opening them

Session, CSRF and recovery-token startup readers check that the resolved target
is a regular file before opening it. A direct or linked named pipe must not hold
initialization waiting for a writer. The existing failed-read path admits no
saved authority and holds disk saves while the unread nonregular entry remains.
Sessions and CSRF tokens may still work in memory; recovery-token issuance still
requires successful persistence. The entry is not moved, replaced or consumed.

Readable links to regular hashed and legacy inventories keep working. Missing
and dangling paths retain their existing distinction. This pre-open check adds
no concurrent-path-replacement protection, unavailable-filesystem deadline,
size limit, storage-format change or new grant. The actual initializer and
save/shutdown controls in `auth_inventory_startup_linux_test.go`, plus the
regular-link controls in the three store test files, hold these properties.


### Preserve incomplete browser-auth credential inventories

Session, CSRF and recovery-token startup readers validate every credential row
before admitting any saved authority or publishing a legacy migration. A null
row, absent or whitespace-only required credential identity, or a CSRF row with
no effective session binding makes the whole inventory unknown. It is not a
partial success: the existing preservation-before-save path retains its exact
bytes/inode privately, and never automatically restores that retained authority.
Failed preservation continues to hold disk writes; session/CSRF grants may work
in memory, while recovery issuance and consumption still require persistence.

Whole-file `null`, empty arrays/objects and missing inventories retain existing
compatibility. Complete expired/used records still follow ordinary filtering.
Legacy map-key/field fallback precedence, optional metadata and readable regular
links remain supported; no new hash syntax or storage format is required. This
repairs loss of original evidence, not already-erased credentials or original
client recovery. `auth_inventory_records_test.go` exercises actual initializers,
whole-input rejection, exact private retention, fresh/independent authority,
durable withdrawal/consumption and reload, plus complete-format/fallback controls.
The per-store unread-inventory suites retain save/shutdown and failed-preservation
controls for these semantic failures as well as read/JSON failures.


### Inbound push and heartbeat availability checks (Stage 2 Build, 24 November 2026)

`internal/api/router.go` and `internal/api/availability_push_handlers.go` expose
`/api/push/{token}` (and `/start`, `/fail`) as a narrow token-authenticated
inbound endpoint with constant-time 256-bit token matching across all push
targets, per-target and per-IP rate limiting, a 1 KiB POST body limit,
`Cache-Control: no-store`, and CSRF skip scoped strictly to `/api/push/`. Tokens
are stored encrypted in `availability_targets.enc`, omitted from unified
resource snapshots, and rotatable via admin-only
`POST /api/availability-targets/{id}/rotate-push-token`. Verified by
`availability_push_handlers_test.go`, `route_inventory_test.go`,
`router_public_paths_inventory_test.go`, and `router_auth_bypass_inventory_test.go`.

`availability_push_state.enc` holds when each push check last reported and its
last error, which can quote text the job sent. It never holds the token. It is
sealed with the installation key, and the `availability_*.enc*` pattern in
`internal/crypto/crypto.go` counts it as encrypted state, so a missing key is
not replaced while it exists.

### Explicit Preview auto-update consent boundary (30 November 2026)

`internal/config/config.go` (`EffectiveAutoUpdateEnabledForChannel`, `EffectiveAutoUpdatePreviewConsent`) and `internal/api/system_settings.go` enforce fail-closed consent for unattended Preview updates:

- Dormant persisted `{"updateChannel":"rc","autoUpdateEnabled":true}` records without `autoUpdatePreviewConsent: true` remain disabled on load, API reads, and saves.
- Switching channels to `stable` clears `autoUpdatePreviewConsent` so returning to `rc` later always requires explicit re-consent.

### Settings leave confirmation copy (22 December 2026)

The localized `settings.shell.leaveConfirmation` text says only that unsaved
changes will be lost. It never names a field or repeats an entered value, so a
typed API key or webhook address does not reach a browser dialog.

### Public install metadata paths (18 December 2026)

`internal/api/router.go` `isStaticAsset` names five exact, credential-free
paths: `/manifest.webmanifest`, `/apple-touch-icon.png`, `/pwa-192.png`,
`/pwa-512.png` and `/pwa-maskable-512.png`. Browsers fetch them before
sign-in to offer installation. They were already reachable through
the generic frontend-route rule; the explicit entries keep them public
if that rule narrows. They are build-time static files with no instance,
user, or configuration data. `staticAssetExactAllowlist` in
`router_frontend_inventory_test.go` pins the list. Also,
`TestInstallMetadataServedWithoutAuthentication` proves that on a
password-protected router they return 200 with their real content types
while `/api/state` still returns 401. The existing CSP covers the manifest
fetch (`default-src 'self'`) and icons (`img-src 'self'`) unchanged.

### Scoped Proxmox cluster node filtering keeps least-privilege tokens narrow (22 December 2026)

`PVEInstance.IncludeNodes` and `PVEInstance.ExcludeNodes`
(`internal/config/config.go`, `internal/config/pve_instances.go`) let operators
on shared multi-department Proxmox clusters restrict polling to the nodes their
least-privilege API token is authorized to read without expanding token scope
(`Pulse#2756`). Filter lists contain only node names (no credentials or secrets),
are validated in `internal/api/configapi` against control characters and bounded
size limits, and do not alter authentication, TLS pinning, or outbound SSRF
boundaries. Verified by `TestPVEInstanceNodeFilterHelpers`,
`TestPVENodeFilterPersistenceRoundTripAndBackwardCompatibility`, and
`TestPVENodeFilterCRUDAndValidation`.

### Proxmox agent-only physical disk mode preserves security boundaries (22 December 2026)

`PVEInstance.PhysicalDiskAgentOnly` (`internal/config/config.go`,
`internal/config/pve_instances.go`) is a plain boolean preference (no
credentials, tokens, or network targets) that reduces outbound Proxmox API calls
by omitting `/nodes/{node}/disks/list` and ZFS pool detail calls in favor of
already-authenticated linked host-agent SMART inventory (`Pulse#4504`). It does
not alter authentication, authorization, TLS pinning, or outbound SSRF
boundaries. Verified by `TestPVEInstancePhysicalDiskAgentOnlyCopyMergeAndPersistence`
and `TestPVEPhysicalDiskAgentOnlyCRUD`.

### Patrol watches and the instruction reader (23 December 2026)

`POST /api/ai/patrol/instructions/read` (`internal/api/router.go`,
`internal/api/router_routes_ai_relay.go`) has the same gate as an objective
write: `ai:execute` plus the action-execute capability. It writes nothing and
sends the text to no model. Watches are read-only, use only data Pulse already
collects, and run without an AI provider, so they send nothing outside Pulse
except the operator's own notifications. Proofs: `security_regression_test.go`
scope and capability tables.

### Patrol reads the apps people run (23 December 2026)

`/api/ai/patrol/app` (`internal/api/router_routes_ai_relay.go`,
`internal/api/patrol_apps.go`) stores a credential and makes the server send
requests to an address the caller chose, so writes need `settings:write`, not
`ai:execute`. Both successful and failed attempts are audited.

- The client follows no redirect, refuses link-local addresses, caps the response
  size, and never disables certificate checks: an unknown certificate is trusted
  only by the exact fingerprint the operator confirmed.
- A stored secret is reused only for the same app, address and user, so changing
  the address cannot send it elsewhere.
- Errors are Pulse's own sentences. An app's answer is never returned.

Private addresses are allowed, because that is where these apps run. Proofs:
`patrol_apps_test.go` in `internal/ai` and `internal/api`, and
`security_regression_test.go`.

### Saved secrets stay with the address they were entered for (24 December 2026)

A saved TrueNAS key or password, vCenter password or OIDC client secret is kept only while
the scheme, host and port (for OIDC, the issuer URL) stay the same. A changed address needs
the secret again, whether the request masks it or leaves it out, and also while the
connection is disabled. Otherwise somebody who may edit settings but not read secrets could
have one sent to a server of their choice. Addresses are compared as the client dials them,
so another spelling is not a change.

Audit webhook logs mask credentials in the URL, also inside error text, with the same rules
as alert webhooks. The rules now live in `pkg/securityutil/webhook_url_redaction.go`.
Proof: `internal/api/platform_connection_secret_address_test.go`,
`pkg/audit/webhook_redaction_test.go`.

### Test results reflect who can activate delivery (29 December 2026)

A settings editor can test a notification destination without authority
to change alert policy. When the server reports `deliveryPaused`, use
`sessionCanWriteAlertPolicy()` and the read-only policy to decide whether
to point to the activation button or ask an administrator. The translated
instructions confer no additional permission. Keep the pause warning until
delivery is confirmed active or the test is dismissed or superseded.
`alertsDestinationsScopeGating.test.tsx` covers the split permissions and
the transition back to live delivery.

### Audit log for the auditor role (1 January 2027)

The `GET /api/audit*` routes use `ensureAuditReadSession` instead of `ensureAdminSession`.
Besides an administrator it admits a session or proxy user whose role allows `read` on
`audit_logs` by name, as the built-in auditor does. A grant on `*` does not count
(`PolicyEvaluator.AuthorizeNamed`), so viewers and operators stay out, a deny still wins,
and an organization's own session stays out because the log covers the instance. API
tokens follow their own rules as before. The `auditLog` capability reports the same
answer. Audit webhooks stay with administrators.
`internal/api/audit_read_authority_test.go` holds the role matrix.

### Tighter token and role checks (24 December 2026)

- A role rule that denies the action `*` covers every action on its resource, in
  `PolicyEvaluator.filterMatching` (`pkg/auth/policy_evaluator.go`), as a deny of `admin`
  does. `TestDenyOfAnyActionCoversEveryAction` pins it.
- `ensureAdminSession`, `ensureOrgAdminSession` and `requestCarriesInstanceAuthority`
  hold a proxy user without the admin role to the session rule: refused, unless an RBAC
  administrator grant applies or, on organization routes, the user manages that
  organization. Without a role header every proxy user stays an administrator. A
  validated API token is judged by the token.
- Patrol cost and model details need the settings check of the AI settings handlers.
  Patrol app connections need the organization settings check, so an organization's own
  administrators keep them. The outbound limit on them stays as a second barrier.
- A token never creates one that outlives it. An expiring token cannot rotate a
  longer-lived token, add scopes to one, regenerate the inventory or rerun setup, and
  its configuration import leaves the archive's tokens and SSO settings out. It cannot
  change SSO providers either.
  Agent install, enrollment and action runner credentials stay lasting by design.
- Renaming a token needs every scope that token holds, as changing its scopes does.
- A token may acknowledge a Docker command only when the command's host reports with it.
- While `sso.enc` cannot be read, an installation without another sign-in method no
  longer admits local callers. `docs/TROUBLESHOOTING.md` describes recovery.

Proofs: `internal/api/token_and_role_checks_test.go`,
`TestSSOLoadFailureRequiresSignInFromLoopback` in
`internal/api/sso_recovery_admission_test.go`, `TestSecurityStatusUsesRBACForProxyCapabilities`
and `internal/monitoring/docker_command_token_test.go`.

### Patrol app connections keep the saving actor's outbound boundary (23 December 2026)

`PUT /api/ai/patrol/app` carries the tenant outbound policy, and the connection saves
it as `outbound_policy`, as TrueNAS and VMware connections do. An organization
administrator can't point Patrol at loopback, link-local or metadata addresses, nor
at private networks on Pulse Cloud, and later background checks keep that limit. The
instance's own administrator may use loopback, because the app can run beside Pulse.
Tenant connections use no proxy. An unknown saved policy gets the narrowest rules.

### Deleting an organization ends its ChatGPT sign-in (24 December 2026)

Once an organization's services have stopped, the router deletes its ChatGPT sign-in, drops
the copy in memory and asks OpenAI to cancel the tokens. An organization created later
under the same ID can't get it. In demo mode the sign-in status leaves out the email
address. Proof: `internal/ai/chatgptaccount/account_test.go` and
`internal/api/ai_chatgpt_handlers_test.go`.

### Package commands reach into LXC containers (23 December 2026)

With APT checks and commands both allowed on a Proxmox node, its agent runs fixed
APT commands inside the node's running containers through `pct exec`. This adds no
authority, since that agent already accepts root commands, but it is a new reach
for the APT permission, and `docs/AGENT_SECURITY.md` says so. A container is
checked without refreshing its lists. Refreshing them and installing need an
approval or a schedule for that container. Package names of containers go where
the node's own already go. The unit has no sandbox properties, because
`pct exec` must enter the container's namespaces.

### Summary use counting (23 December 2026)

Schema v27 adds one count, `summary_open_sessions_30d`: browser sessions that
opened Summary, as a rolling 30-day total. The browser sends one closed value
per session to `POST /api/usage/summary`, and
`internal/config/summary_activity_tally.go` keeps bounded UTC-day counts. The
page lists host, guest and storage names, so the contract forbids any of them,
and what the page said, from the request, the tally and the payload.

`internal/config/activity_tally.go` is the one implementation of these daily
tallies. The Map's and Summary's files wrap it, each with its own closed set, so
the size limit, the 31-day retention and the refusal of unknown keys on read and
on write cannot differ between them. The Map's file name, format and fields are
unchanged. Nothing is recorded in mock mode or while telemetry is off. Proofs:
`internal/config/summary_activity_tally_test.go`,
`internal/config/infrastructure_map_activity_tally_test.go`,
`internal/api/telemetry_page_activity_test.go` and
`internal/telemetry/summary_test.go`.

### Tokens, keys and private names stay out of logs and the sanitised download (24 December 2026)

Every request path that `internal/api` logs goes through `loggablePath`, which hides the token
in a push check's address. AI provider clients remove the credential a request was sent with
from an error response before Pulse logs or shows it. The sanitised diagnostics download also
replaces connection names, hostnames and IPv6 addresses inside error text. It still asks for a
manual review before sharing, and the full download is unchanged. Proof:
`internal/api/log_redaction_test.go`, `internal/ai/providers/key_masking_test.go` and
`diagnosticsExportPrivacy.test.ts`.

### Installation files stay with their server

The updater uses the running service's installation for its lock, backup
and agent files. It no longer changes ownership recursively after an
update. Another service's `.env` cannot veto this installation's update.
`TestLegacyCheckOnlyUsesNodeFilesAtTheActiveRoot` and
`TestAgentDownloadsStayWithTheSelectedServer` check how Pulse distinguishes
the installations. Login settings and token permissions are unchanged.

### Root-run setup keeps the sign-in in `.env` only (24 December 2026)

Quick setup under systemd as root no longer copies the user name and password hash into
the unit's `override.conf`, which any local user could read. On units that do not name `.env`
as an `EnvironmentFile`, that copy also won over `.env` after a password change. Quick setup
and password change remove the copy from the override of the service Pulse runs in, if it
carries Pulse's own header and `.env` holds the current values. All other lines are kept. The
official installer runs Pulse as its own user and never had this copy.
Proof: `TestDropGeneratedSystemdCredentials` in `internal/api/security_setup_fix_test.go`.

### The emergency stop fails closed (24 December 2026)

`internal/api/router.go` asks `patrolChangesStopped` before an action is admitted and again
before it is sent. It answers stopped while a stop is held in memory, is saved, or can't be
read. A stop that can't be saved still holds, and the audit event says that a restart ends it.
Allowing changes again needs a successful save. It holds for one organization.
Proofs: `patrol_stop_test.go`, `internal/actionlifecycle/service_test.go`.

### A recovery session administers Pulse (25 December 2026)

`requestHoldsRecoverySession` in `internal/api/security_setup_fix.go` reads the session's own recovery
flag and its loopback binding, never the user name, so an identity provider user called "recovery"
gains nothing. With a local administrator configured, recovery already had these rights. A recovery
cookie beside a proxy identity or an API token does not add rights to either. New administrator
credentials end every recovery session (`InvalidateRecoverySessions`).
Proof: `internal/api/router_recovery_test.go`.

### Patrol after an operator state change (25 December 2026)

The operator-state callback in `router.go` resolves the Patrol service of the organization that
made the change, and no other. It changes nothing on a monitored system.

### A repair token names one agent (25 December 2026)

`repair_agent_id` in an install token's metadata grants no scope and binds no command channel. It
only lets that unused token take over the record of the agent it names, from a machine that passes
the checks in the monitoring contract. Making such a token needs `settings:write`, and
`agent:exec` as well when it asks for commands, as before. The report endpoint still needs
`agent:report`. Proof: `TestAgentInstallTokenNamesTheAgentItRepairs`.

### SAML refusals are logged without the response (25 December 2026)

`samlRefusalReason` in `internal/api/saml_refusal.go` maps a refused SAML response to a fixed
sentence for the server log and the audit log. The library's own error text can quote the response,
which holds personal data and is written by whoever posted it, so it is never logged. The checks
themselves are unchanged. Turning off or deleting the last enabled provider while the local form is
hidden now warns in Settings; it is a warning, not a refusal, because password sign-in still works.
Proof: `internal/api/saml_refusal_test.go`.

### A session ends 90 days after sign-in (25 December 2026)

A copied session cookie stops working 90 days after sign-in at the latest, even while it is used
(`sessionMaxAge` in `internal/api/session_store.go`). A saved session without a sign-in time starts
its 90 days when Pulse loads it. Proof: `internal/api/session_max_age_test.go`.

### Single sign-on finishes in the browser that started it (25 December 2026)

`internal/api/oidc_login_binding.go` ties an OIDC login to an HttpOnly cookie, so a callback link sent to
somebody else cannot sign them in to another account. SAML already did this.
Proof: `internal/api/oidc_login_binding_test.go`.

### An export needs a token that can change settings (25 December 2026)

A configuration export holds every saved password and key. `requiredScopes` in
`internal/api/config_transfer_authorization.go` therefore asks an API token for `settings:read` and
`settings:write`. A token with only `settings:write` was refused before and still is. Both scopes
are checked again before the archive is sent. Sessions, sign-in proxies, Basic credentials and
recovery are unchanged.
Proof: `TestConfigExportRequiresSettingsReadAndWriteScopes`, `config_transfer_authorization_test.go`.

### A token that only reads settings sees no alert credentials (25 December 2026)

Webhook addresses and Apprise targets often are the credential. `TokenOnlyReadsSettings` in
`internal/api/apihttp/scope.go` marks an API token without `settings:write`, and
`internal/api/alerting/destination_masking.go` then masks addresses, targets and templates. The ping
token of a push check is left out, and listing audit webhooks needs both settings scopes. Sessions
and tokens that can change settings see the full values, because they edit them. Logs and delivery
errors no longer contain them for anyone (`RedactWebhookURLForLogs`), and an address that cannot be
parsed is described, never quoted (`WebhookURLParseReason`).
Proof: `internal/api/alerting/destination_masking_test.go`, `pkg/securityutil/webhook_url_redaction_test.go`.

### An organisation's availability checks keep its address limits (26 December 2026)

Availability checks now meet the tenant destination rule when they connect, not
only when they are saved or tested. An unknown saved policy fails closed.
Proof: `internal/availabilityprobe/outbound_policy_test.go`,
`internal/api/availability_outbound_policy_test.go`.

### Files fetched for agent downloads have no name on disk (26 December 2026)

The router gives the agent download proxy the data folder for temporary files. They
hold only public release files, are readable by Pulse's account alone, and lose their
name as soon as they are opened, so on Linux nothing stays behind after a stop.
Proof: `TestStalledDownloadsLeaveRoomForOtherReleaseAssets`.

### Patrol messages and secret filter (26 December 2026)

An address in a Patrol finding's title or resource name stays readable in alerts, but
chat and mail programs no longer open or preview it. Slack is asked for no previews.
The secret filter also masks `DB_PASS`-style keys, XML elements, indented key blocks,
kubeconfig client keys, Slack and Discord webhook addresses, and passwords in JSON
that is itself inside a JSON string.
Proof: `pkg/secretredact/redact_test.go`,
`internal/api/patrol_finding_notifications_test.go`, `internal/notifications/chat_text_test.go`.

### Small protections (26 December 2026)

- A client that stops halfway through sending a request body is disconnected after a
  minute without data. Slow uploads that keep moving and long responses are not limited.
- Once a host has a saved SSH key, a later scan never adds a key of another type. If none
  of the scanned keys is the saved one, the connection is refused as a changed key.
- An agent enrolment token sent over SSH is written to a new file that only root can read.
- Alert messages link to Pulse only through its own public URL, never through an address
  that a monitored system reported.
- The log records the length of a chat message, not its text.
- The hosted licence refresh reads at most 16 KiB before it checks anything.
Proof: `pkg/server/body_deadline_test.go`, `TestEnsureWithEntriesNeverAddsKeysToASavedHost`,
`TestWriteTokenCommandIsPrivateBeforeTheTokenArrives`, `TestWebhookPayloadsCarryTheAlertLink`,
`TestHandleChat_Success`, `TestHostedRefreshRefusesAnOversizedBody`.

### A new install starts with its first system (27 December 2026)

Quick setup records that a new install waits for its first system, only after sign-in is saved
and only where there was no sign-in and no API token before. The runtime display answer carries
that as one true or false value, and names no system. Failing to record it does not fail setup.
Proof: `TestQuickSetupMarksANewInstall`.

Quick setup also records, in system settings, which optional pages a new install leaves out.
Changing them needs the same instance admin and `settings:write` as every system setting, and
unknown pages are refused. Any signed-in viewer can read the page names and true or false
values. They grant no access: a page left out of the navigation keeps its route and permissions.
Proof: `TestAddedPagesChangeOneAtATime` and `systemSettings.test.ts`.

`Config.NewInstall` is true only for the start that created both the encryption key and
`system.json`. Losing one of them does not make an install in use look new. It is never read from
or written to a file, and decides only which pages a login set by the deployment starts with. The
shorter unlock page keeps the usage statistics notice before setup, with its full text one press
away. Proof: `TestLoadRecognisesOnlyAnEmptyDataDirectoryAsNew` and `WelcomeStep.test.tsx`.

### Live readers keep only the access their person still has (26 December 2026)

- A live stream opened by a signed-in person applies its route's administrator rule again
  while it is open. The log, update and Assistant command streams use the instance
  administrator rule. Deployment streams use the organisation administrator rule with the
  organisation's current roles. A granted answer is reused for at most 10 seconds.
- A live reader that signed in with a username and password ends when the stored password
  or administrator name changes. This covers event streams, the log stream and `/ws`.
- The Patrol stream stays open for every signed-in person. It checks again before each
  event that carries tool output and withholds that output once the permission is gone.
- API tokens keep their own recheck, and proxy users keep the role their proxy sent.
- `discovery_update` is the only live message about a network scan, and it carries only a
  time. Scan results come from `/api/discover`, which needs an instance administrator.
Proof: `internal/api/stream_sign_in_authority_test.go`,
`internal/discovery/service_event_tenant_test.go`,
`TestAutoRegistrationEventsStayWithRequestOrganization`,
`TestMonitorDiscoveryEventsStayWithOwningOrganization`,
`useInfrastructureDiscoveryRuntimeState.test.tsx`.

### Follow-up to the local security review (26 December 2026)

- Root never writes agent programs into the install folder's `bin` by name. It refuses a
  linked `bin`, pins the real folder, and the service account writes the files. The staged
  Pulse program uses the same pinned folder.
- A scripts folder locked by hand no longer stops an update.
- Both HTTP listeners are built by one function that always limits stalled request bodies.
- A container log read and a slow response that a password admitted end when it changes.
- Text sent to a model also has Teams and Telegram credentials, escaped webhook addresses
  and short JSON password names masked. Patrol notifications keep every address unlinked.
- Generated chat titles and command output stay out of the log.
Proof: `TestInstallerCopiesDoNotFollowPlantedLinks`,
`TestAgentProgramCopyHasOnlyTheServiceAccountsRights`, `TestServersLimitStalledBodies`,
`TestTextMasksCredentialsAndLeavesTheRest`.

### Guides state what broader grants allow (27 December 2026)

- `docs/VM_DISK_MONITORING.md` and `docs/AGENT_SECURITY.md` say that `VM.Monitor`
  on Proxmox VE 8 covers more than reading, and that `--grant-smart` limits the
  program but not its options. `docs/TRUENAS.md` says why to keep HTTPS on.

### Install folder hand-over (26 December 2026)

- `pin_install_folder` opens a folder inside the install folder once, refuses a link, and
  refuses root's own unpacked release under another name. Root hands `bin` and `scripts`
  over only through that opened folder, before it makes any folder of its own there, and
  reads nothing from the unpacked release after the final hand-over.
- `write_file_as_pulse` creates each agent file itself, so a link at that name stops the
  copy even where the account cannot be switched.
- Text sent to a model also has a password in a cut-off XML element, short names in nested
  JSON, escaped `sig` values and URL passwords without a user name masked.
Proof: `TestInstallerKeepsItsUnpackedReleasePrivate`,
`TestAgentFileCopyNeverWritesThroughALink`, `TestTextMasksCredentialsAndLeavesTheRest`.

### Organization addresses are checked at each connection (27 December 2026)

- `PVEInstance`, `PBSInstance`, `PMGInstance` and `EmailConfig` keep the saving
  person's outbound policy. Clients under a policy resolve a name once, refuse it if any
  answer is excluded, connect only to the checked addresses and use no web proxy.
- Addresses a monitored cluster reports are held to the same policy. A member on
  an excluded address is unavailable, and the rest of the cluster keeps working.
- `ConsolidatePVEInstances` keeps the narrower policy, so merging never widens one.

### Copies that stay root (26 December 2026)

- Without `setpriv` the installer still copies as root. Agent files never open a device or
  pipe, and the script copy reads the folder that was checked, not whatever has its name.
- A source build records its version through `write_file_as_pulse`, and a new `.env` is only
  ever created, never written through a link.
Proof: `TestAgentFileCopyNeverWritesThroughALink`,
`TestAgentScriptCopyHasOnlyTheServiceAccountsRights`.

### Audit webhooks bound shutdown drain and enforce multicast, unspecified, and policy fail-fast rules (26 December 2026)

`WebhookDelivery` in `pkg/audit/webhook.go` propagates its lifecycle context into every delivery
attempt, retry backoff wait, and shutdown queue drain so `Stop()` cancels hung requests and backoff
sleeps once `webhookShutdownDrainTimeout` (10s) expires instead of hanging across retries. Static
and IP-policy URL blocks (`webhookURLPolicyError`) fail immediately without retrying across
backoff; transient DNS and HTTP failures keep their existing retry schedule.
`validateAndParseWebhookURL` and `isPrivateOrReservedIP` use `securityutil.NormalizeAbsoluteHTTPURL`
(sanitizing parse errors with `securityutil.WebhookURLParseReason`) and enforce multicast,
unspecified (`0.0.0.0/8`, `::`), and case-insensitive `localhost` checks while preserving
non-metadata `100.64.0.0/10` overlay receivers (omitting `TreatSpecialUseAsPrivate`, matching
`docs/AUDIT_LOGGING.md`), defensively copying URL slices, and draining bounded response bodies
before close.
Proof: `pkg/audit/webhook_delivery_test.go`, `pkg/audit/webhook_validation_test.go`,
`pkg/audit/webhook_redaction_test.go`, and `scripts/tests/test_audit_recovery_docs.py` (synthetic
unit, race, and doc-contract tests, not external SIEM delivery).

### Safe auto-fix asks before acting on a critical finding (27 December 2026)

The router gives each organisation's Patrol action broker the severity of the finding
behind a proposal, so Safe auto-fix waits for a person when that finding is critical.
Proof: `internal/api/patrol_action_broker_test.go`.

### A misspelled privacy or security setting is refused (27 December 2026)

A system settings update with an unknown name, for example a misspelled `telemetryEnabled` or
`allowedOrigins`, returns an error and saves nothing. Before, it reported success and left the setting as
it was. The reply names the unknown key and repeats no value.
Proof: `TestHandleUpdateSystemSettings_RefusesUnknownSettings`.

### Push availability check active usage count at schema v28 (26 December 2026)

Schema v28 adds one content-free integer, `availability_push_targets_active_30d`,
beside `availability_probe_targets`. `applyPersistedConnectionsTelemetrySnapshotAt`
in `pkg/server/telemetry_pulse_intelligence.go` counts enabled push checks whose
saved `availability_push_state.enc` record shows a ping (`LastPingAt`,
`LastStartAt`, or `LastExplicitFailAt`, excluding `ResumedAt`) within the last
30 days. Both reads are strictly read-only, and `availability_push_state.enc` is
skipped when no enabled push checks exist. No names, schedules, tokens,
addresses, or messages leave the install, and both copies of `PRIVACY.md`
disclose the field.
Proof: `internal/telemetry/availability_push_test.go`,
`internal/telemetry/telemetry_test.go`,
`pkg/server/telemetry_pulse_intelligence_test.go`,
`pkg/server/telemetry_consent_test.go`,
`pkg/server/server_test.go`.

### Update confirmation without the host module (30 December 2026)

`cmd/pulse-agent/main.go` also accepts a Docker or Kubernetes report as proof of a pending
update when the host module is off. Only the authenticated primary destination counts.
Privileges, helper checks and the data sent for updates are unchanged.
Proof: `TestOnlyPrimaryDockerAcceptanceIsReported`.

### Sign-out addresses are web addresses (1 January 2027)

An OIDC provider's sign-out address must be an absolute `http` or `https` URL without a sign-in
name or password. Pulse checks it when a provider is added or changed, and again before
`GET /api/security/status` sends it to the browser, so imported, older and environment values are
covered. An address that fails is left out and sign-out stays local.
Proof: `internal/api/sso_logout_url_test.go`.
